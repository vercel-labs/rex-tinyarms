// Package run starts the external programs tinyarms drives (rex, git, gh,
// fzf, lsof, ps, pgrep) with the stdio each call site needs.
package run

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// Output runs a program and returns its stdout. Its stderr is discarded,
// like `2>/dev/null`. ok is false if it couldn't start or exited non-zero.
func Output(name string, args ...string) (out []byte, ok bool) {
	return output(nil, "", name, args...)
}

// OutputShowingErrors is Output with stderr going to ours.
func OutputShowingErrors(name string, args ...string) ([]byte, bool) {
	return output(os.Stderr, "", name, args...)
}

// OutputIn is Output run in dir.
func OutputIn(dir, name string, args ...string) ([]byte, bool) {
	return output(nil, dir, name, args...)
}

func output(stderr io.Writer, dir, name string, args ...string) ([]byte, bool) {
	cmd := exec.Command(name, args...)
	cmd.Stderr = stderr
	cmd.Dir = dir
	out, err := cmd.Output()
	return out, err == nil
}

// Quiet runs a program with its output discarded, like `>/dev/null 2>&1`.
func Quiet(name string, args ...string) bool {
	return exec.Command(name, args...).Run() == nil
}

// QuietOut runs a program with stdout discarded and stderr shown, like `>/dev/null`.
func QuietOut(name string, args ...string) bool {
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	return cmd.Run() == nil
}

// Shown runs a program on our stdout and stderr.
func Shown(name string, args ...string) bool {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run() == nil
}

// ShownNoErr runs a program on our stdout with stderr discarded, like `2>/dev/null`.
func ShownNoErr(name string, args ...string) bool {
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	return cmd.Run() == nil
}

// Combined runs a program and returns stdout and stderr together, like `2>&1`.
func Combined(name string, args ...string) (string, bool) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return string(out), err == nil
}

// WithInput runs a program reading input, showing its stderr, and returns
// its stdout whatever its exit status (fzf exits non-zero for "no match").
func WithInput(input string, name string, args ...string) string {
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(input)
	cmd.Stderr = os.Stderr
	var out bytes.Buffer
	cmd.Stdout = &out
	_ = cmd.Run()
	return out.String()
}

// Trim drops trailing newlines, as $(...) does.
func Trim(b []byte) string { return strings.TrimRight(string(b), "\n") }

// Lines splits output into non-empty lines, as ${(f)"$(...)"} does.
func Lines(b []byte) []string {
	var lines []string
	for _, l := range strings.Split(string(b), "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// Detach runs a command in its own session, with stdio on /dev/null, so
// closing the popup (which can kill the popup's whole process group)
// doesn't take it down.
func Detach(name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if cmd.Start() == nil {
		go cmd.Wait() // reap it, so a long-running caller collects no zombies
	}
}
