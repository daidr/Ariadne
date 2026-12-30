package runner

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/daidr/Ariadne/internal/collab"
	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/files"
)

func TestDocumentProjectImages(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	rooms := collab.NewRooms(repo, nil)
	defer rooms.Close()
	project, err := repo.CreateProject(ctx, new("Images"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	other, err := repo.CreateProject(ctx, new("Other"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	agent := &turn{Runner: &Runner{Repository: repo, Rooms: rooms}, conversation: core.ConversationView{
		ID: project.CoordinatorID, ProjectID: project.ID, Role: "coordinator",
	}}
	store := files.Store{Events: repo.Store}
	save := func(projectID, mime string, data []byte) string {
		t.Helper()
		stored, err := store.Save(ctx, projectID, mime, data, true)
		if err != nil {
			t.Fatal(err)
		}
		return stored.URL
	}
	pic := save(project.ID, "image/png", testPNGBytes(t))
	foreign := save(other.ID, "image/png", testPNGBytes(t))
	attachment := save(project.ID, "text/plain", []byte("text"))
	image := "![图](" + pic + ")"
	created, err := agent.createDocument(ctx, args{"title": "图片", "content": "开头\n\n" + image})
	if err != nil {
		t.Fatal(err)
	}
	var result args
	if err := json.Unmarshal([]byte(created), &result); err != nil {
		t.Fatal(err)
	}
	id := text(result, "artifactId")
	edit := func(replacement string) error {
		_, err := agent.updateDocument(ctx, args{"artifactId": id, "reason": "插图", "edits": []any{args{"old": "开头", "new": replacement}}})
		return err
	}
	for _, invalid := range []string{foreign, attachment, "/api/files/fil_missing", "https://example.org/image.png", "/api/files/../settings"} {
		source := "![图](" + invalid + ")"
		if _, err := agent.createDocument(ctx, args{"title": "拒绝", "content": source}); err == nil {
			t.Errorf("accepted %s on create", invalid)
		}
		if err := edit(`<img src="` + invalid + `">`); err == nil {
			t.Errorf("accepted %s on edit", invalid)
		}
		if _, err := agent.documentContent(ctx, source, image, true); err == nil {
			t.Errorf("accepted %s in draft", invalid)
		}
	}
	if err := edit("插图\n\n" + image); err != nil {
		t.Fatal(err)
	}
	if _, err := agent.updateDocument(ctx, args{
		"artifactId": id, "baseVersion": float64(2), "reason": "重写正文", "content": "正文\n\n" + image,
	}); err != nil {
		t.Fatal(err)
	}
	for version, want := range map[int64]int{1: 1, 2: 2, 3: 1} {
		artifact, err := repo.GetArtifact(ctx, id, &version)
		if err != nil || strings.Count(artifact.Content, image) != want {
			t.Fatalf("version %d: %q, %v", version, artifact.Content, err)
		}
	}
}
