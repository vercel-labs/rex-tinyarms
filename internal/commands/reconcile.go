package commands

import (
	"errors"
	"fmt"
	"io/fs"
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
func (a *App) Reconcile() { a.reconcile(a.readTabs()) }

// reconcile is Reconcile starting from what Rex said in t.
func (a *App) reconcile(t *tabs) {
	a.withLock("reconcile", func() {
		a.reconcileOnce(t)
		t = a.readTabs() // a round asked for while this one ran needs a fresh answer
	})
}

// tabs is what Rex says about its server, sessions and tabs at one moment:
// the server's instance, the session list and each session's tabs, each
// asked once, when first needed. The watcher's round shares one.
type tabs struct {
	rex      *rex.Rex
	inst     *string
	asked    bool
	sessions []rex.Session
	ok       bool
	windows  map[string]windowList
}

type windowList struct {
	list []rex.Window
	ok   bool
}

func (a *App) readTabs() *tabs { return &tabs{rex: a.rex, windows: map[string]windowList{}} }

// instance is the server's instance id, "" if Rex can't say.
func (t *tabs) instance() string {
	if t.inst == nil {
		inst := t.rex.InstanceID()
		t.inst = &inst
	}
	return *t.inst
}

func (t *tabs) list() ([]rex.Session, bool) {
	if !t.asked {
		t.sessions, t.ok = t.rex.Sessions()
		t.asked = true
	}
	return t.sessions, t.ok
}

func (t *tabs) of(sid string) ([]rex.Window, bool) {
	w, seen := t.windows[sid]
	if !seen {
		w.list, w.ok = t.rex.Windows(sid)
		t.windows[sid] = w
	}
	return w.list, w.ok
}

// state says whether a workspace tab is "open", "gone", or "unknown". It's
// "gone" only when Rex answered and the answer shows no such tab. Any
// failure is "unknown", and so is no sessions at all: that's a server that
// just started, not every tab closing.
func (t *tabs) state(sid, wid string) string {
	sessions, ok := t.list()
	if !ok || len(sessions) == 0 {
		return "unknown"
	}
	if !rex.Listed(sessions, sid) {
		return "gone"
	}
	windows, ok := t.of(sid)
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
	out, _ := run.Output(exec.Command("lsof", "-a", "-d", "cwd", "-Fn")) // lsof exits 1 when some processes can't be read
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

// keepFolder decides what happens to the folder of a workspace whose tab
// closed: it's kept (the workspace is "closed") unless nothing is using it
// and it has no unsaved work, or it's gone already (then it's "archived").
func keepFolder(hasDir bool, use string, saved git.State) bool {
	return hasDir && (use != "idle" || saved != git.Clean)
}

// newServer is true when the Rex server isn't the one the last round saw,
// and notes the new one. Right after the server changes, its sessions may
// still be coming back, so the round waits instead of reading missing tabs
// as closed. Not knowing counts as new.
func (a *App) newServer(inst string) bool {
	seen := a.state + "/server.instance"
	b, err := os.ReadFile(seen)
	if err == nil && strings.TrimRight(string(b), "\n") == inst {
		return false
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		a.logf("can't read server.instance: %v", err)
		return true
	}
	if err := writeLine(seen, inst); err != nil {
		a.logf("can't note the Rex server: %v", err)
		return true
	}
	return err == nil // a changed server waits a round; the first one noted doesn't
}

func (a *App) reconcileOnce(now *tabs) {
	inst := now.instance()
	if inst == "" || a.newServer(inst) {
		return
	}
	var candidates []*records.Record
	for _, r := range a.active() {
		if now.state(r.Str("session_id"), r.Str("window_id")) == "gone" {
			candidates = append(candidates, r)
		}
	}
	if len(candidates) == 0 {
		return
	}
	// Ask again a little later: one answer isn't enough to delete anything.
	time.Sleep(seconds("TINYARMS_CONFIRM_SECONDS", 5))
	again := a.readTabs()
	for _, c := range candidates {
		r, ok := records.Read(c.File)
		if !ok || r.Str("status") != "active" {
			continue // archived, restored or forgotten meanwhile
		}
		name := r.Str("name")
		if tab := again.state(r.Str("session_id"), r.Str("window_id")); tab != "gone" {
			a.logf("%s: tab %s on recheck, left alone", name, tab)
			continue
		}
		if err := a.tabClosed(r); err != nil {
			a.logf("%s: tab closed, but %v; left for the next round", name, err)
		}
	}
	// A repo session left with no tabs is closed too, as Archive does.
	ents, err := os.ReadDir(a.sessions())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		a.logf("can't list the repo sessions: %v", err)
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		sid := readTrim(a.sessions() + "/" + e.Name())
		if windows, ok := a.rex.Windows(sid); ok && len(windows) == 0 {
			a.rex.KillSession(sid)
		}
	}
}

// tabClosed keeps or archives a workspace whose tab has closed.
func (a *App) tabClosed(r *records.Record) error {
	name, dir, repo := r.Str("name"), r.Str("path"), r.Str("repo")
	if err := recordBranch(r); err != nil {
		return fmt.Errorf("can't note its branch (%v)", err)
	}
	use, saved := "idle", git.Clean
	hasDir := isDir(dir)
	if hasDir {
		use, saved = dirUse(dir), git.Saved(a.git, dir, r.Str("base")).State
	}
	now := epoch.Now()
	if keepFolder(hasDir, use, saved) {
		if err := records.Update(r.File, func(r *records.Record) { closedAt(r, "closed", now) }); err != nil {
			return err
		}
		a.logf("%s: tab closed; folder kept (in use: %s, saved: %s)", name, use, saved)
		info("closed " + name + " (folder kept)")
		return nil
	}
	if hasDir && !git.RemoveWorktree(repo, dir) {
		return errors.New("git worktree remove failed")
	}
	if !git.Prune(repo) {
		return errors.New("git worktree prune failed")
	}
	if err := records.Update(r.File, func(r *records.Record) { closedAt(r, "archived", now) }); err != nil {
		return err
	}
	a.logf("%s: tab closed, folder idle and clean; archived", name)
	info("archived " + name)
	return nil
}

func closedAt(r *records.Record, status, at string) {
	r.SetString("status", status)
	r.SetString("archived_at", at)
	r.SetNull("session_id")
	r.SetNull("window_id")
}

// CheckClose exits 3 if closing this tab would lose unsaved workspace work.
func (a *App) CheckClose(args []string) Status {
	wid := ""
	if len(args) > 0 {
		wid = args[0]
	}
	for _, r := range a.active() {
		if r.Str("window_id") != wid {
			continue
		}
		// Refuse on any doubt: unsaved work, or git couldn't tell.
		if dir := r.Str("path"); isDir(dir) && git.Saved(a.git, dir, r.Str("base")).State != git.Clean {
			info(r.Str("name"))
			return Status{Code: 3}
		}
		return Status{}
	}
	return Status{}
}

// eventsLua follows Rex's events. Snapshots wait a few seconds, so a burst
// of layout changes (every pane focused, split or closed) makes one.
const eventsLua = `local function reconcile()
  rex.exec.start({ "%[1]s", "reconcile" }, { detach = true, stdout = false, stderr = false })
end
local pending = nil
local function snapshot()
  if pending then return end
  pending = rex.after(5, function()
    pending = nil
    rex.exec.start({ "%[1]s", "snapshot" }, { detach = true, stdout = false, stderr = false })
  end)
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
func (a *App) Events() Status {
	l, ok := a.onlyOne("events")
	if !ok {
		return Status{}
	}
	pid := fmt.Sprint(os.Getpid())
	if err := writeLine(a.state+"/events.pid", pid); err != nil { // for install.sh and uninstall.sh to stop it
		return failure(err)
	}
	script := a.state + "/events.lua"
	if err := os.WriteFile(script, []byte(fmt.Sprintf(eventsLua, a.self)), 0o644); err != nil {
		return failure(err)
	}
	logFile := a.state + "/events.log"
	if err := appendLine(logFile, epoch.Now()+" starting (pid "+pid+")"); err != nil {
		return failure(err)
	}
	// Become rex do, so the pid in events.pid is the process to stop. The
	// lock goes along.
	bin, err := exec.LookPath(rex.Bin())
	if err != nil {
		return failure(err)
	}
	logf, err := os.OpenFile(logFile, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return failure(err)
	}
	if err := l.KeepAcrossExec(); err != nil {
		return failure(err)
	}
	for _, fd := range []int{1, 2} {
		if err := syscall.Dup2(int(logf.Fd()), fd); err != nil {
			return failure(err)
		}
	}
	return failure(syscall.Exec(bin, []string{rex.Bin(), "--autostart=false", "do", script, "--all"}, os.Environ()))
}
