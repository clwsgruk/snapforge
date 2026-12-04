package ledger

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/clwsgruk/snapforge/internal/operation"
)

// ErrArtifactBinding reports an upload that does not match its trusted producer.
var ErrArtifactBinding = errors.New("result artifact origin binding failed")

var errArtifactShape = errors.New("unexpected result artifact shape")

const maxEnvelopeArtifactBytes = 2 << 20

var errArtifactTooLarge = errors.New("envelope artifact exceeds the size limit")

// ActionsRun is independently verified workflow-run and attempt metadata.
type ActionsRun struct {
	CreatedAt         time.Time
	Repository        string
	Workflow          string
	Path              string
	ID                int64
	Attempt           int
	Event             string
	HeadRepository    string
	HeadBranch        string
	HeadSHA           string
	Actor             string
	ActorID           int64
	TriggeringActor   string
	TriggeringActorID int64
	Status            string
	Conclusion        string
}

type actionsRunResponse struct {
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	ID         int64     `json:"id"`
	RunAttempt int       `json:"run_attempt"`
	Path       string    `json:"path"`
	Event      string    `json:"event"`
	HeadBranch string    `json:"head_branch"`
	HeadSHA    string    `json:"head_sha"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion"`
	Actor      struct {
		Login string `json:"login"`
		ID    int64  `json:"id"`
	} `json:"actor"`
	TriggeringActor struct {
		Login string `json:"login"`
		ID    int64  `json:"id"`
	} `json:"triggering_actor"`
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
		Attempt: response.RunAttempt,
		Event:   response.Event, HeadRepository: response.HeadRepository.FullName,
		HeadBranch: response.HeadBranch, HeadSHA: response.HeadSHA,
		Actor: response.Actor.Login, ActorID: response.Actor.ID,
		TriggeringActor: response.TriggeringActor.Login, TriggeringActorID: response.TriggeringActor.ID,
		Status: response.Status, Conclusion: response.Conclusion, CreatedAt: response.CreatedAt,
	}
	if run.ID == 0 {
		run.ID = runID
	}

	if run.Attempt == 0 {
		run.Attempt = attempt
	}

	return run, nil
}

func (a *GitAPI) verifyReachableHead(ctx context.Context, sha string) error {
	if sha == "" {
		return fmt.Errorf("%w: run has no head SHA", ErrArtifactBinding)
	}

	var comparison struct {
		Status string `json:"status"`
	}

	path := a.repoPath("/compare/"+operation.ControllerBranch+"...") + url.PathEscape(sha) + "?per_page=1"
	if err := a.do(ctx, http.MethodGet, path, nil, &comparison); err != nil {
		return err
	}

	if comparison.Status != "behind" && comparison.Status != "identical" {
		return fmt.Errorf("%w: head SHA is not reachable from %s (compare status %s)", ErrArtifactBinding, operation.ControllerBranch, comparison.Status)
	}

	return nil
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
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Expired     bool   `json:"expired"`
	WorkflowRun struct {
		ID int64 `json:"id"`
	} `json:"workflow_run"`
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
		return nil, fmt.Errorf("%w: %d bytes", errArtifactTooLarge, limit)
	}

	return data, nil
}

func sameRun(left, right operation.Run) bool {
	return sameWorkflowRun(left, right) && left.Attempt == right.Attempt
}

func sameWorkflowRun(left, right operation.Run) bool {
	return left.Repository == right.Repository && left.Workflow == right.Workflow && left.ID == right.ID
}
