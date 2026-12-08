"""Validate the last OpenCode assistant answer. Exit codes are public, text is private."""

from decimal import Decimal, InvalidOperation
import json
import os
import sys


def final_text(events):
    message = None
    chunks = []
    size = 0
    for line in events:
        try:
            event = json.loads(line)
        except (ValueError, InvalidOperation, RecursionError):
            continue
        if not isinstance(event, dict):
            continue
        kind = event.get("type")
        if kind not in ("text", "reasoning", "tool_use", "step_start", "step_finish"):
            continue
        part = event.get("part")
        part = part if isinstance(part, dict) else {}
        identity = part.get("messageID")
        # Step usage events may lack an ID. A tool call or a new message always
        # supersedes earlier text, even when no final answer follows.
        tool_step = kind == "step_finish" and part.get("reason") == "tool-calls"
        if kind == "step_finish" and identity is None and not tool_step:
            continue
        if identity != message or kind in ("tool_use", "step_start") or tool_step:
            message, chunks, size = identity, [], 0

        text = part.get("text")
        if kind != "text" or not isinstance(identity, str) or not identity or not isinstance(text, str):
            continue
        size += len(text.encode("utf-8", errors="surrogatepass"))
        if size <= 65536 and text:
            chunks.append(text)

    if not size:
        sys.exit(67)
    if size > 65536:
        sys.exit(65)
    return "".join(chunks)


def invalid_constant(_):
    raise ValueError("invalid JSON constant")


def valid_fields(answer):
    confidence = answer.get("confidence")
    evidence = answer.get("evidence", [])
    return (
        answer.keys() <= {"status", "summary", "evidence", "confidence", "disposition"}
        and answer.get("status", "completed") == "completed"
        and isinstance(answer.get("summary", ""), str)
        and isinstance(evidence, list) and all(isinstance(line, str) for line in evidence)
        and answer.get("disposition") in ("transient", "non-transient", "blocked", "unknown")
        and type(confidence) in (int, float, Decimal) and 0 <= confidence <= 1
    )


def verdict(text, key):
    if key in text:
        sys.exit(71)
    duplicate = False

    def object_fields(pairs):
        nonlocal duplicate
        fields = dict(pairs)
        if len(fields) != len(pairs):
            # Inspect duplicate values before the dictionary discards them.
            if key in json.dumps(pairs, ensure_ascii=False, default=str):
                sys.exit(71)
            duplicate = True
        return fields

    strict = sys.argv[1:] == ["maintenance-agent-result-v2"]
    answer = json.loads(text, parse_float=Decimal if strict else float, parse_constant=invalid_constant, object_pairs_hook=object_fields)
    # Check decoded strings before discarding or normalizing any field.
    decoded = json.dumps(answer, ensure_ascii=False, default=str)
    if strict:
        decoded.encode("utf-8")
    if key in decoded:
        sys.exit(71)
    if duplicate or not isinstance(answer, dict):
        sys.exit(69)
    if strict:
        required = {"status", "summary", "evidence", "confidence", "disposition"}
        if (answer.keys() != required or not valid_fields(answer) or not answer["summary"]
                or not all(answer["evidence"])):
            sys.exit(69)
        return text
    if answer.get("output_contract") == "maintenance-agent-result-v1":
        del answer["output_contract"]
    if isinstance(answer.get("evidence"), str):
        answer["evidence"] = [answer["evidence"]]
    if not valid_fields(answer):
        sys.exit(69)
    return answer


if __name__ == "__main__":
    try:
        answer = verdict(final_text(sys.stdin.buffer), os.environ["OPENROUTER_API_KEY"])
        print(answer if isinstance(answer, str) else json.dumps(answer, allow_nan=False, separators=(",", ":")))
    except (ValueError, InvalidOperation, RecursionError):
        sys.exit(68)
