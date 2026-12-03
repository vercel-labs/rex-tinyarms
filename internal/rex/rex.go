// Package rex calls the rex CLI and reads its JSON answers.
package rex

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/vercel-labs/rex-tinyarms/internal/run"
)

// Flags go before every command. Background commands set it to
// --autostart=false: they must never start a Rex server, whose empty session
// list would look like every tab had closed.
var Flags []string

// Bin is the rex command: $TINYARMS_REX, which tests point at failing stubs
// to check that errors never delete anything, or rex.
func Bin() string {
	if b := os.Getenv("TINYARMS_REX"); b != "" {
		return b
	}
	return "rex"
}

// FindOnPath puts the rex CLI on PATH if it isn't there. Processes Rex starts
// from init.lua don't get it on their PATH, or every Rex query from the
// background would fail.
func FindOnPath(home string) {
	if os.Getenv("TINYARMS_REX") != "" {
		return
	}
	if _, err := exec.LookPath("rex"); err == nil {
		return
	}
	cands := []string{home + "/Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex"}
	more, _ := filepath.Glob("/Applications/Rex*.app/Contents/Helpers/*/Contents/MacOS/rex")
	for _, c := range append(cands, more...) {
		if st, err := os.Stat(c); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			os.Setenv("PATH", filepath.Dir(c)+":"+os.Getenv("PATH"))
			return
		}
	}
}

func args(a []string) []string { return append(append([]string{}, Flags...), a...) }

// Output runs rex and returns its stdout; its stderr is discarded.
func Output(a ...string) ([]byte, bool) { return run.Output(Bin(), args(a)...) }

// OutputShowingErrors is Output with rex's errors shown.
func OutputShowingErrors(a ...string) ([]byte, bool) {
	return run.OutputShowingErrors(Bin(), args(a)...)
}

// Quiet runs rex with all its output discarded.
func Quiet(a ...string) bool { return run.Quiet(Bin(), args(a)...) }

// QuietOut runs rex with its stdout discarded and its errors shown.
func QuietOut(a ...string) bool { return run.QuietOut(Bin(), args(a)...) }

// Session is an entry of `rex ls --json`.
type Session struct {
	ID    string `json:"session_id"`
	Label string `json:"label"`
}

// Window is an entry of `rex window ls --json` or of a session view.
type Window struct {
	ID             string  `json:"window_id"`
	Label          string  `json:"label"`
	FocusedBlockID string  `json:"focused_block_id"`
	Layers         []Layer `json:"layers"`
}

// Layer is a window's layer: "tiled" panes or a "floating" one.
type Layer struct {
	Kind   string  `json:"kind"`
	State  string  `json:"state"`
	Blocks []Block `json:"blocks"`
}

// Block is a pane.
type Block struct {
	ID    string `json:"block_id"`
	Label string `json:"label"`
}

// Blocks lists the window's blocks, in every layer.
func (w Window) Blocks() []string {
	var ids []string
	for _, l := range w.Layers {
		for _, b := range l.Blocks {
			ids = append(ids, b.ID)
		}
	}
	return ids
}

// Sessions is `rex ls`. ok is false if rex failed or the answer has no list
// of sessions.
func Sessions() ([]Session, bool) {
	out, ok := Output("ls", "--json")
	if !ok {
		return nil, false
	}
	var v struct{ Sessions *[]Session }
	if json.Unmarshal(out, &v) != nil || v.Sessions == nil {
		return nil, false
	}
	return *v.Sessions, true
}

// SessionExists is true if rex lists the session.
func SessionExists(sid string) bool {
	list, _ := Sessions()
	for _, s := range list {
		if s.ID == sid {
			return true
		}
	}
	return false
}

// Windows is `rex window ls` for a session. ok is false if rex failed or
// the answer has no list of windows.
func Windows(sid string) ([]Window, bool) {
	out, ok := Output("window", "ls", "-s", sid, "--json")
	if !ok {
		return nil, false
	}
	var v struct{ Windows *[]Window }
	if json.Unmarshal(out, &v) != nil || v.Windows == nil {
		return nil, false
	}
	return *v.Windows, true
}

// FindWindow is the session's window with this id, if rex lists it.
func FindWindow(windows []Window, wid string) (Window, bool) {
	for _, w := range windows {
		if w.ID == wid {
			return w, true
		}
	}
	return Window{}, false
}

// View is a session's `session.view`.
type View struct {
	ActiveWindowID string   `json:"active_window_id"`
	Windows        []Window `json:"windows"`
}

// SessionView asks a session for its view.
func SessionView(sid string) (View, bool) {
	out, ok := Output("api", "call", "-s", sid, "session.view", "{}")
	if !ok {
		return View{}, false
	}
	var v View
	return v, json.Unmarshal(out, &v) == nil
}

// Process is a pane's `process` answer.
type Process struct {
	Foreground *struct {
		PID   json.Number `json:"pid"`
		Cwd   string      `json:"cwd"`
		Argv0 string      `json:"argv0"`
	} `json:"foreground"`
	Ancestors []struct {
		Cwd string `json:"cwd"`
	} `json:"ancestors"`
}

// Cwd is the pane's folder: its foreground process's, else its shell's.
func (p Process) Cwd() string {
	if p.Foreground != nil && p.Foreground.Cwd != "" {
		return p.Foreground.Cwd
	}
	if len(p.Ancestors) > 0 {
		return p.Ancestors[0].Cwd
	}
	return ""
}

// PaneProcess asks a pane what it's running. ok is false if it can't answer.
func PaneProcess(sid, bid string) (Process, bool) {
	out, ok := Output("block", "call", "-s", sid, "-b", bid, "process", "{}")
	if !ok {
		return Process{}, false
	}
	var p Process
	_ = json.Unmarshal(out, &p)
	return p, true
}

// InstanceID is the running server's instance id, or "" if rex can't say.
func InstanceID() string {
	out, ok := Output("whoami", "--json")
	if !ok {
		return ""
	}
	var v struct {
		InstanceID string `json:"instance_id"`
	}
	_ = json.Unmarshal(out, &v)
	return v.InstanceID
}

// Compact is v as compact JSON, for rex API arguments.
func Compact(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(b.String(), "\n")
}
