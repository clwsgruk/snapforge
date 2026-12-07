package repair

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type sessionReader interface {
	RawContentsBounded(context.Context, string, string, string, int64) ([]byte, error)
}

// Admission has already resolved the verdict. Session results give the repair
// agent the diagnosis for each failed job without granting it routing authority.
func addClassifierDiagnosis(ctx context.Context, client sessionReader, revision databranch.Revision, request *Request) error {
	if request.Classification.ClassifierID != operation.ClassifierAgentID {
		return nil
	}

	owners := revision.Dashboard.Operations

	index := slices.IndexFunc(owners, func(op databranch.Operation) bool {
		return diagnosisOwner(op, request.Finding, request.Classification)
	})
	if index < 0 {
		return nil
	}

	owner := owners[index]
	for _, file := range owner.PublicEvidence {
		if file.Ref.Kind != operation.PublicEvidenceSession {
			continue
		}

		line, err := readDiagnosis(ctx, client, request.Run.Repository, revision.SHA, owner.ID, file)
		if err != nil {
			return err
		}

		if line != "" {
			request.Classification.Evidence = append(request.Classification.Evidence, line)
		}
	}

	return nil
}

func diagnosisOwner(op databranch.Operation, finding observation.Finding, assessment observation.Classification) bool {
	verdict := op.ClassificationResult
	if op.Kind != operation.KindClassify || op.Outcome != operation.OutcomeCompleted || verdict == nil ||
		op.Subject.Repository != finding.Repository || op.Subject.FindingID != finding.ID ||
		verdict.Disposition != assessment.Disposition || verdict.Confidence != assessment.Confidence {
		return false
	}

	source := verdict.Source

	run := observation.WorkflowRun{Repository: finding.Repository, ID: source.RunID, Attempt: source.RunAttempt}
	if run.AttemptURL() != finding.SourceURL || source.ClassificationID(finding.Repository) != op.ID {
		return false
	}

	if slices.Contains(assessment.Evidence, databranch.OperationPath(op.ID)) {
		return true
	}

	// Older projections lack the classifier record path. Only use an exact observation match.
	return source.MatchesFinding(finding)
}

func readDiagnosis(ctx context.Context, reader sessionReader, repo, sha, id string, file databranch.PublicEvidence) (string, error) {
	if file.Validate() != nil || !file.Ref.ForOperation(operation.KindClassify) {
		return "", ErrInvalidReservation
	}

	path := databranch.EvidencePath(id, file.EventID, file.Member)

	data, err := reader.RawContentsBounded(ctx, repo, path, sha, int64(file.Ref.Size))
	if err != nil {
		return "", fmt.Errorf("read classifier session %s: %w", file.Ref.Name, err)
	}

	if len(data) != file.Ref.Size || operation.PayloadDigest(data) != file.Ref.Digest || !operation.PublicSessionSafe(data) {
		return "", fmt.Errorf("%w: invalid classifier session %s", ErrInvalidReservation, file.Ref.Name)
	}

	var session operation.AgentSession
	if err := json.Unmarshal(data, &session); err != nil {
		return "", err
	}

	if session.Status != "completed" || session.Result == "" {
		return "", nil
	}

	return operation.Diagnostic(file.Ref.Name + "\n" + session.Result), nil
}
