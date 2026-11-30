package recovery

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

var errRunResponse = errors.New("actions API returned a different run attempt")

type actionsRun struct {
	ID           int64     `json:"id"`
	Attempt      int       `json:"run_attempt"`
	Path         string    `json:"path"`
	DisplayTitle string    `json:"display_title"`
	Status       string    `json:"status"`
	Conclusion   string    `json:"conclusion"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (s *Sweeper) listWorkflowRuns(ctx context.Context, repository, workflow string, cutoff time.Time) ([]actionsRun, bool, error) {
	var runs []actionsRun

	for pageNumber := 1; pageNumber <= maxRunListPages; pageNumber++ {
		var response struct {
			Runs []actionsRun `json:"workflow_runs"`
		}

		query := url.Values{
			"branch": {"gha"}, "per_page": {"100"}, "page": {strconv.Itoa(pageNumber)},
			"created": {">=" + cutoff.Format(time.RFC3339)},
		}
		endpoint := "repos/" + repository + "/actions/workflows/" + workflow + "/runs?" + query.Encode()

		if err := s.github.Get(ctx, endpoint, &response); err != nil {
			return runs, false, fmt.Errorf("list %s runs since %s: %w", workflow, cutoff.Format(time.RFC3339), err)
		}

		runs = append(runs, response.Runs...)
		if len(response.Runs) < 100 {
			return runs, false, nil
		}
	}

	return runs, true, nil
}

func isMissingRunMetadata(err error) bool {
	response, ok := errors.AsType[*api.HTTPError](err)

	return ok && (response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone)
}

func (s *Sweeper) workflowRun(ctx context.Context, repository string, runID int64, attempt int) (actionsRun, error) {
	endpoint := fmt.Sprintf("repos/%s/actions/runs/%d", repository, runID)
	if attempt > 0 {
		endpoint += fmt.Sprintf("/attempts/%d", attempt)
	}

	var run actionsRun
	if err := s.github.Get(ctx, endpoint, &run); err != nil {
		return actionsRun{}, err
	}

	if run.ID != runID || run.Attempt <= 0 || (attempt > 0 && run.Attempt != attempt) {
		return actionsRun{}, fmt.Errorf("%w: got %d/%d, want %d/%d", errRunResponse, run.ID, run.Attempt, runID, attempt)
	}

	return run, nil
}

func operationIDForRun(run actionsRun) string {
	workflow := path.Base(run.Path)
	if workflow == "monitor.yml" {
		return fmt.Sprintf("op-scan-%d", run.ID)
	}

	if workflow == "measure.yml" {
		return fmt.Sprintf("op-measure-%d", run.ID)
	}

	kind, ok := map[string]operation.Kind{
		"repair.yml": operation.KindRepair, operation.ClassificationWorkflow: operation.KindClassify, "decision.yml": operation.KindDecision,
		"apply.yml": operation.KindApply, "sweep.yml": operation.KindSweep,
	}[workflow]
	if !ok {
		return ""
	}

	prefix := "snapforge:" + string(kind) + ":op="
	if !strings.HasPrefix(run.DisplayTitle, prefix) {
		return ""
	}

	remainder := strings.TrimPrefix(run.DisplayTitle, prefix)

	operationID, rest, found := strings.Cut(remainder, ";")
	if !found || !sweepIdentifier.MatchString(operationID) || !strings.HasPrefix(rest, "repo=") {
		return ""
	}

	return operationID
}

func applyIDForDecisionRun(run actionsRun) string {
	if path.Base(run.Path) != "decision.yml" {
		return ""
	}

	request, isDecision := strings.CutPrefix(operationIDForRun(run), "op-decision-")
	if !isDecision {
		return ""
	}

	id, _ := operation.IDForRequest(operation.KindApply, request)

	return id
}

func compareActionRuns(left, right actionsRun) int {
	if compared := left.CreatedAt.Compare(right.CreatedAt); compared != 0 {
		return compared
	}

	switch {
	case left.ID < right.ID:
		return -1
	case left.ID > right.ID:
		return 1
	default:
		return left.Attempt - right.Attempt
	}
}

func workflowForKind(kind operation.Kind) string {
	return map[operation.Kind]string{
		operation.KindScan: "monitor.yml", operation.KindClassify: operation.ClassificationWorkflow, operation.KindRepair: "repair.yml", operation.KindDecision: "decision.yml",
		operation.KindApply: "decision.yml", operation.KindSweep: "sweep.yml", operation.KindMeasure: "measure.yml",
	}[kind]
}

func expectedRecovery(op snapshot.Operation, run actionsRun, recorder operation.Run) operation.Expected {
	iteration := 0
	if op.Kind == operation.KindRepair {
		iteration = runNameIteration(run.DisplayTitle)
	}

	return operation.Expected{
		OperationID: op.ID, Kind: op.Kind,
		Run:        operation.Run{Repository: recorder.Repository, Workflow: path.Base(run.Path), ID: run.ID, Attempt: run.Attempt},
		RecordedBy: &recorder, RepairIteration: iteration, Subject: op.Subject, Lineage: op.Lineage,
		RequestID: op.RequestID, OccurredAt: run.UpdatedAt,
	}
}

func runNameIteration(title string) int {
	for field := range strings.SplitSeq(title, ";") {
		name, value, found := strings.Cut(field, "=")
		if found && name == "iteration" && len(value) == 1 && value[0] >= '0' && value[0] <= '3' {
			return int(value[0] - '0')
		}
	}

	return 0
}
