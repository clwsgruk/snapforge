package ledger

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

const maxReportFindings = 100

// MonitorReport is a readout of one run's archived scan, claims and outcomes.
// Rerunning only publication can refer to the earlier producing scan attempt.
type MonitorReport struct {
	Run          operation.Run
	DataSHA      string
	Scan         *operation.Envelope
	ScanAccepted bool
	Plan         *MonitorPlan
	Findings     []MonitorFinding
	FindingCount int
	Operations   []databranch.Operation
	Proposals    []databranch.PendingAction
	Receipts     map[string][]MonitorPhaseReceipt
	jobLinks     map[int]map[string]int64
}

// MonitorPhaseReceipt names a phase outcome at its exact durable record path.
type MonitorPhaseReceipt struct {
	Receipt ResultReceipt
	Path    string
}

// MonitorFinding combines an observed finding with the deterministic
// classifications published with its exact repository observation.
type MonitorFinding struct {
	Finding         observation.Finding
	Classifications []observation.Classification
	Operations      []databranch.Operation
}

// ReadMonitorReport reads immutable scan and plan records at a verified data
// head. Read must return nil bytes for an absent path and pin all reads to sha.
func ReadMonitorReport(run operation.Run, scanAttempt int, sha string, dashboard databranch.Dashboard, read func(string) ([]byte, error)) (MonitorReport, error) {
	if !validCommitSHA(sha) || run.Workflow != operation.MonitorWorkflow || !operation.ValidRepository(run.Repository) ||
		run.ID <= 0 || run.Attempt <= 0 || scanAttempt < 0 || scanAttempt > run.Attempt {
		return MonitorReport{}, fmt.Errorf("%w: invalid monitor report coordinates", ErrBindingConflict)
	}

	report := MonitorReport{Run: run, DataSHA: sha}
	if scanAttempt > 0 {
		if err := report.readScan(scanAttempt, read); err != nil {
			return report, err
		}
	}

	planPath := fmt.Sprintf("publication/monitor/%d.json", run.ID)

	payload, err := read(planPath)
	if err != nil {
		return report, err
	}

	if payload != nil {
		plan, err := report.readPlan(payload)
		if err != nil {
			return report, err
		}

		report.Plan = &plan
	}

	report.attachOperations(dashboard)

	return report, report.readPhaseReceipts(read)
}

func (r *MonitorReport) readScan(attempt int, read func(string) ([]byte, error)) error {
	scanID := operation.ScanIDForRun(r.Run.ID)
	want := ResultHandoff{Phase: PhaseScan, OperationID: "op-" + scanID, RunID: r.Run.ID, RunAttempt: attempt}

	receipt, err := readMonitorReceipt(want, read)
	if err != nil || receipt == nil {
		return err
	}

	prefix := fmt.Sprintf("%s/attempt-%d/", directScanPath(scanID), attempt)

	data, err := read(prefix + "envelope.json")
	if err != nil {
		return err
	}

	event, err := operation.Decode(data)
	if err != nil {
		return fmt.Errorf("read archived scan envelope: %w", err)
	}

	if event.Run == nil || !sameWorkflowRun(*event.Run, r.Run) || event.Run.Attempt != attempt || event.ScanResult == nil ||
		event.OperationID != want.OperationID || event.EventID != receipt.EventID || event.Outcome != receipt.Outcome {
		return fmt.Errorf("%w: archived scan envelope does not match its receipt", ErrBindingConflict)
	}

	r.Scan, r.ScanAccepted = &event, receipt.Accepted

	return r.readFindings(prefix, *event.ScanResult, read)
}

func (r *MonitorReport) readFindings(prefix string, scan operation.ScanResult, read func(string) ([]byte, error)) error {
	for _, ref := range scan.Repositories {
		if !ref.Complete {
			continue
		}

		member, err := read(prefix + ref.Path())
		if err != nil {
			return err
		}

		result, err := operation.DecodeScanRepository(member, ref)
		if err != nil {
			return fmt.Errorf("read committed report member for %s: %w", ref.Repository, err)
		}

		r.FindingCount += len(result.Findings)
		r.addFindings(result)
	}

	return nil
}

func (r *MonitorReport) addFindings(result operation.RepositoryScan) {
	if len(r.Findings) >= maxReportFindings {
		return
	}

	classifications := make(map[string][]observation.Classification)
	for _, item := range result.Classifications {
		classifications[item.FindingID] = append(classifications[item.FindingID], item)
	}

	for _, finding := range result.Findings[:min(len(result.Findings), maxReportFindings-len(r.Findings))] {
		r.Findings = append(r.Findings, MonitorFinding{Finding: finding, Classifications: classifications[finding.ID]})
	}
}

func (r *MonitorReport) readPlan(payload []byte) (MonitorPlan, error) {
	var plan MonitorPlan
	if err := decodeRecord(payload, &plan); err != nil {
		return MonitorPlan{}, err
	}

	if plan.SchemaVersion != RecordSchemaVersion || plan.Owner.Validate() != nil || !plan.Owner.Owns(r.Run) ||
		len(plan.Repairs.Include) > maxRepairs || len(plan.Effects.Include) > maxEffects {
		return MonitorPlan{}, fmt.Errorf("%w: invalid archived monitor plan", ErrBindingConflict)
	}

	return plan, nil
}

func (r *MonitorReport) attachOperations(dashboard databranch.Dashboard) {
	byFinding := make(map[string][]databranch.Operation)
	owned := make(map[string]bool)

	for _, item := range dashboard.Operations {
		if item.Owner == nil {
			continue
		}

		if item.Owner.Owns(r.Run) {
			r.Operations = append(r.Operations, item)
			owned[item.ID] = true
		}

		if !item.Status.Terminal() || owned[item.ID] {
			byFinding[item.Subject.Repository+"\x00"+item.Subject.FindingID] = append(byFinding[item.Subject.Repository+"\x00"+item.Subject.FindingID], item)
		}
	}

	for i, item := range r.Findings {
		list := byFinding[item.Finding.Repository+"\x00"+item.Finding.ID]
		r.Findings[i].Operations = list
	}

	for _, item := range dashboard.PendingActions {
		if owned[item.OperationID] && item.Review != nil {
			r.Proposals = append(r.Proposals, item)
		}
	}

	slices.SortFunc(r.Operations, func(a, b databranch.Operation) int {
		return strings.Compare(a.Subject.Repository+"\x00"+a.ID, b.Subject.Repository+"\x00"+b.ID)
	})
}

func (r *MonitorReport) readPhaseReceipts(read func(string) ([]byte, error)) error {
	r.Receipts = make(map[string][]MonitorPhaseReceipt)
	for _, item := range r.Operations {
		for _, want := range r.phaseHandoffs(item) {
			receipt, err := readMonitorReceipt(want, read)
			if err != nil {
				return err
			}

			if receipt != nil {
				r.Receipts[item.ID] = append(r.Receipts[item.ID], MonitorPhaseReceipt{Receipt: *receipt, Path: want.receiptPath()})
			}
		}
	}

	return nil
}

func readMonitorReceipt(want ResultHandoff, read func(string) ([]byte, error)) (*ResultReceipt, error) {
	data, err := read(want.receiptPath())
	if err != nil || data == nil {
		return nil, err
	}

	var receipt ResultReceipt
	if err := decodeRecord(data, &receipt); err != nil {
		return nil, err
	}

	bound := receipt.Handoff
	if receipt.SchemaVersion != RecordSchemaVersion || bound.validate() != nil || bound.Phase != want.Phase ||
		bound.OperationID != want.OperationID || bound.RunID != want.RunID || bound.RunAttempt != want.RunAttempt {
		return nil, fmt.Errorf("%w: invalid archived receipt for %s", ErrBindingConflict, want.OperationID)
	}

	return &receipt, nil
}

func (r *MonitorReport) phaseHandoffs(item databranch.Operation) []ResultHandoff {
	base := map[operation.Kind]ResultPhase{operation.KindClassify: PhaseClassify, operation.KindRepair: PhaseRepair, operation.KindApply: PhaseEffect}[item.Kind]

	var primary, staging int

	for _, phase := range item.Phases {
		if !item.Owner.Owns(phase.Run) || phase.Status == databranch.PhaseQueued || phase.Status == databranch.PhaseInProgress {
			continue
		}

		if phase.Step == "staging" {
			staging = max(staging, phase.Run.Attempt)
		} else {
			primary = max(primary, phase.Run.Attempt)
		}
	}

	var result []ResultHandoff
	if primary > 0 && base != "" {
		result = append(result, ResultHandoff{RunID: r.Run.ID, RunAttempt: primary, Phase: base, OperationID: item.ID})
	}

	if staging > 0 && item.Kind == operation.KindRepair {
		result = append(result, ResultHandoff{RunID: r.Run.ID, RunAttempt: staging, Phase: PhaseStage, OperationID: item.ID})
	}

	return result
}

// ReadJobLinks fills links from exact attempt job metadata. Signed operation
// outcomes remain available when Actions job metadata is missing or ambiguous.
func (r *MonitorReport) ReadJobLinks(ctx context.Context, github claimReader) int {
	attempts := map[int]bool{r.Run.Attempt: true}
	if r.Scan != nil {
		attempts[r.Scan.Run.Attempt] = true
	}

	for _, item := range r.Operations {
		attempts[item.Owner.Run.Attempt] = true
		for _, phase := range item.Phases {
			if item.Owner.Owns(phase.Run) && phase.Run.Attempt <= r.Run.Attempt {
				attempts[phase.Run.Attempt] = true
			}
		}
	}

	const maxJobLinkAttempts = 8

	keys := slices.SortedFunc(maps.Keys(attempts), func(a, b int) int { return cmp.Compare(b, a) })
	issues := max(0, len(keys)-maxJobLinkAttempts)
	r.jobLinks = make(map[int]map[string]int64)

	endpoint := fmt.Sprintf("repos/%s/actions/runs/%d", r.Run.Repository, r.Run.ID)
	for _, attempt := range keys[:min(len(keys), maxJobLinkAttempts)] {
		jobs, err := ownedJobs(ctx, github, endpoint, actionsRunResponse{ID: r.Run.ID, RunAttempt: attempt})
		if err != nil {
			issues++

			continue
		}

		r.jobLinks[attempt] = uniqueJobIDs(jobs)
	}

	return issues
}

func uniqueJobIDs(jobs []actionsJob) map[string]int64 {
	links := make(map[string]int64, len(jobs))
	for _, job := range jobs {
		parts := strings.Split(job.Name, " / ")

		label := strings.ToLower(parts[len(parts)-1])
		if _, duplicate := links[label]; duplicate {
			links[label] = 0

			continue
		}

		links[label] = job.ID
	}

	return links
}

// LinkedJob returns the same run with an exact job ID when the known label
// occurs once in an inspected attempt.
func (r MonitorReport) LinkedJob(run operation.Run, label string) operation.Run {
	if run.JobID == 0 && sameWorkflowRun(run, r.Run) {
		run.JobID = r.jobLinks[run.Attempt][strings.ToLower(label)]
	}

	return run
}
