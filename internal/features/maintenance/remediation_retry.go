package maintenance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

var (
	errInvalidRemediationRetry = errors.New("only failed validation or a failed runner retry can be retried")
	errRetryFindingClosed      = errors.New("the remediation finding is no longer open")
	errRetryProposalActive     = errors.New("a remediation proposal is already active for this finding")
	errRetryGuidanceTooLong    = errors.New("retry guidance exceeds 4000 characters")
	errRetryEvidenceMissing    = errors.New("the last patch or validation evidence is unavailable")
	errRetryToolsUnavailable   = errors.New("remediation tools are unavailable")
)

func shortExecutionHash(id string) string {
	sum := sha256.Sum256([]byte(id))

	return hex.EncodeToString(sum[:8])
}

func remediationRetryID(sourceID string) string {
	return "remediate-retry:" + shortExecutionHash(sourceID)
}

// RetryRemediation starts one linked, idempotent remediation batch after failed
// validation or a runner failure on a retry. Each eligible retry can continue.
func (s *Service) RetryRemediation(sourceID, guidance, actor string) (string, error) {
	if strings.TrimSpace(actor) == "" {
		return "", errMissingRerunActor
	}

	if len([]rune(guidance)) > 4000 {
		return "", errRetryGuidanceTooLong
	}

	source, err := s.engine.Detail(sourceID)
	if err != nil {
		return "", err
	}

	if !retryableRemediation(source) {
		return "", errInvalidRemediationRetry
	}

	retryID := remediationRetryID(sourceID)
	if _, err := s.engine.Detail(retryID); err == nil {
		return retryID, nil
	}

	if !s.currentConfig().WritesEnabled {
		return "", errWritesDisabled
	}

	if len(s.remediators) == 0 || s.validators == nil || s.artifacts == nil || s.stager == nil {
		return "", errRetryToolsUnavailable
	}

	ctx := s.engine.Context()

	finding, err := s.store.Finding(ctx, source.FindingID)
	if err != nil {
		return "", fmt.Errorf("load remediation finding: %w", err)
	}

	if finding.Status != harness.FindingOpen || finding.Repository != source.Repository {
		return "", errRetryFindingClosed
	}

	_, active, err := s.store.ActiveProposalForFinding(ctx, finding.ID)
	if err != nil {
		return "", err
	}

	if active {
		return "", errRetryProposalActive
	}

	origin := source
	for origin.RetryOf != "" {
		origin, err = s.engine.Detail(origin.RetryOf)
		if err != nil {
			return "", fmt.Errorf("load original remediation: %w", err)
		}
	}

	classification, required, workflowPath, err := s.retryClassification(ctx, origin, finding.ID)
	if err != nil {
		return "", err
	}

	if err = s.validators.Preflight(ctx, required); err != nil {
		return "", fmt.Errorf("retry validation preflight: %w", err)
	}

	evidenceSource := source
	for evidenceSource.Status == "failed" {
		evidenceSource, err = s.engine.Detail(evidenceSource.RetryOf)
		if err != nil {
			return "", fmt.Errorf("load previous validation evidence: %w", err)
		}
	}

	feedback, err := s.retryEvidence(ctx, evidenceSource)
	if err != nil {
		return "", err
	}

	attributes, err := execution.Attributes(finding.Repository, "remediation", finding.ID)
	if err != nil {
		return "", err
	}

	attributes[execution.RetryOfAttribute] = sourceID
	input := remediationInput{
		Finding: finding, Classification: classification, RequiredValidators: required,
		WorkflowPath: workflowPath, Attempt: 1, RetryOf: sourceID,
		Guidance: feedback + "\nOperator guidance:\n" + strings.TrimSpace(guidance),
	}

	handle, err := dbos.RunWorkflow(ctx, s.remediationWorkflow, input,
		dbos.WithWorkflowID(retryID), dbos.WithWorkflowAttributes(attributes))
	if err != nil {
		return "", fmt.Errorf("start remediation retry: %w", err)
	}

	_, err = s.store.AppendActionEvent(ctx, state.ActionEvent{
		EventKey: "retry-remediation:" + sourceID, Action: "retry-remediation",
		ActorType: state.ActionActorOperator, ActorIdentity: actor,
		ExecutionID: handle.GetWorkflowID(), Repository: finding.Repository,
	})
	if err != nil {
		return "", fmt.Errorf("record remediation retry: %w", err)
	}

	return handle.GetWorkflowID(), nil
}

func retryableRemediation(source execution.Detail) bool {
	if source.Kind != "remediation" || source.FindingID == "" {
		return false
	}

	if source.Status == "succeeded" && source.Outcome == "validation-failed" {
		return true
	}

	if source.Status != "failed" || source.RetryOf == "" || !strings.Contains(source.Error, "maintenance runner request failed") {
		return false
	}

	for _, step := range source.Steps {
		if strings.HasPrefix(step.Name, "stage-remediation-") {
			return false
		}
	}

	return true
}

func (s *Service) retryClassification(ctx context.Context, origin execution.Detail, findingID string) (harness.Classification, []string, string, error) {
	if origin.ParentID == "" {
		return harness.Classification{}, nil, "", errInvalidRemediationRetry
	}

	findingRun, err := s.engine.Detail(origin.ParentID)
	if err != nil {
		return harness.Classification{}, nil, "", fmt.Errorf("load finding execution: %w", err)
	}

	var assessment struct {
		Signal struct {
			Validation []string `json:"Validation"`
		} `json:"signal"`
		WorkflowPath string `json:"workflow_path"`
	}

	found := false

	for _, step := range findingRun.Steps {
		if step.Name == "classify-finding" {
			if err = json.Unmarshal(step.Output, &assessment); err != nil {
				return harness.Classification{}, nil, "", fmt.Errorf("read classification evidence: %w", err)
			}

			found = true

			break
		}
	}

	if !found {
		return harness.Classification{}, nil, "", errInvalidRemediationRetry
	}

	classifications, err := s.store.Classifications(ctx, findingID, 500)
	if err != nil {
		return harness.Classification{}, nil, "", err
	}

	wantID := strings.TrimPrefix(origin.ID, remediationExecutionID(findingID, ""))
	for _, classification := range classifications {
		if safe(classification.ID) == wantID && classification.Authoritative && classification.Disposition == harness.NonTransient {
			return classification, assessment.Signal.Validation, assessment.WorkflowPath, nil
		}
	}

	return harness.Classification{}, nil, "", errInvalidRemediationRetry
}

func (s *Service) retryEvidence(ctx context.Context, source execution.Detail) (string, error) {
	var (
		patch    artifact.Record
		manifest artifact.Record
	)

	for _, step := range source.Steps {
		if strings.HasPrefix(step.Name, "persist-agent-artifacts-") {
			var records agentArtifactRecords
			if json.Unmarshal(step.Output, &records) == nil && records.Patch.Reference != "" {
				patch = records.Patch
			}
		}

		if strings.HasPrefix(step.Name, "persist-validation-") {
			var record artifact.Record
			if json.Unmarshal(step.Output, &record) == nil && record.Reference != "" {
				manifest = record
			}
		}
	}

	if patch.Reference == "" || manifest.Reference == "" {
		return "", errRetryEvidenceMissing
	}

	patchText, err := s.readRetryArtifact(ctx, patch.Reference, 256<<10)
	if err != nil {
		return "", fmt.Errorf("read previous patch: %w", err)
	}

	manifestText, err := s.readRetryArtifact(ctx, manifest.Reference, 1<<20)
	if err != nil {
		return "", fmt.Errorf("read previous validation: %w", err)
	}

	var results []validation.Result
	if err = json.Unmarshal([]byte(manifestText), &results); err != nil {
		return "", fmt.Errorf("decode previous validation: %w", err)
	}

	var feedback strings.Builder
	feedback.WriteString("Continue the previous repair against the current repository base. The prior patch is reference material; produce a complete new patch and preserve the original fix. Do not weaken validation.\n")

	for _, result := range results {
		if result.Status == "passed" {
			continue
		}

		fmt.Fprintf(&feedback, "Validator %s: %s\n%s\n", result.ValidatorID, result.Status, result.Diagnostic)

		for _, command := range result.Commands {
			if command.ExitCode == 0 || command.LogPath == "" {
				continue
			}

			logText, readErr := s.readRetryLogTail(ctx, command.LogPath)
			if readErr != nil {
				return "", fmt.Errorf("read previous validator log: %w", readErr)
			}

			fmt.Fprintf(&feedback, "Failed command %s (exit %d), final log excerpt:\n%s\n", command.Name, command.ExitCode, logText)
		}
	}

	fmt.Fprintf(&feedback, "Previous complete patch (%s):\n%s\n", patch.Reference, patchText)

	return feedback.String(), nil
}

func (s *Service) readRetryArtifact(ctx context.Context, reference string, limit int64) (string, error) {
	file, _, err := s.artifacts.Open(ctx, reference)
	if err != nil {
		return "", err
	}

	contents, readErr := io.ReadAll(io.LimitReader(file, limit+1))

	closeErr := file.Close()
	if err = errors.Join(readErr, closeErr); err != nil {
		return "", err
	}

	if int64(len(contents)) > limit {
		return "", errFeedbackPatchTooLarge
	}

	return string(contents), nil
}

func (s *Service) readRetryLogTail(ctx context.Context, reference string) (string, error) {
	file, _, err := s.artifacts.Open(ctx, reference)
	if err != nil {
		return "", err
	}

	info, statErr := file.Stat()
	if statErr != nil {
		return "", errors.Join(statErr, file.Close())
	}

	_, seekErr := file.Seek(max(0, info.Size()-(16<<10)), io.SeekStart)
	if seekErr != nil {
		return "", errors.Join(seekErr, file.Close())
	}

	contents, readErr := io.ReadAll(io.LimitReader(file, 16<<10))
	if err = errors.Join(readErr, file.Close()); err != nil {
		return "", err
	}

	return string(contents), nil
}
