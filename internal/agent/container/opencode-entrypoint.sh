#!/bin/bash
set -euo pipefail

TASK="${MAINTENANCE_TASK:-/output/task.json}"
OUTPUT="${MAINTENANCE_OUTPUT:-/output}"
CONFIG="${SNAPFORGE_OPENCODE_CONFIG:-/etc/opencode/opencode.json}"
CONTRACT="$(jq -r '.output_contract // ""' "$TASK")"
PURPOSE="$(jq -r '.purpose // ""' "$TASK")"

if [[ "$CONTRACT" != maintenance-agent-result-v1 && "$CONTRACT" != maintenance-agent-result-v2 ]]; then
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

PROVIDER_BASE_URL="$(jq -er '.providers.openrouter.settings.baseURL' "$CONFIG")"

mkdir -p \
    /tmp/opencode/home \
    /tmp/opencode/config \
    /tmp/opencode/data \
    /tmp/opencode/cache \
    /tmp/opencode/state

TRANSCRIPT="$OUTPUT/transcript.jsonl"
ANSWER_ADAPTER="$(dirname -- "$0")/classification-answer.py"
EVENT_FILES=("$TRANSCRIPT")
# The host-rendered prompt ends with task JSON. Read it before either
# invocation can edit the shared output directory.
PROMPT=$(<"$OUTPUT/prompt.txt")

# Each invocation has its own private event stream and public session record.
run_agent() {
    local stderr_file="$1" events="$2" retry_code="${3:-}" status=0 provider_status=
    if [ -n "$retry_code" ]; then
        printf '%s' "$PROMPT" | python3 -I "$(dirname -- "$0")/classification-correction.py" \
            "$MODEL" "$PROVIDER_BASE_URL" "$TRANSCRIPT" "$retry_code" >"$events" 2>"$stderr_file" || status=$?
        if [ "$status" -eq 71 ]; then return 71; fi
    else
        printf '%s' "$PROMPT" | opencode --standalone --log-level warn run --format json --agent "$AGENT" --model "$MODEL" \
            >"$events" 2>"$stderr_file" || status=$?
    fi

    if grep -Eiq 'content[ _-]?(policy|filter)|safety[ _-](refusal|filter)|request (was )?refused|provider refused' \
        "$stderr_file" <(jq -cR 'fromjson? | objects | select(.type == "error") | .error' "$events"); then
        provider_status=provider-refusal
    elif jq -eRn 'any(inputs | fromjson? | objects | select(.type == "error"); (.error.type // "") | startswith("provider."))' \
        "$events" >/dev/null; then
        provider_status=provider-unavailable
    elif [ "$status" -ne 0 ] || jq -eRn 'any(inputs | fromjson? | objects; .type == "error")' "$events" >/dev/null; then
        return 70
    fi

    if [ -n "$provider_status" ]; then
        jq -n --arg status "$provider_status" \
            '{status: $status, summary: "The model provider did not produce a candidate."}' \
            >"$OUTPUT/result.json" || return 70
    elif [ "$PURPOSE" = classify ]; then
        python3 -I "$ANSWER_ADAPTER" "$CONTRACT" --diagnostic <"$events" >"$OUTPUT/result.json" 2>"$events.rejection.json" || return $?
    fi
}

status=0
run_agent "$OUTPUT/provider-error.log" "$TRANSCRIPT" || status=$?
case "$status" in
    67|68|69)
        printf '\n{"type":"snapforge_format_retry","code":%d}\n' "$status" >>"$TRANSCRIPT"
        retry_code="$status"
        status=0
        EVENT_FILES+=("$OUTPUT/retry-events.jsonl")
        run_agent "$OUTPUT/retry-provider-error.log" "$OUTPUT/retry-events.jsonl" "$retry_code" || status=$?
        ;;
esac

# Retain only non-price usage derived from local events. The transcript itself
# remains private runner output and is never included in a public artifact.
jq -Rn --arg model "$MODEL" '
    def tokens($name): (try .part.tokens[$name] catch null) | if type == "number" and . >= 0 then floor else 0 end;
    reduce (inputs | fromjson? | objects | select(.type == "step_finish" and (.part | type == "object") and (.part.id | type == "string"))) as $step (
        {model: $model, input_tokens: 0, output_tokens: 0, seen: {}};
        (input_filename + ":" + $step.part.id) as $key |
        if .seen[$key] then . else
            .seen[$key] = true
            | .input_tokens += ($step | tokens("input"))
            | .output_tokens += ($step | tokens("output"))
        end
    ) | del(.seen)
' "${EVENT_FILES[@]}" >"$OUTPUT/usage.json"

exit "$status"
