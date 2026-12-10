package agentruntime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var (
	providerRefusal  = regexp.MustCompile(`(?i)content[ _-]?(policy|filter)|safety[ _-](refusal|filter)|request (was )?refused|provider refused`)
	errUsageOverflow = errors.New("token usage exceeds the supported range")
)

type usage struct {
	Model        string `json:"model"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
}

type providerErrors struct{ refusal, unavailable, failed bool }

// inspect reads one invocation so a repeated step ID is counted once within
// its session. Both usage and error handling ignore non-JSON progress output.
func inspect(ctx context.Context, events, stderr *os.File, total *usage) (providerErrors, error) {
	var observed providerErrors
	if err := ctx.Err(); err != nil {
		return observed, err
	}

	if _, err := stderr.Seek(0, io.SeekStart); err != nil {
		return observed, err
	}

	observed.refusal = providerRefusal.MatchReader(bufio.NewReader(stderr))

	if _, err := events.Seek(0, io.SeekStart); err != nil {
		return observed, err
	}

	scanner := eventScanner(events)
	seen := make(map[string]bool)

	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return observed, err
		}

		if err := observeLine(scanner.Bytes(), &observed, total, seen); err != nil {
			return observed, err
		}
	}

	return observed, scanner.Err()
}

func observeLine(line []byte, observed *providerErrors, total *usage, seen map[string]bool) error {
	event := asJSONObject(line)
	switch event.string("type") {
	case "error":
		observed.failed = true

		failure := asJSONObject(event["error"])
		if strings.HasPrefix(failure.string("type"), "provider.") {
			observed.unavailable = true
		}

		// Match decoded text in the error payload; normal assistant text is
		// outside this check.
		var message any
		if json.Unmarshal(event["error"], &message) == nil {
			text, err := json.Marshal(message)
			observed.refusal = observed.refusal || (err == nil && providerRefusal.Match(text))
		}
	case "step_finish":
		return total.add(event["part"], seen)
	}

	return nil
}

func (u *usage) add(raw json.RawMessage, seen map[string]bool) error {
	part := asJSONObject(raw)

	var id *string
	if json.Unmarshal(part["id"], &id) != nil || id == nil || seen[*id] {
		return nil
	}

	seen[*id] = true
	tokens := asJSONObject(part["tokens"])

	input, err := tokenCount(tokens["input"])
	if err != nil || input > math.MaxInt64-u.InputTokens {
		return errUsageOverflow
	}

	output, err := tokenCount(tokens["output"])
	if err != nil || output > math.MaxInt64-u.OutputTokens {
		return errUsageOverflow
	}

	u.InputTokens += input
	u.OutputTokens += output

	return nil
}

func tokenCount(raw json.RawMessage) (int64, error) {
	if len(raw) == 0 || raw[0] < '0' || raw[0] > '9' {
		return 0, nil
	}

	if n, err := strconv.ParseInt(string(raw), 10, 64); err == nil {
		return n, nil
	}

	n, err := strconv.ParseFloat(string(raw), 64)
	if err != nil || n >= float64(math.MaxInt64) {
		return 0, errUsageOverflow
	}

	return int64(n), nil // Token counts are nonnegative and rounded down.
}
