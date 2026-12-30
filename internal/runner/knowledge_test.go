package runner

import (
	"context"
	"fmt"
	"iter"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/models"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/sdk"
)

func TestKnowledgeModelEvidence(t *testing.T) {
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	store, err := settings.Open(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	r := Runner{Models: models.New(), Settings: store, Repository: repo}
	p, err := repo.CreateProject(ctx, new("Decisions"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	post := func(author, body string) {
		t.Helper()
		if _, err := repo.PostMessage(ctx, p.ID, core.MessageInput{ConversationID: p.CoordinatorID, Author: author, Content: body}); err != nil {
			t.Fatal(err)
		}
	}
	post("user", "before opt-in")
	if err := repo.ChangeKnowledge(ctx, p.ID, core.KnowledgeChange{Action: "configure", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	post("coordinator", "Option two: use SQLite.")
	post("user", "Confirmed: option two for offline mode.")
	batch, err := repo.NextKnowledgeBatch(ctx)
	if err != nil || len(batch.Inputs) != 2 || batch.Inputs[0].Author != "user" || batch.Inputs[1].Author != "coordinator" {
		t.Fatal(batch, err)
	}
	response := fmt.Sprintf(`{"facts":[{"title":"Offline database","topic":"Storage","body":"Offline mode uses SQLite.","evidence":[{"seq":%d,"quote":"option two for offline mode"},{"seq":%d,"quote":"Option two: use SQLite."}]},{"body":"Unsupported","evidence":[{"seq":%d,"quote":"made up"}]},{"body":"Proposal","evidence":[{"seq":%d,"quote":"SQLite"}]}]}`, batch.Inputs[0].Seq, batch.Inputs[1].Seq, batch.Inputs[0].Seq, batch.Inputs[1].Seq)
	var seen sdk.Request
	_, err = r.Models.Register(sdk.ModelProvider{Info: sdk.ModelProviderInfo{Kind: "mock", Program: true}, Stream: func(_ context.Context, _ map[string]any, req sdk.Request) iter.Seq[sdk.Part] {
		seen = req
		return func(yield func(sdk.Part) bool) {
			yield(sdk.Part{Type: "text", Text: response})
			yield(sdk.Part{Type: "finish", Reason: "stop"})
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.UpdateModels(settings.Object{"providers": []any{settings.Object{"id": "provider", "kind": "mock", "name": "Test", "settings": settings.Object{}}}, "models": []any{settings.Object{"id": "model", "provider": "provider", "model": "project-model"}}, "roles": settings.Object{"thread": settings.Object{"model": "model"}, "coordinator": settings.Object{"model": "model"}}}, r.Models.Kinds()); err != nil {
		t.Fatal(err)
	}
	if err := r.extractKnowledge(ctx, batch); err != nil {
		t.Fatal(err)
	}
	if len(seen.Tools) != 0 || seen.Conversation != "" || len(seen.Messages) != 2 || strings.Contains(fmt.Sprint(seen.Messages), "before opt-in") || seen.Model != "project-model" {
		t.Fatal(seen)
	}
	if err := repo.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := repo.ListKnowledge(ctx, p.ID, "", 0)
	if err != nil || len(rows) != 1 || len(rows[0].Evidence) != 2 || rows[0].Body != "Offline mode uses SQLite." {
		t.Fatal(rows, err)
	}
	if next, err := repo.NextKnowledgeBatch(ctx); err != nil || len(next.Inputs) > 0 {
		t.Fatal(next, err)
	}
}
