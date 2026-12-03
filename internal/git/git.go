// Package git runs the git commands tinyarms needs on repos and workspace
// folders.
package git

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vercel-labs/rex-tinyarms/internal/run"
)

func in(dir string, a []string) []string { return append([]string{"-C", dir}, a...) }

// Output runs git in dir and returns its stdout, trimmed; stderr is discarded.
func Output(dir string, a ...string) (string, bool) {
	out, ok := run.Output("git", in(dir, a)...)
	return run.Trim(out), ok
}

// OutputShowingErrors is Output with git's errors shown.
func OutputShowingErrors(dir string, a ...string) (string, bool) {
	out, ok := run.OutputShowingErrors("git", in(dir, a)...)
	return run.Trim(out), ok
}

// Quiet runs git in dir with all its output discarded.
func Quiet(dir string, a ...string) bool { return run.Quiet("git", in(dir, a)...) }

// QuietOut runs git in dir with stdout discarded and errors shown.
func QuietOut(dir string, a ...string) bool { return run.QuietOut("git", in(dir, a)...) }

// Shown runs git in dir on our stdout and stderr.
func Shown(dir string, a ...string) bool { return run.Shown("git", in(dir, a)...) }

// ShownNoErr runs git in dir on our stdout, with errors discarded.
func ShownNoErr(dir string, a ...string) bool { return run.ShownNoErr("git", in(dir, a)...) }

// RepoOf is the main checkout of the repo containing dir.
func RepoOf(dir string) (string, bool) {
	common, ok := Output(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if !ok {
		return "", false
	}
	return filepath.Dir(common), true
}

// HasBranch is true if the repo has the local branch.
func HasBranch(repo, branch string) bool {
	return Quiet(repo, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
}

// OnOrigin is true if origin has the branch.
func OnOrigin(repo, branch string) bool {
	return Quiet(repo, "ls-remote", "--exit-code", "--heads", "origin", branch)
}

// DefaultBranch is origin's default branch.
func DefaultBranch(repo string) (string, bool) {
	ref, ok := Output(repo, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD")
	if ok {
		return strings.TrimPrefix(ref, "origin/"), true
	}
	Quiet(repo, "remote", "set-head", "origin", "--auto")
	if ref, ok := Output(repo, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); ok {
		return strings.TrimPrefix(ref, "origin/"), true
	}
	for _, b := range []string{"main", "master"} {
		if Quiet(repo, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+b) {
			return b, true
		}
	}
	return "", false
}

// FetchBase fetches only the base branch. It retries, because another tool
// fetching the same repo at the same moment makes git fail with "cannot lock
// ref". On failure it returns git's last error.
func FetchBase(repo, base string) (string, bool) {
	var errText string
	for try := 1; try <= 3; try++ {
		out, ok := run.Combined("git", "-C", repo, "fetch", "--quiet", "origin", "+refs/heads/"+base+":refs/remotes/origin/"+base)
		if ok {
			return "", true
		}
		errText = strings.TrimRight(out, "\n")
		time.Sleep(time.Duration(try) * time.Second)
	}
	return errText, false
}

// CurrentBranch is the branch a workspace's folder is on now: "" for a
// detached HEAD or a missing folder. Agents often switch or rename the
// branch, so this, not the name given at New, is what Archive keeps and
// Restore checks out.
func CurrentBranch(dir string) string {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return ""
	}
	b, _ := Output(dir, "branch", "--show-current")
	return b
}

// Saved says whether dir has work that deleting it would lose: "clean",
// "unsaved", or "unknown" when git fails. Uncommitted changes and unpushed
// commits count. Commits on a branch with no upstream count against
// origin/<base>. g is the git to run ($TINYARMS_GIT in tests).
func Saved(g, dir, base string) string {
	dirty, ok := run.Output(g, "-C", dir, "status", "--porcelain")
	if !ok {
		return "unknown"
	}
	if run.Trim(dirty) != "" {
		return "unsaved"
	}
	rng := "origin/" + base + "..HEAD"
	if run.Quiet(g, "-C", dir, "rev-parse", "--quiet", "--verify", "@{u}") {
		rng = "@{u}..HEAD"
	}
	out, ok := run.Output(g, "-C", dir, "rev-list", "--count", rng)
	if !ok {
		return "unknown"
	}
	n, err := strconv.Atoi(run.Trim(out))
	if err != nil || n < 0 {
		return "unknown"
	}
	if n == 0 {
		return "clean"
	}
	return "unsaved"
}

// Holder is the folder of the worktree that has the branch checked out.
func Holder(repo, branch string) string {
	out, _ := Output(repo, "worktree", "list", "--porcelain")
	w := ""
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "worktree ") {
			w = l[len("worktree "):]
		}
		if l == "branch refs/heads/"+branch {
			return w
		}
	}
	return ""
}

// IsWorktree is true if the repo lists a worktree at dir.
func IsWorktree(repo, dir string) bool {
	out, _ := Output(repo, "worktree", "list", "--porcelain")
	for _, l := range strings.Split(out, "\n") {
		if l == "worktree "+dir {
			return true
		}
	}
	return false
}
