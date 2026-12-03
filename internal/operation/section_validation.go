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

// Validate checks coverage consistency, manifest binding, redaction and the
// independent size cap of a reconcile-only scan section.
func (s Scan) Validate() error {
	var p problems

	s.validate(&p)

	return p.err()
}

func (s Scan) validate(p *problems) {
	p.check(identifier.MatchString(s.ID), "scan.id %q is not a valid identifier", s.ID)
	p.check(s.Inventory.Source != "", "scan.inventory.source is required")
	p.check((s.Inventory.Digest == "") == s.Inventory.FetchedAt.IsZero(), "scan.inventory digest and fetched_at must be present together")
	p.check(s.Inventory.Digest == "" || digest.MatchString(s.Inventory.Digest), "scan.inventory.digest must be sha256:<64 lowercase hex>")

	if strings.Contains(s.Inventory.Source, "://") {
		p.check(publishedScanLink(s.Inventory.Source), "scan.inventory.source must be a credential-free GitHub HTTPS URL")
	}

	p.check(len(s.ExpectedRepositories) <= MaxScanRepositories, "scan expected repositories exceed %d", MaxScanRepositories)
	p.check(len(s.Batches) <= MaxScanBatches, "scan batches exceed %d", MaxScanBatches)

	expected := repositorySet(p, "scan.expected_repositories", s.ExpectedRepositories)
	batchExpected := make(map[string]bool)
	returned := make(map[string]bool)
	complete := make(map[string]bool)
	batchIDs := make(map[string]bool)

	for index, batch := range s.Batches {
		field := fmt.Sprintf("scan.batches[%d]", index)
		p.check(identifier.MatchString(batch.ID) && !batchIDs[batch.ID], "%s.id is empty, invalid or duplicated", field)
		hasResult := len(batch.ReturnedRepositories) > 0
		p.check(hasResult == (batch.RunAttempt > 0), "%s.run_attempt is required exactly when a result was returned", field)
		p.check(hasResult == (batch.ResultDigest != "") && (!hasResult || digest.MatchString(batch.ResultDigest)),
			"%s.result_digest is required exactly when a result was returned", field)
		batchIDs[batch.ID] = true

		inBatch := repositorySet(p, field+".expected_repositories", batch.ExpectedRepositories)
		for name := range inBatch {
			p.check(expected[name], "%s.expected_repositories contains %q outside the scan inventory", field, name)
			p.check(!batchExpected[name], "repository %q occurs in more than one batch", name)
			batchExpected[name] = true
		}

		batchReturned := repositorySet(p, field+".returned_repositories", batch.ReturnedRepositories)
		for name := range batchReturned {
			p.check(inBatch[name], "%s.returned_repositories contains unscheduled repository %q", field, name)
			p.check(!returned[name], "repository %q was returned by more than one batch", name)
			returned[name] = true
		}

		batchComplete := repositorySet(p, field+".complete_repositories", batch.CompleteRepositories)
		for name := range batchComplete {
			p.check(batchReturned[name], "%s.complete_repositories contains unreturned repository %q", field, name)
			p.check(!complete[name], "repository %q was completed by more than one batch", name)
			complete[name] = true
		}
	}

	for name := range expected {
		p.check(batchExpected[name], "expected repository %q is not assigned to a batch", name)
	}

	validateDiagnosticStrings(p, "scan", reflect.ValueOf(s))

	encoded, err := json.Marshal(s)
	p.check(err == nil && len(encoded) <= MaxScanBytes, "scan section must encode to at most %d bytes", MaxScanBytes)
}

// CoverageComplete reports whether every expected repository was both returned
// and marked complete by reconcile. An empty inventory has complete coverage.
func (s Scan) CoverageComplete() bool {
	returned := make(map[string]bool)
	complete := make(map[string]bool)

	for _, batch := range s.Batches {
		for _, name := range batch.ReturnedRepositories {
			returned[name] = true
		}

		for _, name := range batch.CompleteRepositories {
			complete[name] = true
		}
	}

	for _, name := range s.ExpectedRepositories {
		if !returned[name] || !complete[name] {
			return false
		}
	}

	return true
}

func repositorySet(p *problems, field string, names []string) map[string]bool {
	set := make(map[string]bool, len(names))

	for index, name := range names {
		p.check(repository.MatchString(name) && !set[name], "%s[%d] %q is invalid or duplicated", field, index, name)
		set[name] = true
	}

	return set
}

// Validate checks one batch body. Envelope.Validate additionally binds
// RunAttempt to the executing run.
func (b ScanBatchResult) Validate() error {
	var p problems

	b.validate(&p)

	return p.err()
}

func (b ScanBatchResult) validate(p *problems) {
	p.check(identifier.MatchString(b.ScanID), "scan_batch.scan_id is invalid")
	p.check(digest.MatchString(b.InventoryDigest), "scan_batch.inventory_digest must be sha256:<64 lowercase hex>")
	p.check(b.RunAttempt > 0, "scan_batch.run_attempt must be positive")
	p.check(identifier.MatchString(b.BatchID), "scan_batch.batch_id is invalid")
	p.check(len(b.ExpectedRepositories) > 0 && len(b.ExpectedRepositories) <= MaxScanBatchRepositories,
		"scan_batch expected repositories must contain between 1 and %d entries", MaxScanBatchRepositories)
	p.check(len(b.Repositories) <= MaxScanBatchRepositories, "scan_batch repository results exceed %d", MaxScanBatchRepositories)

	expected := repositorySet(p, "scan_batch.expected_repositories", b.ExpectedRepositories)
	results := make(map[string]bool)
	findingIDs := make(map[string]bool)
	classificationIDs := make(map[string]bool)

	for index, result := range b.Repositories {
		field := fmt.Sprintf("scan_batch.repositories[%d]", index)
		p.check(expected[result.Repository] && !results[result.Repository], "%s.repository is unexpected or duplicated", field)
		results[result.Repository] = true
		result.validate(p, field, findingIDs, classificationIDs)
	}

	for name := range expected {
		p.check(results[name], "scan_batch expected repository %q has no result; mark it incomplete", name)
	}

	validateDiagnosticStrings(p, "scan_batch", reflect.ValueOf(b))
	validateScanBatchLinks(p, b)

	encoded, err := json.Marshal(b)
	p.check(err == nil && len(encoded) <= MaxScanBatchBytes, "scan_batch section must encode to at most %d bytes", MaxScanBatchBytes)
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

	localFindings := make(map[string]bool)

	for index, finding := range r.Findings {
		validID := identifier.MatchString(finding.ID) && strings.HasPrefix(finding.ID, "finding-")
		p.check(validID && finding.Repository == r.Repository && !findingIDs[finding.ID],
			"%s.findings[%d] has an unsafe, unprefixed, duplicate or misbound id", field, index)
		p.check(utf8.RuneCountInString(finding.Summary) <= MaxRecordSummaryRunes,
			"%s.findings[%d].summary exceeds %d runes", field, index, MaxRecordSummaryRunes)
		findingIDs[finding.ID] = true
		localFindings[finding.ID] = true
	}

	for index, classification := range r.Classifications {
		p.check(identifier.MatchString(classification.ID) && strings.HasPrefix(classification.ID, "classification-") &&
			identifier.MatchString(classification.FindingID) && localFindings[classification.FindingID] &&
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

func validateScanBatchLinks(p *problems, batch ScanBatchResult) {
	for resultIndex, result := range batch.Repositories {
		validateRepositoryScanLinks(p, fmt.Sprintf("scan_batch.repositories[%d]", resultIndex), result)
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
