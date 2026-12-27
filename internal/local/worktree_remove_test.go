package local

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/daidr/Ariadne/sdk"
)

func TestWorktreeRemovalLineEndings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	writeGit(t, home, ".gitconfig", "[core]\n\tautocrlf = true\n")

	for _, tc := range []struct {
		name          string
		dirty, remove bool
	}{
		{name: "crlf", remove: true},
		{name: "stale-size", remove: true},
		{name: "autocrlf-off", dirty: true},
		{name: "edited", dirty: true},
		{name: "staged", dirty: true},
		{name: "untracked", dirty: true},
		{name: "index-locked"},
		{name: "late-stage"},
		{name: "late-edit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, git := initGit(t)
			wt := filepath.Join(t.TempDir(), "checkout")
			gitOK(t, git, "-c", "core.autocrlf=true", "worktree", "add", "-b", "topic", wt)
			local := NewGit(wt, "file")
			gitDir := resolveWorktreeGitDir(t, wt)
			// Git can cache the CRLF checkout size even when a later tool writes
			// the exact LF blob. status reports M but diff finds no changes.
			writeGit(t, wt, "file.txt", "base\n")
			switch tc.name {
			case "crlf", "autocrlf-off":
				if tc.name == "autocrlf-off" {
					gitOK(t, local, "config", "core.autocrlf", "false")
				}
				writeGit(t, wt, "file.txt", "base\r\n")
				// An entry without cached stat data forces Git to compare the blob.
				oid := gitOK(t, local, "rev-parse", "HEAD:file.txt")
				gitOK(t, local, "update-index", "--cacheinfo", "100644,"+oid+",file.txt")
			case "edited":
				writeGit(t, wt, "file.txt", "edited\r\n")
			case "staged":
				writeGit(t, wt, "file.txt", "staged\n")
				gitOK(t, local, "add", "file.txt")
				writeGit(t, wt, "file.txt", "base\n")
			case "untracked":
				writeGit(t, wt, "new.txt", "keep\n")
			case "index-locked":
				writeGit(t, gitDir, "index.lock", "busy")
			}
			if got := gitOK(t, local, "--no-optional-locks", "status", "--porcelain"); got == "" {
				t.Fatal("fixture must look dirty under isolated Git config")
			}
			before := gitOK(t, local, "ls-files", "--stage")
			// Exercise CRLF removal without first letting status refresh the index.
			if tc.name != "crlf" {
				changes, err := BranchChanges(t.Context(), git, BranchInput{Branch: "topic", Base: "main", BaseRef: "refs/heads/main", Worktree: wt})
				if err != nil || changes == nil {
					t.Fatal(changes, err)
				}
				if (len(changes.Uncommitted) > 0) != tc.dirty {
					t.Errorf("unexpected uncommitted paths: %v", changes.Uncommitted)
				}
			}
			var retryIndex string
			var stagedDuringCheck string
			checkedGit := func(ctx context.Context, args []string, opts GitOptions) sdk.ExecResult {
				if tc.name == "late-stage" && slices.Contains(args, "read-tree") {
					// Stage a change after diff, then put the HEAD bytes back on disk.
					writeGit(t, wt, "file.txt", "late staged change\n")
					gitOK(t, local, "add", "file.txt")
					stagedDuringCheck = gitOK(t, local, "ls-files", "--stage")
					writeGit(t, wt, "file.txt", "base\n")
				}
				if slices.Contains(args, "remove") {
					if slices.Contains(args, "--force") {
						t.Fatal("must not force removal")
					}
					retryIndex = opts.Env["GIT_INDEX_FILE"]
					if tc.name == "late-edit" && retryIndex != "" {
						writeGit(t, wt, "file.txt", "late edit\n")
					}
				}
				return git(ctx, args, opts)
			}
			removed, err := RemoveWorktree(t.Context(), checkedGit, wt, RemoveOptions{})
			if err != nil || removed != tc.remove {
				t.Fatalf("removed=%t, err=%v", removed, err)
			}
			if retryIndex != "" {
				if _, err := os.Stat(retryIndex); !os.IsNotExist(err) {
					t.Fatal("leaked temporary index")
				}
			}
			if removed {
				if _, err := os.Stat(wt); !os.IsNotExist(err) {
					t.Fatal("worktree directory still present")
				}
				gitOK(t, git, "rev-parse", "--verify", "refs/heads/topic")
				return
			}
			if tc.name == "late-stage" {
				if stagedDuringCheck == "" || stagedDuringCheck == before {
					t.Fatal("did not stage a change during removal")
				}
				before = stagedDuringCheck
			}
			if got := gitOK(t, local, "ls-files", "--stage"); got != before {
				t.Fatalf("index changed from %q to %q", before, got)
			}
			if tc.name == "late-edit" {
				if raw, err := os.ReadFile(filepath.Join(wt, "file.txt")); err != nil || string(raw) != "late edit\n" {
					t.Fatal("final Git check did not preserve a late edit")
				}
			}
			if lock, err := os.ReadFile(filepath.Join(gitDir, "index.lock")); tc.name == "index-locked" {
				if err != nil || string(lock) != "busy" {
					t.Fatal("existing index lock changed")
				}
			} else if !os.IsNotExist(err) {
				t.Fatal("leaked index lock")
			}
		})
	}
}
