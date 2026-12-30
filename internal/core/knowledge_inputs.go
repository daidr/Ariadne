package core

import (
	"fmt"
	"strings"

	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/textutil"
)

// A single extraction can need several quotes together. Drop each affected
// group atomically, preserving shares only if an independent group survives.
func removeKnowledgeInput(w *projectionWriter, p, key string) {
	source := w.one(`DELETE FROM knowledge_inputs WHERE project_id=? AND key=? RETURNING seq`, p, key)
	if source == nil {
		return
	}
	groups := w.all(`SELECT DISTINCT id,group_seq FROM knowledge_evidence WHERE project_id=? AND seq=?`, p, source["seq"])
	for _, group := range groups {
		id := group.text("id")
		w.run(`DELETE FROM knowledge_evidence WHERE project_id=? AND id=? AND group_seq=?`, p, id, group["group_seq"])
		next := w.one(`SELECT i.source,i.source_id,i.version,i.url FROM knowledge_evidence e
           JOIN knowledge_inputs i USING(project_id,seq) WHERE e.project_id=? AND e.id=? ORDER BY e.group_seq,e.seq LIMIT 1`, p, id)
		if next == nil {
			discardKnowledge(w, p, id, false)
		} else {
			w.run(`UPDATE knowledge SET source=?,source_id=?,source_version=?,url=? WHERE project_id=? AND id=?`, next["source"], next["source_id"], next["version"], next["url"], p, id)
		}
	}
}

func queueKnowledgeInput(w *projectionWriter, e eventstore.Event, d, beforePR object) {
	p := e.ProjectID
	if e.Type == "artifact.feedback" && !d.yes("explicitSubmission") {
		return
	}
	if e.Type == "message.edited" {
		removeKnowledgeInput(w, p, sourceKey("message", d["messageId"]))
	}
	if e.Type == "artifact.commented" {
		a := d.obj("action")
		switch a.str("type") {
		case "remove":
			for _, r := range w.all(`SELECT key FROM knowledge_inputs WHERE project_id=? AND source='comment' AND conversation=?`, p, a["threadId"]) {
				removeKnowledgeInput(w, p, r.text("key"))
			}
			return
		case "delete", "edit":
			removeKnowledgeInput(w, p, sourceKey("comment", a["commentId"]))
			if a.str("type") == "delete" {
				return
			}
		case "create", "reply":
		default:
			return
		}
	}
	setting := w.one(`SELECT enabled_seq FROM knowledge_settings WHERE project_id=? AND enabled_seq<?`, p, e.Seq)
	// An update invalidates the old evidence even if collection was disabled
	// or a sibling conclusion from this PR was forgotten. Never reuse the
	// cleared text, or enqueue an older link under a new opt-in window.
	if e.Type == "pull_request.synced" && beforePR.str("url") == d.str("url") {
		if beforePR.str("title") == d.str("title") && beforePR.str("state") == d.str("state") {
			return
		}
		key := sourceKey("pr", d.str("url"))
		old := w.one(`SELECT seq,content,EXISTS (SELECT 1 FROM knowledge_evidence e WHERE e.project_id=i.project_id AND e.seq=i.seq) AS supported FROM knowledge_inputs i WHERE project_id=? AND key=?`, p, key)
		if old == nil {
			return
		}
		removeKnowledgeInput(w, p, key)
		if (old.text("content") == "" && !old.flag("supported")) || old.integer("seq") <= setting.integer("enabled_seq") {
			return
		}
	}
	if setting == nil {
		return
	}
	var key, kind, id, conversation, title, url, body string
	var version int64
	pending := 1
	switch e.Type {
	case "message.posted":
		if d.str("kind") != "chat" {
			return
		}
		kind, id, conversation, body = "message", d.str("messageId"), d.str("conversationId"), d.str("content")
		if d.str("author") != "user" {
			pending = 0
		}
		for _, c := range objects(d["comments"]) {
			body += "\n" + c.str("path") + "\n" + c.str("body")
		}
	case "attention.answered":
		r := w.one(`SELECT conversation_id,message_id,block FROM attentions WHERE project_id=? AND id=? AND message_id IS NOT NULL AND purpose IS NULL`, p, d["attentionId"])
		if r == nil {
			return
		}
		kind, id, conversation = "answer", r.text("message_id"), r.text("conversation_id")
		block, answer := asObject(w.parsed(r, "block", nil)), d.obj("answer")
		switch answer.str("type") {
		case "choice":
			n, _ := number(answer["choice"])
			choices := objects(block["options"])
			if n < 0 || int(n) >= len(choices) {
				return
			}
			choice := choices[int(n)]
			body = block.str("question") + "\n" + choice.str("label") + "\n" + choice.str("consequence")
		case "form":
			var lines []string
			for _, field := range objects(block["fields"]) {
				value := answer.obj("values")[field.str("key")]
				if value == nil {
					continue
				}
				label := fmt.Sprint(value)
				if kind := field.str("kind"); kind == "select" || kind == "multiselect" {
					selected := []any{value}
					if kind == "multiselect" {
						selected, _ = listValue(value)
					}
					var labels []string
					for _, v := range selected {
						for _, option := range fieldOptions(field) {
							if option.str("value") == v {
								labels = append(labels, option.str("label"))
								break
							}
						}
					}
					label = strings.Join(labels, " / ")
				}
				if label != "" {
					lines = append(lines, field.str("label")+"："+label)
				}
			}
			if len(lines) == 0 {
				return
			}
			body = strings.TrimSpace(block.str("title")+"\n"+block.str("description")) + "\n" + strings.Join(lines, "\n")
		case "confirm":
			if !answer.yes("approved") {
				return
			}
			body = block.str("title") + "\n" + block.str("description")
		}
	case "review.submitted":
		kind, id, conversation = "review", d.str("threadId"), d.str("threadId")
		body = d.str("summary")
		pending = 0
		for _, c := range objects(d["comments"]) {
			body += "\n" + c.str("path") + "\n" + c.str("body")
		}
		key = sourceKey(kind, e.Seq)
	case "pull_request.synced", "plan.issue_linked":
		target := d
		kind = "pr"
		conversation = d.str("threadId")
		if e.Type == "plan.issue_linked" {
			kind = "issue"
			target = d.obj("issue")
			if w.one(`SELECT 1 FROM plan_node_issues WHERE project_id=? AND node_id=? AND tracker=? AND number=? AND seq=?`, p, d["nodeId"], target["tracker"], target["number"], e.Seq) == nil {
				return
			}
		}
		url = target.str("url")
		if url == "" {
			return
		}
		key = sourceKey(kind, url)
		id = fmt.Sprint(target["number"])
		title = "#" + id + " " + target.str("title")
		body = target.str("title") + "\n" + target.str("state")
	case "knowledge.finalized", "artifact.feedback", "artifact.commented":
		id = d.str("artifactId")
		a := w.one(`SELECT kind,version,title,content FROM artifacts WHERE project_id=? AND id=?`, p, id)
		if a == nil {
			return
		}
		title, version = a.text("title"), a.integer("version")
		if e.Type != "artifact.commented" && version != record(d).integer("version") {
			return
		}
		switch e.Type {
		case "knowledge.finalized":
			kind = "artifact"
			key = sourceKey(kind, fmt.Sprint(id, "/", version))
			// A fresh explicit submission may replace a cancelled or exhausted
			// attempt, never one in flight or already backing a conclusion.
			w.run(`DELETE FROM knowledge_inputs WHERE project_id=? AND key=? AND pending=0 AND content!=''
               AND NOT EXISTS (SELECT 1 FROM knowledge_evidence e WHERE e.project_id=knowledge_inputs.project_id AND e.seq=knowledge_inputs.seq)`, p, key)
			body = searchText(a.text("kind"), a.text("content"))
		case "artifact.feedback":
			kind = "decision"
			key = sourceKey(kind, fmt.Sprint(id, "/", d["round"]))
			body = confirmedAnswers(d)
		case "artifact.commented":
			action := d.obj("action")
			kind = "comment"
			key = sourceKey(kind, action["commentId"])
			conversation = action.str("threadId")
			body = action.str("body")
			if d.str("by") != "user" {
				pending = 0
			}
		}
	default:
		return
	}
	if strings.TrimSpace(body) == "" {
		return
	}
	if key == "" {
		key = sourceKey(kind, id)
	}
	if title == "" {
		title = w.one(`SELECT title FROM threads WHERE project_id=? AND id=?`, p, conversation).text("title")
	}
	w.run(`INSERT OR IGNORE INTO knowledge_inputs(project_id,key,seq,source,source_id,version,conversation,title,url,content,pending) VALUES (?,?,?,?,?,?,?,?,?,?,?)`, p, key, e.Seq, kind, id, version, conversation, title, url, textutil.HeadUnits(body, 16000), pending)
}
