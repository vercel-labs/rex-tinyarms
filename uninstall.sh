#!/bin/zsh
# Uninstall tinyarms: stop its background processes, remove it from init.lua,
# and remove the links install.sh made. Your workspaces, their branches, and
# ~/rex-workspaces are left alone.
#
#   ./uninstall.sh [--no-reload]

emulate -L zsh
setopt no_unset pipe_fail

REPO=${0:A:h}
BIN_DIR=${TINYARMS_BIN_DIR:-$HOME/.local/bin}
if [[ -n ${REX_CONFIG:-} ]]; then INIT=$REX_CONFIG
else INIT=${XDG_CONFIG_HOME:-$HOME/.config}/rex/init.lua; fi
CONFIG_DIR=${INIT:h}
STATE_DIR=${TINYARMS_HOME:-$HOME/rex-workspaces}/.tinyarms
reload=1
[[ ${1:-} == --no-reload ]] && reload=0

say() { print -- "$*" }

# Stop background processes (their pid files are in the state folder).
for p in watch events subagents; do
  f=$STATE_DIR/$p.pid
  # Only the job the file is for: a pid reused after a reboot may be another program.
  what="tinyarms $p"; [[ $p == events ]] && what="do $STATE_DIR/events.lua"
  [[ -f $f && $(ps -o command= -p "$(<$f)" 2>/dev/null) == *"$what"* ]] && kill "$(<$f)" 2>/dev/null && say "Stopped tinyarms $p"
done
pkill -f "rex do $STATE_DIR/events.lua" 2>/dev/null   # followers from before they recorded their own pid

# Remove the require line.
if [[ -f $INIT ]] && grep -q 'require("tinyarms")' "$INIT"; then
  cp "$INIT" "$INIT.bak-tinyarms"
  tmp=$(mktemp)
  grep -v 'require("tinyarms")' "$INIT" > "$tmp"; cat "$tmp" > "$INIT"; command rm -f -- "$tmp"
  say "Removed tinyarms from $INIT (backup: init.lua.bak-tinyarms)"
fi

# Remove links, only if they point into this repo.
for link in "$BIN_DIR/tinyarms" "$CONFIG_DIR/tinyarms.lua"; do
  [[ -L $link && $(readlink "$link") == $REPO/* ]] && command rm -f -- "$link" && say "Removed $link"
done

# install.lua is install.sh's; settings.lua is yours and stays.
TA_CONF=${XDG_CONFIG_HOME:-$HOME/.config}/tinyarms
[[ -f $TA_CONF/install.lua ]] && command rm -f -- "$TA_CONF/install.lua" && say "Removed $TA_CONF/install.lua"

(( reload )) && rex config reload >/dev/null 2>&1 && say "Reloaded Rex's config."

say "Your workspaces and branches are untouched. Delete ${STATE_DIR:h} yourself if you no longer want them."
