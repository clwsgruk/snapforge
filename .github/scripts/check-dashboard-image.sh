#!/usr/bin/env bash
set -euo pipefail

image=$1
[[ $(docker image inspect --format '{{.Config.User}}' "$image") == 1000:1000 ]]
docker run --rm --network none "$image" --help

# With no mounted key, the default command must get as far as loading the
# credential. This exercises the shipped entrypoint, config path and user.
status=0
output=$(docker run --rm --network none "$image" 2>&1) || status=$?
printf '%s\n' "$output"
[[ $status == 1 ]]
grep -Fq 'read operator App key /run/secrets/snapforge-operator-key' <<<"$output"
