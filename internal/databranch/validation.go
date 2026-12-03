package databranch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	validationDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	// forbiddenSetting matches setting keys that must never be published:
	// secrets, keys, credential locations and host-local dashboard identity
	// configuration.
	forbiddenSetting = regexp.MustCompile(`(?i)(token|secret|password|passwd|credential|private|approver|capability|identity|email|(^|[-_.])keys?($|[-_.]))`)
	// actorHandle matches a GitHub login or app bot actor.
	actorHandle = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})(?:\[bot\])?$`)
	// urlFragment matches page anchors such as GitHub comment and step links.
	urlFragment = regexp.MustCompile(`^[A-Za-z0-9_:-]{1,128}$`)
	// compactJSONCredential is a token-like JSON header, not a page anchor.
	compactJSONCredential = regexp.MustCompile(`^eyJ[A-Za-z0-9_-]{4,}$`)
	// urlQueryParameter matches the only query parameters GitHub links need.
	urlQueryParameter = regexp.MustCompile(`^(?:pr=[0-9]{1,10}|check_suite_focus=true)$`)
)

type problems []string

func (p *problems) check(ok bool, format string, args ...any) {
	if !ok {
		*p = append(*p, fmt.Sprintf(format, args...))
	}
}

// text requires published free text to be redacted, bounded diagnostic text.
func (p *problems) text(field, value string) {
	p.check(operation.IsDiagnostic(value), "%s must be redacted, bounded text; pass it through operation.Diagnostic", field)
}

// link requires a published URL to be an HTTPS link on github.com or
// raw.githubusercontent.com, without a port or credentials, whose text, apart
// from a plain page anchor and allowlisted query parameters, is redacted
// diagnostic text. Other query strings are rejected because they
// commonly carry tokens.
func (p *problems) link(field, value string) {
	if value == "" {
		return
	}

	parsed, err := url.Parse(value)
	ok := err == nil && parsed.Scheme == "https" && parsed.User == nil &&
		(strings.EqualFold(parsed.Hostname(), "github.com") || strings.EqualFold(parsed.Hostname(), "raw.githubusercontent.com")) &&
		parsed.Port() == "" && !strings.HasSuffix(parsed.Host, ":") &&
		!parsed.ForceQuery && (parsed.Fragment == "" ||
		(urlFragment.MatchString(parsed.Fragment) && !compactJSONCredential.MatchString(parsed.Fragment)))

	if ok && parsed.RawQuery != "" {
		for parameter := range strings.SplitSeq(parsed.RawQuery, "&") {
			ok = ok && urlQueryParameter.MatchString(parameter)
		}
	}

	if ok {
		base := *parsed
		base.RawQuery, base.Fragment = "", ""

		canonical := base.String()
		if parsed.RawQuery != "" {
			canonical += "?" + parsed.RawQuery
		}

		if parsed.Fragment != "" {
			canonical += "#" + parsed.Fragment
		}

		// Diagnostic's URL display safeguard removes every query and fragment.
		// Hide only the scheme separator for this fixed-point check so it checks
		// the whole link for credentials without discarding those components.
		// Path and Fragment are also checked in their percent-decoded forms.
		diagnostic := strings.Replace(value, "://", ":", 1)
		ok = canonical == value && operation.IsDiagnostic(diagnostic) &&
			operation.IsDiagnostic(parsed.Path) && operation.IsDiagnostic(parsed.Fragment)
	}

	p.check(ok, "%s must be an HTTPS link on github.com or raw.githubusercontent.com without a port, credentials or unsupported query parameters", field)
}

// evidence applies the envelope evidence rules to a published reference.
func (p *problems) evidence(field string, ref operation.EvidenceRef) {
	if err := ref.Validate(); err != nil {
		p.check(false, "%s: %v", field, err)
	}
}

// Validate checks d against the dashboard contract. Violations are reported
// together, wrapped in ErrInvalidDashboard. Free text authored by Snapforge
// must already be redacted with operation.Diagnostic; Validate rejects text
// that Diagnostic would change rather than rewriting it.
func (d Dashboard) Validate() error {
	var p problems

	p.check(d.SchemaVersion == DashboardSchemaVersion, "schema_version %q is not %q", d.SchemaVersion, DashboardSchemaVersion)
	p.check(!d.InitializedAt.IsZero() && d.InitializedAt.Location() == time.UTC, "initialized_at must be a nonzero UTC time")
	p.check(!d.GeneratedAt.IsZero(), "generated_at is required")
	p.check(d.ApplicationVersion != "" && identifierText(d.ApplicationVersion), "application_version is required")
	p.check(d.Schedule.Cron != "" && d.Schedule.Label != "" && d.Schedule.OverdueAfterSeconds > 0, "schedule requires cron, label and overdue_after_seconds")

	if d.LastScan != nil {
		p.check(d.LastScan.ID != "" && d.LastScan.OperationID != "", "last_scan requires id and operation_id")
		p.check(validScanStatus(d.LastScan.Status), "last_scan.status %q is not recognised", d.LastScan.Status)
		p.text("last_scan.reason", d.LastScan.Reason)
		p.text("last_scan.trigger", d.LastScan.Trigger)
		p.text("last_scan.inventory.source", d.LastScan.Inventory.Source)
		p.link("last_scan.inventory.url", d.LastScan.Inventory.URL)
	}

	if d.PublicationBacklog != nil {
		p.check(!d.PublicationBacklog.OldestUnprocessedAt.IsZero() && d.PublicationBacklog.LagSeconds >= 0,
			"publication_backlog requires oldest_unprocessed_at and non-negative lag_seconds")
	}

	if d.LatestMeasurement != nil {
		measurement := d.LatestMeasurement
		p.check(!measurement.MeasuredAt.IsZero(), "latest_measurement.measured_at is required")
		p.check(measurement.Measure.Validate() == nil, "latest_measurement.measure must contain non-negative bounded metrics")
		p.check(measurement.SnapshotOverLimit == measurement.Measure.SnapshotOverThreshold(),
			"latest_measurement.snapshot_over_limit does not match dashboard_bytes")
		p.check(measurement.HistoryOverLimit == measurement.Measure.HistoryOverThreshold(),
			"latest_measurement.history_over_limit does not match reachable_history_bytes")
	}

	for index, configError := range d.Observations.ConfigErrors {
		field := fmt.Sprintf("observations.config_errors[%d]", index)
		p.text(field+".message", configError.Message)
		p.text(field+".source", configError.Source)
		p.text(field+".scope", configError.Scope)
		p.link(field+".url", configError.URL)
	}

	d.validateSettings(&p)
	d.validateOperations(&p)
	d.validateRecords(&p)

	if len(p) == 0 {
		return nil
	}

	return fmt.Errorf("%w: %s", ErrInvalidDashboard, strings.Join(p, "; "))
}

func (d Dashboard) validateSettings(p *problems) {
	for key, value := range d.Settings {
		p.check(!forbiddenSetting.MatchString(key), "setting %q must not be published", key)

		decoder := json.NewDecoder(bytes.NewReader(value))
		decoder.UseNumber()

		var decoded any
		if err := decoder.Decode(&decoded); err != nil {
			p.check(false, "setting %q is not JSON", key)

			continue
		}

		switch typed := decoded.(type) {
		case string:
			p.text(fmt.Sprintf("setting %q", key), typed)
		case bool, json.Number, nil:
		default:
			p.check(false, "setting %q must be a string, number, boolean or null", key)
		}
	}
}

func (d Dashboard) validateOperations(p *problems) {
	operations := make(map[string]bool, len(d.Operations))

	for index, op := range d.Operations {
		field := fmt.Sprintf("operations[%d]", index)
		p.check(op.ID != "" && !operations[op.ID], "%s.id %q is empty or duplicated", field, op.ID)
		operations[op.ID] = true

		p.check(op.Status.Terminal() || op.Status == operation.StatusPending || op.Status == operation.StatusRunning, "%s.status %q is not recognised", field, op.Status)
		p.check(op.Outcome == "" || op.Outcome.Status() == op.Status, "%s outcome %q does not match status %q", field, op.Outcome, op.Status)
		p.check(!op.OperatorRetryAllowed || op.Outcome.Retryable(), "%s outcome %q cannot be retried", field, op.Outcome)
		p.check(op.Lineage.RetryOf != op.ID, "%s cannot retry itself", field)
		p.text(field+".reason", op.Reason)

		if evidence := op.RepairObservation; evidence != nil {
			p.check(op.Kind == operation.KindRepair && evidence.ObservationRef != "" && operation.IsDiagnostic(evidence.ObservationRef) &&
				!evidence.ObservedAt.IsZero() && operation.ValidIdentifier(evidence.ClassificationID), "%s has an invalid repair observation", field)
		}

		if op.Owner != nil {
			p.check(op.Owner.Validate() == nil, "%s has an invalid controller owner", field)
		}

		if op.Kind == operation.KindClassify {
			source := op.ClassificationSource
			p.check(source != nil && source.Validate() == nil && source.FindingID == op.Subject.FindingID &&
				source.ClassificationID(op.Subject.Repository) == op.ID && operation.ValidRepository(op.Subject.Repository),
				"%s classification source does not match its operation", field)
			p.check((op.ClassificationResult != nil) == (op.Outcome == operation.OutcomeCompleted),
				"%s classification result is required only when completed", field)

			if result := op.ClassificationResult; result != nil {
				p.check(source != nil && result.Source == *source && result.Validate() == nil,
					"%s classification result does not match its source", field)
			}
		} else {
			p.check(op.ClassificationSource == nil && op.ClassificationResult == nil, "%s has unrelated classification fields", field)
		}

		if op.Intent != nil {
			p.check(op.Intent.Validate(op.Kind) == nil, "%s.intent does not match its operation", field)
		}

		if op.Budget != nil {
			p.check(op.Budget.MaxIterations > 0 && op.Budget.UsedIterations <= op.Budget.MaxIterations && len(op.Attempts) <= op.Budget.MaxIterations,
				"%s budget is inconsistent with its attempts", field)
		}

		for attempt, value := range op.Attempts {
			p.check(value.Iteration == attempt+1, "%s.attempts[%d].iteration must be %d", field, attempt, attempt+1)
			attemptField := fmt.Sprintf("%s.attempts[%d]", field, attempt)
			p.text(attemptField+".diagnostic", value.Diagnostic)
			p.text(attemptField+".failed_validator", value.FailedValidator)
			p.text(attemptField+".usage.model", value.Usage.Model)

			for check, validation := range value.Validations {
				p.text(fmt.Sprintf("%s.validations[%d].name", attemptField, check), validation.Name)
				p.text(fmt.Sprintf("%s.validations[%d].status", attemptField, check), validation.Status)
			}

			for ref, evidence := range value.Evidence {
				p.evidence(fmt.Sprintf("%s.evidence[%d]", attemptField, ref), evidence)
			}
		}

		for _, evidence := range op.PublicEvidence {
			p.check(evidence.Validate() == nil && op.Kind == operation.KindRepair, "%s has invalid public repair evidence", field)
		}

		for ref, evidence := range op.Evidence {
			p.evidence(fmt.Sprintf("%s.evidence[%d]", field, ref), evidence)
		}

		for phase, value := range op.Phases {
			phaseField := fmt.Sprintf("%s.phases[%d]", field, phase)
			p.text(phaseField+".name", value.Name)
			p.text(phaseField+".job", value.Job)
			p.text(phaseField+".step", value.Step)
		}

		for receipt, value := range op.Receipts {
			receiptField := fmt.Sprintf("%s.receipts[%d]", field, receipt)
			p.check(operation.ValidEffect(value.Effect) && value.Repository != "" && !value.RecordedAt.IsZero(), "%s requires a known effect, repository and recorded_at", receiptField)
			p.text(receiptField+".repository", value.Repository)
			p.link(receiptField+".url", value.URL)
		}
	}
}

func (d Dashboard) validateRecords(p *problems) {
	for index, finding := range d.Findings {
		p.text(fmt.Sprintf("findings[%d].summary", index), finding.Summary)
		p.link(fmt.Sprintf("findings[%d].source_url", index), finding.SourceURL)
	}

	for index, classification := range d.Classifications {
		p.text(fmt.Sprintf("classification_history[%d].summary", index), classification.Summary)

		for _, evidence := range classification.Evidence {
			p.text(fmt.Sprintf("classification_history[%d].evidence", index), evidence)
		}
	}

	for index, action := range d.PendingActions {
		field := fmt.Sprintf("pending_actions[%d]", index)
		p.check(validActionState(action.State), "%s.state %q is not recognised", field, action.State)
		p.check(action.State != ActionSubmitted || (action.RequestID != "" && !action.SubmittedAt.IsZero()), "%s is submitted without request_id and submitted_at", field)
		p.text(field+".kind", action.Kind)
		p.text(field+".title", action.Title)
		p.text(field+".summary", action.Summary)

		if action.Review != nil {
			p.text(field+".review.staging_branch", action.Review.StagingBranch)
			p.check(action.Review.ValidationDigest == "" || validationDigest.MatchString(action.Review.ValidationDigest), "%s.review.validation_digest is not a SHA-256 digest", field)
			p.link(field+".review.failure_url", action.Review.FailureURL)
		}

		action.Effect.validate(p, field+".effect", action.Repository)
	}

	for index, control := range d.AllowedControls {
		p.text(fmt.Sprintf("allowed_controls[%d].action", index), control.Action)
		p.text(fmt.Sprintf("allowed_controls[%d].reason", index), control.Reason)
	}

	for index, entry := range d.Quarantined {
		field := fmt.Sprintf("quarantined[%d]", index)
		p.check(identifierText(entry.EventID), "%s.event_id is required", field)
		p.check(entry.OperationID == "" || identifierText(entry.OperationID), "%s.operation_id is invalid", field)
		p.check(entry.ClaimedEventID == "" || (entry.ArtifactID > 0 && identifierText(entry.ClaimedEventID)),
			"%s.claimed_event_id must be an identifier attached to an artifact", field)
		p.check(!entry.RecordedAt.IsZero(), "%s.recorded_at is required", field)
		p.text(field+".reason", entry.Reason)

		if entry.Run != nil {
			p.text(field+".run.repository", entry.Run.Repository)
			p.text(field+".run.workflow", entry.Run.Workflow)
		}
	}

	for index, entry := range d.Audit {
		field := fmt.Sprintf("audit[%d]", index)
		p.check(actorHandle.MatchString(entry.Actor), "%s.actor %q must be a GitHub-style handle, not an email address", field, entry.Actor)
		p.text(field+".action", entry.Action)
		p.text(field+".reason", entry.Reason)
		p.link(field+".url", entry.URL)
	}
}

func identifierText(value string) bool {
	return len(value) <= 128 && operation.IsDiagnostic(value) && !strings.ContainsAny(value, " \n\t")
}

func validScanStatus(status ScanStatus) bool {
	switch status {
	case ScanRunning, ScanComplete, ScanIncomplete, ScanFailed:
		return true
	default:
		return false
	}
}

func validActionState(state ActionState) bool {
	switch state {
	case ActionPending, ActionSubmitted, ActionApproved, ActionRejected, ActionRevisionRequested, ActionAcknowledged, ActionInvalidated:
		return true
	default:
		return false
	}
}
