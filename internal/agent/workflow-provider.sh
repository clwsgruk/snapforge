#!/bin/bash
set -euo pipefail

mode=$1
image=$2
private_root=$3

if [[ "$mode" != required && "$mode" != optional ]]; then
    echo 'Usage: workflow-provider.sh required|optional AGENT_IMAGE PRIVATE_ROOT' >&2
    exit 2
fi
if [[ -z "${SNAPFORGE_OPENROUTER_SECRET:-}" ]]; then
    if [[ "$mode" == optional ]]; then
        echo 'status=provider-unavailable' >> "$GITHUB_OUTPUT"
        exit 0
    fi
    echo 'The repair provider credential is unset.' >&2
    exit 1
fi

token=$SNAPFORGE_OPENROUTER_SECRET
unset SNAPFORGE_OPENROUTER_SECRET
network_launcher=$(dirname -- "${BASH_SOURCE[0]}")/repair-network.sh
credential=$(mktemp "$private_root/snapforge-provider.XXXXXXXX")
trap 'rm -f -- "$credential"' EXIT
printf '%s' "$token" > "$credential"
unset token

bash "$network_launcher" provider "$image" "$(command -v snapforge)" "$credential"
# The running gateway keeps its read-only mount after the host file is unlinked.
rm -f -- "$credential"
bash "$network_launcher" verify "$image"
echo 'status=ready' >> "$GITHUB_OUTPUT"
