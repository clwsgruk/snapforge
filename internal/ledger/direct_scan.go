package ledger

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type scanCoverage struct {
	ID         string
	Run        operation.Run
	OccurredAt time.Time
}

func (a *GitAPI) checkDirectInventory(ctx context.Context, head Head, runID int64, scan operation.ScanResult) (bool, error) {
	if scan.Inventory.Digest == "" {
		return false, nil
	}

	path := databranch.ScanInventoryPath(runID)

	data, err := a.fileAtPath(ctx, path, head.CommitSHA)
	if isStatus(err, http.StatusNotFound) {
		return true, nil
	}

	if err != nil {
		return false, err
	}

	pin, err := databranch.DecodeScanInventory(data, runID)
	if err != nil {
		return false, fmt.Errorf("decode pinned scan inventory: %w", err)
	}

	if pin.Inventory.Digest != scan.Inventory.Digest || pin.Inventory.Source != scan.Inventory.Source ||
		!pin.Inventory.FetchedAt.Equal(scan.Inventory.FetchedAt) || !slices.Equal(pin.Repositories, scan.ExpectedRepositories) {
		return false, fmt.Errorf("%w: scan %s inventory changed across attempts", ErrEventConflict, scan.ID)
	}

	return false, nil
}

func (r *reduction) applyDirectScan(result directResult, pinInventory bool) error {
	event := result.event
	scan := event.ScanResult

	if err := r.storeDirectScan(result, pinInventory); err != nil {
		return err
	}

	if !r.projectDirectCoverage(event) {
		return nil
	}

	coverage := scanCoverage{ID: scan.ID, Run: *event.Run, OccurredAt: event.OccurredAt}
	for _, repository := range result.repositories {
		if err := r.mergeRepository(coverage, repository); err != nil {
			return err
		}
	}

	if err := r.reserveDirectClassifications(coverage, result.repositories); err != nil {
		return err
	}

	r.projectScanActions()
	r.projectOperatorControls()

	return nil
}

func (r *reduction) storeDirectScan(result directResult, pinInventory bool) error {
	run, scan := result.event.Run, result.event.ScanResult
	if pinInventory {
		pin := databranch.ScanInventoryPin{RunID: run.ID, Inventory: scan.Inventory, Repositories: scan.ExpectedRepositories}

		data, err := pin.Encode()
		if err != nil {
			return err
		}

		path := databranch.ScanInventoryPath(run.ID)
		r.changes[path] = Record{Path: path, Content: data}
	}

	manifest := databranch.ScanEnvelopePath(run.ID, run.Attempt)
	r.changes[manifest] = Record{Path: manifest, Content: result.scanEnvelope}
	bundle := databranch.ScanObservationsPath(run.ID, run.Attempt)
	r.changes[bundle] = Record{Path: bundle, Content: result.observations, Binary: true}

	return nil
}

func (r *reduction) projectDirectCoverage(event operation.Envelope) bool {
	scan := event.ScanResult

	dashboard := &r.state.Dashboard
	if current := dashboard.LastScan; current != nil && (event.OccurredAt.Before(current.CompletedAt) ||
		(scan.Inventory.Digest != "" && scan.Inventory.FetchedAt.Before(current.StartedAt) && scan.ID != current.ID)) {
		return false
	}

	projected := &databranch.Scan{
		ID: scan.ID, OperationID: event.OperationID, Status: databranch.ScanFailed, Outcome: event.Outcome,
		Reason: event.Reason, Trigger: "workflow", Run: *event.Run, StartedAt: scan.Inventory.FetchedAt, CompletedAt: event.OccurredAt,
		Inventory: databranch.Inventory{
			Source: scan.Inventory.Source, FetchedAt: scan.Inventory.FetchedAt,
			Digest: scan.Inventory.Digest, Repositories: len(scan.ExpectedRepositories),
		},
		ReturnedRepositories: len(scan.Repositories),
	}

	if projected.StartedAt.IsZero() {
		projected.StartedAt = event.OccurredAt
	}

	if strings.HasPrefix(projected.Inventory.Source, "https://") {
		projected.Inventory.URL = projected.Inventory.Source
	}

	switch event.Outcome {
	case operation.OutcomeCompleted:
		projected.Status = databranch.ScanComplete
	case operation.OutcomeScanIncomplete:
		projected.Status = databranch.ScanIncomplete
	}

	dashboard.LastScan = projected

	if projected.Status == databranch.ScanFailed {
		return true
	}

	r.markDirectRepositoryCoverage(scan, projected)

	dashboard.LastCompletedScanAt = event.OccurredAt
	dashboard.InventoryDigest = scan.Inventory.Digest
	dashboard.Observations.Repositories = unionStrings(dashboard.Observations.Repositories, scan.ExpectedRepositories)
	dashboard.Observations.RepositorySource = scan.Inventory.Source

	return true
}

func (r *reduction) markDirectRepositoryCoverage(scan *operation.ScanResult, projected *databranch.Scan) {
	returned := make(map[string]bool, len(scan.Repositories))
	for _, ref := range scan.Repositories {
		returned[ref.Repository] = ref.Complete
		if ref.Complete {
			projected.CompleteRepositories++
		}
	}

	for _, repository := range scan.ExpectedRepositories {
		complete, found := returned[repository]
		if !found {
			projected.MissingRepositories = append(projected.MissingRepositories, repository)
		}

		if !complete {
			entry, _ := r.repositoryCoverage(repository)
			entry.Repository, entry.Stale = repository, true
			r.storeRepositoryCoverage(entry)
		}
	}
}
