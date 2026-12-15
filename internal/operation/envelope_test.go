package operation

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"hegel.dev/go/hegel"
)

func TestValidEnvelopesRoundTrip(t *testing.T) {
	t.Parallel()
	hegel.Test(t, func(ht *hegel.T) {
		assertEnvelopeRoundTrip(ht, drawEnvelope(ht, false))
	})
}

// Classification and staging carry sections that cannot occur on every
// normalized worker result, so generate them apart from drawEnvelope.
func TestPublishedResultEnvelopesRoundTrip(t *testing.T) {
	hegel.Test(t, func(ht *hegel.T) {
		classification := drawClassificationEnvelope(ht)
		assertEnvelopeRoundTrip(ht, classification)

		source, run := classification.Classification.Source, classification.Run
		stage := testRepairEnvelope(testRepairCandidate(), source.EvidenceDigest)
		stage.Subject, stage.Run, stage.Outcome, stage.Evidence = classification.Subject, run, OutcomeStaged, nil
		proposal := &StagedProposal{
			BaseSHA: source.HeadSHA, TreeSHA: strings.Repeat("b", 40), PatchDigest: hegel.Draw(ht, digests),
			StagingRepository: "clwsgruk/example", StagingBranch: "maintenance/example-0123456789abcdef",
			StagingCommitSHA: strings.Repeat("c", 40), PRTitle: "fix: repair build",
		}
		proposal.CompareURL = "https://github.com/" + proposal.StagingRepository + "/compare/" + proposal.BaseSHA + "..." + proposal.StagingCommitSHA
		stage.Staging = &RepairStaging{
			ValidationEventID: "evt-validation", ValidationAttempt: hegel.Draw(ht, hegel.Integers(1, run.Attempt)),
			CandidateDigest: source.EvidenceDigest, Proposal: proposal,
		}

		assertEnvelopeRoundTrip(ht, stage)
	})
}

func drawClassificationEnvelope(ht *hegel.T) Envelope {
	source := ClassificationSource{
		FindingID: "finding-test", ObservationRef: "scan:42", ObservedAt: drawInstant(ht),
		PolicyRevision: ClassificationPolicyRevision, AssessmentID: "classification-test",
		RunID: hegel.Draw(ht, hegel.Integers[int64](1, 1<<53)), RunAttempt: 1,
		WorkflowPath: ".github/workflows/ci.yml", HeadSHA: strings.Repeat("a", 40), EvidenceDigest: hegel.Draw(ht, digests),
	}
	run := drawRun(ht)
	run.Workflow = MonitorWorkflow

	subject := Subject{Repository: "snapcrafters/example", FindingID: source.FindingID}

	return Envelope{
		SchemaVersion: SchemaVersion, EventID: "evt-classify", OperationID: source.ClassificationID(subject.Repository),
		Kind: KindClassify, Run: &run, Subject: subject, OccurredAt: source.ObservedAt, Status: StatusSucceeded, Outcome: OutcomeCompleted,
		Reason: ClassificationReason(OutcomeCompleted), Classification: &ClassificationResult{Source: source, Disposition: observation.Unknown},
	}
}

func TestEnvelopeEncodingLimit(t *testing.T) {
	e := testEnvelope(t)
	e.Subject.Repository = "o/"

	base, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	// A synthetic long repository name varies encoded size independently
	// of the bounded diagnostic and evidence fields.
	for _, size := range []int{MaxEnvelopeBytes - 1, MaxEnvelopeBytes, MaxEnvelopeBytes + 1} {
		e.Subject.Repository = "o/" + strings.Repeat("a", size-len(base)-1)

		data, err := Encode(e)
		if size > MaxEnvelopeBytes {
			if !errors.Is(err, ErrInvalid) || data != nil {
				t.Fatalf("oversized envelope encoded %d bytes, error %v", len(data), err)
			}

			continue
		}

		if err != nil || len(data) != size || data[size-1] != '\n' {
			t.Fatalf("envelope size = %d, want %d with final newline, error %v", len(data), size, err)
		}

		if decoded, err := Decode(data); err != nil || decoded.Subject != e.Subject {
			t.Fatalf("envelope at %d bytes did not round-trip: %v", size, err)
		}
	}
}

type violation struct {
	name   string
	mutate func(*hegel.T, *Envelope)
}

// violations each break one contract rule, with drawn replacement values.
var violations = []violation{
	{name: "schema version", mutate: func(ht *hegel.T, e *Envelope) {
		e.SchemaVersion = hegel.Draw(ht, hegel.Filter(hegel.Text().MaxSize(40), func(v string) bool { return v != SchemaVersion }))
	}},
	{name: "event identifier", mutate: func(ht *hegel.T, e *Envelope) {
		e.EventID = hegel.Draw(ht, hegel.Filter(hegel.Text().MaxSize(40), func(v string) bool { return !identifier.MatchString(v) }))
	}},
	{name: "operation identifier", mutate: func(ht *hegel.T, e *Envelope) {
		e.OperationID = hegel.Draw(ht, hegel.Filter(hegel.Text().MaxSize(40), func(v string) bool { return !identifier.MatchString(v) }))
	}},
	{name: "kind", mutate: func(ht *hegel.T, e *Envelope) {
		e.Kind = Kind(hegel.Draw(ht, hegel.Filter(hegel.Text().MaxSize(20), func(v string) bool { return !Kind(v).valid() })))
	}},
	{name: "status contradicts outcome", mutate: func(ht *hegel.T, e *Envelope) {
		ht.Assume(e.Status.Terminal())
		e.Status = hegel.Draw(ht, hegel.Filter(hegel.SampledFrom(terminalStatuses), func(s Status) bool { return s != e.Outcome.Status() }))
	}},
	{name: "outcome for another kind", mutate: func(ht *hegel.T, e *Envelope) {
		others := outcomesWhere(func(o Outcome, _ outcomeRule) bool { return !o.permits(e.Kind) })
		ht.Assume(len(others) > 0)
		e.Outcome = hegel.Draw(ht, hegel.SampledFrom(others))
		e.Status, e.OperatorRetryAllowed = e.Outcome.Status(), false
	}},
	{name: "retry of a final outcome", mutate: func(ht *hegel.T, e *Envelope) {
		final := outcomesWhere(func(o Outcome, rule outcomeRule) bool { return !rule.retryable && o.permits(e.Kind) })
		ht.Assume(len(final) > 0)
		e.Outcome = hegel.Draw(ht, hegel.SampledFrom(final))
		e.Status, e.OperatorRetryAllowed = e.Outcome.Status(), true
	}},
	{name: "unredacted reason", mutate: func(ht *hegel.T, e *Envelope) {
		text, _ := drawSecret(ht)
		e.Reason = hegel.Draw(ht, hegel.Text().MaxSize(20)) + " " + text
	}},
	{name: "invalid actor", mutate: func(_ *hegel.T, e *Envelope) {
		e.Actor = "actor@example.com"
	}},
	{name: "repair iteration out of range", mutate: func(ht *hegel.T, e *Envelope) {
		if e.Kind == KindRepair {
			e.RepairIteration = hegel.Draw(ht, hegel.OneOf(hegel.Integers(-5, -1), hegel.Integers(MaxRepairIterations+1, 100)))
		} else {
			e.RepairIteration = hegel.Draw(ht, hegel.Integers(1, 100))
		}
	}},
	{name: "self retry", mutate: func(_ *hegel.T, e *Envelope) { e.Lineage.RetryOf = e.OperationID }},
	{name: "missing run", mutate: func(_ *hegel.T, e *Envelope) {
		if e.Status == StatusPending {
			e.RecordedBy = nil
		}

		e.Run = nil
	}},
	{name: "decision without request", mutate: func(ht *hegel.T, e *Envelope) {
		e.Kind, e.RequestID, e.RepairIteration = KindDecision, "", 0
		e.Outcome = hegel.Draw(ht, hegel.SampledFrom([]Outcome{OutcomeApproved, OutcomeRejected, OutcomeWorkerError}))
		e.Status, e.OperatorRetryAllowed = e.Outcome.Status(), false
	}},
	{name: "invalid evidence", mutate: func(ht *hegel.T, e *Envelope) {
		ref := drawEvidence(ht, drawRun(ht))
		breakEvidence(ht, &ref)
		e.Evidence = append(e.Evidence, ref)
	}},
}

// breakEvidence violates one evidence rule, including a credential embedded
// in the name or kind.
func breakEvidence(ht *hegel.T, ref *EvidenceRef) {
	switch hegel.Draw(ht, hegel.Integers(0, 6)) {
	case 0:
		ref.Name = hegel.Draw(ht, hegel.FromRegex(`[a-z]{1,8}-`, true)) + drawToken(ht)
	case 1:
		ref.Kind = drawToken(ht)
	case 2:
		ref.Digest = hegel.Draw(ht, hegel.Filter(hegel.Text().MaxSize(80), func(v string) bool { return !digest.MatchString(v) }))
	case 3:
		ref.RunID = hegel.Draw(ht, hegel.Integers[int64](-10, 0))
	case 4:
		ref.ExpiresAt = time.Time{}
	case 5:
		ref.Redacted = false
	default:
		ref.Name = hegel.Draw(ht, hegel.Filter(hegel.Text().MaxSize(40), func(v string) bool { return !artifactName.MatchString(v) }))
	}
}

// TestContractViolationsAreRejected checks that breaking any single rule of a
// valid envelope makes Decode report ErrInvalid.
func TestContractViolationsAreRejected(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		envelope := drawEnvelope(ht, false)
		broken := hegel.Draw(ht, hegel.SampledFrom(violations))
		ht.Note("violation: " + broken.name)
		broken.mutate(ht, &envelope)

		if _, err := Decode(mustEncode(ht, envelope)); !errors.Is(err, ErrInvalid) {
			ht.Fatalf("Decode() error = %v after %s, want ErrInvalid", err, broken.name)
		}
	})
}

var envelopeFields = []string{
	"schema_version", "event_id", "operation_id", "kind", "run", "recorded_by", "repair_iteration", "status",
	"outcome", "reason", "occurred_at", "subject", "evidence", "operator_retry_allowed", "lineage", "request_id",
	"actor", "scan_result", "measure", "classification", "intent", "public_evidence", "repair_attempts", "receipt", "staging", "recovery_phase",
}

// TestDecodeRejectsMalformedInput checks that truncated encodings, unknown
// fields, trailing data and arbitrary bytes never decode to an invalid
// envelope.
func TestDecodeRejectsMalformedInput(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		valid := mustEncode(ht, drawEnvelope(ht, false))

		var data []byte

		switch hegel.Draw(ht, hegel.Integers(0, 3)) {
		case 0:
			data = valid[:hegel.Draw(ht, hegel.Integers(0, len(valid)-1))]
		case 1:
			field := hegel.Draw(ht, hegel.Filter(hegel.FromRegex(`[a-z_]{1,16}`, true), func(v string) bool { return !slices.Contains(envelopeFields, v) }))

			value, err := json.Marshal(hegel.Draw(ht, hegel.Text().MaxSize(20)))
			if err != nil {
				ht.Fatalf("marshal value: %v", err)
			}

			data = append([]byte(`{"`+field+`":`+string(value)+`,`), valid[1:]...)
		case 2:
			data = append(append([]byte{}, valid...), []byte(" "+hegel.Draw(ht, hegel.SampledFrom([]string{"{}", "null", "1", `"x"`})))...)
		default:
			data = hegel.Draw(ht, hegel.Binary(0, 512))

			decoded, err := Decode(data)
			if err == nil && decoded.Validate() != nil {
				ht.Fatalf("Decode(%q) returned an invalid envelope", data)
			}

			return
		}

		if _, err := Decode(data); err == nil {
			ht.Fatalf("Decode(%s) accepted malformed input", data)
		}
	})
}

// TestDecodeRejectsOversizedEnvelope uses valid JSON followed by whitespace,
// so the size limit is the only rule that can reject the input.
func TestDecodeRejectsOversizedEnvelope(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		data := mustEncode(ht, drawEnvelope(ht, false))
		data = append(data, bytes.Repeat([]byte(" "), MaxEnvelopeBytes+1-len(data))...)

		if _, err := Decode(data); !errors.Is(err, errTooLarge) {
			ht.Fatalf("Decode() error = %v for %d bytes, want errTooLarge", err, len(data))
		}
	})
}

func TestStagingRequiresValidatedRepairAndMatchingEvidence(t *testing.T) {
	e := testEnvelope(t)
	if !e.EligibleForStaging() {
		t.Fatal("validated repair was ineligible")
	}

	for _, tc := range []struct {
		name   string
		mutate func(*Envelope)
	}{
		{"outcome", func(e *Envelope) { e.Status, e.Outcome = StatusFailed, OutcomeWorkerError }},
		{"no evidence", func(e *Envelope) { e.Evidence = nil }},
		{"other run", func(e *Envelope) { e.Evidence[1].RunID++ }},
		{"other attempt", func(e *Envelope) { e.Evidence[1].RunAttempt++ }},
	} {
		changed := e
		changed.Evidence = []EvidenceRef{e.Evidence[0], e.Evidence[0]}
		tc.mutate(&changed)

		if err := changed.Validate(); err != nil || changed.EligibleForStaging() {
			t.Errorf("%s: want valid, ineligible repair, validation error %v", tc.name, err)
		}
	}
}

// TestInvalidCandidatesAreNeverEligibleForStaging checks the validity guard
// independently of the other staging conditions. Every broken candidate would
// otherwise look like a validated repair with same-run evidence.
func TestInvalidCandidatesAreNeverEligibleForStaging(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		candidate := testRepairEnvelope(testRepairCandidate(), hegel.Draw(ht, digests))
		run := *candidate.Run

		for range hegel.Draw(ht, hegel.Integers(1, 3)) {
			ref := drawEvidence(ht, run)
			ref.RunID, ref.RunAttempt = run.ID, run.Attempt
			candidate.Evidence = append(candidate.Evidence, ref)
		}

		if err := candidate.Validate(); err != nil {
			ht.Fatalf("generated staging candidate is invalid: %v", err)
		}

		invalidations := []struct {
			name   string
			mutate func(*hegel.T, *Envelope)
		}{
			{name: "schema version", mutate: func(_ *hegel.T, e *Envelope) { e.SchemaVersion = "" }},
			{name: "event identifier", mutate: func(_ *hegel.T, e *Envelope) { e.EventID = "" }},
			{name: "unredacted reason", mutate: func(ht *hegel.T, e *Envelope) {
				text, _ := drawSecret(ht)
				e.Reason = text
			}},
			{name: "evidence credential", mutate: func(ht *hegel.T, e *Envelope) {
				e.Evidence[0].Name = "log-" + drawToken(ht)
			}},
			{name: "unredacted evidence", mutate: func(_ *hegel.T, e *Envelope) { e.Evidence[0].Redacted = false }},
		}

		for _, invalidation := range invalidations {
			broken := candidate
			broken.Evidence = slices.Clone(candidate.Evidence)
			invalidation.mutate(ht, &broken)

			if broken.Validate() == nil {
				ht.Fatalf("%s did not invalidate the staging candidate", invalidation.name)
			}

			if broken.EligibleForStaging() {
				ht.Fatalf("%s produced an invalid candidate eligible for staging", invalidation.name)
			}
		}
	})
}

// TestEvidenceRefValidate checks that generated references are valid and that
// breaking any rule, including embedding a credential, is rejected.
func TestEvidenceRefValidate(t *testing.T) {
	t.Parallel()

	hegel.Test(t, func(ht *hegel.T) {
		ref := drawEvidence(ht, drawRun(ht))
		if err := ref.Validate(); err != nil {
			ht.Fatalf("Validate(%+v): %v", ref, err)
		}

		breakEvidence(ht, &ref)

		if err := ref.Validate(); !errors.Is(err, ErrInvalid) {
			ht.Fatalf("Validate(%+v) = %v, want ErrInvalid", ref, err)
		}
	})
}

// Evidence identifiers can be syntactically valid and still expose credentials.
func TestRegressionR1EvidenceCredentials(t *testing.T) {
	t.Parallel()

	name := testEnvelope(t)
	name.Evidence[0].Name = "log-ghp_abcdefghijklmnopqrstuvwxyz0123456789"

	kind := testEnvelope(t)
	kind.Evidence[0].Kind = "sk-or-v1-0123456789abcdef0123"

	for _, envelope := range []Envelope{name, kind} {
		if err := envelope.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("Validate() = %v, want ErrInvalid for evidence %+v", err, envelope.Evidence[0])
		}
	}
}

func TestEnvelopeRejectsRetiredProducerFormats(t *testing.T) {
	t.Parallel()

	payload, err := Encode(testEnvelope(t))
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name string
		data []byte
	}{
		{"v1 schema", bytes.Replace(payload, []byte(SchemaVersion), []byte("snapforge-operation-envelope-v1"), 1)},
		{"scan batch", bytes.Replace(payload, []byte("{"), []byte(`{"scan_batch":{},`), 1)},
		{"reconcile coverage", bytes.Replace(payload, []byte("{"), []byte(`{"scan":{},`), 1)},
	} {
		if _, err := Decode(test.data); err == nil {
			t.Errorf("accepted retired %s", test.name)
		}
	}
}
