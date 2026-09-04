#!/usr/bin/env python3
"""Collect bounded, read-only evidence for a Snapforge staging execution."""

from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys
import urllib.error
import urllib.parse
import urllib.request
from collections import Counter, deque
from typing import Any

DEFAULT_ENDPOINT = "https://snapforge-staging.tailnet-d5da.ts.net"
DEFAULT_SSH_TARGET = "jon@snapforge-staging.tailnet-d5da.ts.net"
DEFAULT_IDENTITY = "/home/jon/.ssh/snapforge_staging_codex"
CONTAINER = "snapcrafters-monitor-staging"


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Collect read-only API and runtime evidence for one staging execution graph."
    )
    parser.add_argument("target", help="Snapforge workflow URL or an execution ID")
    parser.add_argument(
        "--endpoint",
        default=os.environ.get("SNAPFORGE_STAGING_ENDPOINT", DEFAULT_ENDPOINT),
        help=f"staging origin (default: {DEFAULT_ENDPOINT})",
    )
    parser.add_argument(
        "--max-executions",
        type=int,
        default=100,
        help="maximum related executions to retrieve (default: 100)",
    )
    parser.add_argument(
        "--include-logs",
        action="store_true",
        help="include up to 200 recent container log lines matching collected execution IDs",
    )
    parser.add_argument(
        "--ssh-target",
        default=os.environ.get("SNAPFORGE_STAGING_SSH_TARGET", DEFAULT_SSH_TARGET),
        help=f"SSH destination (default: {DEFAULT_SSH_TARGET})",
    )
    parser.add_argument(
        "--identity",
        default=os.environ.get("SNAPFORGE_STAGING_SSH_IDENTITY", DEFAULT_IDENTITY),
        help=f"SSH identity (default: {DEFAULT_IDENTITY})",
    )
    return parser.parse_args()


def execution_id(target: str) -> str:
    parsed = urllib.parse.urlparse(target)
    if parsed.scheme in {"http", "https"} or parsed.netloc:
        values = urllib.parse.parse_qs(parsed.query).get("execution", [])
        if values:
            result = values[0]
        elif "/workflows/runs/" in parsed.path:
            result = urllib.parse.unquote(parsed.path.split("/workflows/runs/", 1)[1])
        else:
            raise ValueError("URL has neither an execution query parameter nor a /workflows/runs/<id> path")
    else:
        result = urllib.parse.unquote(target)
    if not result or len(result) > 512 or any(character in result for character in "\r\n\0"):
        raise ValueError("execution ID is empty, too long, or contains a control character")
    return result


def get_json(url: str) -> Any:
    request = urllib.request.Request(
        url,
        headers={"Accept": "application/json", "User-Agent": "snapforge-execution-inspector/1"},
    )
    with urllib.request.urlopen(request, timeout=20) as response:
        return json.load(response)


def detail_url(endpoint: str, identifier: str) -> str:
    encoded = urllib.parse.quote(identifier, safe="")
    return f"{endpoint.rstrip('/')}/api/v1/executions/{encoded}"


def collect_graph(endpoint: str, target_id: str, maximum: int) -> tuple[list[dict[str, Any]], list[dict[str, str]]]:
    queue: deque[str] = deque([target_id])
    queued = {target_id}
    details: list[dict[str, Any]] = []
    errors: list[dict[str, str]] = []
    while queue and len(details) < maximum:
        identifier = queue.popleft()
        try:
            detail = get_json(detail_url(endpoint, identifier))
        except (urllib.error.HTTPError, urllib.error.URLError, TimeoutError, json.JSONDecodeError) as error:
            errors.append({"execution_id": identifier, "error": str(error)})
            continue
        if not isinstance(detail, dict):
            errors.append({"execution_id": identifier, "error": "execution response was not an object"})
            continue
        details.append(detail)
        related = []
        parent = detail.get("parent_id")
        if isinstance(parent, str) and parent:
            related.append(parent)
        for step in detail.get("steps", []):
            if not isinstance(step, dict):
                continue
            child = step.get("child_execution_id")
            if isinstance(child, str) and child:
                related.append(child)
        for identifier in related:
            if identifier not in queued:
                queued.add(identifier)
                queue.append(identifier)
    if queue:
        errors.append({"execution_id": "", "error": f"graph truncated at {maximum} executions"})
    return details, errors


REMOTE_SCRIPT = r"""
set -eu
container=snapcrafters-monitor-staging
image=$(docker inspect "$container" --format '{{.Config.Image}}')
printf 'IMAGE\t%s\n' "$image"
state=$(docker inspect "$container" --format '{{.State.Status}}')
health=$(docker inspect "$container" --format '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}')
revision=$(docker inspect "$container" --format '{{index .Config.Labels "org.opencontainers.image.revision"}}')
printf 'STATE\t%s\n' "$state"
printf 'HEALTH\t%s\n' "$health"
printf 'REVISION\t%s\n' "$revision"
docker inspect "$container" --format '{{range .Config.Env}}{{println .}}{{end}}' |
  sed -n 's/^SNAPCRAFTERS_MONITOR_WRITE_ACTIONS=/WRITE_ACTIONS\t/p'
if [ "${1:-0}" = 1 ]; then
  docker logs --since 48h --tail 5000 "$container" 2>&1 | sed 's/^/LOG\t/'
fi
"""


def runtime_evidence(ssh_target: str, identity: str, include_logs: bool) -> tuple[dict[str, str], list[str], str | None]:
    command = [
        "ssh",
        "-i",
        identity,
        "-o",
        "BatchMode=yes",
        "-o",
        "ConnectTimeout=15",
        "-o",
        "StrictHostKeyChecking=yes",
        ssh_target,
        "bash -s -- " + ("1" if include_logs else "0"),
    ]
    try:
        result = subprocess.run(
            command,
            input=REMOTE_SCRIPT,
            text=True,
            capture_output=True,
            timeout=45,
            check=False,
        )
    except (OSError, subprocess.TimeoutExpired) as error:
        return {}, [], str(error)
    if result.returncode != 0:
        message = result.stderr.strip() or f"ssh exited with status {result.returncode}"
        return {}, [], message
    runtime: dict[str, str] = {}
    logs: list[str] = []
    for line in result.stdout.splitlines():
        key, separator, value = line.partition("\t")
        if not separator:
            continue
        if key == "LOG":
            logs.append(value)
        else:
            runtime[key.lower()] = value
    return runtime, logs, None


def main() -> int:
    args = parse_args()
    if args.max_executions < 1 or args.max_executions > 500:
        print("--max-executions must be between 1 and 500", file=sys.stderr)
        return 2
    try:
        target_id = execution_id(args.target)
    except ValueError as error:
        print(f"invalid target: {error}", file=sys.stderr)
        return 2

    endpoint = args.endpoint.rstrip("/")
    try:
        health = get_json(f"{endpoint}/api/v1/health")
    except (urllib.error.HTTPError, urllib.error.URLError, TimeoutError, json.JSONDecodeError) as error:
        print(f"staging health request failed: {error}", file=sys.stderr)
        return 1

    details, errors = collect_graph(endpoint, target_id, args.max_executions)
    by_id = {detail.get("id"): detail for detail in details if isinstance(detail.get("id"), str)}
    if target_id not in by_id:
        print(json.dumps({"target": target_id, "health": health, "fetch_errors": errors}, indent=2))
        return 1

    mismatches = []
    for parent in details:
        for step in parent.get("steps", []):
            if not isinstance(step, dict):
                continue
            child_id = step.get("child_execution_id")
            child = by_id.get(child_id)
            if child and child.get("parent_id") != parent.get("id"):
                mismatches.append(
                    {
                        "caller": parent.get("id"),
                        "step": step.get("name"),
                        "child": child_id,
                        "persisted_parent": child.get("parent_id"),
                    }
                )

    runtime, raw_logs, runtime_error = runtime_evidence(args.ssh_target, args.identity, args.include_logs)
    identifiers = tuple(by_id)
    matching_logs = [line for line in raw_logs if any(identifier in line for identifier in identifiers)][:200]
    artifact_ids = {
        artifact.get("id")
        for detail in details
        for field in ("artifacts", "related_artifacts")
        for artifact in detail.get(field, [])
        if isinstance(artifact, dict) and isinstance(artifact.get("id"), str)
    }
    report = {
        "target": target_id,
        "endpoint": endpoint,
        "health": health,
        "runtime": runtime,
        "summary": {
            "execution_count": len(details),
            "statuses": dict(Counter(str(detail.get("status", "unknown")) for detail in details)),
            "kinds": dict(Counter(str(detail.get("kind", "unknown")) for detail in details)),
            "artifact_count": len(artifact_ids),
            "parent_binding_mismatch_count": len(mismatches),
        },
        "parent_binding_mismatches": mismatches,
        "executions": details,
        "fetch_errors": errors,
    }
    if runtime_error:
        report["runtime_error"] = runtime_error
    if args.include_logs:
        report["matching_log_lines"] = matching_logs
    print(json.dumps(report, indent=2, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
