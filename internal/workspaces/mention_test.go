package workspaces

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/daidr/Ariadne/internal/sources"
	"github.com/daidr/Ariadne/sdk"
)

type mentionView struct {
	mu     sync.Mutex
	tree   map[string][]sdk.DirectoryEntry
	calls  int
	onList func(context.Context, string)
}

func (view *mentionView) ReadBytes(context.Context, string, int64) ([]byte, error) {
	return nil, errors.New("not needed")
}
func (view *mentionView) List(ctx context.Context, path string) ([]sdk.DirectoryEntry, error) {
	view.mu.Lock()
	view.calls++
	entries := slices.Clone(view.tree[path])
	hook := view.onList
	view.mu.Unlock()
	if hook != nil {
		hook(ctx, path)
	}
	return entries, nil
}
func (view *mentionView) callCount() int {
	view.mu.Lock()
	defer view.mu.Unlock()
	return view.calls
}
func (view *mentionView) appendEntry(path string, entry sdk.DirectoryEntry) {
	view.mu.Lock()
	view.tree[path] = append(view.tree[path], entry)
	view.mu.Unlock()
}
func (view *mentionView) setOnList(fn func(context.Context, string)) {
	view.mu.Lock()
	view.onList = fn
	view.mu.Unlock()
}

func TestMentionRanksAndWalk(t *testing.T) {
	t.Parallel()
	files := []string{"src/file.ts", "file.txt", "other/file.ts", "profile", "中文.txt", "İFILE.md", "ΟΣ.md", "😀.md"}
	for range 40 {
		files = append(files, "same-rank.txt")
	}
	queries := []string{"", "file", "i", "i̇", "ος", "中文", ".md", "not-found"}
	tree := map[string][]sdk.DirectoryEntry{".": {{Name: "src", Kind: "directory"}, {Name: "node_modules", Kind: "directory"}, {Name: "a.txt", Kind: "file"}}, "src": {{Name: "dir", Kind: "directory"}, {Name: "b.ts", Kind: "file"}}, "src/dir": {{Name: "c.ts", Kind: "file"}}}
	view := &mentionView{tree: tree}
	walked, err := WalkMentionFiles(t.Context(), view)
	if err != nil {
		t.Fatal(err)
	}
	ranks := [][]*int{}
	selected := [][]string{}
	for _, query := range queries {
		row := []*int{}
		for _, file := range files {
			row = append(row, MentionRank(file, query))
		}
		ranks = append(ranks, row)
		selected = append(selected, selectMentions(files, query))
	}
	if len(selected[0]) != MentionFiles || len(walked) != 3 || view.calls != 3 || len(ranks) != len(queries) {
		t.Fatal("mention result unbounded or entered ignored folder")
	}
}
func TestMentionWalkBoundsEmptyTreesFilesAndPathBytes(t *testing.T) {
	t.Parallel()
	view := &mentionView{tree: map[string][]sdk.DirectoryEntry{}}
	for i := range maxMentionFiles + 10 {
		view.tree["."] = append(view.tree["."], sdk.DirectoryEntry{Name: "dir-" + string(rune(0x1000+i)), Kind: "directory"})
	}
	if _, err := WalkMentionFiles(t.Context(), view); err != nil || view.calls > maxMentionFiles {
		t.Fatal("empty directories not bounded", view.calls, err)
	}
	view = &mentionView{tree: map[string][]sdk.DirectoryEntry{}}
	for range maxMentionFiles + 100 {
		view.tree["."] = append(view.tree["."], sdk.DirectoryEntry{Name: strings.Repeat("x", 200), Kind: "file"})
	}
	files, err := WalkMentionFiles(t.Context(), view)
	if err != nil || len(files) > maxMentionFiles || len(files)*200 > maxMentionBytes {
		t.Fatal("file path bytes not bounded", len(files), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := WalkMentionFiles(ctx, view); !errors.Is(err, context.Canceled) {
		t.Fatal("walk ignored cancellation", err)
	}
}
func TestMentionCacheRefreshesHotEntriesAndClosesOnDelete(t *testing.T) {
	t.Parallel()
	repo, project, _ := testRepository(t)
	view := &mentionView{tree: map[string][]sdk.DirectoryEntry{".": {{Name: "original.txt", Kind: "file"}}}}
	registry := sources.New()
	registry.Register(sdk.ContextProvider{Info: sdk.ContextProviderInfo{Kind: "test", Provides: []string{"workspace"}}, Connect: func(context.Context, map[string]any) (sdk.Capabilities, error) {
		return sdk.Capabilities{Workspace: &sdk.WorkspaceCapability{View: func(context.Context) (sdk.SourceView, error) { return view, nil }}}, nil
	}})
	var clock atomic.Int64
	clock.Store(30000)
	manager, err := New(Options{Repository: repo, Sources: registry, Now: func() time.Time { return time.UnixMilli(clock.Load()) }})
	if err != nil {
		t.Fatal(err)
	}
	defer closeManager(t, manager)
	read := func() []string {
		t.Helper()
		files, err := manager.MentionFiles(t.Context(), project.ID, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	if got := read(); len(got) != 1 {
		t.Fatal(got)
	}
	view.appendEntry(".", sdk.DirectoryEntry{Name: "new.txt", Kind: "file"})
	clock.Store(59000)
	if len(read()) != 1 || view.callCount() != 1 {
		t.Fatalf("fresh cache not reused: calls=%d", view.callCount())
	}

	// Past refresh TTL: stale-while-revalidate returns cached entries immediately without
	// blocking on the slow background walk, and deduplicates concurrent stale requests.
	refreshStarted := make(chan struct{}, 2)
	releaseRefresh := make(chan struct{})
	view.setOnList(func(ctx context.Context, _ string) {
		refreshStarted <- struct{}{}
		select {
		case <-releaseRefresh:
		case <-ctx.Done():
		}
	})
	clock.Store(61000)
	if got := read(); len(got) != 1 || got[0] != "original.txt" {
		t.Fatalf("expected immediate stale snapshot during SWR refresh, got %v", got)
	}
	// A second call while refresh is in-flight also returns immediately and does not start another walk.
	if got := read(); len(got) != 1 || got[0] != "original.txt" {
		t.Fatalf("expected second stale call to reuse cached snapshot, got %v", got)
	}
	select {
	case <-refreshStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("background mention refresh did not start")
	}
	if calls := view.callCount(); calls != 2 {
		t.Fatalf("expected deduplicated single background refresh, got calls=%d", calls)
	}
	view.setOnList(nil)
	close(releaseRefresh)

	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := read(); len(got) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background SWR refresh did not update cached mention files")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// In-flight refresh is cancelled and waited for cleanly on Close, releasing backing slices.
	inFlightStarted := make(chan struct{}, 1)
	inFlightCancelled := make(chan struct{}, 1)
	view.setOnList(func(ctx context.Context, _ string) {
		select {
		case inFlightStarted <- struct{}{}:
		default:
		}
		<-ctx.Done()
		select {
		case inFlightCancelled <- struct{}{}:
		default:
		}
	})
	clock.Store(100000)
	_ = read()
	select {
	case <-inFlightStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("second background refresh did not start")
	}

	if err := manager.InvalidateProject(t.Context(), project.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-inFlightCancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight mention refresh was not cancelled on invalidation")
	}
	// Resource closure releases its backing slices after invalidation/close.
	config, err := manager.sourceConfig(t.Context(), project.ID)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := manager.mentions.Acquire(t.Context(), workspaceID(project.ID, ""), config.key, func(context.Context) (*mentionList, error) {
		files := []string{"retained"}
		return &mentionList{files: files, entries: buildMentionEntries(files)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	value := lease.Value
	lease.Release()
	closeManager(t, manager)
	value.mu.RLock()
	retainedFiles, retainedEntries := value.files, value.entries
	value.mu.RUnlock()
	if retainedFiles != nil || retainedEntries != nil {
		t.Fatal("closed mention list retains files or entries")
	}
}

func TestSelectMentionEntriesMatchesMentionRank(t *testing.T) {
	t.Parallel()
	files := []string{
		"src/file.ts",
		"file.txt",
		"other/file.ts",
		"a/b/c/file.go",
		"profile",
		"中文.txt",
		"docs/中文指南.md",
		"İFILE.md",
		"ΟΣ.md",
		"😀.md",
		"a/😀file.ts",
		"UPPER/SubDir/Target.tsx",
	}
	entries := buildMentionEntries(files)
	queries := []string{"", "file", "FILE", "i", "i̇", "ος", "中文", ".md", "sub", "😀", "not-found"}
	for _, query := range queries {
		got := selectMentionEntries(entries, query)
		// Compute reference order directly from MentionRank + utf16.RuneLen.
		type ref struct {
			path         string
			rank, length int
		}
		var want []ref
		for _, f := range files {
			r := MentionRank(f, query)
			if r == nil {
				continue
			}
			n := 0
			for _, ru := range f {
				n += utf16.RuneLen(ru)
			}
			want = append(want, ref{f, *r, n})
		}
		slices.SortStableFunc(want, func(a, b ref) int {
			if a.rank != b.rank {
				return a.rank - b.rank
			}
			return a.length - b.length
		})
		wantPaths := make([]string, 0, min(len(want), MentionFiles))
		for i := 0; i < len(want) && i < MentionFiles; i++ {
			wantPaths = append(wantPaths, want[i].path)
		}
		if !slices.Equal(got, wantPaths) {
			t.Fatalf("query %q: got %v, want %v", query, got, wantPaths)
		}
	}
}

func BenchmarkSelectMentionEntries(b *testing.B) {
	files := make([]string, 10000)
	for i := range files {
		files[i] = fmt.Sprintf("packages/module-%02d/src/components/Item%04d.vue", i%20, i)
	}
	entries := buildMentionEntries(files)
	b.ResetTimer()
	for b.Loop() {
		_ = selectMentionEntries(entries, "item042")
	}
}
