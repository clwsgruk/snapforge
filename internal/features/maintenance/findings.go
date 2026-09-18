package maintenance

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

var errMissingRerunCoordinates = errors.New("cannot recover rerun coordinates")

type findingInput struct {
	ExecutionID       string          `json:"execution_id,omitempty"`
	Finding           harness.Finding `json:"finding"`
	ObservationRef    string          `json:"observation_ref"`
	RunID             int64           `json:"run_id,omitempty"`
	RunAttempt        int             `json:"run_attempt,omitempty"`
	HeadSHA           string          `json:"head_sha,omitempty"`
	Number            int             `json:"number,omitempty"`
	NotificationKind  string          `json:"notification_kind,omitempty"`
	RerunOverride     bool            `json:"rerun_override,omitempty"`
	AllowTimeoutRerun bool            `json:"allow_timeout_rerun,omitempty"`
	Operator          string          `json:"operator,omitempty"`
	WorkflowPath      string          `json:"workflow_path"`
}

func extractFindings(repository, reference string, observation map[string]any) []findingInput {
	result := []findingInput{}

	for _, run := range objectList(observation["failed_runs"]) {
		kind := text(run["workflow_kind"])
		headSHA := text(run["head_sha"])
		fingerprint := "failed-run:" + kind + ":" + headSHA
		finding := newFinding(findingDetails{
			Repository: repository, Kind: "failed-run", Fingerprint: fingerprint, Reference: reference,
			Summary:   "Workflow " + text(run["name"]) + " failed",
			SourceURL: (snapshot.WorkflowRun{Repository: repository, ID: integer64(run["id"]), Attempt: integer(run["run_attempt"])}).AttemptURL(),
		})
		result = append(result, findingInput{
			WorkflowPath: text(run["path"]),
			Finding:      finding, ObservationRef: reference,
			RunID: integer64(run["id"]), RunAttempt: integer(run["run_attempt"]), HeadSHA: headSHA,
		})
	}

	for _, issue := range objectList(observation["testing_issues"]) {
		number := integer(issue["number"])
		finding := newFinding(findingDetails{
			Repository: repository, Kind: "testing-issue", Fingerprint: fmt.Sprintf("testing-issue:%d", number), Reference: reference,
			Summary: text(issue["title"]), SourceURL: text(issue["url"]),
		})
		result = append(result, findingInput{Finding: finding, ObservationRef: reference, Number: number, NotificationKind: "issue"})
	}

	for _, pullRequest := range objectList(observation["open_pull_requests"]) {
		number := integer(pullRequest["number"])
		finding := newFinding(findingDetails{
			Repository: repository, Kind: "pull-request", Fingerprint: fmt.Sprintf("pull-request:%d", number), Reference: reference,
			Summary: text(pullRequest["title"]), SourceURL: text(pullRequest["url"]),
		})
		result = append(result, findingInput{Finding: finding, ObservationRef: reference, Number: number, NotificationKind: "pull-request"})
	}

	return result
}

func hydrateRunCoordinates(input findingInput, observation map[string]any) (findingInput, error) {
	if input.RunID > 0 && input.RunAttempt > 0 && input.HeadSHA != "" {
		return input, nil
	}

	for _, run := range objectList(observation["failed_runs"]) {
		kind := text(run["workflow_kind"])
		headSHA := text(run["head_sha"])
		sourceURL := text(run["html_url"])
		candidate := newFinding(findingDetails{
			Repository: input.Finding.Repository, Kind: "failed-run", Fingerprint: "failed-run:" + kind + ":" + headSHA,
			Reference: input.ObservationRef, SourceURL: sourceURL,
		})

		matchesSource := sourceURL != "" && sourceURL == input.Finding.SourceURL
		if candidate.ID != input.Finding.ID && !matchesSource {
			continue
		}

		input.RunID = integer64(run["id"])
		input.RunAttempt = integer(run["run_attempt"])

		input.HeadSHA = headSHA
		if input.RunID > 0 && input.RunAttempt > 0 && input.HeadSHA != "" {
			return input, nil
		}
	}

	return findingInput{}, fmt.Errorf("%w: %s from observation %s", errMissingRerunCoordinates, input.Finding.ID, input.ObservationRef)
}

type findingDetails struct {
	Repository  string
	Kind        string
	Fingerprint string
	Reference   string
	Summary     string
	SourceURL   string
}

func newFinding(details findingDetails) harness.Finding {
	hash := sha256.Sum256([]byte(details.Repository + "\x00" + details.Fingerprint))

	return harness.Finding{
		ID: "finding-" + hex.EncodeToString(hash[:16]), Repository: details.Repository, Kind: details.Kind,
		Fingerprint: details.Fingerprint, Status: harness.FindingOpen, Summary: details.Summary, SourceURL: details.SourceURL, ObservationRef: details.Reference,
	}
}

func objectList(value any) []map[string]any {
	result := []map[string]any{}

	for _, item := range anyList(value) {
		if object, ok := item.(map[string]any); ok {
			result = append(result, object)
		}
	}

	return result
}

func anyList(value any) []any {
	result, _ := value.([]any)

	return result
}

func text(value any) string {
	if value == nil {
		return ""
	}

	return fmt.Sprint(value)
}

func integer(value any) int {
	result := integer64(value)
	if strconv.IntSize == 32 && (result < math.MinInt32 || result > math.MaxInt32) {
		return 0
	}

	return int(result)
}

func integer64(value any) int64 {
	switch number := value.(type) {
	case int:
		return int64(number)
	case int8:
		return int64(number)
	case int16:
		return int64(number)
	case int32:
		return int64(number)
	case int64:
		return number
	case uint:
		if uint64(number) <= math.MaxInt64 {
			return int64(number)
		}
	case uint8:
		return int64(number)
	case uint16:
		return int64(number)
	case uint32:
		return int64(number)
	case uint64:
		if number <= math.MaxInt64 {
			return int64(number)
		}
	case float64:
		// Beyond this range a neighboring integer may round to the same float,
		// so its original identity cannot be recovered safely.
		const maxExactFloatInteger = 1<<53 - 1

		if !math.IsNaN(number) && !math.IsInf(number, 0) && math.Trunc(number) == number &&
			number >= -maxExactFloatInteger && number <= maxExactFloatInteger {
			return int64(number)
		}
	case json.Number:
		result, err := number.Int64()
		if err != nil {
			return 0 // Invalid observation values are treated as missing coordinates.
		}

		return result
	case string:
		result, err := strconv.ParseInt(strings.TrimSpace(number), 10, 64)
		if err != nil {
			return 0 // Invalid observation values are treated as missing coordinates.
		}

		return result
	}

	return 0
}
