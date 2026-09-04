package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/snapshot"
)

const snapshotCycleMigrationVersion = 3

// CycleCompletion identifies the documents published by one successful monitor cycle.
type CycleCompletion struct {
	CycleID                  int64
	CollectedAt              string
	ObservationReference     string
	ClassificationReferences []string
}

// BeginCycle records the start of a monitor cycle and returns its database ID.
func (s *Store) BeginCycle(ctx context.Context, startedAt string) (int64, error) {
	if _, err := time.Parse(time.RFC3339, startedAt); err != nil {
		return 0, fmt.Errorf("parse cycle start time: %w", err)
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO monitor_cycles(started_at, status) VALUES(?, 'running')`, startedAt)
	if err != nil {
		return 0, fmt.Errorf("begin monitor cycle: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read monitor cycle ID: %w", err)
	}
	return id, nil
}

// CompleteCycle atomically publishes the documents produced by a successful cycle.
func (s *Store) CompleteCycle(ctx context.Context, completion CycleCompletion) (string, error) {
	if completion.CycleID <= 0 || completion.CollectedAt == "" {
		return "", errors.New("cycle ID and collected_at are required")
	}
	observationID, err := parseDocumentReference(completion.ObservationReference)
	if err != nil {
		return "", fmt.Errorf("parse cycle observation reference: %w", err)
	}
	classificationIDs := make([]int64, 0, len(completion.ClassificationReferences))
	for _, reference := range completion.ClassificationReferences {
		id, err := parseDocumentReference(reference)
		if err != nil {
			return "", fmt.Errorf("parse cycle classification reference: %w", err)
		}
		classificationIDs = append(classificationIDs, id)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin cycle completion: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // Rollback is harmless after a successful commit.
	if err := linkCycleDocument(ctx, tx, cycleDocumentLink{CycleID: completion.CycleID, Role: "observation", DocumentID: observationID}); err != nil {
		return "", err
	}
	for ordinal, id := range classificationIDs {
		if err := linkCycleDocument(ctx, tx, cycleDocumentLink{CycleID: completion.CycleID, Role: "classification", Ordinal: ordinal, DocumentID: id}); err != nil {
			return "", err
		}
	}
	result, err := tx.ExecContext(ctx, `UPDATE monitor_cycles SET collected_at=?, completed_at=?, status='succeeded', error=''
		WHERE id=? AND status='running'`, completion.CollectedAt, now(), completion.CycleID)
	if err != nil {
		return "", fmt.Errorf("complete monitor cycle: %w", err)
	}
	if changed, err := result.RowsAffected(); err != nil {
		return "", fmt.Errorf("read completed cycle count: %w", err)
	} else if changed != 1 {
		return "", fmt.Errorf("monitor cycle %d is not running", completion.CycleID)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit monitor cycle: %w", err)
	}
	return cycleReference(completion.CycleID), nil
}

// FailCycle records an unsuccessful cycle without replacing the latest successful cycle.
func (s *Store) FailCycle(ctx context.Context, id int64, cycleErr error) error {
	message := "monitor cycle failed"
	if cycleErr != nil {
		message = cycleErr.Error()
	}
	_, err := s.db.ExecContext(ctx, `UPDATE monitor_cycles SET completed_at=?, status='failed', error=? WHERE id=? AND status='running'`, now(), message, id)
	if err != nil {
		return fmt.Errorf("fail monitor cycle: %w", err)
	}
	return nil
}

// LatestCycleSnapshot builds dashboard state from the latest repository observations,
// falling back to the latest successful legacy cycle when necessary.
func (s *Store) LatestCycleSnapshot(ctx context.Context) (snapshot.Snapshot, error) {
	if current, found, err := s.latestRepositorySnapshot(ctx); err != nil {
		return snapshot.Snapshot{}, err
	} else if found {
		return current, nil
	}
	return s.latestLegacyCycleSnapshot(ctx)
}

func (s *Store) latestLegacyCycleSnapshot(ctx context.Context) (snapshot.Snapshot, error) {
	var cycleID int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM monitor_cycles WHERE status='succeeded' ORDER BY id DESC LIMIT 1`).Scan(&cycleID)
	if errors.Is(err, sql.ErrNoRows) {
		return snapshot.Snapshot{}, snapshot.ErrNoSnapshot
	}
	if err != nil {
		return snapshot.Snapshot{}, fmt.Errorf("read latest successful cycle: %w", err)
	}
	var observation snapshot.Observation
	err = s.db.QueryRowContext(ctx, `SELECT d.payload FROM cycle_documents cd JOIN documents d ON d.id=cd.document_id
		WHERE cd.cycle_id=? AND cd.role='observation' AND cd.ordinal=0`, cycleID).Scan(newJSONScanner(&observation))
	if err != nil {
		return snapshot.Snapshot{}, fmt.Errorf("read cycle observation: %w", err)
	}
	result := snapshotFromObservation(observation)
	if err := s.readCycleClassifications(ctx, cycleID, &result); err != nil {
		return snapshot.Snapshot{}, err
	}
	if err := s.readCycleActions(ctx, cycleID, &result); err != nil {
		return snapshot.Snapshot{}, err
	}
	sortSnapshotClassifications(&result)
	return result, nil
}

func (s *Store) readCycleClassifications(ctx context.Context, cycleID int64, result *snapshot.Snapshot) error {
	rows, err := s.db.QueryContext(ctx, `SELECT d.payload FROM cycle_documents cd JOIN documents d ON d.id=cd.document_id
		WHERE cd.cycle_id=? AND cd.role='classification' ORDER BY cd.ordinal`, cycleID)
	if err != nil {
		return fmt.Errorf("read cycle classifications: %w", err)
	}
	defer func() { _ = rows.Close() }() // Classifications are decoded before return.
	for rows.Next() {
		var item snapshot.Classification
		if err := rows.Scan(newJSONScanner(&item)); err != nil {
			return fmt.Errorf("decode cycle classification: %w", err)
		}
		result.Classifications = append(result.Classifications, item)
	}
	return rows.Err()
}

func (s *Store) readCycleActions(ctx context.Context, cycleID int64, result *snapshot.Snapshot) error {
	rows, err := s.db.QueryContext(ctx, `SELECT metadata FROM audit_log WHERE cycle_id=? ORDER BY id`, cycleID)
	if err != nil {
		return fmt.Errorf("read cycle actions: %w", err)
	}
	defer func() { _ = rows.Close() }() // Actions are decoded before return.
	for rows.Next() {
		var item snapshot.Action
		if err := rows.Scan(newJSONScanner(&item)); err != nil {
			return fmt.Errorf("decode cycle action: %w", err)
		}
		result.Actions = append(result.Actions, item)
	}
	return rows.Err()
}

func snapshotFromObservation(observation snapshot.Observation) snapshot.Snapshot {
	result := snapshot.EmptySnapshot()
	result.CollectedAt = observation.CollectedAt
	result.RepositorySource = observation.RepositorySource
	result.Repositories = observation.Repositories
	result.FailedRuns = observation.FailedRuns
	result.InProgressRuns = observation.InProgressRuns
	result.WorkflowFilenameDrift = observation.WorkflowFilenameDrift
	result.PullRequests = observation.PullRequests
	result.TestingIssues = observation.TestingIssues
	result.ConfigErrors = observation.ConfigErrors
	for _, workflow := range observation.Workflows {
		if len(workflow.State) >= len("disabled") && workflow.State[:len("disabled")] == "disabled" {
			result.DisabledWorkflows = append(result.DisabledWorkflows, workflow)
		}
	}
	return result
}

type cycleDocumentLink struct {
	CycleID    int64
	Role       string
	Ordinal    int
	DocumentID int64
}

func linkCycleDocument(ctx context.Context, tx *sql.Tx, link cycleDocumentLink) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO cycle_documents(cycle_id, role, ordinal, document_id)
		SELECT ?, ?, ?, id FROM documents WHERE id=? AND kind=?`, link.CycleID, link.Role, link.Ordinal, link.DocumentID, link.Role)
	if err != nil {
		return fmt.Errorf("link cycle %s document: %w", link.Role, err)
	}
	if changed, err := result.RowsAffected(); err != nil {
		return fmt.Errorf("read linked cycle %s count: %w", link.Role, err)
	} else if changed != 1 {
		return fmt.Errorf("document %d is not a %s document", link.DocumentID, link.Role)
	}
	return nil
}

func cycleReference(id int64) string { return "db://cycles/" + strconv.FormatInt(id, 10) }

type jsonScanner struct{ target any }

func newJSONScanner(target any) *jsonScanner { return &jsonScanner{target: target} }

func (s *jsonScanner) Scan(value any) error {
	contents, ok := value.(string)
	if !ok {
		return fmt.Errorf("JSON database value has type %T", value)
	}
	return json.Unmarshal([]byte(contents), s.target)
}

func (s *Store) migrateSnapshotCycles(ctx context.Context) error {
	var applied int
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=?)`, snapshotCycleMigrationVersion).Scan(&applied); err != nil {
		return fmt.Errorf("check snapshot cycle migration: %w", err)
	}
	if applied != 0 {
		return nil
	}
	var legacy snapshot.Snapshot
	var snapshotID int64
	err := s.db.QueryRowContext(ctx, `SELECT id, payload FROM documents WHERE kind='snapshot' ORDER BY created_at DESC, id DESC LIMIT 1`).Scan(&snapshotID, newJSONScanner(&legacy))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read snapshot for cycle migration: %w", err)
	}
	if err == nil {
		if err := s.importSnapshotCycle(ctx, snapshotID, legacy); err != nil {
			return err
		}
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, snapshotCycleMigrationVersion, now()); err != nil {
		return fmt.Errorf("record snapshot cycle migration: %w", err)
	}
	return nil
}

func (s *Store) importSnapshotCycle(ctx context.Context, snapshotID int64, legacy snapshot.Snapshot) error {
	observation := snapshot.Observation{
		SchemaVersion: legacy.SchemaVersion, CollectedAt: legacy.CollectedAt, RepositorySource: legacy.RepositorySource,
		Repositories: legacy.Repositories, Workflows: legacy.DisabledWorkflows, FailedRuns: legacy.FailedRuns,
		InProgressRuns: legacy.InProgressRuns, WorkflowFilenameDrift: legacy.WorkflowFilenameDrift,
		PullRequests: legacy.PullRequests, TestingIssues: legacy.TestingIssues, ConfigErrors: legacy.ConfigErrors,
	}
	observationReference, err := s.SaveDocument(ctx, "observation", fmt.Sprintf("snapshot-migration:%d", snapshotID), observation)
	if err != nil {
		return fmt.Errorf("migrate snapshot observation: %w", err)
	}
	classificationReferences := make([]string, 0, len(legacy.Classifications))
	for index, item := range legacy.Classifications {
		reference, err := s.SaveDocument(ctx, "classification", fmt.Sprintf("snapshot-migration:%d:%d", snapshotID, index), item)
		if err != nil {
			return fmt.Errorf("migrate snapshot classification: %w", err)
		}
		classificationReferences = append(classificationReferences, reference)
	}
	cycleID, err := s.BeginCycle(ctx, legacy.CollectedAt)
	if err != nil {
		return fmt.Errorf("migrate snapshot cycle: %w", err)
	}
	for _, item := range legacy.Actions {
		contents, err := json.Marshal(item)
		if err != nil {
			return fmt.Errorf("encode migrated snapshot action: %w", err)
		}
		record := map[string]any{}
		if err := json.Unmarshal(contents, &record); err != nil {
			return fmt.Errorf("decode migrated snapshot action: %w", err)
		}
		record["cycle_id"] = cycleID
		if _, err := s.AppendAudit(ctx, record); err != nil {
			return fmt.Errorf("migrate snapshot action: %w", err)
		}
	}
	_, err = s.CompleteCycle(ctx, CycleCompletion{
		CycleID: cycleID, CollectedAt: legacy.CollectedAt, ObservationReference: observationReference,
		ClassificationReferences: classificationReferences,
	})
	return err
}

func sortSnapshotClassifications(value *snapshot.Snapshot) {
	sort.Slice(value.Classifications, func(i, j int) bool {
		return value.Classifications[i].Repository+value.Classifications[i].RunURL < value.Classifications[j].Repository+value.Classifications[j].RunURL
	})
}
