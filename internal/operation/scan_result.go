package operation

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// MonitorWorkflow produces the single-job scan result.
	MonitorWorkflow = "monitor.yaml"
	// MaxScanResultBytes bounds the full artifact, including its operation envelope.
	MaxScanResultBytes = MaxEnvelopeBytes + MaxScanRepositories*MaxRepositoryScanBytes
)

// ScanResult binds the pinned inventory to the repository files returned in one
// monitor job. Missing repositories have no returned entry.
type ScanResult struct {
	ID                   string              `json:"id"`
	Inventory            ScanInventory       `json:"inventory"`
	ExpectedRepositories []string            `json:"expected_repositories"`
	Repositories         []ScanRepositoryRef `json:"repositories"`
}

// ScanRepositoryRef identifies one exact repository record in the scan upload.
type ScanRepositoryRef struct {
	Repository  string    `json:"repository"`
	Digest      string    `json:"digest"`
	CollectedAt time.Time `json:"collected_at"`
	Complete    bool      `json:"complete"`
	Reason      string    `json:"reason,omitempty"`
}

// Path derives the only allowed archive member name for this repository.
func (r ScanRepositoryRef) Path() string {
	return fmt.Sprintf("repositories/%x.json", sha256.Sum256([]byte(r.Repository)))
}

// CoverageComplete reports whether the pinned inventory was returned in full.
func (s ScanResult) CoverageComplete() bool {
	return s.Inventory.Digest != "" && len(s.ExpectedRepositories) == len(s.Repositories) &&
		!slices.ContainsFunc(s.Repositories, func(item ScanRepositoryRef) bool { return !item.Complete })
}

func (s ScanResult) validate(e Envelope, p *problems) {
	p.check(e.Kind == KindScan && e.Run != nil && e.Run.Workflow == MonitorWorkflow, "scan_result requires a monitor scan")
	p.check(e.RecordedBy == nil, "scan_result cannot carry recorded_by")
	p.check(e.Run != nil && s.ID == ScanIDForRun(e.Run.ID) && e.OperationID == "op-"+s.ID, "scan_result does not match its run and operation ID")
	p.check(e.Outcome == OutcomeCompleted || e.Outcome == OutcomeScanIncomplete || e.Outcome == OutcomeInventoryUnavailable,
		"scan_result requires a terminal coverage outcome")
	p.check((e.Outcome == OutcomeCompleted) == s.CoverageComplete(), "scan_result completeness does not match outcome")
	p.check(ValidScanInventorySource(s.Inventory.Source), "scan_result inventory source must be a credential-free GitHub HTTPS URL")
	p.check(s.ExpectedRepositories != nil && s.Repositories != nil, "scan_result repository lists must be arrays")
	p.check(len(s.ExpectedRepositories) <= MaxScanRepositories && len(s.Repositories) <= len(s.ExpectedRepositories), "scan_result exceeds repository limit")

	if e.Outcome == OutcomeInventoryUnavailable {
		p.check(s.Inventory.Digest == "" && s.Inventory.FetchedAt.IsZero() && len(s.ExpectedRepositories) == 0 && e.Reason != "",
			"unavailable inventory must have no coverage and must include a reason")
	} else {
		p.check(digest.MatchString(s.Inventory.Digest) && validScanTime(s.Inventory.FetchedAt) &&
			!s.Inventory.FetchedAt.After(e.OccurredAt) && len(s.ExpectedRepositories) > 0, "scan_result requires a pinned inventory")
	}

	expected := repositorySet(p, "scan_result.expected_repositories", s.ExpectedRepositories)

	canonical := make(map[string]bool, len(expected))
	for name := range expected {
		lower := strings.ToLower(name)
		p.check(ValidScanRepository(name) && !canonical[lower], "scan_result expected repository is unsafe or duplicated")
		canonical[lower] = true
	}

	returned := make(map[string]bool, len(s.Repositories))
	for _, item := range s.Repositories {
		p.check(expected[item.Repository] && !returned[item.Repository], "scan_result returned repository is unexpected or duplicated")
		returned[item.Repository] = true
		p.check(validScanTime(item.CollectedAt) && !item.CollectedAt.Before(s.Inventory.FetchedAt) &&
			!item.CollectedAt.After(e.OccurredAt), "scan_result returned repository has an invalid collection time")
		p.check(digest.MatchString(item.Digest), "scan_result returned repository requires a digest")
		p.check(item.Complete == (item.Reason == "") && utf8.RuneCountInString(item.Reason) <= MaxRepositoryReasonRunes,
			"scan_result incomplete repository must have a bounded reason")
	}

	validateDiagnosticStrings(p, "scan_result", reflect.ValueOf(s))
}

// ValidScanInventorySource reports whether a pin identifies a public GitHub source.
func ValidScanInventorySource(source string) bool {
	return source != "" && publishedScanLink(source)
}

// ValidScanRepository reports whether the name identifies a repository in the
// monitored organization and can safely form REST and data branch paths.
func ValidScanRepository(name string) bool {
	repo, ok := strings.CutPrefix(name, "snapcrafters/")

	return ok && len(repo) <= 100 && repo != "." && repo != ".." && repository.MatchString(name)
}

func validScanTime(t time.Time) bool {
	return !t.IsZero() && t.Location() == time.UTC && t.Nanosecond() == 0
}

// EncodeScanRepository prepares a bounded, redacted member and derives the
// corresponding exact-byte reference for the scan envelope.
func EncodeScanRepository(result RepositoryScan, collectedAt time.Time) (ScanRepositoryRef, []byte, error) {
	var p problems

	ref := ScanRepositoryRef{Repository: result.Repository, CollectedAt: collectedAt, Complete: result.Complete, Reason: result.Reason}
	validateScanRepository(&p, result, ref)

	if err := p.err(); err != nil {
		return ScanRepositoryRef{}, nil, err
	}

	data, err := json.Marshal(result)
	if err != nil {
		return ScanRepositoryRef{}, nil, fmt.Errorf("encode scan repository: %w", err)
	}

	ref.Digest = fmt.Sprintf("sha256:%x", sha256.Sum256(data))

	return ref, data, nil
}

// DecodeScanRepository verifies a bounded repository member against its
// trusted envelope reference, including its digest, identity and coverage.
func DecodeScanRepository(data []byte, ref ScanRepositoryRef) (RepositoryScan, error) {
	if len(data) > MaxRepositoryScanBytes || ref.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256(data)) {
		return RepositoryScan{}, fmt.Errorf("%w: scan repository member size or digest", ErrInvalid)
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var result RepositoryScan
	if err := decoder.Decode(&result); err != nil {
		return RepositoryScan{}, fmt.Errorf("decode scan repository: %w", err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return RepositoryScan{}, fmt.Errorf("%w: scan repository member must contain one JSON value", ErrInvalid)
	}

	var p problems
	validateScanRepository(&p, result, ref)

	if err := p.err(); err != nil {
		return RepositoryScan{}, err
	}

	return result, nil
}

func validateScanRepository(p *problems, result RepositoryScan, ref ScanRepositoryRef) {
	p.check(ValidScanRepository(result.Repository) && result.Repository == ref.Repository &&
		result.Complete == ref.Complete && result.Reason == ref.Reason, "scan repository does not match its coverage reference")
	p.check(validScanTime(ref.CollectedAt), "scan repository collection time must be whole-second UTC")
	result.validate(p, "scan_repository", make(map[string]bool), make(map[string]bool))
	validateDiagnosticStrings(p, "scan_repository", reflect.ValueOf(result))
	validateRepositoryScanLinks(p, "scan_repository", result)

	if result.Observation != nil {
		p.check(result.Observation.CollectedAt == ref.CollectedAt.Format(time.RFC3339), "scan repository observation time does not match its coverage reference")
	}

	for _, finding := range result.Findings {
		p.check(finding.LastSeenAt.Equal(ref.CollectedAt) && finding.FirstSeenAt.Equal(ref.CollectedAt) &&
			strings.HasPrefix(finding.ObservationRef, "scan:"), "scan repository finding does not match its observation")
	}
}
