package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/files"
)

type interruptedExport struct {
	writes int
	cancel context.CancelFunc
}
type mutateDuringExport struct {
	bytes.Buffer
	once   bool
	change func()
}

func (writer *mutateDuringExport) Write(data []byte) (int, error) {
	if !writer.once {
		writer.once = true
		writer.change()
	}
	return writer.Buffer.Write(data)
}
func TestExportRemainsConsistentWhileProjectChanges(t *testing.T) {
	t.Parallel()
	repo, err := Open(t.Context(), Options{Path: filepath.Join(t.TempDir(), "export.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	name := "before"
	project, err := repo.CreateProject(t.Context(), &name, ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := repo.Store.LastSeq(t.Context())
	writer := &mutateDuringExport{change: func() {
		if _, err := repo.RenameProject(t.Context(), project.ID, "after"); err != nil {
			t.Error(err)
		}
	}}
	if err := repo.ExportProject(t.Context(), project.ID, writer, 123); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Project struct{ Name string }
		Events  []struct{ Seq int64 }
	}
	if err := json.Unmarshal(writer.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Project.Name != "before" || len(result.Events) == 0 || result.Events[len(result.Events)-1].Seq != before {
		t.Fatal("export mixed snapshots", writer.String())
	}
	current, _ := repo.GetProject(t.Context(), project.ID)
	if current.Name != "after" {
		t.Fatal("test mutation did not happen")
	}
}

func (writer *interruptedExport) Write(data []byte) (int, error) {
	writer.writes++
	if writer.writes == 2 {
		writer.cancel()
		return 0, io.ErrClosedPipe
	}
	return len(data), nil
}
func TestInterruptedExportReleasesSnapshotAndDoesNotChangeData(t *testing.T) {
	t.Parallel()
	repo, err := Open(t.Context(), Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	// Stats counts every borrower, including the indexer's asynchronous
	// startup scan. Isolate the exporter and require the next operation to
	// reuse its sole connection, even if database/sql won the rollback race.
	repo.searchIndexer.Close()
	repo.Store.DB().SetMaxOpenConns(1)
	name := "project"
	project, err := repo.CreateProject(t.Context(), &name, ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	before, err := repo.Store.LastSeq(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	writer := &interruptedExport{cancel: cancel}
	if err := repo.ExportProject(ctx, project.ID, writer, 123); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("export hid write failure", err)
	}
	check, done := context.WithTimeout(t.Context(), 5*time.Second)
	defer done()
	after, err := repo.Store.LastSeq(check)
	if err != nil {
		t.Fatal("cannot reuse export connection", err)
	}
	if before != after {
		t.Fatal("export changed durable events")
	}
	if err := repo.DeleteProject(check, project.ID); err != nil {
		t.Fatal("interrupted export retained transaction", err)
	}
	if stats := repo.Store.DB().Stats(); stats.InUse != 0 {
		t.Fatal("export retained database connection", stats.InUse)
	}
}

func TestExportProjectStreamsExternalBlobsAndInlineFallback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "export-blobs.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	project, err := repo.CreateProject(ctx, new("Blob Export"), ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	fileStore := files.Store{Events: repo.Store}

	extData := bytes.Repeat([]byte("external-blob-content-"), 4096)
	extSaved, err := fileStore.Save(ctx, project.ID, "text/plain", extData, true)
	if err != nil {
		t.Fatal(err)
	}
	emptySaved, err := fileStore.Save(ctx, project.ID, "text/plain", []byte{}, true)
	if err != nil {
		t.Fatal(err)
	}
	inlineData := []byte("legacy-inline-export-bytes")
	sum := sha256.Sum256(inlineData)
	digest := hex.EncodeToString(sum[:])
	path := files.BlobPath(repo.Store.BlobsDir(), digest)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("!"), len(inlineData)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Store.DB().ExecContext(
		ctx,
		"INSERT INTO files (id, project_id, mime, size, sha256, data, created_at) VALUES ('fil_inline_export', ?, 'text/plain', ?, ?, ?, 1800000000000)",
		project.ID, len(inlineData), digest, inlineData,
	); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := repo.ExportProject(ctx, project.ID, &buf, 456); err != nil {
		t.Fatal(err)
	}
	var exported struct {
		Files []struct {
			ID   string `json:"id"`
			MIME string `json:"mime"`
			Data string `json:"data"`
		} `json:"files"`
	}
	if err := json.Unmarshal(buf.Bytes(), &exported); err != nil {
		t.Fatal(err)
	}
	got := map[string][]byte{}
	for _, f := range exported.Files {
		decoded, err := base64.StdEncoding.DecodeString(f.Data)
		if err != nil {
			t.Fatalf("decode %s: %v", f.ID, err)
		}
		got[f.ID] = decoded
	}
	if !bytes.Equal(got[extSaved.ID], extData) {
		t.Fatalf("external blob export mismatch: len=%d want=%d", len(got[extSaved.ID]), len(extData))
	}
	if !bytes.Equal(got[emptySaved.ID], []byte{}) {
		t.Fatalf("empty blob export mismatch: %x", got[emptySaved.ID])
	}
	if !bytes.Equal(got["fil_inline_export"], inlineData) {
		t.Fatalf("inline fallback export mismatch: %q", got["fil_inline_export"])
	}
}

func TestWhiteboardInlineImageStoresExternalBlobAndDeleteCleansUp(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "whiteboard-blobs.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	project, err := repo.CreateProject(ctx, new("Whiteboard CAS"), ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	// Minimal valid 1x1 PNG.
	pngBytes, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(pngBytes)
	digest := hex.EncodeToString(sum[:])
	blobPath := files.BlobPath(repo.Store.BlobsDir(), digest)

	// Invalid whiteboard (missing version: 1) must reject and leave no orphan blob on disk.
	invalidBoardJSON := `{"nodes":[{"id":"img1","type":"image","x":0,"y":0,"width":10,"height":10,"data":{"src":"data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngBytes) + `"}}],"edges":[]}`
	if _, err := repo.CreateArtifact(ctx, project.ID, NewArtifact{
		Kind:    "whiteboard",
		Title:   "Invalid Board",
		Author:  "user",
		Content: invalidBoardJSON,
	}); err == nil {
		t.Fatal("expected invalid whiteboard without version to be rejected")
	}
	if _, err := os.Stat(blobPath); !os.IsNotExist(err) {
		t.Fatalf("expected failed whiteboard create to clean up staged blob: err=%v", err)
	}

	boardJSON := `{"version":1,"nodes":[{"id":"img1","type":"image","x":0,"y":0,"width":10,"height":10,"data":{"src":"data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngBytes) + `"}}],"edges":[]}`
	artifact, err := repo.CreateArtifact(ctx, project.ID, NewArtifact{
		Kind:    "whiteboard",
		Title:   "Board",
		Author:  "user",
		Content: boardJSON,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(artifact.Content, "/api/files/fil_") {
		t.Fatalf("inline data URL not rewritten: %s", artifact.Content)
	}
	if _, err := os.Stat(blobPath); err != nil {
		t.Fatalf("whiteboard image blob missing on disk: %v", err)
	}
	var inlineLen int64
	if err := repo.Store.DB().QueryRowContext(ctx, "SELECT length(data) FROM files WHERE project_id = ? AND sha256 = ?", project.ID, digest).Scan(&inlineLen); err != nil || inlineLen != 0 {
		t.Fatalf("expected metadata-only files row, got inlineLen=%d err=%v", inlineLen, err)
	}

	if err := repo.DeleteProject(ctx, project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(blobPath); !os.IsNotExist(err) {
		t.Fatalf("expected whiteboard image blob to be removed on project deletion: err=%v", err)
	}
}

func TestExportProjectRetainsExternalBlobsDuringConcurrentDelete(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "export-delete.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	project, err := repo.CreateProject(ctx, new("Concurrent Delete"), ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("export-snapshot-blob-"), 2048)
	saved, err := (files.Store{Events: repo.Store}).Save(ctx, project.ID, "text/plain", payload, true)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	blobPath := files.BlobPath(repo.Store.BlobsDir(), hex.EncodeToString(sum[:]))

	writer := &mutateDuringExport{change: func() {
		if err := repo.DeleteProject(ctx, project.ID); err != nil {
			t.Errorf("concurrent DeleteProject failed: %v", err)
		}
	}}
	if err := repo.ExportProject(ctx, project.ID, writer, 456); err != nil {
		t.Fatalf("ExportProject failed while DeleteProject ran concurrently: %v", err)
	}

	var parsed struct {
		Files []struct {
			ID   string `json:"id"`
			Data string `json:"data"`
		} `json:"files"`
	}
	if err := json.Unmarshal(writer.Bytes(), &parsed); err != nil {
		t.Fatalf("unmarshal export: %v", err)
	}
	if len(parsed.Files) != 1 || parsed.Files[0].ID != saved.ID {
		t.Fatalf("unexpected exported files: %+v", parsed.Files)
	}
	got, err := base64.StdEncoding.DecodeString(parsed.Files[0].Data)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("exported blob mismatch: len=%d err=%v", len(got), err)
	}

	// Once export ends, orphan GC reclaims the unreferenced blob.
	if _, err := (files.Store{Events: repo.Store}).PruneOrphanBlobs(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(blobPath); !os.IsNotExist(err) {
		t.Fatalf("expected blob to be reclaimed after export finished: err=%v", err)
	}
}
