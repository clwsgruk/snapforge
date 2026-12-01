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
        root=$3
        podman network create --internal --subnet=10.89.250.0/24 --gateway=10.89.250.1 "$network"
        podman network create "$egress"

        cat >"$root/mirrors.conf" <<'SQUID'
http_port 10.89.250.2:3128
visible_hostname snapforge-mirrors
acl agent_net src 10.89.250.0/24
acl allowed_sites dstdomain models.dev .models.dev
acl allowed_sites dstdomain proxy.golang.org sum.golang.org storage.googleapis.com
acl allowed_sites dstdomain registry.npmjs.org .npmjs.org
acl allowed_sites dstdomain pypi.org files.pythonhosted.org
acl allowed_sites dstdomain deb.debian.org security.debian.org archive.ubuntu.com security.ubuntu.com
acl allowed_ports port 80 443
acl ssl_ports port 443
acl connect method CONNECT
http_access deny connect !ssl_ports
http_access allow agent_net allowed_sites allowed_ports
http_access deny all
cache deny all
access_log none
cache_log /dev/stderr
pid_filename none
coredump_dir /tmp
SQUID

        podman run --detach --rm --name "$network-mirrors" "${restricted[@]}" \
            --network "$network:ip=$mirror" --network "$egress" \
            --volume "$root/mirrors.conf:/etc/squid/snapforge.conf:ro,Z" \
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
