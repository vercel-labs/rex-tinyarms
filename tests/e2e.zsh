#!/bin/zsh
# End-to-end test for tinyarms. It drives the interactive prompts in real Rex
# terminals, typing answers and reading the screen like a person would, against
# throwaway repos with a local "origin". Nothing outside a temp folder is touched.
#
#   zsh tests/e2e.zsh

emulate -L zsh
setopt no_unset pipe_fail
zmodload zsh/datetime   # EPOCHSECONDS

W=${TINYARMS_BIN:-${0:A:h:h}/dist/tinyarms}   # the binary under test
T=$(mktemp -d /tmp/tinyarms-e2e.XXXX); T=${T:A}   # resolved, as tinyarms sees repo paths
# Records, ready checkouts and folders are named by each repo's key, which
# comes from its full path: $T/src/alpha has the key ${KP}alpha.
KP=${${T#/}//\//-}-src-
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
  args=$(jq -n --arg w "$2" --arg cwd "$T" --argjson cmd "$(jq -nc --args '$ARGS.positional' -- env $ENV WS_CWD=$T WS_WINDOW=$2 $W ui $3)" \
    '{window_id:$w, bounds:[0.15,0.15,0.7,0.6], focus:true, layout:{block:{flavor:"com.superlogical.terminal.shell", options:{cwd:$cwd, command:$cmd}}}}')
  S=$1
  B=$(rex api call -s $1 session.new_layer "$args" | jq -r '.block_ids[0]')
}

screen() { rex capture -s $S -b $B --trim --unwrap 2>/dev/null }
screen_of() { rex capture -s $1 -b $2 --trim --unwrap 2>/dev/null }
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
spare_ok() { [[ -f $T/ws/.spares/$KP$1/.git ]] }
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
check "state is active"                     test "$(st ${KP}alpha--first-one status)" = active
check "worktree exists"                     test -d $T/ws/${KP}alpha/first-one
ALPHA=$(st ${KP}alpha--first-one session_id)
check "repo session labeled alpha"          test "$(session_label $ALPHA)" = alpha
check "tab labeled first-one"               test "$(window_label $ALPHA $(st ${KP}alpha--first-one window_id))" = "⎇ first-one"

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
check "fast-forwarded to the new tip"       test "$(git -C $T/ws/${KP}alpha/on-call rev-parse HEAD)" = $TIP
check "new commit's file is there"          test -f $T/ws/${KP}alpha/on-call/after-spare.txt
check "on its own branch"                   test "$(git -C $T/ws/${KP}alpha/on-call branch --show-current)" = on-call
check "branch doesn't track main"           eval '! git -C $T/ws/${KP}alpha/on-call rev-parse --quiet --verify @{u} >/dev/null 2>&1'
check "working tree is clean"               test -z "$(git -C $T/ws/${KP}alpha/on-call status --porcelain)"
check "ready checkout rebuilt"              wait_spare alpha
check "no stray output"                     no_bad_output
check "same repo, same session"             test "$(st ${KP}alpha--on-call session_id)" = $ALPHA
check "alpha session has 2 tabs"            test "$(window_count $ALPHA)" = 2

# 3. A filter that matches one repo.
ui t3 $T new
expect "New workspace: pick a repo" >/dev/null; pick "bet"
check "filter selects beta"                 expect "Workspace name, branch or PR URL for beta:"
type_line "b1"
check "created b1"                          expect "Created b1"
rex kill $S >/dev/null 2>&1   # close the popup's terminal at once, like the real popup
check "rebuild survives the popup closing"  wait_spare beta
BETA=$(st ${KP}beta--b1 session_id)
check "beta gets its own session"           test -n "$BETA" -a "$BETA" != "$ALPHA"
check "beta session labeled beta"           test "$(session_label $BETA)" = beta

# 3b. Handoff to Go to New Workspace: the popup records the tab it created.
mkdir -p $T/results
RESULT=$T/results/h1.json
ui t3b $T new
expect "New workspace: pick a repo" >/dev/null; pick "beta"
expect "Workspace name, branch or PR URL for beta:" >/dev/null; type_line "handoff"
check "created handoff"                     expect "Created handoff"
check "popup says how to jump there"       expect "To go there, press ctrl+cmd+g"
check "it records the new tab"              test "$(jq -r .window_id $RESULT)" = "$(st ${KP}beta--handoff window_id)"
check "and its session"                     test "$(jq -r .session_id $RESULT)" = $BETA
RESULT=$T/results/h2.json
ui t3c $T new
expect "New workspace: pick a repo" >/dev/null
rex send-key -s $S -b $B ctrl+c
for i in {1..40}; do [[ -f $RESULT ]] && break; sleep 0.25; done
check "cancel hands over nothing"           test "$(cat $RESULT 2>/dev/null)" = "{}"
RESULT=""

# 4. Pick by number. The ready checkout is still being built (its lock is
#    held, and it isn't in place yet), so New makes a fresh checkout.
wait_spare beta; git -C $T/src/beta worktree remove --force $T/ws/.spares/${KP}beta
zsh -c 'zmodload zsh/system; zsystem flock -e -f fd $1 && exec sleep 60' _ $T/ws/.spares/${KP}beta.lock & HOLD=$!
sleep 0.3
ui t4 $T new
expect "New workspace: pick a repo" >/dev/null; rex send-key -s $S -b $B down; pick ""
check "arrow down selects beta"               expect "Workspace name, branch or PR URL for beta:"
type_line "b2"
check "created b2 in beta session"          expect "Created b2"
check "b2 shares beta session"              test "$(st ${KP}beta--b2 session_id)" = $BETA
check "falls back to a fresh checkout"      eval 'screen | grep -qF "Checking out a fresh copy"'
check "fresh checkout is at origin/main"    test "$(git -C $T/ws/${KP}beta/b2 rev-parse HEAD)" = "$(git -C $T/src/beta rev-parse origin/main)"
check "a build in progress isn't started twice" test ! -e $T/ws/.spares/${KP}beta
kill $HOLD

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
check "at origin's commit"                  test "$(git -C $T/ws/${KP}beta/team-remote-feature rev-parse HEAD)" = $RF_TIP
check "tracking it for pushes"              test "$(git -C $T/ws/${KP}beta/team-remote-feature rev-parse --abbrev-ref @{u})" = origin/team/remote-feature
ui t6e $T new
expect "New workspace: pick a repo" >/dev/null; pick "beta"
expect "Workspace name, branch or PR URL for beta:" >/dev/null; type_line "my/new-thing"
check "a new name with a slash works"       expect "Created my-new-thing from origin/main"
check "keeping the slash in the branch"     test "$(git -C $T/ws/${KP}beta/my-new-thing branch --show-current)" = my/new-thing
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
WID=$(st ${KP}alpha--first-one window_id)
print hello > $T/ws/${KP}alpha/first-one/f.txt
popup $ALPHA $WID archive
check "archive finds the tab's workspace"   expect "Archiving 'first-one'"
check "archive lists unsaved work"          expect "Uncommitted changes:"
type_line "n"
check "declining keeps it"                  expect "Not archived."
check "still active"                        test "$(st ${KP}alpha--first-one status)" = active
popup $ALPHA $WID archive
expect "[y/N]" >/dev/null; type_line "y"
check "tab closed"                          wait_gone window_alive $ALPHA $WID
check "alpha session stays (has on-call)"   session_alive $ALPHA
check "on-call tab untouched"               window_alive $ALPHA $(st ${KP}alpha--on-call window_id)
check "state archived"                      test "$(st ${KP}alpha--first-one status)" = archived
check "worktree removed"                    test ! -e $T/ws/${KP}alpha/first-one
check "WIP commit on branch"                eval 'git -C $T/src/alpha log -1 --format=%s first-one | grep -q "WIP: archived by tinyarms"'

# 9. Restore from the list: comes back as a tab in the alpha session.
RESULT=$T/results/h3.json
ui t9 $T restore
check "restore lists archived"              expect "first-one"
pick ""
check "restored"                            expect "Restored 'first-one'"
check "restore uses the ready checkout"     expect "Switching the ready checkout to first-one"
check "restored on its branch"              test "$(git -C $T/ws/${KP}alpha/first-one branch --show-current)" = first-one
check "state active again"                  test "$(st ${KP}alpha--first-one status)" = active
check "work is back"                        test -f $T/ws/${KP}alpha/first-one/f.txt
check "restored into alpha session"         test "$(st ${KP}alpha--first-one session_id)" = $ALPHA
check "restored tab is labeled"             test "$(window_label $ALPHA $(st ${KP}alpha--first-one window_id))" = "⎇ first-one"
for i in {1..20}; do [[ -f $RESULT ]] && break; sleep 0.25; done
check "restore hands over its tab"          test "$(jq -r .window_id $RESULT 2>/dev/null)" = "$(st ${KP}alpha--first-one window_id)"
RESULT=""

# 10. Archiving the last tab of a repo closes the repo's session.
GAMMA=$(st ${KP}gamma--g1 session_id)
popup $GAMMA $(st ${KP}gamma--g1 window_id) archive
check "last tab closes the repo session"    wait_gone session_alive $GAMMA
check "clean archive needs no prompt"       test "$(st ${KP}gamma--g1 status)" = archived
ui t10 $T restore
expect "Restore which" >/dev/null; pick ""
check "restore reopens a gamma session"     expect "Restored 'g1'"
check "new gamma session labeled gamma"     test "$(session_label $(st ${KP}gamma--g1 session_id))" = gamma

# 11. Add Repo from the palette, defaulting to the focused pane's repo.
mkrepo delta
ui t11 $T/src/delta add-repo
check "suggests the pane's repo"            expect "Enter = "
type_line ""
check "delta added"                         expect "Repos in the picker:"
check "delta in list, by its key"           eval '$W repo ls | grep "^${KP}delta " >/dev/null'

# 12. Label refresh puts tab and session names back.
rex window rename -s $BETA $(st ${KP}beta--b2 window_id) "renamed" >/dev/null
rex session rename $BETA "renamed-session" >/dev/null
$W refresh
check "a rename in Rex sticks"              test "$(window_label $BETA $(st ${KP}beta--b2 window_id))" = "⎇ renamed"
check "as the display name"                 test "$(st ${KP}beta--b2 display)" = renamed
check "refresh restores session label"      test "$(session_label $BETA)" = beta
# Rex starts background processes without rex on their PATH; tinyarms must cope.
rex window rename -s $BETA $(st ${KP}beta--b2 window_id) "renamed-again" >/dev/null
env -u TINYARMS_REX PATH=/usr/bin:/bin:/usr/sbin:/sbin $W refresh
check "refresh works without rex on PATH"   test "$(window_label $BETA $(st ${KP}beta--b2 window_id))" = "⎇ renamed-again"
check "list shows the display name"         eval '[[ $($W list) == *"b2 (renamed-again)"* ]]'
$W archive b2 --yes >/dev/null 2>&1; $W restore b2 >/dev/null 2>&1
check "restore keeps the display name"      test "$(window_label $(st ${KP}beta--b2 session_id) $(st ${KP}beta--b2 window_id))" = "⎇ renamed-again"

# 13. A workspace from before grouping (its own session, no tab id) is adopted.
git -C $T/src/delta worktree add -q --no-track -b legacy $T/ws/${KP}delta/legacy origin/main
LEGACY=$(rex new legacy -c $T/ws/${KP}delta/legacy --json -- zsh | jq -r .session_id)
jq -n --arg sid $LEGACY --arg repo $T/src/delta --arg path $T/ws/${KP}delta/legacy \
  '{name:"legacy", repo:$repo, path:$path, branch:"legacy", base:"main", session_id:$sid, status:"active", created_at:"2026-11-05T00:00:00Z", archived_at:null}' \
  > $T/ws/.tinyarms/delta--legacy.json
# Its ready checkout is under the old name too.
git -C $T/src/delta worktree add -q --detach $T/ws/.spares/delta origin/main
rm -f $T/ws/.tinyarms/keys.migrated
$W list >/dev/null
check "old record names move to repo keys"  eval '[[ -f $T/ws/.tinyarms/${KP}delta--legacy.json && ! -e $T/ws/.tinyarms/delta--legacy.json ]]'
check "the old ready checkout is removed"   test ! -e $T/ws/.spares/delta
check "legacy session becomes repo session" test "$(session_label $LEGACY)" = delta
check "legacy tab labeled with its name"    test "$(window_label $LEGACY $(st ${KP}delta--legacy window_id))" = "⎇ legacy"
ui t13 $T new
expect "New workspace: pick a repo" >/dev/null; pick "delta"
expect "Workspace name, branch or PR URL for delta:" >/dev/null; type_line "d2"
check "new delta workspace joins it"        expect "Created d2"
check "d2 is in the legacy session"         test "$(st ${KP}delta--d2 session_id)" = $LEGACY

# 14. Closing tabs outside Archive (the tab's close button, Claude exiting).
mkrepo eps; $W repo add $T/src/eps 2>/dev/null; wait_spare eps
$W new eps clean1 >/dev/null 2>&1; $W new eps dirty1 >/dev/null 2>&1; $W new eps keep1 >/dev/null 2>&1
EPS=$(st ${KP}eps--clean1 session_id)
check "check-close: clean tab may close"    eval '$W check-close $(st ${KP}eps--clean1 window_id) >/dev/null'
print wip > $T/ws/${KP}eps/dirty1/wip.txt
check "check-close: dirty tab is refused"   eval '$W check-close $(st ${KP}eps--dirty1 window_id) >/dev/null; [[ $? == 3 ]]'
check "check-close: other tabs may close"   eval '$W check-close window:not-a-workspace >/dev/null'
wait_status() { local i; for i in {1..40}; do [[ $(st $1 status) == $2 ]] && return 0; sleep 0.25; done; return 1 }
rex window close -s $EPS $(st ${KP}eps--clean1 window_id) >/dev/null
check "closing a clean tab archives it"     wait_status ${KP}eps--clean1 archived
check "its worktree is removed"             test ! -e $T/ws/${KP}eps/clean1
DWID=$(st ${KP}eps--dirty1 window_id)
rex window close -s $EPS $DWID >/dev/null
check "closing a dirty tab marks it closed" wait_status ${KP}eps--dirty1 closed
check "its unsaved work stays on disk"      test -f $T/ws/${KP}eps/dirty1/wip.txt
check "repo session stays (keep1 open)"     session_alive $EPS
ui t14 $T restore
check "restore lists it as closed"          expect "closed with unsaved work"
pick ""
check "restore reopens the closed one"      expect "Restored 'dirty1'"
check "unsaved work is still there"         test -f $T/ws/${KP}eps/dirty1/wip.txt
check "it's active again"                   test "$(st ${KP}eps--dirty1 status)" = active
check "in a new tab"                        window_alive $EPS $(st ${KP}eps--dirty1 window_id)

# 15. The popup shown instead of closing a dirty tab: the Archive prompt.
popup $EPS $(st ${KP}eps--dirty1 window_id) close-guard
check "refusal explains itself"             expect "its tab wasn't closed"
check "and offers to archive"               expect "[y/N]"
type_line "n"
check "answering no keeps it"               expect "Not archived."
check "tab still open"                      window_alive $EPS $(st ${KP}eps--dirty1 window_id)

# 16. Closing a repo's last tabs closes the repo session; archive works on closed.
rex window close -s $EPS $(st ${KP}eps--keep1 window_id) >/dev/null
wait_status ${KP}eps--keep1 archived
rex window close -s $EPS $(st ${KP}eps--dirty1 window_id) >/dev/null
check "last tab closed: dirty one is kept"  wait_status ${KP}eps--dirty1 closed
check "empty repo session is closed"        wait_gone session_alive $EPS
check "archive works on a closed one"       eval '$W archive dirty1 --yes >/dev/null 2>&1 && [[ $(st ${KP}eps--dirty1 status) == archived ]]'
check "with a WIP commit"                   eval 'git -C $T/src/eps log -1 --format=%s dirty1 | grep -q "WIP: archived by tinyarms"'

# 17. Fail-safe: any doubt keeps the folder. Stop the event follower so only
#     the reconcile runs below act.
kill $EVENTS 2>/dev/null; pkill -f "do $T/ws/.tinyarms/events.lua" 2>/dev/null; sleep 1
mkdir -p $T/stub
print -l '#!/bin/sh' 'exit 1' > $T/stub/fail; chmod +x $T/stub/fail
print -l '#!/bin/sh' 'echo "{}"' > $T/stub/garbage; chmod +x $T/stub/garbage
mkrepo zeta; $W repo add $T/src/zeta 2>/dev/null; wait_spare zeta
for n in z1 z2 z3 z4 zkeep; do $W new zeta $n >/dev/null 2>&1; done
ZETA=$(st ${KP}zeta--z1 session_id)
for n in z1 z2; do rex window close -s $ZETA $(st ${KP}zeta--$n window_id) >/dev/null; done
TINYARMS_REX=$T/stub/fail $W reconcile
check "rex failing: nothing archived"       eval '[[ $(st ${KP}zeta--z1 status) == active && -d $T/ws/${KP}zeta/z1 ]]'
TINYARMS_REX=$T/stub/garbage $W reconcile
check "rex garbage: nothing archived"       eval '[[ $(st ${KP}zeta--z1 status) == active && -d $T/ws/${KP}zeta/z1 ]]'
( cd $T/ws/${KP}zeta/z2 && exec sleep 120 ) & BUSY=$!
sleep 0.5
TINYARMS_GIT=$T/stub/fail $W reconcile >/dev/null
check "git failing: folder kept"            eval '[[ $(st ${KP}zeta--z1 status) == closed && -d $T/ws/${KP}zeta/z1 ]]'
check "folder in use: kept"                 eval '[[ $(st ${KP}zeta--z2 status) == closed && -d $T/ws/${KP}zeta/z2 ]]'
check "decisions are logged"                eval 'grep -q "z2: tab closed; folder kept (in use: busy" $T/ws/.tinyarms/reconcile.log'
kill $BUSY 2>/dev/null
rex window close -s $ZETA $(st ${KP}zeta--z3 window_id) >/dev/null
check "open tab is never touched"           eval '[[ $(st ${KP}zeta--zkeep status) == active && -d $T/ws/${KP}zeta/zkeep ]]'
$W reconcile >/dev/null
check "clean, idle, gone: archived"         eval '[[ $(st ${KP}zeta--z3 status) == archived && ! -e $T/ws/${KP}zeta/z3 ]]'
check "open tab still untouched"            eval '[[ $(st ${KP}zeta--zkeep status) == active && -d $T/ws/${KP}zeta/zkeep ]]'
print x > $T/ws/${KP}zeta/zkeep/x.txt
TINYARMS_GIT=$T/stub/fail $W check-close $(st ${KP}zeta--zkeep window_id) >/dev/null
check "close guard refuses when git fails"  test $? = 3

# 18. With no event follower, the watcher's rounds still archive a closed tab.
TINYARMS_REFRESH_SECONDS=2 $W watch >/dev/null 2>&1 & WATCH=$!
sleep 1; pkill -f "do $T/ws/.tinyarms/events.lua" 2>/dev/null   # watch starts a follower; stop it
rex window close -s $ZETA $(st ${KP}zeta--z4 window_id) >/dev/null
for i in {1..60}; do [[ $(st ${KP}zeta--z4 status) == archived ]] && break; sleep 0.5; done
check "watcher alone archives a closed tab" test "$(st ${KP}zeta--z4 status)" = archived
kill $WATCH 2>/dev/null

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
check "the agent is remembered"             test "$(st ${KP}eta--w1 agent)" = "Claude Code"
check "it starts fresh"                     test "$(agent_args)" = ""
TINYARMS_AGENTS_FILE=$T/agents-two.conf $W new eta w2 --agent "Plain shell" >/dev/null 2>&1
check "--agent picks one without asking"    test "$(st ${KP}eta--w2 agent)" = "Plain shell"
W2B=$(rex window ls -s $(st ${KP}eta--w2 session_id) --json | jq -r --arg w $(st ${KP}eta--w2 window_id) '.windows[] | select(.window_id==$w) | .focused_block_id')
w2_prog() { rex block call -s $(st ${KP}eta--w2 session_id) -b $W2B process "{}" | jq -r '.foreground.argv0 | split("/") | last | ltrimstr("-")' }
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
git -C $T/ws/${KP}theta/t1 switch -q -c agent-branch
print -l '#!/bin/sh' '[ "$3" = agent-branch ] && echo '"'"'{"number":7,"state":"OPEN","isDraft":false}'"'"' && exit 0' 'exit 1' > $T/stub/gh; chmod +x $T/stub/gh
THETA=$(st ${KP}theta--t1 session_id)
TINYARMS_GH=$T/stub/gh $W refresh
check "badge uses the current branch"       test "$(window_label $THETA $(st ${KP}theta--t1 window_id))" = "⎇ t1 · PR#7 open"
print work > $T/ws/${KP}theta/t1/work.txt; git -C $T/ws/${KP}theta/t1 add -A; git -C $T/ws/${KP}theta/t1 commit -qm work
$W archive t1 --yes >/dev/null 2>&1
check "archive records the current branch"  test "$(st ${KP}theta--t1 branch)" = agent-branch
$W restore t1 >/dev/null 2>&1
check "restore checks out that branch"      test "$(git -C $T/ws/${KP}theta/t1 branch --show-current)" = agent-branch
check "with its work"                       test -f $T/ws/${KP}theta/t1/work.txt
$W archive t1 --yes >/dev/null 2>&1

# 21. When the agent exits (Ctrl-C, /exit, a crash), the tab stays open with a
#     shell in the workspace; only the user closes it.
mkrepo iota; $W repo add $T/src/iota 2>/dev/null; wait_spare iota
print -r -- "Quitter | true | | " > $T/agents-quit.conf   # "true" exits at once
TINYARMS_AGENTS_FILE=$T/agents-quit.conf $W new iota quits >/dev/null 2>&1
sleep 3
IOTA=$(st ${KP}iota--quits session_id)
check "tab survives the agent exiting"      window_alive $IOTA $(st ${KP}iota--quits window_id)
check "workspace stays active"              test "$(st ${KP}iota--quits status)" = active
IB=$(rex window ls -s $IOTA --json | jq -r --arg w $(st ${KP}iota--quits window_id) '.windows[] | select(.window_id==$w) | .focused_block_id')
check "it's a shell in the workspace"       eval '[[ $(rex block call -s $IOTA -b $IB process "{}" | jq -r .foreground.cwd) == *"/ws/${KP}iota/quits" ]]'
$W archive quits --yes >/dev/null 2>&1

# 22. Resuming Claude after a (simulated) server restart. Rex brings panes
#     back itself, as shells in their folders; tinyarms resumes Claude in them.
# Stop every background process this test started, so none saves behind the
# test's back.
kill $(<$T/ws/.tinyarms/events.pid) 2>/dev/null; pkill -f "do $T/ws/.tinyarms/events.lua" 2>/dev/null; sleep 0.5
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
WB=$(rex window ls -s $(st ${KP}$SNAPREPO--wsx session_id) --json | jq -r --arg w $(st ${KP}$SNAPREPO--wsx window_id) '.windows[] | select(.window_id==$w) | .focused_block_id')
rex send -s $(st ${KP}$SNAPREPO--wsx session_id) -b $WB -- "sleep 300"$'\r'   # the workspace pane is busy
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
rex send-key -s $(st ${KP}$SNAPREPO--wsx session_id) -b $WB ctrl+c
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
check "named after the PR's branch"         test "$(st ${KP}prrepo--feat-pr-branch branch)" = feat/pr-branch
check "on the PR's latest commit"           test "$(git -C $T/ws/${KP}prrepo/feat-pr-branch rev-parse HEAD)" = $PRTIP
check "tracking the PR branch for pushes"   test "$(git -C $T/ws/${KP}prrepo/feat-pr-branch rev-parse --abbrev-ref @{u})" = origin/feat/pr-branch
check "with the PR's changes"               test -f $T/ws/${KP}prrepo/feat-pr-branch/pr-file.txt
check "and the PR number remembered"        test "$(st ${KP}prrepo--feat-pr-branch pr)" = 42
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
check "an archived PR workspace is restored" eval '[[ $OUT == *"restoring '"'"'feat-pr-branch'"'"'"* && $(st ${KP}prrepo--feat-pr-branch status) == active ]]'
$W archive feat-pr-branch --yes >/dev/null 2>&1
unset TINYARMS_GH; ENV=( ${ENV:#TINYARMS_GH=*} )

check "ready checkouts aren't workspaces"    eval '! $W list | grep -q spares'
wait_spare delta
$W repo rm delta >/dev/null
check "repo rm removes its ready checkout"  test ! -e $T/ws/.spares/${KP}delta

# 24. Archive refuses when it would lose commits or interrupt git.
export TINYARMS_AGENTS_FILE=$T/agents.conf
$W new alpha loose >/dev/null 2>&1
LOOSE=$T/ws/${KP}alpha/loose
git -C $LOOSE switch -q --detach
OUT=$($W archive loose --yes 2>&1)
check "archive refuses a detached HEAD"     eval '[[ $OUT == *"detached HEAD"* && -d $LOOSE && $(st ${KP}alpha--loose status) == active ]]'
git -C $LOOSE switch -q loose
MH=$(git -C $LOOSE rev-parse --path-format=absolute --git-path MERGE_HEAD)
git -C $LOOSE rev-parse HEAD > $MH
OUT=$($W archive loose --yes 2>&1)
check "and a merge in progress"             eval '[[ $OUT == *"a merge is in progress"* && -d $LOOSE ]]'
rm -f $MH
git -C $LOOSE switch -q --detach; mkdir -p $(git -C $LOOSE rev-parse --path-format=absolute --git-path rebase-merge)
OUT=$($W archive loose --yes 2>&1)
check "mid-rebase, it says rebase"          eval '[[ $OUT == *"a rebase is in progress"* ]]'
rmdir $(git -C $LOOSE rev-parse --path-format=absolute --git-path rebase-merge); git -C $LOOSE switch -q loose
$W archive loose --yes >/dev/null 2>&1
check "at rest on a branch, it archives"    test "$(st ${KP}alpha--loose status)" = archived

# 25. Forget an archived workspace; records whose branch is gone go by themselves.
OUT=$($W forget gamma-nope 2>&1)
check "forget needs a known name"           eval '[[ $OUT == *"no workspace named"* ]]'
$W new alpha still-open >/dev/null 2>&1
check "forget refuses an open workspace"    eval '! $W forget still-open >/dev/null 2>&1 && [[ -f $T/ws/.tinyarms/${KP}alpha--still-open.json ]]'
$W forget loose >/dev/null
check "forget removes the record"           test ! -e $T/ws/.tinyarms/${KP}alpha--loose.json
check "but keeps the branch"                git -C $T/src/alpha show-ref --verify --quiet refs/heads/loose
$W new alpha doomed >/dev/null 2>&1; $W archive doomed --yes >/dev/null 2>&1
git -C $T/src/alpha branch -q -D doomed
$W list >/dev/null
check "a record without its branch goes"    test ! -e $T/ws/.tinyarms/${KP}alpha--doomed.json
check "and that is logged"                  eval 'grep -q "${KP}alpha--doomed: forgot it; branch doomed no longer exists" $T/ws/.tinyarms/reconcile.log'

# 26. A New that fails or is interrupted undoes itself.
print -l '#!/bin/sh' 'case " $* " in *" new "*) exit 1 ;; esac' 'exec rex "$@"' > $T/stub/nonew; chmod +x $T/stub/nonew
OUT=$(TINYARMS_REX=$T/stub/nonew $W new alpha half 2>&1)
check "a failed New undoes itself"          eval '[[ $OUT == *"undid the unfinished workspace"* ]]'
check "no folder left"                      test ! -e $T/ws/${KP}alpha/half
check "no branch left"                      eval '! git -C $T/src/alpha show-ref --verify --quiet refs/heads/half'
check "no record left"                      test ! -e $T/ws/.tinyarms/${KP}alpha--half.json
OUT=$($W new alpha half 2>&1)
check "so a retry works"                    eval '[[ $OUT == *"Created half"* ]]'
print -l '#!/bin/sh' 'case " $* " in *" new "*) exec sleep 60 ;; esac' 'exec rex "$@"' > $T/stub/slownew; chmod +x $T/stub/slownew
S=$(rex new tinyarms-test-int -c $T --keep-open --json -- env $ENV TINYARMS_REX=$T/stub/slownew $W new alpha interrupted | jq -r .session_id)
TEST_SESSIONS+=$S; B=$(rex block ls -s $S --json | jq -r '.blocks[0].block_id')
for i in {1..60}; do [[ -d $T/ws/${KP}alpha/interrupted ]] && break; sleep 0.25; done
sleep 1; rex send-key -s $S -b $B ctrl+c
check "Ctrl-C during New undoes it"         expect "undid the unfinished workspace"
check "no folder left after Ctrl-C"         test ! -e $T/ws/${KP}alpha/interrupted
check "no branch left after Ctrl-C"         eval '! git -C $T/src/alpha show-ref --verify --quiet refs/heads/interrupted'

# 27. Background commands never start a Rex server, and read a server with no
#     sessions (one that just started) as "don't know", never as "all closed".
print -l '#!/bin/sh' "echo \"\$*\" >> $T/rex-args" 'exec rex "$@"' > $T/stub/logrex; chmod +x $T/stub/logrex
: > $T/rex-args
TINYARMS_REX=$T/stub/logrex $W reconcile >/dev/null 2>&1
TINYARMS_REX=$T/stub/logrex $W snapshot >/dev/null 2>&1
check "background calls pass --autostart=false" eval '[[ -s $T/rex-args ]] && ! grep -v -- "--autostart=false" $T/rex-args'
: > $T/rex-args
TINYARMS_REX=$T/stub/logrex $W new alpha may-start >/dev/null 2>&1
check "commands you run may start Rex"      eval '[[ -s $T/rex-args ]] && ! grep -q -- "--autostart=false" $T/rex-args'
$W archive may-start --yes >/dev/null 2>&1
$W new alpha keepme >/dev/null 2>&1
print -l '#!/bin/sh' 'case " $* " in *" ls "*) echo "{\"sessions\":[]}"; exit 0 ;; esac' 'exec rex "$@"' > $T/stub/nosessions; chmod +x $T/stub/nosessions
for i in 1 2; do TINYARMS_REX=$T/stub/nosessions $W reconcile >/dev/null 2>&1; done
check "no sessions at all: nothing closed"  eval '[[ $(st ${KP}alpha--keepme status) == active && -d $T/ws/${KP}alpha/keepme ]]'
print -r -- other-server > $T/ws/.tinyarms/server.instance
KEEP_SID=$(st ${KP}alpha--keepme session_id)
rex window close -s $KEEP_SID $(st ${KP}alpha--keepme window_id) >/dev/null
$W reconcile >/dev/null 2>&1
check "a new server instance waits a round" test "$(st ${KP}alpha--keepme status)" = active
$W reconcile >/dev/null 2>&1
check "then closed tabs are handled"        test "$(st ${KP}alpha--keepme status)" = archived

# 28. Repos with the same folder name are separate repos.
mkdir -p $T/other
git init -q --bare -b main $T/origin-other-alpha.git
git clone -q $T/origin-other-alpha.git $T/other/alpha 2>/dev/null
git -C $T/other/alpha commit -q --allow-empty -m init; git -C $T/other/alpha push -q origin main; git -C $T/other/alpha remote set-head origin main
$W repo add $T/other/alpha 2>/dev/null
OK2=${${T#/}//\//-}-other-alpha
check "both are in the picker, by key"      eval '$W repo ls | grep "^${KP}alpha " >/dev/null && $W repo ls | grep "^$OK2 " >/dev/null'
OUT=$($W new alpha twin 2>&1)
check "a shared folder name asks for a key" eval '[[ $OUT == *"more than one repo is named"*"$OK2"* ]]'
$W new $OK2 twin >/dev/null 2>&1; $W new ${KP}alpha twin >/dev/null 2>&1
check "same workspace name in each"         eval '[[ -d $T/ws/$OK2/twin && -d $T/ws/${KP}alpha/twin ]]'
check "each with its own record"            eval '[[ $(st $OK2--twin repo) == $T/other/alpha && $(st ${KP}alpha--twin repo) == $T/src/alpha ]]'
check "in separate sessions"                test "$(st $OK2--twin session_id)" != "$(st ${KP}alpha--twin session_id)"
check "labeled by key when names clash"     test "$(session_label $(st $OK2--twin session_id))" = $OK2
for i in {1..120}; do [[ -f $T/ws/.spares/$OK2/.git ]] && break; sleep 0.25; done
check "each has its own ready checkout"     eval '[[ -f $T/ws/.spares/$OK2/.git && -f $T/ws/.spares/${KP}alpha/.git ]]'
OUT=$($W archive twin --yes 2>&1)
check "a name in two repos is ambiguous"    eval '[[ $OUT == *"use one of: "*"$OK2/twin"* ]]'
$W archive $OK2/twin --yes >/dev/null 2>&1
check "REPO-KEY/NAME picks one"             eval '[[ $(st $OK2--twin status) == archived && $(st ${KP}alpha--twin status) == active ]]'
WS_CWD=$T/ws/${KP}alpha/twin $W archive --yes >/dev/null 2>&1
check "or run it from the folder"           test "$(st ${KP}alpha--twin status)" = archived

# 29. Agents: a short flag carries the session id too, an id is quoted when
#     typed, and panes without an id each continue their own folder.
print -l "Claude Code | $STUB | $STUB --resume {id} | $STUB --continue | -r" > $T/agents-alias.conf
P2=$(rex new tinyarms-test-snap-alias -c $T/src/alpha --json | jq -r .session_id); TEST_SESSIONS+=$P2
A1=$(rex block ls -s $P2 --json | jq -r '.blocks[0].block_id')
A2=$(rex split -s $P2 -b $A1 --split=right --focus=false --json | jq -r '.block_ids[0]')
sleep 1; rex send -s $P2 -b $A1 -- "$STUB -r conv-short"$'\r'; sleep 2
TINYARMS_AGENTS_FILE=$T/agents-alias.conf $W snapshot
check "-r is read as the session id"        eval '[[ $(jq -r ".panes[] | select(.block_id==\"$A1\") | .conversation" $SNAP) == conv-short ]]'
pkill -f "claude -e sleep" 2>/dev/null; sleep 1; : > $T/agent-log
rex send -s $P2 -b $A2 -- "cd $T/src/alpha"$'\r'; sleep 1
jq -n --arg s $P2 --arg a $A1 --arg b $A2 --arg cwd $T/src/alpha '{instance: "x", saved_at: "2026-01-01T00:00:00Z", panes: [
  {session_id: $s, block_id: $a, where: "first", cwd: $cwd, agent: "Claude Code"},
  {session_id: $s, block_id: $b, where: "second", cwd: $cwd, agent: "Claude Code"}]}' > $T/noid.json
OUT=$(TINYARMS_AGENTS_FILE=$T/agents-alias.conf $W revive $T/noid.json 2>&1)
check "panes without an id each resume"     eval '[[ $OUT == *"Resumed 2 of 2."* ]]'
for i in {1..20}; do [[ $(grep -c -- --continue $T/agent-log 2>/dev/null) -ge 2 ]] && break; sleep 0.5; done
check "each continuing its folder"          test "$(grep -c -- '--continue' $T/agent-log)" = 2
pkill -f "claude -e sleep" 2>/dev/null; sleep 1; : > $T/agent-log
jq -n --arg s $P2 --arg a $A1 --arg cwd $T/src/alpha '{instance: "x", saved_at: "2026-01-01T00:00:00Z", panes: [
  {session_id: $s, block_id: $a, where: "first", cwd: $cwd, agent: "Claude Code", conversation: "id with space;echo pwned"}]}' > $T/odd.json
TINYARMS_AGENTS_FILE=$T/agents-alias.conf $W revive $T/odd.json >/dev/null 2>&1
for i in {1..20}; do [[ -s $T/agent-log ]] && break; sleep 0.5; done
check "an odd session id arrives as one word" eval 'grep -qF -- "--resume id with space;echo pwned" $T/agent-log && ! screen_of $P2 $A1 | grep -qx pwned'
pkill -f "claude -e sleep" 2>/dev/null

# 30. A pane that can't answer keeps its saved entry.
TINYARMS_AGENTS_FILE=$T/agents-alias.conf $W snapshot >/dev/null 2>&1
rex send -s $P2 -b $A1 -- "$STUB -r conv-kept"$'\r'; sleep 2
TINYARMS_AGENTS_FILE=$T/agents-alias.conf $W snapshot
print -l '#!/bin/sh' 'case "$*" in *"block call"*) exit 1 ;; esac' 'exec rex "$@"' > $T/stub/noblock; chmod +x $T/stub/noblock
TINYARMS_AGENTS_FILE=$T/agents-alias.conf TINYARMS_REX=$T/stub/noblock $W snapshot
check "a silent pane keeps its last entry"  eval '[[ $(jq -r ".panes[] | select(.block_id==\"$A1\") | .conversation" $SNAP) == conv-kept ]]'
pkill -f "claude -e sleep" 2>/dev/null
rex kill $P2 >/dev/null 2>&1

# 31. A pid file naming some other program never stops tinyarms starting,
#     even one whose command line mentions tinyarms.
perl -e 'sleep 300' tinyarms & OTHER=$!
print -- $OTHER > $T/ws/.tinyarms/watch.pid
TINYARMS_REFRESH_SECONDS=2 $W watch >/dev/null 2>&1 & WATCH=$!
sleep 1
check "a stale pid file doesn't block watch" test "$(<$T/ws/.tinyarms/watch.pid)" = $WATCH
check "and its pid is left alone"           kill -0 $OTHER
kill $WATCH $OTHER 2>/dev/null; pkill -f "do $T/ws/.tinyarms/events.lua" 2>/dev/null

# 32. Help lists every command and no longer assumes Claude.
check "help lists forget"                   eval '$W help | grep -q "tinyarms forget NAME"'
check "help doesn't assume Claude"          eval '! $W help | grep -q Claude'

# 33. A tab with no activity for days ends in a clock; an agent working clears it.
$W new ${KP}alpha sleepy >/dev/null 2>&1
SL=$T/ws/${KP}alpha/sleepy
GIT_COMMITTER_DATE=2026-01-01T00:00:00Z git -C $SL commit -q --allow-empty -m old
jq '.created_at = "2026-01-01T00:00:00Z"' $T/ws/.tinyarms/${KP}alpha--sleepy.json > $T/sl.json && mv $T/sl.json $T/ws/.tinyarms/${KP}alpha--sleepy.json
$W refresh
SLS=$(st ${KP}alpha--sleepy session_id) SLW=$(st ${KP}alpha--sleepy window_id)
check "an idle tab ends in a clock"         test "$(window_label $SLS $SLW)" = "⎇ sleepy 🕒"
$W refresh
check "the clock isn't taken as a rename"   eval '[[ $(st ${KP}alpha--sleepy display) != *"🕒"* ]]'
SLB=$(rex window ls -s $SLS --json | jq -r --arg w $SLW '.windows[] | select(.window_id==$w) | .focused_block_id')
rex send -s $SLS -b $SLB -- "printf '\\033]7501;state=working:app=test\\033\\\\'"$'\r'; sleep 1
$W refresh
check "an agent working clears it"          test "$(window_label $SLS $SLW)" = "⎇ sleepy"
check "and its time is kept"                test -n "$(st ${KP}alpha--sleepy last_active)"
# A finished turn counts too (a short one can fall between two checks); a
# resumed agent's idle doesn't.
osc() { # state: report it from the pane, retyped until Rex has it
  local i; for i in {1..5}; do
    rex send -s $SLS -b $SLB -- "printf '\\033]7501;state=${1}:app=test\\033\\\\'"$'\r'; sleep 1
    [[ $(rex block call -s $SLS -b $SLB program_status '{}' | jq -r '.records[0].state') == $1 ]] && return 0
  done; return 1
}
backdate() { jq '.last_active = null' $T/ws/.tinyarms/${KP}alpha--sleepy.json > $T/sl.json && mv $T/sl.json $T/ws/.tinyarms/${KP}alpha--sleepy.json; }
rex send -s $SLS -b $SLB -- "clear"$'\r'; sleep 0.5
osc idle; backdate; $W refresh
check "an idle agent leaves the clock"      test "$(window_label $SLS $SLW)" = "⎇ sleepy 🕒"
# Claude writing to its session transcript counts, for when it doesn't report to Rex.
CT=$T/claude-activity/projects/${SL//[^A-Za-z0-9]/-}; mkdir -p $CT
print -l -r -- '{"type":"assistant","timestamp":"2026-01-01T00:00:00.000Z","message":{"content":[]}}' '{"type":"cost-state"}' '{"type":"tools-used"}' > $CT/conv.jsonl
CLAUDE_CONFIG_DIR=$T/claude-activity $W refresh
check "Claude opening a session doesn't clear it" test "$(window_label $SLS $SLW)" = "⎇ sleepy 🕒"
print -r -- '{"type":"user","timestamp":"'$(date -u +%FT%T.000Z)'","message":{"content":"hi"}}' >> $CT/conv.jsonl
CLAUDE_CONFIG_DIR=$T/claude-activity $W refresh
check "a new Claude message clears it"      test "$(window_label $SLS $SLW)" = "⎇ sleepy"
rm $CT/conv.jsonl; backdate; $W refresh
osc done; $W refresh
check "a finished turn clears it"           test "$(window_label $SLS $SLW)" = "⎇ sleepy"
$W archive sleepy --yes >/dev/null 2>&1

# 34. --prompt starts the new agent on that text, as one argument.
mkdir -p $T/argbin
print -l '#!/bin/sh' "printf '%s\\n' \"\$#\" \"\$@\" > $T/prompt-args" 'exec sleep 300' > $T/argbin/agent
chmod +x $T/argbin/agent
print -l "Rec | $T/argbin/agent | | " "Shell | | | " > $T/agents-prompt.conf
PROMPT_TEXT=$'Fix the "flaky" test; then\nreport back $HOME'
TINYARMS_AGENTS_FILE=$T/agents-prompt.conf $W new ${KP}alpha prompted --agent Rec --prompt "$PROMPT_TEXT" >/dev/null 2>&1
for i in {1..40}; do [[ -s $T/prompt-args ]] && break; sleep 0.25; done
check "the prompt is the agent's one argument" test "$(head -1 $T/prompt-args)" = 1
check "and arrives exactly as given"        test "$(tail -n +2 $T/prompt-args)" = "$PROMPT_TEXT"
OUT=$(TINYARMS_AGENTS_FILE=$T/agents-prompt.conf $W new ${KP}alpha prompted --prompt "again" 2>&1)
check "an existing workspace refuses a prompt" eval '[[ $OUT == *"the prompt wasn'"'"'t sent"* ]]'
OUT=$(TINYARMS_AGENTS_FILE=$T/agents-prompt.conf $W new ${KP}alpha shell-prompted --agent Shell --prompt "hi" 2>&1)
check "a plain shell refuses a prompt"      eval '[[ $OUT == *"no agent to send the prompt to"* && ! -e $T/ws/${KP}alpha/shell-prompted ]]'
pkill -f "$T/argbin/agent" 2>/dev/null
$W archive prompted --yes >/dev/null 2>&1

# 35. Subagents: each running Claude Code or fx subagent gets its own
# minimized floating pane in its workspace tab; it closes when the subagent
# ends, and a resumed subagent gets a new one. Fake folders, shaped like the
# real ones, stand in for ~/.claude and ~/.fx. The subagents process runs as
# it does for real, so what it remembers between passes is tested too.
$W new ${KP}alpha helpers >/dev/null 2>&1
HS=$(st ${KP}alpha--helpers session_id) HW=$(st ${KP}alpha--helpers window_id) HP=$(st ${KP}alpha--helpers path)
HB=$(rex window ls -s $HS --json | jq -r --arg w $HW '.windows[] | select(.window_id==$w) | .focused_block_id')
SUBS=$T/claude/projects/${HP//[^A-Za-z0-9]/-}/conv1/subagents
mkdir -p $SUBS; : >> ${SUBS:h}.jsonl
# The parent Claude session: a live process listed in sessions/<pid>.json.
sleep 900 & PARENT=$!
mkdir -p $T/claude/sessions; print -r -- '{"pid":'$PARENT',"sessionId":"conv1"}' > $T/claude/sessions/$PARENT.json
iso() { date -u -r $1 +%FT%T.000Z }
subagent() { # id description [shape]
  print -r -- '{"agentType":"general-purpose","description":"'$2'","requestShape":"'${3:-background}'"}' > $SUBS/agent-$1.meta.json
  print -l -r -- '{"type":"user","message":{"role":"user","content":"Review the change"}}' \
    '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"git diff","description":"Show the diff"}}]}}' \
    '{"type":"user","message":{"role":"user","content":"<task-notification>\n<task-id>bg1</task-id>\n<status>completed</status>\n</task-notification>"}}' > $SUBS/agent-$1.jsonl
  touch -t $(date -r $(( EPOCHSECONDS - 120 )) +%Y%m%d%H%M.%S) $SUBS/agent-$1.jsonl   # written two minutes ago
}
# The parent's news, as Claude writes it: the same "completed" whether the
# subagent finished or is only waiting on its own background work.
notify() { # id summary [line-kind]
  local p="<task-notification><task-id>$1</task-id><status>completed</status><summary>Agent \"x\" $2</summary></task-notification>"
  case ${3:-attachment} in
    attachment) jq -nc --arg p "$p" --arg t "$(iso $EPOCHSECONDS)" '{type: "attachment", timestamp: $t, attachment: {type: "queued_command", prompt: $p}}' ;;
    queue) jq -nc --arg p "$p" --arg t "$(iso $EPOCHSECONDS)" '{type: "queue-operation", operation: "enqueue", timestamp: $t, content: $p}' ;;
  esac >> ${SUBS:h}.jsonl
}
finish() { notify $1 finished ${2:-} }
pause() { notify $1 "is waiting on its own background work" }
SUBS_ENV=( CLAUDE_CONFIG_DIR=$T/claude FX_HOME=$T/fx TINYARMS_SUBAGENT_SECONDS=1 )
env $SUBS_ENV $W subagents & SUBPROC=$!
sub_layer() { rex api call -s $HS session.view | jq -c --arg w $HW '[.windows[] | select(.window_id == $w) | .layers[] | select(.kind == "floating")]' }
sub_labels() { sub_layer | jq -r '[.[].blocks[].label] | sort | join(",")' }
wait_labels() { local i; for i in {1..40}; do [[ $(sub_labels) == $1 ]] && return 0; sleep 0.25; done; return 1 }
subagent s1 "Review"
check "a running subagent gets a pane"       wait_labels "◇ Review"
check "it starts minimized"                  test "$(sub_layer | jq -r '.[0].state')" = minimized
check "the agent's pane keeps focus"         test "$(rex window ls -s $HS --json | jq -r --arg w $HW '.windows[] | select(.window_id==$w) | .focused_block_id')" = $HB
SB=$(sub_layer | jq -r '.[0].blocks[0].block_id'); sleep 1.5
check "it shows the tool calls"              eval 'screen_of $HS $SB | grep -F "▸ Bash Show the diff" >/dev/null'
check "but not Claude's task notices"        eval '! screen_of $HS $SB | grep -F "task-notification" >/dev/null'
subagent s2 "Docs"
check "a second one gets its own pane"       wait_labels "◇ Docs,◇ Review"
pause s1; sleep 2
check "one waiting on its own work stays"    test "$(sub_labels)" = "◇ Docs,◇ Review"
print -r -- '{"type":"attachment","attachment":{"type":"task_status","taskId":"s1","status":"completed"}}' >> ${SUBS:h}.jsonl; sleep 2
check "a task_status record doesn't end it"  test "$(sub_labels)" = "◇ Docs,◇ Review"
finish s1
check "a finished subagent's pane closes"    wait_labels "◇ Docs"
sleep 6   # writes within 5 s of the finish notice are its last ones, not a resume
print -r -- '{"type":"user","message":{"role":"user","content":"One more thing"}}' >> $SUBS/agent-s1.jsonl
check "a resumed one gets a new pane"        wait_labels "◇ Docs,◇ Review"
finish s1 queue
check "news in a queue record counts too"    wait_labels "◇ Docs"
rex block close -s $HS $(sub_layer | jq -r '.[0].blocks[0].block_id') >/dev/null 2>&1
check "a pane you close stays closed"        eval 'wait_labels "" && sleep 2 && [[ $(sub_labels) == "" ]]'
subagent s3 "Tests" foreground
check "a foreground one gets a pane"         wait_labels "◇ Tests"
jq -c '.finished = true' $SUBS/agent-s3.meta.json > $T/m.json && mv $T/m.json $SUBS/agent-s3.meta.json
check "and closes once it says finished"     wait_labels ""
subagent s4 "Lint"
check "another one opens"                    wait_labels "◇ Lint"
kill $PARENT
check "panes close when Claude exits"        wait_labels ""
subagent s5 "Orphan"; sleep 2
check "an orphaned one gets no pane"         test "$(sub_labels)" = ""
fx_session() { # id workspace role: an fx 0.0.18 session log
  mkdir -p $T/fx/sessions/v2/$1
  print -l -r -- "$(jq -nc --arg d "$2" --arg r $3 '{kind: "session_created", workspace: $d, role: $r, parent: "fxp"}')" \
    '{"kind":"set","key":"title","value":"Docs audit"}' '{"kind":"turn_started","turn":1}' \
    '{"kind":"item","type":"user","data":{"text":"Audit the docs\nin detail"}}' \
    '{"kind":"item","type":"tool_running","data":{"tool_name":"read_file","arguments_json":"{\"path\":\"README.md\"}"}}' > $T/fx/sessions/v2/$1/log.jsonl
}
mkdir -p $T/fx/sessions/v2/bad; print 'not json' > $T/fx/sessions/v2/bad/log.jsonl   # a corrupt log blocks nothing
fx_session fx1 $HP child
fx_session fx2 $HP root
fx_session fx3 /somewhere/else child
check "an fx subagent gets a pane"          wait_labels "◇ Docs audit"
FB=$(sub_layer | jq -r '.[0].blocks[0].block_id'); sleep 1.5
check "it shows fx's tool calls"            eval 'screen_of $HS $FB | grep -F "▸ read_file README.md" >/dev/null'
print -r -- '{"kind":"turn_committed","turn":1}' >> $T/fx/sessions/v2/fx1/log.jsonl
check "it closes when its turn is done"     wait_labels ""
print -r -- '{"kind":"turn_started","turn":2}' >> $T/fx/sessions/v2/fx1/log.jsonl
check "a new turn opens a new pane"         wait_labels "◇ Docs audit"
print -r -- '{"kind":"closed"}' >> $T/fx/sessions/v2/fx1/log.jsonl
check "and it closes when fx closes it"     wait_labels ""
print -r -- "$SUBPROC" > $T/ws/.tinyarms/subagents.pid   # as cmd_subagents records it
TINYARMS_SUBAGENTS= $W start >/dev/null 2>&1
check "turning it off stops the process"    wait_gone kill -0 $SUBPROC
sleep 1; kill $(<$T/ws/.tinyarms/watch.pid) 2>/dev/null   # start also started a watcher
$W archive helpers --yes >/dev/null 2>&1

# Never a real agent: real ones call a model and cost tokens. A test pointing
# at an agents file it didn't write gets tinyarms' defaults, which start the
# real claude, codex, pi and fx, so every agents file must start stand-ins only.
check "no agents file starts a real agent"  eval '! awk -F"|" '"'"'!/^#/ && NF > 1 { gsub(/ /, "", $2); if ($2 ~ /^(claude|codex|pi|fx)$/) bad = 1 } END { exit !bad }'"'"' $T/agents*.conf'
real_agents() { local p c; for p in $(pgrep -x claude; pgrep -x codex; pgrep -x pi; pgrep -x fx); do
  c=$(lsof -a -p $p -d cwd -Fn 2>/dev/null | sed -n 's/^n//p'); [[ $c == $T/* ]] && print $p; done; return 0 }
check "no real agent runs in a test folder" test -z "$(real_agents)"

# Clean up: archive everything, close test sessions, remove the temp folder.
for f in $T/ws/.tinyarms/*.json(N); do
  [[ $(jq -r .status $f) == active ]] && $W archive $(jq -r .name $f) --yes >/dev/null 2>&1
done
for s in $TEST_SESSIONS; do rex kill $s >/dev/null 2>&1; done
kill $EVENTS 2>/dev/null; pkill -f "do $T/ws/.tinyarms/events.lua" 2>/dev/null
check "cleanup closed all repo sessions"    eval '! session_alive $ALPHA && ! session_alive $BETA && ! session_alive $LEGACY'
if (( fail == 0 )); then [[ $T == ${${:-/tmp}:A}/tinyarms-e2e.* ]] && rm -rf -- $T; else print -- "kept $T for inspection"; fi

print -- "\n$pass passed, $fail failed"
(( fail == 0 ))
