// Package commands is tinyarms' commands: workspaces (new, archive,
// restore, forget, list), repos, and the background jobs that keep tab
// labels, closed tabs, the list of running agents and subagent panes up to
// date.
package commands

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vercel-labs/rex-tinyarms/internal/agents"
	"github.com/vercel-labs/rex-tinyarms/internal/epoch"
	"github.com/vercel-labs/rex-tinyarms/internal/lock"
	"github.com/vercel-labs/rex-tinyarms/internal/records"
	"github.com/vercel-labs/rex-tinyarms/internal/repos"
	"github.com/vercel-labs/rex-tinyarms/internal/rex"
	"github.com/vercel-labs/rex-tinyarms/internal/run"
)

// Workspace tabs are labeled "⎇ name", or "⎇ name · PR#123 open", to set
// them apart from your own tabs.
const (
	tabMark   = "⎇"
	staleMark = "🕒" // ends the label of a tab with no recent activity
)

var (
	self       string // this program, for the processes it starts
	home       string
	wsHome     string // where workspaces live
	stateDir   string
	reposFile  string // one repo folder per line
	spares     string
	claudeDir  string // Claude Code's transcripts, for activity and subagents
	agentsFile string
	jumpName   string // the workspace handed to the palette action, if any
	stdin      = bufio.NewReader(os.Stdin)
)

// Init reads the settings from the environment and makes the state folder.
func Init() error {
	home = os.Getenv("HOME")
	os.Setenv("PATH", home+"/.local/bin:/opt/homebrew/bin:/usr/local/bin:"+os.Getenv("PATH"))
	rex.FindOnPath(home)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	wsHome = env("TINYARMS_HOME", home+"/rex-workspaces")
	stateDir = wsHome + "/.tinyarms"
	reposFile = stateDir + "/repos"
	spares = wsHome + "/.spares"
	claudeDir = env("CLAUDE_CONFIG_DIR", home+"/.claude")
	agentsFile = env("TINYARMS_AGENTS_FILE", env("XDG_CONFIG_HOME", home+"/.config")+"/tinyarms/agents.conf")
	snapshotFile = stateDir + "/snapshot.json"
	reviveFile = stateDir + "/revive.json"
	declinedFile = stateDir + "/revive.declined.json"
	return os.MkdirAll(stateDir, 0o755)
}

// env is an environment variable, or def if it's unset or empty.
func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// seconds reads a number of seconds from the environment.
func seconds(name string, def float64) time.Duration {
	f, err := strconv.ParseFloat(os.Getenv(name), 64)
	if err != nil {
		f = def
	}
	return time.Duration(f * float64(time.Second))
}

// ---------- errors ----------

// An Exit ends the command with Code, after printing Msg as
// "tinyarms: Msg" unless it's empty (the reason was shown already).
type Exit struct {
	Code int
	Msg  string
}

func (e *Exit) Error() string { return e.Msg }

func die(format string, a ...any) error { return &Exit{1, fmt.Sprintf(format, a...)} }

// failed ends a command whose reason a program it ran has shown already.
var failed = &Exit{Code: 1}

// Report prints an error the way the CLI does and returns the exit code.
func Report(err error) int {
	if err == nil {
		return 0
	}
	var e *Exit
	if errors.As(err, &e) {
		if e.Msg != "" {
			fmt.Fprintln(os.Stderr, "tinyarms: "+e.Msg)
		}
		return e.Code
	}
	fmt.Fprintln(os.Stderr, "tinyarms: "+err.Error())
	return 1
}

func info(a ...any) { fmt.Println(a...) }

func infof(format string, a ...any) { fmt.Printf(format+"\n", a...) }

func warnf(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }

// readLine reads a line typed at the prompt. ok is false at the end of input.
func readLine() (string, bool) {
	l, err := stdin.ReadString('\n')
	if err != nil && l == "" {
		return "", false
	}
	return strings.TrimSuffix(l, "\n"), true
}

// ---------- signals ----------

var (
	sigMu      sync.Mutex
	sigActions []func()
	sigCh      chan os.Signal
)

// onSignals runs f on SIGINT, SIGTERM or SIGHUP until the returned function
// is called, which puts back what was there before.
func onSignals(f func()) (restore func()) {
	sigMu.Lock()
	defer sigMu.Unlock()
	if sigCh == nil {
		sigCh = make(chan os.Signal, 1)
		go func() {
			for range sigCh {
				sigMu.Lock()
				var a func()
				if n := len(sigActions); n > 0 {
					a = sigActions[n-1]
				}
				sigMu.Unlock()
				if a != nil {
					a()
				}
			}
		}()
	}
	if len(sigActions) == 0 {
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	}
	sigActions = append(sigActions, f)
	n := len(sigActions)
	return func() {
		sigMu.Lock()
		defer sigMu.Unlock()
		sigActions = sigActions[:n-1]
		if len(sigActions) == 0 {
			signal.Reset(syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
		}
	}
}

// ---------- locks ----------

var held []*lock.Lock // locks this process holds until it ends

// onlyOne makes this process the only copy of a background job: it holds
// NAME.lock until it ends, including across exec. false if another copy
// holds it. The kernel drops the lock however the holder ends, so it never
// goes stale.
func onlyOne(name string) (*lock.Lock, bool) {
	l, ok, _ := lock.Try(stateDir + "/" + name + ".lock")
	if ok {
		held = append(held, l)
	}
	return l, ok
}

// withLock runs fn under a named lock. A call while it's held asks the
// holder to run fn once more instead of waiting, so bursts of events
// coalesce.
func withLock(name string, fn func()) {
	file, again := stateDir+"/"+name+".lock", stateDir+"/"+name+".again"
	for {
		l, ok, _ := lock.Try(file)
		if !ok {
			touch(again) // ask the holder to go again
			if l, ok, _ = lock.Try(file); !ok {
				return // it's still running, so it will
			}
		}
		for {
			os.Remove(again)
			fn()
			if !exists(again) {
				break
			}
		}
		l.Release()
		// A request can land between the last check and the release.
		if !exists(again) {
			return
		}
	}
}

// ---------- files ----------

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func isDir(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }

func touch(p string) {
	if f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE, 0o644); err == nil {
		f.Close()
		now := time.Now()
		_ = os.Chtimes(p, now, now)
	}
}

func readTrim(p string) string {
	b, _ := os.ReadFile(p)
	return strings.TrimRight(string(b), "\n")
}

func appendLine(p, line string) {
	if f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644); err == nil {
		fmt.Fprintln(f, line)
		f.Close()
	}
}

func logDecision(msg string) { appendLine(stateDir+"/reconcile.log", epoch.Now()+" "+msg) }

func tilde(p string) string { return repos.Tilde(home, p) }

// ---------- records ----------

func repoKey(repo string) string { return repos.Key(home, repo) }

func stateFile(repo, name string) string {
	return stateDir + "/" + repoKey(repo) + "--" + name + ".json"
}

func allRecords() []string { return records.All(stateDir) }

// record reads a record; a missing or broken one is empty.
func record(f string) *records.Record {
	r, ok := records.Read(f)
	if !ok {
		return records.New(f)
	}
	return r
}

// findWS finds a workspace's record by name (or REPO-KEY/NAME), else the
// active one in the tab WS_WINDOW, else the one whose folder holds WS_CWD
// (or the current folder).
func findWS(want string) (string, error) {
	if want != "" {
		if k, n, ok := strings.Cut(want, "/"); ok && k != "" && n != "" {
			if f := stateDir + "/" + k + "--" + n + ".json"; exists(f) {
				return f, nil
			}
		}
		var hits, both []string
		for _, f := range allRecords() {
			if record(f).Str("name") == want {
				hits = append(hits, f)
				both = append(both, strings.Replace(strings.TrimSuffix(filepath.Base(f), ".json"), "--", "/", 1))
			}
		}
		switch {
		case len(hits) == 1:
			return hits[0], nil
		case len(hits) > 1:
			return "", die("more than one workspace is named '%s'; use one of: %s", want, strings.Join(both, ", "))
		}
		return "", die("no workspace named '%s'", want)
	}
	if w := os.Getenv("WS_WINDOW"); w != "" {
		for _, f := range allRecords() {
			r := record(f)
			if r.Str("window_id") == w && r.Str("status") == "active" {
				return f, nil
			}
		}
	}
	dir := env("WS_CWD", "")
	if dir == "" {
		dir, _ = os.Getwd()
	}
	for _, f := range allRecords() {
		p := record(f).Str("path")
		if dir == p || strings.HasPrefix(dir, p+"/") {
			return f, nil
		}
	}
	return "", die("not inside a workspace; pass its name (see 'tinyarms list')")
}

// ---------- agents ----------

func loadAgents() []agents.Agent { return agents.Load(agentsFile) }

func agent(name string) agents.Agent {
	a, _ := agents.Find(loadAgents(), name)
	return a
}

// ---------- fzf ----------

// fzfPick shows a list with fzf: arrow keys, click to select, double-click
// to pick, type to filter. Input is "label<TAB>value" lines. It returns what
// was typed and the chosen value (empty if nothing matched). ok is false if
// it was cancelled.
func fzfPick(header, input string) (query, chosen string, ok bool) {
	out := run.WithInput(input, "fzf", "--layout=reverse", "--height=~90%", "--info=inline-right",
		"--header="+header, "--header-first", "--prompt=filter> ", "--pointer=▶",
		"--delimiter=\t", "--with-nth=1", "--no-sort", "--cycle",
		"--print-query", "--bind", "enter:accept-or-print-query")
	out = strings.TrimRight(out, "\n")
	if out == "" {
		return "", "", false
	}
	query, rest, has := strings.Cut(out, "\n")
	if has {
		chosen = rest
		if _, v, tab := strings.Cut(rest, "\t"); tab {
			chosen = v
		}
	}
	return query, chosen, true
}
