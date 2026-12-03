// Command tinyarms gives Rex Conductor-style git worktree workspaces.
package main

import (
	"fmt"
	"os"

	"github.com/vercel-labs/rex-tinyarms/internal/commands"
	"github.com/vercel-labs/rex-tinyarms/internal/rex"
)

const help = `tinyarms: Conductor-style git worktree workspaces for Rex.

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

Settings (environment):
  TINYARMS_HOME         where workspaces live (default ~/rex-workspaces)
  TINYARMS_AGENTS_FILE  the agents New Workspace offers (default ~/.config/tinyarms/agents.conf)
  TINYARMS_SUBAGENTS    1 to give running subagents a minimized floating pane in their workspace tab

`

func main() {
	os.Exit(commands.Report(dispatch(os.Args[1:])))
}

func dispatch(args []string) error {
	cmd := "help"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	if err := commands.Init(); err != nil {
		return err
	}
	switch cmd {
	case "watch", "events", "reconcile", "snapshot", "refresh", "spare", "start", "revive-prompt", "subagents", "subagent-view":
		rex.Flags = []string{"--autostart=false"}
	}
	switch cmd {
	case "new", "archive", "restore", "ui", "list", "ls", "forget":
		commands.Migrate()
	}
	switch cmd {
	case "new":
		return commands.New(args)
	case "archive":
		return commands.Archive(args)
	case "restore":
		return commands.Restore(args)
	case "forget":
		return commands.Forget(args)
	case "list", "ls":
		return commands.List()
	case "repo", "repos":
		return commands.Repo(args)
	case "refresh":
		return commands.Refresh()
	case "spare":
		return commands.Spare(args)
	case "reconcile":
		commands.Reconcile()
	case "check-close":
		return commands.CheckClose(args)
	case "events":
		return commands.Events()
	case "watch":
		return commands.Watch()
	case "start":
		return commands.Start()
	case "subagents":
		return commands.Subagents(args)
	case "subagent-view":
		return commands.SubagentView(args)
	case "snapshot":
		commands.Snapshot()
	case "revive":
		return commands.Revive(args)
	case "revive-prompt":
		return commands.RevivePrompt()
	case "ui":
		return commands.UI(args)
	case "help", "-h", "--help":
		fmt.Print(help)
	default:
		return &commands.Exit{Code: 1, Msg: fmt.Sprintf("unknown command '%s' (see tinyarms help)", cmd)}
	}
	return nil
}
