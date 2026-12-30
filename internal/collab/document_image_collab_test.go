package collab

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/antst/go-yjs/crdt"
	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/files"
)

func TestDocumentLinkAfterBangInDraftAndMerge(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	const initial = "开头\n\n结尾\n"
	const link = `!<a href="https://example.org/pixel.png">详情</a>`
	const want = `\![详情](https://example.org/pixel.png)`
	repo, rooms, active, _, _ := openTestRoom(t, "document", initial)
	project, err := repo.GetProject(ctx, active.artifact.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	id := active.artifact.ID
	draft, err := rooms.Draft(ctx, id, "document", "Coordinator")
	if err != nil || draft == nil {
		t.Fatal(draft, err)
	}
	propose := func(body string) string { return strings.Replace(initial, "开头", body, 1) }
	assertLink := func(content string) {
		t.Helper()
		blocks, err := readDocumentBlocks(active.doc.GetMap("document"))
		if err != nil || len(blocks) != 2 || len(blocks[0].inline) != 2 || blocks[0].inline[0].text != "!" ||
			toObject(blocks[0].inline[1].marks["link"])["href"] != "https://example.org/pixel.png" || !strings.Contains(content, want) {
			t.Fatalf("lost ordinary link: %q, %+v, %v", content, blocks, err)
		}
	}
	// Bypass the runner to verify that the final room write enforces project ownership itself.
	for _, src := range []string{"https://example.org/pixel.png", "/api/files/fil_missing"} {
		if err := draft.Write(propose("![图](" + src + ")")); err == nil || draft.changed {
			t.Fatalf("draft accepted %s: %v", src, err)
		}
	}
	if err := draft.Write(propose(link)); err != nil {
		t.Fatal(err)
	}
	preview, err := rooms.Content(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	assertLink(preview)
	draft.Close()

	current := strings.Replace(initial, "结尾", "用户更新了结尾", 1)
	if _, err := rooms.Revise(ctx, id, &current, core.ArtifactRevision{Author: "user", Reason: "修改结尾"}); err != nil {
		t.Fatal(err)
	}
	revision := core.ArtifactRevision{Author: project.CoordinatorID, Reason: "修改开头"}
	merge := func(body string) (core.ArtifactView, error) {
		return rooms.Edit(ctx, id, revision, &draft.Version, func(string) (string, error) { return propose(body), nil })
	}
	if _, err := merge("![图](/api/files/fil_missing)"); err == nil {
		t.Fatal("version merge accepted an unknown attachment")
	}
	saved, err := merge(link)
	if err != nil || !strings.Contains(saved.Content, "用户更新了结尾") {
		t.Fatalf("merge: %q, %v", saved.Content, err)
	}
	assertLink(saved.Content)
}

func TestDocumentUploadSurvivesAgentEdits(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	const initial = "开头\n\n结尾\n"
	repo, rooms, active, browser, _ := openTestRoom(t, "document", initial)
	project, err := repo.GetProject(ctx, active.artifact.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	store := files.Store{Events: repo.Store}
	picture := func(width int) string {
		t.Helper()
		var data bytes.Buffer
		if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, width, 1))); err != nil {
			t.Fatal(err)
		}
		file, err := store.Save(ctx, project.ID, "image/png", data.Bytes(), false)
		if err != nil {
			t.Fatal(err)
		}
		return file.URL
	}
	client, err := active.cloneDoc()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Destroy()
	const uploading = "browser-upload"
	root := client.GetMap("document")
	insert := makeUpdateFrame(t, client, func() {
		ids := orderedKeys(root, "order")
		node := ensureMap(root, uploading)
		node.Set("type", "image")
		node.Set("parent", crdt.NullType{})
		ensureMap(node, "props").Set("src", "")
		sequenceOrders(root, []string{ids[0], uploading, ids[1]}, "order")
	})
	if err := active.receive(browser, insert); err != nil {
		t.Fatal(err)
	}
	id := active.artifact.ID
	if _, err := rooms.Edit(ctx, id, core.ArtifactRevision{Author: project.CoordinatorID, Reason: "只改开头"}, nil,
		func(string) (string, error) { return "修改中的开头\n\n结尾\n", nil }); err != nil {
		t.Fatal(err)
	}
	if !active.doc.GetMap("document").Has(uploading) {
		t.Fatal("text-only edit deleted pending upload")
	}
	draft, err := rooms.Draft(ctx, id, "document", "Coordinator")
	if err != nil || draft == nil {
		t.Fatal(draft, err)
	}
	agentImage := picture(1)
	proposed := "新开头\n\n![插图](" + agentImage + ")\n\n结尾\n"
	checkUpload := func() {
		t.Helper()
		blocks, err := readDocumentBlocks(active.doc.GetMap("document"))
		if err != nil || len(blocks) != 4 || blocks[1].id != uploading || !pendingImage(blocks[1]) || blocks[2].props["src"] != agentImage {
			t.Fatalf("the agent removed or reused the upload: %+v, %v", blocks, err)
		}
	}
	if err := draft.Write(proposed); err != nil {
		t.Fatal(err)
	}
	checkUpload()
	if draft.locked[uploading] {
		t.Fatal("upload completion is locked by the preview")
	}
	if _, err := rooms.Edit(ctx, id, core.ArtifactRevision{Author: project.CoordinatorID, Reason: "修改开头并插图"}, nil,
		func(string) (string, error) { return proposed, nil }); err != nil {
		t.Fatal(err)
	}
	checkUpload()
	// The upload finishes after the agent commit, on the original browser map.
	userImage := picture(2)
	complete := makeUpdateFrame(t, client, func() {
		ensureMap(root.Get(uploading).(*crdt.YMap), "props").Set("src", userImage)
	})
	if err := active.receive(browser, complete); err != nil {
		t.Fatal(err)
	}
	if err := rooms.Flush(ctx, id); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetArtifact(ctx, id, nil)
	want := "新开头\n\n![](" + userImage + ")\n\n![插图](" + agentImage + ")\n\n结尾\n"
	if err != nil || got.Content != want {
		t.Fatalf("completed upload: %q, %v", got.Content, err)
	}
}
