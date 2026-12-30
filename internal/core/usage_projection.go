package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/daidr/Ariadne/internal/eventstore"
)

// Only the upgrade walks history. In particular do not sort or buffer tool outputs
// in a temporary B-tree. Both upgrade and live projection consume sequence order.
func backfillUsage(ctx context.Context, tx *sql.Tx) error {
	w := &projectionWriter{ctx: ctx, tx: tx}
	w.run("DELETE FROM usage_tool_calls")
	w.run("DELETE FROM usage_activity")
	w.run("DELETE FROM usage_turns")
	if w.err != nil {
		return w.err
	}
	rows, err := tx.QueryContext(ctx, `SELECT seq, project_id, type, at, data FROM events NOT INDEXED
 WHERE type IN ('turn.started','turn.finished','turn.step','research.step','search.answered','knowledge.usage',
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
		ended := w.one(`UPDATE usage_turns SET end_seq=? WHERE seq=(SELECT seq FROM usage_turns WHERE project_id=? AND conversation_id=? ORDER BY seq DESC LIMIT 1)
 AND end_seq IS NULL AND (turn_id=?4 OR ?4='') RETURNING seq`, e.Seq, e.ProjectID, id, d.str("turnId"))
		if ended != nil {
			w.run("DELETE FROM usage_tool_calls WHERE turn_seq=?", ended["seq"])
			if d.str("outcome") == "failed" {
				w.run(`INSERT INTO usage_activity(seq,project_id,conversation_id,turn_seq,at,kind,model)
 VALUES(?,?,?,?,?,'turn_failed','')`, e.Seq, e.ProjectID, id, ended["seq"], e.At)
			}
		}
		return
	case "turn.step":
		kind = "step"
	case "research.step":
		kind = "research"
	case "knowledge.usage":
		kind = "knowledge"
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
	if kind != "knowledge" && !turn.present("end_seq") && (d.str("turnId") == "" || d.str("turnId") == turn.text("turn_id")) {
		start = turn["seq"]
	}
	var key, tool, failed, ms any
	var model string
	u := d.obj("usage")
	switch kind {
	case "tool":
		u = nil
		tool, failed = d.str("name"), boolean(d.yes("isError"))
		parent := w.one(`SELECT a.seq,a.model FROM usage_tool_calls c JOIN usage_activity a ON a.seq=c.step_seq
 WHERE c.turn_seq=? AND c.call_id=?`, start, d.str("toolCallId"))
		if parent != nil && d.str("toolCallId") != "" {
			model = parent.text("model")
			key = strconv.FormatInt(parent.integer("seq"), 10) + ":" + d.str("toolCallId")
		}
		ms = usageDuration(d, kind, e.At)
	case "retry":
		u = nil
		// Retry trace items carry their original timestamp but no sequence.
		key = "retry:" + strconv.FormatInt(e.At, 10)
	case "knowledge":
		model = d.str("modelId")
	case "search":
		model = d.str("modelId") // Search has no separate trace row.
		if _, current := d["modelId"]; !current {
			// Legacy searches recorded the display label and always wrote zero for
			// absent cache counters. Only positive historical counters are conclusive.
			model = d.str("model")
			if i := strings.LastIndex(model, " / "); i >= 0 {
				model = model[i+3:]
			}
			u = maps.Clone(u)
			for _, field := range []string{"cached", "cacheWrite"} {
				if n, _ := number(u[field]); n == 0 {
					delete(u, field)
				}
			}
		}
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
	input, output := u["input"], u["output"]
	if u.yes("missingInput") {
		input = nil
	}
	if u.yes("missingOutput") {
		output = nil
	}
	price := u.obj("cost")
	w.run(`INSERT INTO usage_activity(seq,project_id,conversation_id,turn_seq,at,kind,model,
 input,output,cached,cache_write,reasoning,currency,amount,duration_ms,tool,failed,trace_key,missing_cache,partial_usage)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, e.Seq, e.ProjectID, id, start, e.At, kind, model,
		input, output, u["cached"], u["cacheWrite"], u["reasoning"], price["currency"], price["amount"], ms, tool, failed, key,
		boolean(u.yes("missingCache")), boolean(u.yes("partialUsage")))
	if kind == "step" && start != nil {
		// Use the step already decoded by the projection. Insert just the IDs in a
		// single statement. A reused ID belongs to the most recent initiating step.
		calls, _ := d["toolCalls"].([]any)
		ids := make([]string, 0, len(calls))
		for _, call := range calls {
			if id := asObject(call).str("id"); id != "" {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			w.run(`INSERT OR REPLACE INTO usage_tool_calls(turn_seq,call_id,step_seq)
 SELECT ?,value,? FROM json_each(?)`, start, e.Seq, encoded(ids))
		}
	}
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
