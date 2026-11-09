#!/bin/zsh
# End-to-end test for rex-ws. It drives the interactive prompts in real Rex
# terminals, typing answers and reading the screen like a person would, against
# throwaway repos with a local "origin". Nothing outside a temp folder is touched.
#
#   zsh tests/e2e.zsh

emulate -L zsh
setopt no_unset pipe_fail

W=${0:A:h:h}/bin/rex-ws
T=$(mktemp -d /tmp/rexws-e2e.XXXX)
ENV=(REX_WS_HOME=$T/ws REX_WS_AGENT=zsh REX_WS_CONFIRM_SECONDS=1 REX_WS_ONLY_SESSIONS=rexws-test-snap GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=commit.gpgsign GIT_CONFIG_VALUE_0=false)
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

# Start `rex-ws ui SUB` in its own Rex session (for New, Restore, Add Repo).
# Set RESULT to a file path to test the handoff to the palette action.
RESULT=""
ui() { # label cwd sub
  S=$(rex new "rexws-test-$1" -c "$2" --keep-open --json -- env $ENV WS_CWD=$2 WS_RESULT=$RESULT $W ui $3 | jq -r .session_id)
  TEST_SESSIONS+=$S
  B=$(rex block ls -s $S --json | jq -r '.blocks[0].block_id')
}

# Start `rex-ws ui SUB` as a floating popup over a workspace's tab, exactly the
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

st() { jq -r ".$2 // empty" $T/ws/.rex-ws/$1.json }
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
mkrepo alpha; mkrepo beta; mkrepo gamma
$W events >/dev/null 2>&1 &   # follow Rex's close events, as workspaces.lua does
EVENTS=$!
print "rex-ws e2e in $T"

# 1. Empty picker: type a folder path, then a name with spaces and capitals.
ui t1 $T new
check "empty picker asks for a folder"      expect "No repos in the picker yet."
type_line "$T/src/alpha"
check "path adds repo and asks for name"    expect "Workspace name for alpha:"
type_line "First One"
check "workspace created with slug name"    expect "Created first-one from origin/main"
check "no stray output"                     no_bad_output
check "state is active"                     test "$(st alpha--first-one status)" = active
check "worktree exists"                     test -d $T/ws/alpha/first-one
ALPHA=$(st alpha--first-one session_id)
check "repo session labeled alpha"          test "$(session_label $ALPHA)" = alpha
check "tab labeled first-one"               test "$(window_label $ALPHA $(st alpha--first-one window_id))" = first-one

$W repo add $T/src/beta 2>/dev/null

check "ready checkout gets built"           wait_spare alpha
TIP=$(push_commit alpha after-spare)

# 2. The reported bug: a filter that matches nothing, then Enter for the default.
ui t2 $T new
check "picker lists repos"                  expect "Repo for the new workspace"
pick "on-call"
check "no-match filter re-prompts"          expect "Nothing matches 'on-call'"
pick ""
check "Enter picks the first repo"          expect "Workspace name for alpha:"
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
expect "Repo for the new workspace" >/dev/null; pick "bet"
check "filter selects beta"                 expect "Workspace name for beta:"
type_line "b1"
check "created b1"                          expect "Created b1"
rex kill $S >/dev/null 2>&1   # close the popup's terminal at once, like the real popup
check "rebuild survives the popup closing"  wait_spare beta
BETA=$(st beta--b1 session_id)
check "beta gets its own session"           test -n "$BETA" -a "$BETA" != "$ALPHA"
check "beta session labeled beta"           test "$(session_label $BETA)" = beta

# 3b. Handoff to the palette action: the popup reports the tab it created, and
#     `rex-ws await` (what the action runs) returns it.
mkdir -p $T/results
RESULT=$T/results/h1.json
$W await $RESULT > $T/results/h1.out &
AWAIT=$!
ui t3b $T new
expect "Repo for the new workspace" >/dev/null; pick "beta"
expect "Workspace name for beta:" >/dev/null; type_line "handoff"
check "created handoff"                     expect "Created handoff"
check "popup says how to jump there"       expect "To go there, press ctrl+cmd+j"
wait $AWAIT
check "await returns the new tab"           test "$(jq -r .window_id $T/results/h1.out)" = "$(st beta--handoff window_id)"
check "await returns its session"           test "$(jq -r .session_id $T/results/h1.out)" = $BETA
check "await removes the handoff file"      test ! -e $RESULT
RESULT=$T/results/h2.json
ui t3c $T new
expect "Repo for the new workspace" >/dev/null
rex send-key -s $S -b $B ctrl+c
for i in {1..40}; do [[ -f $RESULT ]] && break; sleep 0.25; done
check "cancel hands over nothing"           test "$(cat $RESULT 2>/dev/null)" = "{}"
RESULT=""

# 4. Pick by number. The ready checkout is marked as still building, so New
#    has to fall back to a fresh checkout.
mkdir -p $T/ws/.spares/beta.building
ui t4 $T new
expect "Repo for the new workspace" >/dev/null; rex send-key -s $S -b $B down; pick ""
check "arrow down selects beta"               expect "Workspace name for beta:"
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
expect "Workspace name for beta:" >/dev/null; type_line "b3"
check "created b3"                          expect "Created b3"

# 6. Errors keep the popup open with a clear message.
ui t6 $T new
expect "Repo for the new workspace" >/dev/null; pick "alpha"
expect "Workspace name for alpha:" >/dev/null; type_line "first-one"
check "duplicate name is refused"           expect "already exists"
check "popup waits for Enter on error"      expect "Press Enter to close."
ui t7 $T new
expect "Repo for the new workspace" >/dev/null; pick "alpha"
expect "Workspace name for alpha:" >/dev/null; type_line ""
check "empty name is refused"               expect "a name is required"

# 7. A path typed at a non-empty picker adds that repo.
ui t8 $T new
expect "Repo for the new workspace" >/dev/null; pick "$T/src/gamma"
check "path at picker adds gamma"           expect "Workspace name for gamma:"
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
check "WIP commit on branch"                eval 'git -C $T/src/alpha log -1 --format=%s first-one | grep -q "WIP: archived by rex-ws"'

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
check "restored tab is labeled"             test "$(window_label $ALPHA $(st alpha--first-one window_id))" = first-one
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
check "refresh restores tab label"          test "$(window_label $BETA $(st beta--b2 window_id))" = b2
check "refresh restores session label"      test "$(session_label $BETA)" = beta
# Rex starts background processes without rex on their PATH; rex-ws must cope.
rex window rename -s $BETA $(st beta--b2 window_id) "renamed-again" >/dev/null
env -u REX_WS_REX PATH=/usr/bin:/bin:/usr/sbin:/sbin $W refresh
check "refresh works without rex on PATH"   test "$(window_label $BETA $(st beta--b2 window_id))" = b2

# 13. A workspace from before grouping (its own session, no tab id) is adopted.
git -C $T/src/delta worktree add -q --no-track -b legacy $T/ws/delta/legacy origin/main
LEGACY=$(rex new legacy -c $T/ws/delta/legacy --json -- zsh | jq -r .session_id)
jq -n --arg sid $LEGACY --arg repo $T/src/delta --arg path $T/ws/delta/legacy \
  '{name:"legacy", repo:$repo, path:$path, branch:"legacy", base:"main", session_id:$sid, status:"active", created_at:"2026-11-05T00:00:00Z", archived_at:null}' \
  > $T/ws/.rex-ws/delta--legacy.json
$W list >/dev/null
check "legacy session becomes repo session" test "$(session_label $LEGACY)" = delta
check "legacy tab labeled with its name"    test "$(window_label $LEGACY $(st delta--legacy window_id))" = legacy
ui t13 $T new
expect "Repo for the new workspace" >/dev/null; pick "delta"
expect "Workspace name for delta:" >/dev/null; type_line "d2"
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
check "with a WIP commit"                   eval 'git -C $T/src/eps log -1 --format=%s dirty1 | grep -q "WIP: archived by rex-ws"'

# 17. Fail-safe: any doubt keeps the folder. Stop the event follower so only
#     the reconcile runs below act.
kill $EVENTS 2>/dev/null; pkill -f "rex do $T/ws/.rex-ws/events.lua" 2>/dev/null; sleep 1
mkdir -p $T/stub
print -l '#!/bin/sh' 'exit 1' > $T/stub/fail; chmod +x $T/stub/fail
print -l '#!/bin/sh' 'echo "{}"' > $T/stub/garbage; chmod +x $T/stub/garbage
mkrepo zeta; $W repo add $T/src/zeta 2>/dev/null; wait_spare zeta
for n in z1 z2 z3 z4 zkeep; do $W new zeta $n >/dev/null 2>&1; done
ZETA=$(st zeta--z1 session_id)
for n in z1 z2; do rex window close -s $ZETA $(st zeta--$n window_id) >/dev/null; done
REX_WS_REX=$T/stub/fail $W reconcile
check "rex failing: nothing archived"       eval '[[ $(st zeta--z1 status) == active && -d $T/ws/zeta/z1 ]]'
REX_WS_REX=$T/stub/garbage $W reconcile
check "rex garbage: nothing archived"       eval '[[ $(st zeta--z1 status) == active && -d $T/ws/zeta/z1 ]]'
( cd $T/ws/zeta/z2 && exec sleep 120 ) & BUSY=$!
sleep 0.5
REX_WS_GIT=$T/stub/fail $W reconcile >/dev/null
check "git failing: folder kept"            eval '[[ $(st zeta--z1 status) == closed && -d $T/ws/zeta/z1 ]]'
check "folder in use: kept"                 eval '[[ $(st zeta--z2 status) == closed && -d $T/ws/zeta/z2 ]]'
check "decisions are logged"                eval 'grep -q "z2: tab closed; folder kept (in use: busy" $T/ws/.rex-ws/reconcile.log'
kill $BUSY 2>/dev/null
rex window close -s $ZETA $(st zeta--z3 window_id) >/dev/null
check "open tab is never touched"           eval '[[ $(st zeta--zkeep status) == active && -d $T/ws/zeta/zkeep ]]'
$W reconcile >/dev/null
check "clean, idle, gone: archived"         eval '[[ $(st zeta--z3 status) == archived && ! -e $T/ws/zeta/z3 ]]'
check "open tab still untouched"            eval '[[ $(st zeta--zkeep status) == active && -d $T/ws/zeta/zkeep ]]'
print x > $T/ws/zeta/zkeep/x.txt
REX_WS_GIT=$T/stub/fail $W check-close $(st zeta--zkeep window_id) >/dev/null
check "close guard refuses when git fails"  test $? = 3

# 18. With no event follower, the watcher's rounds still archive a closed tab.
REX_WS_REFRESH_SECONDS=2 $W watch >/dev/null 2>&1 & WATCH=$!
sleep 1; pkill -f "rex do $T/ws/.rex-ws/events.lua" 2>/dev/null   # watch starts a follower; stop it
rex window close -s $ZETA $(st zeta--z4 window_id) >/dev/null
for i in {1..60}; do [[ $(st zeta--z4 status) == archived ]] && break; sleep 0.5; done
check "watcher alone archives a closed tab" test "$(st zeta--z4 status)" = archived
kill $WATCH 2>/dev/null; pkill -f "rex-ws watch" -P $$ 2>/dev/null

# 19. Restore resumes the agent's own conversation. A stand-in "claude" records
#     the arguments it was started with.
mkdir -p $T/agentbin $T/claude-projects
print -l '#!/bin/sh' "print_args() { echo \"\$*\" > $T/agent-args; }" 'print_args "$@"' 'exec sleep 300' > $T/agentbin/claude
chmod +x $T/agentbin/claude
export REX_WS_CLAUDE_PROJECTS=$T/claude-projects
agent_args() { local i; for i in {1..40}; do [[ -f $T/agent-args ]] && { cat $T/agent-args; return }; sleep 0.25; done; print "(agent never started)" }
mkrepo eta; $W repo add $T/src/eta 2>/dev/null; wait_spare eta
rm -f $T/agent-args
REX_WS_AGENT=$T/agentbin/claude $W new eta w1 >/dev/null 2>&1
check "new starts a fresh agent"            test "$(agent_args)" = ""
PROJ=$T/claude-projects/${${T:A}//[\/.]/-}-ws-eta-w1
[[ -d $PROJ ]] || PROJ=$T/claude-projects/${T//[\/.]/-}-ws-eta-w1
mkdir -p $PROJ; print '{}' > $PROJ/older.jsonl; sleep 1; print '{}' > $PROJ/running.jsonl
REX_WS_AGENT=$T/agentbin/claude $W archive w1 --yes >/dev/null 2>&1
check "archive records the running one"     test "$(st eta--w1 conversation_id)" = running
sleep 1; touch $PROJ/older.jsonl   # another conversation used later must not win
rm -f $T/agent-args
REX_WS_AGENT=$T/agentbin/claude $W restore w1 >/dev/null 2>&1
check "restore resumes that exact one"      test "$(agent_args)" = "--resume running"
REX_WS_AGENT=$T/agentbin/claude $W archive w1 --yes >/dev/null 2>&1
jq '.conversation_id="vanished"' $T/ws/.rex-ws/eta--w1.json > $T/x.json && mv $T/x.json $T/ws/.rex-ws/eta--w1.json
rm -f $T/agent-args
REX_WS_AGENT=$T/agentbin/claude $W restore w1 >/dev/null 2>&1
check "missing one: continue the latest"    test "$(agent_args)" = "--continue"
REX_WS_AGENT=$T/agentbin/claude $W archive w1 --yes >/dev/null 2>&1
rm -rf $PROJ; jq 'del(.conversation_id)' $T/ws/.rex-ws/eta--w1.json > $T/x.json && mv $T/x.json $T/ws/.rex-ws/eta--w1.json
rm -f $T/agent-args
REX_WS_AGENT=$T/agentbin/claude $W restore w1 >/dev/null 2>&1
check "no conversations: fresh agent"       test "$(agent_args)" = ""
REX_WS_AGENT=$T/agentbin/claude $W archive w1 --yes >/dev/null 2>&1

# 20. Agents switch branches. The PR badge, Archive and Restore follow the
#     folder's current branch, not the name given at New.
mkrepo theta; $W repo add $T/src/theta 2>/dev/null; wait_spare theta
$W new theta t1 >/dev/null 2>&1
git -C $T/ws/theta/t1 switch -q -c agent-branch
print -l '#!/bin/sh' '[ "$3" = agent-branch ] && echo '"'"'{"number":7,"state":"OPEN","isDraft":false}'"'"' && exit 0' 'exit 1' > $T/stub/gh; chmod +x $T/stub/gh
THETA=$(st theta--t1 session_id)
REX_WS_GH=$T/stub/gh $W refresh
check "badge uses the current branch"       test "$(window_label $THETA $(st theta--t1 window_id))" = "t1 · PR#7 open"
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
REX_WS_AGENT=true $W new iota quits >/dev/null 2>&1   # "true" exits at once
sleep 3
IOTA=$(st iota--quits session_id)
check "tab survives the agent exiting"      window_alive $IOTA $(st iota--quits window_id)
check "workspace stays active"              test "$(st iota--quits status)" = active
IB=$(rex window ls -s $IOTA --json | jq -r --arg w $(st iota--quits window_id) '.windows[] | select(.window_id==$w) | .focused_block_id')
check "it's a shell in the workspace"       eval '[[ $(rex block call -s $IOTA -b $IB process "{}" | jq -r .foreground.cwd) == *"/ws/iota/quits" ]]'
$W archive quits --yes >/dev/null 2>&1

# 22. Saving sessions, and reviving them after a (simulated) server restart.
# Stop every background process this test started, so none saves a snapshot
# behind the test's back.
kill $(<$T/ws/.rex-ws/events.pid) 2>/dev/null; pkill -f "rex do $T/ws/.rex-ws/events.lua" 2>/dev/null; sleep 0.5
# A stand-in that looks exactly like Claude from outside: the pane's process
# is named claude and carries the same arguments. It logs its folder and
# arguments, then waits.
mkdir -p $T/agentbin2
print -l '#!/bin/zsh' "print -r -- \"\${PWD:A}|\$*\" >> $T/agent-log" 'exec -a claude /usr/bin/perl -e "sleep" -- "$@"' > $T/agentbin2/claude
chmod +x $T/agentbin2/claude
SNAPREPO=rexws-test-snap-repo
mkrepo $SNAPREPO; $W repo add $T/src/$SNAPREPO 2>/dev/null; wait_spare $SNAPREPO
REX_WS_AGENT=$T/agentbin2/claude $W new $SNAPREPO wsx >/dev/null 2>&1
WSPROJ=$T/claude-projects/${${T:A}//[\/.]/-}-ws-$SNAPREPO-wsx; mkdir -p $WSPROJ; print '{}' > $WSPROJ/conv-ws.jsonl
SH=com.superlogical.terminal.shell
PLAIN=$(rex api call session.create "$(jq -nc --arg t "$T" --arg sh $SH --arg agent $T/agentbin2/claude '{label: "rexws-test-snap-plain", initial_windows: [
  {window_label: "left-right", layout: {split: {direction: "horizontal", ratio: 0.3,
     before: {block: {flavor: $sh, options: {cwd: "/tmp"}}}, after: {block: {flavor: $sh, label: "right pane", options: {cwd: $t}}}}}},
  {window_label: "agent", layout: {block: {flavor: $sh, options: {cwd: ($t + "/src/alpha"), command: [$agent, "--resume", "conv-plain"]}}}},
  {window_label: "solo", layout: {block: {flavor: $sh, options: {cwd: ($t + "/src")}}}}]}')" | jq -r .session_id)
sleep 2
$W snapshot
SNAP=$T/ws/.rex-ws/snapshot.json
check "snapshot saves the test sessions"    eval '[[ $(jq "[.sessions[].label] | sort | join(\",\")" -r $SNAP) == "rexws-test-snap-plain,$SNAPREPO" ]]'
check "it keeps tab names and order"        eval '[[ $(jq -r ".sessions[] | select(.label==\"rexws-test-snap-plain\") | [.windows[].label] | join(\",\")" $SNAP) == "left-right,agent,solo" ]]'
check "it keeps the split and ratio"        eval '[[ $(jq -r ".sessions[] | select(.label==\"rexws-test-snap-plain\") | .windows[0].layout.split | \"\(.direction) \(.ratio)\"" $SNAP) == "horizontal 0.3" ]]'
check "it keeps pane folders and labels"    eval '[[ $(jq -r ".sessions[] | select(.label==\"rexws-test-snap-plain\") | .windows[0].layout.split.after.block | \"\(.cwd)|\(.label)\"" $SNAP) == "${T:A}|right pane" ]]'
check "it records a resumed conversation"   eval '[[ $(jq -r ".sessions[] | select(.label==\"rexws-test-snap-plain\") | .windows[1].layout.block.conversation" $SNAP) == conv-plain ]]'
check "it links the workspace tab"          eval '[[ $(jq -r ".sessions[] | select(.label==\"$SNAPREPO\") | .windows[0].workspace" $SNAP) == "$SNAPREPO--wsx.json" ]]'
check "and finds its conversation"          eval '[[ $(jq -r ".sessions[] | select(.label==\"$SNAPREPO\") | .windows[0].layout.block.conversation" $SNAP) == conv-ws ]]'

simulate_restart() {
  rex kill $(jq -r '.session_id' $T/ws/.rex-ws/$SNAPREPO--wsx.json) >/dev/null 2>&1
  for s in $(rex ls --json | jq -r '.sessions[] | select(.label | startswith("rexws-test-snap")) | .session_id'); do rex kill $s >/dev/null 2>&1; done
  jq '.instance = "an-older-server"' $SNAP > $SNAP.x && mv $SNAP.x $SNAP
  : > $T/agent-log
}
revive_popup() { # answer
  HOST=$(rex new rexws-test-host --json | jq -r .session_id); TEST_SESSIONS+=$HOST; sleep 1
  REX_WS_AGENT=$T/agentbin2/claude REX_WS_PROMPT_SESSION=$HOST $W revive-prompt
  S=$HOST; B=$(rex block ls -s $HOST --json | jq -r '.blocks[] | select(.label == "rex-ws revive") | .block_id')
}
session_by_label() { rex ls --json | jq -r --arg l "$1" '[.sessions[] | select(.label == $l)][-1].session_id // empty' }

simulate_restart
$W snapshot   # the first save on the "new" server notices the restart
check "restart sets the old snapshot aside" eval '[[ -f $T/ws/.rex-ws/revive.json && ! -f $SNAP ]]'
$W reconcile >/dev/null
check "workspace isn't archived meanwhile"  test "$(st $SNAPREPO--wsx status)" = active
revive_popup y
check "popup says what will come back"      expect "rexws-test-snap-plain: left-right, agent, solo"
type_line "y"
check "sessions are revived"                expect "Revived rexws-test-snap-plain (3 tabs)"
NP=$(session_by_label rexws-test-snap-plain)
check "with their tabs in order"            eval '[[ $(rex window ls -s $NP --json | jq -r "[.windows[].label] | join(\",\")") == "left-right,agent,solo" ]]'
check "and the split ratio"                 eval '[[ $(rex api call -s $NP session.view "{}" | jq -r ".windows[0].layers[0].layout.split.ratio") == 0.3 ]]'
LB=$(rex api call -s $NP session.view '{}' | jq -r '.windows[0].layers[0].layout.split.before.block_id')
check "panes reopen in their folders"       eval '[[ $(rex block call -s $NP -b $LB process "{}" | jq -r .foreground.cwd) == (/tmp|/private/tmp) ]]'
for i in {1..20}; do grep -q conv-ws $T/agent-log 2>/dev/null && grep -q conv-plain $T/agent-log && break; sleep 0.5; done
check "Claude resumes in a plain pane"      eval 'grep -q "/src/alpha|--resume conv-plain" $T/agent-log'
check "and in the workspace tab"            eval 'grep -q "$SNAPREPO/wsx|--resume conv-ws" $T/agent-log'
NR=$(st $SNAPREPO--wsx session_id)
check "workspace is linked to its new tab"  window_alive $NR $(st $SNAPREPO--wsx window_id)
check "in a session named after its repo"   test "$(session_label $NR)" = $SNAPREPO
check "the repo session is registered"      test "$(<$T/ws/.rex-ws/sessions/$SNAPREPO)" = $NR
for i in {1..40}; do [[ -f $SNAP ]] && break; sleep 0.25; done   # the revive saves right after it finishes
check "a fresh snapshot replaces the old"   eval '[[ ! -f $T/ws/.rex-ws/revive.json && -f $SNAP && $(jq -r .instance $SNAP) != an-older-server ]]'

# Declining keeps the sessions for later.
simulate_restart
$W snapshot
revive_popup n
expect "Restore" >/dev/null; type_line "n"
check "declining explains how to revive"    expect "Run 'rex-ws revive'"
check "declined sessions are kept"          test -f $T/ws/.rex-ws/revive.declined.json
check "nothing was revived"                 test -z "$(session_by_label rexws-test-snap-plain)"
REX_WS_AGENT=$T/agentbin2/claude $W revive >/dev/null
check "rex-ws revive brings them back"      test -n "$(session_by_label rexws-test-snap-plain)"
check "and clears what it used"             test ! -f $T/ws/.rex-ws/revive.declined.json
$W archive wsx --yes >/dev/null 2>&1
for s in $(rex ls --json | jq -r '.sessions[] | select(.label | startswith("rexws-test-snap")) | .session_id'); do rex kill $s >/dev/null 2>&1; done

check "ready checkouts aren't workspaces"    eval '! $W list | grep -q spares'
wait_spare delta
$W repo rm delta >/dev/null
check "repo rm removes its ready checkout"  test ! -e $T/ws/.spares/delta

# Clean up: archive everything, close test sessions, remove the temp folder.
for f in $T/ws/.rex-ws/*.json(N); do
  [[ $(jq -r .status $f) == active ]] && $W archive $(jq -r .name $f) --yes >/dev/null 2>&1
done
for s in $TEST_SESSIONS; do rex kill $s >/dev/null 2>&1; done
kill $EVENTS 2>/dev/null; pkill -f "rex do $T/ws/.rex-ws/events.lua" 2>/dev/null
check "cleanup closed all repo sessions"    eval '! session_alive $ALPHA && ! session_alive $BETA && ! session_alive $LEGACY'
if (( fail == 0 )); then [[ $T == /tmp/rexws-e2e.* ]] && rm -rf -- $T; else print -- "kept $T for inspection"; fi

print -- "\n$pass passed, $fail failed"
(( fail == 0 ))
