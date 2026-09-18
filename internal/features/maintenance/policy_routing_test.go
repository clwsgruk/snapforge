package maintenance

import (
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/remediation"
	"github.com/clwsgruk/snapforge/internal/features/validation"
	"github.com/clwsgruk/snapforge/internal/state"
)

var errMissingActionlint = errors.New("required runner tool is missing: actionlint")

type policyEnvironmentConfig struct {
	writesEnabled bool
	validator     policyValidator
	statuses      []string
	conclusion    string
}

type policyEnvironment struct {
	store      *state.Store
	engine     *execution.Engine
	service    *Service
	gateway    *policyGateway
	classifier *unexpectedClassifier
	remediator *policyRemediator
}

type policyEffects struct {
	posts   int32
	checks  int32
	repairs int32
}

func newPolicyEnvironment(t *testing.T, config policyEnvironmentConfig) policyEnvironment {
	t.Helper()
	root := t.TempDir()

	store, err := state.New(root)
	if err != nil {
		t.Fatalf("open policy state: %v", err)
	}

	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close policy state: %v", err)
		}
	})
	engine := newTestEngine(t, execution.Config{
		DatabasePath:       store.Path(),
		ApplicationVersion: "policy-test",
	})

	artifacts, err := artifact.New(filepath.Join(root, "artifacts"), store, 1<<20)
	if err != nil {
		t.Fatalf("create policy artifacts: %v", err)
	}

	validator := config.validator
	if validator.id == "" {
		validator.id = "snapcraft-native-lxd"
	}

	validators, err := validation.New(validator)
	if err != nil {
		t.Fatalf("create policy validators: %v", err)
	}

	gateway := &policyGateway{statuses: config.statuses, conclusion: config.conclusion}
	classifier := &unexpectedClassifier{}
	remediator := &policyRemediator{root: root}

	service, err := New(Config{
		WritesEnabled:     config.writesEnabled,
		NotificationUser:  "operator",
		AgentClassifier:   classifier,
		PagesPollInterval: time.Millisecond,
		Remediators:       []remediation.Remediator{remediator},
		Validators:        validators,
		Artifacts:         artifacts,
		Stager:            policyStager{},
	}, Dependencies{
		Engine:  engine,
		Store:   store,
		Gateway: gateway,
		Logger:  slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("create policy service: %v", err)
	}

	if err := engine.Launch(); err != nil {
		t.Fatalf("launch policy engine: %v", err)
	}

	return policyEnvironment{
		store:      store,
		engine:     engine,
		service:    service,
		gateway:    gateway,
		classifier: classifier,
		remediator: remediator,
	}
}
