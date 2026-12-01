package workspaces

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/local"
	"github.com/daidr/Ariadne/internal/sources"
	"github.com/daidr/Ariadne/sdk"
)

func initHostedChangesRepo(t *testing.T) (*core.Repository, *Manager, core.ProjectView, *sdk.PullRequestInfo) {
	t.Helper()
	ctx := t.Context()
	repoDir := t.TempDir()
	initTemplateRepo(t, repoDir)

	dataDir := t.TempDir()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })

	prInfo := &sdk.PullRequestInfo{
		Number:  180,
		URL:     "https://github.com/owner/repo/pull/180",
		Title:   "Backfill totals",
		State:   "open",
		HeadSHA: "1111111111111111111111111111111111111111",
	}

	registry := sources.New()
	if _, err := registry.Register(sdk.ContextProvider{
		Info: sdk.ContextProviderInfo{Kind: "github", Provides: []string{"workspace", "repo"}},
		Connect: func(connectCtx context.Context, _ map[string]any) (sdk.Capabilities, error) {
			factory, err := local.NewWorkspaces(connectCtx, local.FactoryOptions{
				Path:         repoDir,
				DataDir:      dataDir,
				DisableClone: true,
			})
			if err != nil {
				return sdk.Capabilities{}, err
			}
			return sdk.Capabilities{
				Workspace: factory.Capability(),
				Repo: &sdk.RepoCapability{
					Remote: "owner/repo",
					DefaultBranch: func(context.Context) (string, error) {
						return "main", nil
					},
					PullRequest: func(context.Context, int) (sdk.PullRequestInfo, error) {
						return *prInfo, nil
					},
					PullRequestFor: func(context.Context, string) (*sdk.PullRequestInfo, error) {
						copyPR := *prInfo
						return &copyPR, nil
					},
					Checks: func(context.Context, string) ([]sdk.CheckInfo, error) {
						return []sdk.CheckInfo{}, nil
					},
				},
				Close: factory.Close,
			}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	manager, err := New(Options{Repository: repo, Sources: registry})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeManager(t, manager) })

	project, err := repo.CreateProject(ctx, new("Hosted"), core.ProjectStart{
		Source: core.Source{Kind: "github", Settings: map[string]any{"repository": "owner/repo"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return repo, manager, project, prInfo
}

func commitInWorkspace(t *testing.T, ws sdk.Workspace, file, content, message string, tracked bool) {
	t.Helper()
	ctx := t.Context()
	if err := ws.WriteFile(ctx, file, content); err != nil {
		t.Fatal(err)
	}
	git := local.NewGit(ws.Info().Label, "file")
	if tracked {
		res := git(ctx, []string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qam", message}, local.GitOptions{})
		if res.ExitCode != 0 {
			t.Fatalf("git commit -qam: exit=%d stderr=%s", res.ExitCode, res.Stderr)
		}
		return
	}
	for _, argv := range [][]string{
		{"add", file},
		{"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-q", "-m", message},
	} {
		res := git(ctx, argv, local.GitOptions{})
		if res.ExitCode != 0 {
			t.Fatalf("git %v: exit=%d stderr=%s", argv, res.ExitCode, res.Stderr)
		}
	}
}

func TestThreadChangesAndSyncPullRequestBackfillTotals(t *testing.T) {
	if testing.Short() {
		t.Skip("PR totals backfill matrix covered by full suite")
	}
	t.Parallel()
	ctx := t.Context()
	repo, manager, project, prInfo := initHostedChangesRepo(t)

	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Backfill and self-heal"})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := manager.ForThread(ctx, project.ID, thread.ID)
	if err != nil {
		t.Fatal(err)
	}

	// 0. Clean outer repo: ThreadChangesSince self-heals stale non-zero totals, then takes fast path.
	initial, err := manager.ThreadChanges(ctx, thread.ID)
	if err != nil || initial.Changes == nil || initial.Changes.Head == "" || initial.Changes.Head != initial.Changes.BaseHead {
		t.Fatalf("expected clean outer repo with Head==BaseHead, got %+v err=%v", initial, err)
	}
	known := &sdk.BranchRevisions{Head: initial.Changes.Head, BaseHead: initial.Changes.BaseHead}
	if err := repo.SyncBranchChanges(ctx, thread.ID, core.ChangeTotals{Files: 500, Added: 10000, Removed: 2000}); err != nil {
		t.Fatal(err)
	}
	healed, err := manager.ThreadChangesSince(ctx, thread.ID, known)
	if err != nil || healed.Unchanged {
		t.Fatalf("expected stale non-zero totals on empty outer repo to bypass Unchanged fast path, got %+v err=%v", healed, err)
	}
	if afterHeal, err := repo.GetThread(ctx, thread.ID); err != nil || !core.SameChangeTotals(afterHeal.Changes, core.ChangeTotals{}) {
		t.Fatalf("expected thread.Changes to be reconciled to zero, got %#v err=%v", afterHeal.Changes, err)
	}
	if nextPoll, err := manager.ThreadChangesSince(ctx, thread.ID, known); err != nil || !nextPoll.Unchanged {
		t.Fatalf("expected Unchanged=true once stale totals are cleared, got %+v err=%v", nextPoll, err)
	}

	// 1. ThreadChanges backfills NULL thread.Changes and is idempotent on repeat reads.
	if _, err := repo.Store.DB().ExecContext(ctx, "UPDATE threads SET changes = NULL WHERE id = ?", thread.ID); err != nil {
		t.Fatal(err)
	}
	var syncedBefore int
	if err := repo.Store.DB().QueryRowContext(ctx, "SELECT count(*) FROM events WHERE type = 'branch.changes_synced'").Scan(&syncedBefore); err != nil {
		t.Fatal(err)
	}
	commitInWorkspace(t, ws, "README.md", "hello\nsecond\nthird\n", "add lines", true)

	result, err := manager.ThreadChanges(ctx, thread.ID)
	if err != nil || result.Changes == nil {
		t.Fatalf("ThreadChanges: result=%+v err=%v", result, err)
	}
	updated, err := repo.GetThread(ctx, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	totals, ok := updated.Changes.(map[string]any)
	if !ok || totals["files"] != float64(1) || totals["added"] != float64(2) || totals["removed"] != float64(0) {
		t.Fatalf("unexpected backfilled totals: %#v", updated.Changes)
	}

	// Second call with identical state must not append another branch.changes_synced event.
	if _, err := manager.ThreadChanges(ctx, thread.ID); err != nil {
		t.Fatal(err)
	}
	var syncedAfter int
	if err := repo.Store.DB().QueryRowContext(ctx, "SELECT count(*) FROM events WHERE type = 'branch.changes_synced'").Scan(&syncedAfter); err != nil {
		t.Fatal(err)
	}
	if syncedAfter-syncedBefore != 1 {
		t.Fatalf("expected 1 new branch.changes_synced event, got %d", syncedAfter-syncedBefore)
	}

	// When uncommitted changes exist and thread.Changes is already recorded (e.g. from turnChanges),
	// ThreadChanges must not downgrade thread.Changes to commit-only totals.
	if err := repo.SyncBranchChanges(ctx, thread.ID, core.ChangeTotals{Files: 2, Added: 10, Removed: 1}); err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteFile(ctx, "draft.txt", "wip\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.ThreadChanges(ctx, thread.ID); err != nil {
		t.Fatal(err)
	}
	preserved, err := repo.GetThread(ctx, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	preservedTotals, _ := preserved.Changes.(map[string]any)
	if preservedTotals["files"] != float64(2) || preservedTotals["added"] != float64(10) {
		t.Fatalf("expected uncommitted totals to be preserved, got %#v", preserved.Changes)
	}

	// 2. SyncPullRequest backfills NULL thread.Changes and refreshes when headSha changes.
	if err := os.Remove(filepath.Join(ws.Info().Label, "draft.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Store.DB().ExecContext(ctx, "UPDATE threads SET changes = NULL WHERE id = ?", thread.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.SyncPullRequest(ctx, thread.ID, prInfo, nil); err != nil {
		t.Fatal(err)
	}
	synced2, err := repo.GetThread(ctx, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	totals2, ok := synced2.Changes.(map[string]any)
	if !ok || totals2["files"] != float64(1) || totals2["added"] != float64(2) || totals2["removed"] != float64(0) {
		t.Fatalf("expected SyncPullRequest to backfill totals, got %#v", synced2.Changes)
	}

	// Subsequent commit + new PR headSha refreshes totals.
	commitInWorkspace(t, ws, "extra.txt", "a\nb\nc\n", "add extra", false)
	prInfo.HeadSHA = "2222222222222222222222222222222222222222"
	if _, err := manager.SyncPullRequest(ctx, thread.ID, prInfo, nil); err != nil {
		t.Fatal(err)
	}
	synced3, err := repo.GetThread(ctx, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	totals3, ok := synced3.Changes.(map[string]any)
	if !ok || totals3["files"] != float64(2) || totals3["added"] != float64(5) || totals3["removed"] != float64(0) {
		t.Fatalf("expected SyncPullRequest head change to refresh totals, got %#v", synced3.Changes)
	}
}

func TestSyncBranchChangesSkipsZeroFallbackWhenUncommittedSnapshotFails(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	manager, err := New(Options{Repository: repo, Sources: sources.New()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeManager(t, manager) })
	project, err := repo.CreateProject(ctx, new("Hosted"), core.ProjectStart{
		Source: core.Source{Kind: "github", Settings: map[string]any{"repository": "owner/repo"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Uncommitted only"})
	if err != nil {
		t.Fatal(err)
	}

	changes := &sdk.BranchChanges{
		Branch:      "ariadne/wip",
		Base:        "main",
		From:        "0000000000000000000000000000000000000001",
		Head:        "0000000000000000000000000000000000000001",
		BaseHead:    "0000000000000000000000000000000000000001",
		Files:       nil,
		Uncommitted: []string{"draft.txt"},
	}

	failingBranches := &sdk.BranchCapability{
		Snapshot: func(context.Context, string) (*string, error) {
			return nil, errors.New("snapshot unavailable")
		},
		Diff: func(context.Context, string, string) ([]sdk.ChangedFile, error) {
			return nil, errors.New("diff unavailable")
		},
	}
	manager.syncBranchChanges(ctx, thread, failingBranches, changes)

	afterFailure, err := repo.GetThread(ctx, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterFailure.Changes != nil {
		t.Fatalf("expected nil thread.Changes after snapshot failure with only uncommitted files, got %#v", afterFailure.Changes)
	}
	var syncedCount int
	if err := repo.Store.DB().QueryRowContext(ctx, "SELECT count(*) FROM events WHERE type = 'branch.changes_synced'").Scan(&syncedCount); err != nil {
		t.Fatal(err)
	}
	if syncedCount != 0 {
		t.Fatalf("expected 0 branch.changes_synced events after snapshot failure, got %d", syncedCount)
	}

	// Once snapshot and diff succeed on a later attempt, thread.Changes is populated.
	snap := "0000000000000000000000000000000000000002"
	added := int64(3)
	removed := int64(0)
	workingBranches := &sdk.BranchCapability{
		Snapshot: func(context.Context, string) (*string, error) {
			return &snap, nil
		},
		Diff: func(context.Context, string, string) ([]sdk.ChangedFile, error) {
			return []sdk.ChangedFile{{Path: "draft.txt", Status: "added", Added: &added, Removed: &removed}}, nil
		},
	}
	manager.syncBranchChanges(ctx, afterFailure, workingBranches, changes)

	afterRetry, err := repo.GetThread(ctx, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	totals, ok := afterRetry.Changes.(map[string]any)
	if !ok || totals["files"] != float64(1) || totals["added"] != float64(3) || totals["removed"] != float64(0) {
		t.Fatalf("expected uncommitted snapshot retry to populate totals, got %#v", afterRetry.Changes)
	}
}

func TestThreadChangesSinceFastPathAvoidsDuplicateEmbeddedScan(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })

	var (
		embeddedActive atomic.Bool
		changesCalls   atomic.Int32
		embeddedCalls  atomic.Int32
	)
	const (
		baseHead = "1111111111111111111111111111111111111111"
		head     = "2222222222222222222222222222222222222222"
	)
	registry := sources.New()
	if _, err := registry.Register(sdk.ContextProvider{
		Info: sdk.ContextProviderInfo{Kind: "test", Provides: []string{"workspace"}},
		Connect: func(context.Context, map[string]any) (sdk.Capabilities, error) {
			return sdk.Capabilities{
				Workspace: &sdk.WorkspaceCapability{
					Branches: &sdk.BranchCapability{
						Revisions: func(context.Context, sdk.ThreadBranch, string) (sdk.BranchRevisions, error) {
							return sdk.BranchRevisions{Head: head, BaseHead: baseHead}, nil
						},
						Changes: func(context.Context, sdk.ThreadBranch, string) (*sdk.BranchChanges, error) {
							changesCalls.Add(1)
							return &sdk.BranchChanges{
								Branch:   "work",
								Base:     "main",
								From:     baseHead,
								Head:     head,
								BaseHead: baseHead,
								Files:    []sdk.ChangedFile{{Path: "main.go", Status: "modified"}},
							}, nil
						},
						EmbeddedChanges: func(context.Context, string, map[string]sdk.RepoBaseline) ([]sdk.RepoChanges, error) {
							embeddedCalls.Add(1)
							if !embeddedActive.Load() {
								return nil, nil
							}
							return []sdk.RepoChanges{{
								RepoPath: "packages/sub",
								Embedded: true,
								Changes: &sdk.BranchChanges{
									Branch:      "main",
									Base:        "main",
									From:        baseHead,
									Head:        baseHead,
									BaseHead:    baseHead,
									Uncommitted: []string{"sub.go"},
								},
							}}, nil
						},
					},
				},
			}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	manager, err := New(Options{Repository: repo, Sources: registry})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeManager(t, manager) })

	project, err := repo.CreateProject(ctx, new("FastPath"), core.ProjectStart{
		Source: core.Source{Kind: "test", Settings: map[string]any{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Embedded fast path"})
	if err != nil {
		t.Fatal(err)
	}
	branch, base := "work", "main"
	if err := repo.RecordWorkspace(ctx, thread.ID, "workspace", &branch, &base); err != nil {
		t.Fatal(err)
	}
	known := &sdk.BranchRevisions{Head: head, BaseHead: baseHead}

	// Clean embedded repos: takes unchanged fast path without calling Changes.
	res, err := manager.ThreadChangesSince(ctx, thread.ID, known)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Unchanged || changesCalls.Load() != 0 || embeddedCalls.Load() != 1 {
		t.Fatalf("clean fast path: res=%+v changesCalls=%d embeddedCalls=%d", res, changesCalls.Load(), embeddedCalls.Load())
	}

	// Newly dirty embedded repo: immediately detected, and EmbeddedChanges is NOT called twice during fall-through.
	embeddedActive.Store(true)
	changesCalls.Store(0)
	embeddedCalls.Store(0)
	res, err = manager.ThreadChangesSince(ctx, thread.ID, known)
	if err != nil {
		t.Fatal(err)
	}
	if res.Unchanged || len(res.Repos) != 2 || changesCalls.Load() != 1 || embeddedCalls.Load() != 1 {
		t.Fatalf("dirty embedded fall-through: res=%+v changesCalls=%d embeddedCalls=%d, want 1 each", res, changesCalls.Load(), embeddedCalls.Load())
	}
}

func TestThreadChangesSinceMultiSourceBoundedConcurrencyAndOrder(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })

	const totalSources = 6
	var (
		inFlight    atomic.Int32
		maxInFlight atomic.Int32
	)
	started := make(chan struct{}, totalSources)
	release := make(chan struct{})

	registry := sources.New()
	if _, err := registry.Register(sdk.ContextProvider{
		Info: sdk.ContextProviderInfo{Kind: "test", Provides: []string{"workspace"}},
		Connect: func(_ context.Context, settings map[string]any) (sdk.Capabilities, error) {
			name, _ := settings["name"].(string)
			return sdk.Capabilities{
				Workspace: &sdk.WorkspaceCapability{
					Branches: &sdk.BranchCapability{
						Changes: func(callCtx context.Context, _ sdk.ThreadBranch, _ string) (*sdk.BranchChanges, error) {
							cur := inFlight.Add(1)
							for {
								prev := maxInFlight.Load()
								if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
									break
								}
							}
							defer inFlight.Add(-1)
							started <- struct{}{}
							select {
							case <-release:
							case <-callCtx.Done():
								return nil, callCtx.Err()
							}
							return &sdk.BranchChanges{
								Branch:   "work",
								Base:     "main",
								From:     "aaaa",
								Head:     "bbbb",
								BaseHead: "aaaa",
								Files:    []sdk.ChangedFile{{Path: name + ".go", Status: "modified"}},
							}, nil
						},
					},
				},
			}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	manager, err := New(Options{Repository: repo, Sources: registry})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeManager(t, manager) })

	fileSources := make([]core.FileSource, 0, totalSources)
	for i := range totalSources {
		id := fmt.Sprintf("src_%d", i)
		fileSources = append(fileSources, core.FileSource{
			ID:       id,
			Name:     id,
			Kind:     "test",
			Settings: map[string]any{"name": id},
		})
	}
	set := core.FileSourceSet{
		PrimaryID: fileSources[0].ID,
		Sources:   fileSources,
	}
	project, err := repo.CreateProject(ctx, new("MultiSource"), core.ProjectStart{FileSources: &set})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Concurrent changes"})
	if err != nil {
		t.Fatal(err)
	}
	branch, base := "work", "main"
	if err := repo.RecordWorkspaceSource(ctx, thread.ID, fileSources[0].ID, "workspace", &branch, &base); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < totalSources; i++ {
		if err := repo.RecordSecondaryWorkspace(ctx, thread.ID, fileSources[i].ID, "workspace", &branch, &base); err != nil {
			t.Fatal(err)
		}
	}

	type outcome struct {
		changes ThreadChanges
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		ch, err := manager.ThreadChanges(ctx, thread.ID)
		done <- outcome{ch, err}
	}()

	// Wait until bounded concurrency fills all maxChangeSourceWorkers slots.
	for range maxChangeSourceWorkers {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for concurrent workers (maxInFlight=%d)", maxInFlight.Load())
		}
	}
	close(release)

	res := <-done
	if res.err != nil {
		t.Fatal(res.err)
	}
	if got := maxInFlight.Load(); got < 2 || got > maxChangeSourceWorkers {
		t.Fatalf("maxInFlight = %d, want in [2, %d]", got, maxChangeSourceWorkers)
	}
	if len(res.changes.Repos) != totalSources {
		t.Fatalf("len(Repos) = %d, want %d", len(res.changes.Repos), totalSources)
	}
	for i, item := range res.changes.Repos {
		wantID := fmt.Sprintf("src_%d", i)
		if item.SourceID != wantID {
			t.Fatalf("Repos[%d].SourceID = %q, want %q (order not preserved)", i, item.SourceID, wantID)
		}
	}
}
