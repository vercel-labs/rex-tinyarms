#!/bin/zsh
# Build tinyarms for this machine into dist/tinyarms, which install.sh
# installs. Needs Go.
#
#   ./build.sh

emulate -L zsh
setopt err_exit no_unset pipe_fail

cd "${0:A:h}"
command -v go >/dev/null || { print -u2 "build.sh: Go is required to build tinyarms (https://go.dev/dl/)"; exit 1 }
go build -o dist/tinyarms ./cmd/tinyarms
print "Built dist/tinyarms. Next: ./install.sh"
