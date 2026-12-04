package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// cleanup removes everything a script left behind: the processes it started
// (and the ones tinyarms started for it, which name its folder in their
// arguments, environment or working directory), every Rex session it or
// tinyarms created, and its folder. It runs when the script ends, however it
// ends, and on an interrupt.
func (w *world) cleanup() {
	w.cleanOnce.Do(func() {
		for _, b := range w.bgs {
			b.signal(syscall.SIGKILL)
		}
		killProcsUnder(w.T) // first, so no event follower acts on the closes below
		for _, s := range sessionsOf(w.T, w.made) {
			_ = exec.Command("rex", "kill", s).Run()
		}
		killProcsUnder(w.T)
		removeAll(w.T)
	})
}

// sweepRun cleans up a whole run's folder: this run's at the end, or one
// left by an earlier run that was interrupted.
func sweepRun(dir string) {
	var made []string
	if b, err := os.ReadFile(filepath.Join(dir, "sessions.log")); err == nil {
		made = strings.Fields(string(b))
	}
	killProcsUnder(dir)
	scripts, _ := filepath.Glob(filepath.Join(dir, "script-*"))
	for _, s := range scripts {
		for _, id := range sessionsOf(s, nil) {
			_ = exec.Command("rex", "kill", id).Run()
		}
	}
	for _, id := range made {
		_ = exec.Command("rex", "kill", id).Run()
	}
	killProcsUnder(dir)
	removeAll(dir)
}

// sweepLeftovers removes what earlier, interrupted runs left: their folders,
// the processes naming them, the sessions they recorded, and, unless another
// run is going on right now, Rex sessions labeled tinyarms-test-*.
func sweepLeftovers(parent string) {
	entries, _ := os.ReadDir(parent)
	liveRuns := map[string]bool{}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "run.") {
			continue
		}
		dir := filepath.Join(parent, e.Name())
		if f, err := os.Open(filepath.Join(dir, ".lock")); err == nil {
			held := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil
			if held {
				f.Close()
				liveRuns[dir] = true
				continue
			}
			sweepRun(dir)
			f.Close()
			continue
		}
		sweepRun(dir)
	}
	// Processes of runs whose folder is already gone.
	runDir := regexp.MustCompile(regexp.QuoteMeta(parent) + `/run\.[A-Za-z0-9]+`)
	var stale []int
	for _, p := range processes() {
		for _, d := range runDir.FindAllString(p.text, -1) {
			if !liveRuns[d] {
				stale = append(stale, p.pid)
				break
			}
		}
	}
	for pid, cwd := range cwds() {
		if d := runDir.FindString(cwd); d != "" && strings.HasPrefix(cwd, d) && !liveRuns[d] {
			stale = append(stale, pid)
		}
	}
	killAll(stale)
	if len(liveRuns) > 0 {
		return
	}
	for _, s := range rexSessions() {
		if strings.HasPrefix(s.Label, "tinyarms-test-") {
			_ = exec.Command("rex", "kill", s.ID).Run()
		}
	}
}

// sessionsOf lists the Rex sessions recorded under a script folder: the ones
// the script made, and the repo sessions tinyarms recorded.
func sessionsOf(dir string, made []string) []string {
	ids := append([]string(nil), made...)
	state := filepath.Join(dir, "ws", ".tinyarms")
	recs, _ := filepath.Glob(filepath.Join(state, "*--*.json"))
	for _, f := range recs {
		var r struct {
			SessionID *string `json:"session_id"`
		}
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &r) == nil && r.SessionID != nil && *r.SessionID != "" {
			ids = append(ids, *r.SessionID)
		}
	}
	files, _ := filepath.Glob(filepath.Join(state, "sessions", "*"))
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil {
			ids = append(ids, strings.Fields(string(b))...)
		}
	}
	return ids
}

type proc struct {
	pid  int
	text string // arguments, then environment
}

// processes lists every process with its arguments and environment (macOS
// ps shows the environment of the user's own processes).
func processes() []proc {
	out, err := exec.Command("ps", "-axww", "-E", "-o", "pid=,command=").Output()
	if err != nil {
		return nil
	}
	return parsePS(string(out))
}

// commands lists every process with its arguments only.
func commands() []proc {
	out, err := exec.Command("ps", "-axww", "-o", "pid=,command=").Output()
	if err != nil {
		return nil
	}
	return parsePS(string(out))
}

func parsePS(out string) []proc {
	var ps []proc
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		pidText, rest, _ := strings.Cut(line, " ")
		pid, err := strconv.Atoi(pidText)
		if err != nil || pid == os.Getpid() || pid == os.Getppid() {
			continue
		}
		ps = append(ps, proc{pid, rest})
	}
	return ps
}

// cwds maps every process to its working directory.
func cwds() map[int]string {
	out, _ := exec.Command("lsof", "-a", "-d", "cwd", "-Fpn").Output()
	m := map[int]string{}
	pid := 0
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n") && pid != 0 && pid != os.Getpid():
			m[pid] = line[1:]
		}
	}
	return m
}

func cwdOf(pid int) string {
	out, _ := exec.Command("lsof", "-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn").Output()
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "n") {
			return line[1:]
		}
	}
	return ""
}

// under reports whether a process names dir, or works in it.
func mentions(text, dir string) bool {
	return regexp.MustCompile(regexp.QuoteMeta(dir) + `(/|\s|$)`).MatchString(text)
}

func inside(path, dir string) bool { return path == dir || strings.HasPrefix(path, dir+"/") }

// provablyOurs reports whether a process belongs to the script folder dir.
func provablyOurs(pid int, dir string) bool {
	for _, p := range processes() {
		if p.pid == pid {
			return mentions(p.text, dir) || inside(cwdOf(pid), dir)
		}
	}
	return false
}

func killProcsUnder(dir string) {
	var pids []int
	for _, p := range processes() {
		if mentions(p.text, dir) {
			pids = append(pids, p.pid)
		}
	}
	for pid, cwd := range cwds() {
		if inside(cwd, dir) {
			pids = append(pids, pid)
		}
	}
	killAll(pids)
}

// killAll stops processes: TERM, then KILL for any still there after 2s.
func killAll(pids []int) {
	if len(pids) == 0 {
		return
	}
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	for range 20 {
		left := 0
		for _, pid := range pids {
			if syscall.Kill(pid, 0) == nil {
				left++
			}
		}
		if left == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func removeAll(dir string) {
	for range 5 {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}
