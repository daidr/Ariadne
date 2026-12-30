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

func discardKnowledge(w *projectionWriter, project, id string, forgotten bool) {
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
		if d.yes("enabled") {
			w.run(`INSERT OR IGNORE INTO knowledge_settings VALUES (?,?)`, p, e.Seq)
		} else {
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
		// Only automatically synced PRs and issues need a suppression key.
		source := w.one(`SELECT source FROM knowledge WHERE project_id=? AND id=?`, p, d["id"]).text("source")
		discardKnowledge(w, p, d.str("id"), source == "pr" || source == "issue")
		return
	case "artifact.feedback_withdrawn":
		discardKnowledge(w, p, decisionID(), false)
		return
	case "plan.issue_unlinked", "plan.revised":
		for _, k := range w.all(`SELECT id FROM knowledge k WHERE k.project_id=? AND k.source='issue' AND k.forgotten=0 AND NOT EXISTS (SELECT 1 FROM plan_node_issues i WHERE i.project_id=k.project_id AND i.url=k.url)`, p) {
			discardKnowledge(w, p, k.text("id"), false)
		}
		return
	case "artifact.feedback":
		if !d.yes("explicitSubmission") {
			return
		}
		fallthrough
	case "pull_request.synced", "plan.issue_linked", "knowledge.finalized":
		if w.one(`SELECT 1 FROM knowledge_settings WHERE project_id=? AND enabled_seq<?`, p, e.Seq) == nil {
			return
		}
	case "knowledge.created", "knowledge.converted":
	default:
		return
	}
	k := KnowledgeItem{}
	switch e.Type {
	case "knowledge.created":
		k = KnowledgeItem{Source: "note", ID: d.str("id"), Title: d.str("title"), Body: d.str("body"), Topic: d.str("topic")}
	case "knowledge.converted":
		k = KnowledgeItem{Source: "memory", ID: e.ID, SourceID: d.str("memoryId"), Title: textutil.HeadUnits(d.str("body"), 72), Body: d.str("body"), Topic: d.str("topic")}
	case "pull_request.synced", "plan.issue_linked":
		target := d
		k.Source = "pr"
		if e.Type == "plan.issue_linked" {
			target = d.obj("issue")
			k.Source = "issue"
			// Upserts retain the original link sequence, including after a retry.
			if w.one(`SELECT 1 FROM plan_node_issues i JOIN knowledge_settings s ON s.project_id=i.project_id
                WHERE i.project_id=? AND i.node_id=? AND i.tracker=? AND i.number=? AND i.seq>s.enabled_seq`, p, d["nodeId"], target["tracker"], target["number"]) == nil {
				return
			}
		}
		k.URL = target.str("url")
		if k.URL == "" {
			return
		}
		k.ID = sourceKey(k.Source, k.URL)
		if k.Source == "pr" && beforePR.str("url") == k.URL && w.one(`SELECT 1 FROM knowledge WHERE project_id=? AND id=?`, p, k.ID) == nil {
			return
		}
		k.Title = fmt.Sprintf("#%v %s", target["number"], target.str("title"))
		k.Body = target.str("state")
	case "knowledge.finalized", "artifact.feedback":
		k.SourceID = d.str("artifactId")
		a := w.one(`SELECT kind,version,title,content FROM artifacts WHERE project_id=? AND id=? AND version=?`, p, k.SourceID, d["version"])
		if a == nil {
			return
		}
		k.Title = a.text("title")
		k.SourceVersion = a.integer("version")
		if e.Type == "knowledge.finalized" {
			k.Source = "artifact"
			k.ID = sourceKey(k.Source, fmt.Sprint(k.SourceID, "/", k.SourceVersion))
			k.Body = searchText(a.text("kind"), a.text("content"))
		} else {
			k.Source = "decision"
			k.ID = decisionID()
			k.Body = confirmedAnswers(d)
			if k.Body == "" {
				return
			}
		}
	}
	k.Body = textutil.HeadUnits(k.Body, 4000)
	if k.Topic == "" {
		k.Topic = KnowledgeTopic(k.Title + "\n" + k.Body)
	}
	old := w.one(`SELECT forgotten,title,body FROM knowledge WHERE project_id=? AND id=?`, p, k.ID)
	if old != nil {
		if old.flag("forgotten") || old.text("title") == k.Title && old.text("body") == k.Body {
			return
		}
		// The user shared the earlier text, not future edits to the source.
		discardKnowledge(w, p, k.ID, false)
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
