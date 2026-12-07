package e2e

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rogpeppe/go-internal/testscript"
)

// ---------- talking to Rex ----------

// rex runs the rex CLI and returns its standard output.
func rex(ts *testscript.TestScript, args ...string) (string, error) {
	cmd := exec.Command("rex", args...)
	if ts != nil {
		cmd.Env = procEnv(ts)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return string(out), &rexError{args, err, strings.TrimSpace(stderr.String())}
	}
	return string(out), nil
}

type rexError struct {
	args   []string
	err    error
	stderr string
}

func (e *rexError) Error() string {
	return "rex " + strings.Join(e.args, " ") + ": " + e.err.Error() + ": " + e.stderr
}

// rexJSON runs rex and decodes its JSON answer into v.
func rexJSON(ts *testscript.TestScript, v any, args ...string) error {
	out, err := rex(ts, args...)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(out), v)
}

type rexSession struct {
	ID    string `json:"session_id"`
	Label string `json:"label"`
}

func rexSessions() []rexSession {
	var ls struct {
		Sessions []rexSession `json:"sessions"`
	}
	if rexJSON(nil, &ls, "ls", "--json") != nil {
		return nil
	}
	return ls.Sessions
}

type rexWindow struct {
	ID           string `json:"window_id"`
	Label        string `json:"label"`
	FocusedBlock string `json:"focused_block_id"`
}

// windows lists a session's tabs; ok is false if Rex didn't answer.
func windows(ts *testscript.TestScript, sid string) ([]rexWindow, bool) {
	var ls struct {
		Windows []rexWindow `json:"windows"`
	}
	if rexJSON(ts, &ls, "window", "ls", "-s", sid, "--json") != nil {
		return nil, false
	}
	return ls.Windows, true
}

func windowOf(ts *testscript.TestScript, sid, wid string) (rexWindow, bool) {
	ws, _ := windows(ts, sid)
	for _, w := range ws {
		if w.ID == wid {
			return w, true
		}
	}
	return rexWindow{}, false
}

func sessionLabel(ts *testscript.TestScript, sid string) (string, bool) {
	for _, s := range rexSessions() {
		if s.ID == sid {
			return s.Label, true
		}
	}
	return "", false
}

type rexBlock struct {
	ID    string `json:"block_id"`
	Label string `json:"label"`
}

type rexLayer struct {
	Kind   string     `json:"kind"`
	State  string     `json:"state"`
	Blocks []rexBlock `json:"blocks"`
}

type rexView struct {
	ActiveWindow string `json:"active_window_id"`
	Windows      []struct {
		ID     string     `json:"window_id"`
		Label  string     `json:"label"`
		Layers []rexLayer `json:"layers"`
	} `json:"windows"`
}

// floatingLayers is sub_layer in e2e.zsh: a tab's floating layers.
func floatingLayers(ts *testscript.TestScript, sid, wid string) []rexLayer {
	var v rexView
	if rexJSON(ts, &v, "api", "call", "-s", sid, "session.view") != nil {
		return nil
	}
	var out []rexLayer
	for _, w := range v.Windows {
		if w.ID != wid {
			continue
		}
		for _, l := range w.Layers {
			if l.Kind == "floating" {
				out = append(out, l)
			}
		}
	}
	return out
}

// subLabels is sub_labels in e2e.zsh: the floating panes' labels, sorted.
func subLabels(ts *testscript.TestScript, sid, wid string) string {
	var labels []string
	for _, l := range floatingLayers(ts, sid, wid) {
		for _, b := range l.Blocks {
			labels = append(labels, b.Label)
		}
	}
	sort.Strings(labels)
	return strings.Join(labels, ",")
}

type paneProcess struct {
	Foreground struct {
		Pid   json.Number `json:"pid"`
		Argv0 string      `json:"argv0"`
		Cwd   string      `json:"cwd"`
	} `json:"foreground"`
}

func paneProc(ts *testscript.TestScript, sid, bid string) (paneProcess, bool) {
	var p paneProcess
	return p, rexJSON(ts, &p, "block", "call", "-s", sid, "-b", bid, "process", "{}") == nil
}

// program is what a pane runs, as e2e.zsh reads it: argv0's last path
// element without a login shell's leading "-".
func program(p paneProcess) string {
	a := p.Foreground.Argv0
	if i := strings.LastIndex(a, "/"); i >= 0 {
		a = a[i+1:]
	}
	return strings.TrimPrefix(a, "-")
}

func programStates(ts *testscript.TestScript, sid, bid string) []string {
	var st struct {
		Records []struct {
			State string `json:"state"`
		} `json:"records"`
	}
	if rexJSON(ts, &st, "block", "call", "-s", sid, "-b", bid, "program_status", "{}") != nil {
		return nil
	}
	var out []string
	for _, r := range st.Records {
		out = append(out, r.State)
	}
	return out
}

func capture(ts *testscript.TestScript, sid, bid string) string {
	out, _ := rex(ts, "capture", "-s", sid, "-b", bid, "--trim", "--unwrap")
	return out
}

// newSession creates a Rex session and remembers it for cleanup.
func (w *world) newSession(ts *testscript.TestScript, args ...string) (string, error) {
	var s struct {
		ID string `json:"session_id"`
	}
	if err := rexJSON(ts, &s, append([]string{"new"}, args...)...); err != nil {
		return "", err
	}
	w.made = append(w.made, s.ID)
	if f, err := os.OpenFile(filepath.Join(runRoot, "sessions.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		f.WriteString(s.ID + "\n")
		f.Close()
	}
	return s.ID, nil
}

func firstBlock(ts *testscript.TestScript, sid string) (string, error) {
	var ls struct {
		Blocks []rexBlock `json:"blocks"`
	}
	if err := rexJSON(ts, &ls, "block", "ls", "-s", sid, "--json"); err != nil {
		return "", err
	}
	if len(ls.Blocks) == 0 {
		return "", &rexError{[]string{"block", "ls", "-s", sid}, nil, "no blocks"}
	}
	return ls.Blocks[0].ID, nil
}

// ---------- the commands that drive Rex ----------

func rexCommands() map[string]command {
	return map[string]command{
		// ui LABEL CWD SUB: start `tinyarms ui SUB` in its own session, as
		// the palette does for New, Restore and Add Repo. $RESULT, if set,
		// is the file the palette action waits on.
		"ui": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: ui LABEL CWD SUB")
			}
			cmd := append([]string{"env"}, w.uiEnv...)
			cmd = append(cmd, "WS_CWD="+a[1], "WS_RESULT="+ts.Getenv("RESULT"), binary, "ui", a[2])
			return w.startPopupSession(ts, "tinyarms-test-"+a[0], a[1], cmd)
		}},
		// ui-run LABEL CWD [K=V...] ARGS...: run tinyarms ARGS the same way,
		// with extra settings.
		"ui-run": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 3 {
				return broke("usage: ui-run LABEL CWD [K=V...] ARGS...")
			}
			env, rest := withEnv(w.uiEnv, a[2:])
			cmd := append(append([]string{"env"}, env...), binary)
			return w.startPopupSession(ts, "tinyarms-test-"+a[0], a[1], append(cmd, rest...))
		}},
		// ui-env K=V | -u K: change the settings popups get.
		"ui-env": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			env, rest := withEnv(w.uiEnv, a)
			if len(rest) > 0 {
				return broke("usage: ui-env K=V... | -u K")
			}
			w.uiEnv = env
			return yes("")
		}},
		// popup SESSION WINDOW SUB: `tinyarms ui SUB` as a floating popup
		// over a workspace's tab, exactly the way the palette action does.
		"popup": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: popup SESSION WINDOW SUB")
			}
			cmd := append([]string{"env"}, w.uiEnv...)
			cmd = append(cmd, "WS_CWD="+w.T, "WS_WINDOW="+a[1], binary, "ui", a[2])
			spec, _ := json.Marshal(map[string]any{
				"window_id": a[1], "bounds": []float64{0.15, 0.15, 0.7, 0.6}, "focus": true,
				"layout": map[string]any{"block": map[string]any{
					"flavor":  "com.superlogical.terminal.shell",
					"options": map[string]any{"cwd": w.T, "command": cmd},
				}},
			})
			var r struct {
				Blocks []string `json:"block_ids"`
			}
			if err := rexJSON(ts, &r, "api", "call", "-s", a[0], "session.new_layer", string(spec)); err != nil || len(r.Blocks) == 0 {
				return broke("couldn't open the popup: %v", err)
			}
			w.setPopup(ts, a[0], r.Blocks[0])
			return yes("")
		}},
		// revive-popup: what Rex shows after a restart, over a new session
		// tinyarms-test-host.
		"revive-popup": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			host, err := w.newSession(ts, "tinyarms-test-host", "--json")
			if err != nil {
				return broke("%v", err)
			}
			w.tests = append(w.tests, host)
			time.Sleep(time.Second)
			w.runTinyarms(ts, []string{"TINYARMS_PROMPT_SESSION=" + host, "revive-prompt"})
			var ls struct {
				Blocks []rexBlock `json:"blocks"`
			}
			w.setPopup(ts, host, "")
			if err := rexJSON(ts, &ls, "block", "ls", "-s", host, "--json"); err != nil {
				return broke("%v", err)
			}
			for _, b := range ls.Blocks {
				if b.Label == "tinyarms revive" {
					w.setPopup(ts, host, b.ID)
				}
			}
			return yes("")
		}},
		// rex-new VAR LABEL [-c DIR] [-- CMD...]: a session; its id in $VAR.
		"rex-new": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 2 {
				return broke("usage: rex-new VAR LABEL [-c DIR] [-- CMD...]")
			}
			args := []string{a[1]}
			rest := a[2:]
			if len(rest) >= 2 && rest[0] == "-c" {
				args = append(args, "-c", rest[1])
				rest = rest[2:]
			}
			args = append(args, "--json")
			if len(rest) > 0 {
				if rest[0] != "--" {
					return broke("usage: rex-new VAR LABEL [-c DIR] [-- CMD...]")
				}
				args = append(args, rest...)
			}
			sid, err := w.newSession(ts, args...)
			if err != nil {
				return broke("%v", err)
			}
			ts.Setenv(a[0], sid)
			return yes("")
		}},
		// test-session SID: one of e2e.zsh's TEST_SESSIONS, which
		// kill-test-sessions closes.
		"test-session": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			w.tests = append(w.tests, a...)
			return yes("")
		}},
		"kill-test-sessions": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			for _, s := range w.tests {
				rex(ts, "kill", s)
			}
			return yes("")
		}},
		"first-block": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: first-block VAR SESSION")
			}
			b, err := firstBlock(ts, a[1])
			if err != nil {
				return broke("%v", err)
			}
			ts.Setenv(a[0], b)
			return yes("")
		}},
		// split VAR SESSION BLOCK right|below: a new pane, unfocused.
		"split": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 4 {
				return broke("usage: split VAR SESSION BLOCK right|below")
			}
			var r struct {
				Blocks []string `json:"block_ids"`
			}
			if err := rexJSON(ts, &r, "split", "-s", a[1], "-b", a[2], "--split="+a[3], "--focus=false", "--json"); err != nil || len(r.Blocks) == 0 {
				return broke("split: %v", err)
			}
			ts.Setenv(a[0], r.Blocks[0])
			return yes("")
		}},
		// focused-block VAR SESSION WINDOW: the tab's focused pane.
		"focused-block": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: focused-block VAR SESSION WINDOW")
			}
			win, _ := windowOf(ts, a[1], a[2])
			ts.Setenv(a[0], win.FocusedBlock)
			return yes("")
		}},
		"rex-kill":       {soft: true, run: rexAction("kill", 1, func(a []string) []string { return []string{"kill", a[0]} })},
		"window-close":   {soft: true, run: rexAction("window-close", 2, func(a []string) []string { return []string{"window", "close", "-s", a[0], a[1]} })},
		"window-rename":  {soft: true, run: rexAction("window-rename", 3, func(a []string) []string { return []string{"window", "rename", "-s", a[0], a[1], a[2]} })},
		"session-rename": {soft: true, run: rexAction("session-rename", 2, func(a []string) []string { return []string{"session", "rename", a[0], a[1]} })},
		"block-close":    {soft: true, run: rexAction("block-close", 2, func(a []string) []string { return []string{"block", "close", "-s", a[0], a[1]} })},
		// send-line SESSION BLOCK TEXT: type TEXT and Enter into a pane.
		"send-line": {soft: true, run: rexAction("send-line", 3, func(a []string) []string { return []string{"send", "-s", a[0], "-b", a[1], "--", a[2] + "\r"} })},
		"send-key":  {soft: true, run: rexAction("send-key", 3, func(a []string) []string { return []string{"send-key", "-s", a[0], "-b", a[1], a[2]} })},
		// report-state SESSION BLOCK STATE: the pane reports an agent state
		// to Rex, as agents do (OSC 7501).
		"report-state": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: report-state SESSION BLOCK STATE")
			}
			_, err := rex(ts, "send", "-s", a[0], "-b", a[1], "--", reportLine(a[2])+"\r")
			return is(err == nil, "%v", err)
		}},
		// osc SESSION BLOCK STATE: report-state, retyped until Rex has it.
		"osc": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: osc SESSION BLOCK STATE")
			}
			for range 5 {
				rex(ts, "send", "-s", a[0], "-b", a[1], "--", reportLine(a[2])+"\r")
				time.Sleep(time.Second)
				if st := programStates(ts, a[0], a[1]); len(st) > 0 && st[0] == a[2] {
					return yes("")
				}
			}
			return no("Rex never showed state %s", a[2])
		}},

		// The popup in front: what the screen commands read and type into.
		"type": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: type LINE")
			}
			_, err := rex(ts, "send", "-s", w.S, "-b", w.B, "--", a[0]+"\r")
			return is(err == nil, "%v", err)
		}},
		// pick [FILTER]: in an fzf list, type a filter (if any), give fzf a
		// moment to apply it, then press Enter. A person never types and
		// presses Enter in the same instant.
		"pick": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) > 1 {
				return broke("usage: pick [FILTER]")
			}
			if len(a) == 1 && a[0] != "" {
				rex(ts, "send", "-s", w.S, "-b", w.B, "--", a[0])
			}
			time.Sleep(600 * time.Millisecond)
			_, err := rex(ts, "send", "-s", w.S, "-b", w.B, "--", "\r")
			return is(err == nil, "%v", err)
		}},
		"key": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: key KEY")
			}
			_, err := rex(ts, "send-key", "-s", w.S, "-b", w.B, a[0])
			return is(err == nil, "%v", err)
		}},
		// expect TEXT [SECONDS]: TEXT shows on the popup's screen within
		// SECONDS (15).
		"expect": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 1 || len(a) > 2 {
				return broke("usage: expect TEXT [SECONDS]")
			}
			secs := 15
			if len(a) == 2 {
				secs, _ = strconv.Atoi(a[1])
			}
			for range secs * 4 {
				if strings.Contains(capture(ts, w.S, w.B), a[0]) {
					return yes("saw %q", a[0])
				}
				time.Sleep(250 * time.Millisecond)
			}
			return no("expected to see: %s\n    screen was:\n%s", a[0], indent(capture(ts, w.S, w.B)))
		}},
		// screen-has TEXT: on the popup's screen now.
		"screen-has": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: screen-has TEXT")
			}
			s := capture(ts, w.S, w.B)
			return is(strings.Contains(s, a[0]), "screen:\n%s", indent(s))
		}},
		"no-bad-output": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			s := capture(ts, w.S, w.B)
			return is(!badOutput.MatchString(s), "screen:\n%s", indent(s))
		}},
		// pane-has SESSION BLOCK TEXT: on that pane's screen now.
		"pane-has": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: pane-has SESSION BLOCK TEXT")
			}
			s := capture(ts, a[0], a[1])
			return is(strings.Contains(s, a[2]), "screen:\n%s", indent(s))
		}},
		// pane-has-line SESSION BLOCK LINE: a whole line of that pane's screen.
		"pane-has-line": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: pane-has-line SESSION BLOCK LINE")
			}
			s := capture(ts, a[0], a[1])
			for _, l := range strings.Split(s, "\n") {
				if l == a[2] {
					return yes("screen:\n%s", indent(s))
				}
			}
			return no("screen:\n%s", indent(s))
		}},

		// Sessions and tabs.
		"session-alive": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: session-alive SESSION")
			}
			_, ok := sessionLabel(ts, a[0])
			return is(a[0] != "" && ok, "session %q alive: %v", a[0], ok)
		}},
		"session-label": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: session-label SESSION WANT")
			}
			l, _ := sessionLabel(ts, a[0])
			return is(l == a[1], "session %q is labeled %q", a[0], l)
		}},
		"window-label": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: window-label SESSION WINDOW WANT")
			}
			win, _ := windowOf(ts, a[0], a[1])
			return is(win.Label == a[2], "tab %q is labeled %q", a[1], win.Label)
		}},
		// window-alive SESSION WINDOW: the tab is there (has a label).
		"window-alive": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: window-alive SESSION WINDOW")
			}
			win, _ := windowOf(ts, a[0], a[1])
			return is(win.Label != "", "tab %q label %q", a[1], win.Label)
		}},
		"window-count": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: window-count SESSION N")
			}
			ws, ok := windows(ts, a[0])
			n := ""
			if ok {
				n = strconv.Itoa(len(ws))
			}
			return is(n == a[1], "session %q has %q tabs", a[0], n)
		}},
		// focused-is SESSION WINDOW BLOCK: the tab's focus is on BLOCK.
		"focused-is": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: focused-is SESSION WINDOW BLOCK")
			}
			win, _ := windowOf(ts, a[0], a[1])
			return is(win.FocusedBlock == a[2], "focused block %q", win.FocusedBlock)
		}},
		// pane-prog SESSION BLOCK WANT: the program in the pane's foreground.
		"pane-prog": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: pane-prog SESSION BLOCK WANT")
			}
			p, _ := paneProc(ts, a[0], a[1])
			return is(program(p) == a[2], "the pane runs %q", program(p))
		}},
		// pane-cwd SESSION BLOCK GLOB: the pane's foreground folder matches.
		"pane-cwd": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: pane-cwd SESSION BLOCK GLOB")
			}
			p, _ := paneProc(ts, a[0], a[1])
			return is(glob(a[2], p.Foreground.Cwd), "the pane is in %q", p.Foreground.Cwd)
		}},
		// blocked SESSION BLOCK: the pane told Rex it waits on the user.
		"blocked": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: blocked SESSION BLOCK")
			}
			st := programStates(ts, a[0], a[1])
			n := 0
			for _, s := range st {
				if s == "blocked" {
					n++
				}
			}
			return is(n >= 1, "program states %v", st)
		}},

		// Subagent panes: the floating layers in a tab.
		"sub-labels": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: sub-labels SESSION WINDOW WANT")
			}
			l := subLabels(ts, a[0], a[1])
			return is(l == a[2], "floating panes %q", l)
		}},
		"wait-labels": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: wait-labels SESSION WINDOW WANT")
			}
			l := ""
			for range 40 {
				if l = subLabels(ts, a[0], a[1]); l == a[2] {
					return yes("floating panes %q", l)
				}
				time.Sleep(250 * time.Millisecond)
			}
			return no("floating panes %q", l)
		}},
		"sub-state": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: sub-state SESSION WINDOW WANT")
			}
			st := ""
			if ls := floatingLayers(ts, a[0], a[1]); len(ls) > 0 {
				st = ls[0].State
			}
			return is(st == a[2], "first floating layer is %q", st)
		}},
		// guard-close BIN [K=V]...: press the guarded close key in a workspace
		// tab's only pane, with BIN as the tinyarms CLI. It runs
		// rex/tinyarms.lua in Rex's Lua with stand-ins for the session and
		// the app (see guard.lua in the script, which reads each K=V), so no
		// tab is involved. The output, for out-glob, is "closed", "prompt" or
		// "refused: REASON", in quotes.
		"guard-close": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 1 {
				return broke("usage: guard-close BIN [K=V]...")
			}
			plugin, err := filepath.Abs("../rex/tinyarms.lua")
			if err != nil {
				return broke("%v", err)
			}
			settings := "return { bin = " + strconv.Quote(ts.MkAbs(a[0])) + ", guard_close = true, keys = false, background = false }\n"
			if err := os.MkdirAll(w.T+"/config/tinyarms", 0o755); err != nil {
				return broke("%v", err)
			}
			if err := os.WriteFile(w.T+"/config/tinyarms/settings.lua", []byte(settings), 0o644); err != nil {
				return broke("%v", err)
			}
			cmd := exec.Command("rex", append([]string{"--autostart=false", "--timeout", "60s", "do", w.T + "/guard.lua", "plugin=" + plugin}, a[1:]...)...)
			cmd.Env = append(procEnv(ts), "XDG_CONFIG_HOME="+w.T+"/config")
			out, err := cmd.CombinedOutput()
			w.comb = string(out)
			return is(err == nil, "%v; output:\n%s", err, indent(w.comb))
		}},
		"sub-block": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: sub-block VAR SESSION WINDOW")
			}
			b := ""
			if ls := floatingLayers(ts, a[1], a[2]); len(ls) > 0 && len(ls[0].Blocks) > 0 {
				b = ls[0].Blocks[0].ID
			}
			ts.Setenv(a[0], b)
			return yes("")
		}},
	}
}

var badOutput = regexp.MustCompile(`r=/|fatal:|unrecognized|no such|parameter not set`)

// reportLine is the command e2e.zsh types to report a state:
// printf '\033]7501;state=STATE:app=test\033\\'
func reportLine(state string) string {
	return `printf '\033]7501;state=` + state + `:app=test\033\\'`
}

func (w *world) startPopupSession(ts *testscript.TestScript, label, cwd string, cmd []string) outcome {
	sid, err := w.newSession(ts, append([]string{label, "-c", cwd, "--keep-open", "--json", "--"}, cmd...)...)
	if err != nil {
		return broke("%v", err)
	}
	w.tests = append(w.tests, sid)
	b, err := firstBlock(ts, sid)
	if err != nil {
		return broke("%v", err)
	}
	w.setPopup(ts, sid, b)
	return yes("")
}

// setPopup makes a pane the one the screen commands use; $S and $B name it.
func (w *world) setPopup(ts *testscript.TestScript, sid, bid string) {
	w.S, w.B = sid, bid
	ts.Setenv("S", sid)
	ts.Setenv("B", bid)
}

// rexAction is a rex call whose failure e2e.zsh ignores (>/dev/null 2>&1).
func rexAction(name string, n int, args func([]string) []string) func(*world, *testscript.TestScript, []string) outcome {
	return func(w *world, ts *testscript.TestScript, a []string) outcome {
		if len(a) != n {
			return broke("%s takes %d arguments", name, n)
		}
		_, err := rex(ts, args(a)...)
		return is(err == nil, "%v", err)
	}
}

func indent(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = "      | " + l
	}
	return strings.Join(lines, "\n")
}

// glob matches s against a pattern whose only wildcard is *, like the
// [[ $x == *"text"* ]] tests of e2e.zsh.
func glob(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return s == pattern
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	for i, p := range parts[1:] {
		if i == len(parts)-2 {
			return strings.HasSuffix(s, p)
		}
		j := strings.Index(s, p)
		if j < 0 {
			return false
		}
		s = s[j+len(p):]
	}
	return true
}
