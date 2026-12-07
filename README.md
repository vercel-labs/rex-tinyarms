# tinyarms

```
                 ▄████████▄
                ███ ● ██████
                ████████████▀
                █████▀▀▀▀
                █████▄
               ███████⎇
              ████████⎇
  ▄          █████████
  ██▄      ▄██████████
   ██████████████████
    ▀██████████████▀
       ▀▀████████▀
          ██  ██
          ██   ██
          ███▄ ███▄
```

Run several coding agents side by side in [Rex](https://www.superlogical.com/rex/docs), each in its own workspace. Each task gets its own git worktree and branch, opened as a Rex tab running the coding agent you pick: Claude Code, Codex, pi, fx, or any agent you add. Tabs are grouped by repo in the sidebar, marked with ⎇, and labeled with their PR's state. After a reboot, tinyarms offers to resume every agent where it was.

```
▾ api
    ⎇ oncall · PR#12 open
    ⎇ fix-auth
▾ front
    ⎇ nav-redesign · PR#88 draft
```

## Install

You need macOS, Rex, `git` and `lsof`, and [Go](https://go.dev/dl/) with Xcode's command line tools (`xcode-select --install`) to build tinyarms. `gh` is needed for PR labels and for opening PRs, and the agents you want to use need to be on your PATH.

```sh
git clone https://github.com/vercel-labs/rex-tinyarms ~/src/rex-tinyarms
cd ~/src/rex-tinyarms
./build.sh                  # builds dist/tinyarms; needs Go and the command line tools
./install.sh                # add --guard-close to also protect cmd+w (see Closing tabs)
tinyarms repo add ~/src/my-repo
```

`build.sh` builds the `tinyarms` program into `dist/`. `install.sh` doesn't need Go: it links `dist/tinyarms` into `~/.local/bin` (and stops if you haven't built it yet), links `tinyarms.lua` into your Rex config folder, adds `require("tinyarms")` to `init.lua` (backing it up first), and reloads Rex.

To update, run `git pull && ./build.sh && ./install.sh`. Rerunning is safe: it keeps `--guard-close` and never touches your settings (see Settings), and restarts the background processes on the new code. If you used tinyarms under its old name, rex-ws, the same command migrates your install: it replaces the old links and `init.lua` line, and moves the state and config folders.

## Use

| What | Key | CLI |
| --- | --- | --- |
| New Workspace | ctrl+cmd+n | `tinyarms new [REPO] [NAME \| BRANCH \| PR-URL] [--agent NAME] [--prompt TEXT]` |
| Workspace from a PR | ctrl+cmd+n, paste the URL | `tinyarms new https://github.com/OWNER/REPO/pull/N` |
| Go to New Workspace | ctrl+cmd+g | |
| Archive Workspace | ctrl+cmd+a | `tinyarms archive [NAME] [--yes]` |
| Restore Workspace | ctrl+cmd+r | `tinyarms restore [NAME]` |
| Forget an archived workspace | | `tinyarms forget NAME` |
| Resume agents after a restart | (popup) | `tinyarms revive` |
| Add Repo to Workspaces | (palette) | `tinyarms repo add PATH...` |
| List workspaces | | `tinyarms list` |
| Show the version | | `tinyarms --version` |

New Workspace's repo picker lists the repos you added; `tinyarms repo ls` and `tinyarms repo rm` manage them, and typing a folder path into the picker adds one. Each repo has a key made from its path, such as `Vercel-vercel` for `~/Vercel/vercel`, so two repos with the same folder name never mix. On the command line, a repo is its key, its path, or its folder name when only one repo has it. The picker and the Restore list take arrow keys, clicks (double-click to pick) and typing to filter. Each popup shows the tinyarms version and commit, dimmed, on its first line.

### New Workspace

After you pick a repo, type one of these:

- **A new name.** tinyarms fetches the default branch from origin and creates a branch on its latest commit. The name is lower-cased, each run of spaces or other characters a branch name can't have becomes one `-`, and a `/` stays in the branch name and becomes `-` in the folder name.
- **An existing branch.** It opens as is. A branch that only exists on origin is fetched and tracked, so pushes go back to it.
- **A PR URL** for that repo, as below.

Then pick the agent. The workspace is checked out to `~/rex-workspaces/<repo key>/<name>` and opens as a tab in the repo's session, which is named after the repo's folder (or its key, when two repos share a folder name). If a step fails or you press Ctrl-C, New removes the folder, tab and record it made so far and keeps the branch, so you can simply try again: the retry opens that branch as it is, without fetching the default branch again. Each repo keeps one ready checkout in `~/rex-workspaces/.spares/`, so New only rewrites the files that changed: about 4 seconds instead of 13 on a 69,000-file repo, at the cost of one extra checkout on disk per repo.

### Splitting off a task

When work in a workspace turns up a separate task, start a new workspace for it from inside the current one. You can run the command yourself, or ask the agent to, including the brief for the new agent:

```sh
tinyarms new . other-task --agent "Claude Code" --prompt "$(cat handoff.md)"
```

`.` means the repo this folder belongs to. The new workspace gets its own branch from the latest default branch (not from the current workspace's branch), its own folder and its own tab, so the current workspace is left exactly as it was. `--prompt` is the new agent's first message: it starts working on it right away. Pass a branch name or PR URL instead of a new name to open that instead.

### Pull requests

Paste a PR URL into the repo picker (or at the name prompt, for that repo), or pass it to `tinyarms new`. tinyarms finds the registered repo with that origin, looks the PR up with `gh`, fetches its branch, and opens a workspace on it, named after the branch and tracking origin, so pushing updates the PR. If the PR's branch already has a workspace, tinyarms points you there, or restores it if it was archived.

### Tabs

- **Labels:** workspace tabs read `⎇ name · PR#123 open`. The PR state is looked up for the branch the folder is on now, so it follows agents that switch branches. A tab you rename, or one that turns active again, is relabeled within seconds; the rest is checked every five minutes, when the PR state is looked up again (a merged PR's, only once the folder's branch or latest commit changed).
- **Old tabs:** a tab with no activity for 3 days ends in 🕒, after the PR state. Activity is the agent working or waiting on you (as it reports to Rex, seen as it happens), a file changing in the workspace folder (one git doesn't ignore, so build output and dependencies don't count), a new message in Claude Code's session transcript, or a commit. Agent reports and file changes clear the 🕒 within seconds; transcripts and commits are checked every five minutes. Set `stale_days` in `settings.lua` to change the 3.
- **Renaming:** rename a workspace tab in Rex as usual. tinyarms keeps your name as the workspace's display name and adds the ⎇ and PR state around it. Restore and `tinyarms list` use it too.
- **Tabs stay open:** if the agent exits (Ctrl-C, `/exit`, a crash), the tab drops into a shell in the workspace folder. Only you close it.
- **Go to New Workspace** (ctrl+cmd+g) jumps to the tab last opened by New or Restore. Rex doesn't let tinyarms switch tabs on its own without Remote Control, so this takes one key press.
- **Agent status** (working, waiting, done) comes from Rex: agents that report it, like Claude Code, show it in their tab, the Activity sidebar and notifications.
- **Subagents** (off by default; set `subagents = true` in `settings.lua`): while Claude Code or fx runs subagents in a workspace, each subagent gets its own floating pane in the tab, labeled with the first line of its title. It starts minimized, so Rex lines it up with the others and nothing covers your work; open the ones you want to watch. A pane shows what the subagent says and every tool it calls, as its transcript is written, and closes when the subagent finishes or is stopped. Control characters in that text and in the label, such as terminal escape sequences, show as symbols (`␛` for escape), so the terminal doesn't act on them. A subagent waiting on its own background work hasn't finished, so its pane stays. A pane also closes when its subagent has been quiet for an hour. One that writes again, or is resumed after finishing, gets a new pane. A pane you close stays closed. This works for Claude Code and fx, whose subagent transcripts tinyarms reads from `~/.claude/projects` and `~/.fx/sessions/v2` (fx 0.0.18 or later).

### Archive and Restore

- **Archive** warns about uncommitted or unpushed work. If you confirm, it saves uncommitted changes as a WIP commit, removes the folder, keeps the branch, and closes the tab. The repo's session closes with its last tab. It refuses while the workspace isn't on a branch (detached HEAD) or is in the middle of a rebase, merge, cherry-pick or revert, since removing the folder then could lose commits.
- **Restore** recreates the folder at the same path on the branch the workspace was last on, opens its tab, and starts its agent with the agent's continue command, which resumes the folder's latest session.
- **Forget** removes an archived workspace from the Restore list and leaves its branch alone. An archived workspace whose branch was deleted, or renamed, is forgotten by itself, and logged.
- When two repos have a workspace with the same name, name one as `REPO-KEY/NAME`, such as `tinyarms archive Vercel-vercel/twin`.

## Agents

New Workspace asks which agent to start. The list lives in `~/.config/tinyarms/agents.conf`, created with these defaults on first use. Edit it to reorder, remove or add agents:

```
# name       | start  | resume, {id} is the session | continue the folder's latest session | other session id flags
Claude Code  | claude | claude --resume {id}        | claude --continue      | -r
Codex        | codex  | codex resume {id}           | codex resume --last    |
pi           | pi     | pi --session {id}           | pi --continue          |
fx           | fx     | fx session resume {id}      | fx session resume last |
System shell |        |                             |                        |
```

The first agent is the default. With only one agent listed, New skips the question; `--agent NAME` picks one from the CLI. An empty start command opens a plain shell. tinyarms recognizes a running agent by its program name, including behind a launcher that runs it after `--` (like pi's sandbox), and reads its session id from its command line: the word after the one before `{id}` in the resume command, or after one of the flags in the last column.

## Agents resume after a restart

Rex brings your sessions, tabs and panes back after a reboot or server restart, in their folders, but every pane comes back as a plain shell. tinyarms remembers which panes were running an agent, and which session each was running. It saves that a few seconds after the layout changes (once for a burst of changes) and every five minutes; a pane that doesn't answer keeps what was saved for it before.

After a restart, a popup lists those panes and asks whether to resume them. It marks itself as waiting for you, so it shows in the Activity sidebar and as a notification, whichever session it opened in. tinyarms types the agent's resume command into a pane, or its continue command when no session id is known, only if the pane is in the same folder as before and sitting at a shell. A session with a known id is resumed in one pane only; panes without one each continue their own folder's latest session. If you answer No, `tinyarms revive` resumes them later; it also tries again any pane Rex didn't take the resume command for. If the server restarts again before you answer, the newer list replaces the older one. Only one popup asks at a time: reloading Rex's config while it waits doesn't open another.

The list lives in `~/rex-workspaces/.tinyarms/snapshot.json`. Sessions named `tinyarms-test-*` aren't saved.

## Closing tabs

With `--guard-close`, cmd+w and alt+cmd+w refuse to close a workspace tab that has uncommitted or unpushed work, isn't on a branch (detached HEAD), or is in the middle of a rebase, merge, cherry-pick or revert, and open the Archive prompt instead. If the check itself fails (the `tinyarms` command is missing, fails or takes longer than 10 seconds, or Rex can't list the session's tabs), the keys close no tab, workspace tab or not, and the error says why; a tab's close button still closes it. This replaces Rex's own bindings for those two keys.

Tabs closed any other way, like the close button or Close Session, are handled afterwards. tinyarms deletes the folder only if all of these hold:

1. Rex reports the tab gone twice, 5 seconds apart.
2. None of your processes has its working directory inside the folder. Processes of other users, such as one started with `sudo`, don't count.
3. git shows a branch checked out, no uncommitted changes, no unpushed commits, and no rebase, merge, cherry-pick or revert in progress.

If any check fails or can't run, the folder is kept and the workspace is marked "closed", ready for Restore. Right after the Rex server restarts, tinyarms waits a round before trusting it. A server still restoring its sessions after that could make a clean, idle folder look closed; then only the folder goes, and Restore brings it back from its branch. Every decision goes to `~/rex-workspaces/.tinyarms/reconcile.log`.

## Settings

tinyarms reads two files in `~/.config/tinyarms`. `install.lua` belongs to `install.sh`, which rewrites it on every install with where the `tinyarms` and `rex` commands are. `settings.lua` is yours: `install.sh` creates it once with commented examples and never changes it, and what you set there wins. Reload Rex's config after editing it.

```lua
return {
  guard_close = true,
  keys = { jump = false },
}
```

| Setting | Default | |
| --- | --- | --- |
| `bin` | `~/.local/bin/tinyarms` | Path to the CLI |
| `rex` | found by `install.sh` | Path to the rex CLI, for processes Rex starts without it on their PATH |
| `home` | `$TINYARMS_HOME` or `~/rex-workspaces` | Where workspaces live |
| `keys` | `true` | `false` for no shortcuts, or a table such as `{ new = "ctrl+cmd+n", jump = false }` |
| `guard_close` | `false` | Protect cmd+w and alt+cmd+w, as above |
| `stale_days` | `3` | Days without activity before a tab's label ends in 🕒 |
| `subagents` | `false` | `true` gives running Claude Code and fx subagents a minimized floating pane in their tab |
| `background` | `true` | `false` turns off PR labels, closed-tab handling and agent saving |

Environment variables: `TINYARMS_HOME` (where workspaces live), `TINYARMS_AGENTS_FILE` (another agents file), and, for `install.sh`, `TINYARMS_BIN_DIR` and Rex's own `REX_CONFIG`.

## Change tinyarms while you use it

tinyarms is small enough to change from inside itself. Add your clone as a repo and open a workspace in it with an agent:

```sh
tinyarms repo add ~/src/rex-tinyarms
tinyarms new rex-tinyarms my-change --agent "Claude Code" --prompt "Make the New Workspace picker show each repo's branch"
```

The agent edits the code in that workspace, then runs `./build.sh && ./install.sh` there. `install.sh` points your install at the workspace's build, restarts the background processes on it and reloads Rex's config, so the change is live in the tabs around you within seconds, with no Rex restart. Try it, ask for the next change, and repeat. Changes that only touch `rex/tinyarms.lua` need just a config reload. When you're happy, the agent commits, and running `./install.sh` from your main clone goes back to it.

## Uninstall

```sh
./uninstall.sh
```

This stops the background processes, removes the `init.lua` line, the links and `install.lua`, and leaves your `settings.lua`, workspaces and branches alone.

## Limits

- Only macOS.
- PRs from forks aren't supported; use `gh pr checkout` inside a workspace.
- Files your repo's `.gitignore` excludes, such as `.env` files, don't count as unsaved work, so Archive and closed-tab handling delete them along with the folder.
- Rex can't intercept a tab's close button, so those closes are handled after the fact, as described above.
- `rex config check` runs `init.lua`, which starts tinyarms's background processes if they aren't already running.
- Background processes never start the Rex server themselves; while it's down, they wait, and they read everything again when it's back.
- The background process follows Rex's events over its socket and file changes through macOS FSEvents, so building it needs Xcode's command line tools (cgo).

## Test

Run `./build.sh`, then `go test ./internal/...` for the unit tests and `go test ./e2e/...` for the end-to-end test, which tests `dist/tinyarms` (set `TINYARMS_BIN=/path/to/tinyarms` to test another build). The end-to-end test drives every prompt in real Rex terminals, using throwaway repos with a local origin and stand-ins for `gh` and the agents. It also simulates failures, like Rex or git erroring, to check that nothing is deleted on doubt. It runs in your Rex, so its sessions (named after its test repos, such as `alpha`) show up in the sidebar for the roughly 5 minutes it takes, and it closes them at the end. Its repos, workspaces and state live in a temp folder, and it doesn't touch your own workspaces.

## License

MIT, see [LICENSE](LICENSE).
