package core

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

type delegationTest struct {
	*testing.T
	ctx     context.Context
	repo    *Repository
	path    string
	a, b    ProjectView
	request DelegationRequest
}

func newDelegationTest(t *testing.T) *delegationTest {
	f := &delegationTest{T: t, ctx: t.Context(), path: filepath.Join(t.TempDir(), "test.sqlite")}
	f.reopen()
	t.Cleanup(func() { f.repo.Close() })
	var err error
	f.a, err = f.repo.CreateProject(f.ctx, new("App"), ProjectStart{})
	f.check(err)
	f.b, err = f.repo.CreateProject(f.ctx, new("Library"), ProjectStart{Source: Source{Kind: "github", Settings: map[string]any{"repository": "example/library"}}})
	f.check(err)
	f.request = DelegationRequest{Target: f.b.Name, Task: "example/library#589", Brief: "Support configuring the initial tool.", WaitForRelease: true}
	return f
}
func (f *delegationTest) check(err error) {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
}
func (f *delegationTest) reopen() {
	if f.repo != nil {
		f.repo.Close()
	}
	var err error
	f.repo, err = Open(f.ctx, Options{Path: f.path})
	f.check(err)
}
func (f *delegationTest) read(project ProjectView, id string) Delegation {
	f.Helper()
	ds, err := f.repo.Delegations(f.ctx, project.ID, id)
	f.check(err)
	if len(ds) != 1 {
		f.Fatalf("expected one delegation, got %v", ds)
	}
	return ds[0]
}
func (f *delegationTest) send() Delegation {
	f.Helper()
	d, err := f.repo.RequestDelegation(f.ctx, f.a.ID, f.request)
	f.check(err)
	f.check(f.repo.AnswerAttention(f.ctx, d.ID, object{"type": "confirm", "approved": true}))
	return f.read(f.b, d.ID)
}
func (f *delegationTest) update(project ProjectView, d Delegation, action, summary, version string) Delegation {
	f.Helper()
	next, err := f.repo.UpdateDelegation(f.ctx, project.ID, DelegationUpdate{ID: d.ID, Revision: d.Revision, Action: action, Summary: summary, Version: version})
	f.check(err)
	return next
}
func (f *delegationTest) seq() int64 { s, err := f.repo.Store.LastSeq(f.ctx); f.check(err); return s }
func (f *delegationTest) pending(p ProjectView) int64 {
	c, err := f.repo.GetConversation(f.ctx, p.CoordinatorID)
	f.check(err)
	return c.PendingSeq
}

func TestDelegationConsentScopeAndDenial(t *testing.T) {
	f := newDelegationTest(t)
	for _, name := range []string{"", f.a.Name, "absent"} {
		in := f.request
		in.Target = name
		if _, err := f.repo.RequestDelegation(f.ctx, f.a.ID, in); err == nil {
			t.Fatal("invalid target accepted")
		}
	}
	d, err := f.repo.RequestDelegation(f.ctx, f.a.ID, f.request)
	f.check(err)
	empty := func() {
		list, err := f.repo.Delegations(f.ctx, f.b.ID, "")
		f.check(err)
		if len(list) != 0 || f.pending(f.b) != 0 {
			t.Fatal("unapproved task leaked")
		}
	}
	empty()
	if _, err := f.repo.UpdateDelegation(f.ctx, f.b.ID, DelegationUpdate{ID: d.ID, Revision: d.Revision, Action: "accepted"}); err == nil {
		t.Fatal("accepted before approval")
	}
	f.check(f.repo.AnswerAttention(f.ctx, d.ID, object{"type": "confirm", "approved": false}))
	before := f.seq()
	retry, err := f.repo.RequestDelegation(f.ctx, f.a.ID, f.request)
	f.check(err)
	if retry.Status != "denied" || f.seq() != before {
		t.Fatalf("denied request repeated: %+v", retry)
	}
	empty()
}

func TestDelegationRecoveryAndRelease(t *testing.T) {
	f := newDelegationTest(t)
	sent := f.send()
	if sent.Status != "sent" || sent.Direction != "incoming" || sent.Project != f.a.Name || f.pending(f.b) == 0 {
		t.Fatalf("sent: %+v", sent)
	}
	f.reopen()
	c, err := f.repo.GetConversation(f.ctx, f.b.CoordinatorID)
	f.check(err)
	if c.PendingSeq == 0 || c.PendingIsUser {
		t.Fatal("lost wake or forged user input")
	}
	if _, err := f.repo.UpdateDelegation(f.ctx, f.a.ID, DelegationUpdate{ID: sent.ID, Revision: sent.Revision, Action: "accepted"}); err == nil {
		t.Fatal("sender started remote work")
	}
	d := f.update(f.b, sent, "accepted", "", "")
	before := f.seq()
	if f.update(f.b, sent, "accepted", "", "").ThreadID != d.ThreadID || f.seq() != before {
		t.Fatal("duplicate acceptance")
	}
	thread, err := f.repo.GetThread(f.ctx, d.ThreadID)
	f.check(err)
	messages, err := f.repo.ListMessages(f.ctx, d.ThreadID)
	f.check(err)
	if thread.ProjectID != f.b.ID || len(messages) != 1 || messages[0].Author != "coordinator" || messages[0].Kind != "relay" || !strings.Contains(messages[0].Content, f.request.Brief) {
		t.Fatalf("bad local relay %+v", messages)
	}
	// The transfer approval does not grant push to the receiving thread.
	state, err := f.repo.RequestApproval(f.ctx, f.b.ID, d.ThreadID, "push-public:example/library", func() map[string]any { return object{"type": "confirm", "title": "Push?"} })
	f.check(err)
	if state != "asked" {
		t.Fatal(state)
	}
	if _, err := f.repo.UpdateDelegation(f.ctx, f.b.ID, DelegationUpdate{ID: d.ID, Revision: sent.Revision, Action: "progress", Summary: "stale"}); err == nil {
		t.Fatal("stale update accepted")
	}
	pending := f.pending(f.a)
	d = f.update(f.b, d, "progress", "Testing", "")
	_, err = f.repo.ReportThread(f.ctx, d.ThreadID, ThreadReport{Kind: "progress", Headline: "private marker", Summary: "private marker"}, nil, ReviewOptions{})
	f.check(err)
	for _, s := range []string{"open", "merged"} {
		f.check(f.repo.SyncPullRequest(f.ctx, d.ThreadID, map[string]any{"number": 7, "state": s, "url": "https://example.org/library/pull/7?token=private#notes", "headSha": "abcd"}, nil))
		d = f.read(f.b, d.ID)
		if d.PR != "https://example.org/library/pull/7" || d.PRState != s || d.Version != "" || f.pending(f.a) != pending {
			t.Fatalf("PR advanced sender too early: %+v", d)
		}
	}
	for _, action := range []string{"delivered", "published"} {
		if _, err := f.repo.UpdateDelegation(f.ctx, f.b.ID, DelegationUpdate{ID: d.ID, Revision: d.Revision, Action: action, Summary: "merged"}); err == nil {
			t.Fatal("merge treated as release")
		}
	}
	messages, err = f.repo.ListMessages(f.ctx, f.a.CoordinatorID)
	f.check(err)
	if len(messages) != 1 || strings.Contains(encoded(messages), "等待发布") || strings.Contains(encoded(messages), "private marker") {
		t.Fatalf("unexpected source card: %s", encoded(messages))
	}
	_, err = f.repo.Store.DB().ExecContext(f.ctx, "PRAGMA user_version = 1")
	f.check(err)
	f.reopen()
	if _, err := f.repo.UpdateTodo(f.ctx, f.a.ID, f.a.CoordinatorID, []TodoItem{{Label: "another task", Status: "doing"}}); err != nil {
		t.Fatal(err)
	}
	snapshot := func(id string) string {
		page, err := f.repo.GetConversationSnapshot(f.ctx, id, MessageCursor{})
		f.check(err)
		return encoded(page.Todo)
	}
	for _, id := range []string{f.a.CoordinatorID, f.b.CoordinatorID} {
		todo := snapshot(id)
		if !strings.Contains(todo, "等待发布") || !strings.Contains(todo, d.PR) || strings.Contains(todo, "private marker") || id == f.a.CoordinatorID && !strings.Contains(todo, "another task") {
			t.Fatalf("lost live plan after replay: %s", todo)
		}
	}
	if strings.Contains(snapshot(d.ThreadID), "delegations") {
		t.Fatal("thread received coordinator todo")
	}
	f.update(f.b, d, "published", "Package registry verified", "1.2.3")
	before = f.seq()
	f.update(f.b, d, "published", "Package registry verified", "1.2.3")
	if f.seq() != before || f.pending(f.a) <= pending {
		t.Fatal("missing or duplicate release wake")
	}
	if strings.Contains(snapshot(f.a.CoordinatorID), "delegations") || strings.Contains(snapshot(f.b.CoordinatorID), "delegations") {
		t.Fatal("finished task still pinned")
	}
	messages, err = f.repo.ListMessages(f.ctx, f.a.CoordinatorID)
	f.check(err)
	if !strings.Contains(encoded(messages), "Package registry verified") {
		t.Fatal("result not retained in conversation")
	}
	result := f.read(f.a, d.ID)
	if result.ThreadID != "" || result.Version != "1.2.3" || result.Summary != "Package registry verified" {
		t.Fatalf("wrong result: %+v", result)
	}
	for _, project := range []string{f.a.ID, f.b.ID} {
		m, err := f.repo.ListMemories(f.ctx, project)
		f.check(err)
		if len(m) != 0 {
			t.Fatal("created memory")
		}
	}
}

func TestCancelledDelegationIgnoresLateResults(t *testing.T) {
	f := newDelegationTest(t)
	d := f.update(f.b, f.send(), "accepted", "", "")
	if _, err := f.repo.UpdateDelegation(f.ctx, f.b.ID, DelegationUpdate{ID: d.ID, Revision: d.Revision, Action: "cancel"}); err == nil {
		t.Fatal("receiver cancelled sender's subscription")
	}
	f.update(f.a, d, "cancel", "", "")
	pending := f.pending(f.a)
	f.reopen()
	f.check(f.repo.SyncPullRequest(f.ctx, d.ThreadID, map[string]any{"number": 8, "state": "merged"}, nil))
	if _, err := f.repo.UpdateDelegation(f.ctx, f.b.ID, DelegationUpdate{ID: d.ID, Revision: d.Revision + 1, Action: "published", Version: "1.2.3", Summary: "available"}); err == nil {
		t.Fatal("published after cancellation")
	}
	if f.pending(f.a) != pending || f.read(f.a, d.ID).Status != "cancelled" {
		t.Fatal("late wake")
	}
}

func TestDelegationProjectDeletion(t *testing.T) {
	f := newDelegationTest(t)
	d := f.send()
	f.check(f.repo.DeleteProject(f.ctx, f.b.ID))
	f.reopen()
	if f.read(f.a, d.ID).Status != "cancelled" {
		t.Fatal("deleted destination left task active")
	}
}

func TestDelegationRechecksDestination(t *testing.T) {
	f := newDelegationTest(t)
	wrong := f.request
	wrong.Task = "other/library#589"
	if _, err := f.repo.RequestDelegation(f.ctx, f.a.ID, wrong); err == nil {
		t.Fatal("wrong repository with the same issue number")
	}
	d := f.send()
	other, err := f.repo.CreateProject(f.ctx, new("Unrelated"), ProjectStart{})
	f.check(err)
	list, err := f.repo.Delegations(f.ctx, other.ID, d.ID)
	f.check(err)
	if len(list) != 0 {
		t.Fatal("unrelated project read the handoff")
	}
	_, err = f.repo.SetProjectSource(f.ctx, f.b.ID, Source{Kind: "github", Settings: map[string]any{"repository": "other/library"}})
	f.check(err)
	if _, err := f.repo.UpdateDelegation(f.ctx, f.b.ID, DelegationUpdate{ID: d.ID, Revision: d.Revision, Action: "accepted"}); err == nil {
		t.Fatal("accepted after repository switch")
	}
	f.update(f.b, d, "declined", "Repository changed", "")
	if result := f.read(f.a, d.ID); result.Status != "declined" || result.Summary != "Repository changed" {
		t.Fatalf("missing rejection: %+v", result)
	}
	threads, err := f.repo.ListThreads(f.ctx, f.b.ID)
	f.check(err)
	if len(threads) != 0 {
		t.Fatal("declined work started a thread")
	}
}

func TestDelegationStopDoesNotForwardPrivateReason(t *testing.T) {
	f := newDelegationTest(t)
	d := f.update(f.b, f.send(), "accepted", "", "")
	pending := f.pending(f.a)
	_, err := f.repo.StopThread(f.ctx, d.ThreadID, "private reason", "user")
	f.check(err)
	d = f.read(f.a, d.ID)
	if d.Status != "blocked" || d.Summary != "" || f.pending(f.a) <= pending {
		t.Fatalf("missing redacted blocker: %+v", d)
	}
}

func TestDelegationClosedPRIsNotDelivery(t *testing.T) {
	f := newDelegationTest(t)
	d := f.update(f.b, f.send(), "accepted", "", "")
	before := f.pending(f.a)
	f.check(f.repo.SyncPullRequest(f.ctx, d.ThreadID, map[string]any{"number": 12, "state": "closed", "url": "https://user:secret@example.org/board/pull/12"}, nil))
	result := f.read(f.a, d.ID)
	if result.Status != "failed" || result.PR != "" || f.pending(f.a) <= before {
		t.Fatalf("unexpected PR result: %+v", result)
	}
}
