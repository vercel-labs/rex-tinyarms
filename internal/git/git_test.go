package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// repo makes a repo with a commit pushed to its origin, and returns the
// repo and a folder for a second clone-like worktree.
func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
	origin, r := filepath.Join(dir, "origin.git"), filepath.Join(dir, "r")
	gitIn(t, "", "init", "-q", "--bare", "-b", "main", origin)
	gitIn(t, "", "init", "-q", "-b", "main", r)
	gitIn(t, r, "commit", "-q", "--allow-empty", "-m", "one")
	gitIn(t, r, "remote", "add", "origin", origin)
	gitIn(t, r, "push", "-q", "origin", "main")
	gitIn(t, r, "fetch", "-q", "origin")
	return r
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestSaved(t *testing.T) {
	r := repo(t)
	if w := Saved("git", r, "main"); w.State != Clean || !reflect.DeepEqual(w, Work{State: Clean}) {
		t.Errorf("pushed and clean = %+v", w)
	}
	os.WriteFile(filepath.Join(r, "new.txt"), []byte("x"), 0o644)
	if w := Saved("git", r, "main"); w.State != Unsaved || len(w.Changes) != 1 || w.Changes[0] != "?? new.txt" {
		t.Errorf("a new file = %+v", w)
	}
	gitIn(t, r, "add", "-A")
	gitIn(t, r, "commit", "-q", "-m", "two")
	if w := Saved("git", r, "main"); w.State != Unsaved || w.Unpushed != 1 || w.Upstream {
		t.Errorf("a commit not on origin/main, no upstream = %+v", w)
	}
	gitIn(t, r, "push", "-q", "-u", "origin", "main")
	gitIn(t, r, "switch", "-q", "-c", "topic", "--track", "origin/main")
	gitIn(t, r, "commit", "-q", "--allow-empty", "-m", "three")
	if w := Saved("git", r, "main"); w.State != Unsaved || w.Unpushed != 1 || !w.Upstream {
		t.Errorf("a commit not on the upstream = %+v", w)
	}
	gitIn(t, r, "switch", "-q", "--detach")
	gitIn(t, r, "switch", "-q", "-c", "lonely")
	if w := Saved("git", r, "nope"); w.State != Unknown {
		t.Errorf("no upstream and no origin/<base> = %+v", w)
	}
	if w := Saved("false", r, "main"); w.State != Unknown {
		t.Errorf("git failing = %+v", w)
	}
	if w := Saved("git", filepath.Join(t.TempDir(), "gone"), "main"); w.State != Unknown {
		t.Errorf("missing folder = %+v", w)
	}
}

func TestHeadAndBranch(t *testing.T) {
	r := repo(t)
	commit, branch, ok := Head(r)
	if !ok || len(commit) != 40 || branch != "main" || CurrentBranch(r) != "main" {
		t.Errorf("Head = %q %q %v", commit, branch, ok)
	}
	gitIn(t, r, "switch", "-q", "--detach")
	if _, branch, ok := Head(r); !ok || branch != "" || CurrentBranch(r) != "" {
		t.Errorf("detached: Head branch %q, %v", branch, ok)
	}
	if w := Saved("git", r, "main"); w.State != Unsaved || !w.Detached || len(w.Changes) != 0 || w.Unpushed != 0 {
		t.Errorf("detached, otherwise clean = %+v", w)
	}
	if w := Saved("git", r, "nope"); w.State != Unsaved || !w.Detached {
		t.Errorf("detached, no origin/<base> = %+v", w)
	}
	if _, _, ok := Head(filepath.Join(t.TempDir(), "gone")); ok {
		t.Error("Head of a missing folder")
	}
}

func TestInProgress(t *testing.T) {
	r := repo(t)
	if op, ok := InProgress("git", r); !ok || op != "" {
		t.Errorf("at rest = %q, %v", op, ok)
	}
	gitDir := filepath.Join(r, ".git")
	os.WriteFile(filepath.Join(gitDir, "MERGE_HEAD"), []byte("x\n"), 0o644)
	if op, ok := InProgress("git", r); !ok || op != "merge" {
		t.Errorf("merging = %q, %v", op, ok)
	}
	if _, ok := InProgress("git", t.TempDir()); ok {
		t.Error("a folder outside any repo answered")
	}
	if w := Saved("git", r, "main"); w.State != Unsaved || w.Op != "merge" || len(w.Changes) != 0 || w.Unpushed != 0 {
		t.Errorf("merging, otherwise clean = %+v", w)
	}
}

func TestDefaultBranchAndHolder(t *testing.T) {
	r := repo(t)
	if have, ok := Branches(r); !ok || len(have) != 1 || !have["main"] {
		t.Errorf("Branches = %v, %v", have, ok)
	}
	if _, ok := Branches(t.TempDir()); ok {
		t.Error("listed the branches of a folder outside any repo")
	}
	if b, ok := DefaultBranch(r); !ok || b != "main" {
		t.Errorf("DefaultBranch = %q, %v", b, ok)
	}
	wt := filepath.Join(t.TempDir(), "wt")
	gitIn(t, r, "worktree", "add", "-q", "-b", "side", wt, "origin/main")
	wt, _ = filepath.EvalSymlinks(wt)
	if h := Holder(r, "side"); h != wt {
		t.Errorf("Holder = %q, want %q", h, wt)
	}
	if !IsWorktree(r, wt) || IsWorktree(r, wt+"x") {
		t.Error("IsWorktree is wrong")
	}
}

func TestAnyUnignored(t *testing.T) {
	r := repo(t)
	os.WriteFile(filepath.Join(r, ".gitignore"), []byte("dist/\n"), 0o644)
	for _, c := range []struct {
		paths []string
		want  bool
	}{
		{[]string{"dist/app.js"}, false},
		{[]string{"dist/app.js", "src/main.go"}, true},
		{[]string{"src/main.go"}, true},
	} {
		if got, ok := AnyUnignored(r, c.paths); !ok || got != c.want {
			t.Errorf("AnyUnignored(%q) = %v, %v", c.paths, got, ok)
		}
	}
	if _, ok := AnyUnignored(t.TempDir(), []string{"x"}); ok {
		t.Error("outside a repo, git could tell")
	}
}
