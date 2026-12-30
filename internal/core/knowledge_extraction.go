package core

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/daidr/Ariadne/internal/eventstore"
)

// The model receives text and local source numbers, never control over links,
// sharing or project identifiers. Context alone cannot trigger a new fact.
type KnowledgeInput struct {
	key          string
	Seq          int64  `json:"seq"`
	Source       string `json:"source"`
	Author       string `json:"author,omitempty"`
	Title        string `json:"title"`
	Text         string `json:"text"`
	Context      bool   `json:"contextOnly,omitempty"`
	Conversation string `json:"-"`
	URL          string `json:"-"`
	ID           string `json:"-"`
}
type KnowledgeBatch struct {
	Project    string           `json:"-"`
	EnabledSeq int64            `json:"-"`
	Inputs     []KnowledgeInput `json:"inputs"`
	Recent     []string         `json:"recent,omitempty"`
}
type KnowledgeQuote struct {
	Seq   int64  `json:"seq"`
	Quote string `json:"quote"`
}
type KnowledgeFact struct {
	Body     string           `json:"body"`
	Topic    string           `json:"topic"`
	Title    string           `json:"title"`
	Evidence []KnowledgeQuote `json:"evidence"`
}

// Read only the opt-in queue, never the transcript, private prompts or tools.
func (reader Reader) NextKnowledgeBatch(ctx context.Context) (batch KnowledgeBatch, err error) {
	err = reader.snapshot(ctx, func(tx *sql.Tx) error {
		w := &projectionWriter{ctx: ctx, tx: tx}
		now := reader.now()
		first := w.one(`SELECT i.*,s.enabled_seq FROM knowledge_inputs i JOIN knowledge_settings s USING(project_id) WHERE pending=1 AND content!='' AND retry_at<=? AND seq>s.enabled_seq ORDER BY retry_at,seq LIMIT 1`, now)
		if first == nil {
			return w.err
		}
		batch.Project = first.text("project_id")
		batch.EnabledSeq = first.integer("enabled_seq")
		cost := 0
		add := func(row record, contextOnly bool) bool {
			text := row.text("content")
			cost += utf16Length(text)
			if cost > 24000 {
				return false
			}
			var author string
			if row.text("source") == "message" {
				author = w.one(`SELECT author FROM messages WHERE project_id=? AND id=?`, batch.Project, row["source_id"]).text("author")
			}
			batch.Inputs = append(batch.Inputs, KnowledgeInput{key: row.text("key"), Author: author, Seq: row.integer("seq"), Conversation: row.text("conversation"), Source: row.text("source"), Title: row.text("title"), Text: text, Context: contextOnly, URL: row.text("url"), ID: row.text("source_id")})
			return true
		}
		add(first, false)
		conversation := first.text("conversation")
		if conversation != "" && first.text("source") != "pr" {
			for _, r := range w.all(`SELECT * FROM knowledge_inputs WHERE project_id=? AND conversation=? AND content!='' AND seq>? AND seq<? ORDER BY seq DESC LIMIT 4`, batch.Project, conversation, first["enabled_seq"], first["seq"]) {
				if !add(r, true) {
					break
				}
			}
			for _, r := range w.all(`SELECT * FROM knowledge_inputs WHERE project_id=? AND conversation=? AND content!='' AND seq>? AND source NOT IN ('pr','issue') AND retry_at<=? ORDER BY seq LIMIT 5`, batch.Project, conversation, first["seq"], now) {
				if !add(r, !r.flag("pending")) {
					break
				}
			}
		}
		return w.err
	})
	return
}

// Sequence numbers identify immutable inputs. Edits and withdrawals delete
// or invalidate the old row. Re-enabling starts a new window.
func validKnowledgeBatch(w *projectionWriter, batch KnowledgeBatch) bool {
	if len(batch.Inputs) == 0 || w.one(`SELECT 1 FROM knowledge_settings WHERE project_id=? AND enabled_seq=?`, batch.Project, batch.EnabledSeq) == nil {
		return false
	}
	for _, input := range batch.Inputs {
		row := w.one(`SELECT pending FROM knowledge_inputs WHERE project_id=? AND seq=? AND content!='' AND seq>?`, batch.Project, input.Seq, batch.EnabledSeq)
		if row == nil || (!input.Context && !row.flag("pending")) {
			return false
		}
	}
	return true
}

// Refresh after any remote lookups, immediately before constructing the model
// request. Never send a cached list of facts that may since have been forgotten.
func (reader Reader) PrepareKnowledgeBatch(ctx context.Context, batch *KnowledgeBatch) (valid bool, err error) {
	batch.Recent = nil
	err = reader.snapshot(ctx, func(tx *sql.Tx) error {
		w := &projectionWriter{ctx: ctx, tx: tx}
		valid = validKnowledgeBatch(w, *batch)
		if !valid {
			return w.err
		}
		for _, r := range w.all(`SELECT body FROM knowledge WHERE project_id=? AND id LIKE 'fact:%' AND forgotten=0 ORDER BY revision DESC LIMIT 12`, batch.Project) {
			batch.Recent = append(batch.Recent, r.text("body"))
		}
		return w.err
	})
	return
}

// Deferring an unconfigured project only changes its next wake time. Only
// failed tracker or model calls consume the single retry opportunity.
func (repo *Repository) DelayKnowledgeBatch(ctx context.Context, batch KnowledgeBatch, attempted bool) error {
	return repo.Store.Within(ctx, func(tx *eventstore.Transaction) error {
		w := &projectionWriter{ctx: ctx, tx: tx.SQL()}
		var skipped []int64
		for _, input := range batch.Inputs {
			if input.Context {
				continue
			}
			row := w.one(`UPDATE knowledge_inputs SET retry_at=?, failures=failures+?
                WHERE project_id=? AND seq=? AND pending=1 RETURNING failures`, repo.now()+int64(10*time.Minute/time.Millisecond), boolean(attempted), batch.Project, input.Seq)
			if row.integer("failures") >= 2 {
				skipped = append(skipped, input.Seq)
			}
		}
		if w.err != nil || len(skipped) == 0 {
			return w.err
		}
		return appendChanges(tx, batch.Project, []change{{"knowledge.processed", object{"inputs": skipped}}})
	})
}

// Recheck the project switch and all inputs after inference. No stale result
// survives withdrawal, editing, a project deletion or a disable/re-enable.
func (repo *Repository) FinishKnowledgeBatch(ctx context.Context, batch KnowledgeBatch, facts []KnowledgeFact) error {
	return repo.Store.Within(ctx, func(tx *eventstore.Transaction) error {
		w := &projectionWriter{ctx: ctx, tx: tx.SQL()}
		if !validKnowledgeBatch(w, batch) {
			return w.err
		}
		var pending []int64
		inputs := map[int64]KnowledgeInput{}
		for _, input := range batch.Inputs {
			inputs[input.Seq] = input
			if !input.Context {
				pending = append(pending, input.Seq)
			}
		}
		if len(pending) == 0 {
			return nil
		}
		changes := []change{}
		for _, fact := range facts {
			body := strings.TrimSpace(fact.Body)
			if body == "" || utf16Length(body) > 480 || utf16Length(fact.Topic) > 32 || utf16Length(fact.Title) > 80 || len(fact.Evidence) == 0 || len(fact.Evidence) > 6 {
				continue
			}
			valid, primary := true, false
			for i, ref := range fact.Evidence {
				input, ok := inputs[ref.Seq]
				quote := strings.TrimSpace(ref.Quote)
				if !ok || quote == "" || utf16Length(quote) > 480 || !strings.Contains(input.Text, quote) {
					valid = false
					break
				}
				// Reject the entire support group before persisting an extraction
				// event, even when the model paraphrases a forgotten conclusion.
				if w.one(`SELECT 1 FROM knowledge_forgotten_quotes WHERE project_id=? AND digest=?`, batch.Project, knowledgeQuoteKey(input.key, quote)) != nil {
					valid = false
					break
				}
				fact.Evidence[i].Quote = quote
				if !input.Context {
					primary = true
				}
			}
			if !valid || !primary {
				continue
			}
			title := strings.TrimSpace(fact.Title)
			if title == "" {
				title = body
			}
			id := sourceKey("fact", jsLower(strings.TrimRight(strings.Join(strings.Fields(body), " "), "。.!！")))
			changes = append(changes, change{"knowledge.extracted", object{"id": id, "body": body, "topic": strings.TrimSpace(fact.Topic), "title": title, "evidence": fact.Evidence}})
			if len(changes) >= 16 {
				break
			}
		}
		if w.err != nil {
			return w.err
		}
		changes = append(changes, change{"knowledge.processed", object{"inputs": pending}})
		return appendChanges(tx, batch.Project, changes)
	})
}

// Knowledge runs use the project coordinator model outside any conversation turn.
func (repo *Repository) RecordKnowledgeUsage(ctx context.Context, project, model string, usage *TokenUsage) error {
	return repo.Store.Within(ctx, func(tx *eventstore.Transaction) error {
		w := &projectionWriter{ctx: ctx, tx: tx.SQL()}
		p := w.one(`SELECT coordinator_id FROM projects WHERE id=?`, project)
		if p == nil {
			return w.err
		}
		return appendChanges(tx, project, []change{{"knowledge.usage", object{"conversationId": p.text("coordinator_id"), "modelId": model, "usage": usage}}})
	})
}
