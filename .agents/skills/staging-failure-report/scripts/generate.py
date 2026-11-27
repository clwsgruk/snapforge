#!/usr/bin/env python3
"""Export the full classifier history and latest failed runs from staging."""

import hashlib
import json
import sys
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timedelta, timezone
from pathlib import Path
from tempfile import TemporaryDirectory
from urllib.parse import urlencode
from urllib.request import urlopen

API = "https://snapforge-staging.tailnet-d5da.ts.net/api/v1/"
SKILL = Path(__file__).resolve().parents[1]
REPORTS = SKILL.parents[2] / "reports"
BASENAME = "snapforge-staging-failures"
VANILLA_URL = "https://assets.ubuntu.com/v1/vanilla_framework_version_4.61.0.min.css"
VANILLA_SHA256 = "535dc8daf2f9fe57cc1e5a743ea0f24cff9dd78ad97e7bd0f5ebc3ee150e5a6b"
ALL_MATCHES = {"origin": "all", "producer": "all"}

JOB_FIELDS = (
    "repository", "run_id", "run_attempt", "job_id", "job_name",
    "workflow_path", "failed_at", "attempt_url", "job_url",
)
MATCH_FIELDS = (
    "classifier", "family", "disposition", "summary", "role",
    "producer", "origin", "complete", "confidence",
)
RUN_FIELDS = (
    "repo", "id", "run_attempt", "name", "html_url", "head_branch",
    "first_failed_at", "failure_streak", "updated_at", "conclusion",
)


def get(path, **query):
    url = API + path
    if query:
        url += "?" + urlencode(query)
    with urlopen(url, timeout=20) as response:
        return json.load(response)


def project_fields(record, fields):
    return {key: record.get(key) for key in fields}


def date_windows(now):
    # Start before GitHub launched and use half-open UTC ranges.
    start = datetime(2008, 1, 1, tzinfo=timezone.utc)
    end = now.replace(hour=0, minute=0, second=0, microsecond=0) + timedelta(days=1)
    while start < end:
        stop = min(start + timedelta(days=366), end)
        yield start.isoformat(), stop.isoformat()
        start = stop


def collect_window(window, watermark):
    start, stop = window
    query = {
        **ALL_MATCHES, "from": start, "to": stop,
        "as_of": watermark, "limit": 100,
    }
    totals = get("analytics/classifiers", **query)
    rows = []
    while True:
        page = get("analytics/matches", **query)
        if page["as_of"] != watermark:
            raise ValueError(f"Staging returned a different watermark for {start}")
        rows.extend(page["items"])
        cursor = page.get("next_cursor")
        if not cursor:
            break
        if cursor >= query.get("cursor", float("inf")):
            raise ValueError(f"Staging returned a non-decreasing cursor for {start}")
        query["cursor"] = cursor
    if len(rows) != totals["matches"] or len({r["attempt"]["id"] for r in rows}) != totals["jobs"]:
        raise ValueError(f"Paginated results disagree with staging totals for {start} to {stop}")
    return rows


def collect_report(now):
    overview = get("analytics/classifiers", **ALL_MATCHES)
    watermark = overview["as_of"]
    jobs = {}
    match_ids = set()
    with ThreadPoolExecutor(max_workers=5) as pool:
        batches = pool.map(lambda window: collect_window(window, watermark), date_windows(now))
        for rows in batches:
            for row in rows:
                if row["id"] in match_ids:
                    raise ValueError(f"Duplicate classifier match {row['id']}")
                match_ids.add(row["id"])
                attempt = row["attempt"]
                job = jobs.setdefault(attempt["id"], {
                    **project_fields(attempt, JOB_FIELDS), "matches": [],
                })
                job["matches"].append(project_fields(row, MATCH_FIELDS))

    dashboard = get("dashboard")
    return {
        "jobs": sorted(jobs.values(), key=lambda job: job["failed_at"], reverse=True),
        "current": [project_fields(run, RUN_FIELDS) for run in dashboard["failed_runs"] or []],
        "collected": dashboard["collected_at"],
        "exported": now.isoformat(),
        "health": project_fields(overview["health"], ("unmatched_jobs", "excluded_jobs", "failed_evaluations")),
        "skipped": sum(
            row.get("skipped", 0) for row in overview["coverage"] or []
            if row["key"] == "assessment-migration"
        ),
    }


def records(report):
    for job in report["jobs"]:
        yield {"record_type": "classified_job_failure", **job}
    for run in sorted(report["current"], key=lambda run: run["first_failed_at"] or "", reverse=True):
        yield {
            "record_type": "latest_failed_workflow_run",
            "repository": run["repo"],
            "run_id": run["id"],
            "run_attempt": run["run_attempt"],
            "workflow_name": run["name"],
            "attempt_url": run["html_url"],
            **project_fields(run, ("head_branch", "first_failed_at", "failure_streak", "updated_at", "conclusion")),
            "observed_at": report["collected"],
        }


def json_text(value):
    return json.dumps(value, ensure_ascii=False, separators=(",", ":"))


def vanilla_stylesheet():
    with urlopen(VANILLA_URL, timeout=20) as response:
        css = response.read()
    if hashlib.sha256(css).hexdigest() != VANILLA_SHA256:
        raise ValueError("Canonical Vanilla stylesheet checksum mismatch")
    return css.decode("utf-8")


def write_reports(report):
    template = (SKILL / "assets" / "report.html").read_text(encoding="utf-8")
    data = json_text(report).replace("<", r"\u003c")
    for placeholder in ("__VANILLA_CSS__", "__REPORT_DATA__"):
        if template.count(placeholder) != 1:
            raise ValueError(f"Expected exactly one {placeholder} placeholder")
    html = template.replace("__VANILLA_CSS__", vanilla_stylesheet()).replace("__REPORT_DATA__", data)

    REPORTS.mkdir(exist_ok=True)
    with TemporaryDirectory(dir=REPORTS) as temp:
        html_file = Path(temp) / f"{BASENAME}.html"
        jsonl_file = Path(temp) / f"{BASENAME}.jsonl"
        html_file.write_text(html, encoding="utf-8")
        with jsonl_file.open("w", encoding="utf-8") as output:
            for record in records(report):
                output.write(json_text(record) + "\n")
        for path in (html_file, jsonl_file):
            destination = REPORTS / path.name
            path.replace(destination)
            print(destination)


def main():
    now = datetime.now(timezone.utc).replace(microsecond=0)
    report = collect_report(now)
    write_reports(report)
    print(f"{len(report['jobs'])} classified job failures and {len(report['current'])} latest failed runs")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, KeyError) as error:
        sys.exit(f"Could not generate the staging failure report: {error}")
