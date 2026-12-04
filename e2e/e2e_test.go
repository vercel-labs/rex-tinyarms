// Package e2e runs tinyarms's end-to-end suite: it drives the interactive
// prompts in real Rex terminals, typing answers and reading the screen like a
// person would, against throwaway repos with a local "origin". Each script in
// testdata/ is one numbered section of the suite (or several that share
// state), and runs in its own temp folder.
//
//	go test ./e2e/...                         # the binary in dist/tinyarms
//	TINYARMS_BIN=/path/to/tinyarms go test ./e2e/...
//	go test ./e2e/... -run 'TestE2E/22_revive' -v
//
// Scripts run one after another: they share the real Rex app, which allows
// 64 sessions, and some read every session Rex has.
package e2e

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/rogpeppe/go-internal/testscript"
)

// suiteParent holds one folder per run (run.XXXX). Everything a run creates
// lives under its folder, so leftovers of an interrupted run can be told
// apart from anything else on the machine.
const suiteParent = "/tmp/tinyarms-e2e-go"

var (
	binary  string // the tinyarms under test
	runRoot string // this run's folder in suiteParent

	tally struct {
		sync.Mutex
		pass, fail int
	}

	liveMu sync.Mutex
	live   = map[*world]bool{} // scripts running now, for cleanup on a signal
)

func TestMain(m *testing.M) {
	flag.Parse()
	os.Exit(run(m))
}

func run(m *testing.M) int {
	binary = os.Getenv("TINYARMS_BIN")
	if binary == "" {
		binary = "../dist/tinyarms"
	}
	abs, err := filepath.Abs(binary)
	if err == nil {
		binary = abs
	}
	if st, err := os.Stat(binary); err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
		fmt.Fprintf(os.Stderr, "e2e: %s isn't an executable tinyarms (set TINYARMS_BIN)\n", binary)
		return 1
	}
	if err := os.MkdirAll(suiteParent, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	parent, err := filepath.EvalSymlinks(suiteParent) // resolved, as tinyarms sees repo paths
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	sweepLeftovers(parent)
	runRoot, err = os.MkdirTemp(parent, "run.")
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	// Held for the whole run: a later run's sweep leaves a folder alone while
	// its lock is held.
	lock, err := os.Create(filepath.Join(runRoot, ".lock"))
	if err == nil {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		s := <-signals
		fmt.Fprintf(os.Stderr, "\ne2e: %v, cleaning up\n", s)
		cleanupAll()
		os.Exit(1)
	}()

	start := time.Now()
	code := m.Run()
	cleanupAll()
	tally.Lock()
	fmt.Printf("\ntinyarms e2e: %d passed, %d failed (%s, %s)\n", tally.pass, tally.fail, time.Since(start).Round(time.Second), binary)
	tally.Unlock()
	return code
}

func cleanupAll() {
	liveMu.Lock()
	ws := make([]*world, 0, len(live))
	for w := range live {
		ws = append(ws, w)
	}
	liveMu.Unlock()
	for _, w := range ws {
		w.cleanup()
	}
	sweepRun(runRoot)
}

func TestE2E(t *testing.T) {
	p := testscript.Params{
		Dir:                "testdata",
		WorkdirRoot:        runRoot,
		ContinueOnError:    true, // like e2e.zsh, a failed check doesn't stop the rest
		RequireUniqueNames: true,
		Setup:              setup,
		Cmds:               scriptCommands(),
	}
	if d, ok := t.Deadline(); ok {
		p.Deadline = d
	}
	testscript.RunT(serial{t}, p)
}

// serial runs the scripts one at a time: testscript would run them in
// parallel, but they share one Rex app.
type serial struct{ *testing.T }

func (serial) Parallel()     {}
func (serial) Verbose() bool { return testing.Verbose() }
func (s serial) Run(name string, f func(testscript.T)) {
	s.T.Run(name, func(t *testing.T) { f(serial{t}) })
}

// world is one script's state: its temp folder and what it started.
type world struct {
	T      string // the script's folder, resolved
	KP     string // repo key prefix: $T/src/alpha has the key ${KP}alpha
	uiEnv  []string
	S, B   string   // the popup the screen commands talk to
	tests  []string // TEST_SESSIONS of e2e.zsh: killed by kill-test-sessions
	made   []string // every session this script created
	bgs    map[string]*bgProc
	out    string // stdout of the last ta
	comb   string // stdout and stderr of the last ta, interleaved
	code   int    // exit status of the last ta
	tsName string

	cleanOnce sync.Once
}

type worldKey struct{}

func worldOf(ts *testscript.TestScript) *world { return ts.Value(worldKey{}).(*world) }

func setup(env *testscript.Env) error {
	t := env.WorkDir
	tk := strings.ReplaceAll(strings.TrimPrefix(t, "/"), "/", "-")
	w := &world{T: t, KP: tk + "-src-", bgs: map[string]*bgProc{}, tsName: filepath.Base(t)}
	// The settings every tinyarms in the suite gets (ENV in e2e.zsh). Popups
	// get only these; Rex starts them with its own environment.
	w.uiEnv = []string{
		"TINYARMS_HOME=" + t + "/ws",
		"TINYARMS_AGENTS_FILE=" + t + "/agents.conf",
		"TINYARMS_CONFIRM_SECONDS=1",
		"TINYARMS_ONLY_SESSIONS=tinyarms-test-snap",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=commit.gpgsign", "GIT_CONFIG_VALUE_0=false",
	}
	for _, kv := range w.uiEnv {
		k, v, _ := strings.Cut(kv, "=")
		env.Setenv(k, v)
	}
	// Git and Rex need the real home; testscript sets a fake one.
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	env.Setenv("HOME", home)
	env.Setenv("T", t)
	env.Setenv("TK", tk)
	env.Setenv("KP", w.KP)
	env.Setenv("W", binary)
	env.Values[worldKey{}] = w
	liveMu.Lock()
	live[w] = true
	liveMu.Unlock()
	env.Defer(func() {
		w.cleanup()
		liveMu.Lock()
		delete(live, w)
		liveMu.Unlock()
	})
	return nil
}

// passKeys are the settings a script may set with `env` that reach the
// programs it runs (exported variables in e2e.zsh).
var passKeys = []string{
	"TINYARMS_HOME", "TINYARMS_AGENTS_FILE", "TINYARMS_CONFIRM_SECONDS", "TINYARMS_ONLY_SESSIONS",
	"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0",
	"TINYARMS_GH", "TINYARMS_REX", "TINYARMS_GIT", "TINYARMS_REFRESH_SECONDS", "TINYARMS_SUBAGENTS",
	"TINYARMS_SUBAGENT_SECONDS", "TINYARMS_PROMPT_SESSION", "TINYARMS_STALE_DAYS",
	"CLAUDE_CONFIG_DIR", "FX_HOME", "WS_CWD", "WS_WINDOW", "WS_RESULT", "HOME", "PATH",
}

// procEnv is the environment for programs a script runs: this process's,
// without any tinyarms settings of the person running the suite, plus the
// script's own.
func procEnv(ts *testscript.TestScript) []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "TINYARMS_") || strings.HasPrefix(k, "WS_") || strings.HasPrefix(k, "GIT_CONFIG_") ||
			k == "CLAUDE_CONFIG_DIR" || k == "FX_HOME" || k == "HOME" || k == "PATH" {
			continue
		}
		out = append(out, kv)
	}
	for _, k := range passKeys {
		if v := ts.Getenv(k); v != "" {
			out = append(out, k+"="+v)
		}
	}
	return out
}

// withEnv applies leading K=V (set; K= sets it empty) and -u K (unset)
// arguments to env, and returns the rest of args.
func withEnv(env, args []string) ([]string, []string) {
	env = append([]string(nil), env...)
	for len(args) > 0 {
		if args[0] == "-u" && len(args) > 1 {
			env = unset(env, args[1])
			args = args[2:]
			continue
		}
		k, v, ok := strings.Cut(args[0], "=")
		if !ok || !isEnvName(k) {
			break
		}
		env = append(unset(env, k), k+"="+v)
		args = args[1:]
	}
	return env, args
}

func unset(env []string, k string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, k+"=") {
			out = append(out, kv)
		}
	}
	return out
}

func isEnvName(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		if c == '_' || (c >= 'A' && c <= 'Z') || (i > 0 && c >= '0' && c <= '9') {
			continue
		}
		return false
	}
	return true
}

// ---------- results ----------

// outcome is what a command found. ok says whether it holds; why says what
// was seen, for the log. broken marks a harness problem (bad usage, Rex not
// answering when creating a session): it fails the script even where e2e.zsh
// would have gone on.
type outcome struct {
	ok     bool
	broken bool
	why    string
}

func yes(format string, a ...any) outcome { return outcome{ok: true, why: fmt.Sprintf(format, a...)} }
func no(format string, a ...any) outcome  { return outcome{why: fmt.Sprintf(format, a...)} }
func broke(format string, a ...any) outcome {
	return outcome{broken: true, why: fmt.Sprintf(format, a...)}
}
func is(ok bool, format string, a ...any) outcome {
	return outcome{ok: ok, why: fmt.Sprintf(format, a...)}
}

// command is a script command. Outside `check`, a soft command that doesn't
// hold is logged and the script goes on, as e2e.zsh goes on after a wait
// that timed out; any other command that doesn't hold fails the script.
type command struct {
	run  func(w *world, ts *testscript.TestScript, args []string) outcome
	soft bool
}

func scriptCommands() map[string]func(*testscript.TestScript, bool, []string) {
	cmds := map[string]func(*testscript.TestScript, bool, []string){"check": cmdCheck}
	for name, c := range registry {
		cmds[name] = func(ts *testscript.TestScript, neg bool, args []string) {
			o := c.run(worldOf(ts), ts, args)
			if neg && !o.broken {
				o.ok = !o.ok
			}
			switch {
			case o.broken:
				ts.Fatalf("%s: %s", name, o.why)
			case o.ok:
			case c.soft:
				ts.Logf("(%s didn't hold: %s; going on, as e2e.zsh does)", name, o.why)
			default:
				ts.Fatalf("%s: %s", name, o.why)
			}
		}
	}
	return cmds
}

// check NAME [!] CMD ARGS... [&& [!] CMD ARGS...]
//
// One check of e2e.zsh: holds if every condition holds, tried in order and
// stopping at the first that doesn't. A failed check is reported by name and
// the script goes on.
func cmdCheck(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 2 {
		ts.Fatalf("usage: check NAME [!] CMD ARGS... [&& [!] CMD ARGS...]")
	}
	name, rest := args[0], args[1:]
	w := worldOf(ts)
	for len(rest) > 0 {
		cond := rest
		next := []string(nil)
		for i, a := range rest {
			if a == "&&" {
				cond, next = rest[:i], rest[i+1:]
				break
			}
		}
		rest = next
		negated := len(cond) > 0 && cond[0] == "!"
		if negated {
			cond = cond[1:]
		}
		if len(cond) == 0 {
			ts.Fatalf("check %q: empty condition", name)
		}
		c, found := registry[cond[0]]
		if !found {
			ts.Fatalf("check %q: unknown command %q", name, cond[0])
		}
		o := c.run(w, ts, cond[1:])
		if negated && !o.broken {
			o.ok = !o.ok
			if !o.ok {
				o.why = "it held, and shouldn't: " + o.why
			}
		}
		if !o.ok {
			tally.Lock()
			tally.fail++
			tally.Unlock()
			ts.Fatalf("FAIL  %s\n    %s: %s", name, strings.Join(cond, " "), o.why)
		}
	}
	tally.Lock()
	tally.pass++
	tally.Unlock()
	ts.Logf("ok    %s", name)
}
