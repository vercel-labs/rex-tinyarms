# Porting tests/e2e.zsh to Go

`go test ./e2e/...` runs the 260 checks `tests/e2e.zsh` had, and 3 since, against
the binary named by `$TINYARMS_BIN` (default `dist/tinyarms`). The zsh suite
is gone; it's in the history before the commit that removed it. Each check keeps its
name, scenario and assertion. This file maps every check to the line of the
script that ports it, and lists where the port differs from the zsh suite.

## How the scripts work

- Each script in `testdata/` runs in its own temp folder, `$T`, under
  `/tmp/tinyarms-e2e-go/run.XXXX/`. The scripts run one after another, never
  in parallel: they share the real Rex app (64 sessions at most), and the
  revive scripts read every Rex session.
- `check NAME COND [&& COND]...` is one check of e2e.zsh. A failed check is
  reported by name and the script goes on, as in e2e.zsh. At the end the test
  prints `tinyarms e2e: N passed, M failed`.
- Outside `check`, a wait that times out (`expect`, `wait-spare`,
  `wait-until`, ...) and a tinyarms command that fails (`ta`) are logged and
  the script goes on, as e2e.zsh ignores them. Test plumbing that fails (git
  setup, creating a Rex session) fails the script.
- The commands are in Go: `e2e_test.go` (setup, `check`, environment),
  `rex_test.go` (Rex and the screen), `cmds_test.go` (files, git, tinyarms,
  processes, subagent fixtures) and `cleanup_test.go`. The stand-in agents,
  gh and the failing rex and git stubs are files in the scripts, the same
  text as e2e.zsh writes; `@T@` is replaced by the script's folder.
- Cleanup: when a script ends, however it ends, every process it started is
  killed, then every process that names its folder in its arguments or
  environment or works in it (which covers what tinyarms starts in the
  background), every Rex session it or tinyarms created (from its own list
  and from the workspace records), and the folder is removed. An interrupt
  (Ctrl-C, SIGTERM) runs the same cleanup. A run starts by sweeping what
  interrupted runs left: folders under `/tmp/tinyarms-e2e-go` whose lock is
  no longer held, with their processes and recorded sessions, and, if no
  other run is going on, Rex sessions labeled `tinyarms-test-*`.

## Scripts and the sections they hold

e2e.zsh is one long run whose sections build on each other. The scripts
split it where the state allows, and set up what a section needs the way the
earlier sections of e2e.zsh did.

| Script | Sections | Notes |
| --- | --- | --- |
| `01_new_restore` | 1-13, end of 23, final cleanup check | Share the repos alpha, beta, gamma, delta and their sessions. |
| `14_close_tabs` | 14-16 | Share eps; background process running (it follows Rex's events). |
| `17_fail_safe` | 17-18 | Share zeta; no event follower (e2e.zsh stops it in 17). |
| `19_agent_picker` | 19 | Background process running (section 18's watcher restarted the event follower in e2e.zsh); beta in the picker so `^eta` still has something to rule out. |
| `20_branch_switch` | 20 | Background process running. |
| `21_agent_exits` | 21 | Background process running. |
| `22_revive` | 22 | No event follower (e2e.zsh stops it). |
| `23_pr_urls` | 23 | alpha and tinyarms-test-snap-repo in the picker, section 22's agents file exported, as in e2e.zsh. |
| `24_archive_refuses` | 24-25 | Share the workspace loose. |
| `26_new_undoes` | 26 | |
| `27_no_autostart` | 27 | No event follower; one would act on the closed tab before the reconciles. |
| `28_same_folder_name` | 28 | |
| `29_agent_ids` | 29-30 | Share the session tinyarms-test-snap-alias. |
| `31_stale_pid_file` | 31 | |
| `32_help` | 32 | |
| `33_idle_clock` | 33 | Starts the background process for the checks on activity seen as it happens. |
| `34_prompt` | 34 | |
| `35_subagents` | 35 | |

## Where the port differs

None of these weakens a check.

- **Repos a section didn't use start fresh.** Sections 19-35 used alpha (and
  other repos) that earlier sections had filled with workspaces. Each script
  makes only the repos its sections use, adds them to the picker and waits
  for their ready checkout, as e2e.zsh had by then. Where e2e.zsh's
  comments say a filter must rule out another repo (`^eta` not beta,
  `^prrepo` not tinyarms-test-snap-repo), that repo is in the picker too.
- **The two checks on ready checkouts at the end of section 23** ("ready
  checkouts aren't workspaces", "repo rm removes its ready checkout") are in
  `01_new_restore`, which has the repo delta they use. There the background
  process is still running, which neither check depends on.
- **"no agents file starts a real agent" and "no real agent runs in a test
  folder"** run at the end of every script, on that script's agents files and
  folder, instead of once at the end. A full run counts them 18 times each,
  so it reports 297 checks: e2e.zsh's 260, plus the 3 added since the port
  (see below).
- **Process kills are scoped.** e2e.zsh's `pkill -f '(claude|fx) -e sleep'`
  and `kill $(<…pid)` act on any matching process on the machine;
  `pkill-here` and `kill-pidfile` act only on processes that name the
  script's folder or work in it.
- **Plumbing failures fail the script.** e2e.zsh goes on when a git setup
  step fails; the port fails the script there (and still goes on running it).
- **Section 31** creates `ws/.tinyarms` itself, which tinyarms had made long
  before in e2e.zsh.
- **The settings of the person running the suite** (`TINYARMS_*`, `WS_*`,
  `CLAUDE_CONFIG_DIR`, `FX_HOME`, `GIT_CONFIG_*`) are dropped from the
  environment; e2e.zsh inherited them.

## Since the port: one event-driven background process

The event follower (`tinyarms events`, which ran `rex do events.lua`) is
gone. The background process (`tinyarms watch`) now follows Rex's events
over its socket itself, and file changes in the workspaces folder through
FSEvents, and runs its slow round every five minutes instead of every
minute. The scripts changed only where they start or stop background jobs,
and where activity is now seen as it happens:

- **`bg events $W events` became `bg watch $W watch`** in `01_new_restore`,
  `14_close_tabs`, `19_agent_picker`, `20_branch_switch` and
  `21_agent_exits`, and `kill-bg events` became `kill-bg watch`: the
  background process is what follows close events now.
- **The `pkill-here '…events.lua'` lines are gone** (`01_new_restore`,
  `17_fail_safe`, `31_stale_pid_file`): no follower is started to stop.
- **Section 18** used to stop the follower that `watch` started, and wait
  for a round (every 2 seconds) to archive a tab closed meanwhile. `watch`
  can't run without following events now, so the tab closes while no
  background process runs, and the first round of the one started after it
  archives the tab: still a closed tab handled by a round alone, without its
  close event.
- **Section 33's "a finished turn clears it"** used to report only `done`
  and run `refresh`, which counted `done` because a short turn could start
  and finish between two checks. The background process sees the `working`
  report as it happens, so `done` no longer counts: the check now reports a
  short turn (`working`, then `done`) with `watch` running. A new check
  before it ("done alone doesn't clear it") keeps `done` from counting, and
  two after it bring the clock back and check that a file written in the
  workspace clears it ("a changed file clears it"), since a changed file is
  now an FSEvents event instead of a scan.

## Since the port: a failed New keeps its branch

A New that fails or is interrupted removes its folder, tab and record, and
keeps the branch it made: tinyarms never deletes a branch. In section 26,
"no branch left" and "no branch left after Ctrl-C" became "the branch stays"
and "the branch stays after Ctrl-C". The retry in "so a retry works" opens
the kept branch.

## Every check

Line is the check's line in `tests/e2e.zsh`; section is its numbered section.

| Line | Section | Check | Ported at |
| --- | --- | --- | --- |
| 99 | 1 | empty picker asks for a folder | `01_new_restore.txtar:16` |
| 101 | 1 | path adds repo and asks for name | `01_new_restore.txtar:18` |
| 103 | 1 | workspace created with slug name | `01_new_restore.txtar:20` |
| 104 | 1 | no stray output | `01_new_restore.txtar:21` |
| 105 | 1 | state is active | `01_new_restore.txtar:22` |
| 106 | 1 | worktree exists | `01_new_restore.txtar:23` |
| 108 | 1 | repo session labeled alpha | `01_new_restore.txtar:25` |
| 109 | 1 | tab labeled first-one | `01_new_restore.txtar:27` |
| 113 | 1 | ready checkout gets built | `01_new_restore.txtar:31` |
| 118 | 2 | picker lists repos | `01_new_restore.txtar:36` |
| 120 | 2 | no-match filter re-prompts | `01_new_restore.txtar:38` |
| 122 | 2 | Enter picks the first repo | `01_new_restore.txtar:40` |
| 124 | 2 | workspace created after re-prompt | `01_new_restore.txtar:42` |
| 125 | 2 | uses the ready checkout | `01_new_restore.txtar:43` |
| 126 | 2 | fast-forwarded to the new tip | `01_new_restore.txtar:44` |
| 127 | 2 | new commit's file is there | `01_new_restore.txtar:45` |
| 128 | 2 | on its own branch | `01_new_restore.txtar:46` |
| 129 | 2 | branch doesn't track main | `01_new_restore.txtar:47` |
| 130 | 2 | working tree is clean | `01_new_restore.txtar:48` |
| 131 | 2 | ready checkout rebuilt | `01_new_restore.txtar:49` |
| 132 | 2 | no stray output | `01_new_restore.txtar:50` |
| 133 | 2 | same repo, same session | `01_new_restore.txtar:51` |
| 134 | 2 | alpha session has 2 tabs | `01_new_restore.txtar:52` |
| 139 | 3 | filter selects beta | `01_new_restore.txtar:58` |
| 141 | 3 | created b1 | `01_new_restore.txtar:60` |
| 143 | 3 | rebuild survives the popup closing | `01_new_restore.txtar:63` |
| 145 | 3 | beta gets its own session | `01_new_restore.txtar:65` |
| 146 | 3 | beta session labeled beta | `01_new_restore.txtar:66` |
| 154 | 3b | created handoff | `01_new_restore.txtar:76` |
| 155 | 3b | popup says how to jump there | `01_new_restore.txtar:77` |
| 156 | 3b | it records the new tab | `01_new_restore.txtar:79` |
| 157 | 3b | and its session | `01_new_restore.txtar:80` |
| 163 | 3b | cancel hands over nothing | `01_new_restore.txtar:86` |
| 173 | 4 | arrow down selects beta | `01_new_restore.txtar:99` |
| 175 | 4 | created b2 in beta session | `01_new_restore.txtar:101` |
| 176 | 4 | b2 shares beta session | `01_new_restore.txtar:102` |
| 177 | 4 | falls back to a fresh checkout | `01_new_restore.txtar:103` |
| 178 | 4 | fresh checkout is at origin/main | `01_new_restore.txtar:105` |
| 179 | 4 | a build in progress isn't started twice | `01_new_restore.txtar:106` |
| 184 | 5 | cwd repo is the default | `01_new_restore.txtar:111` |
| 187 | 5 | created b3 | `01_new_restore.txtar:115` |
| 193 | 6 | an open workspace's branch points to it | `01_new_restore.txtar:123` |
| 197 | 6 | an invalid name is refused | `01_new_restore.txtar:129` |
| 198 | 6 | popup waits for Enter on error | `01_new_restore.txtar:130` |
| 206 | 6c | a local branch opens as is | `01_new_restore.txtar:140` |
| 214 | 6c | a branch only on origin opens | `01_new_restore.txtar:154` |
| 215 | 6c | at origin's commit | `01_new_restore.txtar:155` |
| 216 | 6c | tracking it for pushes | `01_new_restore.txtar:156` |
| 220 | 6c | a new name with a slash works | `01_new_restore.txtar:162` |
| 221 | 6c | keeping the slash in the branch | `01_new_restore.txtar:163` |
| 226 | 6c | empty name is refused | `01_new_restore.txtar:172` |
| 231 | 7 | path at picker adds gamma | `01_new_restore.txtar:178` |
| 233 | 7 | created g1 | `01_new_restore.txtar:180` |
| 240 | 8 | archive finds the tab's workspace | `01_new_restore.txtar:187` |
| 241 | 8 | archive lists unsaved work | `01_new_restore.txtar:188` |
| 243 | 8 | declining keeps it | `01_new_restore.txtar:190` |
| 244 | 8 | still active | `01_new_restore.txtar:191` |
| 247 | 8 | tab closed | `01_new_restore.txtar:195` |
| 248 | 8 | alpha session stays (has on-call) | `01_new_restore.txtar:196` |
| 249 | 8 | on-call tab untouched | `01_new_restore.txtar:198` |
| 250 | 8 | state archived | `01_new_restore.txtar:199` |
| 251 | 8 | worktree removed | `01_new_restore.txtar:200` |
| 252 | 8 | WIP commit on branch | `01_new_restore.txtar:201` |
| 257 | 9 | restore lists archived | `01_new_restore.txtar:206` |
| 259 | 9 | restored | `01_new_restore.txtar:208` |
| 260 | 9 | restore uses the ready checkout | `01_new_restore.txtar:209` |
| 261 | 9 | restored on its branch | `01_new_restore.txtar:210` |
| 262 | 9 | state active again | `01_new_restore.txtar:211` |
| 263 | 9 | work is back | `01_new_restore.txtar:212` |
| 264 | 9 | restored into alpha session | `01_new_restore.txtar:213` |
| 265 | 9 | restored tab is labeled | `01_new_restore.txtar:215` |
| 267 | 9 | restore hands over its tab | `01_new_restore.txtar:218` |
| 273 | 10 | last tab closes the repo session | `01_new_restore.txtar:225` |
| 274 | 10 | clean archive needs no prompt | `01_new_restore.txtar:226` |
| 277 | 10 | restore reopens a gamma session | `01_new_restore.txtar:230` |
| 278 | 10 | new gamma session labeled gamma | `01_new_restore.txtar:232` |
| 283 | 11 | suggests the pane's repo | `01_new_restore.txtar:237` |
| 285 | 11 | delta added | `01_new_restore.txtar:239` |
| 286 | 11 | delta in list, by its key | `01_new_restore.txtar:240` |
| 292 | 12 | a rename in Rex sticks | `01_new_restore.txtar:247` |
| 293 | 12 | as the display name | `01_new_restore.txtar:248` |
| 294 | 12 | refresh restores session label | `01_new_restore.txtar:249` |
| 298 | 12 | refresh works without rex on PATH | `01_new_restore.txtar:253` |
| 299 | 12 | list shows the display name | `01_new_restore.txtar:255` |
| 301 | 12 | restore keeps the display name | `01_new_restore.txtar:260` |
| 313 | 13 | old record names move to repo keys | `01_new_restore.txtar:270` |
| 314 | 13 | the old ready checkout is removed | `01_new_restore.txtar:271` |
| 315 | 13 | legacy session becomes repo session | `01_new_restore.txtar:272` |
| 316 | 13 | legacy tab labeled with its name | `01_new_restore.txtar:274` |
| 320 | 13 | new delta workspace joins it | `01_new_restore.txtar:280` |
| 321 | 13 | d2 is in the legacy session | `01_new_restore.txtar:281` |
| 327 | 14 | check-close: clean tab may close | `14_close_tabs.txtar:17` |
| 329 | 14 | check-close: dirty tab is refused | `14_close_tabs.txtar:20` |
| 330 | 14 | check-close: other tabs may close | `14_close_tabs.txtar:21` |
| 333 | 14 | closing a clean tab archives it | `14_close_tabs.txtar:23` |
| 334 | 14 | its worktree is removed | `14_close_tabs.txtar:24` |
| 337 | 14 | closing a dirty tab marks it closed | `14_close_tabs.txtar:27` |
| 338 | 14 | its unsaved work stays on disk | `14_close_tabs.txtar:28` |
| 339 | 14 | repo session stays (keep1 open) | `14_close_tabs.txtar:29` |
| 341 | 14 | restore lists it as closed | `14_close_tabs.txtar:31` |
| 343 | 14 | restore reopens the closed one | `14_close_tabs.txtar:33` |
| 344 | 14 | unsaved work is still there | `14_close_tabs.txtar:34` |
| 345 | 14 | it's active again | `14_close_tabs.txtar:35` |
| 346 | 14 | in a new tab | `14_close_tabs.txtar:37` |
| 350 | 15 | refusal explains itself | `14_close_tabs.txtar:42` |
| 351 | 15 | and offers to archive | `14_close_tabs.txtar:43` |
| 353 | 15 | answering no keeps it | `14_close_tabs.txtar:45` |
| 354 | 15 | tab still open | `14_close_tabs.txtar:46` |
| 360 | 16 | last tab closed: dirty one is kept | `14_close_tabs.txtar:54` |
| 361 | 16 | empty repo session is closed | `14_close_tabs.txtar:55` |
| 362 | 16 | archive works on a closed one | `14_close_tabs.txtar:56` |
| 363 | 16 | with a WIP commit | `14_close_tabs.txtar:57` |
| 376 | 17 | rex failing: nothing archived | `17_fail_safe.txtar:25` |
| 378 | 17 | rex garbage: nothing archived | `17_fail_safe.txtar:27` |
| 382 | 17 | git failing: folder kept | `17_fail_safe.txtar:31` |
| 383 | 17 | folder in use: kept | `17_fail_safe.txtar:32` |
| 384 | 17 | decisions are logged | `17_fail_safe.txtar:33` |
| 387 | 17 | open tab is never touched | `17_fail_safe.txtar:37` |
| 389 | 17 | clean, idle, gone: archived | `17_fail_safe.txtar:39` |
| 390 | 17 | open tab still untouched | `17_fail_safe.txtar:40` |
| 393 | 17 | close guard refuses when git fails | `17_fail_safe.txtar:43` |
| 400 | 18 | watcher alone archives a closed tab | `17_fail_safe.txtar:52` |
| 417 | 19 | New asks which agent | `19_agent_picker.txtar:25` |
| 418 | 19 | and lists the configured ones | `19_agent_picker.txtar:26` |
| 420 | 19 | the first is the default | `19_agent_picker.txtar:28` |
| 421 | 19 | the agent is remembered | `19_agent_picker.txtar:29` |
| 422 | 19 | it starts fresh | `19_agent_picker.txtar:30` |
| 424 | 19 | --agent picks one without asking | `19_agent_picker.txtar:32` |
| 428 | 19 | a plain shell agent opens a shell | `19_agent_picker.txtar:38` |
| 429 | 19 | an unknown agent is refused | `19_agent_picker.txtar:39` |
| 433 | 19 | restore continues the folder's latest | `19_agent_picker.txtar:43` |
| 446 | 20 | badge uses the current branch | `20_branch_switch.txtar:18` |
| 449 | 20 | archive records the current branch | `20_branch_switch.txtar:23` |
| 451 | 20 | restore checks out that branch | `20_branch_switch.txtar:25` |
| 452 | 20 | with its work | `20_branch_switch.txtar:26` |
| 462 | 21 | tab survives the agent exiting | `21_agent_exits.txtar:17` |
| 463 | 21 | workspace stays active | `21_agent_exits.txtar:18` |
| 465 | 21 | it's a shell in the workspace | `21_agent_exits.txtar:20` |
| 502 | 22 | save lists the panes running agents | `22_revive.txtar:36` |
| 503 | 22 | with each pane's conversation | `22_revive.txtar:37` |
| 504 | 22 | including under the tab wrapper | `22_revive.txtar:38` |
| 505 | 22 | without an id there, none is saved | `22_revive.txtar:39` |
| 506 | 22 | fx is recognized | `22_revive.txtar:40` |
| 507 | 22 | its start had no session id | `22_revive.txtar:41` |
| 508 | 22 | idle shells aren't listed | `22_revive.txtar:42` |
| 524 | 22 | restart sets the old list aside | `22_revive.txtar:52` |
| 526 | 22 | popup lists where Claude was | `22_revive.txtar:54` |
| 527 | 22 | popup flags itself as waiting | `22_revive.txtar:55` |
| 528 | 22 | including the workspace tab | `22_revive.txtar:56` |
| 530 | 22 | it resumes all three | `22_revive.txtar:58` |
| 532 | 22 | in the plain pane, in its folder | `22_revive.txtar:60` |
| 533 | 22 | the workspace tab continues latest | `22_revive.txtar:61` |
| 534 | 22 | fx continues its folder's latest | `22_revive.txtar:62` |
| 535 | 22 | the pending list is cleared | `22_revive.txtar:63` |
| 546 | 22 | a newer restart replaces a stale list | `22_revive.txtar:82` |
| 549 | 22 | declining explains how to resume | `22_revive.txtar:86` |
| 550 | 22 | declined list is kept | `22_revive.txtar:87` |
| 552 | 22 | a moved pane is skipped | `22_revive.txtar:89` |
| 553 | 22 | a busy pane is skipped | `22_revive.txtar:90` |
| 554 | 22 | nothing was typed into them | `22_revive.txtar:91` |
| 555 | 22 | tinyarms revive clears what it used | `22_revive.txtar:92` |
| 564 | 22 | a duplicate conversation opens once | `22_revive.txtar:103` |
| 566 | 22 | only one pane got it | `22_revive.txtar:105` |
| 594 | 23 | a PR URL creates a workspace | `23_pr_urls.txtar:35` |
| 595 | 23 | named after the PR's branch | `23_pr_urls.txtar:36` |
| 596 | 23 | on the PR's latest commit | `23_pr_urls.txtar:37` |
| 597 | 23 | tracking the PR branch for pushes | `23_pr_urls.txtar:38` |
| 598 | 23 | with the PR's changes | `23_pr_urls.txtar:39` |
| 599 | 23 | and the PR number remembered | `23_pr_urls.txtar:40` |
| 601 | 23 | the same PR again points to it | `23_pr_urls.txtar:42` |
| 602 | 23 | fork PRs are refused with a hint | `23_pr_urls.txtar:43` |
| 603 | 23 | an unknown repo says how to add it | `23_pr_urls.txtar:44` |
| 607 | 23 | the picker says PR URLs work | `23_pr_urls.txtar:49` |
| 609 | 23 | a pasted PR URL creates it | `23_pr_urls.txtar:51` |
| 610 | 23 | no name prompt for PRs | `23_pr_urls.txtar:52` |
| 615 | 23 | a PR URL as the name works too | `23_pr_urls.txtar:61` |
| 619 | 23 | but only for the repo picked | `23_pr_urls.txtar:67` |
| 622 | 23 | an archived PR workspace is restored | `23_pr_urls.txtar:71` |
| 626 | 23 | ready checkouts aren't workspaces | `01_new_restore.txtar:285` |
| 629 | 23 | repo rm removes its ready checkout | `01_new_restore.txtar:288` |
| 637 | 24 | archive refuses a detached HEAD | `24_archive_refuses.txtar:16` |
| 642 | 24 | and a merge in progress | `24_archive_refuses.txtar:22` |
| 646 | 24 | mid-rebase, it says rebase | `24_archive_refuses.txtar:28` |
| 649 | 24 | at rest on a branch, it archives | `24_archive_refuses.txtar:32` |
| 653 | 25 | forget needs a known name | `24_archive_refuses.txtar:36` |
| 655 | 25 | forget refuses an open workspace | `24_archive_refuses.txtar:38` |
| 657 | 25 | forget removes the record | `24_archive_refuses.txtar:40` |
| 658 | 25 | but keeps the branch | `24_archive_refuses.txtar:41` |
| 662 | 25 | a record without its branch goes | `24_archive_refuses.txtar:46` |
| 663 | 25 | and that is logged | `24_archive_refuses.txtar:47` |
| 668 | 26 | a failed New undoes itself | `26_new_undoes.txtar:11` |
| 669 | 26 | no folder left | `26_new_undoes.txtar:12` |
| 670 | 26 | the branch stays | `26_new_undoes.txtar:13` |
| 671 | 26 | no record left | `26_new_undoes.txtar:14` |
| 673 | 26 | so a retry works | `26_new_undoes.txtar:16` |
| 679 | 26 | Ctrl-C during New undoes it | `26_new_undoes.txtar:21` |
| 680 | 26 | no folder left after Ctrl-C | `26_new_undoes.txtar:22` |
| 681 | 26 | the branch stays after Ctrl-C | `26_new_undoes.txtar:23` |
| 689 | 27 | background calls pass --autostart=false | `27_no_autostart.txtar:16` |
| 692 | 27 | commands you run may start Rex | `27_no_autostart.txtar:19` |
| 697 | 27 | no sessions at all: nothing closed | `27_no_autostart.txtar:24` |
| 702 | 27 | a new server instance waits a round | `27_no_autostart.txtar:30` |
| 704 | 27 | then closed tabs are handled | `27_no_autostart.txtar:32` |
| 713 | 28 | both are in the picker, by key | `28_same_folder_name.txtar:17` |
| 715 | 28 | a shared folder name asks for a key | `28_same_folder_name.txtar:19` |
| 717 | 28 | same workspace name in each | `28_same_folder_name.txtar:22` |
| 718 | 28 | each with its own record | `28_same_folder_name.txtar:23` |
| 719 | 28 | in separate sessions | `28_same_folder_name.txtar:26` |
| 720 | 28 | labeled by key when names clash | `28_same_folder_name.txtar:27` |
| 722 | 28 | each has its own ready checkout | `28_same_folder_name.txtar:30` |
| 724 | 28 | a name in two repos is ambiguous | `28_same_folder_name.txtar:31` |
| 726 | 28 | REPO-KEY/NAME picks one | `28_same_folder_name.txtar:33` |
| 728 | 28 | or run it from the folder | `28_same_folder_name.txtar:35` |
| 738 | 29 | -r is read as the session id | `29_agent_ids.txtar:25` |
| 745 | 29 | panes without an id each resume | `29_agent_ids.txtar:33` |
| 747 | 29 | each continuing its folder | `29_agent_ids.txtar:35` |
| 753 | 29 | an odd session id arrives as one word | `29_agent_ids.txtar:42` |
| 762 | 30 | a silent pane keeps its last entry | `29_agent_ids.txtar:51` |
| 772 | 31 | a stale pid file doesn't block watch | `31_stale_pid_file.txtar:15` |
| 773 | 31 | and its pid is left alone | `31_stale_pid_file.txtar:16` |
| 777 | 32 | help lists forget | `32_help.txtar:6` |
| 778 | 32 | help doesn't assume Claude | `32_help.txtar:8` |
| 787 | 33 | an idle tab ends in a clock | `33_idle_clock.txtar:17` |
| 789 | 33 | the clock isn't taken as a rename | `33_idle_clock.txtar:19` |
| 793 | 33 | an agent working clears it | `33_idle_clock.txtar:24` |
| 794 | 33 | and its time is kept | `33_idle_clock.txtar:25` |
| 806 | 33 | an idle agent leaves the clock | `33_idle_clock.txtar:33` |
| 811 | 33 | Claude opening a session doesn't clear it | `33_idle_clock.txtar:40` |
| 814 | 33 | a new Claude message clears it | `33_idle_clock.txtar:44` |
| 817 | 33 | a finished turn clears it | `33_idle_clock.txtar:56` |
| new | 33 | done alone doesn't clear it | `33_idle_clock.txtar:48` |
| new | 33 | the clock comes back | `33_idle_clock.txtar:60` |
| new | 33 | a changed file clears it | `33_idle_clock.txtar:65` |
| 828 | 34 | the prompt is the agent's one argument | `34_prompt.txtar:14` |
| 829 | 34 | and arrives exactly as given | `34_prompt.txtar:15` |
| 831 | 34 | an existing workspace refuses a prompt | `34_prompt.txtar:17` |
| 833 | 34 | a plain shell refuses a prompt | `34_prompt.txtar:19` |
| 875 | 35 | a running subagent gets a pane | `35_subagents.txtar:31` |
| 876 | 35 | it starts minimized | `35_subagents.txtar:32` |
| 877 | 35 | the agent's pane keeps focus | `35_subagents.txtar:33` |
| 879 | 35 | it shows the tool calls | `35_subagents.txtar:36` |
| 880 | 35 | but not Claude's task notices | `35_subagents.txtar:37` |
| 882 | 35 | a second one gets its own pane | `35_subagents.txtar:39` |
| 884 | 35 | one waiting on its own work stays | `35_subagents.txtar:42` |
| 886 | 35 | a task_status record doesn't end it | `35_subagents.txtar:45` |
| 888 | 35 | a finished subagent's pane closes | `35_subagents.txtar:47` |
| 891 | 35 | a resumed one gets a new pane | `35_subagents.txtar:51` |
| 893 | 35 | news in a queue record counts too | `35_subagents.txtar:53` |
| 895 | 35 | a pane you close stays closed | `35_subagents.txtar:56` |
| 897 | 35 | a foreground one gets a pane | `35_subagents.txtar:58` |
| 899 | 35 | and closes once it says finished | `35_subagents.txtar:60` |
| 901 | 35 | another one opens | `35_subagents.txtar:62` |
| 903 | 35 | panes close when Claude exits | `35_subagents.txtar:64` |
| 905 | 35 | an orphaned one gets no pane | `35_subagents.txtar:67` |
| 917 | 35 | an fx subagent gets a pane | `35_subagents.txtar:74` |
| 919 | 35 | it shows fx's tool calls | `35_subagents.txtar:77` |
| 921 | 35 | it closes when its turn is done | `35_subagents.txtar:79` |
| 923 | 35 | a new turn opens a new pane | `35_subagents.txtar:81` |
| 925 | 35 | and it closes when fx closes it | `35_subagents.txtar:83` |
| 928 | 35 | turning it off stops the process | `35_subagents.txtar:87` |
| 935 | end | no agents file starts a real agent | end of every script |
| 938 | end | no real agent runs in a test folder | end of every script |
| 946 | end | cleanup closed all repo sessions | `01_new_restore.txtar:298` |
