#!/bin/zsh
# Install tinyarms: link the CLI onto your PATH, link the Lua module into your
# Rex config folder, and load it from init.lua. Safe to run again.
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

# ---- checks
[[ $(uname) == Darwin ]] || fail "tinyarms supports macOS only for now"
missing=()
for c in rex git jq fzf perl lsof; do command -v $c >/dev/null || missing+=$c; done
(( ${#missing} )) && fail "missing required commands: ${missing[*]}"
command -v gh >/dev/null || say "note: gh isn't installed, so tabs won't show PR state (brew install gh)"
command -v claude >/dev/null || say "note: claude isn't on your PATH; edit ~/.config/tinyarms/agents.conf to choose your agents"

# ---- migrate from rex-ws, tinyarms' old name (once; a no-op afterwards)
old_state=${TINYARMS_HOME:-$HOME/rex-workspaces}/.rex-ws
for p in watch events; do
  if [[ -f $old_state/$p.pid ]]; then kill "$(<$old_state/$p.pid)" 2>/dev/null || true; fi
done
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
ln -sf "$REPO/bin/tinyarms" "$BIN_DIR/tinyarms"
ln -sf "$REPO/rex/tinyarms.lua" "$CONFIG_DIR/tinyarms.lua"
say "Linked $BIN_DIR/tinyarms and $CONFIG_DIR/tinyarms.lua"

# ---- init.lua
# Keep options set by an earlier install, so updating doesn't turn them off.
if [[ -f $INIT ]] && grep 'require("tinyarms")' "$INIT" | grep -q 'guard_close = true'; then guard=1; fi
opts="bin = \"$BIN_DIR/tinyarms\", rex = \"$(command -v rex)\""
(( guard )) && opts+=", guard_close = true"
line="require(\"tinyarms\").setup{ $opts }"
if [[ ! -f $INIT ]]; then
  print -l -- '-- Rex configuration. See https://www.superlogical.com/rex/docs/customize/config' '' "$line" > "$INIT"
  say "Created $INIT"
elif grep -q 'require("tinyarms")' "$INIT"; then
  current=$(grep 'require("tinyarms")' "$INIT")
  if [[ $current != $line ]]; then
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

if (( reload )); then
  rex config reload >/dev/null && say "Reloaded Rex's config."
fi

[[ :$PATH: == *:$BIN_DIR:* ]] || say "note: $BIN_DIR isn't on your PATH; add it to use tinyarms from a terminal"

say "
Done. Next:
  tinyarms repo add ~/path/to/repo      # add the repos you work in
  ctrl+cmd+n                          # New Workspace (or search the palette)"
