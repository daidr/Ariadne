package files

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/daidr/Ariadne/internal/eventstore"
)

var backupFilePattern = regexp.MustCompile(`^ariadne-[0-9]{8}-[0-9]{6}(-[0-9]+)?(-auto)?\.db$`)

const (
	migrateBatchLimit  = 32
	backupQueryChunk   = 400
	staleTempThreshold = time.Hour
)

// IsValidSHA256 reports whether digest is a 64-character lowercase hexadecimal SHA-256 string.
func IsValidSHA256(digest string) bool {
	if len(digest) != 64 {
		return false
	}
	for i := 0; i < len(digest); i++ {
		c := digest[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// BlobPath returns the content-addressed path <blobsDir>/<prefix>/<digest>,
// or "" when blobsDir is empty or digest is not a valid lowercase SHA-256 hex string.
func BlobPath(blobsDir, digest string) string {
	if blobsDir == "" || !IsValidSHA256(digest) {
		return ""
	}
	return filepath.Join(blobsDir, digest[:2], digest)
}

func fallbackBackupBlobsDir(blobsDir string) string {
	clean := filepath.Clean(blobsDir)
	if filepath.Base(clean) != "blobs" {
		return ""
	}
	parent := filepath.Dir(clean)
	if filepath.Base(parent) != "backups" {
		return ""
	}
	grandparent := filepath.Dir(parent)
	if grandparent == parent {
		return ""
	}
	return filepath.Join(grandparent, "blobs")
}

func openRegularFile(path string) (*os.File, bool, error) {
	if path == "" {
		return nil, false, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, false, nil
	}
	return f, true, nil
}

// OpenBlob opens a content-addressed blob for reading. When blobsDir belongs to
// a database opened directly inside a backups/ directory (e.g. <home>/backups/blobs),
// it falls back read-only to the sibling <home>/blobs directory.
func OpenBlob(blobsDir, digest string) (*os.File, bool, error) {
	path := BlobPath(blobsDir, digest)
	if path == "" {
		return nil, false, nil
	}
	f, ok, err := openRegularFile(path)
	if ok || err != nil {
		return f, ok, err
	}
	if altDir := fallbackBackupBlobsDir(blobsDir); altDir != "" {
		return openRegularFile(BlobPath(altDir, digest))
	}
	return nil, false, nil
}

// WriteBlob atomically persists data to <blobsDir>/<prefix>/<digest>.
// Only reuse an existing file after verifying its contents. Callers may discard
// the last inline copy once this function succeeds.
func WriteBlob(blobsDir, digest string, data []byte) error {
	_, err := writeBlob(blobsDir, digest, data)
	return err
}

func blobMatches(path, digest string, size int64) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, f)
	return err == nil && n == size && hex.EncodeToString(hash.Sum(nil)) == digest
}

func writeBlob(blobsDir, digest string, data []byte) (created bool, err error) {
	finalPath := BlobPath(blobsDir, digest)
	if finalPath == "" {
		return false, fmt.Errorf("files: invalid blob target for digest %q", digest)
	}
	expectedSize := int64(len(data))
	releaseWrite := lockBlobWrite(blobsDir, digest)
	defer releaseWrite()
	if blobMatches(finalPath, digest, expectedSize) {
		return false, nil
	}
	shardDir := filepath.Dir(finalPath)
	if err := os.MkdirAll(shardDir, 0o700); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(shardDir, "."+digest+".*.tmp")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if len(data) > 0 {
		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			return false, err
		}
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Rename(tmpName, finalPath); err != nil {
		// Windows may refuse to replace an open file. Only accept a verified copy.
		if blobMatches(finalPath, digest, expectedSize) {
			return false, nil
		}
		return false, err
	}
	cleanup = false
	return true, nil
}

// DirBytes returns the total logical byte size of regular blob files in blobsDir.
// Missing directories return 0 without error. Hidden/temp files are ignored.
func DirBytes(blobsDir string) (int64, error) {
	if blobsDir == "" {
		return 0, nil
	}
	shards, err := os.ReadDir(blobsDir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var total int64
	for _, shard := range shards {
		name := shard.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		shardPath := filepath.Join(blobsDir, name)
		if !shard.IsDir() {
			info, err := shard.Info()
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return 0, err
			}
			if info.Mode().IsRegular() {
				total += info.Size()
			}
			continue
		}
		entries, err := os.ReadDir(shardPath)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, err
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".") || entry.IsDir() {
				continue
			}
			info, err := entry.Info()
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return 0, err
			}
			if info.Mode().IsRegular() {
				total += info.Size()
			}
		}
	}
	return total, nil
}

type blobKey struct {
	dir    string
	digest string
}

type blobCoordinator struct {
	mu       sync.Mutex
	cond     *sync.Cond
	pins     map[blobKey]int
	holds    map[string]int
	writing  map[blobKey]bool
	deleting map[blobKey]bool
}

var blobs = func() *blobCoordinator {
	c := &blobCoordinator{
		pins:     make(map[blobKey]int),
		holds:    make(map[string]int),
		writing:  make(map[blobKey]bool),
		deleting: make(map[blobKey]bool),
	}
	c.cond = sync.NewCond(&c.mu)
	return c
}()

func lockBlobWrite(blobsDir, digest string) func() {
	if blobsDir == "" || !IsValidSHA256(digest) {
		return func() {}
	}
	key := blobKey{dir: normalizeBlobDir(blobsDir), digest: digest}
	blobs.mu.Lock()
	for blobs.writing[key] || blobs.deleting[key] {
		blobs.cond.Wait()
	}
	blobs.writing[key] = true
	blobs.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			blobs.mu.Lock()
			delete(blobs.writing, key)
			blobs.cond.Broadcast()
			blobs.mu.Unlock()
		})
	}
}

func normalizeBlobDir(dir string) string {
	clean := filepath.Clean(dir)
	if runtime.GOOS == "windows" {
		return strings.ToLower(clean)
	}
	return clean
}

// HoldBlobs prevents orphan deletion in blobsDir while a consistent read snapshot
// (such as project export) is open. Any in-flight deletions in blobsDir finish
// before HoldBlobs returns, so files visible to a subsequently opened SQLite
// snapshot stay on disk until the returned release function runs.
func HoldBlobs(blobsDir string) func() {
	if blobsDir == "" {
		return func() {}
	}
	dir := normalizeBlobDir(blobsDir)
	blobs.mu.Lock()
	for {
		activeDelete := false
		for key := range blobs.deleting {
			if key.dir == dir {
				activeDelete = true
				break
			}
		}
		if !activeDelete {
			break
		}
		blobs.cond.Wait()
	}
	blobs.holds[dir]++
	blobs.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			blobs.mu.Lock()
			if n := blobs.holds[dir]; n <= 1 {
				delete(blobs.holds, dir)
			} else {
				blobs.holds[dir] = n - 1
			}
			blobs.mu.Unlock()
		})
	}
}

// PinBlob prevents concurrent orphan deletion of (blobsDir, digest) while a
// writer stages the blob outside SQLite writeMu and commits its metadata row.
func PinBlob(blobsDir, digest string) func() {
	if blobsDir == "" || !IsValidSHA256(digest) {
		return func() {}
	}
	key := blobKey{dir: normalizeBlobDir(blobsDir), digest: digest}
	blobs.mu.Lock()
	for blobs.deleting[key] {
		blobs.cond.Wait()
	}
	blobs.pins[key]++
	blobs.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			blobs.mu.Lock()
			if n := blobs.pins[key]; n <= 1 {
				delete(blobs.pins, key)
			} else {
				blobs.pins[key] = n - 1
			}
			blobs.mu.Unlock()
		})
	}
}

// ClaimUnpinnedForDeletion atomically marks unpinned digests as deleting so no
// concurrent upload can race with filesystem removal. Must be paired with
// ReleaseDeletionClaims (or DeleteClaimedBlobs).
func ClaimUnpinnedForDeletion(blobsDir string, digests []string) []string {
	if blobsDir == "" || len(digests) == 0 {
		return nil
	}
	dir := normalizeBlobDir(blobsDir)
	seen := make(map[string]struct{}, len(digests))
	var claimed []string
	blobs.mu.Lock()
	if blobs.holds[dir] > 0 {
		blobs.mu.Unlock()
		return nil
	}
	for _, digest := range digests {
		if !IsValidSHA256(digest) {
			continue
		}
		if _, dup := seen[digest]; dup {
			continue
		}
		seen[digest] = struct{}{}
		key := blobKey{dir: dir, digest: digest}
		if blobs.pins[key] > 0 || blobs.writing[key] || blobs.deleting[key] {
			continue
		}
		blobs.deleting[key] = true
		claimed = append(claimed, digest)
	}
	blobs.mu.Unlock()
	return claimed
}

// ReleaseDeletionClaims unmarks digests previously claimed with ClaimUnpinnedForDeletion.
func ReleaseDeletionClaims(blobsDir string, digests []string) {
	if blobsDir == "" || len(digests) == 0 {
		return
	}
	dir := normalizeBlobDir(blobsDir)
	blobs.mu.Lock()
	for _, digest := range digests {
		delete(blobs.deleting, blobKey{dir: dir, digest: digest})
	}
	blobs.cond.Broadcast()
	blobs.mu.Unlock()
}

// DeleteClaimedBlobs removes claimed blobs that are not referenced by any backup
// database in backupsDir, then releases all deletion claims.
func DeleteClaimedBlobs(ctx context.Context, blobsDir, backupsDir string, claimed []string) error {
	defer ReleaseDeletionClaims(blobsDir, claimed)
	if blobsDir == "" || len(claimed) == 0 {
		return nil
	}
	keep, err := referencedByBackups(ctx, backupsDir, claimed)
	if err != nil {
		// Fail safe: if any backup DB could not be inspected, keep all candidates.
		return err
	}
	for _, digest := range claimed {
		if _, referenced := keep[digest]; referenced {
			continue
		}
		if path := BlobPath(blobsDir, digest); path != "" {
			_ = os.Remove(path)
		}
	}
	return nil
}

func openReadOnlySQLite(path string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	var uri url.URL
	uri.Scheme = "file"
	uri.Path = filepath.ToSlash(absolute)
	if !strings.HasPrefix(uri.Path, "/") {
		uri.Path = "/" + uri.Path
	}
	query := url.Values{}
	query.Set("mode", "ro")
	query.Add("_pragma", "busy_timeout(2000)")
	uri.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}

func referencedByBackups(ctx context.Context, backupsDir string, candidates []string) (map[string]struct{}, error) {
	referenced := make(map[string]struct{})
	if backupsDir == "" || len(candidates) == 0 {
		return referenced, nil
	}
	entries, err := os.ReadDir(backupsDir)
	if errors.Is(err, os.ErrNotExist) {
		return referenced, nil
	}
	if err != nil {
		return nil, err
	}
	remaining := make([]string, 0, len(candidates))
	for _, digest := range candidates {
		if IsValidSHA256(digest) {
			remaining = append(remaining, digest)
		}
	}
	for _, entry := range entries {
		if len(remaining) == 0 {
			break
		}
		if entry.IsDir() || !backupFilePattern.MatchString(entry.Name()) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		backupPath := filepath.Join(backupsDir, entry.Name())
		found, err := queryReferencedDigests(ctx, backupPath, remaining)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			continue
		}
		for digest := range found {
			referenced[digest] = struct{}{}
		}
		next := remaining[:0]
		for _, digest := range remaining {
			if _, ok := referenced[digest]; !ok {
				next = append(next, digest)
			}
		}
		remaining = next
	}
	return referenced, nil
}

func queryReferencedDigests(ctx context.Context, dbPath string, digests []string) (map[string]struct{}, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return nil, err
	}
	db, err := openReadOnlySQLite(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	var hasFiles int
	if err := db.QueryRowContext(ctx, "SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'files'").Scan(&hasFiles); errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}

	found := make(map[string]struct{})
	for start := 0; start < len(digests); start += backupQueryChunk {
		end := min(start+backupQueryChunk, len(digests))
		chunk := digests[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, len(chunk))
		for i, d := range chunk {
			args[i] = d
		}
		rows, err := db.QueryContext(ctx, "SELECT DISTINCT sha256 FROM files WHERE sha256 IN ("+placeholders+")", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var digest string
			if err := rows.Scan(&digest); err != nil {
				_ = rows.Close()
				return nil, err
			}
			found[digest] = struct{}{}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return found, nil
}

// MigrationStats summarizes legacy inline SQLite BLOBs migrated to external CAS files.
type MigrationStats struct {
	MigratedFiles int
	MigratedBytes int64
}

// MigrateInlineBlobs smoothly moves legacy inline files.data BLOBs into the
// content-addressed blob directory one file at a time, writing to disk outside
// SQLite writeMu and clearing files.data in short transactions.
func (store Store) MigrateInlineBlobs(ctx context.Context) (MigrationStats, error) {
	var stats MigrationStats
	blobsDir := store.blobsDir()
	if blobsDir == "" || store.Events == nil {
		return stats, nil
	}
	afterID := ""
	for {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		ids, err := store.listInlineFileIDs(ctx, afterID, migrateBatchLimit)
		if err != nil {
			return stats, err
		}
		if len(ids) == 0 {
			return stats, nil
		}
		for _, id := range ids {
			afterID = id
			if err := ctx.Err(); err != nil {
				return stats, err
			}
			migrated, size, err := store.migrateOneInlineFile(ctx, blobsDir, id)
			if err != nil {
				return stats, err
			}
			if migrated {
				stats.MigratedFiles++
				stats.MigratedBytes += size
			}
		}
	}
}

func (store Store) listInlineFileIDs(ctx context.Context, afterID string, limit int) ([]string, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if afterID == "" {
		rows, err = store.Events.DB().QueryContext(ctx, "SELECT id FROM files WHERE length(data) > 0 ORDER BY id LIMIT ?", limit)
	} else {
		rows, err = store.Events.DB().QueryContext(ctx, "SELECT id FROM files WHERE id > ? AND length(data) > 0 ORDER BY id LIMIT ?", afterID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0, limit)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (store Store) migrateOneInlineFile(ctx context.Context, blobsDir, id string) (bool, int64, error) {
	var data []byte
	err := store.Events.DB().QueryRowContext(ctx, "SELECT data FROM files WHERE id = ?", id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, err
	}
	if len(data) == 0 {
		return false, 0, nil
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	size := int64(len(data))

	unpin := PinBlob(blobsDir, digest)
	defer unpin()

	if err := WriteBlob(blobsDir, digest, data); err != nil {
		return false, 0, err
	}
	// Release payload buffer before acquiring the SQLite writer lock.
	data = nil

	var affected int64
	err = store.Events.Within(ctx, func(tx *eventstore.Transaction) error {
		res, execErr := tx.SQL().ExecContext(
			ctx,
			"UPDATE files SET sha256 = ?, size = ?, data = x'' WHERE id = ? AND length(data) > 0",
			digest, size, id,
		)
		if execErr != nil {
			return execErr
		}
		affected, _ = res.RowsAffected()
		return nil
	})
	if err != nil {
		return false, 0, err
	}
	return affected > 0, size, nil
}

// PruneStats summarizes unreferenced blob files reclaimed by PruneOrphanBlobs.
type PruneStats struct {
	RemovedFiles int
	RemovedBytes int64
}

// PruneCandidateBlobs removes the given candidate digests if they are not pinned,
// not referenced in the live database, and not referenced by any backup in backupsDir.
func (store Store) PruneCandidateBlobs(ctx context.Context, candidates []string, backupsDir string) error {
	blobsDir := store.blobsDir()
	if blobsDir == "" || store.Events == nil || len(candidates) == 0 || store.Events.HasActiveBackup() {
		return nil
	}
	var claimed []string
	err := store.Events.Within(ctx, func(tx *eventstore.Transaction) error {
		if store.Events.HasActiveBackup() {
			return nil
		}
		unreferenced := make([]string, 0, len(candidates))
		seen := make(map[string]struct{}, len(candidates))
		for _, digest := range candidates {
			if !IsValidSHA256(digest) {
				continue
			}
			if _, dup := seen[digest]; dup {
				continue
			}
			seen[digest] = struct{}{}
			var found int
			queryErr := tx.SQL().QueryRowContext(ctx, "SELECT 1 FROM files WHERE sha256 = ? LIMIT 1", digest).Scan(&found)
			if errors.Is(queryErr, sql.ErrNoRows) {
				unreferenced = append(unreferenced, digest)
			} else if queryErr != nil {
				return queryErr
			}
		}
		if len(unreferenced) > 0 {
			tx.AfterCommit(func() {
				if !store.Events.HasActiveBackup() {
					claimed = ClaimUnpinnedForDeletion(blobsDir, unreferenced)
				}
			})
		}
		return nil
	})
	if err != nil || len(claimed) == 0 {
		return err
	}
	releaseScan, ok := store.Events.TryHoldBackupScan()
	if !ok {
		ReleaseDeletionClaims(blobsDir, claimed)
		return nil
	}
	defer releaseScan()
	return DeleteClaimedBlobs(ctx, blobsDir, backupsDir, claimed)
}

// PruneOrphanBlobs removes blob files on disk that are no longer referenced by
// either the live database or any backup .db file in backupsDir.
func (store Store) PruneOrphanBlobs(ctx context.Context, backupsDir string) (PruneStats, error) {
	var stats PruneStats
	blobsDir := store.blobsDir()
	if blobsDir == "" || store.Events == nil || store.Events.HasActiveBackup() {
		return stats, nil
	}
	onDisk, err := scanBlobsDir(blobsDir, time.Now())
	if err != nil || len(onDisk) == 0 {
		return stats, err
	}
	allDigests := make([]string, 0, len(onDisk))
	for digest := range onDisk {
		allDigests = append(allDigests, digest)
	}
	var backupRefs map[string]struct{}
	if backupsDir != "" {
		releaseScan, ok := store.Events.TryHoldBackupScan()
		if !ok {
			return stats, nil
		}
		backupRefs, err = referencedByBackups(ctx, backupsDir, allDigests)
		releaseScan()
		if err != nil {
			return stats, err
		}
	}
	candidates := make([]string, 0, len(allDigests))
	for _, digest := range allDigests {
		if _, keep := backupRefs[digest]; !keep {
			candidates = append(candidates, digest)
		}
	}
	if len(candidates) == 0 {
		return stats, nil
	}

	var claimed []string
	err = store.Events.Within(ctx, func(tx *eventstore.Transaction) error {
		if store.Events.HasActiveBackup() {
			return nil
		}
		unreferenced := make([]string, 0, len(candidates))
		for _, digest := range candidates {
			var found int
			queryErr := tx.SQL().QueryRowContext(ctx, "SELECT 1 FROM files WHERE sha256 = ? LIMIT 1", digest).Scan(&found)
			if errors.Is(queryErr, sql.ErrNoRows) {
				unreferenced = append(unreferenced, digest)
			} else if queryErr != nil {
				return queryErr
			}
		}
		if len(unreferenced) > 0 {
			tx.AfterCommit(func() {
				if !store.Events.HasActiveBackup() {
					claimed = ClaimUnpinnedForDeletion(blobsDir, unreferenced)
				}
			})
		}
		return nil
	})
	if err != nil || len(claimed) == 0 {
		return stats, err
	}
	defer ReleaseDeletionClaims(blobsDir, claimed)

	releaseScan, ok := store.Events.TryHoldBackupScan()
	if !ok {
		return stats, nil
	}
	defer releaseScan()
	if store.Events.HasActiveBackup() {
		return stats, nil
	}
	recheckRefs, err := referencedByBackups(ctx, backupsDir, claimed)
	if err != nil {
		return stats, err
	}
	for _, digest := range claimed {
		if _, keep := recheckRefs[digest]; keep {
			continue
		}
		path := BlobPath(blobsDir, digest)
		if path == "" {
			continue
		}
		if err := os.Remove(path); err == nil {
			stats.RemovedFiles++
			stats.RemovedBytes += onDisk[digest]
		}
	}
	return stats, nil
}

func scanBlobsDir(blobsDir string, now time.Time) (map[string]int64, error) {
	found := make(map[string]int64)
	shards, err := os.ReadDir(blobsDir)
	if errors.Is(err, os.ErrNotExist) {
		return found, nil
	}
	if err != nil {
		return nil, err
	}
	for _, shard := range shards {
		if !shard.IsDir() || len(shard.Name()) != 2 {
			continue
		}
		shardPath := filepath.Join(blobsDir, shard.Name())
		entries, err := os.ReadDir(shardPath)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp") {
				if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && now.Sub(info.ModTime()) > staleTempThreshold {
					_ = os.Remove(filepath.Join(shardPath, name))
				}
				continue
			}
			if !IsValidSHA256(name) || name[:2] != shard.Name() {
				continue
			}
			info, err := entry.Info()
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if info.Mode().IsRegular() {
				found[name] = info.Size()
			}
		}
	}
	return found, nil
}
