#!/bin/zsh
# Install rex-ws: link the CLI onto your PATH, link the Lua module into your
# Rex config folder, and load it from init.lua. Safe to run again.
#
#   ./install.sh [--guard-close] [--no-reload]
#
#   --guard-close  make cmd+w and alt+cmd+w refuse to close a workspace tab
#                  with unsaved work (replaces Rex's own bindings for them)
#   --no-reload    don't reload the running Rex server's config
#
# Environment: REX_WS_BIN_DIR (default ~/.local/bin), REX_CONFIG (Rex's own
# setting for the init.lua path).

emulate -L zsh
setopt err_exit no_unset pipe_fail

REPO=${0:A:h}
BIN_DIR=${REX_WS_BIN_DIR:-$HOME/.local/bin}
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
[[ $(uname) == Darwin ]] || fail "rex-ws supports macOS only for now"
missing=()
for c in rex git jq fzf perl lsof; do command -v $c >/dev/null || missing+=$c; done
(( ${#missing} )) && fail "missing required commands: ${missing[*]}"
command -v gh >/dev/null || say "note: gh isn't installed, so tabs won't show PR state (brew install gh)"
command -v claude >/dev/null || say "note: claude isn't on your PATH; set REX_WS_AGENT to the agent new workspaces should start"

# ---- links
mkdir -p "$BIN_DIR" "$CONFIG_DIR"
ln -sf "$REPO/bin/rex-ws" "$BIN_DIR/rex-ws"
ln -sf "$REPO/rex/rex-ws.lua" "$CONFIG_DIR/rex-ws.lua"
say "Linked $BIN_DIR/rex-ws and $CONFIG_DIR/rex-ws.lua"

# ---- init.lua
opts="bin = \"$BIN_DIR/rex-ws\", rex = \"$(command -v rex)\""
(( guard )) && opts+=", guard_close = true"
line="require(\"rex-ws\").setup{ $opts }"
if [[ ! -f $INIT ]]; then
  print -l -- '-- Rex configuration. See https://www.superlogical.com/rex/docs/customize/config' '' "$line" > "$INIT"
  say "Created $INIT"
elif grep -q 'require("rex-ws")' "$INIT"; then
  current=$(grep 'require("rex-ws")' "$INIT")
  if [[ $current != $line ]]; then
    cp "$INIT" "$INIT.bak-rex-ws"
    tmp=$(mktemp)
    awk -v line="$line" '/require\("rex-ws"\)/ { print line; next } { print }' "$INIT" > "$tmp" && cat "$tmp" > "$INIT" && command rm -f -- "$tmp"
    say "Updated the rex-ws line in $INIT (backup: init.lua.bak-rex-ws)"
  fi
else
  cp "$INIT" "$INIT.bak-rex-ws"
  print -l -- '' "$line" >> "$INIT"
  say "Added rex-ws to $INIT (backup: init.lua.bak-rex-ws)"
fi

rex config check "$INIT" >/dev/null || fail "rex config check failed for $INIT; your previous file is in init.lua.bak-rex-ws"

if (( reload )); then
  rex config reload >/dev/null && say "Reloaded Rex's config."
fi

[[ :$PATH: == *:$BIN_DIR:* ]] || say "note: $BIN_DIR isn't on your PATH; add it to use rex-ws from a terminal"

say "
Done. Next:
  rex-ws repo add ~/path/to/repo      # add the repos you work in
  ctrl+cmd+n                          # New Workspace (or search the palette)"
