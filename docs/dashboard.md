# Operate the Snapforge dashboard

[Start the server](#configuration-and-startup) · [Follow a scan](#check-scan-coverage-and-ownership) · [Review a repair](#review-or-approve-a-repair) · [Check health](#time-and-health-semantics)

## Configuration and startup

On the operator host, pull the image and check its label against the intended `main` commit.

```sh
image=ghcr.io/clwsgruk/snapforge-dashboard:latest
docker pull "$image"
docker image inspect --format '{{ index .Config.Labels "org.opencontainers.image.revision" }}' "$image"
```

For a local build, run `docker build --file frontend/Dockerfile --target dashboard --tag snapforge-dashboard .`
at the repository root and set `image=snapforge-dashboard`.

1. Copy [dashboard.example.yaml](../frontend/dashboard.example.yaml) to
   `/etc/snapforge/dashboard.yaml`. Keep `workflow-ref: main`. The example reads
   `dashboard.json` from `clwsgruk/snapforge` on `refs/heads/data`.
2. Set `public-url` to the browser origin and `allowed-hosts` to exact Host values
   including non-default ports. Check the [operator App and audit identity](safety-model.md#dashboard-authorization).
3. Store exactly one [RSA private key](../internal/github/app_auth.go) (PKCS#1 or PKCS#8 PEM)
   at `/etc/snapforge/operator-key`. Give container UID 1000 read access to both
   files. Publish the port on host loopback.

```sh
docker run --detach --name snapforge-dashboard --publish 127.0.0.1:8080:8080 \
  --mount type=bind,src=/etc/snapforge/dashboard.yaml,dst=/etc/snapforge/dashboard.yaml,readonly \
  --mount type=bind,src=/etc/snapforge/operator-key,dst=/run/secrets/snapforge-operator-key,readonly \
  "$image"
```

Open the configured URL. Check [health](#time-and-health-semantics) and verify that
the JavaScript and CSS referenced by the served index load. Restart after config changes.

For a standalone server, set `listen` to loopback and `github-app-key-file` to the
host path. Run `snapforge-dashboard --config /etc/snapforge/dashboard.yaml`.
Add `--quiet` for errors only.

## Operations interface

**Pending decisions** lists available actions. **Repair status** shows other current
repairs. Expand **Empty sections** to check which queues have no items.

| To find | Open |
| --- | --- |
| Owning workflow, attempts and job logs | **Operations** → operation → **GitHub Actions** |
| Published prompts, replies and costs | **Agent Runs** → session |
| Actor, decision or effect | **Audit log** → event → owning operation |
| Classifier activity or data growth | **Analytics** → [assessments](classifier-analytics.md) or [measurement details](observability.md#growth) |

Filter by repository, then click a row or press Enter or Space on its title.
**Open full screen** preserves open evidence. Close the fly-out with Escape,
Close or the backdrop to return to the filtered page.

### Check scan coverage and ownership

Select **Run monitor** on the live dashboard. Save the request ID from the
confirmation. **View scan** appears when the scan is published. Open its
[monitor report](actions-pipeline.md#follow-a-monitor-run) to check coverage and reservations.

Follow work in **Operations** while jobs run. New decisions appear after the
monitor finishes. [Maintenance](observability.md#recover-an-interrupted-run) can
release them after an interruption.

### Review or approve a repair

1. Open **Pending decisions → Review repair proposal**. Check the outcome and
   **Latest repair attempt**. Compare the agent summary with the recorded validator results.
2. Expand **Validators** for command logs and **Files → Patch** for the change.
   **View full transcript** opens the matching session. Back returns to the attempt.
   Unmatched files remain under **Repair patches and logs**.
3. Use **View staged diff** to compare the exact base and fork commits. Validation
   can succeed even when [staging fails or is skipped](remediators.md#recovery-and-support-operations).
4. Choose a control on the proposal card.

| Control | Effect |
| --- | --- |
| **Approve and open PR** | Authorize opening or reusing a PR for those commits. |
| **Request agent revision** | Supply guidance and use the remaining [repair rounds](remediators.md#agent-repair-lifecycle). |
| **Decline proposal** | Reject the staged proposal. |

**Submitted** confirms dispatch. Follow the [request ID](action-history.md) to its
decision and child operation. Only a confirmed PR receipt moves the repair to
**Open pull requests**. The next observation of that repository updates or removes
the row. The repair stays in **Operations**.

If the response is lost, check **Operations** before trying again. In the same
dashboard view, retrying the same decision and guidance reuses the request ID.
Changing the decision, guidance or binding prompts you to confirm a new request.
Cancel if the earlier request may still be running.

### Retry, dismiss or resume

- **Retry repair** starts a linked repair with a fresh budget. **View pending repair**
  opens a requested retry or revision.
- **Dismiss** clears the failed repair from both queues and suppresses automatic
  repair for this workflow and commit across reruns. A different commit is a new finding.
- **Resume repair dispatch** or **Check GitHub for the effect** follows an unresolved
  request. If validation already passed, [recover the interrupted job](remediators.md#recovery-and-support-operations).

### Follow a workflow rerun

After GitHub accepts a rerun, **GitHub workflow activity** shows **Rerun requested**.
The next scan reports the new attempt. Another failure returns to **Failed GitHub workflows**.
History keeps the original request outcome. Skipped or refused reruns leave the failure visible.

### Re-enable a disabled workflow

**Disabled workflows** shows the observed reason and re-enable status.
Use **Re-enable workflow** in **Pending decisions** when offered for inactivity.
The row remains until GitHub confirms activation. A new disabled observation restores it.

### Review an FYI

**Post FYI comment** depends on [participation checks](safety-model.md#participation-aware-notifications).
**Comment recorded** shows the latest receipt time on the matching issue or PR.
GitHub still supplies the item’s status.

### Read an agent prompt or activity log

Compare **Returned JSON** with **Task JSON**. Expand **Standard prompt** or
**Expected result schema** for context. Each format retry has its own session and cost.
**Not reported** indicates incomplete cost data.

Under **Transcript**, choose **Messages only** or expand repeated tools for inputs
and **View diff** for recorded edits. **Recorded result** fills a gap in the transcript.
Older [session evidence](data-branch.md#agent-prompts-and-activity) may omit inputs or diffs.

## Time and health semantics

The live dashboard polls every minute. `GET /api/v1/health` reads the cache without
contacting GitHub. Check `trusted`, `stale` and these fields separately.

| Field | Meaning |
| --- | --- |
| `collected_at` | Latest observation time. Check individual repository coverage for gaps. |
| `snapshot_generated_at` | Time the publisher built this checkpoint. |
| `scan_overdue` | No completed scan, or the last completion is over four hours old. Partial scans count. |

Before the first successful fetch, health and dashboard requests return HTTP 503
with `initial-fetch-failed`. A failed refresh leaves the previous snapshot readable
with actions disabled. Keep the view open to preserve draft guidance while the browser retries. See [recovery](observability.md).

`GET /api/v1/dashboard` returns the current snapshot and data SHA. Report links
pin `?revision=<commit-sha>` for read-only review. The same parameter pins
`GET /api/v1/action-events` and `GET /api/v1/evidence/{operation}/{digest}`.
The evidence endpoint checks file size and digest before serving plain text.
Use **Open current dashboard** to return to live controls.
