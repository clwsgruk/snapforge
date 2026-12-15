package dashboard

import (
	"cmp"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

type actionEvent struct {
	ID            string    `json:"id"`
	OccurredAt    time.Time `json:"occurred_at"`
	Action        string    `json:"action"`
	ActorType     string    `json:"actor_type"`
	ActorIdentity string    `json:"actor_identity"`
	OperationID   string    `json:"execution_id"`
	Repository    string    `json:"repository,omitempty"`
	ExternalURL   string    `json:"external_url,omitempty"`
	ExternalLabel string    `json:"external_label,omitempty"`
}

type actionEventFacets struct {
	Repositories []string `json:"repositories"`
	Actions      []string `json:"actions"`
	Actors       []string `json:"actors"`
}

type actionEventPage struct {
	Events      []actionEvent     `json:"events"`
	Page        int               `json:"page"`
	PageSize    int               `json:"page_size"`
	HasPrevious bool              `json:"has_previous"`
	HasNext     bool              `json:"has_next"`
	Facets      actionEventFacets `json:"facets"`
}

func (h *BranchHandler) actionEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	query := r.URL.Query()
	from, fromErr := parseActionDate(query.Get("from"))
	to, toErr := parseActionDate(query.Get("to"))

	if fromErr != nil || toErr != nil || !from.IsZero() && !to.IsZero() && from.After(to) {
		writeBranchJSON(w, http.StatusBadRequest, map[string]string{"error": "Action history needs a valid date range."})

		return
	}

	view, err := h.requestedView(r)
	if err != nil {
		writeBranchJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Action history snapshot is unavailable."})

		return
	}

	page, _ := strconv.Atoi(query.Get("page"))
	page = max(1, page)

	pageSize, _ := strconv.Atoi(query.Get("page_size"))
	if pageSize < 1 || pageSize > 100 {
		pageSize = 25
	}

	repositories := map[string]bool{}
	actions := map[string]bool{}
	actors := map[string]bool{}
	events := []actionEvent{}

	for _, event := range view.events {
		if event.Repository != "" {
			repositories[event.Repository] = true
		}

		actions[event.Action] = true
		actors[event.ActorIdentity] = true

		if repo := query.Get("repository"); repo != "" && event.Repository != repo {
			continue
		}

		if action := query.Get("action"); action != "" && event.Action != action {
			continue
		}

		if actor := query.Get("actor"); actor != "" && event.ActorIdentity != actor {
			continue
		}

		if actorType := query.Get("actor_type"); actorType != "" && event.ActorType != actorType {
			continue
		}

		if event.OccurredAt.Before(from) || !to.IsZero() && event.OccurredAt.After(to) {
			continue
		}

		events = append(events, event)
	}

	slices.SortFunc(events, func(left, right actionEvent) int {
		return cmp.Or(right.OccurredAt.Compare(left.OccurredAt), cmp.Compare(right.ID, left.ID))
	})

	start := len(events)
	if page-1 <= len(events)/pageSize {
		start = (page - 1) * pageSize
	}

	end := min(start+pageSize, len(events))
	writeBranchJSON(w, http.StatusOK, actionEventPage{
		Events: events[start:end], Page: page, PageSize: pageSize, HasPrevious: page > 1, HasNext: end < len(events),
		Facets: actionEventFacets{
			Repositories: append([]string{}, slices.Sorted(maps.Keys(repositories))...),
			Actions:      append([]string{}, slices.Sorted(maps.Keys(actions))...),
			Actors:       append([]string{}, slices.Sorted(maps.Keys(actors))...),
		},
	})
}

func parseActionDate(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}

	return time.Parse(time.RFC3339, value)
}

// projectActionEvents keeps audit-only entries in history even after their operations leave the snapshot.
func (v *View) projectActionEvents() {
	operations := make(map[string]*Operation, len(v.Operations))
	for i := range v.Operations {
		op := &v.Operations[i]
		operations[op.ID] = op
	}

	for _, entry := range v.Audit {
		op := operations[entry.OperationID]
		if entry.Status != operation.StatusSucceeded {
			continue
		}

		event := actionEvent{
			ID: entry.EventID, OccurredAt: entry.RecordedAt, ActorType: "snapforge", ActorIdentity: entry.Actor,
			OperationID: entry.OperationID, Repository: entry.Repository,
		}
		if operation.ValidOperator(entry.Actor) {
			event.ActorType = "operator"
		}

		switch entry.Action {
		case "decision.succeeded":
			event.Action = decisionAction(entry.Outcome)
		case "scan.succeeded":
			if entry.RequestID != "" && event.ActorType == "operator" {
				event.Action = "requested-scan"
			}
		case "apply.succeeded", "repair.staging.succeeded":
			if op != nil && (entry.Outcome == operation.OutcomeCompleted || entry.Outcome == operation.OutcomeStaged) {
				event.Action, event.ExternalLabel, event.ExternalURL = actionReceipt(op.Receipts)
			}
		}

		if event.Action == "" {
			continue
		}

		v.events = append(v.events, event)
		if op != nil {
			op.AuditEvents = append(op.AuditEvents, event)
		}
	}
}

func decisionAction(outcome operation.Outcome) string {
	switch outcome {
	case operation.OutcomeApproved:
		return "approved-remediation"
	case operation.OutcomeRejected:
		return "rejected-remediation"
	case operation.OutcomeRevisionRequested:
		return "requested-revision"
	case operation.OutcomeDismissed:
		return "dismissed-repair"
	case operation.OutcomeRetryRequested:
		return "requested-retry"
	default:
		return ""
	}
}

func actionReceipt(receipts []operation.EffectReceipt) (action, label, url string) {
	if len(receipts) == 0 {
		return "", "", ""
	}

	receipt := receipts[len(receipts)-1]
	switch receipt.Effect {
	case operation.EffectPullRequest:
		return "opened-pull-request", "View pull request", receipt.URL
	case operation.EffectComment:
		return "commented", "View discussion", receipt.URL
	case operation.EffectEnable:
		return "enabled-workflow", "View workflow", receipt.URL
	case operation.EffectRerun:
		return "reran-workflow", "View workflow run", receipt.URL
	case operation.EffectCancel:
		return "cancelled-run", "View workflow run", receipt.URL
	case operation.EffectStaging:
		return "pushed-branch", "View staged candidate", receipt.URL
	default:
		return "", "", ""
	}
}
