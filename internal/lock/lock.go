// Package lock holds kernel locks (flock(2)) on files. The kernel drops a
// lock however its holder ends, so a lock never goes stale. On macOS these
// exclude the fcntl locks zsh's `zsystem flock` takes, so tinyarms processes
// written in either language keep each other out.
package lock

import (
	"os"
	"syscall"
	"time"
)

// A Lock is a held lock; Release lets it go.
type Lock struct{ f *os.File }

// Try takes the lock on path without waiting. ok is false if another
// process holds it. The file is made if it's missing.
func Try(path string) (l *Lock, ok bool, err error) {
	return Wait(path, 0)
}

// Wait takes the lock on path, waiting up to timeout for another holder to
// let go. ok is false if it's still held then.
func Wait(path string, timeout time.Duration) (*Lock, bool, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return nil, false, err
	}
	deadline := time.Now().Add(timeout)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return &Lock{f}, true, nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EINTR {
			f.Close()
			return nil, false, err
		}
		if !time.Now().Before(deadline) {
			f.Close()
			return nil, false, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Release lets the lock go.
func (l *Lock) Release() {
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	l.f.Close()
}

// KeepAcrossExec makes the lock outlive an exec of this process: the new
// program inherits a copy of the descriptor (dup clears close-on-exec), and
// with it the lock. A flock is shared by every process holding the
// descriptor, but the program events execs (rex do) starts its commands
// without it: checked with lsof on a command started by rex.exec.start, Rex
// 2026-12-03.
func (l *Lock) KeepAcrossExec() error {
	_, err := syscall.Dup(int(l.f.Fd()))
	return err
}
