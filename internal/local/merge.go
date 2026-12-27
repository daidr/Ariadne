package local

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/daidr/Ariadne/sdk"
)

type MergeInput struct{ Branch, Base, Method, Message, ExpectedHead string }

func MergeBranch(ctx context.Context, git GitRun, identity Identity, input MergeInput) (sdk.MergeOutcome, error) {
	if input.Method != "squash" && input.Method != "merge" {
		return sdk.MergeOutcome{}, fmt.Errorf("invalid merge method %q", input.Method)
	}
	baseRef := "refs/heads/" + input.Base
	if err := validRef(ctx, git, baseRef); err != nil {
		return sdk.MergeOutcome{}, err
	}
	var head, baseSHA, baseTreeSHA string
	if batch := git(ctx, []string{"rev-parse", "refs/heads/" + input.Branch + "^{commit}", baseRef + "^{commit}", baseRef + "^{tree}"}, GitOptions{}); batch.ExitCode == 0 {
		lines := strings.Fields(batch.Stdout)
		if len(lines) == 3 && isObjectID(lines[0]) && isObjectID(lines[1]) && isObjectID(lines[2]) {
			head, baseSHA, baseTreeSHA = lines[0], lines[1], lines[2]
		}
	}
	if head == "" {
		head = commitSHA(ctx, git, "refs/heads/"+input.Branch, "")
		if head == "" {
			return sdk.MergeOutcome{}, fmt.Errorf("%s does not exist", input.Branch)
		}
	}
	if input.ExpectedHead != "" && head != input.ExpectedHead {
		return sdk.MergeOutcome{Kind: "moved"}, nil
	}
	if baseSHA == "" {
		baseSHA = commitSHA(ctx, git, baseRef, "")
		if baseSHA == "" {
			return sdk.MergeOutcome{}, &sdk.MergeRefused{Reason: "no-base", Detail: input.Base + " does not exist"}
		}
	}
	if head == baseSHA || git(ctx, []string{"merge-base", "--is-ancestor", head, baseSHA}, GitOptions{}).ExitCode == 0 {
		return sdk.MergeOutcome{Kind: "empty"}, nil
	}
	var author *Author
	var err error
	if identity != nil {
		author, err = identity(ctx)
	}
	if err != nil {
		return sdk.MergeOutcome{}, err
	}
	if author == nil {
		return sdk.MergeOutcome{}, &sdk.MergeRefused{Reason: "identity", Detail: "user.name or user.email is not set"}
	}
	merged := git(ctx, []string{"merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", baseSHA, head}, GitOptions{Whole: true})
	lines := []string{}
	for _, line := range strings.Split(merged.Stdout, "\x00") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	if merged.ExitCode == 1 {
		files := []string{}
		seen := map[string]bool{}
		for _, line := range lines[min(len(lines), 1):] {
			if !seen[line] {
				files = append(files, line)
				seen[line] = true
			}
		}
		return sdk.MergeOutcome{Kind: "conflict", Files: files}, nil
	}
	if merged.ExitCode != 0 {
		message := strings.ToLower(merged.Stderr)
		if strings.Contains(message, "usage") || strings.Contains(message, "unknown option") {
			return sdk.MergeOutcome{}, &sdk.MergeRefused{Reason: "git-version", Detail: strings.TrimSpace(merged.Stderr)}
		}
		return sdk.MergeOutcome{}, gitFailure(merged, "git merge-tree")
	}
	if len(lines) == 0 {
		return sdk.MergeOutcome{}, fmt.Errorf("git merge-tree returned no tree")
	}
	tree := lines[0]
	if baseTreeSHA == "" {
		baseTree := git(ctx, []string{"rev-parse", baseSHA + "^{tree}"}, GitOptions{})
		baseTreeSHA = strings.TrimSpace(baseTree.Stdout)
	}
	if tree == baseTreeSHA {
		return sdk.MergeOutcome{Kind: "empty"}, nil
	}
	args := []string{"-c", "user.name=" + author.Name, "-c", "user.email=" + author.Email, "commit-tree", tree, "-p", baseSHA}
	if input.Method == "merge" {
		args = append(args, "-p", head)
	}
	args = append(args, "-m", input.Message)
	commit := git(ctx, args, GitOptions{})
	if commit.ExitCode != 0 {
		return sdk.MergeOutcome{}, gitFailure(commit, "git commit-tree")
	}
	result := strings.TrimSpace(commit.Stdout)
	checkout, checkoutHead, err := checkoutOf(ctx, git, baseRef)
	if err != nil {
		return sdk.MergeOutcome{}, err
	}
	if checkout != "" {
		if checkoutHead == "" {
			checkoutHead = commitSHA(ctx, git, "HEAD", checkout)
		}
		if checkoutHead != baseSHA {
			return sdk.MergeOutcome{}, &sdk.MergeRefused{Reason: "base-moved", Detail: input.Base + " moved in " + checkout}
		}
		filters, err := usesFilters(ctx, git, tree)
		if err != nil {
			return sdk.MergeOutcome{}, err
		}
		if filters {
			return sdk.MergeOutcome{}, &sdk.MergeRefused{Reason: "filters", Detail: "the repository uses .gitattributes filters"}
		}
		moved := git(ctx, []string{"merge", "--ff-only", "-q", result}, GitOptions{Directory: checkout})
		if moved.ExitCode != 0 {
			return sdk.MergeOutcome{}, &sdk.MergeRefused{Reason: "checkout", Detail: strings.TrimSpace(moved.Stderr)}
		}
	} else {
		moved := git(ctx, []string{"update-ref", baseRef, result, baseSHA}, GitOptions{})
		if moved.ExitCode != 0 {
			return sdk.MergeOutcome{}, &sdk.MergeRefused{Reason: "base-moved", Detail: strings.TrimSpace(moved.Stderr)}
		}
	}
	return sdk.MergeOutcome{Kind: "merged", SHA: result, Head: head}, nil
}

type UndoMergeInput struct{ Branch, Base, SHA string }

func UndoMerge(ctx context.Context, git GitRun, input UndoMergeInput) error {
	baseRef := "refs/heads/" + input.Base
	if err := validRef(ctx, git, baseRef); err != nil {
		return err
	}
	var baseSHA, before string
	if batch := git(ctx, []string{"rev-parse", baseRef + "^{commit}", input.SHA + "^1^{commit}"}, GitOptions{}); batch.ExitCode == 0 {
		lines := strings.Fields(batch.Stdout)
		if len(lines) == 2 && isObjectID(lines[0]) && isObjectID(lines[1]) {
			baseSHA, before = lines[0], lines[1]
		}
	}
	if baseSHA == "" {
		baseSHA = commitSHA(ctx, git, baseRef, "")
		if baseSHA == "" {
			return &sdk.MergeRefused{Reason: "no-base", Detail: input.Base + " does not exist"}
		}
	}
	if before == "" {
		before = commitSHA(ctx, git, input.SHA+"^1", "")
	}
	if baseSHA != input.SHA || before == "" {
		return &sdk.MergeRefused{Reason: "undo-moved", Detail: input.Base + " is at " + baseSHA[:min(12, len(baseSHA))]}
	}
	holding := git(ctx, []string{"for-each-ref", "--format=%(refname)", "--contains", baseSHA, "refs/remotes", "refs/heads"}, GitOptions{Whole: true})
	if holding.ExitCode != 0 {
		return gitFailure(holding, "git for-each-ref")
	}
	refs := strings.Split(holding.Stdout, "\n")
	for _, ref := range refs {
		if strings.HasPrefix(ref, "refs/remotes/") {
			return &sdk.MergeRefused{Reason: "undo-pushed", Detail: shortRef(ref)}
		}
	}
	for _, ref := range refs {
		if ref != "" && ref != baseRef && ref != "refs/heads/"+input.Branch {
			return &sdk.MergeRefused{Reason: "undo-branched", Detail: shortRef(ref)}
		}
	}
	checkout, checkoutHead, err := checkoutOf(ctx, git, baseRef)
	if err != nil {
		return err
	}
	if checkout == "" {
		moved := git(ctx, []string{"update-ref", baseRef, before, baseSHA}, GitOptions{})
		if moved.ExitCode != 0 {
			return &sdk.MergeRefused{Reason: "undo-moved", Detail: strings.TrimSpace(moved.Stderr)}
		}
		return nil
	}
	if checkoutHead == "" {
		checkoutHead = commitSHA(ctx, git, "HEAD", checkout)
	}
	if checkoutHead != baseSHA {
		return &sdk.MergeRefused{Reason: "undo-moved", Detail: input.Base + " moved in " + checkout}
	}
	filters, err := usesFilters(ctx, git, before)
	if err != nil {
		return err
	}
	if filters {
		return &sdk.MergeRefused{Reason: "filters", Detail: "the repository uses .gitattributes filters"}
	}
	moved := git(ctx, []string{"reset", "--keep", "-q", before}, GitOptions{Directory: checkout})
	if moved.ExitCode != 0 {
		return &sdk.MergeRefused{Reason: "checkout", Detail: strings.TrimSpace(moved.Stderr)}
	}
	return nil
}
func shortRef(ref string) string {
	for _, prefix := range []string{"refs/heads/", "refs/remotes/"} {
		if strings.HasPrefix(ref, prefix) {
			return strings.TrimPrefix(ref, prefix)
		}
	}
	return ref
}
func usesFilters(ctx context.Context, git GitRun, tree string) (bool, error) {
	found := git(ctx, []string{"grep", "-q", "-E", "[[:space:]]filter=", tree, "--", ".gitattributes", "**/.gitattributes"}, GitOptions{})
	if found.ExitCode == 0 {
		return true, nil
	}
	if found.ExitCode == 1 {
		return false, nil
	}
	return false, gitFailure(found, "git grep")
}
func worktreeFields(ctx context.Context, git GitRun) ([]string, error) {
	list := git(ctx, []string{"worktree", "list", "--porcelain", "-z"}, GitOptions{Whole: true})
	if list.ExitCode != 0 {
		return nil, gitFailure(list, "git worktree list")
	}
	return strings.Split(list.Stdout, "\x00"), nil
}

func checkoutOf(ctx context.Context, git GitRun, ref string) (string, string, error) {
	fields, err := worktreeFields(ctx, git)
	if err != nil {
		return "", "", err
	}
	path := ""
	head := ""
	for _, field := range fields {
		if field == "" {
			path = ""
			head = ""
			continue
		}
		if strings.HasPrefix(field, "worktree ") {
			path = strings.TrimPrefix(field, "worktree ")
		} else if strings.HasPrefix(field, "HEAD ") {
			head = strings.TrimPrefix(field, "HEAD ")
		} else if field == "branch "+ref && path != "" {
			return path, head, nil
		}
	}
	return "", "", nil
}
func directWorktreeGitDir(directory string) string {
	gitPath := filepath.Join(directory, ".git")
	info, err := os.Lstat(gitPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return ""
	}
	if info.IsDir() {
		return gitPath
	}
	if !info.Mode().IsRegular() {
		return ""
	}
	gitDir, ok := resolveGitFileTarget(directory, gitPath)
	if !ok {
		return ""
	}
	return gitDir
}

func holdsMore(ctx context.Context, git GitRun, directory string) bool {
	options := GitOptions{Directory: directory, Whole: true}
	gitDir := directWorktreeGitDir(directory)
	if gitDir != "" {
		if info, err := os.Stat(filepath.Join(gitDir, "reftable")); err == nil && info.IsDir() {
			gitDir = ""
		}
	}
	if gitDir != "" {
		if readCommonHeadRef(gitDir) == "" {
			return true
		}
	} else if git(ctx, []string{"--no-optional-locks", "symbolic-ref", "-q", "HEAD"}, options).ExitCode != 0 {
		return true
	}
	for _, ref := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD"} {
		if gitDir != "" {
			if _, err := os.Lstat(filepath.Join(gitDir, ref)); os.IsNotExist(err) {
				continue
			}
		}
		if git(ctx, []string{"--no-optional-locks", "rev-parse", "-q", "--verify", ref}, options).ExitCode == 0 {
			return true
		}
	}
	ignored := git(ctx, []string{"--no-optional-locks", "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z"}, options)
	if ignored.ExitCode != 0 {
		return true
	}
	for _, entry := range strings.Split(ignored.Stdout, "\x00") {
		if entry != "" && !(strings.HasSuffix(entry, "/") && seedDirs[filepath.Base(strings.TrimSuffix(entry, "/"))]) {
			return true
		}
	}
	return false
}

type RemoveOptions struct{ Discard, Spare, Merged bool }

func worktreeRemovalConfig(ctx context.Context, directory string) []string {
	// Older Git versions inherit status.showUntrackedFiles when checking
	// worktree remove. A display preference must never hide files from removal.
	return append(worktreeConfigArgs(ctx, directory), "-c", "status.showUntrackedFiles=normal")
}

func hasBlockingGitMarkers(gitDir string, checkLocked bool) bool {
	if gitDir == "" {
		return false
	}
	if _, err := os.Lstat(filepath.Join(gitDir, "index.lock")); !os.IsNotExist(err) {
		return true
	}
	if checkLocked {
		if _, err := os.Lstat(filepath.Join(gitDir, "locked")); err == nil || !os.IsNotExist(err) {
			return true
		}
	}
	for _, marker := range inProgressGitMarkers {
		if _, err := os.Lstat(filepath.Join(gitDir, marker)); err == nil || !os.IsNotExist(err) {
			return true
		}
	}
	return false
}

func outerWorktreeBlocked(ctx context.Context, git GitRun, directory string) (bool, error) {
	outerGitDir := directWorktreeGitDir(directory)
	if outerGitDir == "" || !isValidGitDirectory(outerGitDir) {
		gitDirRes := git(ctx, []string{"rev-parse", "--path-format=absolute", "--git-dir"}, GitOptions{Directory: directory})
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if gitDirRes.ExitCode != 0 {
			return true, nil
		}
		outerGitDir = strings.TrimSpace(gitDirRes.Stdout)
	}
	if hasBlockingGitMarkers(outerGitDir, true) {
		return true, nil
	}
	statusArgs := append(worktreeConfigArgs(ctx, directory), "status", "--porcelain=v1", "-z", "--untracked-files=normal")
	status := git(ctx, statusArgs, GitOptions{Directory: directory, Whole: true})
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if status.ExitCode != 0 || status.Stdout != "" {
		return true, nil
	}
	return false, nil
}

func RemoveWorktree(ctx context.Context, git GitRun, directory string, options RemoveOptions) (bool, error) {
	return removeWorktree(ctx, git, directory, options, nil, false)
}

// Retry a normal removal with an equivalent index free of stale stat data.
// Hold Git's index lock through the retry so no staging operation can race the
// comparison. Never replace the real index or bypass Git's final status check.
func retryStaleWorktree(ctx context.Context, git GitRun, directory string, cfg, args []string, refused sdk.ExecResult) sdk.ExecResult {
	gitDir := linkedWorktreeGitDir(directory)
	if gitDir == "" || hasBlockingGitMarkers(gitDir, true) {
		return refused
	}
	actual := GitOptions{Directory: directory, Whole: true}
	status := git(ctx, append(cfg, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=normal"), actual)
	if !onlyStaleStat(ctx, git, directory, cfg, status) {
		return refused
	}
	tmp, err := os.MkdirTemp("", "ariadne-worktree-index-*")
	if err != nil {
		return refused
	}
	defer os.RemoveAll(tmp)
	fresh := actual
	fresh.Env = map[string]string{"GIT_INDEX_FILE": filepath.Join(tmp, "index"), "LC_ALL": "C"}
	if git(ctx, []string{"read-tree", "--no-sparse-checkout", "HEAD"}, fresh).ExitCode != 0 {
		return refused
	}
	lockPath := filepath.Join(gitDir, "index.lock")
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return refused
	}
	defer os.Remove(lockPath)
	if err := lock.Close(); err != nil {
		return refused
	}
	// Require identical paths, modes, object IDs, stages and -v flags (including
	// assume-unchanged and skip-worktree) before using the temporary index.
	list := []string{"ls-files", "--stage", "-v", "-z"}
	original := git(ctx, list, actual)
	rebuilt := git(ctx, list, fresh)
	if original.ExitCode != 0 || rebuilt.ExitCode != 0 || original.Stdout != rebuilt.Stdout {
		return refused
	}
	return git(ctx, args, GitOptions{Env: fresh.Env})
}

func removeWorktree(ctx context.Context, git GitRun, directory string, options RemoveOptions, prediscovered []EmbeddedRepo, hasPrediscovered bool) (bool, error) {
	if _, err := os.Lstat(directory); os.IsNotExist(err) {
		pruned := git(ctx, []string{"worktree", "prune"}, GitOptions{})
		if pruned.ExitCode != 0 {
			return false, gitFailure(pruned, "git worktree prune")
		}
		return true, nil
	} else if err != nil {
		return false, err
	}
	if options.Spare && !options.Discard && holdsMore(ctx, git, directory) {
		return false, nil
	}
	if !options.Discard && hasBlockingGitMarkers(directWorktreeGitDir(directory), true) {
		return false, nil
	}
	var embedded []EmbeddedRepo
	if hasPrediscovered {
		embedded = prediscovered
	} else {
		var err error
		embedded, err = DiscoverEmbeddedRepos(ctx, directory)
		if err != nil {
			if !options.Discard || ctx.Err() != nil {
				return false, err
			}
			embedded = nil
		}
	}
	outerHasSubmodule := hasDirectSubmodule(embedded, directory)
	if !options.Discard && len(embedded) > 0 {
		for _, repo := range embedded {
			if hasBlockingGitMarkers(repo.GitDir, repo.Kind == EmbeddedWorktree) {
				return false, nil
			}
		}
		if outerHasSubmodule || len(nestedWorktreesDeepestFirst(embedded)) > 0 {
			blocked, err := outerWorktreeBlocked(ctx, git, directory)
			if err != nil {
				return false, err
			}
			if blocked {
				return false, nil
			}
		}
		for _, repo := range embedded {
			status, err := InspectEmbeddedRepo(ctx, repo)
			if err != nil {
				return false, err
			}
			if status.Dirty || (repo.ObjectStoreInsideWorktree && status.Unpushed) || (options.Merged && status.Unmerged) {
				return false, nil
			}
		}
	}
	if len(embedded) > 0 {
		removedNested, err := removeNestedWorktrees(ctx, embedded, options.Discard)
		if err != nil {
			return false, err
		}
		if !removedNested {
			return false, nil
		}
	}
	var cfg []string
	if !options.Discard {
		cfg = worktreeRemovalConfig(ctx, directory)
	}
	args := slices.Concat(cfg, []string{"worktree", "remove"})
	if options.Discard {
		args = append(args, "--force", "--force")
	} else if outerHasSubmodule {
		args = append(args, "--force")
	}
	args = append(args, "--", directory)
	// Git reports refusal reasons only via localized stderr.
	result := git(ctx, args, GitOptions{Env: map[string]string{"LC_ALL": "C"}})
	if !options.Discard && len(embedded) == 0 && result.ExitCode != 0 && strings.Contains(strings.ToLower(result.Stderr), "modified or untracked") {
		result = retryStaleWorktree(ctx, git, directory, cfg, args, result)
	}
	if result.ExitCode == 0 {
		return true, nil
	}
	lower := strings.ToLower(result.Stderr)
	if strings.Contains(lower, "modified or untracked") || strings.Contains(lower, "use --force") || strings.Contains(lower, "locked") || strings.Contains(lower, "submodules") {
		return false, nil
	}
	return false, gitFailure(result, "git worktree remove")
}
