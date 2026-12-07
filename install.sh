#!/bin/zsh
# Install tinyarms: link the CLI (dist/tinyarms, which ./build.sh makes) onto
# your PATH, link the Lua module into your Rex config folder, write
# ~/.config/tinyarms/install.lua, and load it from init.lua. Safe to run again.
#
#   ./install.sh [--guard-close] [--no-reload]
#
#   --guard-close  make cmd+w and alt+cmd+w refuse to close a workspace tab
#                  with unsaved work (replaces Rex's own bindings for them)
#   --no-reload    don't reload the running Rex server's config
#
# Environment: TINYARMS_BIN_DIR (default ~/.local/bin), REX_CONFIG (Rex's own
# setting for the init.lua path).

emulate -L zsh
setopt err_exit no_unset pipe_fail

REPO=${0:A:h}
TINYARMS=$REPO/dist/tinyarms   # the binary to install
BIN_DIR=${TINYARMS_BIN_DIR:-$HOME/.local/bin}
if [[ -n ${REX_CONFIG:-} ]]; then INIT=$REX_CONFIG
else INIT=${XDG_CONFIG_HOME:-$HOME/.config}/rex/init.lua; fi
CONFIG_DIR=${INIT:h}
guard=0 reload=1
for a in "$@"; do
  case $a in
    --guard-close) guard=1 ;;
    --no-reload) reload=0 ;;
    -h|--help) sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) print -u2 "install.sh: unknown option $a"; exit 2 ;;
  esac
done

fail() { print -u2 -- "install.sh: $*"; exit 1 }
say() { print -- "$*" }
# Stop the background process whose pid is in file $1, if that pid's command
# line ends with $2, as a job's does: a pid file can outlive its process, and
# the pid may now belong to another program.
stop_job() {
  [[ -f $1 ]] || return 0
  local pid=$(<$1)
  if [[ $(ps -o command= -p "$pid" 2>/dev/null) == *"$2" ]]; then kill "$pid" 2>/dev/null || true; fi
}

# ---- checks
[[ $(uname) == Darwin ]] || fail "tinyarms supports macOS only for now"
missing=()
for c in rex git lsof; do command -v $c >/dev/null || missing+=$c; done
(( ${#missing} )) && fail "missing required commands: ${missing[*]}"
[[ -x $TINYARMS ]] || fail "${TINYARMS#$REPO/} is missing; run ./build.sh first (it needs Go)"
command -v gh >/dev/null || say "note: gh isn't installed, so tabs won't show PR state (brew install gh)"
command -v claude >/dev/null || say "note: claude isn't on your PATH; edit ~/.config/tinyarms/agents.conf to choose your agents"

# ---- migrate from rex-ws, tinyarms' old name (once; a no-op afterwards)
old_state=${TINYARMS_HOME:-$HOME/rex-workspaces}/.rex-ws
for p in watch events; do stop_job "$old_state/$p.pid" "rex-ws $p"; done
pkill -f "rex do $old_state/events.lua" 2>/dev/null || true
for old in "$BIN_DIR/rex-ws" "$CONFIG_DIR/rex-ws.lua"; do
  if [[ -L $old ]]; then command rm -f -- "$old"; say "Removed the old link $old"; fi
done
if [[ -f $INIT ]] && grep -q 'require("rex-ws")' "$INIT"; then
  if grep 'require("rex-ws")' "$INIT" | grep -q 'guard_close = true'; then guard=1; fi
  cp "$INIT" "$INIT.bak-rex-ws"
  tmp=$(mktemp); grep -v 'require("rex-ws")' "$INIT" > "$tmp" || true; cat "$tmp" > "$INIT"; command rm -f -- "$tmp"
  say "Replaced rex-ws in $INIT (backup: init.lua.bak-rex-ws)"
fi
if [[ -d $old_state && ! -e ${old_state:h}/.tinyarms ]]; then
  mv "$old_state" "${old_state:h}/.tinyarms"; say "Moved $old_state to ${old_state:h}/.tinyarms"
fi
old_conf=${XDG_CONFIG_HOME:-$HOME/.config}/rex-ws
if [[ -d $old_conf && ! -e ${old_conf:h}/tinyarms ]]; then
  mv "$old_conf" "${old_conf:h}/tinyarms"; say "Moved $old_conf to ${old_conf:h}/tinyarms"
fi

# ---- links
mkdir -p "$BIN_DIR" "$CONFIG_DIR"
ln -sf "$TINYARMS" "$BIN_DIR/tinyarms"
ln -sf "$REPO/rex/tinyarms.lua" "$CONFIG_DIR/tinyarms.lua"
say "Linked $BIN_DIR/tinyarms and $CONFIG_DIR/tinyarms.lua"

# ---- settings
# install.lua is ours, rewritten every time. settings.lua is the user's: made
# once, never touched again, and it wins over install.lua.
TA_CONF=${XDG_CONFIG_HOME:-$HOME/.config}/tinyarms
mkdir -p "$TA_CONF"
# --guard-close stays on for later installs, so updating never turns it off.
if [[ -f $TA_CONF/install.lua ]] && grep -q 'guard_close = true' "$TA_CONF/install.lua"; then guard=1; fi
{
  print -r -- "-- Written by tinyarms' install.sh on every install; put your own settings in settings.lua."
  print -r -- "return {"
  print -r -- "  bin = \"$BIN_DIR/tinyarms\","
  print -r -- "  rex = \"$(command -v rex)\","
  (( guard )) && print -r -- "  guard_close = true,"
  print -r -- "}"
} > "$TA_CONF/install.lua"

# An init.lua line from before these files may carry settings: guard_close
# moves to settings.lua, anything else the user has to move by hand.
old_line=""
[[ -f $INIT ]] && old_line=$(grep 'require("tinyarms")\.setup' "$INIT" || true)
if [[ ! -f $TA_CONF/settings.lua ]]; then
  old_guard="  -- guard_close = true,"
  [[ $old_line == *'guard_close = true'* ]] && old_guard="  guard_close = true,"
  cat > "$TA_CONF/settings.lua" <<EOF
-- Your tinyarms settings. install.sh created this file and never changes it.
-- What you set here wins over install.lua. Reload Rex's config after a change.
return {
  -- Where workspaces live.
  -- home = os.getenv("HOME") .. "/rex-workspaces",

  -- Shortcuts: false for none, or change some (false turns one off).
  -- keys = { new = "ctrl+cmd+n", jump = "ctrl+cmd+g", archive = "ctrl+cmd+a", restore = "ctrl+cmd+r" },

  -- Make cmd+w and alt+cmd+w refuse to close a workspace tab with unsaved work.
$old_guard

  -- Days without activity (agent, commits, file changes) before a tab's label ends in 🕒.
  -- stale_days = 3,

  -- Give each running Claude Code or fx subagent a minimized floating pane in its workspace tab.
  -- subagents = true,

  -- Turn off PR labels, closed-tab handling and saving running agents.
  -- background = false,
}
EOF
  say "Created $TA_CONF/settings.lua for your settings"
fi
if [[ -n $old_line ]]; then
  rest=${old_line#*setup\{}; rest=${rest%\}*}
  rest=$(print -r -- "$rest" | tr ',' '\n' | grep -vE '^[[:space:]]*(bin|rex|guard_close)[[:space:]]*=' | grep -v '^[[:space:]]*$' || true)
  [[ -z $rest ]] || say "note: move these settings from your old init.lua line into $TA_CONF/settings.lua:
$rest"
fi

# ---- init.lua: one line, everything else lives in the files above
line='require("tinyarms")'
if [[ ! -f $INIT ]]; then
  print -l -- '-- Rex configuration. See https://www.superlogical.com/rex/docs/customize/config' '' "$line" > "$INIT"
  say "Created $INIT"
elif grep -q 'require("tinyarms")' "$INIT"; then
  if [[ $(grep 'require("tinyarms")' "$INIT") != $line ]]; then
    cp "$INIT" "$INIT.bak-tinyarms"
    tmp=$(mktemp)
    awk -v line="$line" '/require\("tinyarms"\)/ { print line; next } { print }' "$INIT" > "$tmp" && cat "$tmp" > "$INIT" && command rm -f -- "$tmp"
    say "Updated the tinyarms line in $INIT (backup: init.lua.bak-tinyarms)"
  fi
else
  cp "$INIT" "$INIT.bak-tinyarms"
  print -l -- '' "$line" >> "$INIT"
  say "Added tinyarms to $INIT (backup: init.lua.bak-tinyarms)"
fi

rex config check "$INIT" >/dev/null || fail "rex config check failed for $INIT; your previous file is in init.lua.bak-tinyarms"

# Stop the background processes, so the reload below starts them on this
# code. Only after the check: a broken config must not leave them stopped.
state=${TINYARMS_HOME:-$HOME/rex-workspaces}/.tinyarms
for p in watch subagents; do stop_job "$state/$p.pid" "tinyarms $p"; done   # not a revive prompt: it may be waiting on you
pkill -f "do $state/events.lua" 2>/dev/null || true   # earlier versions' event follower

if (( reload )); then
  rex config reload >/dev/null && say "Reloaded Rex's config."
fi

[[ :$PATH: == *:$BIN_DIR:* ]] || say "note: $BIN_DIR isn't on your PATH; add it to use tinyarms from a terminal"

say "
Done. Next:
  tinyarms repo add ~/path/to/repo      # add the repos you work in
  ctrl+cmd+n                          # New Workspace (or search the palette)"
