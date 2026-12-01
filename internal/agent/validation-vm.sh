#!/bin/bash
set -euo pipefail

bridge=sfvalid0
template=snapforge-validator-template
blocked=(10.0.0.0/8 100.64.0.0/10 127.0.0.0/8 169.254.0.0/16 172.16.0.0/12 192.168.0.0/16)
# Snapcraft 9.2.2, amd64, from the official Snap Store. The runtime SHA-256
# covers the exact Spread executable admitted by the reviewed guest policy.
snapcraft_revision=19607
spread_sha256=3cf5c61cd0be4a2c97cef84f6c33ef168c0b1424006208a90357c6c613f54651

guest() {
    lxc exec "local:$template" --mode=non-interactive -- /usr/bin/env -i \
        PATH=/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/snap/bin HOME=/root LANG=C.UTF-8 "$@"
}

case "$1" in
    prepare)
        worker=$2
        actionlint=$3
        if ! command -v lxc >/dev/null || ! sudo test -c /dev/kvm || ! sudo test -r /dev/kvm || ! sudo test -w /dev/kvm; then
            echo 'Native validation needs a working local LXD daemon and /dev/kvm.' >&2
            exit 1
        fi
        lxc query local:/1.0 >/dev/null
        lxc network create "local:$bridge" ipv4.address=10.90.240.1/24 ipv4.nat=true ipv6.address=none
        sudo iptables -I INPUT -i "$bridge" -j DROP
        sudo iptables -I INPUT -i "$bridge" -p udp --dport 67 -j ACCEPT
        sudo iptables -I INPUT -i "$bridge" -d 10.90.240.1/32 -p udp --dport 53 -j ACCEPT
        sudo iptables -I INPUT -i "$bridge" -d 10.90.240.1/32 -p tcp --dport 53 -j ACCEPT
        for subnet in "${blocked[@]}"; do
            sudo iptables -I FORWARD -i "$bridge" -d "$subnet" -j DROP
        done
        sudo ip6tables -I INPUT -i "$bridge" -j DROP
        sudo ip6tables -I FORWARD -i "$bridge" -j DROP

        lxc launch ubuntu:26.04 "local:$template" --vm --network "$bridge" \
            -c limits.cpu=2 -c limits.memory=4GiB -d root,size=25GiB
        lxc query "local:/1.0/instances/$template" | jq -e --arg bridge "$bridge" '
            (.metadata // .).expanded_devices | length == 2 and
            (.root.type == "disk" and .root.path == "/" and .root.pool != "" and (.root.source // "") == "") and
            any(.[]; .type == "nic" and .network == $bridge)
        ' >/dev/null
        deadline=$((SECONDS + 180))
        until guest /usr/bin/true >/dev/null 2>&1; do
            if (( SECONDS >= deadline )); then
                echo 'LXD could not boot the isolated validation VM and connect to its guest agent.' >&2
                exit 1
            fi
            sleep 2
        done
        guest /usr/bin/cloud-init status --wait
        guest /usr/bin/apt-get update
        guest /usr/bin/apt-get install --no-install-recommends -y desktop-file-utils git squashfs-tools
        guest /usr/bin/snap install lxd --channel=6/stable
        guest /usr/bin/snap install snapcraft --classic --revision="$snapcraft_revision"
        guest /usr/bin/snap refresh --hold=24h snapcraft
        spread="/snap/snapcraft/$snapcraft_revision/libexec/snapcraft/craft.spread"
        installed=$(guest /usr/bin/readlink -f /snap/snapcraft/current)
        actual=$(guest /usr/bin/sha256sum "$spread")
        if [[ "$installed" != "/snap/snapcraft/$snapcraft_revision" || "${actual%% *}" != "$spread_sha256" ]]; then
            echo 'The installed Snapcraft revision or bundled Spread checksum did not match the audited runtime.' >&2
            exit 1
        fi
        guest /usr/bin/ln -s "$spread" /usr/local/bin/craft.spread
        guest /snap/bin/lxd waitready --timeout=120
        guest /snap/bin/lxd init --auto
        lxc file push "$worker" "local:$template/usr/local/bin/snapforge-validator"
        lxc file push "$actionlint" "local:$template/usr/local/bin/actionlint"
        guest /usr/bin/chmod 0755 /usr/local/bin/snapforge-validator /usr/local/bin/actionlint
        guest /usr/local/bin/snapforge-validator repair validate --help >/dev/null
        guest /snap/bin/lxc info >/dev/null
        lxc stop "local:$template" --timeout=120
        ;;
    cleanup)
        if command -v lxc >/dev/null; then
            lxc list local: snapforge-validator- --format=csv -c n | while IFS= read -r instance; do
                if [[ "$instance" =~ ^snapforge-validator-(template|attempt-[0-9a-f]{16})$ ]]; then
                    lxc delete --force "local:$instance"
                fi
            done
            lxc network delete "local:$bridge" || true
        fi
        sudo iptables -D INPUT -i "$bridge" -j DROP 2>/dev/null || true
        sudo iptables -D INPUT -i "$bridge" -p udp --dport 67 -j ACCEPT 2>/dev/null || true
        sudo iptables -D INPUT -i "$bridge" -d 10.90.240.1/32 -p udp --dport 53 -j ACCEPT 2>/dev/null || true
        sudo iptables -D INPUT -i "$bridge" -d 10.90.240.1/32 -p tcp --dport 53 -j ACCEPT 2>/dev/null || true
        for subnet in "${blocked[@]}"; do
            sudo iptables -D FORWARD -i "$bridge" -d "$subnet" -j DROP 2>/dev/null || true
        done
        sudo ip6tables -D INPUT -i "$bridge" -j DROP 2>/dev/null || true
        sudo ip6tables -D FORWARD -i "$bridge" -j DROP 2>/dev/null || true
        ;;
    *)
        echo 'Usage: validation-vm.sh prepare WORKER ACTIONLINT | cleanup' >&2
        exit 2
        ;;
esac
