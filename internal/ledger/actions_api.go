package ledger

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

const maxEnvelopeArtifactBytes = 2 << 20

var errArtifactTooLarge = errors.New("envelope artifact exceeds the size limit")

// ActionsRun is independently verified workflow-run and attempt metadata.
type ActionsRun struct {
	Repository        string
	Workflow          string
	Path              string
	ID                int64
	Attempt           int
	LatestAttempt     int
	Event             string
	HeadRepository    string
	HeadBranch        string
	HeadSHA           string
	Actor             string
	ActorID           int64
	TriggeringActor   string
	TriggeringActorID int64
	DisplayTitle      string
	Status            string
	Conclusion        string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type actionsRunResponse struct {
	ID           int64  `json:"id"`
	RunAttempt   int    `json:"run_attempt"`
	Path         string `json:"path"`
	Event        string `json:"event"`
	HeadBranch   string `json:"head_branch"`
	HeadSHA      string `json:"head_sha"`
	DisplayTitle string `json:"display_title"`
	Status       string `json:"status"`
	Conclusion   string `json:"conclusion"`
	Actor        struct {
		Login string `json:"login"`
		ID    int64  `json:"id"`
	} `json:"actor"`
	TriggeringActor struct {
		Login string `json:"login"`
		ID    int64  `json:"id"`
	} `json:"triggering_actor"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	HeadRepository struct {
		FullName string `json:"full_name"`
	} `json:"head_repository"`
}

func (a *GitAPI) workflowRun(ctx context.Context, runID int64, attempt int) (ActionsRun, error) {
	path := fmt.Sprintf("%s%d", a.repoPath("/actions/runs/"), runID)
	if attempt > 0 {
		path = fmt.Sprintf("%s/attempts/%d", path, attempt)
	}

	var response actionsRunResponse
	if err := a.do(ctx, http.MethodGet, path, nil, &response); err != nil {
		return ActionsRun{}, err
	}

	run := ActionsRun{
		Repository: a.repository, Workflow: workflowBase(response.Path), Path: response.Path, ID: response.ID,
		Attempt: response.RunAttempt, LatestAttempt: response.RunAttempt,
		Event: response.Event, HeadRepository: response.HeadRepository.FullName,
		HeadBranch: response.HeadBranch, HeadSHA: response.HeadSHA,
		Actor: response.Actor.Login, ActorID: response.Actor.ID,
		TriggeringActor: response.TriggeringActor.Login, TriggeringActorID: response.TriggeringActor.ID,
		DisplayTitle: response.DisplayTitle, Status: response.Status, Conclusion: response.Conclusion, CreatedAt: response.CreatedAt, UpdatedAt: response.UpdatedAt,
	}
	if run.ID == 0 {
		run.ID = runID
	}

	if run.Attempt == 0 {
		run.Attempt = attempt
	}

	run.LatestAttempt = max(run.LatestAttempt, run.Attempt)

	return run, nil
}

// verifyRunBeforeAttempt verifies stable provenance before resolving an
// attempt. Automatic effects authenticate the triggering actor on the exact
// attempt, since the latest trigger can belong to an unrelated rerun.
func (a *GitAPI) verifyRunBeforeAttempt(ctx context.Context, run ActionsRun, compared map[string]bool) error {
	if run.Workflow == operation.AutomaticEffectWorkflow || run.Workflow == operation.ClassificationWorkflow {
		run.TriggeringActor, run.TriggeringActorID = run.Actor, run.ActorID
	}

	return a.verifyRunCached(ctx, run, compared)
}

func (a *GitAPI) verifyRunCached(ctx context.Context, run ActionsRun, compared map[string]bool) error {
	kind, err := kindForWorkflow(run.Workflow)
	if err != nil {
		return err
	}

	if !allowedRunEvent(kind, run.Event) {
		return fmt.Errorf("%w: %s run has event %q", ErrArtifactBinding, kind, run.Event)
	}

	if run.Repository != a.repository || run.HeadRepository != a.repository || run.HeadBranch != "gha" {
		return fmt.Errorf("%w: run head must be %s at gha", ErrArtifactBinding, a.repository)
	}

	if run.TriggeringActor == "" || run.TriggeringActorID <= 0 {
		return fmt.Errorf("%w: run triggering_actor lacks login or id", ErrArtifactBinding)
	}

	if (run.Workflow == operation.AutomaticEffectWorkflow || run.Workflow == operation.ClassificationWorkflow) && !automaticEffectActor(run) {
		return fmt.Errorf("%w: automatic effect requires the controller's Actions bot", ErrArtifactBinding)
	}

	if kind == operation.KindDecision || (kind == operation.KindApply && run.Workflow != operation.AutomaticEffectWorkflow) {
		if run.TriggeringActor != "snapforge-operator[bot]" || run.TriggeringActorID != 363122711 || !strings.HasSuffix(run.TriggeringActor, "[bot]") {
			return fmt.Errorf("%w: %s run triggering_actor is %q (%d)", ErrArtifactBinding, kind, run.TriggeringActor, run.TriggeringActorID)
		}
	}

	return a.verifyReachableHead(ctx, run.HeadSHA, compared)
}

func (a *GitAPI) verifyReachableHead(ctx context.Context, sha string, compared map[string]bool) error {
	if sha == "" {
		return fmt.Errorf("%w: run has no head SHA", ErrArtifactBinding)
	}

	if compared[sha] {
		return nil
	}

	var comparison struct {
		Status string `json:"status"`
	}

	path := a.repoPath("/compare/gha...") + url.PathEscape(sha) + "?per_page=1"
	if err := a.do(ctx, http.MethodGet, path, nil, &comparison); err != nil {
		return err
	}

	if comparison.Status != "behind" && comparison.Status != "identical" {
		return fmt.Errorf("%w: head SHA is not reachable from gha (compare status %s)", ErrArtifactBinding, comparison.Status)
	}

	if compared != nil {
		compared[sha] = true
	}

	return nil
}

func allowedRunEvent(kind operation.Kind, event string) bool {
	if event == "workflow_call" || event == "workflow_dispatch" {
		return true
	}

	return event == "schedule" && (kind == operation.KindScan || kind == operation.KindSweep || kind == operation.KindMeasure)
}

func kindForWorkflow(workflow string) (operation.Kind, error) {
	kind, ok := operation.KindForProducerWorkflow(workflow)
	if !ok {
		return "", fmt.Errorf("%w: unsupported producer workflow %q", ErrArtifactBinding, workflow)
	}

	return kind, nil
}

func workflowBase(path string) string {
	for len(path) > 0 && path[len(path)-1] == '/' {
		path = path[:len(path)-1]
	}

	for index := len(path) - 1; index >= 0; index-- {
		if path[index] == '/' {
			return path[index+1:]
		}
	}

	return path
}

type actionsArtifact struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Expired     bool      `json:"expired"`
	CreatedAt   time.Time `json:"created_at"`
	WorkflowRun struct {
		ID int64 `json:"id"`
	} `json:"workflow_run"`
}

func (a *GitAPI) listArtifacts(ctx context.Context, page int) ([]actionsArtifact, bool, error) {
	var response struct {
		Artifacts []actionsArtifact `json:"artifacts"`
	}

	path := fmt.Sprintf("%s?per_page=100&page=%d", a.repoPath("/actions/artifacts"), page)
	if err := a.do(ctx, http.MethodGet, path, nil, &response); err != nil {
		return nil, false, err
	}

	return response.Artifacts, len(response.Artifacts) == 100, nil
}

func (a *GitAPI) downloadArtifact(ctx context.Context, artifactID int64) ([]byte, error) {
	return a.downloadBoundedArtifact(ctx, artifactID, maxEnvelopeArtifactBytes)
}

func (a *GitAPI) downloadBoundedArtifact(ctx context.Context, artifactID int64, limit int64) ([]byte, error) {
	path := fmt.Sprintf("%s%d/zip", a.repoPath("/actions/artifacts/"), artifactID)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL+path, nil)
	if err != nil {
		return nil, err
	}

	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("Authorization", "Bearer "+a.token)
	request.Header.Set("X-Github-Api-Version", "2022-11-28")
	request.Header.Set("User-Agent", "snapforge-publisher")

	response, err := a.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }() // The body is fully consumed or discarded below.

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 32<<10))

		return nil, &APIError{Method: http.MethodGet, Path: path, StatusCode: response.StatusCode}
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}

	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: %d bytes", errArtifactTooLarge, maxEnvelopeArtifactBytes)
	}

	return data, nil
}

func runEnvelopeAttempt(event operation.Envelope) int {
	if event.Kind == operation.KindSweep && event.RecordedBy != nil {
		return event.RecordedBy.Attempt
	}

	if event.Run != nil {
		return event.Run.Attempt
	}

	return 0
}

func expectedForRun(run ActionsRun) (operation.Expected, error) {
	kind, err := kindForWorkflow(run.Workflow)
	if err != nil {
		return operation.Expected{}, err
	}

	expected := operation.Expected{
		Kind: kind, StepOutcome: operation.StepFailure, OccurredAt: run.UpdatedAt,
		Run: operation.Run{Repository: run.Repository, Workflow: run.Workflow, ID: run.ID, Attempt: run.Attempt},
	}
	if run.Workflow == operation.AutomaticEffectWorkflow {
		if !automaticEffectActor(run) {
			return operation.Expected{}, fmt.Errorf("%w: automatic effect requires the controller's Actions bot", ErrArtifactBinding)
		}

		binding, err := operation.ParseAutomaticEffectRunName(run.DisplayTitle)
		if err != nil {
			return operation.Expected{}, fmt.Errorf("%w: %w", ErrArtifactBinding, err)
		}

		expected.OperationID, expected.RequestID = binding.OperationID, binding.RequestID
		expected.Subject, expected.Lineage, expected.IntentDigest = binding.Subject, binding.Lineage, binding.IntentDigest

		return expected, nil
	}

	if kind == operation.KindScan || kind == operation.KindMeasure {
		expected.OperationID = fmt.Sprintf("op-%s-%d", kind, run.ID)

		if operatorScan(run) {
			binding, err := operation.ParseRunName(run.DisplayTitle, kind)
			if err != nil {
				return operation.Expected{}, fmt.Errorf("%w: %w", ErrArtifactBinding, err)
			}

			expected.RequestID = binding.RequestID
		}

		return expected, nil
	}

	if kind == operation.KindSweep {
		recordedBy := expected.Run
		expected.RecordedBy = &recordedBy
	}

	binding, err := operation.ParseRunName(run.DisplayTitle, kind)
	if err != nil {
		return operation.Expected{}, fmt.Errorf("%w: %w", ErrArtifactBinding, err)
	}

	if kind == operation.KindDecision || kind == operation.KindApply {
		id, err := operation.IDForRequest(kind, binding.RequestID)
		if err != nil || id != binding.OperationID {
			return operation.Expected{}, fmt.Errorf("%w: run name has a nondeterministic request operation ID", ErrArtifactBinding)
		}
	}

	if kind == operation.KindClassify && !automaticEffectActor(run) {
		return operation.Expected{}, fmt.Errorf("%w: classification requires the controller's Actions bot", ErrArtifactBinding)
	}

	if kind == operation.KindRepair && operation.UsesAutomaticRepairNamespace(binding.OperationID) &&
		(binding.OperationID != operation.AutomaticRepairID(binding.Subject.Repository, binding.Subject.FindingID) ||
			binding.RequestID != "" || binding.Lineage != (operation.Lineage{}) || binding.RepairIteration != 0 ||
			run.TriggeringActor != operation.AutomaticRepairActor || run.TriggeringActorID != operation.AutomaticRepairActorID) {
		return operation.Expected{}, fmt.Errorf("%w: automatic repair run has no authenticated reservation binding", ErrArtifactBinding)
	}

	expected.OperationID = binding.OperationID
	expected.RepairIteration = binding.RepairIteration
	expected.Subject = binding.Subject
	expected.Lineage = binding.Lineage
	expected.RequestID = binding.RequestID
	expected.IntentDigest = binding.IntentDigest

	return expected, nil
}

func automaticEffectActor(run ActionsRun) bool {
	return run.Event == "workflow_dispatch" && run.Actor == operation.AutomaticRepairActor && run.ActorID == operation.AutomaticRepairActorID &&
		run.TriggeringActor == operation.AutomaticRepairActor && run.TriggeringActorID == operation.AutomaticRepairActorID
}

func sameRun(left, right operation.Run) bool {
	return sameWorkflowRun(left, right) && left.Attempt == right.Attempt
}

func sameWorkflowRun(left, right operation.Run) bool {
	return left.Repository == right.Repository && left.Workflow == right.Workflow && left.ID == right.ID
}

func sameOptionalRun(left, right *operation.Run) bool {
	if left == nil || right == nil {
		return left == right
	}

	return sameRun(*left, *right)
}

func expectedRunWorkflow(kind operation.Kind, workflow string) (string, error) {
	expectedKind, err := kindForWorkflow(workflow)
	if err != nil || expectedKind != kind {
		return "", fmt.Errorf("%w: %s operation cannot originate from %s", ErrArtifactBinding, kind, workflow)
	}

	return workflow, nil
}

// expectedForEnvelopeRun binds a reusable apply job to its authenticated
// operator decision workflow run, which owns the artifact in the Actions API.
func expectedForEnvelopeRun(run ActionsRun, kind operation.Kind) (operation.Expected, error) {
	expected, err := expectedForRun(run)
	if err != nil || run.Workflow != "decision.yml" || kind != operation.KindApply {
		return expected, err
	}

	id, err := operation.IDForRequest(operation.KindApply, expected.RequestID)
	if err != nil {
		return operation.Expected{}, fmt.Errorf("%w: apply operation ID: %w", ErrArtifactBinding, err)
	}

	expected.OperationID = id
	expected.Kind = operation.KindApply

	return expected, nil
}
