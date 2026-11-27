---
name: staging-failure-report
description: Export the full failure history available from Snapforge staging as a standalone interactive HTML dashboard and JSON Lines file. Use for staging failure counts, error distributions, and GitHub run or job drill-down.
---

# Snapforge staging failure report

From the repository root, run:

```sh
python3 .agents/skills/staging-failure-report/scripts/generate.py
```

The script uses read-only HTTPS requests over Tailscale and writes `reports/snapforge-staging-failures.html` and `reports/snapforge-staging-failures.jsonl`. If staging is unreachable, check tailnet connectivity and report the failure. The script leaves existing exports in place when data collection fails.

The classifier API defaults to 30 days and caps each request at 366 days. The script queries contiguous windows covering the GitHub era with all origins, producers, and match roles, pins them to a single watermark, and checks paginated counts against the overview. Generation downloads Canonical Vanilla 4.61.0, verifies its checksum, and embeds the stylesheet. The HTML works offline after export.

Historical records are grouped by failed job attempt with all its returned classifier matches. The latest monitor snapshot supplies workflow-run records, which can overlap with job history. In JSON Lines, use `record_type` to distinguish the two. Unmatched and excluded jobs, failed evaluations, and skipped migration records are represented by coverage counters where individual match records are unavailable.

Report both output paths, record counts, and any coverage limits. Generated reports belong in the ignored `reports/` directory.
