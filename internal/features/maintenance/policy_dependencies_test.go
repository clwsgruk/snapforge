package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/features/validation"
)

var (
	errPagesStatusUnavailable = errors.New("GitHub Pages status unavailable")
	errUnexpectedMutation     = errors.New("unexpected mutation")
	errUnexpectedStaging      = errors.New("unexpected staging")
	errUnexpectedPRSubmission = errors.New("unexpected PR submission")
)

type policyGateway struct {
	fakeGateway
	statuses   []string
	conclusion string
	posts      atomic.Int32
	checks     atomic.Int32
}

func (g *policyGateway) Get(_ context.Context, path string, target any) error {
	if strings.Contains(path, "/pages/deployments/") {
		index := int(g.checks.Add(1)) - 1
		if len(g.statuses) == 0 {
			return errPagesStatusUnavailable
		}

		payload, err := json.Marshal(map[string]string{"status": g.statuses[min(index, len(g.statuses)-1)]})
		if err != nil {
			return err
		}

		return json.Unmarshal(payload, target)
	}

	conclusion := g.conclusion
	if conclusion == "" {
		conclusion = "failure"
	}

	payload, err := json.Marshal(map[string]any{
		"run_attempt": 1,
		"head_sha":    "original",
		"status":      "completed",
		"conclusion":  conclusion,
	})
	if err != nil {
		return err
	}

	return json.Unmarshal(payload, target)
}

func (g *policyGateway) Do(_ context.Context, method, path string, _ any) error {
	if method != "POST" || !strings.HasSuffix(path, "/rerun-failed-jobs") {
		return fmt.Errorf("%w %s %s", errUnexpectedMutation, method, path)
	}

	g.posts.Add(1)

	return nil
}

type policyRemediator struct {
	calls atomic.Int32
	root  string
}

func (*policyRemediator) ID() string { return "agent-spy" }

func (*policyRemediator) Matches(remediation.Input) bool { return true }

func (r *policyRemediator) Remediate(context.Context, remediation.Input) (remediation.Result, error) {
	r.calls.Add(1)
	path := filepath.Join(r.root, "agent.log")

	writeFileErr := os.WriteFile(path, []byte("No source change required."), 0o640)
	if writeFileErr != nil {
		return remediation.Result{}, writeFileErr
	}

	return remediation.Result{
		LogPath:         path,
		OutputDirectory: r.root,
	}, nil
}

type policyStager struct{}

func (policyStager) CurrentBase(context.Context, string) (string, string, error) {
	return "main", "original", nil
}

func (policyStager) Stage(context.Context, remediation.StageInput) (remediation.StageResult, error) {
	return remediation.StageResult{}, errUnexpectedStaging
}

func (policyStager) Submit(context.Context, remediation.SubmitInput) (string, error) {
	return "", errUnexpectedPRSubmission
}

type policyValidator struct {
	id        string
	preflight error
}

func (v policyValidator) ID() string { return v.id }

func (v policyValidator) Preflight(context.Context) error { return v.preflight }

func (v policyValidator) Validate(context.Context, validation.Input) (validation.Result, error) {
	return validation.Result{
		ValidatorID: v.id,
		Status:      "passed",
	}, nil
}
