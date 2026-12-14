# Operate the Snapforge dashboard

The dashboard serves the controller's published snapshot and dispatches authorized
operator actions through the operator App.

## Configuration and startup

Push CI publishes the tested dashboard image for the current `main` head.
Pull it on the operator host and check the image's source revision.

```bash
image=ghcr.io/clwsgruk/snapforge-dashboard:latest
docker pull "$image"
docker image inspect --format '{{ index .Config.Labels "org.opencontainers.image.revision" }}' "$image"
```

For a local build, check out the intended revision and run
`docker build --file frontend/Dockerfile --target dashboard --tag snapforge-dashboard .`
from the repository root. Use `image=snapforge-dashboard` in the command below.

Copy [`dashboard.example.yaml`](../frontend/dashboard.example.yaml) to
`/etc/snapforge/dashboard.yaml` on the host. Store the operator App's RSA
private key at `/etc/snapforge/operator-key` and grant the container's UID 1000
read access. Start the container with a loopback listener and read-only mounts.

```bash
docker run --detach --name snapforge-dashboard --publish 127.0.0.1:8080:8080 \
  --mount type=bind,src=/etc/snapforge/dashboard.yaml,dst=/etc/snapforge/dashboard.yaml,readonly \
  --mount type=bind,src=/etc/snapforge/operator-key,dst=/run/secrets/snapforge-operator-key,readonly \
  "$image"
```

On the host, open the dashboard at the configured public URL. Check
`/api/v1/health`, then verify the JavaScript and CSS requested by the served
index load successfully. The standalone server accepts
`snapforge-dashboard --config /etc/snapforge/dashboard.yaml`.

Use `--quiet` for error-only logs. The default repository is `clwsgruk/snapforge`
with `refs/heads/data`, `dashboard.json` and workflow ref `main`. Set `workflow-ref: main` in the operator host’s
`/etc/snapforge/dashboard.yaml` and restart the dashboard after editing it.
The dashboard checks this setting at startup. The binary
verifies the configured App and installation before serving. The App needs
Contents read and Actions read to display state, and Actions write to dispatch and
resume workflows. Keep its private key on the operator host. For authentication
and publisher trust details, see the [safety model](safety-model.md#dashboard-authorization).

Set `allowed-hosts` to the browser's exact Host header, including any non-default
port. Set `public-url` to the browser's HTTP or HTTPS origin. Mutations require
that exact origin, the dashboard's CSRF cookie and request token, and a fresh
verified snapshot with the matching published control and binding. The configured
`operator` supplies the human decision identity.

## Operations interface

The dashboard opens populated sections in priority order. Pending decisions and repairs come first,
followed by failed workflows, disabled workflows, testing issues, workflow activity and pull requests.
Select a section heading to collapse or expand it. **Empty sections** lists the sections with zero items.

Agent Runs, Operations and Audit Log keep their tabs above the scrolling results. Use the tabs
to choose a run type, operation status, or audit actor type. Open **Filters** to narrow any
list by repository. Audit Log also offers action, actor, and date filters. The number on
**Filters** shows how many are active after you collapse the panel.

Click a row or focus its title and press Enter or Space
to open the details. **Open full screen** keeps the current evidence open. In the fly-out,
use Close, Escape or the backdrop to return to the same row and filtered page. An audit row opens the selected event and identifies its actor and recorded effect.
Expand the owning operation card for context. Its external result link opens in a new tab.

### Check scan coverage and ownership

On **Operations**, select a scan and open its owning Actions attempt to see what was scanned,
how classifications routed, and which operations were reserved or deferred. A
pending operation links its owning run before execution starts. The **GitHub Actions** section groups phases under their workflow attempt. **Run #… · attempt …**
opens that attempt on GitHub. A **job log** link goes directly to the job’s output. **Audit log** shows
published decisions and effects. **Analytics** shows classifier activity and
the latest data-branch measurement. Select **Run monitor** in the live dashboard header
to request a scan. A notification shows the request ID for eight seconds. Hover over it to
keep it visible. When the scan appears in the published snapshot, **View scan** opens it
from the header. You can also run **Monitor** from GitHub Actions.

### Read an agent prompt or activity log

Open **Agent Runs** to browse published sessions by classification job or repair round.
The review shows the model, provider, session cost in USD and result. Switch between
**Returned JSON** and **Task JSON** to compare the answer with its inputs. Highlighted
fields identify the task-specific context, feedback and result evidence. Expand
**Standard prompt** for shared instructions or **Expected result schema** for the
worker’s contract. **Original JSON** shows the task as recorded.

New workers mark results that pass their classification or repair schema. Older sessions
show the available evidence. A classifier format retry has its own row and cost.
**Not reported** means the session has incomplete cost data. Under **Transcript**, read assistant
messages and tool calls in invocation order. Choose **Messages only** to follow the conversation.
Single calls show their recorded inputs. Expand a repeated tool to compare its commands, search
arguments or file paths. Use **View diff** on an edit to inspect the recorded additions and
deletions. Older runs may contain only the tool name and status. A separately published result
is labeled **Recorded result** when the original answer is missing from the transcript.

In **Operations**, expand individual agent runs and audit events in place. You can keep
several cards open to compare them. The USD total shows how many sessions reported a cost.
Use the owning operation link on an agent run or audit event to inspect its other evidence.

### Pending decisions during a monitor run

Use **Operations** to follow a monitor while it scans and applies remediations.
**Pending decisions** shows new actions from that run after its remediation jobs
finish. For example, an automatic rerun stays in Operations, while a staged
repair that needs approval appears in the queue. Earlier decisions and your
submitted requests remain accessible. If cancellation interrupts publication,
maintenance releases eligible decisions after confirming the run has ended.

### Review an FYI

Pending decisions shows an FYI only after the monitor checks the conversation for
operator participation. Issues and pull requests you have already engaged with
still appear in their respective dashboard tables.

After Snapforge posts or confirms a comment, the matching issue or pull request
shows **Comment recorded** with the time of the latest receipt. Its open or
draft status still comes from GitHub.

### Follow a workflow rerun

When GitHub accepts a rerun, the dashboard moves the original failed attempt
to **GitHub workflow activity** and labels it **Rerun requested**. The link opens
the current GitHub run. A later scan of that repository supplies the observed
status. A failed next attempt appears under **Failed GitHub workflows** again.
Operation history keeps **Rerun requested** as the outcome of the successful request,
including after the next attempt finishes. Skipped or refused reruns leave the failure visible.

### Re-enable a disabled workflow

The **Disabled workflows** table on the dashboard lists workflows from the
latest observation. **Status** shows why GitHub marked the workflow disabled.
**Re-enabled?** shows the outcome for that period of inactivity.
A request stays visible while pending or skipped. The row disappears when GitHub
confirms the workflow is active. A newer scan that observes it disabled puts it back
in the table. The operation and its receipt remain in the run history.

Use **Re-enable workflow** in the workflow’s card under **Pending decisions**. The control
applies to workflows GitHub disabled for inactivity. It requires a fresh verified
snapshot and a current control for that workflow. The worker uses the dedicated workflow-management credential.
[Configure target GitHub credentials](target-credentials.md).

### Review or approve a repair

Look in **Pending decisions** for a proposal, retry or revision awaiting dispatch.
Each repair appears once. **View pending repair** opens the requested revision or retry.
Once dispatch starts, follow the new operation in **Repair status**. Earlier operations
remain available in **Operations**.

**Open repair workflow run** takes you to the owning GitHub
Actions attempt, including while the repair is pending. **View repair details**
opens the operation in a fly-out. When evidence is published, the link reads
**View repair evidence** and the fly-out includes the available agent logs,
validator output and patches.

1. In a dashboard proposal card, **View staged diff** opens the recorded comparison
   when it matches the proposal’s exact base and staged commits. Choose **Review repair
   proposal** to open the operation fly-out.
   Choose **Open full screen** for a wider view, or close the fly-out to return to the card.
2. Check the outcome and validation history at the top of the fly-out. The **Agent summary**
   shows what the agent reported for the latest round when available. The recorded validator
   results tell you whether the change passed. Usage covers sessions from the displayed rounds.
   **Latest repair attempt** opens first. Earlier rounds follow below. At the bottom,
   **GitHub Actions** lists runs and attempts in one timeline, newest first. Choose a run
   number to open that attempt on GitHub or a job log to inspect an individual step.

   Under **Validators**, expand a check to see its summary and command output in order.
   Under **Files**, open **Patch** to see additions in green and deletions in red. **View full
   transcript** opens that round in the repair's **Agent runs** tab. Use the link back to
   the attempt or your browser's Back button to return to the same files.
   Files without a matching attempt remain under **Repair patches and logs**. Follow **View
   staged diff** to compare the exact base and fork commit. The operation records
   whether staging is pending, skipped for missing credentials, failed, or ready
   for review. Older evidence may show an Actions artifact link and expiry.
3. Use the proposal card to **Approve**, **Reject**, or **Revise**. Approval opens
   or reuses the bound pull request. Revision takes guidance and uses the remaining
   rounds from the previous repair.
4. Read the follow-up operation and its receipt. **Submitted** acknowledges
   dispatch and shows the request ID used to locate the published result.
   Once a trusted receipt confirms the PR, the repair leaves **Pending decisions**
   and **Repair status**. Open the PR or its repair evidence from **Open pull requests**.
   The next scan of that repository updates the row or removes it if the PR has closed.
   The repair stays in **Operations**.

### Retry, dismiss or resume

An eligible terminal repair offers **Retry** and starts a linked repair with a
fresh budget immediately. **Dismiss** records the decision and removes this repair from
both **Pending decisions** and **Repair status** on the dashboard. Dismissal suppresses
automatic repair for this workflow failure on this commit, including reruns. A failure on
a different commit is a separate finding. The failed operation and its transcripts stay
in history. The expanded retry card links to the original repair details and
workflow run. When an older worker exited without recording its result, open
the repair job's **Run and validate the bounded repair** step to read its error.
The fly-out also retains the original recorded diagnostic.
An unresolved decision can resume its owning run's failed jobs.
If validation already passed, rerun only the interrupted publisher or stage job.
Published candidate evidence stays available independently of the upload and
the approval expiry. See [repair recovery](remediators.md#recovery-and-support-operations).

## Time and health semantics

The monitor runs at minute 17 of every even UTC hour on a best-effort basis. The dashboard
reports a scan as overdue after four hours without a completed scan. The live dashboard polls
for updates every minute. `GET /api/v1/health` exposes the following timestamps.

| Field | Event |
| --- | --- |
| `collected_at` | Latest repository collection. |
| `snapshot_generated_at` | Publisher built this snapshot. |

`GET /api/v1/dashboard` returns the current checkpoint with its data revision,
coverage, findings, operations, trust and cache status. The server
reuses a verified checkpoint while the branch head stays the same.

Report links append `?revision=<commit-sha>` to the operation URL. The
dashboard requests `GET /api/v1/dashboard?revision=<commit-sha>`, verifies the
publisher signature and opens the v2 checkpoint read-only.
Navigation, audit history and repair evidence follow the selected revision.
**Open current dashboard** returns to the current branch head for actions.

`GET /api/v1/evidence/{operation}/{digest}?revision=<commit-sha>` looks up the
file in that checkpoint, verifies its size and digest, and serves plain text.
`GET /api/v1/action-events` reads the retained audit summary and accepts the
same revision parameter. The cached `GET /api/v1/health` endpoint makes no
GitHub request.

A failed refresh leaves the last snapshot readable with actions disabled. Before
the first successful fetch, the dashboard and health identify
`initial-fetch-failed`; the dashboard snapshot API returns HTTP 503.
