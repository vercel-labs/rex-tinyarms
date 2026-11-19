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
        ▄███  ▄███
```

Conductor-style workspaces for [Rex](https://www.superlogical.com/rex/docs). Each task gets its own git worktree and branch, opened as a Rex tab running Claude Code. Tabs are grouped by repo in the sidebar, marked with ⎇, and labeled with their PR's state.

```
▾ api
    ⎇ oncall · PR#12 open
    ⎇ fix-auth
▾ front
    ⎇ nav-redesign · PR#88 draft
```

## Install

You need macOS, Rex, `git`, `jq`, `fzf`, `perl` and `lsof`. `gh` (for PR labels) and `claude` are optional but expected.

```sh
git clone https://github.com/vercel-internal-playground/rex-tinyarms ~/src/rex-tinyarms
cd ~/src/rex-tinyarms
./install.sh                # add --guard-close to also protect cmd+w (see below)
tinyarms repo add ~/src/my-repo
```

`install.sh` links `tinyarms` into `~/.local/bin` and `tinyarms.lua` into your Rex config folder. It then adds one line to `init.lua` (backing it up first) and reloads Rex. It's safe to run again, and running it again is how you update after a `git pull`.

## Use

| Palette action | Key | CLI |
| --- | --- | --- |
| New Workspace | ctrl+cmd+n | `tinyarms new [REPO] [NAME]` |
| Go to New Workspace | ctrl+cmd+g | |
| Archive Workspace | ctrl+cmd+a | `tinyarms archive [NAME] [--yes]` |
| Restore Workspace | ctrl+cmd+r | `tinyarms restore [NAME]` |
| Add Repo to Workspaces | | `tinyarms repo add PATH...` |

The repo picker and the Restore list take arrow keys, clicks (double-click to pick) and typing to filter.

`tinyarms list` shows your workspaces. `tinyarms repo ls` and `tinyarms repo rm` manage which repos New Workspace offers. You can also type a folder path straight into its picker.

- **New** fetches the base branch from origin and creates a branch on the latest commit. It checks the branch out to `~/rex-workspaces/<repo>/<name>` and opens it as a tab in the repo's session, running `claude`. Each repo keeps one ready checkout in `~/rex-workspaces/.spares/`, so New only has to rewrite the files that changed. That's about 4 seconds instead of 13 on a 69,000-file repo, at the cost of one extra checkout on disk per repo.
- **Tabs stay open.** If Claude exits (Ctrl-C, `/exit`, a crash), the tab drops into a shell in the workspace folder. Only you close it.
- **Name, branch or PR:** after picking a repo, type a new name (a new branch from main; a `/` stays in the branch and becomes `-` in the folder), an existing branch (opened as is; a branch only on origin is fetched and tracked), or a PR URL.
- **From a pull request:** paste a PR URL into New Workspace's repo picker, or run `tinyarms new https://github.com/OWNER/REPO/pull/N`. tinyarms finds the registered repo with that origin, fetches the PR's branch and opens a workspace on it, named after the branch, which tracks `origin` so pushing updates the PR. If the PR already has a workspace, it points you there, or restores it if archived. PRs from forks aren't supported.
- **Go to New Workspace** jumps to the tab you last created or restored. Rex can't switch tabs from a script without Remote Control, so this is one key press instead of automatic.
- **Archive** warns about uncommitted or unpushed work. If you confirm, it saves uncommitted changes as a WIP commit, removes the folder, keeps the branch and closes the tab.
- **Renaming:** rename a workspace tab in Rex as usual. tinyarms keeps your name as the workspace's display name and adds the ⎇ and PR state around it. The folder and branch stay as they are, and Restore and `tinyarms list` use the new name.
- **Restore** recreates the folder at the same path and resumes the exact Claude conversation that was running there.

Agent status (working, waiting, done) comes from Rex itself: Claude Code reports it, and Rex shows it in tabs, the Activity sidebar and notifications.

## Agents

New Workspace asks which coding agent to start. The list lives in `~/.config/tinyarms/agents.conf`, created with these defaults on first use. Edit it to reorder, remove or add agents:

```
# name       | start  | resume, {id} is the session | continue the folder's latest session
Claude Code  | claude | claude --resume {id}        | claude --continue
Codex        | codex  | codex resume {id}           | codex resume --last
pi           | pi     | pi --session {id}           | pi --continue
fx           | fx     | fx session resume {id}      | fx session resume last
System shell |        |                             |
```

The first agent is the default. With only one agent configured, New skips the question, and `tinyarms new REPO NAME --agent NAME` picks one from the CLI. An empty start command opens a plain shell. Restore brings a workspace's agent back with its continue command.

## Agents resume after a restart

Rex brings your sessions, tabs and panes back after a server restart, in their folders, but every pane comes back as a fresh shell. tinyarms remembers which panes were running one of your agents, and which session each was running, and saves that after every change.

After a restart, a popup lists those panes and asks whether to resume them. tinyarms only types the agent's resume command (or its continue command, when no session id is known) into a pane that is in the same folder as before and sitting at a shell, so nothing goes into a pane that's busy or now holds something else. Each session is resumed in one pane only. A pane's session id is read from the agent's command line, using the word before `{id}` in its resume command. If you answer No, `tinyarms revive` resumes them later. The list lives in `~/rex-workspaces/.tinyarms/snapshot.json`. Sessions named `tinyarms-test-*` aren't saved.

## Closing tabs

With `--guard-close`, cmd+w and alt+cmd+w refuse to close a workspace tab that has uncommitted or unpushed work, and open the Archive prompt instead. This replaces Rex's own bindings for those two keys.

Tabs closed any other way, like the close button, Close Session or Claude exiting, are handled afterwards. tinyarms deletes the folder only if all of these hold:

1. Rex reports the tab gone twice, 5 seconds apart.
2. No process on the machine has its working directory inside the folder.
3. git shows no uncommitted changes and no unpushed commits.

If any check fails or can't run, the folder is kept and the workspace is marked "closed", ready for Restore. Every decision goes to `~/rex-workspaces/.tinyarms/reconcile.log`.

## Options

`install.sh` writes `require("tinyarms").setup{ ... }` into `init.lua`. Edit it to change:

| Option | Default | |
| --- | --- | --- |
| `bin` | `~/.local/bin/tinyarms` | Path to the CLI |
| `home` | `$TINYARMS_HOME` or `~/rex-workspaces` | Where workspaces live |
| `keys` | `true` | `false` for no shortcuts, or a table such as `{ new = "ctrl+cmd+n", jump = false }` |
| `guard_close` | `false` | Protect cmd+w and alt+cmd+w, as above |
| `background` | `true` | `false` turns off PR labels and closed-tab handling |

Environment variables for the CLI: `TINYARMS_HOME`, and `TINYARMS_AGENTS_FILE` for another agents file.

## Uninstall

```sh
./uninstall.sh
```

This stops the background processes, removes the `init.lua` line and the links, and leaves your workspaces and branches alone.

## Limits

- Only macOS.
- Rex can't intercept a tab's close button, so those closes are handled after the fact, as described above.
- `rex config check` runs `init.lua`, which starts tinyarms's background processes if they aren't already running.

## Test

`zsh tests/e2e.zsh` drives every prompt in real Rex terminals, using throwaway repos with a local origin. It also simulates failures to check that nothing is deleted on doubt. It touches nothing outside a temp folder.
