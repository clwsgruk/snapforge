#!/bin/sh
set -eu

runtime_home=/tmp/snapcrafters-monitor-home
install -d -m 0700 "$runtime_home/.codex"

for file in auth.json config.toml; do
  if [ -f "/run/host-codex/$file" ]; then
    cp "/run/host-codex/$file" "$runtime_home/.codex/$file"
    chmod 0600 "$runtime_home/.codex/$file"
  fi
done

export HOME="$runtime_home"
export GH_CONFIG_DIR=/run/host-gh
export SNAPCRAFTERS_MONITOR_CODEX_HOME="$runtime_home"

exec snapcrafters-monitor "$@"
