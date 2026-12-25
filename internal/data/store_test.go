package data

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/files"
)

func testStore(t *testing.T, scan func(context.Context, string) *int64) (*Store, *core.Repository) {
	t.Helper()
	home := t.TempDir()
	path := filepath.Join(home, "ariadne.db")
	repo, err := core.Open(t.Context(), core.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	store, err := New(Options{Events: repo.Store, Home: home, DatabasePath: path, Scan: scan})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return store, repo
}

func TestSummarySkipsPluginScan(t *testing.T) {
	t.Parallel()
	store, _ := testStore(t, func(context.Context, string) *int64 {
		t.Error("summary started a disk scan")
		return nil
	})
	if err := os.Mkdir(filepath.Join(store.options.Home, "plugins"), 0700); err != nil {
		t.Fatal(err)
	}
	summary, err := store.Summary()
	if err != nil || summary.Database == 0 || summary.Plugins != nil {
		t.Fatalf("unexpected summary: %+v, %v", summary, err)
	}
}

func TestUsageScansShareWorkExpireAndClose(t *testing.T) {
	t.Parallel()
	var calls atomic.Int64
	entered, release := make(chan struct{}, 10), make(chan struct{}, 10)
	store, _ := testStore(t, func(ctx context.Context, _ string) *int64 {
		calls.Add(1)
		entered <- struct{}{}
		select {
		case <-ctx.Done():
			return nil
		case <-release:
			value := int64(123)
			return &value
		}
	})
	if err := os.Mkdir(filepath.Join(store.options.Home, "plugins"), 0700); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for i := 0; i < 20; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			usage, err := store.Usage(t.Context())
			if err != nil || usage.Plugins == nil || *usage.Plugins != 123 {
				t.Errorf("%+v %v", usage, err)
			}
		}()
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("scan did not start")
	}
	release <- struct{}{}
	group.Wait()
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	usage, err := store.Usage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	*usage.Plugins = 999
	usage, err = store.Usage(t.Context())
	if err != nil || *usage.Plugins != 123 {
		t.Fatal("caller mutated cached value", usage, err)
	}
	store.mu.Lock()
	store.expires = time.Time{}
	store.mu.Unlock()
	done := make(chan struct{})
	go func() { defer close(done); store.Usage(t.Context()) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("expired scan did not refresh")
	}
	store.InvalidateUsage()
	release <- struct{}{}
	<-done
	store.mu.Lock()
	known := store.known
	store.mu.Unlock()
	if known {
		t.Fatal("invalidated scan became a fresh cache entry")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := store.Usage(ctx); err == nil {
		t.Fatal("cancelled caller did not exit")
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("refresh did not start")
	}
	store.Close()
	store.mu.Lock()
	pending, bytes, known := store.pending, store.bytes, store.known
	store.mu.Unlock()
	if pending != nil || bytes != nil || known {
		t.Fatal("closed store retained scan state")
	}
}

func TestUnreadableLegacyBackupPreventsBlobDeletion(t *testing.T) {
	t.Parallel()
	store, repo := testStore(t, nil)
	ctx := t.Context()
	backupsDir := filepath.Join(store.options.Home, "backups")
	if err := os.Mkdir(backupsDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(backupsDir, "ariadne-20261201-103000.db")
	if err := os.WriteFile(path, []byte("unreadable SQLite file"), 0600); err != nil {
		t.Fatal(err)
	}
	payload := []byte("possibly referenced")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	if err := files.WriteBlob(repo.Store.BlobsDir(), digest, payload); err != nil {
		t.Fatal(err)
	}
	fileStore := files.Store{Events: repo.Store}
	if stats, err := fileStore.PruneOrphanBlobs(ctx, backupsDir); err == nil || stats.RemovedFiles != 0 {
		t.Fatalf("expected safe failure: %+v, %v", stats, err)
	}
	if got, err := os.ReadFile(files.BlobPath(repo.Store.BlobsDir(), digest)); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("orphan candidate changed: %q, %v", got, err)
	}
	// Once the unreadable file is gone, a retry can claim the orphan again.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if stats, err := fileStore.PruneOrphanBlobs(ctx, backupsDir); err != nil || stats.RemovedFiles != 1 || stats.RemovedBytes != int64(len(payload)) {
		t.Fatalf("retry: %+v, %v", stats, err)
	}
}

func TestLegacyBackupProtectsExternalBlobsDuringDeletionAndOrphanGC(t *testing.T) {
	t.Parallel()
	scanCalled := false
	store, repo := testStore(t, func(context.Context, string) *int64 {
		scanCalled = true
		return nil
	})
	ctx := t.Context()

	p1, err := repo.CreateProject(ctx, new("Project One"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := repo.CreateProject(ctx, new("Project Two"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}

	sharedData := bytes.Repeat([]byte{0x11, 0x22, 0x33, 0x44}, (2<<20)/4)
	uniqueData := bytes.Repeat([]byte{0x55, 0x66, 0x77, 0x88}, (2<<20)/4)
	sharedSum := sha256.Sum256(sharedData)
	uniqueSum := sha256.Sum256(uniqueData)
	sharedPath := files.BlobPath(repo.Store.BlobsDir(), hex.EncodeToString(sharedSum[:]))
	uniquePath := files.BlobPath(repo.Store.BlobsDir(), hex.EncodeToString(uniqueSum[:]))

	fileStore := files.Store{Events: repo.Store}
	savedSharedP1, err := fileStore.Save(ctx, p1.ID, "application/octet-stream", sharedData, true)
	if err != nil {
		t.Fatal(err)
	}
	savedSharedP2, err := fileStore.Save(ctx, p2.ID, "application/octet-stream", sharedData, true)
	if err != nil {
		t.Fatal(err)
	}
	if savedSharedP1.ID == savedSharedP2.ID {
		t.Fatal("shared blob should have distinct file IDs across projects")
	}
	savedUniqueP1, err := fileStore.Save(ctx, p1.ID, "application/octet-stream", uniqueData, true)
	if err != nil {
		t.Fatal(err)
	}

	// Summary includes deduplicated external blob bytes without running plugins scan.
	summary, err := store.Summary()
	if err != nil {
		t.Fatal(err)
	}
	if scanCalled {
		t.Fatal("Summary unexpectedly triggered plugins disk scan")
	}
	wantBlobs := int64(len(sharedData) + len(uniqueData))
	if summary.Blobs != wantBlobs || summary.Database < wantBlobs {
		t.Fatalf("Summary usage = (database=%d blobs=%d), want blobs=%d", summary.Database, summary.Blobs, wantBlobs)
	}

	// Model an old snapshot using a closed database, with its WAL checkpointed.
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}
	legacy, err := os.ReadFile(store.options.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	backupsDir := filepath.Join(store.options.Home, "backups")
	if err := os.Mkdir(backupsDir, 0700); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(backupsDir, "ariadne-20261201-103000-2-auto.db")
	if err := os.WriteFile(backupPath, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	repo, err = core.Open(ctx, core.Options{Path: store.options.DatabasePath})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	fileStore = files.Store{Events: repo.Store}

	// Deleting P1 retains unique blob because backup still references it, and retains shared blob for P2.
	if err := repo.DeleteProject(ctx, p1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(uniquePath); err != nil {
		t.Fatalf("blob referenced by backup was prematurely deleted: %v", err)
	}
	if _, err := os.Stat(sharedPath); err != nil {
		t.Fatalf("blob shared with P2 was prematurely deleted: %v", err)
	}

	// Both failed-write cleanup and the startup sweep must respect the old reference.
	if err := fileStore.PruneCandidateBlobs(ctx, []string{hex.EncodeToString(uniqueSum[:])}, backupsDir); err != nil {
		t.Fatal(err)
	}
	if stats, err := fileStore.PruneOrphanBlobs(ctx, backupsDir); err != nil || stats.RemovedFiles != 0 {
		t.Fatalf("legacy snapshot sweep: %+v, %v", stats, err)
	}
	if got, err := os.ReadFile(backupPath); err != nil || !bytes.Equal(got, legacy) {
		t.Fatalf("legacy snapshot changed during cleanup: %v", err)
	}

	// Opening the old database inside <home>/backups/ can still use <home>/blobs.
	backupRepo, err := core.Open(ctx, core.Options{Path: backupPath})
	if err != nil {
		t.Fatal(err)
	}
	gotFromBackup, err := (files.Store{Events: backupRepo.Store}).Read(ctx, savedUniqueP1.ID)
	if err != nil || !bytes.Equal(gotFromBackup.Data, uniqueData) {
		backupRepo.Close()
		t.Fatalf("reading attachment from backup failed: len=%d err=%v", len(gotFromBackup.Data), err)
	}
	var exported bytes.Buffer
	if err := backupRepo.ExportProject(ctx, p1.ID, &exported, 123); err != nil {
		backupRepo.Close()
		t.Fatalf("exporting project from backup failed: %v", err)
	}
	backupRepo.Close()
	var parsed struct {
		Files []struct {
			ID   string `json:"id"`
			Data string `json:"data"`
		} `json:"files"`
	}
	if err := json.Unmarshal(exported.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	foundUnique := false
	for _, f := range parsed.Files {
		if f.ID == savedUniqueP1.ID {
			decoded, err := base64.StdEncoding.DecodeString(f.Data)
			if err != nil || !bytes.Equal(decoded, uniqueData) {
				t.Fatalf("exported unique blob mismatch: len=%d err=%v", len(decoded), err)
			}
			foundUnique = true
		}
	}
	if !foundUnique {
		t.Fatal("unique attachment missing from backup project export")
	}

	// Only after the user removes the file can the next sweep reclaim P1's blob.
	if err := os.Remove(backupPath); err != nil {
		t.Fatal(err)
	}
	if stats, err := fileStore.PruneOrphanBlobs(ctx, backupsDir); err != nil || stats.RemovedFiles != 1 || stats.RemovedBytes != int64(len(uniqueData)) {
		t.Fatalf("orphan sweep after removal: %+v, %v", stats, err)
	}
	if _, err := os.Stat(uniquePath); !os.IsNotExist(err) {
		t.Fatalf("orphaned blob was not reclaimed after backup removal: err=%v", err)
	}
	if _, err := os.Stat(sharedPath); err != nil {
		t.Fatalf("shared blob still used by P2 disappeared: %v", err)
	}
	summary, err = store.Summary()
	if err != nil || summary.Blobs != int64(len(sharedData)) {
		t.Fatalf("Summary after removing backup = %+v (err=%v), want blobs=%d", summary, err, len(sharedData))
	}

	// Deleting P2 now immediately removes the shared blob as well.
	if err := repo.DeleteProject(ctx, p2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sharedPath); !os.IsNotExist(err) {
		t.Fatalf("shared blob was not removed after deleting last project: err=%v", err)
	}
	summary, err = store.Summary()
	if err != nil || summary.Blobs != 0 {
		t.Fatalf("Summary after deleting all projects = %+v (err=%v), want blobs=0", summary, err)
	}
}

func TestLegacyInlineFileReadableAcrossMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	home := t.TempDir()
	dbPath := filepath.Join(home, "ariadne.db")
	repo, err := core.Open(ctx, core.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	project, err := repo.CreateProject(ctx, new("Legacy Restore"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	inlineBytes := []byte("legacy-inline-attachment")
	sum := sha256.Sum256(inlineBytes)
	digest := hex.EncodeToString(sum[:])
	if _, err := repo.Store.DB().ExecContext(
		ctx,
		"INSERT INTO files (id, project_id, mime, size, sha256, data, created_at) VALUES ('fil_legacy_restore', ?, 'text/plain', ?, ?, ?, 1800000000000)",
		project.ID, len(inlineBytes), digest, inlineBytes,
	); err != nil {
		t.Fatal(err)
	}

	// Readable immediately before migration via inline fallback.
	fileStore := files.Store{Events: repo.Store}
	got, err := fileStore.Read(ctx, "fil_legacy_restore")
	if err != nil || !bytes.Equal(got.Data, inlineBytes) {
		t.Fatalf("legacy inline read failed: %q err=%v", got.Data, err)
	}

	// Migration moves it smoothly to <home>/blobs.
	stats, err := fileStore.MigrateInlineBlobs(ctx)
	if err != nil || stats.MigratedFiles != 1 {
		t.Fatalf("MigrateInlineBlobs = %+v err=%v", stats, err)
	}
	if _, err := os.Stat(files.BlobPath(repo.Store.BlobsDir(), digest)); err != nil {
		t.Fatalf("migrated blob missing: %v", err)
	}
	gotAfter, err := fileStore.Read(ctx, "fil_legacy_restore")
	if err != nil || !bytes.Equal(gotAfter.Data, inlineBytes) {
		t.Fatalf("post-migration read failed: %q err=%v", gotAfter.Data, err)
	}
}
