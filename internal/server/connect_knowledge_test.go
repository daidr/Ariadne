package server

import (
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/daidr/Ariadne/internal/core"
	v1 "github.com/daidr/Ariadne/internal/gen/proto/ariadne/v1"
	"github.com/daidr/Ariadne/internal/settings"
)

func TestKnowledgePersonalLibraryAndProjectFilters(t *testing.T) {
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	s, err := settings.Open(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := conversationServiceHandler{api: &API{options: Options{Repository: repo, Settings: s}}}
	p, err := repo.CreateProject(ctx, new("Example"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.AddInstruction("Sample: weekly report"); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.SaveMemory(ctx, p.ID, core.MemoryChange{Author: "user", Text: "Sample: project report"}); err != nil {
		t.Fatal(err)
	}
	list := func(project string, preview bool, n int) []*v1.KnowledgeEntry {
		t.Helper()
		result, err := h.ListKnowledge(ctx, connect.NewRequest(&v1.ListKnowledgeRequest{ProjectId: project, Preview: preview}))
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Msg.Items) != n {
			t.Fatalf("expected %d entries, got %v", n, result.Msg.Items)
		}
		return result.Msg.Items
	}
	list("", false, 0)
	for _, row := range list("", true, 2) {
		if row.Topic != "Sample" {
			t.Fatal(row)
		}
		if _, err := h.ChangeKnowledge(ctx, connect.NewRequest(&v1.ChangeKnowledgeRequest{ProjectId: row.ProjectId, Action: "convert", Id: row.Id, Body: row.Body})); err != nil {
			t.Fatal(err)
		}
	}
	list("", true, 0)
	list("", false, 2)
	list(p.ID, false, 1)
	personal := list("personal", false, 1)[0]
	if personal.ProjectId != "" || personal.Source != "instruction" || len(personal.Recipients) != 0 {
		t.Fatal(personal)
	}
	share := &v1.ChangeKnowledgeRequest{Action: "share", Id: personal.Id, Revision: personal.Revision, Enabled: true, Recipient: "missing"}
	if _, err := h.ChangeKnowledge(ctx, connect.NewRequest(share)); err == nil {
		t.Fatal("accepted unknown recipient")
	}
	share.Recipient = p.ID
	if _, err := h.ChangeKnowledge(ctx, connect.NewRequest(share)); err != nil {
		t.Fatal(err)
	}
	if got := s.SharedKnowledge(p.ID); len(got) != 1 || got[0].Body != personal.Body {
		t.Fatal(got)
	}
	if _, err := h.ChangeKnowledge(ctx, connect.NewRequest(&v1.ChangeKnowledgeRequest{Action: "configure", ProjectId: p.ID, Enabled: true})); err != nil {
		t.Fatal(err)
	}
	result, err := h.ListKnowledge(ctx, connect.NewRequest(&v1.ListKnowledgeRequest{SettingsOnly: true}))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Msg.Items) != 0 || len(result.Msg.EnabledProjects) != 1 || result.Msg.EnabledProjects[0] != p.ID {
		t.Fatal(result.Msg)
	}
}

func TestKnowledgeSubmittedFeedback(t *testing.T) {
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	project, err := repo.CreateProject(ctx, new("Decisions"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	api, err := New(Options{Repository: repo, Token: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	service := artifactService{api: api}
	create := func(kind, content string) core.ArtifactView {
		t.Helper()
		a, err := repo.CreateArtifact(ctx, project.ID, core.NewArtifact{Author: project.CoordinatorID, Title: "Trial", Kind: kind, Content: content})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	revise := func(a core.ArtifactView, content string) core.ArtifactView {
		t.Helper()
		result, err := api.rooms.Revise(ctx, a.ID, &content, core.ArtifactRevision{Author: "user", BaseVersion: &a.Version})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	submit := func(a core.ArtifactView, explicit bool) {
		t.Helper()
		r, err := service.SendArtifactFeedback(ctx, connect.NewRequest(&v1.SendArtifactFeedbackRequest{ArtifactId: a.ID, ExplicitSubmission: explicit}))
		if err != nil || r.Msg.Feedback == nil {
			t.Fatal(r, err)
		}
	}
	check := func(expected ...string) {
		t.Helper()
		batch, err := repo.NextKnowledgeBatch(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(batch.Inputs) > 0 {
			input := batch.Inputs[0]
			if err := repo.FinishKnowledgeBatch(ctx, batch, []core.KnowledgeFact{{Body: input.Text, Evidence: []core.KnowledgeQuote{{Seq: input.Seq, Quote: input.Text}}}}, nil); err != nil {
				t.Fatal(err)
			}
		}
		items, err := repo.ListKnowledge(ctx, project.ID, "", 0)
		if err != nil || len(items) != len(expected) {
			t.Fatal(items, err)
		}
		for i, body := range expected {
			if items[i].Body != body {
				t.Fatal(items)
			}
		}
	}
	const board = `{"version":1,"nodes":[
 {"id":"a","type":"group","x":0,"y":0,"data":{"label":"A","round":1}},
 {"id":"old","type":"option","parent":"a","x":10,"y":30,"data":{"title":"Original"}},
 {"id":"b","type":"group","x":0,"y":400,"data":{"label":"B","round":1,"pick":"many"}},
 {"id":"one","type":"option","parent":"b","x":10,"y":30,"data":{"title":"One"}},
 {"id":"two","type":"option","parent":"b","x":10,"y":260,"data":{"title":"Two"}}
 ],"edges":[]}`
	pick := func(content, title string) string {
		return strings.Replace(content, `"title":"`+title+`"`, `"title":"`+title+`","chosen":true`, 1)
	}
	initial := pick(board, "Original")
	a := revise(create("whiteboard", board), initial)
	submit(a, true)
	if err := repo.ChangeKnowledge(ctx, project.ID, core.KnowledgeChange{Action: "configure", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	const document = "```ask\n" + `{"id":"ask-1","question":"Store?","pick":"one","options":[{"id":"sql","label":"SQLite"},{"id":"pg","label":"Postgres"}]}` + "\n```\n"
	answer := strings.Replace(document, `"pick":"one"`, `"pick":"one","selected":["sql"]`, 1)
	draft := revise(create("document", document), answer)
	if _, err := api.rooms.Edit(ctx, draft.ID, core.ArtifactRevision{Author: project.CoordinatorID, Reason: "edit"}, nil, func(content string) (string, error) { return content + "\nA change\n", nil }); err != nil {
		t.Fatal(err)
	}
	if rounds, err := repo.ListArtifactFeedback(ctx, draft.ID); err != nil || len(rounds) != 1 {
		t.Fatal(rounds, err)
	}
	check()
	submit(revise(create("document", document), answer), false)
	check()
	// The request overtakes the switch from SQLite to Postgres. A mismatch
	// in either the selection or the note must not start a feedback round.
	withNote := func(s string) string { return strings.Replace(s, `"pick":"one"`, `"pick":"one","note":"primary"`, 1) }
	doc := revise(create("document", document), withNote(answer))
	snapshot := &v1.SendArtifactFeedbackRequest{ArtifactId: doc.ID, ExplicitSubmission: true,
		ExpectedAnswers: []*v1.DocumentAskAnswerBaseline{{Id: "ask-1", Selected: []string{"pg"}, Note: "primary"}}}
	assertPending := func() {
		t.Helper()
		r, err := service.SendArtifactFeedback(ctx, connect.NewRequest(snapshot))
		if err != nil || r.Msg.Feedback != nil {
			t.Fatal(r, err)
		}
		if rounds, err := repo.ListArtifactFeedback(ctx, doc.ID); err != nil || len(rounds) != 0 {
			t.Fatal(rounds, err)
		}
		check()
	}
	assertPending()
	changed := strings.Replace(answer, `"selected":["sql"]`, `"selected":["pg"]`, 1)
	doc = revise(doc, changed)
	assertPending()
	doc = revise(doc, withNote(changed))
	r, err := service.SendArtifactFeedback(ctx, connect.NewRequest(snapshot))
	if err != nil || r.Msg.Feedback == nil || r.Msg.Feedback.Round != 1 || r.Msg.Feedback.Version != doc.Version {
		t.Fatal(r, err)
	}
	const decision = "Store?：Postgres / primary"
	check(decision)
	a = revise(a, pick(initial, "One"))
	submit(a, true)
	check("B：One", decision)
	a = revise(a, pick(pick(initial, "One"), "Two"))
	submit(a, true)
	check("B：One\nB：Two", "B：One", decision)
	a = revise(a, pick(initial, "Two"))
	submit(a, true)
	if err := repo.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	check("B：Two", "B：One\nB：Two", "B：One", decision)
}
