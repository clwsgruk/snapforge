# Hermes maintenance runner contract

The private `clwsgruk/workspace` repository owns deployment configuration and the
operational runbook. This contract defines the application's host requirements.

## Process boundary

Run both processes from the same release:

| Process | Owns |
| --- | --- |
| `snapcrafters-monitor serve` | DBOS, `monitor.db`, GitHub credentials, dashboard and PR submission |
| `snapcrafters-monitor runner` | Host binary under a dedicated non-root login user; rootless Podman and Snapcraft/LXD; no GitHub token |

Share the runner root and a maintenance-group Unix socket, mode `0660`. For a
containerized monitor, map the group GID and mount the root at the same absolute
path on both sides. Do not mount Podman, Docker or LXD sockets into the monitor
or agent containers. The host runner accesses LXD through its CLI.

## Runtime tuning

Requests select a host-owned profile plus typed model, CPU, memory, process-limit
and timeout options. The runner validates them and overlays a profile copy;
only `CODEX_MODEL` is tunable through the model field. Requests cannot supply
replacement images, commands, networks, arbitrary environment, capabilities or
credential mounts. Dispatched requests retain their options, including while
queued; host profiles are not mutated.

## Host preparation

1. Install Podman, Snapcraft, LXD, Git, actionlint, squashfs-tools, desktop-file-utils
   and the application binary/image. Use the
   [actionlint installation guide](https://github.com/rhysd/actionlint/blob/main/docs/install.md)
   and distribution packages for `unsquashfs` / `desktop-file-validate`.
2. Create the runner user, add it to `lxd`, and initialize LXD if needed with
   `lxd init --minimal`. Enable lingering: `loginctl enable-linger <runner-user>`.
3. Create a maintenance group for runner and monitor GID. Pre-create the shared
   runner/socket directory with that group, setgid and mode `2770`.
4. Create the configured rootless Podman network, e.g.
   `podman network create maintenance-egress`.
5. Apply outbound firewall policy to the runner UID: reject loopback, RFC1918,
   link-local, carrier-grade NAT/Tailscale (`100.64.0.0/10`), cloud metadata and
   IPv6 ULA/link-local destinations. Permit DNS, public internet and Unix sockets.
   This covers agent egress and runner subprocesses.
6. Store provider credentials under the runner identity with mode `0600` and no
   group/world access. Only declaring profiles receive read-only credential mounts.

The digest-pinned agent image reads `MAINTENANCE_TASK`, leaves uncommitted edits
in `/workspace` and writes `/output/result.json` using `maintenance-agent-result-v1`
(summary and optional verification notes). The runner derives a binary-capable
patch from the worktree rather than trusting a provider-supplied patch.

## Failure-specific validation tools

The read-only `POST /v1/check-tools` endpoint checks `snapcraft`, `actionlint`,
`unsquashfs` and `desktop-file-validate` before remediation admission and each agent
invocation. Missing capabilities/tools fail closed with a notice; the harness does
not install packages or substitute build-only validation.

The command endpoint permits constrained actionlint, desktop-file-validate and
desktop-only unsquashfs invocations. It rejects arbitrary shells, linter executable
overrides, extraction outside the runner root and unscoped archive extraction.
Workflow/desktop reads are bounded and reject escaping symlinks.

## Verification

Keep `SNAPCRAFTERS_MONITOR_WRITE_ACTIONS=false` during preflight. As the runner user:

```bash
podman info --format '{{.Host.Security.Rootless}}'
snapcraft version
lxc info
snapcrafters-monitor --config /path/to/config.yaml runner
```

Use a disposable container on the configured network to verify:

- public HTTPS and DNS work; `100.100.100.100`, RFC1918, tailnet and
  `169.254.169.254` are unreachable;
- engine/LXD sockets and GitHub credentials are absent;
- execution is rootless, read-only, capability-free and resource-limited, with
  `no-new-privileges`;
- a representative snap packs through LXD and declared Snapcraft tests run.

Record tool versions and checks in the external runbook before enabling writes.
Start/restart both runner and monitor, observing the
[DBOS version boundary](dbos-pipeline.md#persistence-recovery-and-decisions).
Verify health, served frontend assets, execution projection and hourly schedule.
A manual scan must produce repository-scoped children. With separately authorized
writes, a controlled repair must produce agent/validation evidence and a fork
branch, with a PR created only after bound dashboard approval.

## Tailscale dashboard boundary

The Tailscale-aware reverse proxy must overwrite the identity header and forward
from configured trusted CIDRs. Set `dashboard-approver` to the exact human identity.
Mutations also require same-origin, strict-cookie CSRF protection; direct requests,
wrong/missing identity or tokens, and an unset approver fail closed. See
[dashboard authorization](safety-model.md#dashboard-authorization).
