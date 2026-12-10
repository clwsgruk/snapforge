"""Validate the last OpenCode assistant answer. Exit codes are public, text is private."""

from decimal import Decimal, InvalidOperation
import json
import os
import sys


def reject(code, reason, **details):
    """Only parser-authored facts may cross the private answer boundary."""
    if "--diagnostic" in sys.argv[2:]:
        print(json.dumps({"reason": reason, **details}, separators=(",", ":")), file=sys.stderr)
    sys.exit(code)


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
        reject(67, "missing-answer")
    if size > 65536:
        reject(65, "too-large")
    return "".join(chunks)


def invalid_constant(_):
    raise ValueError("invalid JSON constant")


FIELD_TYPES = {
    "status": "string",
    "summary": "string",
    "evidence": "array",
    "disposition": "string",
    "confidence": "number",
}
JSON_TYPES = {dict: "object", list: "array", str: "string", bool: "boolean",
              int: "number", float: "number", Decimal: "number", type(None): "null"}


def check_fields(answer, strict):
    if answer.keys() - FIELD_TYPES.keys():
        reject(69, "unknown-field")
    for field, expected in FIELD_TYPES.items():
        if field not in answer:
            if strict or field in ("disposition", "confidence"):
                reject(69, "missing-field", field=field)
            continue
        actual = JSON_TYPES[type(answer[field])]
        if actual != expected:
            reject(69, "wrong-type", field=field, actual=actual)
    for item in answer.get("evidence", []):
        if not isinstance(item, str):
            reject(69, "wrong-type", field="evidence-item", actual=JSON_TYPES[type(item)])
        if strict and not item:
            reject(69, "invalid-value", field="evidence-item")
    if answer.get("status", "completed") != "completed":
        reject(69, "invalid-value", field="status")
    if strict and not answer["summary"]:
        reject(69, "invalid-value", field="summary")
    if answer["disposition"] not in ("transient", "non-transient", "blocked", "unknown"):
        reject(69, "invalid-value", field="disposition")
    if not 0 <= answer["confidence"] <= 1:
        reject(69, "invalid-value", field="confidence")


def reject_syntax(error):
    lines = error.doc.strip().splitlines()
    if len(lines) >= 3 and lines[0].rstrip().lower() in ("```", "```json") and lines[-1] == "```":
        reject(68, "markdown-fence")
    reasons = {
        "Expecting value": "expected-value",
        "Expecting ':' delimiter": "expected-colon",
        "Expecting ',' delimiter": "expected-comma",
        "Expecting property name enclosed in double quotes": "expected-property-name",
        "Extra data": "extra-data",
        "Unterminated string starting at": "unterminated-string",
        "Invalid \\escape": "invalid-escape",
        "Invalid \\uXXXX escape": "invalid-escape",
    }
    reason = reasons.get(error.msg, "invalid-json")
    if error.msg.startswith("Invalid control character"):
        reason = "invalid-control"
    reject(68, reason, line=error.lineno, column=error.colno)


def verdict(text, key):
    if key in text:
        reject(71, "credential")
    duplicate = False

    def object_fields(pairs):
        nonlocal duplicate
        fields = dict(pairs)
        if len(fields) != len(pairs):
            # Inspect duplicate values before the dictionary discards them.
            if key in json.dumps(pairs, ensure_ascii=False, default=str):
                reject(71, "credential")
            duplicate = True
        return fields

    strict = sys.argv[1:2] == ["maintenance-agent-result-v2"]
    answer = json.loads(text, parse_float=Decimal if strict else float, parse_constant=invalid_constant, object_pairs_hook=object_fields)
    # Check decoded strings before discarding or normalizing any field.
    decoded = json.dumps(answer, ensure_ascii=False, default=str)
    if strict:
        decoded.encode("utf-8")
    if key in decoded:
        reject(71, "credential")
    if duplicate:
        reject(69, "duplicate-field")
    if not isinstance(answer, dict):
        reject(69, "expected-object", actual=JSON_TYPES[type(answer)])
    if not strict:
        if answer.get("output_contract") == "maintenance-agent-result-v1":
            del answer["output_contract"]
        if isinstance(answer.get("evidence"), str):
            answer["evidence"] = [answer["evidence"]]
    check_fields(answer, strict)
    return text if strict else answer


if __name__ == "__main__":
    try:
        answer = verdict(final_text(sys.stdin.buffer), os.environ["OPENROUTER_API_KEY"])
        print(answer if isinstance(answer, str) else json.dumps(answer, allow_nan=False, separators=(",", ":")))
    except json.JSONDecodeError as error:
        reject_syntax(error)
    except (ValueError, InvalidOperation, RecursionError):
        reject(68, "invalid-json")
