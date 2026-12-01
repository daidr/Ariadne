package workspaces

import (
	"context"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/daidr/Ariadne/internal/textutil"
	"github.com/daidr/Ariadne/sdk"
)

const (
	MentionFiles               = 30
	maxMentionFiles            = 20000
	maxMentionBytes            = 2 << 20
	mentionCacheIdleTTL        = 5 * time.Minute
	mentionRefreshTTL          = 30 * time.Second
	mentionRefreshRetryBackoff = 5 * time.Second
	mentionRefreshTimeout      = 20 * time.Second
)

var skippedMentionDirs = map[string]bool{"node_modules": true, ".git": true, "dist": true, "build": true, "target": true, ".venv": true, "__pycache__": true}

type mentionEntry struct {
	path      string
	lower     string
	nameStart int
	slashes   int
	utf16Len  int
}

type mentionList struct {
	mu            sync.RWMutex
	files         []string
	entries       []mentionEntry
	refreshAfter  time.Time
	refreshing    bool
	closed        bool
	cancelRefresh context.CancelFunc
}

func (list *mentionList) Close() error {
	list.mu.Lock()
	list.closed = true
	cancel := list.cancelRefresh
	list.cancelRefresh = nil
	list.files = nil
	list.entries = nil
	list.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

func (list *mentionList) snapshot(now time.Time) ([]mentionEntry, bool) {
	list.mu.RLock()
	entries := list.entries
	if entries == nil && len(list.files) > 0 {
		files := list.files
		list.mu.RUnlock()
		return buildMentionEntries(files), false
	}
	stale := !list.closed && !list.refreshing && !list.refreshAfter.IsZero() && !now.Before(list.refreshAfter)
	list.mu.RUnlock()
	return entries, stale
}

func utf16Length(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			length := i
			for _, r := range s[i:] {
				length += utf16.RuneLen(r)
			}
			return length
		}
	}
	return len(s)
}

func buildMentionEntries(files []string) []mentionEntry {
	entries := make([]mentionEntry, len(files))
	for i, file := range files {
		lower := textutil.Lower(file)
		entries[i] = mentionEntry{
			path:      file,
			lower:     lower,
			nameStart: strings.LastIndexByte(lower, '/') + 1,
			slashes:   strings.Count(file, "/"),
			utf16Len:  utf16Length(file),
		}
	}
	return entries
}

func MentionRank(path, query string) *int {
	rank := mentionRank(path, textutil.Lower(query))
	if rank < 0 {
		return nil
	}
	return &rank
}
func mentionRank(path, q string) int {
	if q == "" {
		return strings.Count(path, "/") + 1
	}
	lower := textutil.Lower(path)
	name := lower[strings.LastIndexByte(lower, '/')+1:]
	if strings.HasPrefix(name, q) {
		return 0
	}
	if strings.Contains(name, q) {
		return 1
	}
	if strings.Contains(lower, q) {
		return 2
	}
	return -1
}
func mentionEntryRank(entry mentionEntry, q string) int {
	if q == "" {
		return entry.slashes + 1
	}
	name := entry.lower[entry.nameStart:]
	if strings.HasPrefix(name, q) {
		return 0
	}
	if strings.Contains(name, q) {
		return 1
	}
	if strings.Contains(entry.lower, q) {
		return 2
	}
	return -1
}
func selectMentionEntries(entries []mentionEntry, query string) []string {
	type candidate struct {
		path         string
		rank, length int
	}
	best := make([]candidate, 0, min(len(entries), MentionFiles))
	query = textutil.Lower(query)
	for _, entry := range entries {
		rank := mentionEntryRank(entry, query)
		if rank < 0 {
			continue
		}
		item := candidate{entry.path, rank, entry.utf16Len}
		at := len(best)
		for at > 0 && (item.rank < best[at-1].rank || item.rank == best[at-1].rank && item.length < best[at-1].length) {
			at--
		}
		if at >= MentionFiles {
			continue
		}
		if len(best) < MentionFiles {
			best = append(best, candidate{})
		}
		copy(best[at+1:], best[at:len(best)-1])
		best[at] = item
	}
	out := make([]string, 0, len(best))
	for _, item := range best {
		out = append(out, item.path)
	}
	return out
}
func selectMentions(files []string, query string) []string {
	return selectMentionEntries(buildMentionEntries(files), query)
}

// WalkMentionFiles bounds files, directories and retained path bytes, including
// trees containing only empty directories. Directory errors remain best-effort.
func WalkMentionFiles(ctx context.Context, view sdk.SourceView) ([]string, error) {
	files := []string{}
	queue := []string{""}
	bytes := 0
	directories := 1
	queueBytes := 0
	for at := 0; at < len(queue) && len(files) < maxMentionFiles; at++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := queue[at]
		queueBytes -= len(dir)
		queue[at] = ""
		where := dir
		if where == "" {
			where = "."
		}
		entries, err := view.List(ctx, where)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Name == "" || entry.Name == "." || entry.Name == ".." || strings.ContainsAny(entry.Name, "/\\") {
				continue
			}
			path := entry.Name
			if dir != "" {
				path = dir + "/" + entry.Name
			}
			if entry.Kind == "directory" {
				if !skippedMentionDirs[entry.Name] && directories < maxMentionFiles && queueBytes+len(path) <= maxMentionBytes {
					queue = append(queue, strings.Clone(path))
					queueBytes += len(path)
					directories++
				}
			} else {
				if bytes+len(path) > maxMentionBytes {
					return files, nil
				}
				files = append(files, strings.Clone(path))
				bytes += len(path)
				if len(files) >= maxMentionFiles {
					break
				}
			}
		}
	}
	return files, ctx.Err()
}
func (manager *Manager) mentionFilesOf(ctx context.Context, project, threadID string) ([]string, error) {
	var view sdk.SourceView
	if threadID != "" {
		thread, err := manager.options.Repository.GetThread(ctx, threadID)
		if err != nil {
			return nil, err
		}
		if thread.Workspace != nil && !thread.Workspace.Removed && manager.Available(ctx, project) {
			workspace, err := manager.ForThread(ctx, project, threadID)
			if err != nil {
				return nil, err
			}
			if branch := workspace.Info().Branch; branch != nil && *branch != "" {
				result, err := workspace.ExecFile(ctx, []string{"git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"}, sdk.ExecOptions{Timeout: 15 * time.Second})
				if err == nil && result.ExitCode == 0 {
					out := []string{}
					seen := map[string]bool{}
					bytes := 0
					for value := range strings.SplitSeq(result.Stdout, "\x00") {
						if value == "" || seen[value] {
							continue
						}
						if len(out) >= maxMentionFiles || bytes+len(value) > maxMentionBytes {
							break
						}
						value = strings.Clone(value)
						out = append(out, value)
						seen[value] = true
						bytes += len(value)
					}
					return out, nil
				}
			}
			view = workspace
		}
	}
	if view == nil {
		var err error
		view, err = manager.View(ctx, project)
		if err != nil {
			return nil, err
		}
	}
	return WalkMentionFiles(ctx, view)
}
func (manager *Manager) triggerMentionRefresh(list *mentionList, project, threadID string) {
	refreshCtx, done, err := manager.begin(manager.life)
	if err != nil {
		return
	}
	nowFn := manager.options.Now
	now := nowFn()
	list.mu.Lock()
	if list.closed || list.refreshing || list.refreshAfter.IsZero() || now.Before(list.refreshAfter) {
		list.mu.Unlock()
		done()
		return
	}
	refreshCtx, cancel := context.WithTimeout(refreshCtx, mentionRefreshTimeout)
	list.refreshing = true
	list.cancelRefresh = cancel
	list.mu.Unlock()

	go func() {
		defer done()
		defer cancel()
		files, err := manager.mentionFilesOf(refreshCtx, project, threadID)
		var entries []mentionEntry
		if err == nil {
			entries = buildMentionEntries(files)
		}
		finishedAt := nowFn()
		list.mu.Lock()
		list.refreshing = false
		list.cancelRefresh = nil
		if !list.closed {
			if err == nil {
				list.files = files
				list.entries = entries
				list.refreshAfter = finishedAt.Add(mentionRefreshTTL)
			} else {
				list.refreshAfter = finishedAt.Add(mentionRefreshRetryBackoff)
			}
		}
		list.mu.Unlock()
	}()
}

func (manager *Manager) MentionFiles(ctx context.Context, project, threadID, query string) ([]string, error) {
	ctx, done, err := manager.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	config, err := manager.sourceConfig(ctx, project)
	if err != nil {
		return nil, err
	}
	key := config.key
	if threadID != "" {
		thread, err := manager.options.Repository.GetThread(ctx, threadID)
		if err != nil {
			return nil, err
		}
		if thread.ProjectID != project {
			return nil, changedSource()
		}
		value, err := digest(thread.Workspace)
		if err != nil {
			return nil, err
		}
		key += "/" + value
	}
	lease, err := manager.mentions.Acquire(ctx, workspaceID(project, threadID), key, func(ctx context.Context) (*mentionList, error) {
		files, err := manager.mentionFilesOf(ctx, project, threadID)
		if err != nil {
			return nil, err
		}
		return &mentionList{
			files:        files,
			entries:      buildMentionEntries(files),
			refreshAfter: manager.options.Now().Add(mentionRefreshTTL),
		}, nil
	})
	if err != nil {
		return nil, err
	}
	entries, stale := lease.Value.snapshot(manager.options.Now())
	if stale {
		manager.triggerMentionRefresh(lease.Value, project, threadID)
	}
	lease.Release()
	return selectMentionEntries(entries, query), nil
}
