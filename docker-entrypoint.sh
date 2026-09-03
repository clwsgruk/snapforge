#!/bin/sh
set -eu

runtime_home=/tmp/snapcrafters-monitor-home
install -d -m 0700 "$runtime_home"

export HOME="$runtime_home"
export GH_CONFIG_DIR=/run/host-gh
exec snapcrafters-monitor "$@"
