package operation

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"hegel.dev/go/hegel"
)

var (
	allKinds         = []Kind{KindScan, KindRepair, KindDecision, KindApply, KindSweep, KindMeasure}
	terminalStatuses = []Status{StatusSucceeded, StatusFailed, StatusSkipped, StatusCancelled, StatusUnknown}
	stepOutcomes     = []StepOutcome{StepSuccess, StepFailure, StepCancelled, StepSkipped}

	identifiers  = hegel.FromRegex(`[A-Za-z0-9][A-Za-z0-9._:-]{0,24}`, true)
	repositories = hegel.FromRegex(`[A-Za-z0-9_.-]{1,16}/[A-Za-z0-9_.-]{1,16}`, true)
	workflows    = hegel.FromRegex(`[a-z][a-z0-9-]{0,12}\.ya?ml`, true)
	digests      = hegel.FromRegex(`sha256:[0-9a-f]{64}`, true)
	// Evidence names and kinds must also survive redaction unchanged.
	evidenceNames = hegel.Filter(hegel.FromRegex(`[A-Za-z0-9][A-Za-z0-9._-]{0,40}`, true), IsDiagnostic)
	evidenceKinds = hegel.Filter(hegel.FromRegex(`[a-z][a-z0-9-]{0,15}`, true), IsDiagnostic)
)

// sortedOutcomes lists every outcome in a stable order, so generation is
// reproducible from Hegel's replay blobs.
func sortedOutcomes() []Outcome {
	outcomes := make([]Outcome, 0, len(outcomeRules))
	for outcome := range outcomeRules {
		outcomes = append(outcomes, outcome)
	}

	slices.Sort(outcomes)

	return outcomes
}

func outcomesWhere(keep func(Outcome, outcomeRule) bool) []Outcome {
	var outcomes []Outcome

	for _, outcome := range sortedOutcomes() {
		if keep(outcome, outcomeRules[outcome]) {
			outcomes = append(outcomes, outcome)
		}
	}

	return outcomes
}

func drawInstant(ht *hegel.T) time.Time {
	return time.Unix(hegel.Draw(ht, hegel.Integers[int64](1_700_000_000, 1_900_000_000)), 0).UTC()
}

func drawRun(ht *hegel.T) Run {
	return Run{
		Repository: hegel.Draw(ht, repositories),
		Workflow:   hegel.Draw(ht, workflows),
		ID:         hegel.Draw(ht, hegel.Integers[int64](1, 1<<53)),
		Attempt:    hegel.Draw(ht, hegel.Integers(1, 5)),
		JobID:      hegel.Draw(ht, hegel.Integers[int64](0, 1<<40)),
	}
}

func drawOptional(ht *hegel.T, generator hegel.Generator[string]) string {
	if hegel.Draw(ht, hegel.Booleans()) {
		return hegel.Draw(ht, generator)
	}

	return ""
}

func drawEvidence(ht *hegel.T, run Run) EvidenceRef {
	ref := EvidenceRef{
		Name:       hegel.Draw(ht, evidenceNames),
		Kind:       drawOptional(ht, evidenceKinds),
		Digest:     hegel.Draw(ht, digests),
		RunID:      run.ID,
		RunAttempt: run.Attempt,
		ArtifactID: hegel.Draw(ht, hegel.Integers[int64](0, 1<<40)),
		ExpiresAt:  drawInstant(ht),
		Redacted:   true,
	}

	if hegel.Draw(ht, hegel.Booleans()) {
		other := drawRun(ht)
		ref.RunID, ref.RunAttempt = other.ID, other.Attempt
	}

	return ref
}

// drawIteration returns a repair iteration consistent with outcome.
func drawIteration(ht *hegel.T, kind Kind, outcome Outcome) int {
	switch {
	case kind != KindRepair:
		return 0
	case outcome == OutcomeValidationExhausted:
		return MaxRepairIterations
	case outcomeRules[outcome].attempted:
		return hegel.Draw(ht, hegel.Integers(1, MaxRepairIterations))
	default:
		return hegel.Draw(ht, hegel.Integers(0, MaxRepairIterations))
	}
}

// drawEnvelope draws an arbitrary envelope that satisfies the contract.
// terminal forces a terminal status with a run, as workers report.
func drawEnvelope(ht *hegel.T, terminal bool) Envelope {
	kind := hegel.Draw(ht, hegel.SampledFrom(allKinds))
	envelope := Envelope{
		SchemaVersion: SchemaVersion,
		EventID:       hegel.Draw(ht, identifiers),
		OperationID:   hegel.Draw(ht, identifiers),
		Kind:          kind,
		Reason:        Diagnostic(hegel.Draw(ht, hegel.Text().MaxSize(120))),
		OccurredAt:    drawInstant(ht),
		Subject: Subject{
			Repository: drawOptional(ht, repositories),
			FindingID:  drawOptional(ht, identifiers),
			ProposalID: drawOptional(ht, identifiers),
			ActionID:   drawOptional(ht, identifiers),
		},
		RequestID: drawOptional(ht, identifiers),
		Actor:     hegel.Draw(ht, hegel.SampledFrom([]string{"", "jnsgruk", "github-actions[bot]", "snapforge-operator[bot]"})),
	}

	if kind == KindDecision && envelope.RequestID == "" {
		envelope.RequestID = hegel.Draw(ht, identifiers)
	}

	notSelf := hegel.Filter(identifiers, func(id string) bool { return id != envelope.OperationID })
	envelope.Lineage = Lineage{ParentOperationID: drawOptional(ht, notSelf), RetryOf: drawOptional(ht, notSelf)}

	if !terminal && hegel.Draw(ht, hegel.Booleans()) {
		envelope.Status = hegel.Draw(ht, hegel.SampledFrom([]Status{StatusPending, StatusRunning}))
		envelope.RepairIteration = drawIteration(ht, kind, "")
	} else {
		outcome := hegel.Draw(ht, hegel.SampledFrom(outcomesWhere(func(o Outcome, _ outcomeRule) bool { return o != OutcomeStaged && o.permits(kind) })))
		envelope.Status, envelope.Outcome = outcome.Status(), outcome
		envelope.OperatorRetryAllowed = outcome.Retryable() && hegel.Draw(ht, hegel.Booleans())
		envelope.RepairIteration = drawIteration(ht, kind, outcome)
	}

	if envelope.Status != StatusPending || hegel.Draw(ht, hegel.Booleans()) {
		run := drawRun(ht)
		envelope.Run = &run
	}

	if envelope.Run == nil || hegel.Draw(ht, hegel.Booleans()) {
		recorder := drawRun(ht)
		envelope.RecordedBy = &recorder
	}

	if kind == KindScan {
		if envelope.Run == nil {
			run := drawRun(ht)
			envelope.Run = &run
		}

		envelope.Run.Workflow = "monitor.yml"
		envelope.RecordedBy = nil
	}

	evidenceRun := drawRun(ht)
	if envelope.Run != nil {
		evidenceRun = *envelope.Run
	}

	for range hegel.Draw(ht, hegel.Integers(0, 3)) {
		envelope.Evidence = append(envelope.Evidence, drawEvidence(ht, evidenceRun))
	}

	if kind == KindScan && (envelope.Outcome == OutcomeCompleted || envelope.Outcome == OutcomeScanIncomplete || envelope.Outcome == OutcomeInventoryUnavailable) {
		scan := drawScanSummary(ht)
		scan.ID = ScanIDForRun(envelope.Run.ID)

		if envelope.Outcome == OutcomeScanIncomplete {
			const name = "snapcrafters/missing"

			scan.ExpectedRepositories = []string{name}
			scan.Batches = []ScanBatch{{
				ID: "missing-batch", ExpectedRepositories: []string{name},
				ReturnedRepositories: []string{}, CompleteRepositories: []string{},
			}}
		}

		envelope.Scan = &scan
	}

	if kind == KindScan && envelope.Status == StatusRunning && hegel.Draw(ht, hegel.Booleans()) {
		batch := drawBatchSummary(ht, envelope.Run.Attempt, false)
		batch.ScanID = ScanIDForRun(envelope.Run.ID)
		envelope.ScanBatch = &batch
	}

	if kind == KindMeasure && envelope.Outcome == OutcomeCompleted {
		measure := drawMeasure(ht)
		envelope.Measure = &measure
	}

	return envelope
}

func drawScanSummary(ht *hegel.T) Scan {
	return Scan{
		ID: hegel.Draw(ht, identifiers),
		Inventory: ScanInventory{
			Source:    "https://raw.githubusercontent.com/snapcrafters/tokenator/main/tokenator.yaml",
			Digest:    hegel.Draw(ht, digests),
			FetchedAt: drawInstant(ht),
		},
		ExpectedRepositories: []string{},
		Batches:              []ScanBatch{},
	}
}

func drawBatchSummary(ht *hegel.T, attempt int, incomplete bool) ScanBatchResult {
	const name = "snapcrafters/repository"

	result := RepositoryScan{Repository: name, Complete: !incomplete}
	if incomplete {
		result.Reason = "worker did not return this repository"
	} else {
		result.Observation = &observation.Observation{
			SchemaVersion: 3, CollectedAt: drawInstant(ht).Format(time.RFC3339),
			RepositorySource: "snapcrafters/tokenator:tokenator.yaml", Repositories: []string{name},
		}
	}

	return ScanBatchResult{
		ScanID: hegel.Draw(ht, identifiers), InventoryDigest: hegel.Draw(ht, digests),
		RunAttempt: attempt, BatchID: hegel.Draw(ht, identifiers), ExpectedRepositories: []string{name},
		Repositories: []RepositoryScan{result},
	}
}

func drawMeasure(ht *hegel.T) Measure {
	return Measure{
		HeadSHA:                   hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{40}`, true)),
		TreeBytes:                 hegel.Draw(ht, hegel.Integers[int64](0, math.MaxInt64)),
		DashboardBytes:            hegel.Draw(ht, hegel.Integers[int64](0, math.MaxInt64)),
		ReachableHistoryBytes:     hegel.Draw(ht, hegel.Integers[int64](0, math.MaxInt64)),
		WeeklyGrowthBytes:         hegel.Draw(ht, hegel.Integers[int64](0, math.MaxInt64)),
		FileCount:                 hegel.Draw(ht, hegel.Integers[int64](0, math.MaxInt64)),
		CommitCount:               hegel.Draw(ht, hegel.Integers[int64](0, math.MaxInt64)),
		SnapshotFetchMilliseconds: hegel.Draw(ht, hegel.Integers[int64](0, math.MaxInt64)),
	}
}

// expectedFor returns a dispatch binding that envelope satisfies.
func expectedFor(ht *hegel.T, envelope Envelope) Expected {
	dispatched := envelope.RepairIteration
	if outcomeRules[envelope.Outcome].attempted {
		dispatched = hegel.Draw(ht, hegel.Integers(0, envelope.RepairIteration-1))
	} else if dispatched > 0 {
		dispatched = hegel.Draw(ht, hegel.Integers(0, dispatched))
	}

	var recordedBy *Run

	if envelope.RecordedBy != nil {
		copied := *envelope.RecordedBy
		recordedBy = &copied
	}

	return Expected{
		OperationID:     envelope.OperationID,
		Kind:            envelope.Kind,
		Run:             *envelope.Run,
		RecordedBy:      recordedBy,
		RepairIteration: dispatched,
		Subject:         envelope.Subject,
		Lineage:         envelope.Lineage,
		RequestID:       envelope.RequestID,
		StepOutcome:     hegel.Draw(ht, hegel.SampledFrom(stepOutcomes)),
		OccurredAt:      drawInstant(ht),
	}
}

func mustEncode(ht *hegel.T, envelope Envelope) []byte {
	data, err := json.Marshal(envelope)
	if err != nil {
		ht.Fatalf("marshal envelope: %v", err)
	}

	return data
}

const (
	maxTokenShape  = 4
	maxSecretShape = 24
)

// drawSecret draws a credential embedded in its usual context. It returns
// the text and a distinctive part of the secret that must not survive.
func drawSecret(ht *hegel.T) (text, secret string) {
	return drawSecretShape(ht, maxSecretShape)
}

// drawToken draws a credential that is recognisable without context.
func drawToken(ht *hegel.T) string {
	token, _ := drawSecretShape(ht, maxTokenShape)

	return token
}

func drawSecretShape(ht *hegel.T, shapes int) (text, secret string) {
	return drawSecretShapeAt(ht, hegel.Draw(ht, hegel.Integers(0, shapes)))
}

func drawSecretShapeAt(ht *hegel.T, shape int) (text, secret string) {
	alnum := func(minimum, maximum int) string {
		return hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9]{`+strconv.Itoa(minimum)+`,`+strconv.Itoa(maximum)+`}`, true))
	}
	hex := func(n int) string { return hegel.Draw(ht, hegel.FromRegex(`[0-9a-f]{`+strconv.Itoa(n)+`}`, true)) }

	switch shape {
	case 0:
		secret = "ghp_" + alnum(36, 40)
	case 1:
		secret = "github_pat_" + alnum(22, 30) + "_" + alnum(30, 59)
	case 2:
		secret = "sk-or-v1-" + hex(64)
	case 3:
		part := func() string { return hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9_-]{8,40}`, true)) }
		secret = "eyJ" + part() + "." + part() + "." + part()
	case 4:
		secret = "AKIA" + hegel.Draw(ht, hegel.FromRegex(`[0-9A-Z]{16}`, true))
	case 5:
		value := hex(40)

		return "Authorization: token " + value, value
	case 6:
		value := alnum(16, 40)

		return `{"password": "` + value + `"}`, value
	case 7:
		value := alnum(16, 40)

		return "Authorization: Bearer " + value, value
	case 8:
		value := alnum(16, 40)

		return "https://x-access-token:" + value + "@github.com/o/r.git", value
	case 9:
		firstLine := alnum(8, 16)
		value := alnum(16, 40)

		return "-----BEGIN RSA PRIVATE KEY-----\n" + firstLine + "\n" + value + "\n-----END RSA PRIVATE KEY-----", value
	case 10:
		value := hex(40)

		return "token " + value, value
	case 11:
		value := alnum(16, 40)

		return "Bearer " + value, value
	case 12:
		value := alnum(16, 40)

		return "api_key=" + value, value
	case 13:
		value := alnum(16, 40)

		return `{"Authorization": "token ` + value + `"}`, value
	case 14:
		prefix := alnum(8, 16)
		value := alnum(16, 40)

		return `{"token": "` + prefix + `\"` + value + `"}`, value
	case 15:
		value := hegel.Draw(ht, hegel.FromRegex(`[A-Za-z0-9+/]{16,40}={0,2}`, true))

		return "SNAPCRAFT_STORE_CREDENTIALS=" + value, value
	case 16:
		prefix := alnum(4, 12)
		value := alnum(16, 40)

		return prefix + "_cReDeNtIaLs=" + value, value
	case 17:
		prefix := alnum(4, 12)
		value := alnum(16, 40)

		return prefix + "_kEy=" + value, value
	case 18:
		prefix := alnum(4, 12)
		value := alnum(16, 40)

		return prefix + "_sEcReT=" + value, value
	case 19:
		prefix := alnum(4, 12)
		value := alnum(16, 40)

		return prefix + "_tOkEn=" + value, value
	case 20:
		value := alnum(16, 40)

		return `export SNAPCRAFT_STORE_CREDENTIALS="` + value + `"`, value
	case 21:
		value := alnum(16, 40)

		return "OPENROUTER_KEY='" + value + "'", value
	case 22:
		value := alnum(16, 40)

		return "SNAPCRAFT_STORE_CREDENTIALS: " + value, value
	case 23:
		value := alnum(16, 40)

		return `{"SNAPCRAFT_STORE_CREDENTIALS": "` + value + `"}`, value
	default:
		prefix := alnum(4, 12)
		value := alnum(16, 40)

		return prefix + `_tOkEn: "` + value + `"`, value
	}

	return secret, secret
}

// splitters are characters an attacker might insert to break a credential
// pattern; Diagnostic deletes them before redaction.
var splitters = []string{
	"\u200b", "\u00ad", "\u2060", "\ufeff", "\u200d",
	"\u034f", "\ufe0f", "\u3164", "\u115f", "\u180b", "\U000e0100",
	"\x00", "\x01", "\x07", "\x0b", "\x0c", "\r", "\x7f", "\u0085", "\u009f",
}

func split(ht *hegel.T, value string) string {
	runes := []rune(value)

	for range hegel.Draw(ht, hegel.Integers(0, 3)) {
		at := hegel.Draw(ht, hegel.Integers(0, len(runes)))
		splitter := []rune(hegel.Draw(ht, hegel.SampledFrom(splitters)))
		runes = append(runes[:at], append(splitter, runes[at:]...)...)
	}

	return string(runes)
}

// testEnvelope is a fixed valid repair result used by regression examples.
func testEnvelope(t *testing.T) Envelope {
	t.Helper()

	run := Run{Repository: "clwsgruk/snapforge", Workflow: "repair.yml", ID: 9001, Attempt: 1}

	return Envelope{
		SchemaVersion: SchemaVersion, EventID: "evt-repair-7-3", OperationID: "op-repair-7", Kind: KindRepair,
		Run: &run, RepairIteration: MaxRepairIterations, Status: StatusSucceeded, Outcome: OutcomeValidated,
		OccurredAt: time.Date(2026, 11, 30, 10, 17, 0, 0, time.UTC),
		Evidence: []EvidenceRef{{
			Name: "repair-op-repair-7-attempt-3-patch", Kind: "patch", Digest: "sha256:" + strings.Repeat("a", 64),
			RunID: 9001, RunAttempt: 1, ExpiresAt: time.Date(2027, 1, 29, 0, 0, 0, 0, time.UTC), Redacted: true,
		}},
	}
}
