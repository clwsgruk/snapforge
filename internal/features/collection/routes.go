package collection

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/triage"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const (
	// RouteSchemaVersion identifies the recoverable due-work sidecar.
	RouteSchemaVersion = "snapforge-scan-routes-v1"
	// MaxRouteBytes bounds the sidecar consumed by later repair/apply packets.
	MaxRouteBytes = 1 << 20
	maxRouteCount = operation.MaxScanRepositories * operation.MaxRepositoryFindings
)

// WorkRoute records due work without dispatching it. ID is stable for a finding;
// ObservationRef identifies the evidence revision that later packets must revalidate.
type WorkRoute struct {
	ID             string                  `json:"id"`
	Kind           string                  `json:"kind"`
	Action         string                  `json:"action"`
	Repository     string                  `json:"repository"`
	FindingID      string                  `json:"finding_id"`
	ObservationRef string                  `json:"observation_ref"`
	ObservedAt     time.Time               `json:"observed_at"`
	Disposition    harness.Disposition     `json:"disposition,omitempty"`
	Recovery       triage.RecoveryPolicy   `json:"recovery,omitempty"`
	Constraints    []triage.RecoveryPolicy `json:"constraints,omitempty"`
	Validation     []string                `json:"validation,omitempty"`
	AgentRequired  bool                    `json:"agent_classification_required"`
}

// RouteFile is the redacted routing sidecar emitted beside the scan envelope.
type RouteFile struct {
	SchemaVersion string      `json:"schema_version"`
	ScanID        string      `json:"scan_id"`
	Routes        []WorkRoute `json:"routes"`
}

// BuildRoutes derives due work only from complete repository results. Incomplete
// and missing repositories cannot create new actions or resolve earlier work.
func BuildRoutes(scanID string, results []BatchResult) RouteFile {
	file := RouteFile{SchemaVersion: RouteSchemaVersion, ScanID: scanID, Routes: []WorkRoute{}}

	for _, result := range results {
		for _, repository := range result.Repositories {
			if !repository.Complete {
				continue
			}

			assessments := make(map[string]triage.Assessment, len(repository.Assessments))
			for _, assessment := range repository.Assessments {
				assessments[assessment.Classification.FindingID] = assessment
			}

			for _, finding := range repository.Findings {
				assessment, classified := assessments[finding.ID]
				route := WorkRoute{
					ID:             "work-" + finding.ID,
					Repository:     finding.Repository,
					FindingID:      finding.ID,
					ObservationRef: finding.ObservationRef,
					ObservedAt:     finding.LastSeenAt,
					AgentRequired:  classified && assessment.AgentRequired,
				}

				switch {
				case finding.Kind == "testing-issue" || finding.Kind == "pull-request":
					route.Kind, route.Action = "apply", "fyi"
				case classified && assessment.AgentRequired:
					route.Kind, route.Action = "classify", "classify"
				case classified && (assessment.ReviewRequired || !assessment.Classification.Authoritative ||
					assessment.Classification.Disposition == harness.Unknown || assessment.Classification.Disposition == harness.Blocked):
					route.Kind, route.Action = "review", "review"
				case classified && assessment.Classification.Disposition == harness.NonTransient:
					route.Kind, route.Action = "repair", "repair"
				case classified && assessment.Classification.Disposition == harness.Transient:
					route.Kind, route.Action = "apply", "rerun"
				default:
					route.Kind, route.Action = "review", "review"
				}

				if classified {
					route.Disposition = assessment.Classification.Disposition
					route.Recovery = assessment.Recovery
					route.Constraints = slices.Clone(assessment.Constraints)
					route.Validation = slices.Clone(assessment.Validation)
				}

				file.Routes = append(file.Routes, route)
			}
		}
	}

	slices.SortFunc(file.Routes, func(left, right WorkRoute) int {
		return strings.Compare(left.ID+"\x00"+left.ObservationRef, right.ID+"\x00"+right.ObservationRef)
	})

	return file
}

// Validate checks stable route identity and all published diagnostic strings.
func (f RouteFile) Validate() error {
	if f.SchemaVersion != RouteSchemaVersion || !scanIdentifier.MatchString(f.ScanID) || f.Routes == nil || len(f.Routes) > maxRouteCount {
		return fmt.Errorf("%w: invalid route file header or size", ErrInvalidBatch)
	}

	seen := make(map[string]bool)
	for _, route := range f.Routes {
		if route.ID != "work-"+route.FindingID || !scanIdentifier.MatchString(route.ID) ||
			!contentsRepositoryName(route.Repository) || !scanIdentifier.MatchString(route.FindingID) ||
			route.ObservationRef == "" || !utcWholeSeconds(route.ObservedAt) || seen[route.ID] ||
			!validRouteKind(route.Kind, route.Action) || (route.Kind == "classify") != route.AgentRequired ||
			!operation.IsDiagnostic(route.ObservationRef) {
			return fmt.Errorf("%w: invalid route identity or binding", ErrInvalidBatch)
		}

		seen[route.ID] = true

		if !route.Recovery.Valid() {
			return fmt.Errorf("%w: invalid route recovery policy", ErrInvalidBatch)
		}

		for _, policy := range route.Constraints {
			if !policy.Valid() {
				return fmt.Errorf("%w: invalid route recovery constraint", ErrInvalidBatch)
			}
		}

		for _, validator := range route.Validation {
			if validator == "" || !operation.IsDiagnostic(validator) {
				return fmt.Errorf("%w: invalid route validator", ErrInvalidBatch)
			}
		}
	}

	return nil
}

func validRouteKind(kind, action string) bool {
	switch kind {
	case "repair":
		return action == "repair"
	case "apply":
		return action == "rerun" || action == "fyi"
	case "classify":
		return action == "classify"
	case "review":
		return action == "review"
	default:
		return false
	}
}

// Encode validates and canonically encodes due-work routes.
func (f RouteFile) Encode() ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}

	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode scan routes: %w", err)
	}

	return append(data, '\n'), nil
}

// DecodeRoutes strictly decodes a routing sidecar for a later dispatcher.
func DecodeRoutes(data []byte) (RouteFile, error) {
	if len(bytes.TrimSpace(data)) == 0 || len(data) > MaxRouteBytes {
		return RouteFile{}, fmt.Errorf("%w: empty or oversized route file", ErrInvalidBatch)
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var file RouteFile
	if err := decoder.Decode(&file); err != nil {
		return RouteFile{}, fmt.Errorf("%w: decode routes: %w", ErrInvalidBatch, err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return RouteFile{}, fmt.Errorf("%w: trailing route JSON", ErrInvalidBatch)
	}

	if err := file.Validate(); err != nil {
		return RouteFile{}, err
	}

	return file, nil
}
