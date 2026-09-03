package maintenance

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
)

type findingInput struct {
	Finding          harness.Finding `json:"finding"`
	ObservationRef   string          `json:"observation_ref"`
	RunID            int64           `json:"run_id,omitempty"`
	RunAttempt       int             `json:"run_attempt,omitempty"`
	HeadSHA          string          `json:"head_sha,omitempty"`
	Number           int             `json:"number,omitempty"`
	NotificationKind string          `json:"notification_kind,omitempty"`
}

func extractFindings(repository, reference string, observation map[string]any) []findingInput {
	result := []findingInput{}
	for _, run := range objectList(observation["failed_runs"]) {
		kind := firstText(run, "workflow_kind", "role", "name")
		headSHA := text(run["head_sha"])
		fingerprint := "failed-run:" + kind + ":" + headSHA
		finding := newFinding(repository, "failed-run", fingerprint, reference,
			"Workflow "+firstText(run, "name", "workflow_kind")+" failed", firstText(run, "html_url", "run_url"))
		result = append(result, findingInput{Finding: finding, ObservationRef: reference,
			RunID: integer64(run["id"]), RunAttempt: integer(run["run_attempt"]), HeadSHA: headSHA})
	}
	for _, issue := range objectList(observation["testing_issues"]) {
		number := integer(issue["number"])
		finding := newFinding(repository, "testing-issue", fmt.Sprintf("testing-issue:%d", number), reference,
			firstText(issue, "title"), firstText(issue, "url", "html_url"))
		result = append(result, findingInput{Finding: finding, ObservationRef: reference, Number: number, NotificationKind: "issue"})
	}
	for _, pullRequest := range objectList(observation["open_pull_requests"]) {
		number := integer(pullRequest["number"])
		finding := newFinding(repository, "pull-request", fmt.Sprintf("pull-request:%d", number), reference,
			firstText(pullRequest, "title"), firstText(pullRequest, "url", "html_url"))
		result = append(result, findingInput{Finding: finding, ObservationRef: reference, Number: number, NotificationKind: "pull-request"})
	}
	return result
}

func newFinding(repository, kind, fingerprint, reference, summary, sourceURL string) harness.Finding {
	hash := sha256.Sum256([]byte(repository + "\x00" + fingerprint))
	return harness.Finding{ID: "finding-" + hex.EncodeToString(hash[:16]), Repository: repository, Kind: kind,
		Fingerprint: fingerprint, Status: harness.FindingOpen, Summary: summary, SourceURL: sourceURL, ObservationRef: reference}
}

func evidenceLines(details map[string]any) []string {
	result := []string{}
	for _, value := range anyList(details["failed_log_excerpt"]) {
		if line := text(value); line != "" {
			result = append(result, line)
		}
	}
	for _, annotation := range objectList(details["annotations"]) {
		if line := firstText(annotation, "message", "title"); line != "" {
			result = append(result, line)
		}
	}
	return result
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
func anyList(value any) []any { result, _ := value.([]any); return result }
func text(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}
func firstText(value map[string]any, keys ...string) string {
	for _, key := range keys {
		if current := strings.TrimSpace(text(value[key])); current != "" {
			return current
		}
	}
	return ""
}
func integer(value any) int     { result, _ := strconv.Atoi(text(value)); return result }
func integer64(value any) int64 { result, _ := strconv.ParseInt(text(value), 10, 64); return result }
