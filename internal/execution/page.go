package execution

import (
	"errors"
	"fmt"
	"sort"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

var (
	errInvalidPageOffset = errors.New("execution page offset cannot be negative")
	errInvalidPageLimit  = errors.New("execution page limit is out of range")
	errInvalidRunFilter  = errors.New("unsupported execution run filter")
)

const (
	rootBatchSize   = 50
	childBatchSize  = 200
	maximumPageSize = 50
)

// RunFilter identifies the aggregate parent-run state requested by an operator.
type RunFilter string

const (
	// RunFilterAll includes every parent run.
	RunFilterAll RunFilter = "all"
	// RunFilterInFlight includes parent runs with queued, running, or retrying work.
	RunFilterInFlight RunFilter = "in-flight"
	// RunFilterFailed includes parent runs with at least one failed execution.
	RunFilterFailed RunFilter = "failed"
	// RunFilterCompleted includes parent runs whose complete execution tree succeeded.
	RunFilterCompleted RunFilter = "completed"
	// RunFilterCancelled includes parent runs with cancelled work and no active or failed work.
	RunFilterCancelled RunFilter = "cancelled"
)

// PageQuery selects one page of aggregate parent runs.
type PageQuery struct {
	Filter RunFilter
	Offset int
	Limit  int
}

// Run groups one top-level durable execution with every known descendant.
type Run struct {
	Root       Projection   `json:"root"`
	Executions []Projection `json:"executions"`
	Status     string       `json:"status"`
}

// Page is a repository-backed page of parent runs.
type Page struct {
	Latest  *Run  `json:"latest,omitempty"`
	Runs    []Run `json:"runs"`
	Offset  int   `json:"offset"`
	Limit   int   `json:"limit"`
	HasMore bool  `json:"has_more"`
}

// ListPage returns a page of top-level workflows after applying status to the
// aggregate execution tree. Pagination is performed here so clients never have
// to reconstruct or truncate parent-child relationships.
func (e *Engine) ListPage(query PageQuery) (Page, error) {
	if query.Offset < 0 {
		return Page{}, errInvalidPageOffset
	}

	if query.Limit <= 0 || query.Limit > maximumPageSize {
		return Page{}, fmt.Errorf("%w: must be between 1 and %d", errInvalidPageLimit, maximumPageSize)
	}

	if !validRunFilter(query.Filter) {
		return Page{}, fmt.Errorf("%w %q", errInvalidRunFilter, query.Filter)
	}

	page := Page{Runs: []Run{}, Offset: query.Offset, Limit: query.Limit}

	latestRoots, err := e.listRoots(0, 1)
	if err != nil {
		return Page{}, err
	}

	if len(latestRoots) > 0 {
		latest, loadErr := e.loadRun(latestRoots[0])
		if loadErr != nil {
			return Page{}, loadErr
		}

		page.Latest = &latest
	}

	matched := 0

	rootOffset := 0
	for len(page.Runs) <= query.Limit {
		roots, listErr := e.listRoots(rootOffset, rootBatchSize)
		if listErr != nil {
			return Page{}, listErr
		}

		if len(roots) == 0 {
			break
		}

		for _, root := range roots {
			run, loadErr := e.loadRun(root)
			if loadErr != nil {
				return Page{}, loadErr
			}

			if !matchesRunFilter(run.Status, query.Filter) {
				continue
			}

			if matched < query.Offset {
				matched++

				continue
			}

			page.Runs = append(page.Runs, run)
			if len(page.Runs) > query.Limit {
				page.HasMore = true
				page.Runs = page.Runs[:query.Limit]

				return page, nil
			}
		}

		rootOffset += len(roots)
		if len(roots) < rootBatchSize {
			break
		}
	}

	return page, nil
}

func (e *Engine) listRoots(offset, limit int) ([]Projection, error) {
	workflows, err := dbos.ListWorkflows(e.context,
		dbos.WithFilterApplicationName(ApplicationName),
		dbos.WithFilterHasParent(false),
		dbos.WithFilterOffset(offset),
		dbos.WithFilterLimit(limit),
		dbos.WithFilterSortDesc(),
	)
	if err != nil {
		return nil, fmt.Errorf("list DBOS parent workflows: %w", err)
	}

	result := make([]Projection, 0, len(workflows))
	for _, workflow := range workflows {
		result = append(result, project(workflow))
	}

	return result, nil
}

func (e *Engine) loadRun(root Projection) (Run, error) {
	executions := []Projection{root}
	visited := map[string]bool{root.ID: true}

	queue := []string{root.ID}
	for len(queue) > 0 {
		parentID := queue[0]
		queue = queue[1:]

		for offset := 0; ; offset += childBatchSize {
			children, err := dbos.ListWorkflows(e.context,
				dbos.WithFilterApplicationName(ApplicationName),
				dbos.WithFilterParentWorkflowID(parentID),
				dbos.WithFilterOffset(offset),
				dbos.WithFilterLimit(childBatchSize),
			)
			if err != nil {
				return Run{}, fmt.Errorf("list DBOS child workflows for %s: %w", parentID, err)
			}

			for _, child := range children {
				projection := project(child)
				if visited[projection.ID] {
					continue
				}

				visited[projection.ID] = true
				executions = append(executions, projection)
				queue = append(queue, projection.ID)
			}

			if len(children) < childBatchSize {
				break
			}
		}
	}

	sort.SliceStable(executions[1:], func(i, j int) bool {
		return executions[i+1].CreatedAt.Before(executions[j+1].CreatedAt)
	})

	return Run{Root: root, Executions: executions, Status: aggregateRunStatus(executions)}, nil
}

func aggregateRunStatus(executions []Projection) string {
	hasFailed, hasCancelled, hasUnknown := false, false, false

	for _, item := range executions {
		switch item.Status {
		case "queued", "running", "retrying":
			return "in-flight"
		case "failed":
			hasFailed = true
		case "cancelled":
			hasCancelled = true
		case "succeeded":
		default:
			hasUnknown = true
		}
	}

	if hasFailed {
		return "failed"
	}

	if hasCancelled {
		return "cancelled"
	}

	if hasUnknown || len(executions) == 0 {
		return "unknown"
	}

	return "completed"
}

func validRunFilter(filter RunFilter) bool {
	switch filter {
	case RunFilterAll, RunFilterInFlight, RunFilterFailed, RunFilterCompleted, RunFilterCancelled:
		return true
	default:
		return false
	}
}

// Valid reports whether the filter is supported by parent-run pagination.
func (f RunFilter) Valid() bool { return validRunFilter(f) }

func matchesRunFilter(status string, filter RunFilter) bool {
	return filter == RunFilterAll || status == string(filter)
}
