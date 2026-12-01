package repair

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

const (
	repairWorkflow      = "repair.yml"
	repairRef           = "gha"
	repairDispatchLimit = 5
	repairRunPageLimit  = 10
	repairRunPageSize   = 100
)

var errRepairRunLimit = errors.New("repair runs exceeded the routing lookup limit")

// Dispatcher supplies read-only run history and a fixed workflow dispatch.
type Dispatcher interface {
	Get(context.Context, string, any) error
	DispatchWorkflow(context.Context, string, string, string, map[string]string) error
}

type automaticRepair struct {
	operationID    string
	finding        observation.Finding
	classification observation.Classification
	reservedAt     time.Time
}

func (ar automaticRepair) inputs() map[string]string {
	// F resolves the current classification and failed-run binding from data
	// again at admission. The two summaries are required dispatch inputs.
	return map[string]string{
		"operation_id": ar.operationID, "repository": ar.finding.Repository, "finding_id": ar.finding.ID,
		"finding_summary": ar.finding.Summary, "classification_summary": ar.classification.Summary,
	}
}

// RouteAutomaticRepairs dispatches a bounded number of eligible reservations
// from an already verified, current dashboard snapshot.
func RouteAutomaticRepairs(ctx context.Context, client Dispatcher, repository string, dashboard snapshot.Dashboard) (int, error) {
	repairs := eligibleAutomaticRepairs(dashboard)
	if len(repairs) == 0 {
		return 0, nil
	}

	dispatched, err := existingRepairRuns(ctx, client, repository, repairs)
	if err != nil {
		return 0, err
	}

	count := 0

	for _, repair := range repairs {
		if dispatched[repair.operationID] {
			continue
		}

		// On an ambiguous response, let the next monitor list existing runs
		// before considering another dispatch for this reservation.
		if err := client.DispatchWorkflow(ctx, repository, repairWorkflow, repairRef, repair.inputs()); err != nil {
			return count, fmt.Errorf("dispatch reserved repair %s: %w", repair.operationID, err)
		}

		count++
		if count == repairDispatchLimit {
			break
		}
	}

	return count, nil
}

func eligibleAutomaticRepairs(dashboard snapshot.Dashboard) []automaticRepair {
	findings := make(map[operation.Subject]observation.Finding, len(dashboard.Findings))
	for _, finding := range dashboard.Findings {
		subject := operation.Subject{Repository: finding.Repository, FindingID: finding.ID}
		findings[subject] = finding
	}

	classifications := make(map[operation.Subject][]observation.Classification, len(findings))

	for _, classification := range dashboard.Classifications {
		subject := operation.Subject{Repository: classification.Repository, FindingID: classification.FindingID}
		classifications[subject] = append(classifications[subject], classification)
	}

	var repairs []automaticRepair

	for _, item := range dashboard.Operations {
		if item.Kind != operation.KindRepair || item.Status != operation.StatusPending || item.RequestID != "" ||
			item.Lineage != (operation.Lineage{}) || len(item.Phases) != 0 ||
			item.Budget == nil || item.Budget.MaxIterations != operation.MaxRepairIterations || item.Budget.UsedIterations != 0 {
			continue
		}

		finding, found := findings[item.Subject]
		if !found || !operation.ValidRepository(finding.Repository) || !operation.ValidIdentifier(finding.ID) ||
			item.ID != operation.AutomaticRepairID(finding.Repository, finding.ID) ||
			!snapshot.HasCurrentRepairCoverage(dashboard.LastScan, dashboard.Coverage, finding) {
			continue
		}

		classification, eligible := snapshot.CurrentSourceDefect(finding, classifications[item.Subject])
		if eligible {
			repairs = append(repairs, automaticRepair{
				operationID: item.ID, finding: finding, classification: classification, reservedAt: item.CreatedAt,
			})
		}
	}

	slices.SortFunc(repairs, func(left, right automaticRepair) int {
		if order := left.reservedAt.Compare(right.reservedAt); order != 0 {
			return order
		}

		return strings.Compare(left.operationID, right.operationID)
	})

	return repairs
}

type repairRun struct {
	ID     int64  `json:"id"`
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

func existingRepairRuns(ctx context.Context, client Dispatcher, repository string, repairs []automaticRepair) (map[string]bool, error) {
	wanted := make(map[string]string, len(repairs))
	for _, repair := range repairs {
		title, err := operation.AutomaticRepairRunName(repair.operationID, operation.Subject{
			Repository: repair.finding.Repository, FindingID: repair.finding.ID,
		})
		if err != nil {
			return nil, fmt.Errorf("format reserved repair title: %w", err)
		}

		wanted[title] = repair.operationID
	}

	existing := make(map[string]bool, len(repairs))

	query := repairRunQuery(repairs[0].reservedAt)
	for page := 1; page <= repairRunPageLimit; page++ {
		query.Set("page", strconv.Itoa(page))

		var response struct {
			Runs []repairRun `json:"workflow_runs"`
		}

		path := repairRunPath(repository, query)
		if err := client.Get(ctx, path, &response); err != nil {
			return nil, fmt.Errorf("list existing repair runs: %w", err)
		}

		for _, run := range response.Runs {
			id, match := wanted[run.Title]
			if match && run.matches(repository) {
				existing[id] = true
			}
		}

		if len(response.Runs) < repairRunPageSize || len(existing) == len(wanted) {
			return existing, nil
		}
	}

	return nil, errRepairRunLimit
}

func repairRunQuery(reservedAt time.Time) url.Values {
	return url.Values{
		"branch": {repairRef}, "event": {"workflow_dispatch"}, "per_page": {strconv.Itoa(repairRunPageSize)},
		"created": {">=" + reservedAt.Add(-time.Minute).UTC().Truncate(time.Second).Format(time.RFC3339)},
	}
}

func repairRunPath(repository string, query url.Values) string {
	return fmt.Sprintf("repos/%s/actions/workflows/%s/runs?%s", repository, repairWorkflow, query.Encode())
}

func (r repairRun) matches(repository string) bool {
	return r.Event == "workflow_dispatch" && r.Branch == repairRef &&
		r.HeadRepository.Name == repository && r.Actor.Login == operation.AutomaticRepairActor &&
		r.Actor.ID == operation.AutomaticRepairActorID
}
