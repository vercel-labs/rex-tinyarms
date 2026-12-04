package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// standIn starts a process whose command line ends in words and returns its
// pid and a channel that closes when it exits. It waits on a pipe from this
// test, so it exits with the test.
func standIn(t *testing.T, words ...string) (int, <-chan struct{}) {
	t.Helper()
	cmd := exec.Command("/bin/sh", append([]string{"-c", "read x"}, words...)...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	t.Cleanup(func() { stdin.Close(); <-exited })
	return cmd.Process.Pid, exited
}

// install.sh stops the process in a pid file of the rex-ws or tinyarms state
// folder only when that pid runs the job the file is for.
func TestInstallStopsOnlyItsJobs(t *testing.T) {
	dir := t.TempDir()
	script, err := os.ReadFile("../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	otherPID, otherExited := standIn(t, "some", "other", "program")
	eventsPID, eventsExited := standIn(t, "rex-ws", "events")
	watchPID, watchExited := standIn(t, "tinyarms", "watch")
	files := map[string]string{
		// A copy of the repo, with stand-ins for tinyarms and rex.
		"repo/install.sh":        string(script),
		"repo/dist/tinyarms":     "#!/bin/sh\n",
		"stubs/rex":              "#!/bin/sh\n",
		"ws/.rex-ws/watch.pid":   fmt.Sprintln(otherPID),
		"ws/.rex-ws/events.pid":  fmt.Sprintln(eventsPID),
		"ws/.tinyarms/watch.pid": fmt.Sprintln(watchPID),
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.Command("/bin/zsh", filepath.Join(dir, "repo/install.sh"), "--no-reload")
	cmd.Env = []string{
		"HOME=" + filepath.Join(dir, "home"),
		"TINYARMS_HOME=" + filepath.Join(dir, "ws"),
		"TINYARMS_BIN_DIR=" + filepath.Join(dir, "bin"),
		"XDG_CONFIG_HOME=" + filepath.Join(dir, "config"),
		"PATH=" + filepath.Join(dir, "stubs") + ":/usr/bin:/bin:/usr/sbin",
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("install.sh: %v\n%s", err, out)
	}

	for name, exited := range map[string]<-chan struct{}{"rex-ws events": eventsExited, "tinyarms watch": watchExited} {
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			t.Errorf("install.sh left the %s process running", name)
		}
	}
	select {
	case <-otherExited:
		t.Error("install.sh stopped a process that isn't a rex-ws job")
	case <-time.After(500 * time.Millisecond):
	}
}
