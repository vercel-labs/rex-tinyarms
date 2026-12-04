package commands

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// uiDone tells the waiting palette action the popup is done, if nothing
// was handed over.
func uiDone() {
	if r := os.Getenv("WS_RESULT"); r != "" && !exists(r) {
		os.WriteFile(r, []byte("{}\n"), 0o644) // the action times out if this fails
	}
}

// UI runs a command interactively in a palette popup, and keeps the popup
// open on failure.
func (a *App) UI(args []string) Status {
	sub := ""
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	// Tell the waiting palette action we're done even if nothing was
	// created, including when the popup is cancelled with Ctrl-C or closed.
	// While New makes a workspace, it handles signals itself: it undoes
	// what it did, then returns.
	if os.Getenv("WS_RESULT") != "" {
		sigs := make(chan os.Signal, 1)
		signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
		go func() {
			for range sigs {
				if !a.critical.Load() {
					uiDone()
					os.Exit(130)
				}
			}
		}()
	}
	fmt.Printf("\x1b]2;tinyarms %s\a\n", sub)
	showVersion()
	var st Status
	switch sub {
	case "new":
		st = a.New(args)
	case "archive":
		st = a.Archive(args)
	case "restore":
		st = a.Restore(args)
	case "close-guard":
		st = a.CloseGuard()
	case "add-repo":
		st = a.AddRepoUI()
	case "revive":
		st = a.ReviveUI()
	default:
		return refuse("unknown ui command '%s'", sub)
	}
	rc := st.Report()
	uiDone()
	switch {
	case rc != 0:
		fmt.Print("\nPress Enter to close. ")
		a.readLine()
		return Status{Code: rc}
	case a.jumped:
		fmt.Println("\nTo go there, press ctrl+cmd+g (Go to New Workspace).")
		time.Sleep(3 * time.Second)
	default:
		time.Sleep(2 * time.Second)
	}
	return Status{}
}
