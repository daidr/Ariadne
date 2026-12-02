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
func TestBackupNamesRestoreRemovalAndDailyRetention(t *testing.T) {
	t.Parallel()
	store, repo := testStore(t, nil)
	ctx := t.Context()
	name := "备份测试"
	if _, err := repo.CreateProject(ctx, &name, core.ProjectStart{}); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now()
	first, err := store.Backup(ctx, false, stamp)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Backup(ctx, false, stamp)
	if err != nil {
		t.Fatal(err)
	}
	if first.Name == second.Name || !backupName.MatchString(first.Name) || !backupName.MatchString(second.Name) {
		t.Fatal(first, second)
	}
	copy, err := core.Open(ctx, core.Options{Path: filepath.Join(store.backupsDir(), first.Name)})
	if err != nil {
		t.Fatal(err)
	}
	projects, err := copy.ListProjects(ctx)
	copy.Close()
	if err != nil || len(projects) != 1 || projects[0].Name != name {
		t.Fatal(projects, err)
	}
	if err := store.RemoveBackup("../ariadne.db"); err == nil {
		t.Fatal("path escape accepted")
	}
	if err := store.RemoveBackup(first.Name); err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveBackup(first.Name); err == nil {
		t.Fatal("missing backup accepted")
	}
	if made, err := store.DailyBackup(ctx, stamp); err != nil || made == nil {
		t.Fatal(made, err)
	}
	if made, err := store.DailyBackup(ctx, stamp); err != nil || made != nil {
		t.Fatal(made, err)
	}
	// Seed older snapshots with real, ordered timestamps. The current snapshot
	// must sort ahead of them before retention runs.
	for day := 1; day <= 9; day++ {
		at := stamp.AddDate(0, 0, -day)
		made, err := store.Backup(ctx, true, at)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(store.backupsDir(), made.Name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	backups, err := store.Backups()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range backups {
		if item.Auto && item.CreatedAt >= stamp.Add(-time.Hour).UnixMilli() {
			at := stamp.Add(-2 * time.Hour)
			if err := os.Chtimes(filepath.Join(store.backupsDir(), item.Name), at, at); err != nil {
				t.Fatal(err)
			}
		}
	}
	changed := stamp.Add(-time.Hour)
	for _, path := range []string{store.options.DatabasePath, store.options.DatabasePath + "-wal"} {
		if err := os.Chtimes(path, changed, changed); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if made, err := store.DailyBackup(ctx, stamp.AddDate(0, 0, 1)); err != nil || made == nil {
		t.Fatal(made, err)
	}
	if made, err := store.DailyBackup(ctx, stamp.AddDate(0, 0, 2)); err != nil || made != nil {
		t.Fatal(made, err)
	}
	backups, err = store.Backups()
	if err != nil {
		t.Fatal(err)
	}
	count, mine := 0, false
	for _, item := range backups {
		if item.Auto {
			count++
		}
		if item.Name == second.Name {
			mine = true
		}
	}
	if count != AutoBackupsKept || !mine {
		t.Fatal(backups)
	}
}
func TestSummaryReturnsBackupsWithoutScanningPlugins(t *testing.T) {
	t.Parallel()
	store, _ := testStore(t, func(context.Context, string) *int64 {
		t.Error("summary started a disk scan")
		return nil
	})
	if err := os.Mkdir(filepath.Join(store.options.Home, "plugins"), 0700); err != nil {
		t.Fatal(err)
	}
	backup, err := store.Backup(t.Context(), false, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	summary, err := store.Summary()
	if err != nil || summary.Database == 0 || summary.Plugins != nil ||
		len(summary.Backups) != 1 || summary.Backups[0].Name != backup.Name {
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

func TestDailyBackupStopsAndCanRestart(t *testing.T) {
	t.Parallel()
	store, _ := testStore(t, nil)
	daily := &Daily{Store: store, OnError: func(err error) { t.Error(err) }}
	daily.Start(t.Context())
	daily.Start(t.Context())
	until := time.NewTimer(5 * time.Second)
	defer until.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		backups, err := store.Backups()
		if err != nil {
			t.Fatal(err)
		}
		if len(backups) > 0 {
			break
		}
		select {
		case <-until.C:
			t.Fatal("initial daily backup did not run")
		case <-ticker.C:
		}
	}
	if err := daily.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	daily.Start(t.Context())
	if err := daily.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	backups, err := store.Backups()
	if err != nil || len(backups) != 1 {
		t.Fatal(backups, err)
	}
}

func TestExternalBlobsUsageBackupRestoreAndOrphanGC(t *testing.T) {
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

	// Backup stays slim (no 4 MiB blob duplication inside the .db file).
	backup, err := store.Backup(ctx, false, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if backup.Size >= 1<<20 {
		t.Fatalf("backup .db bloated with external blobs: size=%d", backup.Size)
	}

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

	// Opening the backup directly inside <home>/backups/ reads P1's attachments via sibling <home>/blobs fallback.
	backupPath := filepath.Join(store.backupsDir(), backup.Name)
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

	// In-place restore (copying backup .db alongside <home>/blobs) reads attachments cleanly.
	restoredPath := filepath.Join(store.options.Home, "restored.db")
	rawBackup, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(restoredPath, rawBackup, 0o600); err != nil {
		t.Fatal(err)
	}
	restoredRepo, err := core.Open(ctx, core.Options{Path: restoredPath})
	if err != nil {
		t.Fatal(err)
	}
	gotRestored, err := (files.Store{Events: restoredRepo.Store}).Read(ctx, savedUniqueP1.ID)
	restoredRepo.Close()
	if err != nil || !bytes.Equal(gotRestored.Data, uniqueData) {
		t.Fatalf("reading attachment from in-place restored db failed: len=%d err=%v", len(gotRestored.Data), err)
	}
	_ = os.Remove(restoredPath)

	// Removing the backup prunes the now-orphaned unique blob while keeping P2's shared blob.
	if err := store.RemoveBackup(backup.Name); err != nil {
		t.Fatal(err)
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

func TestLegacyInlineBackupRestoreWorksSeamlessly(t *testing.T) {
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
	inlineBytes := []byte("restored-from-legacy-sqlite-backup")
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
