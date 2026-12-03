package commands

import (
	"os"
	"path/filepath"
	"time"

	"github.com/vercel-labs/rex-tinyarms/internal/git"
	"github.com/vercel-labs/rex-tinyarms/internal/lock"
	"github.com/vercel-labs/rex-tinyarms/internal/run"
)

// A fresh checkout of a big repo is slow (about 11s for 69k files). So each
// repo keeps one ready checkout, a "spare": a detached worktree at
// $TINYARMS_HOME/.spares/<repo>. New moves the spare into place and switches
// it to a new branch on the latest origin/<base>, so git only rewrites the
// files that changed since the spare was made. A replacement spare is built
// in the background.

func sparePath(repo string) string { return spares + "/" + repoKey(repo) }

func spareReady(repo string) bool {
	sp := sparePath(repo)
	st, err := os.Stat(sp + "/.git")
	return err == nil && st.Mode().IsRegular() && git.Quiet(sp, "rev-parse", "--quiet", "--verify", "HEAD")
}

// Spare builds the repo's spare if it's missing. Safe to call from several
// places at once.
func Spare(args []string) error {
	if len(args) == 0 {
		return nil
	}
	repo := args[0]
	sp := sparePath(repo)
	if !isDir(repo) || spareReady(repo) {
		return nil
	}
	if err := os.MkdirAll(spares, 0o755); err != nil {
		return err
	}
	l, ok, err := lock.Try(sp + ".lock")
	if err != nil || !ok {
		return nil // someone else is building it
	}
	defer l.Release()
	// Build in a temporary folder and move it into place when complete, so a
	// build that's interrupted is never mistaken for a ready checkout.
	tmp := sp + ".partial"
	if !git.Shown(repo, "worktree", "prune") {
		return failed
	}
	if exists(tmp) && !git.Quiet(repo, "worktree", "remove", "--force", tmp) {
		os.RemoveAll(tmp)
	}
	if exists(sp) {
		git.Quiet(repo, "worktree", "remove", "--force", sp)
	}
	base, ok := git.DefaultBranch(repo)
	if !ok {
		return die("can't tell the default branch of %s", filepath.Base(repo))
	}
	if !git.Shown(repo, "-c", "checkout.workers=0", "worktree", "add", "--quiet", "--detach", tmp, "origin/"+base) ||
		!git.Shown(repo, "worktree", "move", tmp, sp) {
		return failed
	}
	return nil
}

// startSpare builds the spare in the background, surviving the popup closing.
func startSpare(repo string) { run.Detach(self, "spare", repo) }

func removeSpare(repo string) {
	sp := sparePath(repo)
	os.MkdirAll(spares, 0o755)
	l, ok, _ := lock.Wait(sp+".lock", 120*time.Second) // wait for a build to finish, then remove it
	if !ok {
		return
	}
	if exists(sp) {
		git.Quiet(repo, "worktree", "remove", "--force", sp)
	}
	run.Quiet("git", "-C", repo, "worktree", "prune")
	l.Release()
	os.Remove(sp + ".lock")
}

// placeWorktree puts a worktree for a branch at dir: it moves the repo's
// ready checkout there and switches it, else makes a fresh one. switchArgs
// go to `git switch`, addArgs to `git worktree add` (DIR stands for dir,
// else it goes first).
func placeWorktree(repo, dir, label string, switchArgs, addArgs []string) error {
	sp := sparePath(repo)
	if spareReady(repo) && git.Quiet(repo, "worktree", "move", sp, dir) {
		info("Switching the ready checkout to " + label + "…")
		if git.Shown(dir, append([]string{"-c", "checkout.workers=0", "switch", "--quiet"}, switchArgs...)...) {
			return nil
		}
		warnf("tinyarms: the ready checkout couldn't switch; making a fresh one")
		if !git.Quiet(repo, "worktree", "remove", "--force", dir) {
			return failed
		}
	}
	info("Checking out a fresh copy (no ready checkout yet)…")
	add := []string{}
	hasDir := false
	for _, a := range addArgs {
		if a == "DIR" && !hasDir {
			a, hasDir = dir, true
		}
		add = append(add, a)
	}
	if !hasDir {
		add = append([]string{dir}, add...)
	}
	if !git.Shown(repo, append([]string{"-c", "checkout.workers=0", "worktree", "add", "--quiet"}, add...)...) {
		return die("git worktree add failed")
	}
	return nil
}
