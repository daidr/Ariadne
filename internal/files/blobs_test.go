package files

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/daidr/Ariadne/internal/eventstore"
)

func newDiskStore(t *testing.T) (Store, string) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "ariadne.sqlite")
	events, err := eventstore.Open(t.Context(), eventstore.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = events.Close() })
	if _, err := events.DB().Exec(Schema + "CREATE TABLE projects (id TEXT PRIMARY KEY); INSERT INTO projects VALUES ('p1'), ('p2');"); err != nil {
		t.Fatal(err)
	}
	return Store{Events: events}, dbPath
}

func sqliteTotalSize(t *testing.T, dbPath string) int64 {
	t.Helper()
	var total int64
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		info, err := os.Stat(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		total += info.Size()
	}
	return total
}

func TestExternalCAS50MiBUploadRangeDedupAndSlimSQLite(t *testing.T) {
	t.Parallel()
	store, dbPath := newDiskStore(t)
	ctx := t.Context()

	// Allocate exact 50 MiB (MaxFileBytes) payload with deterministic non-zero bytes.
	payload := make([]byte, MaxFileBytes)
	for i := range payload {
		payload[i] = byte((i*31 + 17) & 0xff)
	}
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	wantETag := fmt.Sprintf("%q", digest)

	saved, err := store.Save(ctx, "p1", "application/octet-stream", payload, true)
	if err != nil {
		t.Fatalf("save 50 MiB attachment: %v", err)
	}
	if saved.Size != MaxFileBytes {
		t.Fatalf("saved.Size = %d, want %d", saved.Size, MaxFileBytes)
	}

	// Verify blob is persisted at <dir>/blobs/<prefix>/<sha256> and SQLite holds metadata only.
	blobPath := BlobPath(store.Events.BlobsDir(), digest)
	info, err := os.Stat(blobPath)
	if err != nil {
		t.Fatalf("external blob missing at %s: %v", blobPath, err)
	}
	if info.Size() != MaxFileBytes {
		t.Fatalf("blob file size = %d, want %d", info.Size(), MaxFileBytes)
	}

	var (
		inlineLen  int64
		storedSize int64
		storedHash string
	)
	if err := store.Events.DB().QueryRowContext(ctx, "SELECT length(data), size, sha256 FROM files WHERE id = ?", saved.ID).Scan(&inlineLen, &storedSize, &storedHash); err != nil {
		t.Fatal(err)
	}
	if inlineLen != 0 || storedSize != MaxFileBytes || storedHash != digest {
		t.Fatalf("metadata row = (inlineLen=%d size=%d sha256=%q), want (0, %d, %q)", inlineLen, storedSize, storedHash, MaxFileBytes, digest)
	}

	// Main SQLite database + WAL must remain tiny (well under 2 MiB) despite the 50 MiB attachment.
	if dbBytes := sqliteTotalSize(t, dbPath); dbBytes >= 2<<20 {
		t.Fatalf("main SQLite bloated with 50 MiB attachment: total=%d bytes", dbBytes)
	}

	// Same-project dedup reuses file ID and keeps a single blob on disk.
	again, err := store.Save(ctx, "p1", "application/octet-stream", payload, true)
	if err != nil || again.ID != saved.ID {
		t.Fatalf("same-project dedup failed: first=%+v again=%+v err=%v", saved, again, err)
	}
	// Cross-project upload creates a distinct file ID while sharing one physical CAS file.
	other, err := store.Save(ctx, "p2", "application/octet-stream", payload, true)
	if err != nil || other.ID == saved.ID {
		t.Fatalf("cross-project upload failed: first=%+v other=%+v err=%v", saved, other, err)
	}
	dirBytes, err := DirBytes(store.Events.BlobsDir())
	if err != nil || dirBytes != MaxFileBytes {
		t.Fatalf("DirBytes = %d (err=%v), want %d (single deduplicated blob)", dirBytes, err, MaxFileBytes)
	}

	// Open returns an *os.File directly for zero-copy/kernel streaming.
	opened, err := store.Open(ctx, saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, isFile := opened.Reader.(*os.File); !isFile {
		_ = opened.Reader.Close()
		t.Fatalf("expected *os.File from Open, got %T", opened.Reader)
	}
	_ = opened.Reader.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/files/{fileId}", store.Serve)
	mux.HandleFunc("HEAD /api/files/{fileId}", store.Serve)

	// HEAD returns exact size and cache/security headers without reading body.
	headReq := httptest.NewRequest(http.MethodHead, "http://localhost"+saved.URL, nil)
	headRec := httptest.NewRecorder()
	mux.ServeHTTP(headRec, headReq)
	if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 {
		t.Fatalf("HEAD status=%d bodyLen=%d", headRec.Code, headRec.Body.Len())
	}
	if headRec.Header().Get("Content-Length") != fmt.Sprintf("%d", MaxFileBytes) ||
		headRec.Header().Get("ETag") != wantETag ||
		headRec.Header().Get("Accept-Ranges") != "bytes" ||
		headRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("HEAD headers mismatch: %v", headRec.Header())
	}

	// Range downloads at head, middle, and tail of the 50 MiB file.
	ranges := [][2]int{
		{0, 65535},
		{25 * 1024 * 1024, 25*1024*1024 + 65535},
		{MaxFileBytes - 4096, MaxFileBytes - 1},
	}
	for _, r := range ranges {
		req := httptest.NewRequest(http.MethodGet, "http://localhost"+saved.URL, nil)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", r[0], r[1]))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusPartialContent {
			t.Fatalf("range %d-%d status = %d, want 206", r[0], r[1], rec.Code)
		}
		if !bytes.Equal(rec.Body.Bytes(), payload[r[0]:r[1]+1]) {
			t.Fatalf("range %d-%d body mismatch (got %d bytes)", r[0], r[1], rec.Body.Len())
		}
	}

	// If-None-Match returns 304 without body.
	notModReq := httptest.NewRequest(http.MethodGet, "http://localhost"+saved.URL, nil)
	notModReq.Header.Set("If-None-Match", wantETag)
	notModRec := httptest.NewRecorder()
	mux.ServeHTTP(notModRec, notModReq)
	if notModRec.Code != http.StatusNotModified || notModRec.Body.Len() != 0 {
		t.Fatalf("304 mismatch: status=%d bodyLen=%d", notModRec.Code, notModRec.Body.Len())
	}

	// Full streaming GET hashes identically to the 50 MiB payload without buffering twice.
	srv := httptest.NewServer(mux)
	defer srv.Close()
	resp, err := srv.Client().Get(srv.URL + saved.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("full GET status = %d", resp.StatusCode)
	}
	hasher := sha256.New()
	n, err := io.Copy(hasher, resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if n != MaxFileBytes || hex.EncodeToString(hasher.Sum(nil)) != digest {
		t.Fatalf("full GET mismatch: bytes=%d sha256=%x want=%s", n, hasher.Sum(nil), digest)
	}
}

func TestLegacyInlineBlobFallbackMigrationAndCompaction(t *testing.T) {
	t.Parallel()
	store, dbPath := newDiskStore(t)
	ctx := t.Context()

	// Seed a 3 MiB inline legacy BLOB, a non-hex-digest legacy row, and a 0-byte row.
	large := make([]byte, 3<<20)
	for i := range large {
		large[i] = byte((i*13 + 7) & 0xff)
	}
	largeSum := sha256.Sum256(large)
	largeDigest := hex.EncodeToString(largeSum[:])

	legacyBytes := []byte("legacy-inline-attachment-payload")
	legacySum := sha256.Sum256(legacyBytes)
	legacyDigest := hex.EncodeToString(legacySum[:])

	for _, row := range []struct {
		id     string
		mime   string
		size   int
		digest string
		data   []byte
	}{
		{"fil_large_inline", "application/octet-stream", len(large), largeDigest, large},
		{"fil_legacy_hash", "text/plain", len(legacyBytes), "hash_legacy", legacyBytes},
		{"fil_empty_inline", "text/plain", 0, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", []byte{}},
	} {
		if _, err := store.Events.DB().ExecContext(
			ctx,
			"INSERT INTO files (id, project_id, mime, size, sha256, data, created_at) VALUES (?, 'p1', ?, ?, ?, ?, 1800000000000)",
			row.id, row.mime, row.size, row.digest, row.data,
		); err != nil {
			t.Fatal(err)
		}
	}

	// Pre-migration: inline fallback reads & serves cleanly, and sqliteBlobReader loads the row at most once.
	gotLarge, err := store.Read(ctx, "fil_large_inline")
	if err != nil || !bytes.Equal(gotLarge.Data, large) {
		t.Fatalf("pre-migration Read(large) failed: len=%d err=%v", len(gotLarge.Data), err)
	}
	gotLegacy, err := store.Read(ctx, "fil_legacy_hash")
	if err != nil || !bytes.Equal(gotLegacy.Data, legacyBytes) {
		t.Fatalf("pre-migration Read(legacy) failed: %q err=%v", gotLegacy.Data, err)
	}
	reader := &sqliteBlobReader{ctx: ctx, db: store.Events.DB(), id: "fil_large_inline", size: int64(len(large))}
	if _, err := reader.Seek(fileBlobChunkBytes+123, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, fileBlobChunkBytes+456)
	if _, err := io.ReadFull(reader, buf); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf, large[fileBlobChunkBytes+123:fileBlobChunkBytes+123+len(buf)]) {
		t.Fatal("sqliteBlobReader range mismatch")
	}
	if reader.reads != 1 {
		t.Fatalf("sqliteBlobReader executed %d queries, want 1 (no repeated substr full scans)", reader.reads)
	}

	sizeBeforeMigration := sqliteTotalSize(t, dbPath)
	if sizeBeforeMigration < 3<<20 {
		t.Fatalf("expected seeded SQLite >= 3 MiB, got %d", sizeBeforeMigration)
	}

	// Run smooth migration.
	stats, err := store.MigrateInlineBlobs(ctx)
	if err != nil {
		t.Fatalf("MigrateInlineBlobs: %v", err)
	}
	if stats.MigratedFiles != 2 || stats.MigratedBytes != int64(len(large)+len(legacyBytes)) {
		t.Fatalf("unexpected migration stats: %+v", stats)
	}

	// Re-running migration is idempotent.
	again, err := store.MigrateInlineBlobs(ctx)
	if err != nil || again.MigratedFiles != 0 || again.MigratedBytes != 0 {
		t.Fatalf("second migration should be no-op: %+v err=%v", again, err)
	}

	// Verify rows cleared in SQLite and blobs written with normalized SHA-256.
	var (
		inlineRemain int
		gotHash      string
	)
	if err := store.Events.DB().QueryRowContext(ctx, "SELECT count(*) FROM files WHERE length(data) > 0").Scan(&inlineRemain); err != nil || inlineRemain != 0 {
		t.Fatalf("inline blobs remaining = %d (err=%v)", inlineRemain, err)
	}
	if err := store.Events.DB().QueryRowContext(ctx, "SELECT sha256 FROM files WHERE id = 'fil_legacy_hash'").Scan(&gotHash); err != nil || gotHash != legacyDigest {
		t.Fatalf("legacy sha256 = %q, want %q (err=%v)", gotHash, legacyDigest, err)
	}

	// Compact reclaims freed BLOB pages and shrinks the SQLite file dramatically.
	if err := store.Events.Compact(ctx); err != nil {
		t.Fatalf("Compact: %v", err)
	}
	sizeAfterCompact := sqliteTotalSize(t, dbPath)
	if sizeAfterCompact >= 512<<10 {
		t.Fatalf("SQLite did not shrink after migration+compact: before=%d after=%d", sizeBeforeMigration, sizeAfterCompact)
	}

	// Post-migration reads & HTTP Range serving work via external CAS files.
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/files/{fileId}", store.Serve)

	for _, tc := range []struct {
		id      string
		payload []byte
		digest  string
	}{
		{"fil_large_inline", large, largeDigest},
		{"fil_legacy_hash", legacyBytes, legacyDigest},
		{"fil_empty_inline", nil, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://localhost/api/files/"+tc.id, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), tc.payload) {
			t.Fatalf("post-migration GET %s failed: status=%d len=%d want=%d", tc.id, rec.Code, rec.Body.Len(), len(tc.payload))
		}
		if rec.Header().Get("ETag") != fmt.Sprintf("%q", tc.digest) {
			t.Fatalf("post-migration ETag for %s = %q, want %q", tc.id, rec.Header().Get("ETag"), tc.digest)
		}
	}
}

func seedInlineAttachment(t *testing.T, store Store, payload []byte) string {
	t.Helper()
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	if _, err := store.Events.DB().ExecContext(t.Context(),
		"INSERT INTO files (id, project_id, mime, size, sha256, data, created_at) VALUES ('fil_inline', 'p1', 'text/plain', ?, ?, ?, 1)",
		len(payload), digest, payload); err != nil {
		t.Fatal(err)
	}
	return BlobPath(store.Events.BlobsDir(), digest)
}

func TestInlineMigrationRepairsSameSizeCorruptBlob(t *testing.T) {
	t.Parallel()
	store, _ := newDiskStore(t)
	ctx := t.Context()
	payload := []byte("original")
	other, err := store.Save(ctx, "p2", "text/plain", payload, true)
	if err != nil {
		t.Fatal(err)
	}
	path := seedInlineAttachment(t, store, payload)
	if err := os.WriteFile(path, []byte("damaged!"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Read(ctx, "fil_inline"); err != nil || !bytes.Equal(got.Data, payload) {
		t.Errorf("before migration: got %q, err=%v", got.Data, err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/files/fil_inline", nil)
	req.SetPathValue("fileId", "fil_inline")
	rec := httptest.NewRecorder()
	store.Serve(rec, req)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Errorf("before migration: GET returned %d %q", rec.Code, rec.Body.String())
	}
	stats, err := store.MigrateInlineBlobs(ctx)
	if err != nil || stats.MigratedFiles != 1 {
		t.Fatalf("migration: %+v, err=%v", stats, err)
	}
	for _, id := range []string{"fil_inline", other.ID} {
		got, err := store.Read(ctx, id)
		if err != nil || !bytes.Equal(got.Data, payload) {
			t.Errorf("Read(%s) after migration = %q, err=%v", id, got.Data, err)
		}
	}
}

func TestReuploadRepairsSameSizeCorruptBlob(t *testing.T) {
	t.Parallel()
	store, _ := newDiskStore(t)
	ctx := t.Context()
	payload := []byte("original")
	first, err := store.Save(ctx, "p1", "text/plain", payload, true)
	if err != nil {
		t.Fatal(err)
	}
	path := BlobPath(store.Events.BlobsDir(), fmt.Sprintf("%x", sha256.Sum256(payload)))
	if err := os.WriteFile(path, []byte("damaged!"), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := store.Save(ctx, "p1", "text/plain", payload, true)
	if err != nil || again.ID != first.ID {
		t.Fatalf("reupload: got id=%q, want %q, err=%v", again.ID, first.ID, err)
	}
	if got, err := store.Read(ctx, first.ID); err != nil || !bytes.Equal(got.Data, payload) {
		t.Fatalf("read after reupload: %q, err=%v", got.Data, err)
	}
}

func TestInlineMigrationRetainsOriginalOnWriteFailure(t *testing.T) {
	t.Parallel()
	store, _ := newDiskStore(t)
	ctx := t.Context()
	payload := []byte("original")
	path := seedInlineAttachment(t, store, payload)
	// A directory at the destination prevents replacement even as root.
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if stats, err := store.MigrateInlineBlobs(ctx); err == nil || stats.MigratedFiles != 0 {
		t.Fatalf("migration with blocked destination: %+v, err=%v", stats, err)
	}
	if got, err := store.Read(ctx, "fil_inline"); err != nil || !bytes.Equal(got.Data, payload) {
		t.Fatalf("read after failed migration: %q, err=%v", got.Data, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if stats, err := store.MigrateInlineBlobs(ctx); err != nil || stats.MigratedFiles != 1 {
		t.Fatalf("retry: %+v, err=%v", stats, err)
	}
}

func TestBlobIndexQueryPlans(t *testing.T) {
	t.Parallel()
	store, _ := newDiskStore(t)
	ctx := t.Context()

	planOf := func(query string, args ...any) string {
		rows, err := store.Events.DB().QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, detail)
		}
		return strings.Join(lines, " | ")
	}

	shaPlan := planOf("SELECT 1 FROM files WHERE sha256 = ? LIMIT 1", strings.Repeat("a", 64))
	if !strings.Contains(shaPlan, "files_sha256") {
		t.Fatalf("sha256 lookup did not use files_sha256 index: %s", shaPlan)
	}
	inlinePlan := planOf("SELECT id FROM files WHERE length(data) > 0 ORDER BY id LIMIT 32")
	if !strings.Contains(inlinePlan, "files_inline_data") {
		t.Fatalf("inline scan did not use files_inline_data index: %s", inlinePlan)
	}
}

func TestConcurrentUploadAndOrphanPruneRace(t *testing.T) {
	t.Parallel()
	store, _ := newDiskStore(t)
	ctx := t.Context()
	payload := bytes.Repeat([]byte("concurrent-cas-payload-"), 2048)

	var wg sync.WaitGroup
	errCh := make(chan error, 16)

	// Writer goroutines repeatedly save the same blob into p2.
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				saved, err := store.Save(ctx, "p2", "text/plain", payload, true)
				if err != nil {
					errCh <- err
					return
				}
				got, err := store.Read(ctx, saved.ID)
				if err != nil {
					errCh <- fmt.Errorf("read after save: %w", err)
					return
				}
				if !bytes.Equal(got.Data, payload) {
					errCh <- fmt.Errorf("payload mismatch after concurrent save/prune")
					return
				}
			}
		}()
	}

	// Pruner goroutine deletes p1 rows and runs PruneOrphanBlobs concurrently.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 15; i++ {
			_, _ = store.Save(ctx, "p1", "text/plain", payload, true)
			_ = store.Events.Within(ctx, func(tx *eventstore.Transaction) error {
				_, err := tx.SQL().ExecContext(ctx, "DELETE FROM files WHERE project_id = 'p1'")
				return err
			})
			if _, err := store.PruneOrphanBlobs(ctx, ""); err != nil {
				errCh <- err
				return
			}
		}
	}()

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

func TestSqliteBlobReaderSeamlessMigrationHandoff(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _ := newDiskStore(t)

	payload := bytes.Repeat([]byte("handoff-inline-to-cas-"), 1024)
	if _, err := store.Events.DB().ExecContext(
		ctx,
		"INSERT INTO files (id, project_id, mime, size, sha256, data, created_at) VALUES ('fil_handoff', 'p1', 'text/plain', ?, 'non_hex_legacy', ?, 1800000000000)",
		len(payload), payload,
	); err != nil {
		t.Fatal(err)
	}

	// Simulate Serve creating sqliteBlobReader before MigrateInlineBlobs runs,
	// then MigrateInlineBlobs clearing data=x'' before the first Read().
	reader := &sqliteBlobReader{
		ctx:      ctx,
		db:       store.Events.DB(),
		blobsDir: store.blobsDir(),
		id:       "fil_handoff",
		size:     int64(len(payload)),
	}
	defer reader.Close()

	stats, err := store.MigrateInlineBlobs(ctx)
	if err != nil || stats.MigratedFiles != 1 {
		t.Fatalf("MigrateInlineBlobs = %+v err=%v", stats, err)
	}

	// Seek to an interior offset and verify range + full reads seamlessly use the migrated file.
	if pos, err := reader.Seek(500, io.SeekStart); err != nil || pos != 500 {
		t.Fatalf("Seek(500) = %d, %v", pos, err)
	}
	tail, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll after migration handoff failed: %v", err)
	}
	if !bytes.Equal(tail, payload[500:]) {
		t.Fatalf("tail mismatch after migration handoff: got %d bytes, want %d", len(tail), len(payload)-500)
	}
	if pos, err := reader.Seek(0, io.SeekStart); err != nil || pos != 0 {
		t.Fatalf("Seek(0) = %d, %v", pos, err)
	}
	full, err := io.ReadAll(reader)
	if err != nil || !bytes.Equal(full, payload) {
		t.Fatalf("full read mismatch after migration handoff: len=%d err=%v", len(full), err)
	}
}
