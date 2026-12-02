#!/bin/bash
set -euo pipefail

network=snapforge-repair
egress=snapforge-repair-egress
mirror=10.89.250.2
provider=10.89.250.3
restricted=(--pull=never --read-only --cap-drop=all --security-opt=no-new-privileges --userns=keep-id:uid=1000,gid=1000)

case "$1" in
    prepare)
        image=$2
        config=$(mktemp)
        trap 'rm -f -- "$config"' EXIT
        # The pinned worker still uses the original fixed Podman addresses.
        sed -e 's/^http_port .*/http_port 10.89.250.2:3128/' \
            -e 's|^acl agent_net src .*|acl agent_net src 10.89.250.0/24|' \
            "$(dirname -- "${BASH_SOURCE[0]}")/container/mirrors.conf" > "$config"
        podman network create --internal --subnet=10.89.250.0/24 --gateway=10.89.250.1 "$network"
        podman network create "$egress"

        podman run --detach --rm --name "$network-mirrors" "${restricted[@]}" \
            --network "$network:ip=$mirror" --network "$egress" \
            --volume "$config:/etc/squid/snapforge.conf:ro,Z" \
            --entrypoint /usr/sbin/squid "$image" -N -f /etc/squid/snapforge.conf
        ;;
    provider)
        image=$2
        worker=$3
        credential=$4
        podman run --detach --rm --name "$network-provider" "${restricted[@]}" \
            --network "$network:ip=$provider" --network "$egress" \
            --volume "$worker:/usr/local/bin/snapforge:ro,Z" \
            --volume "$credential:/run/provider-key:ro,Z" \
            --entrypoint /usr/local/bin/snapforge "$image" serve-gateway \
            --listen="$provider:8081" --credential=/run/provider-key
        ;;
    verify)
        image=$2
        common=(--rm "${restricted[@]}" --network "$network" --entrypoint curl)
        podman run "${common[@]}" "$image" --fail --silent --show-error \
            --retry 3 --retry-connrefused --max-time 10 \
            "http://$provider:8081/health" --output /dev/null
        podman run "${common[@]}" "$image" --fail --silent --show-error \
            --proxy "http://$mirror:3128" --max-time 30 --head https://proxy.golang.org/ --output /dev/null
        if podman run "${common[@]}" "$image" --fail --silent \
            --proxy "http://$mirror:3128" --max-time 10 --head https://openrouter.ai/ --output /dev/null; then
            echo 'Provider bypass was reachable through the mirror proxy.' >&2
            exit 1
        fi
        if podman run "${common[@]}" "$image" --fail --silent \
            --noproxy '*' --max-time 10 --head https://proxy.golang.org/ --output /dev/null; then
            echo 'Direct internet egress was reachable from the internal agent network.' >&2
            exit 1
        fi
        ;;
    cleanup)
        podman rm --force --ignore "$network-provider" "$network-mirrors"
        status=0
        podman network rm --force "$network" "$egress" || status=$?
        # Podman 5 reports an already absent network as 1 and other
        # failures with different exit codes.
        if (( status == 1 )); then
            exit 0
        fi
        exit "$status"
        ;;
    *)
        echo 'Usage: repair-network.sh prepare|provider|verify|cleanup' >&2
        exit 2
        ;;
esac
