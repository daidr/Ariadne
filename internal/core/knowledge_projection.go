package core

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/textutil"
)

// A source key is stable across syncs. Retaining its digest lets us suppress a
// forgotten source without keeping its URL or text in the search projection.
func sourceKey(kind string, ref any) string {
	return fmt.Sprintf("%s:%x", kind, sha256.Sum256([]byte(fmt.Sprint(ref))))
}

// The source key is stable across PR status updates, unlike the input seq or
// the wording chosen by the model. Never suppress a quote from another source.
func knowledgeQuoteKey(source, quote string) string {
	return sourceKey("quote", source+"\n"+strings.Join(strings.Fields(quote), " "))
}

func discardKnowledge(w *projectionWriter, project, id string, forgotten bool) {
	w.run(`DELETE FROM knowledge_evidence WHERE project_id=? AND id=?`, project, id)
	w.run(`DELETE FROM knowledge_shares WHERE project_id=? AND id=?`, project, id)
	if forgotten {
		w.run(`UPDATE knowledge SET forgotten=1,source_id='',source_version=0,url='',title='',body='',topic='',search_text='' WHERE project_id=? AND id=?`, project, id)
	} else {
		w.run(`DELETE FROM knowledge WHERE project_id=? AND id=? AND forgotten=0`, project, id)
	}
}

func knowledgeEvent(w *projectionWriter, e eventstore.Event, d, beforePR object) {
	p := e.ProjectID
	decisionID := func() string { return sourceKey("decision", fmt.Sprint(d.str("artifactId"), "/", d["round"])) }
	switch e.Type {
	case "knowledge.configured":
		if d.yes("enabled") && d.yes("ai") {
			w.run(`INSERT OR IGNORE INTO knowledge_settings VALUES (?,?)`, p, e.Seq)
		} else {
			w.run(`UPDATE knowledge_inputs SET pending=0 WHERE project_id=?`, p)
			w.run(`DELETE FROM knowledge_settings WHERE project_id=?`, p)
		}
		return
	case "knowledge.shared":
		if d.yes("enabled") {
			w.run(`INSERT OR IGNORE INTO knowledge_shares SELECT project_id,id,? FROM knowledge WHERE project_id=? AND id=? AND forgotten=0 AND EXISTS (SELECT 1 FROM projects WHERE id=?)`, d["recipient"], p, d["id"], d["recipient"])
		} else {
			w.run(`DELETE FROM knowledge_shares WHERE project_id=? AND id=? AND recipient=?`, p, d["id"], d["recipient"])
		}
		w.run(`UPDATE knowledge SET revision=? WHERE project_id=? AND id=?`, e.Seq, p, d["id"])
		return
	case "knowledge.forgotten":
		// Forget the quoted passages independently of other facts from this source.
		for _, row := range w.all(`SELECT DISTINCT i.key,e.quote FROM knowledge_evidence e
           JOIN knowledge_inputs i USING(project_id,seq) WHERE e.project_id=? AND e.id=?`, p, d["id"]) {
			w.run(`INSERT OR IGNORE INTO knowledge_forgotten_quotes(project_id,digest) VALUES (?,?)`, p, knowledgeQuoteKey(row.text("key"), row.text("quote")))
		}
		w.run(`UPDATE knowledge_inputs SET content='' WHERE project_id=? AND seq IN (SELECT seq FROM knowledge_evidence WHERE project_id=? AND id=?)`, p, p, d["id"])
		discardKnowledge(w, p, d.str("id"), strings.HasPrefix(d.str("id"), "fact:"))
		return
	case "knowledge.processed":
		for _, seq := range array(d, "inputs") {
			w.run(`UPDATE knowledge_inputs SET pending=0 WHERE project_id=? AND seq=?`, p, seq)
		}
		return
	case "artifact.feedback_withdrawn":
		removeKnowledgeInput(w, p, decisionID())
		return
	case "plan.issue_unlinked", "plan.revised":
		for _, row := range w.all(`SELECT key FROM knowledge_inputs k WHERE k.project_id=? AND source='issue' AND NOT EXISTS (SELECT 1 FROM plan_node_issues i WHERE i.project_id=k.project_id AND i.url=k.url)`, p) {
			removeKnowledgeInput(w, p, row.text("key"))
		}
		return
	case "knowledge.created", "knowledge.converted", "knowledge.extracted":
	case "message.posted", "message.edited", "attention.answered", "artifact.commented", "review.submitted", "pull_request.synced", "plan.issue_linked", "knowledge.finalized", "artifact.feedback":
		queueKnowledgeInput(w, e, d, beforePR)
		return
	default:
		return
	}
	k := KnowledgeItem{}
	switch e.Type {
	case "knowledge.created":
		k = KnowledgeItem{Source: "note", ID: d.str("id"), Title: d.str("title"), Body: d.str("body"), Topic: d.str("topic")}
	case "knowledge.converted":
		k = KnowledgeItem{Source: "memory", ID: e.ID, SourceID: d.str("memoryId"), Title: textutil.HeadUnits(d.str("body"), 72), Body: d.str("body"), Topic: d.str("topic")}
	case "knowledge.extracted":
		if w.one(`SELECT 1 FROM knowledge WHERE project_id=? AND id=? AND forgotten=1`, p, d["id"]) != nil {
			return
		}
		k = KnowledgeItem{ID: d.str("id"), Title: d.str("title"), Body: d.str("body"), Topic: d.str("topic")}
		for _, ref := range objects(d["evidence"]) {
			r := w.one(`SELECT * FROM knowledge_inputs WHERE project_id=? AND seq=?`, p, ref["seq"])
			if r == nil {
				return
			}
			if k.Source == "" {
				k.Source = r.text("source")
				k.SourceID = r.text("source_id")
				k.SourceVersion = r.integer("version")
				k.URL = r.text("url")
			}
			w.run(`INSERT OR IGNORE INTO knowledge_evidence VALUES (?,?,?,?,?)`, p, k.ID, e.Seq, r["seq"], ref["quote"])
		}
		if k.Source == "" {
			return
		}
	}
	k.Body = textutil.HeadUnits(k.Body, 4000)
	if k.Topic == "" {
		k.Topic = KnowledgeTopic(k.Title + "\n" + k.Body)
	}
	if w.one(`SELECT 1 FROM knowledge WHERE project_id=? AND id=?`, p, k.ID) != nil {
		return
	}
	index := jsLower(strings.Join([]string{k.Title, k.Body, k.Topic}, " "))
	w.run(`INSERT INTO knowledge(project_id,id,source,source_id,source_version,title,body,topic,url,revision,updated_at,search_text) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, p, k.ID, k.Source, k.SourceID, k.SourceVersion, k.Title, k.Body, k.Topic, k.URL, e.Seq, e.At, index)
}

// Only structured answers count. Comments, edits and unselected options aren't decisions.
func confirmedAnswers(d object) string {
	var lines []string
	for _, raw := range array(d, "items") {
		item := asObject(raw)
		switch item.str("kind") {
		case "choice":
			for _, v := range array(item, "chosen") {
				c := asObject(v)
				if title := c.str("title"); title != "" && d.obj("changedGroups").yes(c.str("group")) {
					lines = append(lines, c.str("groupTitle")+"："+title)
				}
			}
		case "answer":
			for _, v := range array(item, "answers") {
				a := asObject(v)
				var selected []string
				for _, value := range array(a, "values") {
					if s, ok := value.(string); ok && s != "" {
						selected = append(selected, s)
					}
				}
				if note := a.str("note"); note != "" {
					selected = append(selected, note)
				}
				if len(selected) > 0 {
					lines = append(lines, a.str("question")+"："+strings.Join(selected, " / "))
				}
			}
		}
	}
	return strings.Join(lines, "\n")
}
