// Package data manages directory usage independently of
// the HTTP layer. Slow usage scans are shared and never hold the database writer.
package data

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/files"
	"github.com/daidr/Ariadne/internal/fsutil"
)

type Usage struct {
	Home     string `json:"home"`
	Database int64  `json:"database"`
	Blobs    int64  `json:"blobs,omitempty"`
	Plugins  *int64 `json:"plugins"`
}
type Options struct {
	Events             *eventstore.Store
	Home, DatabasePath string
	Now                func() time.Time
	Scan               func(context.Context, string) *int64
	Measure            func(context.Context, string, []string) fsutil.StorageSizes
	ScanTTL            time.Duration
}
type scan struct {
	done       chan struct{}
	bytes      *int64
	generation uint64
}
type Store struct {
	options        Options
	mu             sync.Mutex
	ctx            context.Context
	cancel         context.CancelFunc
	closed         bool
	pending        *scan
	known          bool
	bytes          *int64
	expires        time.Time
	generation     uint64
	storage        *storageScan
	storagePending *storageScan
}

func New(options Options) (*Store, error) {
	if options.Events == nil || options.Home == "" || options.DatabasePath == "" {
		return nil, errors.New("data store events, home, and database path are required")
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.Scan == nil {
		options.Scan = fsutil.DiskUsage
	}
	if options.Measure == nil {
		options.Measure = fsutil.MeasureStorage
	}
	if options.ScanTTL <= 0 {
		options.ScanTTL = 30 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	store := &Store{options: options, ctx: ctx, cancel: cancel}
	store.storage = store.readStorageCache()
	return store, nil
}
func (store *Store) blobsDir() string {
	if dir := store.options.Events.BlobsDir(); dir != "" {
		return dir
	}
	if store.options.DatabasePath != "" && store.options.DatabasePath != ":memory:" {
		return filepath.Join(filepath.Dir(store.options.DatabasePath), "blobs")
	}
	return ""
}
func fileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// Summary reports database size (including external attachment blobs)
// without walking managed workspace/plugin directories.
func (store *Store) Summary() (Usage, error) {
	result := Usage{Home: store.options.Home}
	for _, path := range []string{store.options.DatabasePath, store.options.DatabasePath + "-wal", store.options.DatabasePath + "-shm"} {
		size, err := fileSize(path)
		if err != nil {
			return Usage{}, err
		}
		result.Database += size
	}
	blobBytes, err := files.DirBytes(store.blobsDir())
	if err != nil {
		return Usage{}, err
	}
	result.Blobs = blobBytes
	result.Database += blobBytes
	return result, nil
}

func (store *Store) Usage(ctx context.Context) (Usage, error) {
	result, err := store.Summary()
	if err != nil {
		return Usage{}, err
	}
	result.Plugins, err = store.plugins(ctx)
	return result, err
}
func (store *Store) plugins(ctx context.Context) (*int64, error) {
	store.mu.Lock()
	if store.closed {
		store.mu.Unlock()
		return nil, errors.New("data store is closed")
	}
	if store.known && store.options.Now().Before(store.expires) {
		value := store.bytes
		store.mu.Unlock()
		return copyBytes(value), nil
	}
	work := store.pending
	if work == nil {
		work = &scan{done: make(chan struct{}), generation: store.generation}
		store.pending = work
		go func() {
			dir := filepath.Join(store.options.Home, "plugins")
			var bytes *int64
			if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
				zero := int64(0)
				bytes = &zero
			} else {
				ctx, cancel := context.WithTimeout(store.ctx, time.Minute)
				bytes = store.options.Scan(ctx, dir)
				cancel()
			}
			store.mu.Lock()
			work.bytes = bytes
			if !store.closed && work.generation == store.generation {
				store.known = true
				store.bytes = bytes
				store.expires = store.options.Now().Add(store.options.ScanTTL)
			}
			store.pending = nil
			close(work.done)
			store.mu.Unlock()
		}()
	}
	store.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-work.done:
		return copyBytes(work.bytes), nil
	}
}

// InvalidateUsage is called after worktree removal or a source change. An older
// scan may finish, so waiters share it, but it cannot become a fresh cache entry.
func (store *Store) InvalidateUsage() {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.known = false
	store.generation++
	store.bytes = nil
	store.expires = time.Time{}
	store.storage = nil
	_ = os.Remove(store.storageCachePath())
	if store.storagePending != nil {
		store.storagePending.cancel()
	}
}

func (store *Store) Close() {
	store.mu.Lock()
	store.closed = true
	store.cancel()
	store.bytes = nil
	store.known = false
	store.storage = nil
	measuring := store.storagePending
	work := store.pending
	store.mu.Unlock()
	if work != nil {
		<-work.done
	}
	if measuring != nil {
		<-measuring.done
	}
}
func copyBytes(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
