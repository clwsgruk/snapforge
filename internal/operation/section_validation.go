package operation

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/clwsgruk/snapforge/internal/observation"
)

var (
	scanURLFragment       = regexp.MustCompile(`^[A-Za-z0-9_:-]{1,128}$`)
	scanURLQueryParameter = regexp.MustCompile(`^(?:pr=[0-9]{1,10}|check_suite_focus=true)$`)
)

func repositorySet(p *problems, field string, names []string) map[string]bool {
	set := make(map[string]bool, len(names))

	for index, name := range names {
		p.check(repository.MatchString(name) && !set[name], "%s[%d] %q is invalid or duplicated", field, index, name)
		set[name] = true
	}

	return set
}

func (r RepositoryScan) validate(p *problems, field string, findingIDs, classificationIDs map[string]bool) {
	p.check(r.Complete || (r.Observation == nil && len(r.Findings) == 0 && len(r.Classifications) == 0),
		"%s incomplete result cannot publish observations, findings or classifications", field)
	p.check(r.Complete || (r.Reason != "" && utf8.RuneCountInString(r.Reason) <= MaxRepositoryReasonRunes),
		"%s incomplete result requires a reason of at most %d runes", field, MaxRepositoryReasonRunes)
	p.check(!r.Complete || r.Reason == "", "%s complete result cannot carry an incomplete reason", field)
	p.check(len(r.Findings) <= MaxRepositoryFindings, "%s findings exceed %d", field, MaxRepositoryFindings)
	p.check(len(r.Classifications) <= MaxRepositoryClassifications, "%s classifications exceed %d", field, MaxRepositoryClassifications)

	encoded, err := json.Marshal(r)
	p.check(err == nil && len(encoded) <= MaxRepositoryScanBytes, "%s must encode to at most %d bytes; mark it incomplete", field, MaxRepositoryScanBytes)

	if r.Complete {
		p.check(r.Observation != nil, "%s complete result requires an observation", field)
	}

	validateClassificationSources(p, field, r)

	if r.Observation != nil {
		validateScanObservation(p, field+".observation", r.Repository, *r.Observation)
	}

	localFindings := make(map[string]observation.Finding)

	for index, finding := range r.Findings {
		validID := identifier.MatchString(finding.ID) && strings.HasPrefix(finding.ID, "finding-")
		p.check(validID && finding.Repository == r.Repository && !findingIDs[finding.ID],
			"%s.findings[%d] has an unsafe, unprefixed, duplicate or misbound id", field, index)
		p.check(utf8.RuneCountInString(finding.Summary) <= MaxRecordSummaryRunes,
			"%s.findings[%d].summary exceeds %d runes", field, index, MaxRecordSummaryRunes)
		findingIDs[finding.ID] = true
		localFindings[finding.ID] = finding
	}

	for index, classification := range r.Classifications {
		finding, found := localFindings[classification.FindingID]
		p.check(classification.SourceURL == "" || classification.SourceURL == finding.SourceURL,
			"%s.classifications[%d] source URL differs from its finding", field, index)
		p.check(identifier.MatchString(classification.ID) && strings.HasPrefix(classification.ID, "classification-") &&
			identifier.MatchString(classification.FindingID) && found &&
			classification.Repository == r.Repository && !classificationIDs[classification.ID],
			"%s.classifications[%d] has an unsafe, unprefixed, duplicate, dangling or misbound identity", field, index)
		p.check(utf8.RuneCountInString(classification.Summary) <= MaxRecordSummaryRunes,
			"%s.classifications[%d].summary exceeds %d runes", field, index, MaxRecordSummaryRunes)
		classificationIDs[classification.ID] = true
		p.check(!math.IsNaN(classification.Confidence) && !math.IsInf(classification.Confidence, 0) &&
			classification.Confidence >= 0 && classification.Confidence <= 1,
			"%s.classifications[%d].confidence must be finite and between 0 and 1", field, index)
		p.check(len(classification.Evidence) <= MaxClassificationEvidence,
			"%s.classifications[%d].evidence exceeds %d lines", field, index, MaxClassificationEvidence)

		for line, evidence := range classification.Evidence {
			p.check(utf8.RuneCountInString(evidence) <= MaxClassificationEvidenceRunes,
				"%s.classifications[%d].evidence[%d] exceeds %d runes; use a redacted artifact", field, index, line, MaxClassificationEvidenceRunes)
		}
	}
}

func validateScanObservation(p *problems, field, name string, value observation.Observation) {
	p.check(value.SchemaVersion > 0, "%s.schema_version must be positive", field)
	p.check(value.RepositorySource != "", "%s.repository_source is required", field)
	p.check(len(value.Repositories) == 1 && value.Repositories[0] == name, "%s.repositories must be exactly [%s]", field, name)

	collectedAt, err := time.Parse(time.RFC3339, value.CollectedAt)
	p.check(err == nil && value.CollectedAt == collectedAt.UTC().Format(time.RFC3339),
		"%s.collected_at must be UTC 'Z' with whole seconds", field)

	for index, item := range value.Workflows {
		p.check(item.Repository == name, "%s.workflows[%d].repository must match its result", field, index)
	}

	for index, item := range value.WorkflowFilenameDrift {
		p.check(item.Repository == name, "%s.workflow_filename_drift[%d].repository must match its result", field, index)
	}

	for index, item := range value.FailedRuns {
		p.check(item.Repository == name, "%s.failed_runs[%d].repository must match its result", field, index)
	}

	for index, item := range value.InProgressRuns {
		p.check(item.Repository == name, "%s.in_progress_runs[%d].repository must match its result", field, index)
	}

	for index, item := range value.PullRequests {
		p.check(item.Repository == name, "%s.open_pull_requests[%d].repository must match its result", field, index)
	}

	for index, item := range value.TestingIssues {
		p.check(item.Repository == name, "%s.testing_issues[%d].repository must match its result", field, index)
	}

	for index, item := range value.ConfigErrors {
		p.check(item.Scope == name, "%s.config_errors[%d].scope must match its result; global errors belong to coverage", field, index)
	}
}

// validateDiagnosticStrings applies the scan redaction rule to every published
// string and fails closed on any unhandled container or value kind.
func validateDiagnosticStrings(p *problems, field string, value reflect.Value) {
	if !value.IsValid() {
		return
	}

	switch value.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !value.IsNil() {
			validateDiagnosticStrings(p, field, value.Elem())
		}
	case reflect.Struct:
		valueType := value.Type()
		for index := range value.NumField() {
			if valueType.Field(index).IsExported() {
				validateDiagnosticStrings(p, field+"."+valueType.Field(index).Name, value.Field(index))
			}
		}
	case reflect.Slice, reflect.Array:
		for index := range value.Len() {
			validateDiagnosticStrings(p, fmt.Sprintf("%s[%d]", field, index), value.Index(index))
		}
	case reflect.String:
		p.check(IsDiagnostic(value.String()), "%s must be redacted, bounded text; pass it through Diagnostic", field)
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		// Numeric and boolean fields carry no free text.
	default:
		p.check(false, "%s has unsupported publication kind %s", field, value.Kind())
	}
}

func validateRepositoryScanLinks(p *problems, field string, result RepositoryScan) {
	for findingIndex, finding := range result.Findings {
		p.check(publishedScanLink(finding.SourceURL), "%s.findings[%d].source_url is not an allowed GitHub link", field, findingIndex)
	}

	if result.Observation == nil {
		return
	}

	value := *result.Observation
	for index, item := range value.Workflows {
		p.check(publishedScanLink(item.URL), "scan workflow[%d] URL is not an allowed GitHub link", index)
	}

	for index, item := range value.WorkflowFilenameDrift {
		p.check(publishedScanLink(item.URL), "scan workflow drift[%d] URL is not an allowed GitHub link", index)
	}

	for index, item := range value.FailedRuns {
		p.check(publishedScanLink(item.URL), "scan failed run[%d] URL is not an allowed GitHub link", index)
	}

	for index, item := range value.InProgressRuns {
		p.check(publishedScanLink(item.URL), "scan active run[%d] URL is not an allowed GitHub link", index)
	}

	for index, item := range value.PullRequests {
		p.check(publishedScanLink(item.URL), "scan pull request[%d] URL is not an allowed GitHub link", index)
	}

	for index, item := range value.TestingIssues {
		p.check(publishedScanLink(item.URL), "scan testing issue[%d] URL is not an allowed GitHub link", index)
	}

	for index, item := range value.ConfigErrors {
		p.check(publishedScanLink(item.URL), "scan config error[%d] URL is not an allowed GitHub link", index)
	}
}

func publishedScanLink(value string) bool {
	if value == "" {
		return true
	}

	parsed, err := url.Parse(value)
	allowedHost := parsed != nil && (parsed.Host == "github.com" || parsed.Host == "raw.githubusercontent.com")
	ok := err == nil && parsed.Scheme == "https" && allowedHost && parsed.User == nil &&
		!parsed.ForceQuery && (parsed.Fragment == "" || scanURLFragment.MatchString(parsed.Fragment))

	if ok && parsed.RawQuery != "" {
		for parameter := range strings.SplitSeq(parsed.RawQuery, "&") {
			ok = ok && scanURLQueryParameter.MatchString(parameter)
		}
	}

	if !ok {
		return false
	}

	base := *parsed
	base.RawQuery, base.Fragment = "", ""
	canonical := base.String()

	if parsed.RawQuery != "" {
		canonical += "?" + parsed.RawQuery
	}

	if parsed.Fragment != "" {
		canonical += "#" + parsed.Fragment
	}

	return canonical == value && IsDiagnostic(base.String())
}

// Validate checks that a measurement contains only bounded non-negative
// numbers. Its typed shape is its redaction rule: no free-form text is allowed.
func (m Measure) Validate() error {
	var p problems
	p.check(gitObjectID.MatchString(m.HeadSHA), "measure.head_sha must be a full Git SHA")

	for _, field := range []struct {
		name  string
		value int64
	}{
		{name: "tree_bytes", value: m.TreeBytes},
		{name: "dashboard_bytes", value: m.DashboardBytes},
		{name: "reachable_history_bytes", value: m.ReachableHistoryBytes},
		{name: "weekly_growth_bytes", value: m.WeeklyGrowthBytes},
		{name: "file_count", value: m.FileCount},
		{name: "commit_count", value: m.CommitCount},
		{name: "snapshot_fetch_ms", value: m.SnapshotFetchMilliseconds},
	} {
		p.check(field.value >= 0, "measure.%s must be non-negative", field.name)
	}

	encoded, err := json.Marshal(m)
	p.check(err == nil && len(encoded) <= MaxMeasureBytes, "measure section must encode to at most %d bytes", MaxMeasureBytes)

	return p.err()
}
