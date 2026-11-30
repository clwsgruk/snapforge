# Hermes maintenance runner contract

Host requirements for the application. Deployment configuration and the operational
runbook belong to private `clwsgruk/workspace`.

## Process boundary

Run both processes from the same release. Both are the legacy binary built from
`./cmd/snapforge-legacy` and installed as `snapforge`; `./cmd/snapforge` is
the GitHub Actions worker and does not provide these commands.

| Process | Owns |
| --- | --- |
| `snapforge serve` | DBOS, `monitor.db`, GitHub credentials, dashboard and PR submission |
| `snapforge runner` | Host binary under a dedicated non-root login user; rootless Podman and Snapcraft/LXD; no GitHub token |

Share the runner root at the same absolute path and a maintenance-group Unix socket
with mode `0660`; map that GID into the monitor container. Never mount Podman, Docker
or LXD sockets into monitor/agent containers. The host runner uses the LXD CLI.

## Runtime tuning

Requests select a host-owned profile and validated model (`CODEX_MODEL`), CPU,
memory, process-limit and timeout options. Images, commands, networks, arbitrary
environment, capabilities and credential mounts are not tunable. Options apply to
a profile copy; dispatched/queued requests retain theirs.
For the `codex` profile, Snapforge supplies `gpt-6.2-sol` when `CODEX_MODEL` is
absent. An explicit profile model or saved dashboard override takes precedence.
The runner mounts a read-only `/etc/codex/config.toml` with
`model_reasoning_effort = "medium"` as the system default. Codex images should
reserve that path for the runner. Higher-precedence Codex configuration and
explicit CLI flags can override the effort.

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

The digest-pinned agent image reads `MAINTENANCE_TASK`, edits `/workspace`, and writes
`/output/result.json`: `maintenance-agent-result-v1` summary and optional verification
notes. Remediation outputs also include `pr_title` and an ordered `commits` array
of `{subject, body, paths}` as described in [remediators](remediators.md).
The runner derives a binary-capable patch from uncommitted worktree edits;
the authenticated harness creates the planned commits, not the container.

Git metadata is read-only in the container. Host Git rejects executable configuration,
unsafe transports and cached origins that do not match the task repository. The
container can write provider output, not host logs or patches; each invocation has
fresh, private outputs. Provider results are bounded regular files and cannot nominate
host paths. Artifact ingestion rejects escaping paths, symlinks and special files.

## Failure-specific validation tools

Read-only `POST /v1/check-tools` checks `snapcraft`, `actionlint`, `unsquashfs` and
`desktop-file-validate` at remediation admission and each agent invocation. Missing
tools/capabilities produce a notice, not installation or build-only validation.

Commands constrain actionlint, desktop-file-validate and desktop-only unsquashfs:
no arbitrary shells, linter executable overrides or unscoped/out-of-root extraction.
Workflow/desktop reads are bounded; escaping symlinks are rejected.

Native Snapcraft validation runs `snapcraft clean --use-lxd` after each build or
test attempt, including rejected and cancelled attempts. The runner also exposes
a narrow host cleanup operation for the scheduled DBOS fallback. It only deletes
stopped `snapcraft-*` instances in the `snapcraft` LXD project after at least
three hours of age and last use. Running instances and the reusable base image
remain untouched. Deploy the host runner binary from the same revision as the
dashboard image so the scheduled operation is available.

## Verification

Keep `SNAPFORGE_WRITE_ACTIONS=false` during preflight. As the runner user:

```bash
podman info --format '{{.Host.Security.Rootless}}'
snapcraft version
lxc info
snapforge --config /path/to/config.yaml runner
```

Use a disposable container on the configured network to verify:

- public HTTPS and DNS work; `100.100.100.100`, RFC1918, tailnet and
  `169.254.169.254` are unreachable;
- engine/LXD sockets and GitHub credentials are absent;
- execution is rootless, read-only, capability-free and resource-limited, with
  `no-new-privileges`;
- a representative snap packs through LXD and declared Snapcraft tests run.

Record versions/checks in the external runbook. Verify both processes' health,
served assets, execution projection, hourly schedule and repository children from a
manual scan. Observe the [DBOS version boundary](dbos-pipeline.md#persistence-recovery-and-decisions).
With separately authorized writes, verify repair evidence, fork staging and PR
creation only after bound approval.

## Tailscale dashboard boundary

Set `dashboard-approver` to the exact human identity. The Tailscale-aware proxy and
CSRF configuration must satisfy [dashboard authorization](safety-model.md#dashboard-authorization).
