package commands

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/vercel-labs/rex-tinyarms/internal/epoch"
	"github.com/vercel-labs/rex-tinyarms/internal/git"
	"github.com/vercel-labs/rex-tinyarms/internal/records"
	"github.com/vercel-labs/rex-tinyarms/internal/repos"
	"github.com/vercel-labs/rex-tinyarms/internal/rex"
	"github.com/vercel-labs/rex-tinyarms/internal/run"
)

// ---------- closed tabs ----------
// A workspace tab closed outside Archive (the tab's close button, Close
// Session, Claude exiting) is archived if it has no unsaved work, and
// otherwise marked "closed" so Restore can reopen it as it was. Runs on
// Rex's close events and on every watcher round.

// Reconcile handles closed workspace tabs, one round at a time.
func Reconcile() { withLock("reconcile", reconcileOnce) }

// tabState says whether a workspace tab is "open", "gone", or "unknown".
// It's "gone" only when Rex answered and the answer shows no such tab. Any
// failure is "unknown".
func tabState(sid, wid string) string {
	sessions, ok := rex.Sessions()
	// No sessions at all means a server that just started, not that every tab closed.
	if !ok || len(sessions) == 0 {
		return "unknown"
	}
	found := false
	for _, s := range sessions {
		if s.ID == sid {
			found = true
		}
	}
	if !found {
		return "gone"
	}
	windows, ok := rex.Windows(sid)
	if !ok {
		return "unknown"
	}
	if _, open := rex.FindWindow(windows, wid); open {
		return "open"
	}
	return "gone"
}

// dirUse says whether any process on the machine has its working directory
// in dir: "busy", "idle", or "unknown" if lsof fails.
func dirUse(dir string) string {
	out, _ := run.Output("lsof", "-a", "-d", "cwd", "-Fn")
	if len(out) == 0 {
		return "unknown"
	}
	real := repos.Resolve(dir)
	for _, l := range strings.Split(string(out), "\n") {
		p, ok := strings.CutPrefix(l, "n")
		if !ok {
			continue
		}
		if p == dir || strings.HasPrefix(p, dir+"/") || p == real || strings.HasPrefix(p, real+"/") {
			return "busy"
		}
	}
	return "idle"
}

// dirSaved says whether dir has work that deleting it would lose: "clean",
// "unsaved", or "unknown" when git fails.
func dirSaved(dir string, r *records.Record) string {
	return git.Saved(env("TINYARMS_GIT", "git"), dir, r.Str("base"))
}

func reconcileOnce() {
	// Right after the Rex server changes, its sessions may still be coming
	// back; wait a round instead of reading missing tabs as closed.
	inst := rex.InstanceID()
	if inst == "" {
		return
	}
	seen := stateDir + "/server.instance"
	if !exists(seen) {
		os.WriteFile(seen, []byte(inst+"\n"), 0o644)
	} else if readTrim(seen) != inst {
		os.WriteFile(seen, []byte(inst+"\n"), 0o644)
		return
	}
	var candidates []string
	for _, f := range allRecords() {
		r := record(f)
		if r.Str("status") != "active" || r.Str("window_id") == "" {
			continue
		}
		if tabState(r.Str("session_id"), r.Str("window_id")) == "gone" {
			candidates = append(candidates, f)
		}
	}
	if len(candidates) == 0 {
		return
	}
	// Ask again a little later: one answer isn't enough to delete anything.
	time.Sleep(seconds("TINYARMS_CONFIRM_SECONDS", 5))
	for _, f := range candidates {
		r := record(f)
		if r.Str("status") != "active" {
			continue // archived or restored meanwhile
		}
		name, dir, repo := r.Str("name"), r.Str("path"), r.Str("repo")
		if tab := tabState(r.Str("session_id"), r.Str("window_id")); tab != "gone" {
			logDecision(fmt.Sprintf("%s: tab %s on recheck, left alone", name, tab))
			continue
		}
		recordBranch(f)
		now, use, saved := epoch.Now(), "idle", "clean"
		if isDir(dir) {
			use, saved = dirUse(dir), dirSaved(dir, r)
		}
		if isDir(dir) && (use != "idle" || saved != "clean") {
			if records.Update(f, "status", "closed", "archived_at", now, "session_id", nil, "window_id", nil) != nil {
				return
			}
			logDecision(fmt.Sprintf("%s: tab closed; folder kept (in use: %s, saved: %s)", name, use, saved))
			info("closed " + name + " (folder kept)")
			continue
		}
		if isDir(dir) && !git.Quiet(repo, "worktree", "remove", "--force", dir) {
			return
		}
		if !run.Quiet("git", "-C", repo, "worktree", "prune") {
			return
		}
		if records.Update(f, "status", "archived", "archived_at", now, "session_id", nil, "window_id", nil) != nil {
			return
		}
		logDecision(name + ": tab closed, folder idle and clean; archived")
		info("archived " + name)
	}
	// A repo session left with no tabs is closed too, as Archive does.
	ents, _ := os.ReadDir(stateDir + "/sessions")
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		sid := readTrim(stateDir + "/sessions/" + e.Name())
		if windows, ok := rex.Windows(sid); ok && len(windows) == 0 {
			rex.Quiet("kill", sid)
		}
	}
}

// CheckClose exits 3 if closing this tab would lose unsaved workspace work.
func CheckClose(args []string) error {
	wid := ""
	if len(args) > 0 {
		wid = args[0]
	}
	for _, f := range allRecords() {
		r := record(f)
		if r.Str("window_id") != wid || r.Str("status") != "active" {
			continue
		}
		// Refuse on any doubt: unsaved work, or git couldn't tell.
		if dir := r.Str("path"); isDir(dir) && dirSaved(dir, r) != "clean" {
			info(r.Str("name"))
			return &Exit{Code: 3}
		}
		return nil
	}
	return nil
}

const eventsLua = `local function reconcile()
  rex.exec.start({ "%[1]s", "reconcile" }, { detach = true, stdout = false, stderr = false })
end
local function snapshot()
  rex.exec.start({ "%[1]s", "snapshot" }, { detach = true, stdout = false, stderr = false })
end
rex.on("window_closed", reconcile)
rex.on("session_destroyed", reconcile)
-- Save when the layout changes; an agent started in a pane is picked up by
-- the watcher's once-a-minute save. Not on session_destroyed: a server shutting
-- down could otherwise save an empty list over a good one.
for _, ev in ipairs({ "session_view_changed", "session_label_changed", "window_label_changed",
                      "session_created" }) do
  rex.on(ev, snapshot)
end
`

// Events follows Rex's events and reconciles whenever a tab or session
// closes. One instance.
func Events() error {
	l, ok := onlyOne("events")
	if !ok {
		return nil
	}
	pid := fmt.Sprint(os.Getpid())
	os.WriteFile(stateDir+"/events.pid", []byte(pid+"\n"), 0o644) // for install.sh and uninstall.sh to stop it
	script := stateDir + "/events.lua"
	if err := os.WriteFile(script, []byte(fmt.Sprintf(eventsLua, self)), 0o644); err != nil {
		return err
	}
	logFile := stateDir + "/events.log"
	appendLine(logFile, epoch.Now()+" starting (pid "+pid+")")
	// Become rex do, so the pid in events.pid is the process to stop. The
	// lock goes along.
	bin, err := exec.LookPath(rex.Bin())
	if err != nil {
		return err
	}
	logf, err := os.OpenFile(logFile, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if err := l.KeepAcrossExec(); err != nil {
		return err
	}
	syscall.Dup2(int(logf.Fd()), 1)
	syscall.Dup2(int(logf.Fd()), 2)
	return syscall.Exec(bin, []string{rex.Bin(), "--autostart=false", "do", script, "--all"}, os.Environ())
}
