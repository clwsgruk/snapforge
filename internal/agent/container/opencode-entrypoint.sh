#!/bin/bash
set -euo pipefail

TASK="${MAINTENANCE_TASK:-/output/task.json}"
OUTPUT="${MAINTENANCE_OUTPUT:-/output}"
CONFIG="${SNAPFORGE_OPENCODE_CONFIG:-/etc/opencode/opencode.json}"
CONTRACT="$(jq -r '.output_contract // ""' "$TASK")"
PURPOSE="$(jq -r '.purpose // ""' "$TASK")"

if [ "$CONTRACT" != "maintenance-agent-result-v1" ]; then
    echo "unsupported agent output contract" >&2
    exit 64
fi

case "$PURPOSE" in
    remediate) AGENT=repair ;;
    classify) AGENT=triage ;;
    *)
        echo "unsupported agent purpose" >&2
        exit 64
        ;;
esac

KEY_FILE="${SNAPFORGE_OPENROUTER_KEY_FILE:-/run/agent-credentials/openrouter}"
if [ ! -r "$KEY_FILE" ]; then
    echo "OpenRouter key is unreadable by the agent user" >&2
    exit 66
fi
OPENROUTER_API_KEY="$(cat -- "$KEY_FILE")"
if [ -z "$OPENROUTER_API_KEY" ]; then
    echo "OpenRouter key file is empty" >&2
    exit 66
fi
export OPENROUTER_API_KEY

MODEL="$(jq -er --arg agent "$AGENT" '.agents[$agent].model | select(type == "string" and startswith("openrouter/"))' "$CONFIG")"

mkdir -p \
    /tmp/opencode/home \
    /tmp/opencode/config \
    /tmp/opencode/data \
    /tmp/opencode/cache \
    /tmp/opencode/state

set +e
opencode --standalone --log-level warn run \
    --format json \
    --agent "$AGENT" \
    --model "$MODEL" \
    <"$OUTPUT/prompt.txt" \
    >"$OUTPUT/transcript.jsonl" \
    2>"$OUTPUT/provider-error.log"
STATUS=$?
set -e

# Retain only non-price usage derived from local events. The transcript itself
# remains private runner output and is never included in a public artifact.
jq -Rn --arg model "$MODEL" '
    def tokens($name): .part.tokens[$name] | if type == "number" and . >= 0 then floor else 0 end;
    reduce (inputs | fromjson? | select(.type == "step_finish" and (.part.id | type == "string"))) as $step (
        {model: $model, input_tokens: 0, output_tokens: 0, seen: {}};
        if .seen[$step.part.id] then . else
            .seen[$step.part.id] = true
            | .input_tokens += ($step | tokens("input"))
            | .output_tokens += ($step | tokens("output"))
        end
    ) | del(.seen)
' "$OUTPUT/transcript.jsonl" >"$OUTPUT/usage.json"

# OpenCode reports provider failures as error events on stdout in JSON mode.
RESULT_STATUS=
if grep -Eiq 'content[ _-]?(policy|filter)|safety[ _-](refusal|filter)|request (was )?refused|provider refused' \
    "$OUTPUT/provider-error.log" <(jq -cR 'fromjson? | select(.type == "error") | .error' "$OUTPUT/transcript.jsonl"); then
    RESULT_STATUS=provider-refusal
elif jq -eRn 'any(inputs | fromjson? | select(.type == "error"); (.error.type // "") | startswith("provider."))' \
    "$OUTPUT/transcript.jsonl" >/dev/null; then
    RESULT_STATUS=provider-unavailable
elif [ "$STATUS" -ne 0 ] || jq -eRn 'any(inputs | fromjson?; .type == "error")' "$OUTPUT/transcript.jsonl" >/dev/null; then
    echo "OpenCode did not finish the maintenance task" >&2
    exit 70
fi

if [ -n "$RESULT_STATUS" ]; then
    jq -n --arg status "$RESULT_STATUS" \
        '{status: $status, summary: "The model provider did not produce a candidate."}' \
        >"$OUTPUT/result.json"
fi

if [ "$PURPOSE" = classify ] && [ -z "$RESULT_STATUS" ]; then
    # Classification allows source reads. The trusted adapter writes the final
    # answer so the classifier needs no file-edit permission.
    if ! jq -Renc '
        reduce (inputs | fromjson? | select(.type == "text") | .part
            | select((.messageID | type) == "string" and (.text | type) == "string")) as $part (
            {id: null, text: ""};
            if .id == $part.messageID then .text += $part.text
            else {id: $part.messageID, text: $part.text}
            end
        ) | .text | select(length <= 65536)
        | select(contains(env.OPENROUTER_API_KEY) | not)
        | fromjson | select(type == "object")
        | select(tostring | contains(env.OPENROUTER_API_KEY) | not)
        | if .output_contract == "maintenance-agent-result-v1" then del(.output_contract) else . end
        | if (.evidence | type) == "string" then .evidence = [.evidence] else . end
        | select((keys - ["confidence", "disposition", "evidence", "status", "summary"]) == [])
        | select((has("status") | not) or .status == "completed")
        | select((has("summary") | not) or (.summary | type) == "string")
        | select((has("evidence") | not) or ((.evidence | type) == "array" and all(.evidence[]; type == "string")))
        | select(.disposition | IN("transient", "non-transient", "blocked", "unknown"))
        | select((.confidence | type) == "number" and .confidence >= 0 and .confidence <= 1)
    ' "$OUTPUT/transcript.jsonl" >"$OUTPUT/result.json" 2>/dev/null; then
        exit 67
    fi
fi
