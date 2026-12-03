package ledger

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

var (
	quarantineActor      = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})(?:\[bot\])?$`)
	quarantineWorkflow   = regexp.MustCompile(`^[A-Za-z0-9_.-]+\.ya?ml$`)
	quarantineRepository = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
)

// QuarantineInput identifies a bad artifact or event without trusting its
// unvalidated text or paths. Reason is always republished through Diagnostic.
type QuarantineInput struct {
	ArtifactID  int64
	EventID     string
	OperationID string
	Kind        operation.Kind
	Run         *operation.Run
	Actor       string
	OccurredAt  time.Time
	Reason      string
}

func quarantineExists(dashboard databranch.Dashboard, input QuarantineInput) bool {
	id := quarantineEventID(input)
	for _, entry := range dashboard.Quarantined {
		if entry.EventID == id && entry.ArtifactID == input.ArtifactID {
			return true
		}
	}

	return false
}

func (r *reduction) recordQuarantine(input QuarantineInput, payloadDigest string) error {
	if quarantineExists(r.state.Dashboard, input) {
		return nil
	}

	id := quarantineEventID(input)

	reason := operation.Diagnostic(input.Reason)
	if reason == "" {
		reason = "artifact or event rejected"
	}

	if payloadDigest == "" {
		payloadDigest = quarantineDigest(id, reason)
	}

	actor := input.Actor
	if !quarantineActor.MatchString(actor) {
		actor = "github-actions[bot]"
	}

	operationID := input.OperationID
	if !recordComponent.MatchString(operationID) {
		operationID = ""
	}

	entry := databranch.AuditEntry{
		EventID: id, RecordedAt: r.now, OperationID: operationID, Kind: input.Kind,
		Action: "quarantined", Actor: actor, Status: operation.StatusFailed,
		Outcome: operation.OutcomeWorkerError, Reason: reason,
	}

	var publicRun *operation.Run

	if input.Run != nil && quarantineRepository.MatchString(input.Run.Repository) && quarantineWorkflow.MatchString(input.Run.Workflow) && input.Run.ID > 0 && input.Run.Attempt > 0 {
		run := *input.Run
		publicRun = &run
		entry.Run = &run
		entry.URL = fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/%d", run.Repository, run.ID, run.Attempt)
	}

	record := databranch.AuditRecord{SchemaVersion: databranch.RecordSchemaVersion, EventID: id, PayloadDigest: payloadDigest, Accepted: false, Entry: entry}
	r.state.Dashboard.Audit = append(r.state.Dashboard.Audit, entry)

	claimedEventID := ""
	if input.ArtifactID > 0 && recordComponent.MatchString(input.EventID) && input.EventID != id {
		claimedEventID = input.EventID
	}

	r.state.Dashboard.Quarantined = append(r.state.Dashboard.Quarantined, databranch.QuarantineEntry{
		ArtifactID: input.ArtifactID, EventID: id, ClaimedEventID: claimedEventID, OperationID: operationID,
		Run: publicRun, Reason: reason, RecordedAt: r.now,
	})

	return putNewRecord(r.changes, quarantineRecordPath(input), record)
}

func quarantineRecordPath(input QuarantineInput) string {
	if input.ArtifactID > 0 {
		return fmt.Sprintf("publication/quarantine/artifact-%d.json", input.ArtifactID)
	}

	return "publication/quarantine/event-" + quarantineEventID(input) + ".json"
}

func putNewRecord(changes map[string]Record, path string, value any) error {
	encoded, err := databranch.EncodeRecord(value)
	if err != nil {
		return err
	}

	if existing, ok := changes[path]; ok {
		if bytes.Equal(existing.Content, encoded) {
			return nil
		}

		return fmt.Errorf("%w: quarantine %s would overwrite a receipt", ErrEventConflict, path)
	}

	changes[path] = Record{Path: path, Content: encoded}

	return nil
}

func quarantineEventID(input QuarantineInput) string {
	if input.ArtifactID > 0 {
		return fmt.Sprintf("artifact-%d", input.ArtifactID)
	}

	if recordComponent.MatchString(input.EventID) {
		return input.EventID
	}

	return "quarantine-" + quarantineDigest(input.EventID, input.Reason)[len("sha256:"):len("sha256:")+16]
}

func quarantineDigest(parts ...string) string {
	hash := sha256.New()
	for _, part := range parts {
		_, _ = hash.Write([]byte{0})
		_, _ = hash.Write([]byte(part))
	}

	return "sha256:" + hex.EncodeToString(hash.Sum(nil))
}
