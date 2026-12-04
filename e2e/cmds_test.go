package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rogpeppe/go-internal/testscript"
)

// registry holds every command a script can use, and `check` can test.
var registry map[string]command

func init() {
	registry = map[string]command{}
	maps.Copy(registry, generalCommands())
	maps.Copy(registry, gitCommands())
	maps.Copy(registry, tinyarmsCommands())
	maps.Copy(registry, processCommands())
	maps.Copy(registry, fixtureCommands())
	maps.Copy(registry, rexCommands())
}

// ---------- general ----------

func generalCommands() map[string]command {
	return map[string]command{
		"sleep": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: sleep SECONDS")
			}
			s, err := strconv.ParseFloat(a[0], 64)
			if err != nil {
				return broke("%v", err)
			}
			time.Sleep(time.Duration(s * float64(time.Second)))
			return yes("")
		}},
		// eq A B: like test "A" = "B".
		"eq": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: eq A B")
			}
			return is(a[0] == a[1], "%q vs %q", a[0], a[1])
		}},
		// wait-until TRIES SECONDS CMD ARGS...: try CMD up to TRIES times,
		// SECONDS apart, until it holds.
		"wait-until": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 3 {
				return broke("usage: wait-until TRIES SECONDS CMD ARGS...")
			}
			tries, err1 := strconv.Atoi(a[0])
			secs, err2 := strconv.ParseFloat(a[1], 64)
			c, found := registry[a[2]]
			if err1 != nil || err2 != nil || !found {
				return broke("usage: wait-until TRIES SECONDS CMD ARGS...")
			}
			var o outcome
			for range tries {
				if o = c.run(w, ts, a[3:]); o.ok || o.broken {
					return o
				}
				time.Sleep(time.Duration(secs * float64(time.Second)))
			}
			return o
		}},
		// wait-gone CMD ARGS...: CMD stops holding within 10 seconds.
		"wait-gone": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 1 {
				return broke("usage: wait-gone CMD ARGS...")
			}
			c, found := registry[a[0]]
			if !found {
				return broke("wait-gone: unknown command %q", a[0])
			}
			var o outcome
			for range 40 {
				if o = c.run(w, ts, a[1:]); !o.ok || o.broken {
					return outcome{ok: !o.broken, broken: o.broken, why: o.why}
				}
				time.Sleep(250 * time.Millisecond)
			}
			return no("still holds: %s", o.why)
		}},

		// Files. write and append put each argument on its own line.
		"write": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 1 {
				return broke("usage: write FILE LINE...")
			}
			return writeLines(ts.MkAbs(a[0]), os.O_TRUNC, a[1:])
		}},
		"append": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 1 {
				return broke("usage: append FILE LINE...")
			}
			return writeLines(ts.MkAbs(a[0]), os.O_APPEND, a[1:])
		}},
		// expand FILE...: put the script's folder in for @T@.
		"expand": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			return expandFiles(w, ts, a, 0o644)
		}},
		// stub FILE...: expand, and make it executable.
		"stub": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			return expandFiles(w, ts, a, 0o755)
		}},
		"isfile": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: isfile PATH")
			}
			st, err := os.Stat(ts.MkAbs(a[0]))
			return is(err == nil && st.Mode().IsRegular(), "%s: %v", a[0], describe(st, err))
		}},
		"isdir": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: isdir PATH")
			}
			st, err := os.Stat(ts.MkAbs(a[0]))
			return is(err == nil && st.IsDir(), "%s: %v", a[0], describe(st, err))
		}},
		// absent PATH: like test ! -e.
		"absent": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: absent PATH")
			}
			st, err := os.Stat(ts.MkAbs(a[0]))
			return is(err != nil, "%s: %v", a[0], describe(st, err))
		}},
		// nonempty FILE: like test -s.
		"nonempty": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: nonempty FILE")
			}
			st, err := os.Stat(ts.MkAbs(a[0]))
			return is(err == nil && st.Size() > 0, "%s: %v", a[0], describe(st, err))
		}},
		// file-eq FILE WANT: like test "$(cat FILE)" = WANT.
		"file-eq": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: file-eq FILE WANT")
			}
			got := readTrim(ts.MkAbs(a[0]))
			return is(got == a[1], "%s holds %q", a[0], got)
		}},
		// line-eq FILE N WANT: line N of FILE.
		"line-eq": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: line-eq FILE N WANT")
			}
			n, _ := strconv.Atoi(a[1])
			lines := strings.Split(readTrim(ts.MkAbs(a[0])), "\n")
			got := ""
			if n >= 1 && n <= len(lines) {
				got = lines[n-1]
			}
			return is(got == a[2], "line %d of %s is %q", n, a[0], got)
		}},
		// tail-eq FILE N WANTFILE: FILE from line N on, like
		// "$(tail -n +N FILE)", holds what WANTFILE holds.
		"tail-eq": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: tail-eq FILE N WANTFILE")
			}
			n, _ := strconv.Atoi(a[1])
			b, _ := os.ReadFile(ts.MkAbs(a[0]))
			lines := strings.SplitAfter(string(b), "\n")
			got := ""
			if n >= 1 && n <= len(lines) {
				got = strings.TrimRight(strings.Join(lines[n-1:], ""), "\n")
			}
			want := readTrim(ts.MkAbs(a[2]))
			return is(got == want, "%s from line %d is %q, not %q", a[0], n, got, want)
		}},
		// file-has FILE TEXT: a line of FILE contains TEXT (grep -F).
		"file-has": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: file-has FILE TEXT")
			}
			b, err := os.ReadFile(ts.MkAbs(a[0]))
			return is(err == nil && strings.Contains(string(b), a[1]), "%s:\n%s", a[0], indent(string(b)))
		}},
		// file-match FILE REGEXP: a line of FILE matches (grep -E).
		"file-match": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: file-match FILE REGEXP")
			}
			re, err := regexp.Compile("(?m)" + a[1])
			if err != nil {
				return broke("%v", err)
			}
			b, err := os.ReadFile(ts.MkAbs(a[0]))
			return is(err == nil && re.Match(b), "%s:\n%s", a[0], indent(string(b)))
		}},
		// every-line FILE TEXT: every line of FILE contains TEXT, like
		// ! grep -v -- TEXT FILE.
		"every-line": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: every-line FILE TEXT")
			}
			b, err := os.ReadFile(ts.MkAbs(a[0]))
			if err != nil {
				return no("%v", err)
			}
			for _, l := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
				if !strings.Contains(l, a[1]) {
					return no("this line lacks %q: %s", a[1], l)
				}
			}
			return yes("%s:\n%s", a[0], indent(string(b)))
		}},
		// count FILE TEXT N: N lines of FILE contain TEXT (grep -c).
		"count": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: count FILE TEXT N")
			}
			n, ok := countLines(ts.MkAbs(a[0]), a[1])
			return is(ok && strconv.Itoa(n) == a[2], "%d lines of %s contain %q", n, a[0], a[1])
		}},
		"count-atleast": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: count-atleast FILE TEXT N")
			}
			n, ok := countLines(ts.MkAbs(a[0]), a[1])
			want, _ := strconv.Atoi(a[2])
			return is(ok && n >= want, "%d lines of %s contain %q", n, a[0], a[1])
		}},
		// lines-atleast FILE N: like [[ $(wc -l < FILE) -ge N ]].
		"lines-atleast": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: lines-atleast FILE N")
			}
			b, err := os.ReadFile(ts.MkAbs(a[0]))
			n := bytes.Count(b, []byte("\n"))
			want, _ := strconv.Atoi(a[1])
			return is(err == nil && n >= want, "%s has %d lines", a[0], n)
		}},
		// mangle VAR PATH: PATH with every character but letters and digits
		// turned into -, as Claude Code names its project folders.
		"mangle": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: mangle VAR PATH")
			}
			ts.Setenv(a[0], regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(a[1], "-"))
			return yes("")
		}},
		// now VAR: the time now, as date -u +%FT%T.000Z prints it.
		"now": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: now VAR")
			}
			ts.Setenv(a[0], iso(time.Now()))
			return yes("")
		}},

		// JSON, through jq as in e2e.zsh.
		// jq-eq FILE FILTER WANT: like test "$(jq -r FILTER FILE)" = WANT.
		"jq-eq": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: jq-eq FILE FILTER WANT")
			}
			out, _ := runJQ(ts, "-r", a[1], ts.MkAbs(a[0]))
			got := strings.TrimRight(out, "\n")
			return is(got == a[2], "jq %s: %q", a[1], got)
		}},
		// jq-ok FILE FILTER: jq -e FILTER FILE succeeds.
		"jq-ok": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: jq-ok FILE FILTER")
			}
			out, err := runJQ(ts, "-e", a[1], ts.MkAbs(a[0]))
			return is(err == nil, "jq -e %s: %q %v", a[1], out, err)
		}},
		// jq-new FILE FILTER [JQ-ARGS...]: FILE becomes jq -n's output.
		"jq-new": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 2 {
				return broke("usage: jq-new FILE FILTER [JQ-ARGS...]")
			}
			out, err := runJQ(ts, append(append([]string{"-n"}, a[2:]...), a[1])...)
			if err != nil {
				return broke("%v", err)
			}
			return writeFile(ts.MkAbs(a[0]), out)
		}},
		// jq-edit FILE FILTER [JQ-ARGS...]: FILE goes through jq FILTER.
		"jq-edit": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 2 {
				return broke("usage: jq-edit FILE FILTER [JQ-ARGS...]")
			}
			out, err := runJQ(ts, append(append(a[2:len(a):len(a)], a[1]), ts.MkAbs(a[0]))...)
			if err != nil {
				return no("%v", err)
			}
			return writeFile(ts.MkAbs(a[0]), out)
		}},
	}
}

func describe(st os.FileInfo, err error) string {
	if err != nil {
		return "missing"
	}
	if st.IsDir() {
		return "a folder"
	}
	return fmt.Sprintf("a file of %d bytes", st.Size())
}

func readTrim(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimRight(string(b), "\n")
}

func countLines(path, text string) (int, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	n := 0
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, text) {
			n++
		}
	}
	return n, true
}

func writeFile(path, content string) outcome {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return broke("%v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return broke("%v", err)
	}
	return yes("")
}

// writeLines is print -l LINES > FILE (or >>): the folder must exist.
func writeLines(path string, mode int, lines []string) outcome {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|mode, 0o644)
	if err != nil {
		return broke("%v", err)
	}
	defer f.Close()
	for _, l := range lines {
		if _, err := f.WriteString(l + "\n"); err != nil {
			return broke("%v", err)
		}
	}
	return yes("")
}

func expandFiles(w *world, ts *testscript.TestScript, files []string, perm os.FileMode) outcome {
	for _, f := range files {
		p := ts.MkAbs(f)
		b, err := os.ReadFile(p)
		if err != nil {
			return broke("%v", err)
		}
		if err := os.WriteFile(p, bytes.ReplaceAll(b, []byte("@T@"), []byte(w.T)), perm); err != nil {
			return broke("%v", err)
		}
		if err := os.Chmod(p, perm); err != nil {
			return broke("%v", err)
		}
	}
	return yes("")
}

func runJQ(ts *testscript.TestScript, args ...string) (string, error) {
	cmd := exec.Command("jq", args...)
	cmd.Env = procEnv(ts)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return string(out), fmt.Errorf("jq %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
	return string(out), nil
}

func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05") + ".000Z" }

// ---------- git ----------

func gitCommands() map[string]command {
	return map[string]command{
		// mkrepo NAME...: a repo in $T/src/NAME with a bare local origin.
		"mkrepo": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			for _, n := range a {
				origin, src := w.T+"/origin-"+n+".git", w.T+"/src/"+n
				for _, g := range [][]string{
					{"init", "-q", "--bare", "-b", "main", origin},
					{"clone", "-q", origin, src},
					{"-C", src, "commit", "-q", "--allow-empty", "-m", "init"},
					{"-C", src, "push", "-q", "origin", "main"},
					{"-C", src, "remote", "set-head", "origin", "main"},
				} {
					if _, err := w.git(ts, nil, g...); err != nil {
						return broke("%v", err)
					}
				}
			}
			return yes("")
		}},
		// git [K=V...] ARGS...: plumbing; a failure fails the script.
		"git": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			env, args := withEnv(nil, a)
			out, err := w.git(ts, env, args...)
			fmt.Fprint(ts.Stdout(), out)
			return is(err == nil, "%v", err)
		}},
		// git-get VAR ARGS...: $VAR is git's output.
		"git-get": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 2 {
				return broke("usage: git-get VAR ARGS...")
			}
			out, err := w.git(ts, nil, a[1:]...)
			ts.Setenv(a[0], strings.TrimRight(out, "\n"))
			return is(err == nil, "%v", err)
		}},
		// git-eq WANT ARGS...: like test "$(git ARGS)" = WANT.
		"git-eq": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 2 {
				return broke("usage: git-eq WANT ARGS...")
			}
			out, err := w.git(ts, nil, a[1:]...)
			got := strings.TrimRight(out, "\n")
			return is(got == a[0], "git %s: %q (%v)", strings.Join(a[1:], " "), got, err)
		}},
		// git-ok ARGS...: git succeeds.
		"git-ok": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			out, err := w.git(ts, nil, a...)
			return is(err == nil, "git %s: %q (%v)", strings.Join(a, " "), out, err)
		}},
		// git-has TEXT ARGS...: like git ARGS | grep -q TEXT, with pipefail.
		"git-has": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 2 {
				return broke("usage: git-has TEXT ARGS...")
			}
			out, err := w.git(ts, nil, a[1:]...)
			return is(err == nil && strings.Contains(out, a[0]), "git %s: %q (%v)", strings.Join(a[1:], " "), out, err)
		}},
		// push-commit VAR REPO MSG: a new commit on origin/main, made from a
		// scratch clone; $VAR is its hash.
		"push-commit": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: push-commit VAR REPO MSG")
			}
			scratch := w.T + "/scratch-" + a[1]
			defer os.RemoveAll(scratch)
			if _, err := w.git(ts, nil, "clone", "-q", w.T+"/origin-"+a[1]+".git", scratch); err != nil {
				return broke("%v", err)
			}
			if o := writeLines(scratch+"/"+a[2]+".txt", os.O_TRUNC, []string{a[2]}); !o.ok {
				return o
			}
			for _, g := range [][]string{{"-C", scratch, "add", "-A"}, {"-C", scratch, "commit", "-q", "-m", a[2]}, {"-C", scratch, "push", "-q", "origin", "main"}} {
				if _, err := w.git(ts, nil, g...); err != nil {
					return broke("%v", err)
				}
			}
			out, err := w.git(ts, nil, "-C", scratch, "rev-parse", "HEAD")
			if err != nil {
				return broke("%v", err)
			}
			ts.Setenv(a[0], strings.TrimSpace(out))
			return yes("")
		}},
	}
}

func (w *world) git(ts *testscript.TestScript, extra []string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	env, _ := withEnv(procEnv(ts), extra)
	cmd.Env = env
	cmd.Dir = w.T
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return string(out), fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// ---------- tinyarms ----------

func tinyarmsCommands() map[string]command {
	return map[string]command{
		// ta [K=V | -u K]... ARGS...: run the tinyarms under test with extra
		// settings. Holds if it exits 0; e2e.zsh ignores that outside checks.
		// An argument <FILE stands for FILE's contents (for text with a
		// newline). Its output is what out-glob, stdout-has and stdout-match
		// read.
		"ta": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			code, o := w.runTinyarms(ts, a)
			if o.broken {
				return o
			}
			return is(code == 0, "exit %d; output:\n%s", code, indent(w.comb))
		}},
		// ta-exit CODE ARGS...: ta, holding if it exits CODE.
		"ta-exit": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 2 {
				return broke("usage: ta-exit CODE ARGS...")
			}
			code, o := w.runTinyarms(ts, a[1:])
			if o.broken {
				return o
			}
			return is(strconv.Itoa(code) == a[0], "exit %d; output:\n%s", code, indent(w.comb))
		}},
		// out-glob PATTERN: the last ta's output (stdout and stderr, as with
		// OUT=$(... 2>&1)) matches PATTERN, whose wildcard is *.
		"out-glob": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: out-glob PATTERN")
			}
			return is(glob(a[0], strings.TrimRight(w.comb, "\n")), "output:\n%s", indent(w.comb))
		}},
		// stdout-has TEXT: the last ta's standard output contains TEXT.
		"stdout-has": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: stdout-has TEXT")
			}
			return is(strings.Contains(w.out, a[0]), "stdout:\n%s", indent(w.out))
		}},
		// stdout-match REGEXP: a line of the last ta's standard output matches.
		"stdout-match": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: stdout-match REGEXP")
			}
			re, err := regexp.Compile("(?m)" + a[0])
			if err != nil {
				return broke("%v", err)
			}
			return is(re.MatchString(w.out), "stdout:\n%s", indent(w.out))
		}},
		// get VAR RECORD FIELD: $VAR is the workspace record's field (st in
		// e2e.zsh; empty for a missing record or a null field).
		"get": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: get VAR RECORD FIELD")
			}
			ts.Setenv(a[0], w.st(a[1], a[2]))
			return yes("")
		}},
		// field RECORD FIELD WANT: the record's field is WANT.
		"field": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: field RECORD FIELD WANT")
			}
			got := w.st(a[0], a[1])
			return is(got == a[2], "%s of %s is %q", a[1], a[0], got)
		}},
		// field-has RECORD FIELD TEXT: the record's field contains TEXT.
		"field-has": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: field-has RECORD FIELD TEXT")
			}
			got := w.st(a[0], a[1])
			return is(strings.Contains(got, a[2]), "%s of %s is %q", a[1], a[0], got)
		}},
		// wait-status RECORD STATUS: the record's status within 10 seconds.
		"wait-status": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 {
				return broke("usage: wait-status RECORD STATUS")
			}
			got := ""
			for range 40 {
				if got = w.st(a[0], "status"); got == a[1] {
					return yes("")
				}
				time.Sleep(250 * time.Millisecond)
			}
			return no("status of %s is %q", a[0], got)
		}},
		// spare-ok REPO: the repo's ready checkout is in place.
		"spare-ok": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: spare-ok REPO")
			}
			return w.spareOK(a[0])
		}},
		// wait-spare REPO: in place within 30 seconds.
		"wait-spare": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: wait-spare REPO")
			}
			var o outcome
			for range 120 {
				if o = w.spareOK(a[0]); o.ok {
					return o
				}
				time.Sleep(250 * time.Millisecond)
			}
			return o
		}},
		// agent-args WANT: the stand-in agent's arguments, once it starts
		// (within 10 seconds).
		"agent-args": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: agent-args WANT")
			}
			got := "(agent never started)"
			for range 40 {
				if b, err := os.ReadFile(w.T + "/agent-args"); err == nil {
					got = strings.TrimRight(string(b), "\n")
					break
				}
				time.Sleep(250 * time.Millisecond)
			}
			return is(got == a[0], "the agent got %q", got)
		}},
		// archive-all: archive every active workspace by name, as e2e.zsh
		// does at the end.
		"archive-all": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			files, _ := filepath.Glob(w.T + "/ws/.tinyarms/*.json")
			for _, f := range files {
				var r struct {
					Name, Status string
				}
				if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &r) == nil && r.Status == "active" {
					w.runTinyarms(ts, []string{"archive", r.Name, "--yes"})
				}
			}
			return yes("")
		}},
	}
}

// runTinyarms runs the binary under test and keeps its output.
func (w *world) runTinyarms(ts *testscript.TestScript, a []string) (int, outcome) {
	env, args := withEnv(procEnv(ts), a)
	for i, arg := range args {
		if strings.HasPrefix(arg, "<") {
			b, err := os.ReadFile(ts.MkAbs(arg[1:]))
			if err != nil {
				return 0, broke("%v", err)
			}
			args[i] = strings.TrimRight(string(b), "\n")
		}
	}
	cmd := exec.Command(binary, args...)
	cmd.Env = env
	cmd.Dir = w.T
	var stdout, stderr bytes.Buffer
	comb := &lockedBuffer{}
	cmd.Stdout = &teeWriter{&stdout, comb}
	cmd.Stderr = &teeWriter{&stderr, comb}
	err := cmd.Run()
	w.out, w.comb, w.code = stdout.String(), comb.String(), 0
	if err != nil {
		ee, isExit := err.(*exec.ExitError)
		if !isExit {
			return 0, broke("%v", err)
		}
		w.code = ee.ExitCode()
	}
	fmt.Fprint(ts.Stdout(), stdout.String())
	fmt.Fprint(ts.Stderr(), stderr.String())
	return w.code, yes("")
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type teeWriter struct {
	own  *bytes.Buffer
	comb *lockedBuffer
}

func (t *teeWriter) Write(p []byte) (int, error) {
	t.own.Write(p)
	return t.comb.Write(p)
}

// st is a workspace record's field, as jq -r ".FIELD // empty" prints it.
func (w *world) st(record, field string) string {
	b, err := os.ReadFile(w.T + "/ws/.tinyarms/" + record + ".json")
	if err != nil {
		return ""
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var m map[string]any
	if d.Decode(&m) != nil {
		return ""
	}
	switch v := m[field].(type) {
	case nil:
		return ""
	case bool:
		if !v {
			return ""
		}
		return "true"
	case string:
		return v
	case json.Number:
		return v.String()
	default:
		out, _ := json.Marshal(v)
		return string(out)
	}
}

func (w *world) spareOK(repo string) outcome {
	p := w.T + "/ws/.spares/" + w.KP + repo + "/.git"
	st, err := os.Stat(p)
	return is(err == nil && st.Mode().IsRegular(), "%s: %s", p, describe(st, err))
}

// ---------- processes ----------

type bgProc struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func (b *bgProc) signal(s syscall.Signal) {
	select {
	case <-b.done:
	default:
		_ = b.cmd.Process.Signal(s)
	}
}

func processCommands() map[string]command {
	return map[string]command{
		// bg NAME [-C DIR] [K=V...] PROG ARGS...: start a process in the
		// background (output discarded), as PROG ... & does.
		"bg": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 2 {
				return broke("usage: bg NAME [-C DIR] [K=V...] PROG ARGS...")
			}
			name, rest := a[0], a[1:]
			dir := w.T
			if len(rest) >= 2 && rest[0] == "-C" {
				dir, rest = ts.MkAbs(rest[1]), rest[2:]
			}
			env, args := withEnv(procEnv(ts), rest)
			if len(args) == 0 {
				return broke("bg %s: no program", name)
			}
			cmd := exec.Command(args[0], args[1:]...)
			cmd.Env, cmd.Dir = env, dir
			if err := cmd.Start(); err != nil {
				return broke("bg %s: %v", name, err)
			}
			b := &bgProc{cmd: cmd, done: make(chan struct{})}
			go func() { cmd.Wait(); close(b.done) }()
			if old := w.bgs[name]; old != nil {
				old.signal(syscall.SIGKILL)
			}
			w.bgs[name] = b
			return yes("")
		}},
		// kill-bg NAME...: SIGTERM, as kill $PID does.
		"kill-bg": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			for _, n := range a {
				if b := w.bgs[n]; b != nil {
					b.signal(syscall.SIGTERM)
				}
			}
			return yes("")
		}},
		// pid VAR NAME: $VAR is the background process's pid.
		"pid": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 2 || w.bgs[a[1]] == nil {
				return broke("usage: pid VAR NAME (of a bg process)")
			}
			ts.Setenv(a[0], strconv.Itoa(w.bgs[a[1]].cmd.Process.Pid))
			return yes("")
		}},
		// alive PID: like kill -0 PID.
		"alive": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: alive PID")
			}
			pid, err := strconv.Atoi(a[0])
			alive := err == nil && pid > 0 && syscall.Kill(pid, 0) == nil
			return is(alive, "process %s alive: %v", a[0], alive)
		}},
		// pkill-here REGEXP: pkill -f REGEXP, but only processes that name
		// this script's folder or work in it, never anything else.
		"pkill-here": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: pkill-here REGEXP")
			}
			re, err := regexp.Compile(a[0])
			if err != nil {
				return broke("%v", err)
			}
			n := 0
			for _, p := range commands() {
				if re.MatchString(p.text) && provablyOurs(p.pid, w.T) {
					_ = syscall.Kill(p.pid, syscall.SIGTERM)
					n++
				}
			}
			return is(n > 0, "%d processes", n)
		}},
		// kill-pidfile FILE: kill the pid FILE names, if it's this script's.
		"kill-pidfile": {soft: true, run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: kill-pidfile FILE")
			}
			pid, err := strconv.Atoi(readTrim(ts.MkAbs(a[0])))
			if err != nil || !provablyOurs(pid, w.T) {
				return no("no process of this script in %s", a[0])
			}
			return is(syscall.Kill(pid, syscall.SIGTERM) == nil, "killed %d", pid)
		}},
		// no-real-agent-files: every agents file of the script starts
		// stand-ins only. One that names the real claude, codex, pi or fx
		// would call a model and cost tokens.
		"no-real-agent-files": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			files, _ := filepath.Glob(w.T + "/agents*.conf")
			real := regexp.MustCompile(`^(claude|codex|pi|fx)$`)
			for _, f := range files {
				fh, err := os.Open(f)
				if err != nil {
					return broke("%v", err)
				}
				sc := bufio.NewScanner(fh)
				for sc.Scan() {
					line := sc.Text()
					fields := strings.Split(line, "|")
					if strings.HasPrefix(line, "#") || len(fields) < 2 {
						continue
					}
					if real.MatchString(strings.ReplaceAll(fields[1], " ", "")) {
						fh.Close()
						return no("%s starts a real agent: %s", f, line)
					}
				}
				fh.Close()
			}
			return yes("%d agents files", len(files))
		}},
		// no-real-agents: no real claude, codex, pi or fx works in the
		// script's folder.
		"no-real-agents": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			var found []string
			for _, name := range []string{"claude", "codex", "pi", "fx"} {
				out, _ := exec.Command("pgrep", "-x", name).Output()
				for _, f := range strings.Fields(string(out)) {
					pid, _ := strconv.Atoi(f)
					if c := cwdOf(pid); strings.HasPrefix(c, w.T+"/") {
						found = append(found, fmt.Sprintf("%s (%d) in %s", name, pid, c))
					}
				}
			}
			return is(len(found) == 0, "%v", found)
		}},
	}
}

// ---------- subagent fixtures ----------
//
// Shaped like the real files: Claude Code's subagent transcripts and its
// session's news, and fx 0.0.18's session logs. $SUBS is the subagents
// folder of the Claude session; its transcript is $SUBS/../<session>.jsonl.

func fixtureCommands() map[string]command {
	return map[string]command{
		// subagent ID DESCRIPTION [SHAPE]: a subagent's meta and transcript,
		// last written two minutes ago.
		"subagent": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 2 || len(a) > 3 {
				return broke("usage: subagent ID DESCRIPTION [SHAPE]")
			}
			shape := "background"
			if len(a) == 3 {
				shape = a[2]
			}
			subs := ts.Getenv("SUBS")
			meta := `{"agentType":"general-purpose","description":"` + a[1] + `","requestShape":"` + shape + `"}`
			if o := writeLines(subs+"/agent-"+a[0]+".meta.json", os.O_TRUNC, []string{meta}); !o.ok {
				return o
			}
			tr := subs + "/agent-" + a[0] + ".jsonl"
			if o := writeLines(tr, os.O_TRUNC, []string{
				`{"type":"user","message":{"role":"user","content":"Review the change"}}`,
				`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"git diff","description":"Show the diff"}}]}}`,
				`{"type":"user","message":{"role":"user","content":"<task-notification>\n<task-id>bg1</task-id>\n<status>completed</status>\n</task-notification>"}}`,
			}); !o.ok {
				return o
			}
			then := time.Unix(time.Now().Unix()-120, 0)
			if err := os.Chtimes(tr, then, then); err != nil {
				return broke("%v", err)
			}
			return yes("")
		}},
		// notify ID SUMMARY [attachment|queue]: the parent's news, as Claude
		// writes it: the same "completed" whether the subagent finished or is
		// only waiting on its own background work.
		"notify": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 2 || len(a) > 3 {
				return broke("usage: notify ID SUMMARY [attachment|queue]")
			}
			kind := "attachment"
			if len(a) == 3 {
				kind = a[2]
			}
			return notify(ts, a[0], a[1], kind)
		}},
		// finish ID [KIND]: news that it finished.
		"finish": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) < 1 || len(a) > 2 {
				return broke("usage: finish ID [KIND]")
			}
			kind := "attachment"
			if len(a) == 2 && a[1] != "" {
				kind = a[1]
			}
			return notify(ts, a[0], "finished", kind)
		}},
		// pause ID: news that it waits on its own background work.
		"pause": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 1 {
				return broke("usage: pause ID")
			}
			return notify(ts, a[0], "is waiting on its own background work", "attachment")
		}},
		// fx-session ID WORKSPACE ROLE: an fx 0.0.18 session log, in a turn.
		"fx-session": {run: func(w *world, ts *testscript.TestScript, a []string) outcome {
			if len(a) != 3 {
				return broke("usage: fx-session ID WORKSPACE ROLE")
			}
			first, err := runJQ(ts, "-nc", "--arg", "d", a[1], "--arg", "r", a[2], `{kind: "session_created", workspace: $d, role: $r, parent: "fxp"}`)
			if err != nil {
				return broke("%v", err)
			}
			dir := w.T + "/fx/sessions/v2/" + a[0]
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return broke("%v", err)
			}
			return writeLines(dir+"/log.jsonl", os.O_TRUNC, []string{
				strings.TrimRight(first, "\n"),
				`{"kind":"set","key":"title","value":"Docs audit"}`,
				`{"kind":"turn_started","turn":1}`,
				`{"kind":"item","type":"user","data":{"text":"Audit the docs\nin detail"}}`,
				`{"kind":"item","type":"tool_running","data":{"tool_name":"read_file","arguments_json":"{\"path\":\"README.md\"}"}}`,
			})
		}},
	}
}

func notify(ts *testscript.TestScript, id, summary, kind string) outcome {
	p := `<task-notification><task-id>` + id + `</task-id><status>completed</status><summary>Agent "x" ` + summary + `</summary></task-notification>`
	var filter string
	switch kind {
	case "attachment":
		filter = `{type: "attachment", timestamp: $t, attachment: {type: "queued_command", prompt: $p}}`
	case "queue":
		filter = `{type: "queue-operation", operation: "enqueue", timestamp: $t, content: $p}`
	default:
		return broke("unknown news kind %q", kind)
	}
	line, err := runJQ(ts, "-nc", "--arg", "p", p, "--arg", "t", iso(time.Now()), filter)
	if err != nil {
		return broke("%v", err)
	}
	return writeLines(filepath.Dir(ts.Getenv("SUBS"))+".jsonl", os.O_APPEND, []string{strings.TrimRight(line, "\n")})
}
