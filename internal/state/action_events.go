package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/harness"
)

var (
	errIncompleteActionEvent = errors.New("action event key, action, actor, and execution are required")
	errInvalidActorType      = errors.New("action event actor type is invalid")
)

const (
	// ActionActorSnapforge identifies an action performed by the maintenance service.
	ActionActorSnapforge = "snapforge"
	// ActionActorOperator identifies an action performed by an authenticated dashboard user.
	ActionActorOperator = "operator"
)

// ActionEvent is one completed, user-meaningful action associated with a durable execution.
type ActionEvent struct {
	ID            int64  `json:"id"`
	EventKey      string `json:"-"`
	OccurredAt    string `json:"occurred_at"`
	Action        string `json:"action"`
	ActorType     string `json:"actor_type"`
	ActorIdentity string `json:"actor_identity"`
	ExecutionID   string `json:"execution_id"`
	Repository    string `json:"repository,omitempty"`
	Branch        string `json:"branch,omitempty"`
	CommitSHA     string `json:"commit_sha,omitempty"`
	ExternalURL   string `json:"external_url,omitempty"`
	ExternalLabel string `json:"external_label,omitempty"`
}

// ActionEventQuery selects one newest-first page of completed action events.
type ActionEventQuery struct {
	Page       int
	PageSize   int
	Repository string
	Action     string
	Actor      string
	From       time.Time
	To         time.Time
}

// ActionEventFacets lists all filter values present in the action-event stream.
type ActionEventFacets struct {
	Repositories []string `json:"repositories"`
	Actions      []string `json:"actions"`
	Actors       []string `json:"actors"`
}

// ActionEventPage is one page of action events and its available filters.
type ActionEventPage struct {
	Events      []ActionEvent     `json:"events"`
	Page        int               `json:"page"`
	PageSize    int               `json:"page_size"`
	HasPrevious bool              `json:"has_previous"`
	HasNext     bool              `json:"has_next"`
	Facets      ActionEventFacets `json:"facets"`
}

// AppendActionEvent idempotently records one completed action by event key.
func (s *Store) AppendActionEvent(ctx context.Context, event ActionEvent) (int64, error) {
	event.EventKey = strings.TrimSpace(event.EventKey)
	event.Action = strings.TrimSpace(event.Action)
	event.ActorIdentity = strings.TrimSpace(event.ActorIdentity)

	event.ExecutionID = strings.TrimSpace(event.ExecutionID)
	if event.EventKey == "" || event.Action == "" || event.ActorIdentity == "" || event.ExecutionID == "" {
		return 0, errIncompleteActionEvent
	}

	if event.ActorType != ActionActorSnapforge && event.ActorType != ActionActorOperator {
		return 0, errInvalidActorType
	}

	if event.OccurredAt == "" {
		event.OccurredAt = now()
	}

	result, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO action_events(
		event_key, occurred_at, action, actor_type, actor_identity, execution_id, repository, branch, commit_sha, external_url, external_label
	) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, event.EventKey, event.OccurredAt, event.Action, event.ActorType,
		event.ActorIdentity, event.ExecutionID, event.Repository, event.Branch, event.CommitSHA, event.ExternalURL, event.ExternalLabel)
	if err != nil {
		return 0, fmt.Errorf("append action event: %w", err)
	}

	changed, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("read appended action event result: %w", err)
	}

	if changed == 1 {
		id, err := result.LastInsertId()
		if err != nil {
			return 0, fmt.Errorf("read appended action event ID: %w", err)
		}

		return id, nil
	}

	var id int64

	scanErr := s.db.QueryRowContext(ctx, `SELECT id FROM action_events WHERE event_key=?`, event.EventKey).Scan(&id)
	if scanErr != nil {
		return 0, fmt.Errorf("read existing action event: %w", scanErr)
	}

	return id, nil
}

// ActionEvents returns one filtered, newest-first page and filter facets for the complete stream.
func (s *Store) ActionEvents(ctx context.Context, query ActionEventQuery) (ActionEventPage, error) {
	if query.Page <= 0 {
		query.Page = 1
	}

	if query.PageSize <= 0 || query.PageSize > 100 {
		query.PageSize = 25
	}

	where, arguments := actionEventWhere(query)
	arguments = append(arguments, query.PageSize+1, (query.Page-1)*query.PageSize)

	rows, err := s.db.QueryContext(ctx, actionEventSelect+where+` ORDER BY occurred_at DESC, id DESC LIMIT ? OFFSET ?`, arguments...)
	if err != nil {
		return ActionEventPage{}, fmt.Errorf("list action events: %w", err)
	}

	events, err := scanActionEvents(rows)
	if err != nil {
		return ActionEventPage{}, err
	}

	hasNext := len(events) > query.PageSize
	if hasNext {
		events = events[:query.PageSize]
	}

	facets, err := s.actionEventFacets(ctx)
	if err != nil {
		return ActionEventPage{}, err
	}

	return ActionEventPage{
		Events:      events,
		Page:        query.Page,
		PageSize:    query.PageSize,
		HasPrevious: query.Page > 1,
		HasNext:     hasNext,
		Facets:      facets,
	}, nil
}

const actionEventSelect = `SELECT id, event_key, occurred_at, action, actor_type, actor_identity, execution_id,
	repository, branch, commit_sha, external_url, external_label FROM action_events`

func actionEventWhere(query ActionEventQuery) (string, []any) {
	clauses := []string{}
	arguments := []any{}

	filters := []struct {
		column string
		value  string
	}{
		{column: "repository", value: query.Repository},
		{column: "action", value: query.Action},
		{column: "actor_identity", value: query.Actor},
	}
	for _, filter := range filters {
		if strings.TrimSpace(filter.value) != "" {
			clauses = append(clauses, filter.column+"=?")
			arguments = append(arguments, strings.TrimSpace(filter.value))
		}
	}

	if !query.From.IsZero() {
		clauses = append(clauses, "occurred_at>=?")
		arguments = append(arguments, formatTimestamp(query.From))
	}

	if !query.To.IsZero() {
		clauses = append(clauses, "occurred_at<=?")
		arguments = append(arguments, formatTimestamp(query.To))
	}

	if len(clauses) == 0 {
		return "", arguments
	}

	return " WHERE " + strings.Join(clauses, " AND "), arguments
}

func scanActionEvents(rows *sql.Rows) ([]ActionEvent, error) {
	defer func() { _ = rows.Close() }() // Scan and iteration errors remain the actionable failures.

	events := []ActionEvent{}

	for rows.Next() {
		var event ActionEvent

		scanErr := rows.Scan(&event.ID, &event.EventKey, &event.OccurredAt, &event.Action, &event.ActorType,
			&event.ActorIdentity, &event.ExecutionID, &event.Repository, &event.Branch, &event.CommitSHA,
			&event.ExternalURL, &event.ExternalLabel)
		if scanErr != nil {
			return nil, fmt.Errorf("scan action event: %w", scanErr)
		}

		events = append(events, event)
	}

	return events, rows.Err()
}

func (s *Store) actionEventFacets(ctx context.Context) (ActionEventFacets, error) {
	facets := ActionEventFacets{Repositories: []string{}, Actions: []string{}, Actors: []string{}}

	values := []struct {
		column string
		target *[]string
	}{
		{column: "repository", target: &facets.Repositories},
		{column: "action", target: &facets.Actions},
		{column: "actor_identity", target: &facets.Actors},
	}
	for _, value := range values {
		rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT `+value.column+` FROM action_events WHERE `+value.column+`<>''`)
		if err != nil {
			return ActionEventFacets{}, fmt.Errorf("list action event %s facets: %w", value.column, err)
		}

		for rows.Next() {
			var item string

			scanErr := rows.Scan(&item)
			if scanErr != nil {
				_ = rows.Close() // Preserve the primary scan error.

				return ActionEventFacets{}, fmt.Errorf("scan action event %s facet: %w", value.column, scanErr)
			}

			*value.target = append(*value.target, item)
		}

		err = errors.Join(rows.Err(), rows.Close())
		if err != nil {
			return ActionEventFacets{}, fmt.Errorf("read action event %s facets: %w", value.column, err)
		}

		slices.Sort(*value.target)
	}

	return facets, nil
}

func actionForDecision(item harness.ActionItem, decision harness.Decision) string {
	switch item.Kind {
	case "blocked-failure":
		return "acknowledged-finding"
	case "remediation-approval":
		switch decision.State {
		case harness.ActionApproved:
			return "approved-remediation"
		case harness.ActionRevision:
			return "requested-revision"
		default:
			return "rejected-remediation"
		}
	case "classification-review":
		if decision.State == harness.ActionApproved && decision.Disposition == harness.Transient {
			return "requested-rerun"
		}

		if decision.State == harness.ActionApproved && decision.Disposition == harness.NonTransient {
			return "approved-remediation"
		}

		return "acknowledged-finding"
	default:
		return ""
	}
}
