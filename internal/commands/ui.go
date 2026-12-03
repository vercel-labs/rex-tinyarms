package commands

import (
	"fmt"
	"os"
	"time"
)

// uiDone tells the waiting palette action the popup is done, if nothing
// was handed over.
func uiDone() {
	if r := os.Getenv("WS_RESULT"); r != "" && !exists(r) {
		os.WriteFile(r, []byte("{}\n"), 0o644)
	}
}

// UI runs a command interactively in a palette popup, and keeps the popup
// open on failure.
func UI(args []string) error {
	sub := ""
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	// Tell the waiting palette action we're done even if nothing was
	// created, including when the popup is cancelled with Ctrl-C or closed.
	if os.Getenv("WS_RESULT") != "" {
		onSignals(func() { uiDone(); os.Exit(130) })
	}
	fmt.Printf("\x1b]2;tinyarms %s\a\n", sub)
	var err error
	switch sub {
	case "new":
		err = New(args)
	case "archive":
		err = Archive(args)
	case "restore":
		err = Restore(args)
	case "close-guard":
		err = CloseGuard()
	case "add-repo":
		err = AddRepoUI()
	case "revive":
		err = ReviveUI()
	default:
		return die("unknown ui command '%s'", sub)
	}
	rc := Report(err)
	uiDone()
	switch {
	case rc != 0:
		fmt.Print("\nPress Enter to close. ")
		readLine()
		return &Exit{Code: rc}
	case jumpName != "":
		fmt.Println("\nTo go there, press ctrl+cmd+g (Go to New Workspace).")
		time.Sleep(3 * time.Second)
	default:
		time.Sleep(2 * time.Second)
	}
	return nil
}
