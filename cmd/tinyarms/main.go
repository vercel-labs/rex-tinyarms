// Command tinyarms runs coding agents side by side in Rex, each in its own git worktree.
package main

import (
	"fmt"
	"os"

	"github.com/vercel-labs/rex-tinyarms/internal/commands"
)

const help = `tinyarms: coding agents side by side in Rex, each in its own git worktree.

  tinyarms new [REPO] [NAME|BRANCH|PR-URL] [--agent NAME] [--prompt TEXT]
                                     open a workspace: a new branch from origin/main, an existing branch, or a PR;
                                     --prompt starts its agent on TEXT
  tinyarms archive [NAME] [--yes]    save unsaved work as a WIP commit, remove the folder (keeping the branch), close the tab
  tinyarms restore [NAME]            recreate an archived workspace and resume its agent
  tinyarms forget NAME               remove an archived workspace's record (its branch is untouched)
  tinyarms list                      list workspaces (active, closed with unsaved work, or archived)
  tinyarms revive                    resume the agents that ran before a restart
  tinyarms repo add PATH...          add repos to the New Workspace picker
  tinyarms repo rm KEY|NAME|PATH     remove a repo from the picker
  tinyarms repo ls                   list the picker's repos and their keys
  tinyarms version                   print tinyarms's version and commit (also --version)

Settings (environment):
  TINYARMS_HOME         where workspaces live (default ~/rex-workspaces)
  TINYARMS_AGENTS_FILE  the agents New Workspace offers (default ~/.config/tinyarms/agents.conf)
  TINYARMS_SUBAGENTS    1 to give running subagents a minimized floating pane in their workspace tab

`

func main() {
	os.Exit(dispatch(os.Args[1:]).Report())
}

func dispatch(args []string) commands.Status {
	cmd := "help"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "version", "--version":
		fmt.Println(commands.Version())
		return commands.Status{}
	}
	if asksForHelp(args) {
		fmt.Print(help)
		return commands.Status{}
	}
	var background bool
	switch cmd {
	case "watch", "reconcile", "snapshot", "refresh", "spare", "start", "revive-prompt", "subagents", "subagent-view":
		background = true
	}
	app, err := commands.Load(background)
	if err != nil {
		return commands.Status{Code: 1, Msg: err.Error()}
	}
	switch cmd {
	case "new", "archive", "restore", "ui", "list", "ls", "forget":
		app.Migrate()
	}
	switch cmd {
	case "new":
		return app.New(args)
	case "archive":
		return app.Archive(args)
	case "restore":
		return app.Restore(args)
	case "forget":
		return app.Forget(args)
	case "list", "ls":
		return app.List()
	case "repo", "repos":
		return app.Repo(args)
	case "refresh":
		return app.Refresh()
	case "spare":
		return app.Spare(args)
	case "reconcile":
		app.Reconcile()
	case "check-close":
		return app.CheckClose(args)
	case "watch":
		return app.Watch()
	case "start":
		return app.Start()
	case "subagents":
		return app.Subagents(args)
	case "subagent-view":
		return app.SubagentView(args)
	case "snapshot":
		app.Snapshot()
	case "revive":
		return app.Revive(args)
	case "revive-prompt":
		return app.RevivePrompt()
	case "ui":
		return app.UI(args)
	case "help", "-h", "--help":
		fmt.Print(help)
	default:
		return commands.Status{Code: 1, Msg: fmt.Sprintf("unknown command '%s' (see tinyarms help)", cmd)}
	}
	return commands.Status{}
}

// asksForHelp says whether a command's arguments include -h or --help, other
// than as the value of an option that takes one.
func asksForHelp(args []string) bool {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--agent", "--prompt":
			i++
		case "-h", "--help":
			return true
		}
	}
	return false
}
