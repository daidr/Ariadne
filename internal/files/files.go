// Package files stores attachment metadata in SQLite and binary payloads in
// content-addressed files on disk (with inline BLOB fallback for in-memory
// stores and unmigrated legacy rows).
package files

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/textutil"
)

const MaxFileBytes = 50 * 1024 * 1024
const MaxImageBytes = 10 * 1024 * 1024
const MaxPreviewBytes = 10 * 1024 * 1024
const MaxTextBytes = 1024 * 1024
const SpreadsheetMIME = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

const Schema = `CREATE TABLE IF NOT EXISTS files (
 id TEXT PRIMARY KEY, project_id TEXT NOT NULL, mime TEXT NOT NULL,
 size INTEGER NOT NULL, sha256 TEXT NOT NULL, data BLOB NOT NULL, created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS files_hash ON files (project_id, sha256);
CREATE INDEX IF NOT EXISTS files_sha256 ON files (sha256);
CREATE INDEX IF NOT EXISTS files_inline_data ON files (id) WHERE length(data) > 0;`

type Stored struct {
	ID   string `json:"id"`
	URL  string `json:"url"`
	MIME string `json:"mime"`
	Size int64  `json:"size"`
}
type Info struct {
	MIME string `json:"mime"`
	Size int64  `json:"size"`
}
type Content struct {
	MIME string
	Data []byte
}
type Opened struct {
	MIME   string
	Size   int64
	Digest string
	Reader io.ReadCloser
}
type Store struct {
	Events   *eventstore.Store
	BlobsDir string
	Now      func() time.Time
}

func (store Store) blobsDir() string {
	if store.BlobsDir != "" {
		return store.BlobsDir
	}
	if store.Events != nil {
		return store.Events.BlobsDir()
	}
	return ""
}

func (store Store) defaultBackupsDir() string {
	if store.Events != nil {
		if dbPath := store.Events.Path(); dbPath != "" {
			return filepath.Join(filepath.Dir(dbPath), "backups")
		}
	}
	return ""
}

func IsImage(mime string) bool {
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/avif":
		return true
	}
	return false
}

func IsText(data []byte) bool { return utf8.Valid(data) && !bytes.ContainsRune(data, 0) }

func isSafeZipDocument(mime string) bool {
	switch mime {
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"application/vnd.oasis.opendocument.text",
		"application/vnd.oasis.opendocument.spreadsheet",
		"application/vnd.oasis.opendocument.presentation",
		"application/epub+zip",
		"application/java-archive":
		return true
	}
	return false
}

func isSafeAudio(mime string) bool {
	switch mime {
	case "audio/mpeg", "audio/wave", "audio/ogg", "audio/flac", "audio/aiff", "application/ogg":
		return true
	}
	return false
}

func isInlineServed(mime string) bool {
	return IsImage(mime) || mime == "text/plain" || mime == "video/mp4" || mime == "video/webm"
}

func binaryAttachmentMIME(given, detected string, data []byte) string {
	switch {
	case detected == "application/zip" || bytes.HasPrefix(data, []byte("PK\x05\x06")):
		if isSafeZipDocument(given) {
			return given
		}
		return "application/zip"
	case detected == "application/pdf":
		return "application/pdf"
	case detected == "application/x-gzip":
		return "application/gzip"
	case isSafeAudio(detected):
		return detected
	case bytes.HasPrefix(data, []byte{0x37, 0x7a, 0xbc, 0xaf, 0x27, 0x1c}):
		return "application/x-7z-compressed"
	case bytes.HasPrefix(data, []byte("Rar!\x1a\x07")):
		return "application/vnd.rar"
	case len(data) >= 4 && data[0] == 'B' && data[1] == 'Z' && data[2] == 'h' && data[3] >= '1' && data[3] <= '9':
		return "application/x-bzip2"
	case bytes.HasPrefix(data, []byte{0xfd, 0x37, 0x7a, 0x58, 0x5a, 0x00}):
		return "application/x-xz"
	case bytes.HasPrefix(data, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		return "application/zstd"
	case len(data) >= 263 && bytes.Equal(data[257:262], []byte("ustar")):
		return "application/x-tar"
	default:
		return "application/octet-stream"
	}
}

// Prepared holds pre-validated attachment metadata and digest computed outside
// SQLite write transactions so Save and SavePreparedTx avoid hashing or content
// sniffing while holding the database writer lock.
type Prepared struct {
	MIME          string
	Digest        string
	Data          []byte
	stagedDir     string
	stagedCreated bool
}

// StagedCreated reports whether Stage wrote a brand-new blob file to disk.
func (prepared Prepared) StagedCreated() bool {
	return prepared.stagedCreated
}

// Stage atomically writes prepared bytes to the external content-addressed blob
// store outside any SQLite write transaction and pins the digest until the
// returned unpin function is called (after the metadata transaction finishes).
func (store Store) Stage(prepared *Prepared) (func(), error) {
	blobsDir := store.blobsDir()
	if blobsDir == "" || len(prepared.Data) == 0 {
		return func() {}, nil
	}
	normalized := normalizeBlobDir(blobsDir)
	unpin := PinBlob(blobsDir, prepared.Digest)
	created, err := writeBlob(blobsDir, prepared.Digest, prepared.Data)
	if err != nil {
		unpin()
		return nil, err
	}
	prepared.stagedDir = normalized
	prepared.stagedCreated = created
	return unpin, nil
}

func resolveMIME(mime string, data []byte, allowAttachment bool) (string, error) {
	given := textutil.Lower(textutil.Trim(strings.SplitN(mime, ";", 2)[0]))
	detected := textutil.Lower(textutil.Trim(strings.SplitN(http.DetectContentType(data), ";", 2)[0]))
	if IsImage(given) {
		return given, nil
	}
	if !allowAttachment {
		if given == "" {
			given = "?"
		}
		return "", domainerr.New("error.fileType", map[string]any{"type": given})
	}
	switch {
	case (given == "" || given == "application/octet-stream") && IsImage(detected):
		return detected, nil
	case (given == "" || given == "application/octet-stream") && len(data) >= 12 && string(data[4:12]) == "ftypavif":
		return "image/avif", nil
	case detected == "video/mp4" || detected == "video/webm":
		return detected, nil
	case isSpreadsheet(data):
		return SpreadsheetMIME, nil
	case detected == "application/zip" || bytes.HasPrefix(data, []byte("PK\x05\x06")):
		if isSafeZipDocument(given) {
			return given, nil
		}
		return "application/zip", nil
	case detected == "application/pdf":
		return "application/pdf", nil
	case IsText(data) && (len(data) > 0 || given == "" || given == "application/octet-stream" || strings.HasPrefix(given, "text/")):
		return "text/plain", nil
	default:
		return binaryAttachmentMIME(given, detected, data), nil
	}
}

// Prepare validates size/type, sniffs MIME, and hashes attachment bytes so the
// CPU-bound work happens before entering a SQLite write transaction.
func Prepare(mime string, data []byte, allowAttachment bool) (Prepared, error) {
	limit := MaxImageBytes
	if allowAttachment {
		limit = MaxFileBytes
	}
	if len(data) > limit {
		return Prepared{}, domainerr.New("error.fileTooLarge", map[string]any{"max": limit / 1024 / 1024})
	}
	resolved, err := resolveMIME(mime, data, allowAttachment)
	if err != nil {
		return Prepared{}, err
	}
	hash := sha256.Sum256(data)
	return Prepared{
		MIME:   resolved,
		Digest: hex.EncodeToString(hash[:]),
		Data:   data,
	}, nil
}

func nonNilBytes(data []byte) []byte {
	if data == nil {
		return []byte{}
	}
	return data
}

func (store Store) Save(ctx context.Context, project, mime string, data []byte, allowAttachment bool) (stored Stored, err error) {
	prepared, prepErr := Prepare(mime, data, allowAttachment)
	if prepErr != nil {
		var domain *domainerr.Error
		if errors.As(prepErr, &domain) && domain.Key == "error.fileTooLarge" {
			return Stored{}, prepErr
		}
		var exists int
		if err := store.Events.DB().QueryRowContext(ctx, "SELECT 1 FROM projects WHERE id = ?", project).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return Stored{}, domainerr.NotFound(project)
			}
			return Stored{}, err
		}
		return Stored{}, prepErr
	}
	var exists int
	if err := store.Events.DB().QueryRowContext(ctx, "SELECT 1 FROM projects WHERE id = ?", project).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Stored{}, domainerr.NotFound(project)
		}
		return Stored{}, err
	}
	unpin, err := store.Stage(&prepared)
	if err != nil {
		return Stored{}, err
	}
	err = store.Events.Within(ctx, func(tx *eventstore.Transaction) error {
		stored, err = store.SavePreparedTx(ctx, tx, project, prepared)
		return err
	})
	unpin()
	if err != nil {
		if prepared.stagedCreated {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			_ = store.PruneCandidateBlobs(cleanupCtx, []string{prepared.Digest}, store.defaultBackupsDir())
			cancel()
		}
		return Stored{}, err
	}
	return stored, nil
}

// SavePreparedTx persists an attachment prepared outside the transaction so
// deduplication and insertion commit atomically with the caller's events.
func (store Store) SavePreparedTx(ctx context.Context, tx *eventstore.Transaction, project string, prepared Prepared) (Stored, error) {
	var exists int
	if err := tx.SQL().QueryRowContext(ctx, "SELECT 1 FROM projects WHERE id = ?", project).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Stored{}, domainerr.NotFound(project)
		}
		return Stored{}, err
	}
	blobsDir := store.blobsDir()
	if blobsDir != "" && len(prepared.Data) > 0 && prepared.stagedDir != normalizeBlobDir(blobsDir) {
		unpin := PinBlob(blobsDir, prepared.Digest)
		defer unpin()
		if err := WriteBlob(blobsDir, prepared.Digest, prepared.Data); err != nil {
			return Stored{}, err
		}
	}
	var (
		id        string
		inlineLen int64
	)
	err := tx.SQL().QueryRowContext(ctx, "SELECT id, length(data) FROM files WHERE project_id = ? AND sha256 = ? AND mime = ?", project, prepared.Digest, prepared.MIME).Scan(&id, &inlineLen)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Stored{}, err
	}
	if id != "" {
		if blobsDir != "" && inlineLen > 0 {
			if _, err := tx.SQL().ExecContext(ctx, "UPDATE files SET data = x'' WHERE id = ?", id); err != nil {
				return Stored{}, err
			}
		}
		return Stored{ID: id, URL: "/api/files/" + id, MIME: prepared.MIME, Size: int64(len(prepared.Data))}, nil
	}
	random := make([]byte, 18)
	if _, err := rand.Read(random); err != nil {
		return Stored{}, err
	}
	id = "fil_" + base64.RawURLEncoding.EncodeToString(random)
	now := time.Now()
	if store.Now != nil {
		now = store.Now()
	}
	if blobsDir != "" {
		if _, err := tx.SQL().ExecContext(ctx, "INSERT INTO files (id, project_id, mime, size, sha256, data, created_at) VALUES (?, ?, ?, ?, ?, x'', ?)", id, project, prepared.MIME, len(prepared.Data), prepared.Digest, now.UnixMilli()); err != nil {
			return Stored{}, err
		}
	} else {
		if _, err := tx.SQL().ExecContext(ctx, "INSERT INTO files (id, project_id, mime, size, sha256, data, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)", id, project, prepared.MIME, len(prepared.Data), prepared.Digest, nonNilBytes(prepared.Data), now.UnixMilli()); err != nil {
			return Stored{}, err
		}
	}
	return Stored{ID: id, URL: "/api/files/" + id, MIME: prepared.MIME, Size: int64(len(prepared.Data))}, nil
}

// SaveTx lets an artifact and its inline images commit or roll back together.
// Prefer Prepare + SavePreparedTx when the bytes are known before opening tx.
func (store Store) SaveTx(ctx context.Context, tx *eventstore.Transaction, project, mime string, data []byte, allowAttachment bool) (Stored, error) {
	limit := MaxImageBytes
	if allowAttachment {
		limit = MaxFileBytes
	}
	if len(data) > limit {
		return Stored{}, domainerr.New("error.fileTooLarge", map[string]any{"max": limit / 1024 / 1024})
	}
	var exists int
	if err := tx.SQL().QueryRowContext(ctx, "SELECT 1 FROM projects WHERE id = ?", project).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Stored{}, domainerr.NotFound(project)
		}
		return Stored{}, err
	}
	prepared, err := Prepare(mime, data, allowAttachment)
	if err != nil {
		return Stored{}, err
	}
	return store.SavePreparedTx(ctx, tx, project, prepared)
}

func (store Store) Info(ctx context.Context, project, id string) (*Info, error) {
	var info Info
	err := store.Events.DB().QueryRowContext(ctx, "SELECT mime, size FROM files WHERE id = ? AND project_id = ?", id, project).Scan(&info.MIME, &info.Size)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &info, nil
}

// Open streams an attachment from its external content-addressed blob file when
// available, falling back to inline SQLite BLOBs for in-memory stores and
// unmigrated legacy rows.
func (store Store) Open(ctx context.Context, id string) (Opened, error) {
	var (
		mime      string
		size      int64
		digest    string
		inlineLen int64
	)
	err := store.Events.DB().QueryRowContext(
		ctx,
		"SELECT mime, size, sha256, length(data) FROM files WHERE id = ?",
		id,
	).Scan(&mime, &size, &digest, &inlineLen)
	if errors.Is(err, sql.ErrNoRows) {
		return Opened{}, domainerr.NotFound(id)
	}
	if err != nil {
		return Opened{}, err
	}
	if size <= 0 {
		return Opened{
			MIME:   mime,
			Size:   0,
			Digest: digest,
			Reader: io.NopCloser(bytes.NewReader(nil)),
		}, nil
	}
	blobsDir := store.blobsDir()
	if blobsDir != "" {
		f, ok, openErr := OpenBlob(blobsDir, digest)
		if openErr != nil {
			return Opened{}, openErr
		}
		if ok {
			info, statErr := f.Stat()
			if statErr != nil {
				_ = f.Close()
				return Opened{}, statErr
			}
			if info.Size() == size {
				return Opened{
					MIME:   mime,
					Size:   size,
					Digest: digest,
					Reader: f,
				}, nil
			}
			_ = f.Close()
			if inlineLen == 0 {
				return Opened{}, fmt.Errorf("files: attachment blob %s size mismatch for %s (got %d, want %d)", digest, id, info.Size(), size)
			}
		}
	}
	if inlineLen > 0 {
		var (
			freshDigest string
			freshSize   int64
			data        []byte
		)
		if err := store.Events.DB().QueryRowContext(ctx, "SELECT sha256, size, data FROM files WHERE id = ?", id).Scan(&freshDigest, &freshSize, &data); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return Opened{}, domainerr.NotFound(id)
			}
			return Opened{}, err
		}
		if len(data) > 0 {
			return Opened{
				MIME:   mime,
				Size:   int64(len(data)),
				Digest: freshDigest,
				Reader: io.NopCloser(bytes.NewReader(data)),
			}, nil
		}
		// Background migration may have moved this row's inline BLOB to disk between
		// the metadata query and the data query; open the migrated blob file.
		if blobsDir != "" && freshSize > 0 {
			f, ok, openErr := OpenBlob(blobsDir, freshDigest)
			if openErr != nil {
				return Opened{}, openErr
			}
			if ok {
				info, statErr := f.Stat()
				if statErr != nil {
					_ = f.Close()
					return Opened{}, statErr
				}
				if info.Size() == freshSize {
					return Opened{
						MIME:   mime,
						Size:   freshSize,
						Digest: freshDigest,
						Reader: f,
					}, nil
				}
				_ = f.Close()
				return Opened{}, fmt.Errorf("files: attachment blob %s size mismatch for %s (got %d, want %d)", freshDigest, id, info.Size(), freshSize)
			}
		}
		digest = freshDigest
	}
	return Opened{}, fmt.Errorf("files: attachment blob %s missing for %s: %w", digest, id, os.ErrNotExist)
}

func (store Store) Read(ctx context.Context, id string) (Content, error) {
	if store.blobsDir() == "" {
		var content Content
		err := store.Events.DB().QueryRowContext(ctx, "SELECT mime, data FROM files WHERE id = ?", id).Scan(&content.MIME, &content.Data)
		if errors.Is(err, sql.ErrNoRows) {
			return Content{}, domainerr.NotFound(id)
		}
		return content, err
	}
	opened, err := store.Open(ctx, id)
	if err != nil {
		return Content{}, err
	}
	defer opened.Reader.Close()
	if opened.Size <= 0 {
		return Content{MIME: opened.MIME, Data: []byte{}}, nil
	}
	if opened.Size <= MaxFileBytes {
		data := make([]byte, opened.Size)
		if _, err := io.ReadFull(opened.Reader, data); err != nil {
			return Content{}, err
		}
		return Content{MIME: opened.MIME, Data: data}, nil
	}
	data, err := io.ReadAll(opened.Reader)
	if err != nil {
		return Content{}, err
	}
	return Content{MIME: opened.MIME, Data: data}, nil
}

const fileBlobChunkBytes = 1 << 20 // retained for test fixtures spanning multi-MiB ranges

// sqliteBlobReader serves inline SQLite BLOBs lazily on first Read (so HEAD and
// 304 Not Modified never load the BLOB) and reads the row at most once, avoiding
// repeated SQLite substr() full-BLOB scans. If background migration moves the row
// to an external CAS file before the first Read, it seamlessly switches to the file.
type sqliteBlobReader struct {
	ctx      context.Context
	db       *sql.DB
	blobsDir string
	id       string
	size     int64
	offset   int64
	loaded   bool
	data     []byte
	file     *os.File
	reads    int
}

func (r *sqliteBlobReader) Close() error {
	if r.file == nil {
		return nil
	}
	err := r.file.Close()
	r.file = nil
	return err
}

func (r *sqliteBlobReader) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = r.offset + offset
	case io.SeekEnd:
		next = r.size + offset
	default:
		return 0, errors.New("files: invalid seek whence")
	}
	if next < 0 {
		return 0, errors.New("files: negative seek offset")
	}
	r.offset = next
	return r.offset, nil
}

func (r *sqliteBlobReader) Read(p []byte) (int, error) {
	if r.offset >= r.size {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	if !r.loaded {
		var (
			digest    string
			freshSize int64
			data      []byte
		)
		err := r.db.QueryRowContext(
			r.ctx,
			"SELECT sha256, size, data FROM files WHERE id = ?",
			r.id,
		).Scan(&digest, &freshSize, &data)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, io.ErrUnexpectedEOF
		}
		if err != nil {
			return 0, err
		}
		r.loaded = true
		r.reads++
		if len(data) > 0 {
			r.data = data
			if int64(len(r.data)) < r.size {
				r.size = int64(len(r.data))
			}
			if r.offset >= int64(len(r.data)) {
				return 0, io.ErrUnexpectedEOF
			}
		} else if r.blobsDir != "" && freshSize > 0 {
			f, ok, openErr := OpenBlob(r.blobsDir, digest)
			if openErr != nil {
				return 0, openErr
			}
			if !ok {
				return 0, io.ErrUnexpectedEOF
			}
			info, statErr := f.Stat()
			if statErr != nil {
				_ = f.Close()
				return 0, statErr
			}
			if info.Size() != freshSize {
				_ = f.Close()
				return 0, io.ErrUnexpectedEOF
			}
			r.file = f
			if info.Size() < r.size {
				r.size = info.Size()
			}
		} else {
			return 0, io.ErrUnexpectedEOF
		}
	}
	if r.file != nil {
		remaining := r.size - r.offset
		if remaining <= 0 {
			return 0, io.EOF
		}
		buf := p
		if int64(len(buf)) > remaining {
			buf = buf[:remaining]
		}
		n, err := r.file.ReadAt(buf, r.offset)
		r.offset += int64(n)
		return n, err
	}
	if r.offset >= int64(len(r.data)) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.offset:])
	r.offset += int64(n)
	return n, nil
}

// Serve must be registered behind httpauth.Middleware. It has no public fallback
// path, checks sha256/size metadata before touching payload bytes, and streams
// external CAS blobs directly via os.File with ETag/304 and HTTP Range support.
func (store Store) Serve(writer http.ResponseWriter, request *http.Request) {
	id := request.PathValue("fileId")
	var (
		mime      string
		size      int64
		digest    string
		inlineLen int64
	)
	err := store.Events.DB().QueryRowContext(
		request.Context(),
		"SELECT mime, size, sha256, length(data) FROM files WHERE id = ?",
		id,
	).Scan(&mime, &size, &digest, &inlineLen)
	if errors.Is(err, sql.ErrNoRows) {
		err = domainerr.NotFound(id)
	}
	if err != nil {
		domainerr.Write(writer, err)
		return
	}
	if size < 0 {
		size = 0
	}

	var content io.ReadSeeker
	if size == 0 {
		content = bytes.NewReader(nil)
	} else {
		blobsDir := store.blobsDir()
		if blobsDir != "" {
			f, ok, openErr := OpenBlob(blobsDir, digest)
			if openErr != nil {
				domainerr.Write(writer, openErr)
				return
			}
			if ok {
				info, statErr := f.Stat()
				if statErr != nil {
					_ = f.Close()
					domainerr.Write(writer, statErr)
					return
				}
				if info.Size() == size {
					defer f.Close()
					content = f
				} else {
					_ = f.Close()
					if inlineLen == 0 {
						domainerr.Write(writer, fmt.Errorf("files: attachment blob %s size mismatch for %s (got %d, want %d)", digest, id, info.Size(), size))
						return
					}
				}
			}
		}
		if content == nil {
			if inlineLen > 0 {
				fallback := &sqliteBlobReader{
					ctx:      request.Context(),
					db:       store.Events.DB(),
					blobsDir: blobsDir,
					id:       id,
					size:     inlineLen,
				}
				defer fallback.Close()
				content = fallback
			} else {
				domainerr.Write(writer, fmt.Errorf("files: attachment blob %s missing for %s: %w", digest, id, os.ErrNotExist))
				return
			}
		}
	}

	contentType := mime
	switch contentType {
	case "":
		contentType = "application/octet-stream"
	case "text/plain":
		contentType = "text/plain; charset=utf-8"
	}
	header := writer.Header()
	header.Set("Content-Type", contentType)
	header.Set("Cache-Control", "private, no-cache")
	header.Set("Cross-Origin-Resource-Policy", "same-origin")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'")
	if !isInlineServed(mime) {
		header.Set("Content-Disposition", "attachment")
	}
	if digest != "" {
		header.Set("ETag", fmt.Sprintf("%q", digest))
	}

	http.ServeContent(writer, request, "", time.Time{}, content)
}
