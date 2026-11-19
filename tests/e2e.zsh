#!/bin/zsh
# End-to-end test for tinyarms. It drives the interactive prompts in real Rex
# terminals, typing answers and reading the screen like a person would, against
# throwaway repos with a local "origin". Nothing outside a temp folder is touched.
#
#   zsh tests/e2e.zsh

emulate -L zsh
setopt no_unset pipe_fail

W=${0:A:h:h}/bin/tinyarms
T=$(mktemp -d /tmp/tinyarms-e2e.XXXX)
ENV=(TINYARMS_HOME=$T/ws TINYARMS_AGENTS_FILE=$T/agents.conf TINYARMS_CONFIRM_SECONDS=1 TINYARMS_ONLY_SESSIONS=tinyarms-test-snap GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=commit.gpgsign GIT_CONFIG_VALUE_0=false)
export $ENV
typeset -a TEST_SESSIONS
integer pass=0 fail=0
S="" B=""

mkrepo() { # name
  git init -q --bare -b main $T/origin-$1.git
  git clone -q $T/origin-$1.git $T/src/$1 2>/dev/null
  git -C $T/src/$1 commit -q --allow-empty -m init
  git -C $T/src/$1 push -q origin main
  git -C $T/src/$1 remote set-head origin main
}

# Start `tinyarms ui SUB` in its own Rex session (for New, Restore, Add Repo).
# Set RESULT to a file path to test the handoff to the palette action.
RESULT=""
ui() { # label cwd sub
  S=$(rex new "tinyarms-test-$1" -c "$2" --keep-open --json -- env $ENV WS_CWD=$2 WS_RESULT=$RESULT $W ui $3 | jq -r .session_id)
  TEST_SESSIONS+=$S
  B=$(rex block ls -s $S --json | jq -r '.blocks[0].block_id')
}

# Start `tinyarms ui SUB` as a floating popup over a workspace's tab, exactly the
# way the palette action does.
popup() { # session window sub
  local args
  args=$(jq -n --arg w "$2" --arg cwd "$T" --argjson cmd "$(jq -nc --args '$ARGS.positional' -- env $ENV WS_CWD=$T WS_SESSION=$1 WS_WINDOW=$2 $W ui $3)" \
    '{window_id:$w, bounds:[0.15,0.15,0.7,0.6], focus:true, layout:{block:{flavor:"com.superlogical.terminal.shell", options:{cwd:$cwd, command:$cmd}}}}')
  S=$1
  B=$(rex api call -s $1 session.new_layer "$args" | jq -r '.block_ids[0]')
}

screen() { rex capture -s $S -b $B --trim --unwrap 2>/dev/null }
type_line() { rex send -s $S -b $B -- "$1"$'\r' }
# Pick in an fzf list: type a filter (if any), give fzf a moment to apply it,
# then press Enter. A person never types and presses Enter in the same instant.
pick() { [[ -n ${1:-} ]] && rex send -s $S -b $B -- "$1"; sleep 0.6; rex send -s $S -b $B -- $'\r' }

expect() { # text [seconds]
  local i
  for i in {1..$(( ${2:-15} * 4 ))}; do
    screen | grep -qF -- "$1" && return 0
    sleep 0.25
  done
  print -- "    expected to see: $1\n    screen was:"; screen | sed 's/^/      | /'
  return 1
}

check() { # name command...
  local name=$1; shift
  if "$@"; then (( pass++ )); print -- "  ok    $name"; else (( fail++ )); print -- "  FAIL  $name"; fi
}

st() { jq -r ".$2 // empty" $T/ws/.tinyarms/$1.json }
session_alive() { [[ -n ${1:-} ]] && rex ls --json | jq -e --arg id "$1" '.sessions[]? | select(.session_id == $id)' >/dev/null }
session_label() { rex ls --json | jq -r --arg id "$1" '.sessions[]? | select(.session_id == $id) | .label' }
window_label() { rex window ls -s "$1" --json 2>/dev/null | jq -r --arg id "$2" '.windows[]? | select(.window_id == $id) | .label' }
window_alive() { [[ -n $(window_label "$1" "$2") ]] }
window_count() { rex window ls -s "$1" --json 2>/dev/null | jq '.windows | length' }
wait_gone() { local i; for i in {1..40}; do "$@" || return 0; sleep 0.25; done; return 1 }
spare_ok() { [[ -f $T/ws/.spares/$1/.git && ! -e $T/ws/.spares/$1.building ]] }
wait_spare() { local i; for i in {1..120}; do spare_ok $1 && return 0; sleep 0.25; done; return 1 }
push_commit() { # repo msg: a new commit on origin/main, made from a scratch clone
  git clone -q $T/origin-$1.git $T/scratch-$1 2>/dev/null
  print -- $2 > $T/scratch-$1/$2.txt
  git -C $T/scratch-$1 add -A && git -C $T/scratch-$1 commit -q -m $2 && git -C $T/scratch-$1 push -q origin main
  git -C $T/scratch-$1 rev-parse HEAD
  rm -rf -- $T/scratch-$1
}
no_bad_output() { ! screen | grep -qE 'r=/|fatal:|unrecognized|no such|parameter not set' }

mkdir -p $T/src
print -r -- "Shell | zsh | | " > $T/agents.conf   # one agent: New skips the picker
mkrepo alpha; mkrepo beta; mkrepo gamma
$W events >/dev/null 2>&1 &   # follow Rex's close events, as workspaces.lua does
EVENTS=$!
print "tinyarms e2e in $T"

# 1. Empty picker: type a folder path, then a name with spaces and capitals.
ui t1 $T new
check "empty picker asks for a folder"      expect "No repos in the picker yet."
type_line "$T/src/alpha"
check "path adds repo and asks for name"    expect "Workspace name, branch or PR URL for alpha:"
type_line "First One"
check "workspace created with slug name"    expect "Created first-one from origin/main"
check "no stray output"                     no_bad_output
check "state is active"                     test "$(st alpha--first-one status)" = active
check "worktree exists"                     test -d $T/ws/alpha/first-one
ALPHA=$(st alpha--first-one session_id)
check "repo session labeled alpha"          test "$(session_label $ALPHA)" = alpha
check "tab labeled first-one"               test "$(window_label $ALPHA $(st alpha--first-one window_id))" = "⎇ first-one"

$W repo add $T/src/beta 2>/dev/null

check "ready checkout gets built"           wait_spare alpha
TIP=$(push_commit alpha after-spare)

# 2. The reported bug: a filter that matches nothing, then Enter for the default.
ui t2 $T new
check "picker lists repos"                  expect "New workspace: pick a repo"
pick "on-call"
check "no-match filter re-prompts"          expect "Nothing matches 'on-call'"
pick ""
check "Enter picks the first repo"          expect "Workspace name, branch or PR URL for alpha:"
type_line "on-call"
check "workspace created after re-prompt"   expect "Created on-call from origin/main"
check "uses the ready checkout"             expect "Switching the ready checkout to origin/main"
check "fast-forwarded to the new tip"       test "$(git -C $T/ws/alpha/on-call rev-parse HEAD)" = $TIP
check "new commit's file is there"          test -f $T/ws/alpha/on-call/after-spare.txt
check "on its own branch"                   test "$(git -C $T/ws/alpha/on-call branch --show-current)" = on-call
check "branch doesn't track main"           eval '! git -C $T/ws/alpha/on-call rev-parse --quiet --verify @{u} >/dev/null 2>&1'
check "working tree is clean"               test -z "$(git -C $T/ws/alpha/on-call status --porcelain)"
check "ready checkout rebuilt"              wait_spare alpha
check "no stray output"                     no_bad_output
check "same repo, same session"             test "$(st alpha--on-call session_id)" = $ALPHA
check "alpha session has 2 tabs"            test "$(window_count $ALPHA)" = 2

# 3. A filter that matches one repo.
ui t3 $T new
expect "New workspace: pick a repo" >/dev/null; pick "bet"
check "filter selects beta"                 expect "Workspace name, branch or PR URL for beta:"
type_line "b1"
check "created b1"                          expect "Created b1"
rex kill $S >/dev/null 2>&1   # close the popup's terminal at once, like the real popup
check "rebuild survives the popup closing"  wait_spare beta
BETA=$(st beta--b1 session_id)
check "beta gets its own session"           test -n "$BETA" -a "$BETA" != "$ALPHA"
check "beta session labeled beta"           test "$(session_label $BETA)" = beta

# 3b. Handoff to the palette action: the popup reports the tab it created, and
#     `tinyarms await` (what the action runs) returns it.
mkdir -p $T/results
RESULT=$T/results/h1.json
$W await $RESULT > $T/results/h1.out &
AWAIT=$!
ui t3b $T new
expect "New workspace: pick a repo" >/dev/null; pick "beta"
expect "Workspace name, branch or PR URL for beta:" >/dev/null; type_line "handoff"
check "created handoff"                     expect "Created handoff"
check "popup says how to jump there"       expect "To go there, press ctrl+cmd+g"
wait $AWAIT
check "await returns the new tab"           test "$(jq -r .window_id $T/results/h1.out)" = "$(st beta--handoff window_id)"
check "await returns its session"           test "$(jq -r .session_id $T/results/h1.out)" = $BETA
check "await removes the handoff file"      test ! -e $RESULT
RESULT=$T/results/h2.json
ui t3c $T new
expect "New workspace: pick a repo" >/dev/null
rex send-key -s $S -b $B ctrl+c
for i in {1..40}; do [[ -f $RESULT ]] && break; sleep 0.25; done
check "cancel hands over nothing"           test "$(cat $RESULT 2>/dev/null)" = "{}"
RESULT=""

# 4. Pick by number. The ready checkout is marked as still building, so New
#    has to fall back to a fresh checkout.
mkdir -p $T/ws/.spares/beta.building
ui t4 $T new
expect "New workspace: pick a repo" >/dev/null; rex send-key -s $S -b $B down; pick ""
check "arrow down selects beta"               expect "Workspace name, branch or PR URL for beta:"
type_line "b2"
check "created b2 in beta session"          expect "Created b2"
check "b2 shares beta session"              test "$(st beta--b2 session_id)" = $BETA
check "falls back to a fresh checkout"      eval 'screen | grep -qF "Checking out a fresh copy"'
check "fresh checkout is at origin/main"    test "$(git -C $T/ws/beta/b2 rev-parse HEAD)" = "$(git -C $T/src/beta rev-parse origin/main)"
rmdir $T/ws/.spares/beta.building

# 5. The focused pane's repo comes first.
ui t5 $T/src/beta new
check "cwd repo is the default"             expect "▶ beta"
pick ""
expect "Workspace name, branch or PR URL for beta:" >/dev/null; type_line "b3"
check "created b3"                          expect "Created b3"

# 6. Errors keep the popup open with a clear message.
ui t6 $T new
expect "New workspace: pick a repo" >/dev/null; pick "alpha"
expect "Workspace name, branch or PR URL for alpha:" >/dev/null; type_line "first-one"
check "an open workspace's branch points to it" expect "already open as 'first-one'"
ui t6b $T new
expect "New workspace: pick a repo" >/dev/null; pick "alpha"
expect "Workspace name, branch or PR URL for alpha:" >/dev/null; type_line "bad..name"
check "an invalid name is refused"          expect "isn't a valid branch name"
check "popup waits for Enter on error"      expect "Press Enter to close."

# 6c. Existing branches open as they are: local, or only on origin. New names
#     with a slash become a branch with the slash and a workspace without it.
git -C $T/src/alpha branch -q local-only origin/main
ui t6c $T new
expect "New workspace: pick a repo" >/dev/null; pick "alpha"
expect "Workspace name, branch or PR URL for alpha:" >/dev/null; type_line "local-only"
check "a local branch opens as is"          expect "Created local-only on local-only"
REMOTE_TIP=$(push_commit beta remote-feature-commit)
git clone -q $T/origin-beta.git $T/scratch-rf 2>/dev/null; git -C $T/scratch-rf switch -q -c team/remote-feature; print x > $T/scratch-rf/rf.txt
git -C $T/scratch-rf add -A; git -C $T/scratch-rf commit -qm rf; git -C $T/scratch-rf push -q origin team/remote-feature
RF_TIP=$(git -C $T/scratch-rf rev-parse HEAD)
ui t6d $T new
expect "New workspace: pick a repo" >/dev/null; pick "beta"
expect "Workspace name, branch or PR URL for beta:" >/dev/null; type_line "team/remote-feature"
check "a branch only on origin opens"       expect "Created team-remote-feature on team/remote-feature"
check "at origin's commit"                  test "$(git -C $T/ws/beta/team-remote-feature rev-parse HEAD)" = $RF_TIP
check "tracking it for pushes"              test "$(git -C $T/ws/beta/team-remote-feature rev-parse --abbrev-ref @{u})" = origin/team/remote-feature
ui t6e $T new
expect "New workspace: pick a repo" >/dev/null; pick "beta"
expect "Workspace name, branch or PR URL for beta:" >/dev/null; type_line "my/new-thing"
check "a new name with a slash works"       expect "Created my-new-thing from origin/main"
check "keeping the slash in the branch"     test "$(git -C $T/ws/beta/my-new-thing branch --show-current)" = my/new-thing
for w in local-only team-remote-feature my-new-thing; do $W archive $w --yes >/dev/null 2>&1; done
ui t7 $T new
expect "New workspace: pick a repo" >/dev/null; pick "alpha"
expect "Workspace name, branch or PR URL for alpha:" >/dev/null; type_line ""
check "empty name is refused"               expect "a name is required"

# 7. A path typed at a non-empty picker adds that repo.
ui t8 $T new
expect "New workspace: pick a repo" >/dev/null; pick "$T/src/gamma"
check "path at picker adds gamma"           expect "Workspace name, branch or PR URL for gamma:"
type_line "g1"
check "created g1"                          expect "Created g1"

# 8. Archive from the popup over a tab, with unsaved work: decline, then accept.
#    alpha has another tab, so only this tab closes.
WID=$(st alpha--first-one window_id)
print hello > $T/ws/alpha/first-one/f.txt
popup $ALPHA $WID archive
check "archive finds the tab's workspace"   expect "Archiving 'first-one'"
check "archive lists unsaved work"          expect "Uncommitted changes:"
type_line "n"
check "declining keeps it"                  expect "Not archived."
check "still active"                        test "$(st alpha--first-one status)" = active
popup $ALPHA $WID archive
expect "[y/N]" >/dev/null; type_line "y"
check "tab closed"                          wait_gone window_alive $ALPHA $WID
check "alpha session stays (has on-call)"   session_alive $ALPHA
check "on-call tab untouched"               window_alive $ALPHA $(st alpha--on-call window_id)
check "state archived"                      test "$(st alpha--first-one status)" = archived
check "worktree removed"                    test ! -e $T/ws/alpha/first-one
check "WIP commit on branch"                eval 'git -C $T/src/alpha log -1 --format=%s first-one | grep -q "WIP: archived by tinyarms"'

# 9. Restore from the list: comes back as a tab in the alpha session.
RESULT=$T/results/h3.json
ui t9 $T restore
check "restore lists archived"              expect "first-one"
pick ""
check "restored"                            expect "Restored 'first-one'"
check "restore uses the ready checkout"     expect "Switching the ready checkout to first-one"
check "restored on its branch"              test "$(git -C $T/ws/alpha/first-one branch --show-current)" = first-one
check "state active again"                  test "$(st alpha--first-one status)" = active
check "work is back"                        test -f $T/ws/alpha/first-one/f.txt
check "restored into alpha session"         test "$(st alpha--first-one session_id)" = $ALPHA
check "restored tab is labeled"             test "$(window_label $ALPHA $(st alpha--first-one window_id))" = "⎇ first-one"
for i in {1..20}; do [[ -f $RESULT ]] && break; sleep 0.25; done
check "restore hands over its tab"          test "$(jq -r .window_id $RESULT 2>/dev/null)" = "$(st alpha--first-one window_id)"
RESULT=""

# 10. Archiving the last tab of a repo closes the repo's session.
GAMMA=$(st gamma--g1 session_id)
popup $GAMMA $(st gamma--g1 window_id) archive
check "last tab closes the repo session"    wait_gone session_alive $GAMMA
check "clean archive needs no prompt"       test "$(st gamma--g1 status)" = archived
ui t10 $T restore
expect "Restore which" >/dev/null; pick ""
check "restore reopens a gamma session"     expect "Restored 'g1'"
check "new gamma session labeled gamma"     test "$(session_label $(st gamma--g1 session_id))" = gamma

# 11. Add Repo from the palette, defaulting to the focused pane's repo.
mkrepo delta
ui t11 $T/src/delta add-repo
check "suggests the pane's repo"            expect "Enter = "
type_line ""
check "delta added"                         expect "Repos in the picker:"
check "delta in list"                       eval '$W repo ls | grep -q "^delta "'

# 12. Label refresh puts tab and session names back.
rex window rename -s $BETA $(st beta--b2 window_id) "renamed" >/dev/null
rex session rename $BETA "renamed-session" >/dev/null
$W refresh
check "a rename in Rex sticks"              test "$(window_label $BETA $(st beta--b2 window_id))" = "⎇ renamed"
check "as the display name"                 test "$(st beta--b2 display)" = renamed
check "refresh restores session label"      test "$(session_label $BETA)" = beta
# Rex starts background processes without rex on their PATH; tinyarms must cope.
rex window rename -s $BETA $(st beta--b2 window_id) "renamed-again" >/dev/null
env -u TINYARMS_REX PATH=/usr/bin:/bin:/usr/sbin:/sbin $W refresh
check "refresh works without rex on PATH"   test "$(window_label $BETA $(st beta--b2 window_id))" = "⎇ renamed-again"
check "list shows the display name"         eval '[[ $($W list) == *"b2 (renamed-again)"* ]]'
$W archive b2 --yes >/dev/null 2>&1; $W restore b2 >/dev/null 2>&1
check "restore keeps the display name"      test "$(window_label $(st beta--b2 session_id) $(st beta--b2 window_id))" = "⎇ renamed-again"

# 13. A workspace from before grouping (its own session, no tab id) is adopted.
git -C $T/src/delta worktree add -q --no-track -b legacy $T/ws/delta/legacy origin/main
LEGACY=$(rex new legacy -c $T/ws/delta/legacy --json -- zsh | jq -r .session_id)
jq -n --arg sid $LEGACY --arg repo $T/src/delta --arg path $T/ws/delta/legacy \
  '{name:"legacy", repo:$repo, path:$path, branch:"legacy", base:"main", session_id:$sid, status:"active", created_at:"2026-11-05T00:00:00Z", archived_at:null}' \
  > $T/ws/.tinyarms/delta--legacy.json
$W list >/dev/null
check "legacy session becomes repo session" test "$(session_label $LEGACY)" = delta
check "legacy tab labeled with its name"    test "$(window_label $LEGACY $(st delta--legacy window_id))" = "⎇ legacy"
ui t13 $T new
expect "New workspace: pick a repo" >/dev/null; pick "delta"
expect "Workspace name, branch or PR URL for delta:" >/dev/null; type_line "d2"
check "new delta workspace joins it"        expect "Created d2"
check "d2 is in the legacy session"         test "$(st delta--d2 session_id)" = $LEGACY

# 14. Closing tabs outside Archive (the tab's close button, Claude exiting).
mkrepo eps; $W repo add $T/src/eps 2>/dev/null; wait_spare eps
$W new eps clean1 >/dev/null 2>&1; $W new eps dirty1 >/dev/null 2>&1; $W new eps keep1 >/dev/null 2>&1
EPS=$(st eps--clean1 session_id)
check "check-close: clean tab may close"    eval '$W check-close $(st eps--clean1 window_id) >/dev/null'
print wip > $T/ws/eps/dirty1/wip.txt
check "check-close: dirty tab is refused"   eval '$W check-close $(st eps--dirty1 window_id) >/dev/null; [[ $? == 3 ]]'
check "check-close: other tabs may close"   eval '$W check-close window:not-a-workspace >/dev/null'
wait_status() { local i; for i in {1..40}; do [[ $(st $1 status) == $2 ]] && return 0; sleep 0.25; done; return 1 }
rex window close -s $EPS $(st eps--clean1 window_id) >/dev/null
check "closing a clean tab archives it"     wait_status eps--clean1 archived
check "its worktree is removed"             test ! -e $T/ws/eps/clean1
DWID=$(st eps--dirty1 window_id)
rex window close -s $EPS $DWID >/dev/null
check "closing a dirty tab marks it closed" wait_status eps--dirty1 closed
check "its unsaved work stays on disk"      test -f $T/ws/eps/dirty1/wip.txt
check "repo session stays (keep1 open)"     session_alive $EPS
ui t14 $T restore
check "restore lists it as closed"          expect "closed with unsaved work"
pick ""
check "restore reopens the closed one"      expect "Restored 'dirty1'"
check "unsaved work is still there"         test -f $T/ws/eps/dirty1/wip.txt
check "it's active again"                   test "$(st eps--dirty1 status)" = active
check "in a new tab"                        window_alive $EPS $(st eps--dirty1 window_id)

# 15. The popup shown instead of closing a dirty tab: the Archive prompt.
popup $EPS $(st eps--dirty1 window_id) close-guard
check "refusal explains itself"             expect "its tab wasn't closed"
check "and offers to archive"               expect "[y/N]"
type_line "n"
check "answering no keeps it"               expect "Not archived."
check "tab still open"                      window_alive $EPS $(st eps--dirty1 window_id)

# 16. Closing a repo's last tabs closes the repo session; archive works on closed.
rex window close -s $EPS $(st eps--keep1 window_id) >/dev/null
wait_status eps--keep1 archived
rex window close -s $EPS $(st eps--dirty1 window_id) >/dev/null
check "last tab closed: dirty one is kept"  wait_status eps--dirty1 closed
check "empty repo session is closed"        wait_gone session_alive $EPS
check "archive works on a closed one"       eval '$W archive dirty1 --yes >/dev/null 2>&1 && [[ $(st eps--dirty1 status) == archived ]]'
check "with a WIP commit"                   eval 'git -C $T/src/eps log -1 --format=%s dirty1 | grep -q "WIP: archived by tinyarms"'

# 17. Fail-safe: any doubt keeps the folder. Stop the event follower so only
#     the reconcile runs below act.
kill $EVENTS 2>/dev/null; pkill -f "rex do $T/ws/.tinyarms/events.lua" 2>/dev/null; sleep 1
mkdir -p $T/stub
print -l '#!/bin/sh' 'exit 1' > $T/stub/fail; chmod +x $T/stub/fail
print -l '#!/bin/sh' 'echo "{}"' > $T/stub/garbage; chmod +x $T/stub/garbage
mkrepo zeta; $W repo add $T/src/zeta 2>/dev/null; wait_spare zeta
for n in z1 z2 z3 z4 zkeep; do $W new zeta $n >/dev/null 2>&1; done
ZETA=$(st zeta--z1 session_id)
for n in z1 z2; do rex window close -s $ZETA $(st zeta--$n window_id) >/dev/null; done
TINYARMS_REX=$T/stub/fail $W reconcile
check "rex failing: nothing archived"       eval '[[ $(st zeta--z1 status) == active && -d $T/ws/zeta/z1 ]]'
TINYARMS_REX=$T/stub/garbage $W reconcile
check "rex garbage: nothing archived"       eval '[[ $(st zeta--z1 status) == active && -d $T/ws/zeta/z1 ]]'
( cd $T/ws/zeta/z2 && exec sleep 120 ) & BUSY=$!
sleep 0.5
TINYARMS_GIT=$T/stub/fail $W reconcile >/dev/null
check "git failing: folder kept"            eval '[[ $(st zeta--z1 status) == closed && -d $T/ws/zeta/z1 ]]'
check "folder in use: kept"                 eval '[[ $(st zeta--z2 status) == closed && -d $T/ws/zeta/z2 ]]'
check "decisions are logged"                eval 'grep -q "z2: tab closed; folder kept (in use: busy" $T/ws/.tinyarms/reconcile.log'
kill $BUSY 2>/dev/null
rex window close -s $ZETA $(st zeta--z3 window_id) >/dev/null
check "open tab is never touched"           eval '[[ $(st zeta--zkeep status) == active && -d $T/ws/zeta/zkeep ]]'
$W reconcile >/dev/null
check "clean, idle, gone: archived"         eval '[[ $(st zeta--z3 status) == archived && ! -e $T/ws/zeta/z3 ]]'
check "open tab still untouched"            eval '[[ $(st zeta--zkeep status) == active && -d $T/ws/zeta/zkeep ]]'
print x > $T/ws/zeta/zkeep/x.txt
TINYARMS_GIT=$T/stub/fail $W check-close $(st zeta--zkeep window_id) >/dev/null
check "close guard refuses when git fails"  test $? = 3

# 18. With no event follower, the watcher's rounds still archive a closed tab.
TINYARMS_REFRESH_SECONDS=2 $W watch >/dev/null 2>&1 & WATCH=$!
sleep 1; pkill -f "rex do $T/ws/.tinyarms/events.lua" 2>/dev/null   # watch starts a follower; stop it
rex window close -s $ZETA $(st zeta--z4 window_id) >/dev/null
for i in {1..60}; do [[ $(st zeta--z4 status) == archived ]] && break; sleep 0.5; done
check "watcher alone archives a closed tab" test "$(st zeta--z4 status)" = archived
kill $WATCH 2>/dev/null; pkill -f "tinyarms watch" -P $$ 2>/dev/null

# 19. Picking the agent at New, and Restore bringing it back. A stand-in
#     "claude" records the arguments it was started with.
mkdir -p $T/agentbin
print -l '#!/bin/sh' "echo \"\$*\" > $T/agent-args" 'exec sleep 300' > $T/agentbin/claude
chmod +x $T/agentbin/claude
agent_args() { local i; for i in {1..40}; do [[ -f $T/agent-args ]] && { cat $T/agent-args; return }; sleep 0.25; done; print "(agent never started)" }
print -l "Claude Code | $T/agentbin/claude | $T/agentbin/claude --resume {id} | $T/agentbin/claude --continue" \
         "Plain shell |  |  | " > $T/agents-two.conf
mkrepo eta; $W repo add $T/src/eta 2>/dev/null; wait_spare eta
ENV_SAVED=( $ENV ); ENV=( ${ENV:#TINYARMS_AGENTS_FILE=*} TINYARMS_AGENTS_FILE=$T/agents-two.conf )
rm -f $T/agent-args
ui t19 $T new
expect "New workspace: pick a repo" >/dev/null; pick "^eta"   # not beta
expect "Workspace name, branch or PR URL for eta:" >/dev/null; type_line "w1"
check "New asks which agent"                expect "Agent for this workspace"
check "and lists the configured ones"       expect "Plain shell"
pick ""
check "the first is the default"            expect "Created w1"
check "the agent is remembered"             test "$(st eta--w1 agent)" = "Claude Code"
check "it starts fresh"                     test "$(agent_args)" = ""
TINYARMS_AGENTS_FILE=$T/agents-two.conf $W new eta w2 --agent "Plain shell" >/dev/null 2>&1
check "--agent picks one without asking"    test "$(st eta--w2 agent)" = "Plain shell"
W2B=$(rex window ls -s $(st eta--w2 session_id) --json | jq -r --arg w $(st eta--w2 window_id) '.windows[] | select(.window_id==$w) | .focused_block_id')
w2_prog() { rex block call -s $(st eta--w2 session_id) -b $W2B process "{}" | jq -r '.foreground.argv0 | split("/") | last | ltrimstr("-")' }
for i in {1..40}; do [[ $(w2_prog) == zsh ]] && break; sleep 0.25; done   # the wrapper hands over to the login shell
check "a plain shell agent opens a shell"   test "$(w2_prog)" = zsh
check "an unknown agent is refused"         eval '! TINYARMS_AGENTS_FILE=$T/agents-two.conf $W new eta w3 --agent Nope >/dev/null 2>&1'
TINYARMS_AGENTS_FILE=$T/agents-two.conf $W archive w1 --yes >/dev/null 2>&1
rm -f $T/agent-args
TINYARMS_AGENTS_FILE=$T/agents-two.conf $W restore w1 >/dev/null 2>&1
check "restore continues the folder's latest" test "$(agent_args)" = "--continue"
TINYARMS_AGENTS_FILE=$T/agents-two.conf $W archive w1 --yes >/dev/null 2>&1
TINYARMS_AGENTS_FILE=$T/agents-two.conf $W archive w2 --yes >/dev/null 2>&1
ENV=( $ENV_SAVED )

# 20. Agents switch branches. The PR badge, Archive and Restore follow the
#     folder's current branch, not the name given at New.
mkrepo theta; $W repo add $T/src/theta 2>/dev/null; wait_spare theta
$W new theta t1 >/dev/null 2>&1
git -C $T/ws/theta/t1 switch -q -c agent-branch
print -l '#!/bin/sh' '[ "$3" = agent-branch ] && echo '"'"'{"number":7,"state":"OPEN","isDraft":false}'"'"' && exit 0' 'exit 1' > $T/stub/gh; chmod +x $T/stub/gh
THETA=$(st theta--t1 session_id)
TINYARMS_GH=$T/stub/gh $W refresh
check "badge uses the current branch"       test "$(window_label $THETA $(st theta--t1 window_id))" = "⎇ t1 · PR#7 open"
print work > $T/ws/theta/t1/work.txt; git -C $T/ws/theta/t1 add -A; git -C $T/ws/theta/t1 commit -qm work
$W archive t1 --yes >/dev/null 2>&1
check "archive records the current branch"  test "$(st theta--t1 branch)" = agent-branch
$W restore t1 >/dev/null 2>&1
check "restore checks out that branch"      test "$(git -C $T/ws/theta/t1 branch --show-current)" = agent-branch
check "with its work"                       test -f $T/ws/theta/t1/work.txt
$W archive t1 --yes >/dev/null 2>&1

# 21. When the agent exits (Ctrl-C, /exit, a crash), the tab stays open with a
#     shell in the workspace; only the user closes it.
mkrepo iota; $W repo add $T/src/iota 2>/dev/null; wait_spare iota
print -r -- "Quitter | true | | " > $T/agents-quit.conf   # "true" exits at once
TINYARMS_AGENTS_FILE=$T/agents-quit.conf $W new iota quits >/dev/null 2>&1
sleep 3
IOTA=$(st iota--quits session_id)
check "tab survives the agent exiting"      window_alive $IOTA $(st iota--quits window_id)
check "workspace stays active"              test "$(st iota--quits status)" = active
IB=$(rex window ls -s $IOTA --json | jq -r --arg w $(st iota--quits window_id) '.windows[] | select(.window_id==$w) | .focused_block_id')
check "it's a shell in the workspace"       eval '[[ $(rex block call -s $IOTA -b $IB process "{}" | jq -r .foreground.cwd) == *"/ws/iota/quits" ]]'
$W archive quits --yes >/dev/null 2>&1

# 22. Resuming Claude after a (simulated) server restart. Rex brings panes
#     back itself, as shells in their folders; tinyarms resumes Claude in them.
# Stop every background process this test started, so none saves behind the
# test's back.
kill $(<$T/ws/.tinyarms/events.pid) 2>/dev/null; pkill -f "rex do $T/ws/.tinyarms/events.lua" 2>/dev/null; sleep 0.5
# A stand-in that looks exactly like Claude from outside: the pane's process
# is named claude and carries the same arguments. It logs its folder and
# arguments, then waits.
mkdir -p $T/agentbin2
print -l '#!/bin/zsh' "print -r -- \"\${PWD:A}|\$*\" >> $T/agent-log" 'exec -a claude /usr/bin/perl -e "sleep" -- "$@"' > $T/agentbin2/claude
chmod +x $T/agentbin2/claude
STUB=$T/agentbin2/claude
# A stand-in fx: answers `fx sessions --all --json` like the real one, and
# otherwise looks like fx running (logs its folder and arguments, then waits).
mkdir -p $T/fxbin
print -l '#!/bin/zsh' "print -r -- \"fx|\${PWD:A}|\$*\" >> $T/agent-log" 'exec -a fx /usr/bin/perl -e "sleep" -- "$@"' > $T/fxbin/fx
chmod +x $T/fxbin/fx
FXSTUB=$T/fxbin/fx
print -l "Claude Code | $STUB | $STUB --resume {id} | $STUB --continue" \
         "fx | $FXSTUB | $FXSTUB session resume {id} | $FXSTUB session resume last" > $T/agents-snap.conf
export TINYARMS_AGENTS_FILE=$T/agents-snap.conf
SNAPREPO=tinyarms-test-snap-repo
mkrepo $SNAPREPO; $W repo add $T/src/$SNAPREPO 2>/dev/null; wait_spare $SNAPREPO
$W new $SNAPREPO wsx --agent "Claude Code" >/dev/null 2>&1
# A plain session: one pane running Claude from its shell, one idle shell.
PLAIN=$(rex new tinyarms-test-snap-plain -c $T/src/alpha --json | jq -r .session_id)
PB=$(rex block ls -s $PLAIN --json | jq -r '.blocks[0].block_id')
IDLE=$(rex split -s $PLAIN -b $PB --split=right --focus=false --json | jq -r '.block_ids[0]')
FXB=$(rex split -s $PLAIN -b $PB --split=below --focus=false --json | jq -r '.block_ids[0]')
sleep 1; rex send -s $PLAIN -b $PB -- "$STUB --resume conv-plain"$'\r'
rex send -s $PLAIN -b $FXB -- "cd $T/src/beta && $FXSTUB --resume"$'\r'
sleep 2
$W snapshot
SNAP=$T/ws/.tinyarms/snapshot.json
check "save lists the panes running agents" test "$(jq '.panes | length' $SNAP)" = 3
check "with each pane's conversation"       eval '[[ $(jq -r ".panes[] | select(.block_id==\"$PB\") | .conversation" $SNAP) == conv-plain ]]'
check "including under the tab wrapper"     eval '[[ $(jq -r ".panes[] | select(.where==\"$SNAPREPO / wsx\") | .agent" $SNAP) == "Claude Code" ]]'
check "without an id there, none is saved"  eval '[[ $(jq -r ".panes[] | select(.where==\"$SNAPREPO / wsx\") | .conversation" $SNAP) == null ]]'
check "fx is recognized"                    eval '[[ $(jq -r ".panes[] | select(.block_id==\"$FXB\") | .agent" $SNAP) == fx ]]'
check "its start had no session id"        eval '[[ $(jq -r ".panes[] | select(.block_id==\"$FXB\") | .conversation" $SNAP) == null ]]'
check "idle shells aren't listed"           eval '! jq -e ".panes[] | select(.block_id==\"$IDLE\")" $SNAP >/dev/null'

# A restart leaves the same panes as shells: stop the stand-ins.
simulate_restart() {
  pkill -f "(claude|fx) -e sleep" 2>/dev/null   # only the stand-ins have these arguments
  sleep 1
  jq '.instance = "an-older-server"' $SNAP > $SNAP.x && mv $SNAP.x $SNAP
  : > $T/agent-log
}
revive_popup() {
  HOST=$(rex new tinyarms-test-host --json | jq -r .session_id); TEST_SESSIONS+=$HOST; sleep 1
  TINYARMS_PROMPT_SESSION=$HOST $W revive-prompt
  S=$HOST; B=$(rex block ls -s $HOST --json | jq -r '.blocks[] | select(.label == "tinyarms revive") | .block_id')
}
simulate_restart
$W snapshot   # the first save on the "new" server notices the restart
check "restart sets the old list aside"     test -f $T/ws/.tinyarms/revive.json
revive_popup
check "popup lists where Claude was"        expect "tinyarms-test-snap-plain / "
check "popup flags itself as waiting"       eval '[[ $(rex block call -s $S -b $B program_status "{}" | jq -r "[.records[] | select(.state == \"blocked\")] | length") -ge 1 ]]'
check "including the workspace tab"         expect "$SNAPREPO / wsx"
type_line "y"
check "it resumes all three"                expect "Resumed 3 of 3."
for i in {1..20}; do [[ $(wc -l < $T/agent-log 2>/dev/null) -ge 3 ]] && break; sleep 0.5; done
check "in the plain pane, in its folder"    eval 'grep -q "/src/alpha|--resume conv-plain" $T/agent-log'
check "the workspace tab continues latest"  eval 'grep -q "$SNAPREPO/wsx|--continue" $T/agent-log'
check "fx continues its folder's latest"    eval 'grep -q "^fx|.*/src/beta|session resume last" $T/agent-log'
check "the pending list is cleared"         test ! -f $T/ws/.tinyarms/revive.json

# Safety: a pane in another folder, or busy, is skipped. Declining keeps the list.
$W snapshot; simulate_restart
rex send -s $PLAIN -b $PB -- "cd /"$'\r'            # the plain pane moved
WB=$(rex window ls -s $(st $SNAPREPO--wsx session_id) --json | jq -r --arg w $(st $SNAPREPO--wsx window_id) '.windows[] | select(.window_id==$w) | .focused_block_id')
rex send -s $(st $SNAPREPO--wsx session_id) -b $WB -- "sleep 300"$'\r'   # the workspace pane is busy
sleep 1
# A list still pending from an older restart is replaced by the newer one.
print -r -- '{"instance":"ancient","saved_at":"2026-01-01T00:00:00Z","panes":[{"where":"stale"}]}' > $T/ws/.tinyarms/revive.json
$W snapshot
check "a newer restart replaces a stale list" test "$(jq -r .instance $T/ws/.tinyarms/revive.json)" = an-older-server
revive_popup
expect "Resume Claude" >/dev/null; type_line "n"
check "declining explains how to resume"    expect "Run 'tinyarms revive'"
check "declined list is kept"               test -f $T/ws/.tinyarms/revive.declined.json
OUT=$($W revive 2>&1)
check "a moved pane is skipped"             eval '[[ $OUT == *"Skipped tinyarms-test-snap-plain / "*"different folder"* ]]'
check "a busy pane is skipped"              eval '[[ $OUT == *"Skipped $SNAPREPO / wsx: something is running"* ]]'
check "nothing was typed into them"         eval '! grep -qE "conv-plain|/wsx[|]" $T/agent-log'
check "tinyarms revive clears what it used"   test ! -f $T/ws/.tinyarms/revive.declined.json
rex send-key -s $(st $SNAPREPO--wsx session_id) -b $WB ctrl+c
# The same conversation listed for two panes is resumed only once.
pkill -f "claude -e sleep" 2>/dev/null; sleep 1; : > $T/agent-log
jq -n --arg s $PLAIN --arg b $PB --arg i $IDLE --arg cwd ${${T}:A}/src/alpha '{instance: "x", saved_at: "2026-01-01T00:00:00Z", panes: [
  {session_id: $s, block_id: $b, where: "first", cwd: $cwd, conversation: "conv-dup"},
  {session_id: $s, block_id: $i, where: "second", cwd: $cwd, conversation: "conv-dup"}]}' > $T/dup.json
rex send -s $PLAIN -b $IDLE -- "cd $T/src/alpha"$'\r'; rex send -s $PLAIN -b $PB -- "cd $T/src/alpha"$'\r'; sleep 1
OUT=$($W revive $T/dup.json 2>&1)
check "a duplicate conversation opens once" eval '[[ $OUT == *"Skipped second: that session is resumed in first."* ]]'
sleep 1
check "only one pane got it"                test "$(grep -c conv-dup $T/agent-log)" = 1
$W archive wsx --yes >/dev/null 2>&1
rex kill $PLAIN >/dev/null 2>&1

# 23. Workspaces from pull request URLs. The repo's origin looks like GitHub;
#     git sends that address to the local copy, and a stand-in gh answers.
mkrepo prrepo
git -C $T/src/prrepo config url."$T/origin-prrepo.git".insteadOf https://github.com/test-owner/prrepo.git
git -C $T/src/prrepo remote set-url origin https://github.com/test-owner/prrepo.git
git clone -q $T/origin-prrepo.git $T/pr-author 2>/dev/null
git -C $T/pr-author switch -q -c feat/pr-branch; print change > $T/pr-author/pr-file.txt
git -C $T/pr-author add -A; git -C $T/pr-author commit -qm "pr change"; git -C $T/pr-author push -q origin feat/pr-branch
git -C $T/pr-author switch -q -c other-pr main; print other > $T/pr-author/other.txt
git -C $T/pr-author add -A; git -C $T/pr-author commit -qm other; git -C $T/pr-author push -q origin other-pr
PRTIP=$(git -C $T/pr-author rev-parse feat/pr-branch)
mkdir -p $T/ghbin
print -l '#!/bin/zsh' \
  '[[ $1 == pr && $2 == view ]] || exit 1' \
  'case $3 in' \
  '  42) print -r -- '"'"'{"number":42,"title":"Add a thing","state":"OPEN","headRefName":"feat/pr-branch","baseRefName":"main","isCrossRepository":false}'"'"' ;;' \
  '  44) print -r -- '"'"'{"number":44,"title":"Other","state":"OPEN","headRefName":"other-pr","baseRefName":"main","isCrossRepository":false}'"'"' ;;' \
  '  43) print -r -- '"'"'{"number":43,"title":"From a fork","state":"OPEN","headRefName":"patch-1","baseRefName":"main","isCrossRepository":true}'"'"' ;;' \
  '  *) exit 1 ;;' \
  'esac' > $T/ghbin/gh
chmod +x $T/ghbin/gh
export TINYARMS_GH=$T/ghbin/gh
$W repo add $T/src/prrepo 2>/dev/null; wait_spare prrepo
OUT=$(TINYARMS_AGENTS_FILE=$T/agents.conf $W new https://github.com/test-owner/prrepo/pull/42 2>&1)
check "a PR URL creates a workspace"        eval '[[ $OUT == *"Created feat-pr-branch on feat/pr-branch (PR #42)"* ]]'
check "named after the PR's branch"         test "$(st prrepo--feat-pr-branch branch)" = feat/pr-branch
check "on the PR's latest commit"           test "$(git -C $T/ws/prrepo/feat-pr-branch rev-parse HEAD)" = $PRTIP
check "tracking the PR branch for pushes"   test "$(git -C $T/ws/prrepo/feat-pr-branch rev-parse --abbrev-ref @{u})" = origin/feat/pr-branch
check "with the PR's changes"               test -f $T/ws/prrepo/feat-pr-branch/pr-file.txt
check "and the PR number remembered"        test "$(st prrepo--feat-pr-branch pr)" = 42
OUT=$($W new https://github.com/test-owner/prrepo/pull/42/ 2>&1)
check "the same PR again points to it"      eval '[[ $OUT == *"already open as '"'"'feat-pr-branch'"'"'"* ]]'
check "fork PRs are refused with a hint"    eval '! OUT=$($W new https://github.com/test-owner/prrepo/pull/43 2>&1) && [[ $OUT == *"comes from a fork"* ]]'
check "an unknown repo says how to add it"  eval '! OUT=$($W new https://github.com/someone/else/pull/1 2>&1) && [[ $OUT == *"tinyarms repo add"* ]]'
ENV+=( TINYARMS_GH=$T/ghbin/gh )   # the popup gets only what the test passes it
ui t23 $T new
expect "New workspace: pick a repo" >/dev/null
check "the picker says PR URLs work"        expect "paste a PR URL"
pick "https://github.com/test-owner/prrepo/pull/44"
check "a pasted PR URL creates it"          expect "Created other-pr on other-pr (PR #44)"
check "no name prompt for PRs"              eval '! screen | grep -q "Workspace name for"'
$W archive other-pr --yes >/dev/null 2>&1
ui t23b $T new
expect "New workspace: pick a repo" >/dev/null; pick "^prrepo"   # not tinyarms-test-snap-repo
expect "Workspace name, branch or PR URL for prrepo:" >/dev/null; type_line "https://github.com/test-owner/prrepo/pull/44"
check "a PR URL as the name works too"      expect "Restored 'other-pr'"   # archived just above
ui t23c $T new
expect "New workspace: pick a repo" >/dev/null; pick "^alpha"
expect "Workspace name, branch or PR URL for alpha:" >/dev/null; type_line "https://github.com/test-owner/prrepo/pull/44"
check "but only for the repo picked"        expect "that PR is in github.com/test-owner/prrepo, not alpha"
$W archive feat-pr-branch --yes >/dev/null 2>&1; $W archive other-pr --yes >/dev/null 2>&1
OUT=$($W new https://github.com/test-owner/prrepo/pull/42 2>&1)
check "an archived PR workspace is restored" eval '[[ $OUT == *"restoring '"'"'feat-pr-branch'"'"'"* && $(st prrepo--feat-pr-branch status) == active ]]'
$W archive feat-pr-branch --yes >/dev/null 2>&1
unset TINYARMS_GH; ENV=( ${ENV:#TINYARMS_GH=*} )

check "ready checkouts aren't workspaces"    eval '! $W list | grep -q spares'
wait_spare delta
$W repo rm delta >/dev/null
check "repo rm removes its ready checkout"  test ! -e $T/ws/.spares/delta

# Clean up: archive everything, close test sessions, remove the temp folder.
for f in $T/ws/.tinyarms/*.json(N); do
  [[ $(jq -r .status $f) == active ]] && $W archive $(jq -r .name $f) --yes >/dev/null 2>&1
done
for s in $TEST_SESSIONS; do rex kill $s >/dev/null 2>&1; done
kill $EVENTS 2>/dev/null; pkill -f "rex do $T/ws/.tinyarms/events.lua" 2>/dev/null
check "cleanup closed all repo sessions"    eval '! session_alive $ALPHA && ! session_alive $BETA && ! session_alive $LEGACY'
if (( fail == 0 )); then [[ $T == /tmp/tinyarms-e2e.* ]] && rm -rf -- $T; else print -- "kept $T for inspection"; fi

print -- "\n$pass passed, $fail failed"
(( fail == 0 ))
