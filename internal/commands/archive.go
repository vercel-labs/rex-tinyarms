package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/vercel-labs/rex-tinyarms/internal/agents"
	"github.com/vercel-labs/rex-tinyarms/internal/epoch"
	"github.com/vercel-labs/rex-tinyarms/internal/git"
	"github.com/vercel-labs/rex-tinyarms/internal/records"
)

// recordBranch remembers the folder's current branch before it goes away.
func recordBranch(f string) {
	if b := git.CurrentBranch(record(f).Str("path")); b != "" {
		records.Update(f, "branch", b)
	}
}

// unsavedSummary says what removing dir would lose, "" if nothing.
func unsavedSummary(dir, base string) string {
	var out strings.Builder
	dirty, _ := git.Output(dir, "status", "--porcelain")
	if dirty != "" {
		l := strings.Split(dirty, "\n")
		if len(l) > 20 {
			l = l[:20]
		}
		out.WriteString("Uncommitted changes:\n")
		for _, x := range l {
			out.WriteString("    " + x + "\n")
		}
	}
	ahead := ""
	if git.Quiet(dir, "rev-parse", "--quiet", "--verify", "@{u}") {
		ahead, _ = git.OutputShowingErrors(dir, "rev-list", "--count", "@{u}..HEAD")
	} else {
		var ok bool
		if ahead, ok = git.Output(dir, "rev-list", "--count", "origin/"+base+"..HEAD"); !ok {
			ahead = "0"
		}
		if n, _ := strconv.Atoi(ahead); n > 0 {
			ahead += " (branch never pushed)"
		}
	}
	if ahead != "0" {
		out.WriteString("Unpushed commits: " + ahead + "\n")
	}
	return out.String()
}

// Archive is `tinyarms archive [NAME] [--yes]`: save unsaved work as a WIP
// commit, remove the folder (keeping the branch), close the tab.
func Archive(args []string) error {
	name, yes := "", false
	for _, a := range args {
		if a == "--yes" || a == "-y" {
			yes = true
		} else {
			name = a
		}
	}
	sf, err := findWS(name)
	if err != nil {
		return err
	}
	r := record(sf)
	wsName, dir, repo, sid := r.Str("name"), r.Str("path"), r.Str("repo"), r.Str("session_id")
	if r.Str("status") == "archived" {
		return die("'%s' is already archived", wsName)
	}

	if isDir(dir) {
		// Removing the folder takes its HEAD with it: commits that aren't on a
		// branch would be lost, so the workspace has to be on one, at rest.
		for _, op := range [][2]string{{"rebase-merge", "rebase"}, {"rebase-apply", "rebase"}, {"MERGE_HEAD", "merge"},
			{"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"}} {
			marker, ok := git.OutputShowingErrors(dir, "rev-parse", "--path-format=absolute", "--git-path", op[0])
			if !ok {
				return failed
			}
			if exists(marker) {
				return die("a %s is in progress in '%s'; finish or abort it first", op[1], wsName)
			}
		}
		if !git.Quiet(dir, "symbolic-ref", "-q", "HEAD") {
			return die("'%s' isn't on a branch (detached HEAD), so its commits would be lost; switch to a branch first, e.g. git switch -c NAME", wsName)
		}
		if unsaved := strings.TrimRight(unsavedSummary(dir, r.Str("base")), "\n"); unsaved != "" {
			fmt.Printf("Archiving '%s' would leave work unsaved:\n\n", wsName)
			fmt.Println(unsaved)
			fmt.Printf("Archive anyway? Uncommitted changes go into a WIP commit on '%s'; unpushed commits stay on the branch.\n", wsName)
			if !yes {
				fmt.Print("[y/N] ")
				reply, ok := readLine()
				if !ok {
					return failed
				}
				if !strings.HasPrefix(reply, "y") && !strings.HasPrefix(reply, "Y") {
					info("Not archived.")
					return failed
				}
			}
			if dirty, _ := git.OutputShowingErrors(dir, "status", "--porcelain"); dirty != "" {
				if !git.Shown(dir, "add", "-A") || !git.Shown(dir, "commit", "--quiet", "--no-verify", "-m", "WIP: archived by tinyarms") {
					return die("WIP commit failed")
				}
				short, _ := git.OutputShowingErrors(dir, "rev-parse", "--short", "HEAD")
				infof("Saved WIP commit %s.", short)
			}
		}
		recordBranch(sf)
		if !git.Shown(repo, "worktree", "remove", "--force", dir) {
			return die("git worktree remove failed")
		}
	}
	if !git.Shown(repo, "worktree", "prune") {
		return failed
	}
	wid := r.Str("window_id")
	if err := records.Update(sf, "status", "archived", "archived_at", epoch.Now(), "session_id", nil, "window_id", nil); err != nil {
		return err
	}
	infof("Archived '%s'. Branch '%s' is kept. Restore with: tinyarms restore %s", wsName, record(sf).Str("branch"), wsName)
	closeWorkspace(sid, wid)
	return nil
}

// CloseGuard is shown instead of closing a tab with unsaved work: the
// Archive prompt.
func CloseGuard() error {
	fmt.Print("This workspace has unsaved work, so its tab wasn't closed.\n\n")
	return Archive(nil)
}

// pruneDeadRecords forgets archived workspaces whose branch no longer
// exists: they can't be restored and only block their name. Logged like
// every decision.
func pruneDeadRecords() {
	for _, f := range allRecords() {
		r := record(f)
		if r.Str("status") != "archived" {
			continue
		}
		repo, branch := r.Str("repo"), r.Str("branch")
		if branch == "" || !isDir(repo) || git.HasBranch(repo, branch) {
			continue
		}
		if records.Remove(f) == nil {
			logDecision(fmt.Sprintf("%s: forgot it; branch %s no longer exists", strings.TrimSuffix(filepath.Base(f), ".json"), branch))
		}
	}
}

// Forget is `tinyarms forget NAME`: remove an archived workspace's record
// (its branch is untouched).
func Forget(args []string) error {
	if len(args) == 0 || args[0] == "" {
		return die("usage: tinyarms forget NAME")
	}
	name := args[0]
	sf, err := findWS(name)
	if err != nil {
		return err
	}
	r := record(sf)
	switch r.Str("status") {
	case "active":
		return die("'%s' is open; archive it first", name)
	case "closed":
		if isDir(r.Str("path")) {
			return die("'%s' still has its folder, with unsaved work; restore or archive it first", name)
		}
	}
	if err := records.Remove(sf); err != nil {
		return err
	}
	infof("Forgot '%s'. Its branch, if it still exists, is untouched.", name)
	return nil
}

func archivedAt(r *records.Record) string {
	if !r.Has("archived_at") {
		return "null"
	}
	return r.Str("archived_at")
}

func lastPart(p string) string {
	parts := strings.Split(p, "/")
	return parts[len(parts)-1]
}

// pickArchived asks which archived or closed workspace to restore, newest first.
func pickArchived() (string, error) {
	var files []string
	for _, f := range allRecords() {
		if s := record(f).Str("status"); s == "archived" || s == "closed" {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return "", die("no archived or closed workspaces")
	}
	key := func(f string) string { return archivedAt(record(f)) + " " + f }
	sort.Slice(files, func(i, j int) bool { return key(files[i]) > key(files[j]) })
	var in strings.Builder
	for _, f := range files {
		r := record(f)
		status := "archived"
		if r.Str("status") == "closed" {
			status = "closed with unsaved work"
		}
		at := archivedAt(r)
		if at != "null" && len([]rune(at)) > 10 {
			at = string([]rune(at)[:10])
		}
		fmt.Fprintf(&in, "%-28s %-20s %-26s %s\t%s\n", r.Str("name"), lastPart(r.Str("repo")), status, at, f)
	}
	query, chosen, ok := fzfPick("Restore which workspace? ↑↓ or click, Enter to restore. Type to filter.", in.String())
	if !ok {
		return "", die("cancelled")
	}
	if chosen == "" {
		return "", die("nothing matches '%s'", query)
	}
	return chosen, nil
}

// Restore is `tinyarms restore [NAME]`: recreate an archived workspace and
// resume its agent.
func Restore(args []string) error {
	var sf string
	var err error
	if len(args) > 0 && args[0] != "" {
		sf, err = findWS(args[0])
	} else {
		sf, err = pickArchived()
	}
	if err != nil {
		return err
	}
	r := record(sf)
	wsName, dir, repo, branch, status := r.Str("name"), r.Str("path"), r.Str("repo"), r.Str("branch"), r.Str("status")
	if status != "archived" && status != "closed" {
		return die("'%s' is open already", wsName)
	}
	if status == "closed" && isDir(dir) {
		// its worktree is still there, unsaved work and all
	} else {
		if !git.HasBranch(repo, branch) {
			return die("branch '%s' no longer exists in %s", branch, filepath.Base(repo))
		}
		if exists(dir) {
			return die("%s already exists", dir)
		}
		os.MkdirAll(filepath.Dir(dir), 0o755)
		if err := placeWorktree(repo, dir, branch, []string{branch}, []string{branch}); err != nil {
			return err
		}
		startSpare(repo)
	}
	// Agents keep sessions per folder, and the worktree is back at the same path.
	name := r.Str("agent")
	if !r.Has("agent") {
		name = "Claude Code"
	}
	cmd := agents.Words(agent(name).ResumeCommand(""))
	sid, wid, ok := openWorkspace(repo, r.Or("display", "name"), dir, cmd)
	if !ok {
		return die("couldn't open a Rex tab")
	}
	if err := records.Update(sf, "status", "active", "archived_at", nil, "session_id", sid, "window_id", wid, "last_active", epoch.Now()); err != nil {
		return err
	}
	infof("Restored '%s' at %s", wsName, tilde(dir))
	selectSession(sid, wid, wsName)
	return nil
}

// List is `tinyarms list`: workspaces, active, closed with unsaved work, or archived.
func List() error {
	fmt.Printf("%-28s %-22s %-9s %s\n", "NAME", "REPO", "STATUS", "PATH")
	for _, f := range allRecords() {
		r := record(f)
		name := r.Str("name")
		if r.Has("display") && r.Str("display") != name {
			name = fmt.Sprintf("%s (%s)", name, r.Str("display"))
		}
		fmt.Printf("%-28s %-22s %-9s %s\n", name, lastPart(r.Str("repo")), r.Str("status"), tilde(r.Str("path")))
	}
	return nil
}
