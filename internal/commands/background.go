package commands

import (
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/vercel-labs/rex-tinyarms/internal/claude"
	"github.com/vercel-labs/rex-tinyarms/internal/fx"
	"github.com/vercel-labs/rex-tinyarms/internal/lines"
	"github.com/vercel-labs/rex-tinyarms/internal/rex"
	"github.com/vercel-labs/rex-tinyarms/internal/run"
)

// Start starts the background processes in their own sessions. Processes
// Rex starts from init.lua can be killed by Rex later, so the config calls
// this instead. Each exits at once if a copy is already running.
func Start() error {
	reviveCheck()
	if exists(reviveFile) {
		run.Detach(self, "revive-prompt")
	}
	run.Detach(self, "watch")
	run.Detach(self, "events")
	if os.Getenv("TINYARMS_SUBAGENTS") == "1" {
		run.Detach(self, "subagents")
	} else {
		stopSubagents()
	}
	return nil
}

// Watch runs every round of background upkeep, once a minute. One instance.
func Watch() error {
	if _, ok := onlyOne("watch"); !ok {
		return nil
	}
	pidfile := stateDir + "/watch.pid"
	pid := fmt.Sprint(os.Getpid())
	os.WriteFile(pidfile, []byte(pid+"\n"), 0o644)
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-sigs
		if readTrim(pidfile) == pid {
			os.Remove(pidfile)
		}
		os.Exit(1)
	}()
	for {
		run.Detach(self, "events") // a no-op if it's already running
		Reconcile()
		pruneDeadRecords()
		Snapshot()
		Refresh()
		for _, r := range listRepos() {
			Spare([]string{r})
		}
		time.Sleep(seconds("TINYARMS_REFRESH_SECONDS", 60))
	}
}

// ---- Subagents: each running Claude Code or fx subagent gets a minimized
// floating pane in its workspace tab, showing its transcript as it's written.
// The pane closes when the subagent ends, and a new one opens if it's resumed.
// See the claude and fx packages for what each agent's files say.
//
// The subagents process finds running subagents without a pane and opens one.
// Each pane's own program decides when its subagent has ended. Each pass runs
// every 2 seconds, so everything is read once, incrementally, and remembered.

type subagentWatch struct {
	claude   *claude.Tracker
	fx       *fx.Tracker
	fxHome   string
	newsRead map[string]bool // session transcripts read this pass
}

func newSubagentWatch() *subagentWatch {
	r := lines.NewReader()
	return &subagentWatch{claude: claude.NewTracker(claudeDir, r), fx: fx.NewTracker(r), fxHome: env("FX_HOME", home+"/.fx")}
}

func isFx(log string) bool { return filepath.Base(log) == "log.jsonl" }

func (s *subagentWatch) ended(log string) bool {
	if isFx(log) {
		return s.fx.Ended(log)
	}
	return s.claude.Ended(log)
}

// shownFile records that a subagent has a pane (or had one you closed).
func shownFile(wid, log string) string {
	d := stateDir + "/subagents/" + strings.TrimPrefix(wid, "window:") + "/"
	if isFx(log) {
		return d + "fx-" + filepath.Base(filepath.Dir(log))
	}
	return d + strings.TrimSuffix(filepath.Base(log), ".jsonl")
}

// running lists the transcripts of the subagents running in dir that don't
// have a pane, among Claude's and these recent fx logs. Cheap checks first: most candidates are long over.
func (s *subagentWatch) running(dir, wid string, fxLogs []string) []string {
	var found []string
	for _, log := range s.claude.Subagents(dir) {
		if exists(shownFile(wid, log)) {
			continue
		}
		if session := claude.SessionOf(log); !s.newsRead[session] {
			s.claude.ReadNews(session)
			s.newsRead[session] = true
		}
		if !s.claude.Ended(log) {
			found = append(found, log)
		}
	}
	for _, log := range fxLogs {
		if s.fx.Workspace(log) != dir || exists(shownFile(wid, log)) {
			continue
		}
		s.fx.NoteTurns(log, s.fx.Lines.New(log, fx.TurnPattern))
		if !s.fx.Ended(log) {
			found = append(found, log)
		}
	}
	return found
}

func subagentTitle(log string) string {
	if isFx(log) {
		return fx.Title(log)
	}
	return claude.Title(log)
}

// SubagentView is the pane's program: it prints the transcript as it grows,
// and exits (closing the pane) once the subagent has ended, removing SHOWN so
// that a resumed subagent gets a new pane. A pane you close is killed, so
// SHOWN stays and that subagent gets no other.
func SubagentView(args []string) error {
	if len(args) < 2 {
		return nil
	}
	log, shown := args[0], args[1]
	s := newSubagentWatch()
	render, session := claude.Render, ""
	fmt.Printf("\x1b[1m%s\x1b[0m\n", subagentTitle(log))
	if isFx(log) {
		render = fx.Render
	} else {
		// Only news from now on: it was running when this pane opened.
		session = claude.SessionOf(log)
		s.claude.Lines.Skip(session)
	}
	for {
		if l := s.claude.Lines.New(log, nil); len(l) > 0 {
			for _, line := range l {
				for _, out := range render(line) {
					fmt.Println(out)
				}
			}
			if session == "" {
				s.fx.NoteTurns(log, l)
			}
		}
		if session != "" {
			s.claude.RefreshLive()
			s.claude.ReadNews(session)
		}
		if s.ended(log) {
			break
		}
		time.Sleep(time.Second)
	}
	os.Remove(shown)
	fmt.Print("\n\x1b[32m✓ ended\x1b[39m\n")
	time.Sleep(3 * time.Second)
	return nil
}

type layerBlock struct {
	Block struct {
		Flavor  string `json:"flavor"`
		Label   string `json:"label"`
		Options struct {
			Cwd     string   `json:"cwd,omitempty"`
			Command []string `json:"command"`
		} `json:"options"`
	} `json:"block"`
}

// showSubagent gives a subagent its own floating pane in its tab,
// minimized: Rex lines up minimized panes itself, and you open the ones you
// want to watch.
func (s *subagentWatch) show(sid, wid, log, shown string) bool {
	var b layerBlock
	b.Block.Flavor = "com.superlogical.terminal.shell"
	b.Block.Label = "◇ " + subagentTitle(log)
	// The pane runs in Rex's environment, so it gets the agent folders this
	// process reads; otherwise it would look in the defaults.
	b.Block.Options.Command = []string{"env", "CLAUDE_CONFIG_DIR=" + claudeDir, "FX_HOME=" + s.fxHome, self, "subagent-view", log, shown}
	windows, _ := rex.Windows(sid)
	if _, ok := rex.FindWindow(windows, wid); !ok {
		return false
	}
	out, ok := rex.OutputShowingErrors("api", "call", "-s", sid, "session.new_layer", rex.Compact(struct {
		WindowID string     `json:"window_id"`
		Bounds   []float64  `json:"bounds"`
		Layout   layerBlock `json:"layout"`
	}{wid, []float64{0.5, 0.05, 0.48, 0.9}, b}))
	var v struct {
		LayerID string `json:"layer_id"`
	}
	if !ok || json.Unmarshal(out, &v) != nil {
		return false
	}
	layer := v.LayerID
	if layer == "" {
		layer = "null"
	}
	rex.QuietOut("api", "call", "-s", sid, "session.set_layer_state", rex.Compact(map[string]string{"layer_id": layer, "state": "minimized"}))
	return true
}

// once gives each running subagent without a pane one.
func (s *subagentWatch) once() {
	dir := stateDir + "/subagents"
	os.MkdirAll(dir, 0o755)
	files := allRecords()
	if len(files) == 0 {
		return
	}
	s.claude.RefreshLive()
	s.newsRead = map[string]bool{}
	fxLogs := fx.Recent(s.fxHome)
	live := map[string]bool{}
	for _, f := range files {
		r := record(f)
		if r.Str("status") != "active" || r.Str("window_id") == "" {
			continue
		}
		sid, wid, path := r.Str("session_id"), r.Str("window_id"), r.Str("path")
		live[strings.TrimPrefix(wid, "window:")] = true
		for _, log := range s.running(path, wid, fxLogs) {
			shown := shownFile(wid, log)
			os.MkdirAll(filepath.Dir(shown), 0o755)
			if s.show(sid, wid, log, shown) {
				touch(shown)
			}
		}
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if !live[e.Name()] && !strings.HasPrefix(e.Name(), ".") {
			os.RemoveAll(dir + "/" + e.Name())
		}
	}
}

// Subagents keeps subagent panes up to date, every 2 seconds. One instance.
// With --once it makes one pass.
func Subagents(args []string) error {
	s := newSubagentWatch()
	if len(args) > 0 && args[0] == "--once" {
		s.once()
		return nil
	}
	if _, ok := onlyOne("subagents"); !ok {
		return nil
	}
	os.WriteFile(stateDir+"/subagents.pid", []byte(fmt.Sprint(os.Getpid())+"\n"), 0o644)
	for {
		s.once()
		time.Sleep(seconds("TINYARMS_SUBAGENT_SECONDS", 2))
	}
}

// stopSubagents stops the subagents process, if the pid file names it.
func stopSubagents() {
	f := stateDir + "/subagents.pid"
	if !exists(f) {
		return
	}
	pid := readTrim(f)
	out, ok := run.Output("ps", "-o", "command=", "-p", pid)
	if n, err := strconv.Atoi(pid); err == nil && ok && strings.HasSuffix(run.Trim(out), "tinyarms subagents") {
		syscall.Kill(n, syscall.SIGTERM)
	}
}
