# Trace an operation

1. **Pin the revision.** Use **Verified data revision** in the [monitor report](actions-pipeline.md)
   or `data_sha` from the [dashboard API](dashboard.md#time-and-health-semantics).
   Record trust and freshness. Keep all [record reads](data-branch.md#records) at that SHA.
2. **Find the owner.** Open **Operations** for the finding, or **Audit log** for
   the request ID. Follow the decision to its child. Under **GitHub Actions**,
   match the controller run, attempt and job. The target repository has its own run IDs.
3. **Check the outcome.** Compare the operation’s phases and receipts with the
   accepted event. A successful workflow can report a failed operation.

| Evidence | What it establishes |
| --- | --- |
| Submitted request | Dashboard dispatched an intent. |
| Approved decision | Publisher authorized the bound operation. |
| Validated patch | Candidate passed the [validators](remediators.md#validation). |
| Staging receipt | Fork commit and exact comparison are available. |
| Apply receipt | GitHub accepted a rerun or the worker confirmed a workflow, comment or PR effect. |
| Later observation | What happened after the request, such as the [next run attempt](dashboard.md#follow-a-workflow-rerun). |

Missing or provisional outcome? [Recover the run](observability.md#recover-an-interrupted-run).
For a read-only investigation from GitHub, use the [tracing skill](../.agents/skills/trace-snapforge-operation/SKILL.md).
