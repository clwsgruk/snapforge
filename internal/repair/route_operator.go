package repair

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

// OperatorRoute binds one terminal operator decision to its reserved repair.
type OperatorRoute struct {
	Decision       snapshot.Operation
	OperationID    string
	UsedIterations int
	Guidance       string
}

// RouteOutcome reports what the dispatcher observed for the reserved repair.
type RouteOutcome string

const (
	// RouteDispatched means GitHub accepted a new repair dispatch.
	RouteDispatched RouteOutcome = "dispatched"
	// RouteAlreadyDispatched means a matching controller run is visible.
	RouteAlreadyDispatched RouteOutcome = "already-dispatched"
	// RouteNotPending means the reservation already progressed.
	RouteNotPending RouteOutcome = "no-longer-pending"
)

var errRepairRunHistory = errors.New("existing repair run history is incomplete or malformed")

// RouteOperatorRepair dispatches the exact pending child of an accepted operator
// decision supplied from a verified published snapshot.
func RouteOperatorRepair(ctx context.Context, client Dispatcher, controller string, dashboard snapshot.Dashboard, route OperatorRoute) (RouteOutcome, error) {
	binding, err := route.binding()
	if err != nil {
		return "", err
	}

	reservation, err := operatorReservation(dashboard, binding)
	if err != nil {
		return "", err
	}

	if reservation.Status != operation.StatusPending || len(reservation.Phases) != 0 {
		return RouteNotPending, nil
	}

	if !binding.Pending(dashboard) || reservation.Budget.MaxIterations != operation.MaxRepairIterations || reservation.CreatedAt.IsZero() {
		return "", ErrInvalidReservation
	}

	title, err := operation.RepairRunName(operation.RunNameBinding{
		OperationID: binding.OperationID, Subject: binding.Subject, Lineage: binding.Lineage,
		RequestID: binding.RequestID, RepairIteration: binding.RepairIteration,
	})
	if err != nil {
		return "", fmt.Errorf("format operator repair run name: %w", err)
	}

	exists, err := operatorRunExists(ctx, client, controller, title, reservation.CreatedAt)
	if err != nil {
		return "", err
	}

	if exists {
		return RouteAlreadyDispatched, nil
	}

	evidence, err := binding.Evidence(dashboard)
	if err != nil {
		return "", err
	}

	inputs, err := operatorRepairInputs(binding, evidence, route.Guidance)
	if err != nil {
		return "", err
	}

	if err := client.DispatchWorkflow(ctx, controller, repairWorkflow, repairRef, inputs); err != nil {
		return "", fmt.Errorf("dispatch reserved operator repair: %w", err)
	}

	return RouteDispatched, nil
}

func (r OperatorRoute) binding() (AdmissionBinding, error) {
	decision := r.Decision
	if decision.Kind != operation.KindDecision || decision.Intent == nil || !decision.Status.Terminal() ||
		!decision.Intent.Authorizes(decision.Outcome) || r.UsedIterations < 0 ||
		r.UsedIterations >= operation.MaxRepairIterations || !operatorLineage(decision) {
		return AdmissionBinding{}, ErrInvalidReservation
	}

	id, err := operation.RepairIDForRequest(decision.Intent.Action, decision.RequestID)
	if err != nil || id != r.OperationID {
		return AdmissionBinding{}, ErrInvalidReservation
	}

	binding := AdmissionBinding{
		OperationID: id, RequestID: decision.RequestID, Lineage: decision.Lineage, RepairIteration: r.UsedIterations,
		Subject: operation.Subject{Repository: decision.Subject.Repository, FindingID: decision.Subject.FindingID},
	}
	if err := binding.ValidateGuidance(decision, r.Guidance); err != nil {
		return AdmissionBinding{}, err
	}

	return binding, nil
}

func operatorLineage(decision snapshot.Operation) bool {
	switch decision.Outcome {
	case operation.OutcomeRevisionRequested:
		return operation.ValidIdentifier(decision.Lineage.ParentOperationID) && decision.Lineage.RetryOf == ""
	case operation.OutcomeRetryRequested:
		return decision.Lineage.ParentOperationID == "" && decision.Lineage.RetryOf == decision.Intent.SubjectID &&
			operation.ValidIdentifier(decision.Lineage.RetryOf)
	default:
		return false
	}
}

func operatorReservation(dashboard snapshot.Dashboard, binding AdmissionBinding) (snapshot.Operation, error) {
	index := slices.IndexFunc(dashboard.Operations, func(item snapshot.Operation) bool { return item.ID == binding.OperationID })
	if index >= 0 {
		item := dashboard.Operations[index]
		if item.Kind == operation.KindRepair && item.RequestID == binding.RequestID &&
			item.Subject == binding.Subject && item.Lineage == binding.Lineage {
			return item, nil
		}
	}

	return snapshot.Operation{}, ErrInvalidReservation
}

func operatorRepairInputs(binding AdmissionBinding, evidence AdmissionEvidence, guidance string) (map[string]string, error) {
	lines := evidence.Classification.Evidence
	if lines == nil {
		lines = []string{}
	}

	data, err := json.Marshal(lines)
	if err != nil {
		return nil, fmt.Errorf("encode repair classification evidence: %w", err)
	}

	return map[string]string{
		"operation_id": binding.OperationID, "request_id": binding.RequestID,
		"repository": binding.Subject.Repository, "finding_id": binding.Subject.FindingID,
		"finding_summary": evidence.Finding.Summary, "classification_summary": evidence.Classification.Summary,
		"classification_evidence_json": string(data), "iteration": strconv.Itoa(binding.RepairIteration),
		"parent_operation_id": emptyTitleField(binding.Lineage.ParentOperationID),
		"retry_of":            emptyTitleField(binding.Lineage.RetryOf),
		"context_ref":         evidence.Finding.ObservationRef, "guidance": guidance,
	}, nil
}

func emptyTitleField(value string) string {
	if value == "" {
		return "-"
	}

	return value
}

type operatorRunSearch struct {
	total int
	seen  map[int64]bool
}

func operatorRunExists(ctx context.Context, client Dispatcher, controller, title string, reservedAt time.Time) (bool, error) {
	query := repairRunQuery(reservedAt)
	search := operatorRunSearch{seen: make(map[int64]bool)}

	for page := 1; page <= repairRunPageLimit; page++ {
		query.Set("page", strconv.Itoa(page))

		var response struct {
			Total *int        `json:"total_count"`
			Runs  []repairRun `json:"workflow_runs"`
		}
		if err := client.Get(ctx, repairRunPath(controller, query), &response); err != nil {
			return false, fmt.Errorf("list existing operator repair runs: %w", err)
		}

		if slices.ContainsFunc(response.Runs, func(run repairRun) bool { return run.ID > 0 && run.Title == title && run.matches(controller) }) {
			return true, nil
		}

		if err := search.accept(page, response.Total, response.Runs); err != nil {
			return false, err
		}

		if len(search.seen) == search.total {
			return false, nil
		}
	}

	return false, errRepairRunLimit
}

func (s *operatorRunSearch) accept(page int, total *int, runs []repairRun) error {
	if total == nil || *total < 0 || runs == nil {
		return errRepairRunHistory
	}

	if *total >= repairRunPageLimit*repairRunPageSize {
		return errRepairRunLimit
	}

	if page == 1 {
		s.total = *total
	}

	if *total != s.total || len(runs) != min(repairRunPageSize, s.total-len(s.seen)) {
		return errRepairRunHistory
	}

	for _, run := range runs {
		if run.ID <= 0 || s.seen[run.ID] || run.Title == "" || run.Event == "" || run.Branch == "" ||
			run.Actor.ID <= 0 || run.Actor.Login == "" || run.HeadRepository.Name == "" {
			return errRepairRunHistory
		}

		s.seen[run.ID] = true
	}

	return nil
}
