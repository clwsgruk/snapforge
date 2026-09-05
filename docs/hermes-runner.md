# Hermes maintenance runner contract

The application repository does not own Hermes deployment configuration. This document defines the host contract that the private `clwsgruk/workspace` runbook and Compose configuration must satisfy and verify.

## Process boundary

Run two processes from the same application release:

- `snapcrafters-monitor serve` owns DBOS, `monitor.db`, GitHub credentials, the dashboard, and PR submission.
- `snapcrafters-monitor runner` runs from the host binary as a dedicated non-root login user and owns rootless Podman plus Snapcraft/LXD. It has no GitHub token.

They share only the configured runner root and a mode `0660` Unix socket owned by a dedicated maintenance group. If the monitor is containerized, map that group GID and bind-mount the runner root at the same absolute path on both sides so returned paths cannot be reinterpreted. Do not mount a Podman, Docker, or LXD socket into the monitor service. The runner talks to local LXD through the host CLI; agent containers receive neither socket.

## Runtime tuning

The monitor sends a configured profile name plus typed runtime options for model,
CPU quota, memory limit, process limit, and timeout. The runner validates these
options before preparing a workspace and overlays them onto a copy of its own
profile. It never accepts replacement images, commands, networks, arbitrary
environment variables, capabilities, or credential mounts in these requests.
Only the `CODEX_MODEL` environment entry is tunable through the model field.

The monitor resolves saved overrides before each request. Already dispatched
requests, including those waiting for the runner's execution slot, retain their
original options. The host's configured profiles are never mutated by tuning.

Deploy the monitor and host runner binary together when introducing this protocol
extension. An older runner rejects the new fields instead of silently ignoring
them. Recreating only the Compose monitor service is insufficient; the external
deployment runbook must update and restart the dedicated host runner as well.
No host paths, credentials, networks, or write-action settings need changing.

## One-time host preparation

As an administrator:

1. Install Podman, Snapcraft, LXD, Git, actionlint, squashfs-tools, desktop-file-utils, and the application binary/image.
2. Create the dedicated runner user and add it to the host `lxd` group. Run `lxd init --minimal` if LXD is not initialized.
3. Enable lingering for that user so its rootless Podman runtime survives logout: `loginctl enable-linger <runner-user>`.
4. Create a dedicated maintenance group containing the runner identity and the monitor container GID. Pre-create the state-owned runner/socket directory with that group, the setgid bit, and mode `2770`. The socket is recreated as mode `0660`.
5. Create the configured rootless Podman network (for example `podman network create maintenance-egress`).
6. Apply an outbound firewall policy for the runner UID that rejects loopback IP, RFC1918, link-local, carrier-grade NAT/Tailscale (`100.64.0.0/10`), cloud metadata, and IPv6 ULA/link-local destinations. Permit DNS and public internet destinations. Keep Unix-domain socket traffic available. This policy covers both the agent container's rootless egress and runner subprocesses.
7. Put each provider credential at the configured source path, owned by the runner user with mode `0600` files and no group/world access. Credentials are mounted read-only only for profiles that declare them.

The agent image must be digest-pinned. It reads `MAINTENANCE_TASK`, leaves remediation edits uncommitted in `/workspace`, and writes `/output/result.json` conforming to `maintenance-agent-result-v1`, including a summary and optional verification notes. The runner derives a canonical binary-capable patch from the resulting worktree; it does not trust a provider-supplied patch. This contract permits Codex, Pi, OpenRouter-backed agents, or another implementation without changing orchestration code.

## Preflight and proof

### Failure-specific validation tools

Policy `triage-v7` uses DBOS runtime version `maintenance-v2`; review the
[pending-execution upgrade boundary](dbos-pipeline.md#persistence-recovery-and-decisions)
before updating a nonempty deployment. It also adds a read-only
`POST /v1/check-tools` runner call. The monitor
checks the host's executables before admitting a remediation agent, and again at
agent invocation. The allowlisted tools are `snapcraft`, `actionlint`, `unsquashfs`
and `desktop-file-validate`. Missing tools produce an actionable notice, not a
fallback to build-only validation. The harness does not install packages itself.

The command endpoint additionally permits narrowly constrained actionlint,
desktop-file-validate and desktop-only unsquashfs invocations. It does not accept
arbitrary shell commands, linter executable overrides, extraction destinations
outside the runner root, or unscoped archive extraction. Workflow/desktop file
reads are bounded and reject escaping symlinks.

Deploy the host runner binary **and** the monitor when introducing this policy.
An older runner lacks the preflight endpoint and fails closed. Install actionlint
using its [official installation instructions](https://github.com/rhysd/actionlint/blob/main/docs/install.md),
and obtain `unsquashfs` / `desktop-file-validate` from the host distribution's
`squashfs-tools` / `desktop-file-utils` packages. Record installed versions in the
external deployment evidence; no host changes are performed by a source commit.

### Verification

Run these checks as the runner user before enabling `write-actions`:

```bash
podman info --format '{{.Host.Security.Rootless}}'
snapcraft version
lxc info
snapcrafters-monitor --config /path/to/config.yaml runner
```

Then execute a disposable profile/container on `maintenance-egress` and record evidence that:

- a public HTTPS endpoint and public DNS resolve successfully;
- `100.100.100.100`, RFC1918 addresses, the tailnet range, and `169.254.169.254` cannot be reached;
- `/run/podman/podman.sock`, `/var/run/docker.sock`, the LXD socket, and GitHub credentials are absent;
- the container is rootless, read-only, capability-free, resource-limited, and has `no-new-privileges`;
- a representative snap builds with `snapcraft pack --use-lxd --output <file>` and declared `snapcraft test` tests run.

Do not enable writes until all checks are captured in the private Hermes runbook. Keep `SNAPCRAFTERS_MONITOR_WRITE_ACTIONS=false` during preflight.

## Tailscale dashboard boundary

Terminate dashboard access at the Tailscale-aware reverse proxy. Configure it to overwrite (not append) the configured identity header and forward only from the explicitly configured proxy CIDRs. Set `dashboard-approver` to the exact header value for the human approver. Mutations additionally require a same-origin, strict-cookie CSRF token. Direct requests, a different identity, missing/invalid tokens, and an unset approver fail closed.

## Operational verification

After starting runner and monitor, verify the health endpoint, the dashboard execution projection, and the DBOS hourly schedule. Trigger a manual scan and confirm repository-scoped child workflows appear. For a controlled non-transient fixture, prove that agent and validation artifacts are created and a branch is pushed to `clwsgruk/<repo>`, while no PR exists. Approve the bound action in the dashboard and only then confirm the PR is created.
