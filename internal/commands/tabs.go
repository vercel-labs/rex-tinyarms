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

// repoSession is the repo's live session id, or "".
func repoSession(repo string) string {
	f := stateDir + "/sessions/" + repoKey(repo)
	if !exists(f) {
		return ""
	}
	sid := readTrim(f)
	if rex.SessionExists(sid) {
		return sid
	}
	return ""
}

func setRepoSession(repo, sid string) {
	os.MkdirAll(stateDir+"/sessions", 0o755)
	os.WriteFile(stateDir+"/sessions/"+repoKey(repo), []byte(sid+"\n"), 0o644)
}

// openWorkspace opens a workspace tab in its repo's session.
func openWorkspace(repo, name, dir string, command []string) (sid, wid string, ok bool) {
	// Keep the tab when the agent exits (Ctrl-C, /exit, a crash): drop into a
	// shell in the workspace instead, so only the user closes the tab.
	cmd := append([]string{"sh", "-c", `"$@"; exec "${SHELL:-/bin/zsh}" -l`, "tinyarms-agent"}, command...)
	sid = repoSession(repo)
	if sid != "" {
		out, ok := rex.OutputShowingErrors(append([]string{"window", "new", "-s", sid, tabMark + " " + name, "-c", dir, "--json", "--"}, cmd...)...)
		if !ok {
			return "", "", false
		}
		var v struct {
			WindowID string `json:"window_id"`
		}
		_ = json.Unmarshal(out, &v)
		return sid, v.WindowID, true
	}
	out, ok := rex.OutputShowingErrors(append([]string{"new", repoLabel(repo), "--window", tabMark + " " + name, "-c", dir, "--json", "--"}, cmd...)...)
	if !ok {
		return "", "", false
	}
	var v struct {
		SessionID      string `json:"session_id"`
		InitialWindows []struct {
			WindowID string `json:"window_id"`
		} `json:"initial_windows"`
	}
	_ = json.Unmarshal(out, &v)
	if len(v.InitialWindows) > 0 {
		wid = v.InitialWindows[0].WindowID
	}
	setRepoSession(repo, v.SessionID)
	return v.SessionID, wid, true
}

// closeWorkspace closes a workspace's tab, and its repo session once no tabs
// are left. When Rex can't list the session's tabs, nothing is closed: a
// failed check never turns closing a tab into closing the session.
func closeWorkspace(sid, wid string) {
	if sid == "" || !rex.SessionExists(sid) {
		return
	}
	if wid != "" {
		windows, ok := rex.Windows(sid)
		if !ok {
			return
		}
		rest := 0
		for _, w := range windows {
			if w.ID != wid {
				rest++
			}
		}
		if rest > 0 {
			if _, open := rex.FindWindow(windows, wid); open {
				rex.Quiet("window", "close", "-s", sid, wid)
			}
			return
		}
	}
	rex.Quiet("kill", sid)
}

// selectSession switches the app to the new tab. Inside a palette popup, it
// hands the tab to the waiting palette action (see tinyarms.lua), which may
// switch the app without Remote Control. Otherwise it tries directly, which
// needs Remote Control.
func selectSession(sid, wid, name string) {
	if result := os.Getenv("WS_RESULT"); result != "" {
		b := records.Indent([]byte(rex.Compact(map[string]string{"session_id": sid, "window_id": wid})))
		if os.WriteFile(result+".tmp", b, 0o644) == nil {
			os.Rename(result+".tmp", result)
		}
		jumpName = name
		return
	}
	if !rex.Quiet("do", "session.select", "session_id="+sid, "window_id="+wid) {
		infof("Opened '%s' in the Rex sidebar.", name)
	}
}
