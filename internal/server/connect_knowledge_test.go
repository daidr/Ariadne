package server

import (
	"path/filepath"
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
