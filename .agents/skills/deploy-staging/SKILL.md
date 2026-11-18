---
name: deploy-staging
description: Deploy a committed Snapforge revision to the snapforge-staging host, validate the recreated service and served frontend, and remove superseded staging images. Use only when the user asks to deploy or update this application's staging environment; do not use for Hermes production deployments.
---

# Deploy Staging

Deploy only when the user has explicitly requested a staging deployment. Invocation does not authorize production changes, enabling write actions, resetting state, or changing host configuration.

The deployment helper is [scripts/deploy.sh](scripts/deploy.sh). Run it on the host
from the Snapforge checkout after launching its Workshop for local checks:

```bash
./.agents/skills/deploy-staging/scripts/deploy.sh
```

The helper:

- requires a clean `main` worktree whose `HEAD` is present at `origin/main`;
- runs the repository's install, generate, check, and test Workshop actions;
- streams the committed tree to a private temporary build context on `snapforge-staging`;
- builds an immutable `snapforge:staging-<short-sha>` image with the full revision as an OCI label;
- records but does not change the staging write-actions setting, atomically updates only the image in `.env`, recreates the Compose service, and rolls back the image selection if activation or validation fails;
- verifies Docker health, the running image/tag and revision label, the local health endpoint, the tailnet health endpoint, and byte-identical HTML through Tailscale Serve;
- after validation, retains the active image and one rollback image by default and removes only older `snapforge:staging-*` tags. It never runs a broad image or builder prune.

The host runner is a separate systemd service using `/usr/local/bin/snapforge`.
When a revision changes its Unix-socket protocol, update that binary from the
same staging image and restart `snapcrafters-monitor-runner.service`; verify the
runner socket after restart. The helper does not update the host runner.

Use `--skip-local-checks` only when all four Workshop actions have already passed for the exact clean revision during the current work. Use `--keep-images N` when the user asks for a different retention count; `N` includes the active image and must be at least one. Run `--help` for connection and source overrides.
Set `DEPLOY_STAGING_SSH_IDENTITY` to an empty string when the staging host uses Tailscale SSH instead of a local private key.

Do not manually synchronize the host's old `/home/jon/snapforge` checkout. It is not the deployment source of truth. Do not copy `.git`, ignored files, runtime state, credentials, logs, or generated `internal/httpserver/dist` assets; the Docker build regenerates and embeds the frontend.

If deployment fails, report the failed phase and whether rollback succeeded. Do not clean the newly built image after a failed activation because it is diagnostic evidence. Do not claim completion unless the helper reaches its final deployment summary.

On success, report:

- the full source revision and immutable image tag;
- the local checks that ran, or the exact prior evidence used when they were skipped;
- container health and both endpoint validations;
- the unchanged write-actions setting;
- the number of stale image tags removed and the retained rollback image;
- that the live staging endpoint now serves the new embedded bundle;
- scoped `git status`, confirming no runtime state, generated assets, credentials, or logs entered the source worktree.
