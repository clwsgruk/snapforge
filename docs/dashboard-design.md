# Dashboard code map

[Development rules](../frontend/.kb/dashboard-development.md) · [Operator guide](dashboard.md) · [Visual review](../.agents/skills/review-dashboard-ui/SKILL.md) · [Brand assets](../frontend/public/branding/README.md)

The [app](../frontend/src/app) owns routing and polling. The [Go API](../internal/dashboard/view.go)
adds trust, controls and display fields to the signed snapshot.
[GitHubLink](../frontend/src/components/github-link.tsx) opens GitHub in a new tab.
Check receipt, repository and attempt identity before linking. Leave unavailable destinations as text.

## Overview

[Dashboard](../frontend/src/views/dashboard) uses `DashboardTable` and
`DashboardTableRow` for observed items. The [decision queue](../frontend/src/views/dashboard/lib/decision-queue.ts)
shows each repair once.

- Proposal and retry cards take precedence over repair status. Match resumable
  children by request ID and retire predecessors by parent or retry ID.
- Match dismissals to repair IDs. Keep unrelated and later repairs visible.
- A confirmed `pull_request_url` retires the card. Link evidence by exact PR URL
  and use the [server’s rows](../internal/dashboard/repair_pull_requests.go) until the next repository observation.
- Match comment receipts to the exact issue or PR. Keep [rerun requests](dashboard.md#follow-a-workflow-rerun)
  distinct from subsequent attempts, including in history.

## History

[Operations](../frontend/src/views/workflows), [Agent Runs](../frontend/src/views/agent-runs)
and [Audit log](../frontend/src/views/audit-log) share these controls.

| Component | Contract |
| --- | --- |
| [HistoryToolbar](../frontend/src/components/history-toolbar.tsx) | Keep tabs and filters above results. Preserve filters across tabs. Reset pagination on changes. |
| [HistoryTable](../frontend/src/components/history-table.tsx) | Use HistoryRow and HistoryCell, one named detail button, muted context and independent links. Audit rows use event ID for identity and execution ID for detail. |
| [HistoryDetail](../frontend/src/components/history-detail.tsx) | Keep source and controls above the title, status beside it and context below. Align tabs, usage and evidence. |
| [TablePagination](../frontend/src/components/table-pagination.tsx) | Show below populated lists, even one page. Use 25 rows. Pass server navigation URLs or sort and filter locally before computing page count. |

Routes own selection, filters and return URLs. They pass these to the shared
[operation detail](../frontend/src/components/operation/operation-detail.tsx).
Group [workflow runs](../frontend/src/lib/workflow-runs.ts) by repository and
run ID. Sort dated runs first, then order attempts within each run.

Identify [sessions](../frontend/src/components/session/agent-run.ts) by event
and member at the displayed revision. Share a download for identical evidence
within the revision, counting each invocation separately. Retry missing files only. Preserve message
order, line breaks and quoted role labels. Group adjacent calls by tool and status.
Expand inputs and call-specific diffs inline. Show model, provider and USD cost
together. Keep missing costs unknown. Use recorded prompt delimiters and label
only worker-validated answers of the matching purpose.

[Analytics](../frontend/src/views/analytics) counts retained assessments.
Prefer the recorded target run and label later observations for older findings.
Link failed classifier jobs to their controller runs. [Classifier evidence](classifier-analytics.md)
