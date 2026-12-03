package ledger

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type scanInventoryPin struct {
	Inventory    operation.ScanInventory `json:"inventory"`
	Repositories []string                `json:"repositories"`
}

func directScanPath(id string) string { return "scans/" + id + "/result" }

func (a *GitAPI) checkDirectInventory(ctx context.Context, head Head, scan operation.ScanResult) (bool, error) {
	path := directScanPath(scan.ID) + "/inventory.json"

	data, err := a.fileAtPath(ctx, path, head.CommitSHA)
	if isStatus(err, http.StatusNotFound) {
		return true, nil
	}

	if err != nil {
		return false, err
	}

	var pin scanInventoryPin
	if err := databranch.DecodeRecord(data, &pin); err != nil {
		return false, fmt.Errorf("decode pinned scan inventory: %w", err)
	}

	if scan.Inventory.Digest != "" && (pin.Inventory.Digest != scan.Inventory.Digest || pin.Inventory.Source != scan.Inventory.Source ||
		!pin.Inventory.FetchedAt.Equal(scan.Inventory.FetchedAt) || !slices.Equal(pin.Repositories, scan.ExpectedRepositories)) {
		return false, fmt.Errorf("%w: scan %s inventory changed across attempts", ErrEventConflict, scan.ID)
	}

	return false, nil
}

func (r *reduction) applyDirectScan(event operation.Envelope, results []scanRepositoryResult, pinInventory bool) error {
	scan := event.ScanResult

	prefix := fmt.Sprintf("%s/attempt-%d/", directScanPath(scan.ID), event.Run.Attempt)
	if err := r.storeDirectScan(event, prefix, results, pinInventory); err != nil {
		return err
	}

	if !r.projectDirectCoverage(event) {
		return nil
	}

	coverage := ScanCoverageAttempt{OperationID: event.OperationID, Run: *event.Run, OccurredAt: event.OccurredAt, Scan: operation.Scan{ID: scan.ID}}
	for _, repository := range results {
		if err := r.mergeRepository(coverage, repository.result); err != nil {
			return err
		}
	}

	if err := r.reserveDirectClassifications(coverage, results); err != nil {
		return err
	}

	r.projectScanActions()
	r.projectOperatorControls()

	return nil
}

func (r *reduction) storeDirectScan(event operation.Envelope, prefix string, results []scanRepositoryResult, pinInventory bool) error {
	scan := event.ScanResult

	pin := scanInventoryPin{Inventory: scan.Inventory, Repositories: scan.ExpectedRepositories}
	if pinInventory {
		if err := putRecord(r.changes, directScanPath(scan.ID)+"/inventory.json", pin); err != nil {
			return err
		}
	}

	if err := putRecord(r.changes, prefix+"envelope.json", event); err != nil {
		return err
	}

	for i, ref := range scan.Repositories {
		path := prefix + ref.Path()
		r.changes[path] = Record{Path: path, Content: results[i].bytes}
	}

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
	if dashboard.Settings == nil {
		dashboard.Settings = make(map[string]json.RawMessage)
	}

	dashboard.Settings["monitor_workflow"] = json.RawMessage(`"monitor.yaml"`)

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
