package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/daidr/Ariadne/internal/eventstore"
)

type knowledgeFixture struct {
	*testing.T
	*Repository
}

func newKnowledgeFixture(t *testing.T) knowledgeFixture {
	t.Helper()
	r, err := Open(t.Context(), Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	f := knowledgeFixture{t, r}
	f.event("project.created", `{"name":"Owner","coordinatorId":"c1"}`)
	_, err = r.Store.Append(t.Context(), []eventstore.NewEvent{{ProjectID: "p2", Type: "project.created", Data: json.RawMessage(`{"name":"Other","coordinatorId":"c2"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	return f
}
func (f knowledgeFixture) event(kind, data string) {
	f.Helper()
	_, err := f.Store.Append(f.Context(), []eventstore.NewEvent{{Type: kind, Data: json.RawMessage(data), ProjectID: "p1"}})
	if err != nil {
		f.Fatal(err)
	}
}
func (f knowledgeFixture) change(c KnowledgeChange) {
	f.Helper()
	if err := f.ChangeKnowledge(f.Context(), "p1", c); err != nil {
		f.Fatal(err)
	}
}
func (f knowledgeFixture) extract() {
	f.Helper()
	batch, err := f.NextKnowledgeBatch(f.Context())
	if err != nil {
		f.Fatal(err)
	}
	if len(batch.Inputs) == 0 {
		return
	}
	input := batch.Inputs[0]
	if err := f.FinishKnowledgeBatch(f.Context(), batch, []KnowledgeFact{{Title: input.Title, Body: input.Text, Evidence: []KnowledgeQuote{{Seq: input.Seq, Quote: input.Text}}}}, nil); err != nil {
		f.Fatal(err)
	}
}
func (f knowledgeFixture) list(n int) []KnowledgeItem {
	f.Helper()
	rows, err := f.ListKnowledge(f.Context(), "", "", 0)
	if err != nil || len(rows) != n {
		f.Fatalf("expected %d, got %+v, %v", n, rows, err)
	}
	return rows
}
func (f knowledgeFixture) search(q string, n int) []KnowledgeItem {
	f.Helper()
	rows, err := f.SearchKnowledge(f.Context(), "p2", q)
	if err != nil || len(rows) != n {
		f.Fatalf("expected %d, got %+v, %v", n, rows, err)
	}
	return rows
}
func (f knowledgeFixture) share(k KnowledgeItem, enabled bool) {
	f.Helper()
	f.change(KnowledgeChange{Action: "share", ID: k.ID, Revision: k.Revision, Recipient: "p2", Enabled: enabled})
}
func TestKnowledgeScopeAndConversion(t *testing.T) {
	f := newKnowledgeFixture(t)
	ctx := t.Context()
	m, err := f.SaveMemory(ctx, "p1", MemoryChange{Text: "发布规范：先测试", Author: "user"})
	if err != nil {
		t.Fatal(err)
	}
	if f.ChangeKnowledge(ctx, "p1", KnowledgeChange{Action: "convert", ID: m.ID, Body: "stale"}) == nil {
		t.Fatal("accepted stale preview")
	}
	f.list(0)
	f.change(KnowledgeChange{Action: "convert", ID: m.ID, Body: m.Text})
	k := f.list(1)[0]
	if k.Topic != "发布规范" {
		t.Fatal(k)
	}
	if rows, err := f.ListMemories(ctx, "p1"); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	f.search("测试", 0)
	f.share(k, true)
	r := f.search("测试", 1)[0]
	if r.ProjectID != "" || r.SourceID != "" || r.ID != "" || r.Source != "shared" {
		t.Fatal(r)
	}
	if f.ChangeKnowledge(ctx, "p1", KnowledgeChange{Action: "forget", Revision: k.Revision, ID: k.ID}) == nil {
		t.Fatal("stale revision accepted")
	}
	if err := f.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	k = f.list(1)[0]
	if len(k.Recipients) != 1 {
		t.Fatal(k)
	}
	f.share(k, false)
	f.search("测试", 0)
	k = f.list(1)[0]
	f.change(KnowledgeChange{Action: "restore", Revision: k.Revision, ID: k.ID})
	f.list(0)
	if rows, err := f.ListMemories(ctx, "p1"); err != nil || len(rows) != 1 || rows[0].Text != m.Text {
		t.Fatal(rows, err)
	}
	for range 2 {
		f.change(KnowledgeChange{Action: "create", Body: "ÉTUDE SQL"})
	}
	f.list(1)
	if rows, err := f.SearchKnowledge(ctx, "p1", "étude sql"); err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if _, err := f.SearchKnowledge(ctx, "", "SQL"); err == nil {
		t.Fatal("unscoped query")
	}
}
func TestKnowledgeOptInAndSourceLifetime(t *testing.T) {
	f := newKnowledgeFixture(t)
	f.event("thread.created", `{"threadId":"thr","title":"Demo"}`)
	const old = `{"threadId":"thr","url":"https://example.org/1","number":1,"state":"open","title":"Previous"}`
	const current = `{"threadId":"thr","url":"https://example.org/2","number":2,"state":"open","title":"Release"}`
	const updated = `{"threadId":"thr","url":"https://example.org/2","number":2,"state":"merged","title":"Changed"}`
	f.event("pull_request.synced", old)
	f.change(KnowledgeChange{Action: "configure", Enabled: true})
	f.event("pull_request.synced", old)
	f.list(0)
	f.event("pull_request.synced", current)
	f.list(0)
	f.extract()
	k := f.list(1)[0]
	f.share(k, true)
	f.event("pull_request.synced", current)
	f.search("release", 1)
	f.search("example.org", 0)
	f.event("pull_request.synced", updated)
	f.extract()
	f.search("changed", 0)
	k = f.list(1)[0]
	f.change(KnowledgeChange{Action: "forget", ID: k.ID, Revision: k.Revision})
	f.event("pull_request.synced", current)
	f.list(0)
	f.event("plan.issue_linked", `{"nodeId":"n","by":"user","issue":{"tracker":"github","title":"Issue","number":2,"url":"https://example.org/i/2"}}`)
	f.extract()
	f.share(f.list(1)[0], true)
	f.change(KnowledgeChange{Action: "configure"})
	f.event("plan.issue_unlinked", `{"nodeId":"n","by":"user","tracker":"github","number":2}`)
	f.list(0)
	f.search("Issue", 0)
	if err := f.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.list(0)
}
func TestKnowledgeFinalizeAndConfirmedAnswers(t *testing.T) {
	f := newKnowledgeFixture(t)
	f.event("artifact.created", `{"artifactId":"art","kind":"document","title":"设计","author":"user","content":"Original"}`)
	finalize := KnowledgeChange{Action: "finalize", ID: "art", Revision: 1}
	if f.ChangeKnowledge(t.Context(), "p1", finalize) == nil {
		t.Fatal("finalized while disabled")
	}
	f.change(KnowledgeChange{Action: "configure", Enabled: true})
	f.list(0)
	f.change(finalize)
	f.change(finalize)
	f.extract()
	f.list(1)
	f.event("artifact.revised", `{"artifactId":"art","version":2,"title":"Draft","author":"user","content":"New draft","reason":"test"}`)
	if f.ChangeKnowledge(t.Context(), "p1", finalize) == nil {
		t.Fatal("accepted old version")
	}
	f.event("artifact.feedback", `{"explicitSubmission":true,"artifactId":"art","version":2,"round":1,"notify":"c1","images":[],"items":[{"kind":"edit","diff":"unconfirmed"},{"kind":"answer","answers":[{"question":"颜色","values":["绿色"]}]}]}`)
	f.extract()
	rows := f.list(2)
	if rows[0].Body != "颜色：绿色" || rows[1].Body != "Original" || rows[1].SourceVersion != 1 {
		t.Fatal(rows)
	}
	f.share(rows[0], true)
	f.event("artifact.feedback_withdrawn", `{"artifactId":"art","round":1}`)
	f.search("绿色", 0)
	f.list(1)
}

func TestKnowledgeSearchTail(t *testing.T) {
	f := newKnowledgeFixture(t)
	f.change(KnowledgeChange{Action: "create", Body: "开头" + strings.Repeat("中", 1200) + "唯一关键词：结果42"})
	f.extract()
	f.share(f.list(1)[0], true)
	for _, project := range []string{"p1", "p2"} {
		for _, query := range []string{"唯一关键词", "开头 唯一关键词"} {
			rows, err := f.SearchKnowledge(t.Context(), project, query)
			if err != nil || len(rows) != 1 || !strings.Contains(rows[0].Body, "唯一关键词：结果42") || utf16Length(rows[0].Body) > 800 {
				t.Fatal(project, rows, err)
			}
			if project == "p2" && (rows[0].ID != "" || rows[0].ProjectID != "" || rows[0].Source != "shared") {
				t.Fatal(rows)
			}
		}
	}
}

func TestKnowledgeIssueRetryAndRelink(t *testing.T) {
	f := newKnowledgeFixture(t)
	ctx := t.Context()
	if _, err := f.RevisePlan(ctx, "p1", PlanRevision{Author: "user", Reason: "plan", Ops: []map[string]any{planAdd("n", "Task")}}); err != nil {
		t.Fatal(err)
	}
	issue := LinkedIssue{Tracker: "github", Number: 12, Title: "Task", URL: "https://example.org/issues/12"}
	link := func() {
		t.Helper()
		if _, err := f.LinkIssue(ctx, "p1", "n", issue, "user"); err != nil {
			t.Fatal(err)
		}
	}
	link()
	f.change(KnowledgeChange{Action: "configure", Enabled: true})
	link()
	issue.Title = "Updated"
	link()
	f.extract()
	f.list(0)
	if _, err := f.UnlinkIssue(ctx, "p1", "n", issue.Tracker, issue.Number, "user"); err != nil {
		t.Fatal(err)
	}
	link()
	link()
	f.extract()
	if f.list(1)[0].Title != "#12 Updated" {
		t.Fatal("missing relinked issue")
	}
}
func TestKnowledgeDeduplicatesAndChecksWithdrawalDuringExtraction(t *testing.T) {
	f := newKnowledgeFixture(t)
	f.change(KnowledgeChange{Action: "configure", Enabled: true})
	extract := func(text, body string, disable bool) {
		t.Helper()
		if _, err := f.PostMessage(t.Context(), "p1", MessageInput{Author: "user", ConversationID: "c1", Content: text}); err != nil {
			t.Fatal(err)
		}
		batch, err := f.NextKnowledgeBatch(t.Context())
		if err != nil || len(batch.Inputs) == 0 {
			t.Fatal(batch, err)
		}
		if disable {
			f.change(KnowledgeChange{Action: "configure"})
			f.change(KnowledgeChange{Action: "configure", Enabled: true})
		}
		facts := []KnowledgeFact{{Body: body, Evidence: []KnowledgeQuote{{Seq: batch.Inputs[0].Seq, Quote: text}}}, {Body: "invalid", Evidence: []KnowledgeQuote{{Seq: -1, Quote: text}}}}
		if err := f.FinishKnowledgeBatch(t.Context(), batch, facts, nil); err != nil {
			t.Fatal(err)
		}
	}
	extract("Keep offline data in SQLite.", "Offline data uses SQLite.", false)
	f.share(f.list(1)[0], true)
	extract("SQLite confirmed for offline data.", "Offline data uses SQLite", false)
	if k := f.list(1)[0]; len(k.Evidence) != 2 {
		t.Fatal(k)
	}
	if k := f.search("SQLite", 1)[0]; len(k.Evidence) != 0 || k.SourceID != "" {
		t.Fatal(k)
	}
	extract("Cancelled", "Not recorded", true)
	f.list(1)
	if err := f.Rebuild(t.Context()); err != nil {
		t.Fatal(err)
	}
	k := f.list(1)[0]
	f.change(KnowledgeChange{Action: "forget", ID: k.ID, Revision: k.Revision})
	extract("Confirmed again", "Offline data uses SQLite.", false)
	f.list(0)
}

func TestKnowledgeFailedExtractionDoesNotRetryForever(t *testing.T) {
	f := newKnowledgeFixture(t)
	ctx := t.Context()
	f.change(KnowledgeChange{Action: "configure", Enabled: true})
	if _, err := f.PostMessage(ctx, "p1", MessageInput{Author: "user", ConversationID: "c1", Content: "Confirmed offline mode"}); err != nil {
		t.Fatal(err)
	}
	batch, err := f.NextKnowledgeBatch(ctx)
	if err != nil || len(batch.Inputs) != 1 {
		t.Fatal(batch, err)
	}
	for range 2 {
		if err := f.DelayKnowledgeBatch(ctx, batch, true); err != nil {
			t.Fatal(err)
		}
		if next, err := f.NextKnowledgeBatch(ctx); err != nil || len(next.Inputs) != 0 {
			t.Fatal(next, err)
		}
	}
	if err := f.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	if next, err := f.NextKnowledgeBatch(ctx); err != nil || len(next.Inputs) != 0 {
		t.Fatal(next, err)
	}
	f.list(0)
}
