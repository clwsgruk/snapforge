#!/bin/sh
set -eu

runtime_home=/tmp/snapcrafters-monitor-home
install -d -m 0700 "$runtime_home"

export HOME="$runtime_home"
export GH_CONFIG_DIR=/run/host-gh

if gh auth status >/dev/null 2>&1; then
  gh auth setup-git
fi

exec snapcrafters-monitor "$@"
