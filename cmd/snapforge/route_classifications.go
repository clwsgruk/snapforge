package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/features/dashboard/branch"
	"github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
	"github.com/spf13/cobra"
)

const classificationDispatchLimit = 5

var (
	errClassificationState          = errors.New("classification requires a trusted, current data snapshot")
	errClassificationRunLookup      = errors.New("classification dispatch history could not be verified")
	errClassificationDispatchFailed = errors.New("classification dispatch failed")
)

func newRouteClassificationsCommand() *cobra.Command {
	var controller string

	cmd := &cobra.Command{
		Use: "route-classifications", Short: "Dispatch published classification reservations", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runRouteClassifications(cmd, controller)
		},
	}
	cmd.Flags().StringVar(&controller, "controller", os.Getenv("GITHUB_REPOSITORY"), "Controller repository")

	return cmd
}

func runRouteClassifications(cmd *cobra.Command, controller string) error {
	if !repairAgentDigest.MatchString(os.Getenv("SNAPFORGE_REPAIR_AGENT_DIGEST")) {
		return nil
	}

	client, dashboard, err := classificationDashboard(cmd.Context(), controller)
	if err != nil {
		return err
	}

	count, err := dispatchClassifications(cmd.Context(), client, controller, dashboard)
	if err != nil {
		return err
	}

	_, err = fmt.Fprintf(cmd.OutOrStdout(), "Dispatched %d classification reservation(s)\n", count)

	return err
}

func classificationDashboard(ctx context.Context, controller string) (*github.Client, snapshot.Dashboard, error) {
	if !operation.ValidRepository(controller) {
		return nil, snapshot.Dashboard{}, errClassificationDispatch
	}

	client, err := github.NewWithToken(github.Options{AuthToken: os.Getenv("GITHUB_TOKEN")})
	if err != nil {
		return nil, snapshot.Dashboard{}, errClassificationState
	}

	source := branch.NewSource(branch.ClientProviderFunc(func(context.Context) (branch.Client, error) {
		return client, nil
	}), branch.SourceOptions{Repository: controller, StateRef: "refs/heads/data", SnapshotPath: "dashboard.json"})

	view, err := source.Current(ctx)
	if err != nil || !view.Trusted || view.Stale {
		return nil, snapshot.Dashboard{}, errClassificationState
	}

	dashboard := snapshot.Dashboard{
		LastScan: view.LastScan, Coverage: view.Coverage, Findings: view.Findings,
		Classifications: view.ClassificationHistory, Observations: snapshot.Snapshot{FailedRuns: view.FailedRuns},
	}
	for _, item := range view.Operations {
		dashboard.Operations = append(dashboard.Operations, item.Operation)
	}

	return client, dashboard, nil
}

type classificationRouter interface {
	Get(context.Context, string, any) error
	DispatchWorkflow(context.Context, string, string, string, map[string]string) error
}

func classificationRunTitle(op snapshot.Operation) string {
	return fmt.Sprintf("snapforge:classify:op=%s;repo=%s;finding=%s", op.ID, op.Subject.Repository, op.Subject.FindingID)
}

func dispatchClassifications(ctx context.Context, client classificationRouter, controller string, dashboard snapshot.Dashboard) (int, error) {
	var reservations []snapshot.Operation

	for _, op := range dashboard.Operations {
		if op.Status == operation.StatusPending && len(op.Phases) == 0 {
			if _, current := snapshot.CurrentClassificationSource(dashboard, op); current {
				reservations = append(reservations, op)
			}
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
		if existing[classificationRunTitle(op)] {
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

func dispatchedClassifications(ctx context.Context, client classificationRouter, controller string, reservations []snapshot.Operation) (map[string]bool, error) {
	wanted := make(map[string]bool, len(reservations))
	for _, reservation := range reservations {
		wanted[classificationRunTitle(reservation)] = true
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
			if run.Event == "workflow_dispatch" && run.Branch == "gha" && run.HeadRepository.Name == controller &&
				run.Actor.Login == operation.AutomaticRepairActor && run.Actor.ID == operation.AutomaticRepairActorID && wanted[run.Title] {
				existing[run.Title] = true
			}
		}

		if len(response.Runs) < 100 || len(existing) == len(wanted) {
			return existing, nil
		}
	}

	return nil, errClassificationRunLookup
}
