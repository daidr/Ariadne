package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/daidr/Ariadne/internal/eventstore"
)

// Only the upgrade walks history. In particular do not sort or buffer tool outputs
// in a temporary B-tree. Both upgrade and live projection consume sequence order.
func backfillUsage(ctx context.Context, tx *sql.Tx) error {
	w := &projectionWriter{ctx: ctx, tx: tx}
	w.run("DELETE FROM usage_activity")
	w.run("DELETE FROM usage_turns")
	if w.err != nil {
		return w.err
	}
	rows, err := tx.QueryContext(ctx, `SELECT seq, project_id, type, at, data FROM events NOT INDEXED
 WHERE type IN ('turn.started','turn.finished','turn.step','research.step','search.answered',
 'conversation.compacted','conversation.model_retry','conversation.model_failed','tool.finished') ORDER BY seq`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e eventstore.Event
		var raw []byte
		if err := rows.Scan(&e.Seq, &e.ProjectID, &e.Type, &e.At, &raw); err != nil {
			return err
		}
		var d object
		if err := json.Unmarshal(raw, &d); err != nil {
			return fmt.Errorf("replaying usage event %d: %w", e.Seq, err)
		}
		usageEvent(w, e, d)
		if w.err != nil {
			return fmt.Errorf("replaying usage event %d: %w", e.Seq, w.err)
		}
	}
	return rows.Err()
}

// Tokens and prices are accounted at the same event time as conversationEvent.
// A turn's configured model isn't necessarily the model which served a request.
func usageEvent(w *projectionWriter, e eventstore.Event, d object) {
	id := d.str("conversationId")
	if id == "" {
		return
	}
	var kind string
	switch e.Type {
	case "turn.started":
		w.run(`INSERT INTO usage_turns(seq,project_id,conversation_id,turn_id,ordinal)
   VALUES (?1,?2,?3,?4,1+coalesce((SELECT ordinal FROM usage_turns WHERE project_id=?2 AND conversation_id=?3 ORDER BY seq DESC LIMIT 1),0))`, e.Seq, e.ProjectID, id, d.str("turnId"))
		return
	case "turn.finished":
		w.run(`UPDATE usage_turns SET end_seq=? WHERE seq=(SELECT seq FROM usage_turns WHERE project_id=? AND conversation_id=? ORDER BY seq DESC LIMIT 1)
 AND end_seq IS NULL AND (turn_id=?4 OR ?4='')`, e.Seq, e.ProjectID, id, d.str("turnId"))
		if d.str("outcome") == "failed" {
			w.run(`INSERT INTO usage_activity(seq,project_id,conversation_id,turn_seq,at,kind,model)
 SELECT ?1,?2,?3,seq,?4,'turn_failed','' FROM usage_turns WHERE project_id=?2 AND conversation_id=?3 AND end_seq=?1`, e.Seq, e.ProjectID, id, e.At)
		}
		return
	case "turn.step":
		kind = "step"
	case "research.step":
		kind = "research"
	case "search.answered":
		kind = "search"
	case "conversation.compacted":
		kind = "summary"
	case "conversation.model_retry":
		kind = "retry"
	case "conversation.model_failed":
		kind = "attempt_failed"
	case "tool.finished":
		kind = "tool"
	default:
		return
	}
	// Compactions and retries don't always carry a turn ID. Only attach them to
	// the open turn of this conversation at this point in the log.
	turn := w.one(`SELECT seq, turn_id, end_seq FROM usage_turns WHERE project_id=? AND conversation_id=? ORDER BY seq DESC LIMIT 1`, e.ProjectID, id)
	var start any
	if !turn.present("end_seq") && (d.str("turnId") == "" || d.str("turnId") == turn.text("turn_id")) {
		start = turn["seq"]
	}
	var key, tool, failed, ms any
	var model string
	u := d.obj("usage")
	switch kind {
	case "tool":
		u = nil
		tool, failed = d.str("name"), boolean(d.yes("isError"))
		// Match the trace's last initiating step by call ID. The partial index
		// starts with the latest step; parallel research must not replace it.
		parent := w.one(`SELECT a.seq,a.model FROM usage_activity a JOIN events e ON e.seq=a.seq
 WHERE a.turn_seq=? AND a.kind='step' AND EXISTS (
 SELECT 1 FROM json_each(e.data, '$.toolCalls') call WHERE json_extract(call.value, '$.id')=?)
 ORDER BY a.seq DESC LIMIT 1`, start, d.str("toolCallId"))
		if parent != nil && d.str("toolCallId") != "" {
			model = parent.text("model")
			key = strconv.FormatInt(parent.integer("seq"), 10) + ":" + d.str("toolCallId")
		}
		ms = usageDuration(d, kind, e.At)
	case "retry":
		u = nil
		// Retry trace items carry their original timestamp but no sequence.
		key = "retry:" + strconv.FormatInt(e.At, 10)
	case "search":
		model = d.str("model") // Not a trace row.
	default:
		hash := d.obj("input").str("call")
		if kind == "summary" {
			hash = d.str("call")
		}
		if hash != "" {
			prompt := w.one(`SELECT content FROM prompts WHERE project_id=? AND hash=?`, e.ProjectID, hash)
			var call struct {
				Model string `json:"model"`
			}
			if json.Unmarshal([]byte(prompt.text("content")), &call) == nil {
				model = call.Model
			}
		}
		key = strconv.FormatInt(e.Seq, 10)
		ms = usageDuration(d, kind, e.At)
	}
	price := u.obj("cost")
	w.run(`INSERT INTO usage_activity(seq,project_id,conversation_id,turn_seq,at,kind,model,
 input,output,cached,cache_write,reasoning,currency,amount,duration_ms,tool,failed,trace_key)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, e.Seq, e.ProjectID, id, start, e.At, kind, model,
		u["input"], u["output"], u["cached"], u["cacheWrite"], u["reasoning"], price["currency"], price["amount"], ms, tool, failed, key)
}

// The trace can draw an inferred interval. Analytics only uses measured samples.
func usageDuration(d object, kind string, at int64) any {
	timing := d.obj("timing")
	start, _ := number(timing["startedAt"])
	finish, _ := number(timing["finishedAt"])
	if start <= 0 {
		return nil
	}
	if kind == "tool" {
		if finish < start {
			return nil
		}
		return int64(finish - start)
	}
	if kind == "research" {
		finish, _ = number(d["answeredAt"])
	} else if finish == 0 {
		finish = float64(at)
	}
	first, _ := number(timing["firstOutputAt"])
	if first < start || first > finish {
		return nil
	}
	return int64(first - start)
}
