package commands

import (
	"encoding/json"
	"os"

	"github.com/vercel-labs/rex-tinyarms/internal/records"
	"github.com/vercel-labs/rex-tinyarms/internal/rex"
)

// Each repo has one Rex session, labeled with the repo's name. Each
// workspace is a tab (window) in it. $STATE_DIR/sessions/<repo key> holds the
// session id.

func (a *App) sessionFile(repo string) string { return a.sessions() + "/" + a.repoKey(repo) }

// repoSession is the repo's live session id, or "".
func (a *App) repoSession(repo string) string {
	sid := readTrim(a.sessionFile(repo))
	if sid == "" {
		return ""
	}
	if sessions, ok := a.rex.Sessions(); ok && rex.Listed(sessions, sid) {
		return sid
	}
	return ""
}

func (a *App) setRepoSession(repo, sid string) error {
	if err := os.MkdirAll(a.sessions(), 0o755); err != nil {
		return err
	}
	return writeLine(a.sessionFile(repo), sid)
}

// openWorkspace opens a workspace tab in its repo's session, or in a new
// session for the repo. ok is false if Rex didn't open it, or didn't say
// what it opened.
func (a *App) openWorkspace(repo, name, dir string, command []string) (sid, wid string, ok bool) {
	// Keep the tab when the agent exits (Ctrl-C, /exit, a crash): drop into a
	// shell in the workspace instead, so only the user closes the tab.
	cmd := append([]string{"sh", "-c", `"$@"; exec "${SHELL:-/bin/zsh}" -l`, "tinyarms-agent"}, command...)
	if sid = a.repoSession(repo); sid != "" {
		wid, ok = a.rex.NewWindow(sid, tabMark+" "+name, dir, cmd)
		return sid, wid, ok
	}
	if sid, wid, ok = a.rex.NewSession(a.repoLabel(repo), tabMark+" "+name, dir, cmd); !ok {
		return "", "", false
	}
	if err := a.setRepoSession(repo, sid); err != nil {
		warnf("tinyarms: can't note %s's session, so its next workspace gets another: %v", a.repoLabel(repo), err)
	}
	return sid, wid, true
}

// What closeWorkspace does.
type closing int

const (
	leaveOpen    closing = iota
	closeTab             // close the workspace's tab; the session has others
	closeSession         // close the session: the workspace's tab is its last
)

// closeDecision decides how to close a workspace's tab wid, given whether
// its session is listed and the session's tabs. When Rex can't list the
// tabs, or the tab is gone but others remain, nothing is closed: a failed
// check never turns closing a tab into closing the session. A workspace
// with no tab id is from before repos shared a session, and had its own.
func closeDecision(listed bool, wid string, windows []rex.Window, windowsOK bool) closing {
	switch {
	case !listed:
		return leaveOpen
	case wid == "":
		return closeSession
	case !windowsOK:
		return leaveOpen
	}
	_, open := rex.FindWindow(windows, wid)
	others := len(windows)
	if open {
		others--
	}
	switch {
	case others == 0:
		return closeSession
	case open:
		return closeTab
	}
	return leaveOpen
}

// closeWorkspace closes a workspace's tab, and its repo session once no tabs
// are left.
func (a *App) closeWorkspace(sid, wid string) {
	if sid == "" {
		return
	}
	sessions, ok := a.rex.Sessions()
	listed := ok && rex.Listed(sessions, sid)
	var windows []rex.Window
	windowsOK := false
	if listed && wid != "" {
		windows, windowsOK = a.rex.Windows(sid)
	}
	switch closeDecision(listed, wid, windows, windowsOK) {
	case closeTab:
		a.rex.CloseWindow(sid, wid)
	case closeSession:
		a.rex.KillSession(sid)
	}
}

// selectSession switches the app to the new tab. Inside a palette popup, it
// hands the tab to the waiting palette action (see tinyarms.lua), which may
// switch the app without Remote Control. Otherwise it tries directly, which
// needs Remote Control.
func (a *App) selectSession(sid, wid, name string) {
	if result := os.Getenv("WS_RESULT"); result != "" {
		b, err := json.MarshalIndent(map[string]string{"session_id": sid, "window_id": wid}, "", "  ")
		if err == nil {
			err = records.WriteFile(result, append(b, '\n'))
		}
		if err != nil {
			warnf("tinyarms: can't hand the tab to the palette: %v", err)
			return
		}
		a.jumped = true
		return
	}
	if !a.rex.Select(sid, wid) {
		infof("Opened '%s' in the Rex sidebar.", name)
	}
}
