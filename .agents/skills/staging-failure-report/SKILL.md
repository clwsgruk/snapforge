---
name: staging-failure-report
description: Export the full failure history available from Snapforge staging as a standalone interactive HTML dashboard and JSON Lines file. Use for staging failure counts, error distributions, and GitHub run or job drill-down.
---

# Export staging failures

From a checkout with tailnet access to the Snapforge staging classifier API, run the [exporter](scripts/generate.py).

```sh
python3 .agents/skills/staging-failure-report/scripts/generate.py
```

It pins a watermark, checks paginated counts and writes a standalone HTML dashboard and JSON Lines under `reports/snapforge-staging-failures.*`. Read `record_type` to distinguish job attempts and matches from overlapping workflow-run observations. Report both paths, record counts and coverage limits. Preserve previous exports if the service is unreachable. The Actions dashboard's [classifier evidence](../../../docs/classifier-analytics.md) is available on `gha`.
