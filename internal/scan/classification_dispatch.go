package scan

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

const classificationDispatchLimit = 5

var (
	// ErrClassificationState indicates classification could not verify a current data snapshot.
	ErrClassificationState          = errors.New("classification requires a trusted, current data snapshot")
	errClassificationRunLookup      = errors.New("classification dispatch history could not be verified")
	errClassificationDispatchFailed = errors.New("classification dispatch failed")
)

// ClassificationDashboard reads the trusted and current classification state.
func ClassificationDashboard(ctx context.Context, client databranch.Client, controller string) (snapshot.Dashboard, error) {
	reader := databranch.Reader{Repository: controller}

	revision, err := reader.Current(ctx, client)
	if err != nil || !revision.Trusted {
		return snapshot.Dashboard{}, ErrClassificationState
	}

	return revision.Dashboard, nil
}

// ClassificationRouter reads dispatch history and routes classification reservations.
type ClassificationRouter interface {
	Get(context.Context, string, any) error
	DispatchWorkflow(context.Context, string, string, string, map[string]string) error
}

// DispatchClassifications dispatches eligible published reservations subject to its per-run limit.
func DispatchClassifications(ctx context.Context, client ClassificationRouter, controller string, dashboard snapshot.Dashboard) (int, error) {
	var reservations []snapshot.Operation

	for _, op := range dashboard.Operations {
		if op.Status != operation.StatusPending || len(op.Phases) != 0 {
			continue
		}

		if _, current := snapshot.CurrentClassificationSource(dashboard, op); current {
			reservations = append(reservations, op)
		}
	}

	if len(reservations) == 0 {
		return 0, nil
	}

	slices.SortFunc(reservations, func(left, right snapshot.Operation) int {
		if compared := left.CreatedAt.Compare(right.CreatedAt); compared != 0 {
			return compared
		}

		return strings.Compare(left.ID, right.ID)
	})

	existing, err := dispatchedClassifications(ctx, client, controller, reservations)
	if err != nil {
		return 0, err
	}

	count := 0

	for _, op := range reservations {
		if existing[op.ID] {
			continue
		}

		inputs := map[string]string{
			"operation_id": op.ID, "repository": op.Subject.Repository, "finding_id": op.Subject.FindingID,
		}
		if err := client.DispatchWorkflow(ctx, controller, operation.ClassificationWorkflow, "gha", inputs); err != nil {
			return count, errClassificationDispatchFailed
		}

		count++
		if count == classificationDispatchLimit {
			break
		}
	}

	return count, nil
}

type classificationRun struct {
	Title  string `json:"display_title"`
	Event  string `json:"event"`
	Branch string `json:"head_branch"`
	Actor  struct {
		Login string `json:"login"`
		ID    int64  `json:"id"`
	} `json:"actor"`
	HeadRepository struct {
		Name string `json:"full_name"`
	} `json:"head_repository"`
}

func dispatchedClassifications(ctx context.Context, client ClassificationRouter, controller string, reservations []snapshot.Operation) (map[string]bool, error) {
	wanted := make(map[string]string, len(reservations))
	for _, reservation := range reservations {
		title, err := operation.ClassificationRunName(reservation.ID, reservation.Subject)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errClassificationRunLookup, err)
		}

		wanted[title] = reservation.ID
	}

	existing := make(map[string]bool, len(reservations))
	earliest := reservations[0].CreatedAt.Add(-time.Minute).UTC().Truncate(time.Second)
	query := url.Values{
		"branch": {"gha"}, "event": {"workflow_dispatch"}, "per_page": {"100"},
		"created": {">=" + earliest.Format(time.RFC3339)},
	}

	for page := 1; page <= 10; page++ {
		query.Set("page", strconv.Itoa(page))

		var response struct {
			Runs []classificationRun `json:"workflow_runs"`
		}

		endpoint := fmt.Sprintf("repos/%s/actions/workflows/%s/runs?%s", controller, operation.ClassificationWorkflow, query.Encode())
		if err := client.Get(ctx, endpoint, &response); err != nil {
			return nil, errClassificationRunLookup
		}

		for _, run := range response.Runs {
			recordClassificationDispatch(run, controller, wanted, existing)
		}

		if len(response.Runs) < 100 || len(existing) == len(wanted) {
			return existing, nil
		}
	}

	return nil, errClassificationRunLookup
}

func recordClassificationDispatch(run classificationRun, controller string, wanted map[string]string, existing map[string]bool) {
	id, match := wanted[run.Title]
	if run.Event == "workflow_dispatch" && run.Branch == "gha" && run.HeadRepository.Name == controller &&
		run.Actor.Login == operation.AutomaticRepairActor && run.Actor.ID == operation.AutomaticRepairActorID && match {
		existing[id] = true
	}
}
