package core

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/textutil"
)

// KnowledgeItem is a reference, never a standing instruction. Only the owner
// gets the source locator and sharing list. Entries are keyed by (project, id).
type KnowledgeEvidence struct {
	Source       string `json:"source"`
	SourceID     string `json:"sourceId"`
	Version      int64  `json:"version"`
	Title        string `json:"title"`
	Conversation string `json:"conversation"`
	URL          string `json:"url"`
	Quote        string `json:"quote"`
}

type KnowledgeItem struct {
	Evidence      []KnowledgeEvidence `json:"evidence,omitempty"`
	ProjectID     string              `json:"projectId"`
	ID            string              `json:"id"`
	Topic         string              `json:"topic"`
	Title         string              `json:"title"`
	Body          string              `json:"body"`
	Source        string              `json:"source"`
	SourceID      string              `json:"sourceId,omitempty"`
	SourceVersion int64               `json:"sourceVersion,omitempty"`
	URL           string              `json:"url,omitempty"`
	Revision      int64               `json:"revision"`
	UpdatedAt     int64               `json:"updatedAt"`
	Recipients    []string            `json:"recipients,omitempty"`
}

// Use the same local classification for previews and writes. Explicit headings
// (e.g. “代码评审：…”) take precedence. No private data is sent to a provider.
func KnowledgeTopic(text string) string {
	text = strings.TrimSpace(text)
	if i := strings.IndexAny(text, "：:\n"); i > 0 && text[i] != '\n' && !strings.HasPrefix(text[i:], "://") {
		heading := strings.TrimSpace(text[:i])
		if n := utf16Length(heading); n >= 2 && n <= 24 {
			return heading
		}
	}
	folded := jsLower(text)
	for _, group := range []struct {
		topic string
		words []string
	}{
		{"design", []string{"交互", "界面", "样式", "布局", "douui", "dou-ui", "视觉", "设计"}},
		{"delivery", []string{"测试", "构建", "合并", "发布", "评审", "部署", "release", "build", "test"}},
		{"collaboration", []string{"协调器", "讨论串", "委派", "协作", "审批"}},
		{"engineering", []string{"接口", "数据", "模型", "后端", "前端", "代码", "api", "sql"}},
		{"preference", []string{"偏好", "回复", "总是", "请用", "语言", "prefer"}},
	} {
		for _, word := range group.words {
			if strings.Contains(folded, word) {
				return group.topic
			}
		}
	}
	return "other"
}

func knowledgeFromRow(r record) KnowledgeItem {
	return KnowledgeItem{ProjectID: r.text("project_id"), ID: r.text("id"), Title: r.text("title"), Body: r.text("body"), Topic: r.text("topic"), Source: r.text("source"), SourceID: r.text("source_id"), SourceVersion: r.integer("source_version"), URL: r.text("url"), Revision: r.integer("revision"), UpdatedAt: r.integer("updated_at")}
}

// SearchKnowledge is the only read path exposed to agents. Never fall back to
// the personal view for a missing project. Filter before matching or limiting.
func (reader Reader) SearchKnowledge(ctx context.Context, projectID, query string) ([]KnowledgeItem, error) {
	if projectID == "" || strings.TrimSpace(query) == "" || utf16Length(query) > 200 {
		return nil, badInput("knowledge query")
	}
	return reader.knowledge(ctx, projectID, "", query, 0, 8)
}

// ListKnowledge is for the signed-in user's library, not for model tools.
func (reader Reader) ListKnowledge(ctx context.Context, filter, query string, before int64) ([]KnowledgeItem, error) {
	if before < 0 || utf16Length(query) > 200 {
		return nil, badInput("knowledge query")
	}
	return reader.knowledge(ctx, "", filter, query, before, 100)
}

func (reader Reader) knowledge(ctx context.Context, caller, filter, query string, before int64, limit int) (items []KnowledgeItem, err error) {
	items = []KnowledgeItem{}
	err = reader.snapshot(ctx, func(tx *sql.Tx) error {
		where := []string{"k.forgotten = 0"}
		args := []any{}
		if caller != "" {
			where = append(where, `EXISTS (SELECT 1 FROM projects WHERE id=?) AND (k.project_id=? OR EXISTS (
    SELECT 1 FROM knowledge_shares s WHERE s.recipient=? AND s.project_id=k.project_id AND s.id=k.id))`)
			args = append(args, caller, caller, caller)
		} else if filter != "" {
			where = append(where, "k.project_id=?")
			args = append(args, filter)
		}
		if before != 0 {
			where = append(where, "k.revision < ?")
			args = append(args, before)
		}
		for _, term := range searchTerms(query) {
			if caller != "" {
				where = append(where, `instr(k.search_text, ?) > 0`)
			} else {
				where = append(where, `instr(k.search_text || ' ' || lower(k.url), ?) > 0`)
			}
			args = append(args, jsLower(term))
		}
		fields := "k.*"
		if caller == "" {
			fields += `,(SELECT json_group_array(s.recipient) FROM knowledge_shares s JOIN projects p ON p.id=s.recipient WHERE s.project_id=k.project_id AND s.id=k.id) AS recipients`
		}
		rows, err := records(ctx, tx, "SELECT "+fields+" FROM knowledge k WHERE "+strings.Join(where, " AND ")+" ORDER BY k.revision DESC LIMIT ?", append(args, limit)...)
		if err != nil {
			return err
		}
		for _, r := range rows {
			v := knowledgeFromRow(r)
			if caller != "" {
				if v.ProjectID != caller {
					v = KnowledgeItem{Source: "shared", Title: v.Title, Body: v.Body, Topic: v.Topic}
				}
				v.Body = knowledgeExcerpt(v.Body, query)
			} else {
				values, err := r.json("recipients", nil)
				if err != nil {
					return err
				}
				ids, _ := values.([]any)
				for _, id := range ids {
					v.Recipients = append(v.Recipients, id.(string))
				}
			}
			if v.ProjectID != "" && strings.HasPrefix(v.ID, "fact:") {
				evidence, err := records(ctx, tx, `SELECT DISTINCT e.seq,CASE WHEN i.source!='message' THEN i.source WHEN m.author='user' THEN 'user'
     WHEN i.conversation=p.coordinator_id THEN 'coordinator' ELSE 'thread' END AS source,
     i.source_id,i.title,i.version,i.conversation,i.url,e.quote
     FROM knowledge_evidence e JOIN knowledge_inputs i ON i.seq=e.seq AND i.project_id=e.project_id
     JOIN projects p ON i.project_id=p.id LEFT JOIN messages m ON i.source='message' AND m.project_id=p.id AND m.id=i.source_id
     WHERE e.project_id=? AND e.id=? ORDER BY e.seq LIMIT 12`, v.ProjectID, v.ID)
				if err != nil {
					return err
				}
				for _, r := range evidence {
					v.Evidence = append(v.Evidence, KnowledgeEvidence{Source: r.text("source"), SourceID: r.text("source_id"), Version: r.integer("version"), Title: r.text("title"), Conversation: r.text("conversation"), URL: r.text("url"), Quote: r.text("quote")})
				}
			}
			items = append(items, v)
		}
		return nil
	})
	return
}

func (reader Reader) KnowledgeProjects(ctx context.Context) ([]string, error) {
	rows, err := records(ctx, reader.DB, "SELECT project_id FROM knowledge_settings ORDER BY project_id")
	if err != nil {
		return nil, err
	}
	result := []string{}
	for _, r := range rows {
		result = append(result, r.text("project_id"))
	}
	return result, nil
}

// Changes are user-only. Conversion checks the exact preview inside the same
// transaction as the memory removal. A stale preview cannot remove a newer rule.
type KnowledgeChange struct {
	Action, ID, Title, Body, Recipient string
	Revision                           int64
	Enabled                            bool
}

func (repo *Repository) ChangeKnowledge(ctx context.Context, projectID string, input KnowledgeChange) error {
	return repo.Store.Within(ctx, func(tx *eventstore.Transaction) error {
		w := &projectionWriter{ctx: ctx, tx: tx.SQL()}
		if w.one("SELECT 1 FROM projects WHERE id=?", projectID) == nil {
			if w.err != nil {
				return w.err
			}
			return domainerr.NotFound(projectID)
		}
		emit := func(kind string, data object) error {
			if w.err != nil {
				return w.err
			}
			return appendChanges(tx, projectID, []change{{kind, data}})
		}
		switch input.Action {
		case "configure":
			return emit("knowledge.configured", object{"enabled": input.Enabled, "ai": true})
		case "create":
			body, title := strings.TrimSpace(input.Body), strings.TrimSpace(input.Title)
			if body == "" || utf16Length(body) > 4000 || utf16Length(title) > 160 {
				return badInput("knowledge text")
			}
			if title == "" {
				title = textutil.HeadUnits(strings.SplitN(body, "\n", 2)[0], 72)
			}
			if w.one(`SELECT 1 FROM knowledge WHERE project_id=? AND source='note' AND title=? AND body=? AND forgotten=0`, projectID, title, body) != nil {
				return nil
			}
			id, err := newID("kn")
			if err != nil {
				return err
			}
			return emit("knowledge.created", object{"id": id, "title": title, "body": body, "topic": KnowledgeTopic(title + "\n" + body)})
		case "convert":
			old := w.one(`SELECT text FROM memories WHERE project_id=? AND id=?`, projectID, input.ID)
			if w.err != nil {
				return w.err
			}
			if old == nil || old.text("text") != input.Body {
				return domainerr.NotFound(input.ID)
			}
			if err := emit("knowledge.converted", object{"memoryId": input.ID, "body": input.Body, "topic": KnowledgeTopic(input.Body)}); err != nil {
				return err
			}
			return removeMemory(ctx, tx, projectID, input.ID, "user", "")
		case "finalize":
			a := w.one(`SELECT version FROM artifacts WHERE project_id=? AND id=? AND EXISTS (SELECT 1 FROM knowledge_settings WHERE project_id=?)`, projectID, input.ID, projectID)
			if w.err != nil {
				return w.err
			}
			if a == nil || a.integer("version") != input.Revision {
				return domainerr.NotFound(input.ID)
			}
			return emit("knowledge.finalized", object{"artifactId": input.ID, "version": input.Revision})
		}
		row := w.one(`SELECT * FROM knowledge WHERE project_id=? AND id=? AND revision=? AND forgotten=0`, projectID, input.ID, input.Revision)
		if w.err != nil {
			return w.err
		}
		if row == nil {
			return domainerr.NotFound(input.ID)
		}
		switch input.Action {
		case "share":
			if input.Recipient == projectID || w.one(`SELECT 1 FROM projects WHERE id=?`, input.Recipient) == nil {
				if w.err != nil {
					return w.err
				}
				return domainerr.NotFound(input.Recipient)
			}
			return emit("knowledge.shared", object{"id": input.ID, "recipient": input.Recipient, "enabled": input.Enabled})
		case "restore":
			if row.text("source") != "memory" {
				return badInput("knowledge source")
			}
			if _, err := saveMemory(ctx, tx, projectID, MemoryChange{Text: row.text("body"), Author: "user"}); err != nil {
				return err
			}
		case "forget":
		default:
			return badInput("knowledge action")
		}
		return emit("knowledge.forgotten", object{"id": input.ID})
	})
}

// PreviewKnowledge never changes the instructions that conversations receive.
func (reader Reader) PreviewKnowledge(ctx context.Context, projectID string) ([]KnowledgeItem, error) {
	rows, err := records(ctx, reader.DB, `SELECT project_id,id,text,updated_at FROM memories WHERE (?='' OR project_id=?) ORDER BY project_id,created_at,id`, projectID, projectID)
	if err != nil {
		return nil, err
	}
	items := make([]KnowledgeItem, 0, len(rows))
	for _, r := range rows {
		body := r.text("text")
		items = append(items, KnowledgeItem{ProjectID: r.text("project_id"), ID: r.text("id"), Source: "memory", Title: textutil.HeadUnits(body, 72), Body: body, Topic: KnowledgeTopic(body), UpdatedAt: r.integer("updated_at")})
	}
	return items, nil
}

func InstructionKnowledge(body, query string) (KnowledgeItem, bool) {
	topic := KnowledgeTopic(body)
	searchable := jsLower(topic + " " + body)
	for _, term := range searchTerms(query) {
		if !strings.Contains(searchable, jsLower(term)) {
			return KnowledgeItem{}, false
		}
	}
	return KnowledgeItem{Source: "instruction", Title: textutil.HeadUnits(body, 72), Topic: topic, Body: body}, true
}

// Reserve some context per matching term, then coalesce overlapping windows.
func knowledgeExcerpt(body, query string) string {
	const limit = 800
	size := utf16Length(body)
	if size <= limit {
		return body
	}
	folded := jsLower(body)
	type match struct{ at, length int }
	var hits []match
	for _, term := range searchTerms(query) {
		if pos := strings.Index(folded, jsLower(term)); pos >= 0 {
			hits = append(hits, match{utf16Length(folded[:pos]), utf16Length(term)})
		}
	}
	if len(hits) == 0 {
		return textutil.HeadUnits(body, limit)
	}
	slices.SortFunc(hits, func(a, b match) int { return a.at - b.at })
	width := (limit - utf16Length(query) - len(hits) - 1) / len(hits)
	var out strings.Builder
	end := 0
	for _, hit := range hits {
		start := max(0, hit.at-width/3)
		next := max(end, min(size, start+width+hit.length))
		if start > end {
			out.WriteString("…")
		}
		out.WriteString(utf16Slice(body, max(start, end), next))
		end = next
	}
	if end < size {
		out.WriteString("…")
	}
	return out.String()
}
