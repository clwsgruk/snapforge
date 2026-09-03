package classification

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/failure"
)

// ClassifierChain lists deterministic classifiers in evaluation order.
var ClassifierChain = []string{"disabled-workflow", "config-error", "open-pr-inventory", "testing-issue", "six-hour-timeout", "codeload-download", "snapcraft-internal-error", "launchpad-git-service-unavailable", "remote-build-missing-artifact", "generic-exit"}

// ClassifierResult contains a deterministic classification and its classifier name.
type ClassifierResult struct {
	Record map[string]any
	Name   string
}

// ClassifyDeterministically returns the first deterministic result for finding.
func ClassifyDeterministically(finding map[string]any) *ClassifierResult {
	kind := text(finding["finding_type"])
	observation, _ := finding["observation"].(map[string]any)
	identity := func() map[string]any {
		repo := text(finding["repo"])
		if repo == "" {
			repo = text(observation["repo"])
		}
		repo = normalizeRepository(repo)
		url := text(finding["run_url"])
		if url == "" {
			url = firstText(observation, "html_url", "run_url", "url")
		}
		return map[string]any{"repo": repo, "run_url": url, "workflow_role": defaultText(finding["workflow_role"], "unknown")}
	}
	result := func(name, summary, class, confidence, action string, safe bool, evidence []string, human bool) *ClassifierResult {
		record := identity()
		record["root_cause_summary"], record["class"], record["confidence"] = summary, class, confidence
		record["recommended_action"], record["safe_to_automate"], record["evidence"], record["needs_human"] = action, safe, evidence, human
		return &ClassifierResult{record, name}
	}
	switch kind {
	case "disabled-workflow":
		path := firstText(observation, "path", "id")
		if path == "" {
			path = "update"
		}
		state := defaultText(observation["state"], "disabled")
		value := result("disabled-workflow", fmt.Sprintf("Update workflow disabled (%s); deterministic enable-workflow candidate.", state), "unknown", "high", "enable-workflow", false, []string{fmt.Sprintf("workflow %s state=%s", path, state)}, false)
		value.Record["workflow_role"] = "update"
		return value
	case "config-error":
		scope := defaultText(observation["scope"], "config")
		message := defaultText(observation["message"], "configuration error")
		source := defaultText(observation["source"], "tokenator.yaml")
		value := result("config-error", fmt.Sprintf("Repository source of truth problem (%s): %s", scope, message), "unknown", "high", "dashboard-only", false, []string{fmt.Sprintf("%s %s: %s", source, scope, message)}, true)
		value.Record["workflow_role"] = "config-error"
		return value
	case "open-pr-inventory":
		number := defaultText(observation["number"], "unknown")
		title := defaultText(observation["title"], "untitled")
		base := defaultText(observation["baseRefName"], "unknown")
		value := result("open-pr-inventory", "open pull request inventory; dashboard-only unless an action plan explicitly takes it up.", "unknown", "high", "dashboard-only", false, []string{fmt.Sprintf("open pull request #%s: %s (base %s)", number, title, base)}, false)
		value.Record["workflow_role"] = "open-pr-inventory"
		return value
	case "testing-issue":
		number := defaultText(observation["number"], "unknown")
		title := defaultText(observation["title"], "untitled")
		value := result("testing-issue", "open testing-labelled issue; the deterministic decision stage plans one deduplicated GitHub tag comment.", "unknown", "high", "dashboard-only", false, []string{fmt.Sprintf("open testing issue #%s: %s", number, title)}, false)
		value.Record["workflow_role"] = "testing-issue"
		return value
	}
	if kind != "failed-run" {
		return nil
	}
	lines := classifierEvidence(observation)
	joined := strings.ToLower(strings.Join(lines, "\n"))
	if failure.ContainsTimeout(joined) {
		matched := matchingLines(lines, failure.TimeoutPatterns())
		matched = append(matched, "GitHub Actions maximum execution-time limit reached before completion; no deterministic recipe error in the supplied excerpt")
		if job := firstFailedJob(observation); job != "" {
			matched = append(matched, "first failing job: "+job)
		}
		return result("six-hour-timeout", "job hit GitHub's maximum execution-time limit before completing; evidence is too sparse to confirm a transient root cause automatically.", "transient-probable", "medium", "dashboard-only", false, matched, true)
	}
	codeloadSignatures := [][]string{{"failed to download archive", "codeload.github.com"}, {"an action could not be found at the uri"}, {"internal server error. correlation id"}}
	hits, matched := 0, []string{}
	for _, signature := range codeloadSignatures {
		for _, line := range lines {
			lower := strings.ToLower(line)
			if allContained(lower, signature) {
				hits++
				if !sliceContains(matched, line) {
					matched = append(matched, line)
				}
				break
			}
		}
	}
	if hits >= 2 {
		return result("codeload-download", "GitHub failed to download a workflow action archive from codeload before any repository logic ran.", "transient-infra", "high", "rerun-failed-jobs", true, matched, false)
	}
	internal := matchingLines(lines, []string{"snapcraft internal error"})
	if len(internal) > 0 {
		table := [][2]string{{"badrequest", "Snapcraft remote-build service returned BadRequest"}, {"notfound", "Snapcraft remote-build service returned NotFound"}, {"missingschema", "Snapcraft remote-build service returned an invalid artifact URL"}, {"ssleoferror", "Snapcraft hit an SSL EOF while talking to its service"}, {"contentdecodingerror", "Snapcraft failed to decode a remote-build service response"}, {"chunkedencodingerror", "Snapcraft lost a chunked remote-build artifact response"}, {"incompleteread", "Snapcraft received an incomplete remote-build service response"}, {"timeout", "Snapcraft internal timeout"}, {"connectionerror", "Snapcraft internal connection error"}, {"connectionreseterror", "Snapcraft internal connection reset"}, {"remotedisconnected", "Snapcraft internal remote disconnect"}}
		for _, item := range table {
			if strings.Contains(strings.ToLower(strings.Join(internal, "\n")), item[0]) {
				return result("snapcraft-internal-error", item[1]+" before the workflow could produce a trustworthy repository-root-cause signal.", "transient-infra", "high", "rerun-failed-jobs", true, internal, false)
			}
		}
		detail := internal[0]
		if index := strings.Index(strings.ToLower(detail), "snapcraft internal error:"); index >= 0 {
			detail = "Snapcraft internal error: " + strings.TrimSpace(detail[index+len("snapcraft internal error:"):])
		}
		return result("snapcraft-internal-error", detail+"; the error kind is not a recognized service-side failure, so it may be a reproducible snapcraft crash rather than a transient.", "transient-probable", "medium", "dashboard-only", false, internal, true)
	}
	if strings.Contains(joined, "git.launchpad.net") && strings.Contains(joined, "requested url returned error: 503") {
		return result("launchpad-git-service-unavailable", "Launchpad git returned HTTP 503 while Snapcraft remote-build was pushing source, before repository build logic ran.", "transient-infra", "high", "rerun-failed-jobs", true, matchingLines(lines, []string{"git.launchpad.net", "requested url returned error: 503", "git operation failed with: could not push"}), false)
	}
	timeout := failure.ContainsAny(joined, []string{"timed out waiting for build", "snapcraft remote-build --recover"})
	missing := failure.ContainsAny(joined, []string{".snap' does not exist", ".snap\" does not exist", "snap artifact, found 0", "no snap artifact"}) || regexp.MustCompile(`(?i)(?:file|cannot access).+\.snap.+(?:does not exist|no such file)`).MatchString(joined)
	if timeout || missing {
		evidence := matchingLines(lines, []string{"timed out waiting for build", "snapcraft remote-build --recover", ".snap", "snap artifact"})
		summary := "release workflow could not find the expected .snap artifact; per Snapcrafters retry policy this missing-artifact failure is retryable."
		if timeout && missing {
			summary = "remote-build timed out before producing the expected snap artifact; the later missing .snap error is retryable fallout."
		} else if timeout {
			summary = "remote-build timed out waiting for Launchpad/build service completion; this is a retryable build-service timeout."
		}
		return result("remote-build-missing-artifact", summary, "transient-infra", "high", "rerun-failed-jobs", true, evidence, false)
	}
	stripped := []string{}
	timestamp := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T[0-9:.]+Z?\s+`)
	for _, line := range lines {
		line = timestamp.ReplaceAllString(line, "")
		if strings.TrimSpace(line) != "" {
			stripped = append(stripped, line)
		}
	}
	generic := matchingLines(stripped, failure.GenericPatterns())
	if len(generic) > 0 {
		for _, line := range stripped {
			if !failure.ContainsGeneric(strings.ToLower(line)) && !strings.HasPrefix(line, "Run ") && !strings.HasPrefix(line, "failed job: ") {
				return nil
			}
		}
		return result("generic-exit", "only a generic exit-code annotation was supplied, so there is insufficient evidence to identify a transient or repository root cause.", "unknown", "low", "dashboard-only", false, append(generic, "no failed log excerpt beyond generic exit/cancel lines was supplied"), true)
	}
	return nil
}

func classifierEvidence(observation map[string]any) []string {
	source := observation
	if details, ok := observation["details"].(map[string]any); ok {
		source = details
	}
	result := []string{}
	excerptValue := source["failed_log_excerpt"]
	if excerptValue == nil {
		excerptValue = source["log_excerpt"]
	}
	if values, ok := excerptValue.([]any); ok {
		for _, v := range values {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				result = append(result, s)
			}
		}
	} else if value, ok := excerptValue.(string); ok {
		result = append(result, strings.Split(value, "\n")...)
	}
	for _, v := range anyValues(source["annotations"]) {
		if item, ok := v.(map[string]any); ok {
			for _, key := range []string{"message", "title"} {
				if value := text(item[key]); strings.TrimSpace(value) != "" {
					result = append(result, value)
				}
			}
		} else if value, ok := v.(string); ok {
			result = append(result, value)
		}
	}
	for _, v := range anyValues(source["failed_jobs"]) {
		if item, ok := v.(map[string]any); ok {
			if name := text(item["name"]); name != "" {
				result = append(result, "failed job: "+name)
			}
		} else if name, ok := v.(string); ok {
			result = append(result, "failed job: "+name)
		}
	}
	return result
}
func firstFailedJob(observation map[string]any) string {
	source := observation
	if details, ok := observation["details"].(map[string]any); ok {
		source = details
	}
	for _, v := range anyValues(source["failed_jobs"]) {
		if item, ok := v.(map[string]any); ok {
			return text(item["name"])
		}
		if name, ok := v.(string); ok {
			return name
		}
	}
	return ""
}
func matchingLines(lines, patterns []string) []string {
	result := []string{}
	for _, line := range lines {
		if failure.ContainsAny(strings.ToLower(line), patterns) && !sliceContains(result, line) {
			result = append(result, line)
		}
	}
	return result
}
func allContained(text string, patterns []string) bool {
	for _, p := range patterns {
		if !strings.Contains(text, p) {
			return false
		}
	}
	return true
}
func sliceContains(values []string, wanted string) bool {
	for _, v := range values {
		if v == wanted {
			return true
		}
	}
	return false
}
func anyValues(value any) []any { items, _ := value.([]any); return items }
