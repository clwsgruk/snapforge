package main

import (
	"errors"
	"io"
	"testing"

	"github.com/clwsgruk/snapforge/internal/ledger"
)

var errTestFactory = errors.New("test factory stop")

func TestBootstrapUsesOnlyExplicitPublisherToken(t *testing.T) {
	t.Setenv("SNAPFORGE_PUBLISHER_TOKEN", "app-installation-token")
	t.Setenv("GITHUB_TOKEN", "ordinary-workflow-token")

	var captured ledger.GitAPIOptions

	command := newRootCommandWithAPI(func(options ledger.GitAPIOptions) (*ledger.GitAPI, error) {
		captured = options

		return nil, errTestFactory
	})
	command.SetArgs([]string{"state", "bootstrap", "--controller-repository", "owner/controller", "--api-url", "https://api.example.test"})
	command.SetOut(io.Discard)
	command.SetErr(io.Discard)

	if err := command.Execute(); !errors.Is(err, errTestFactory) {
		t.Fatalf("publish error = %v, want test factory stop", err)
	}

	if captured.Token != "app-installation-token" || captured.Repository != "owner/controller" || captured.BaseURL != "https://api.example.test" {
		t.Fatalf("factory options = %+v", captured)
	}
}

func TestBootstrapRejectsMissingOrNonAppToken(t *testing.T) {
	t.Setenv("SNAPFORGE_PUBLISHER_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "ordinary-workflow-token")

	called := false
	command := newRootCommandWithAPI(func(ledger.GitAPIOptions) (*ledger.GitAPI, error) {
		called = true

		return nil, errTestFactory
	})
	command.SetArgs([]string{"state", "bootstrap"})
	command.SetOut(io.Discard)
	command.SetErr(io.Discard)

	if err := command.Execute(); !errors.Is(err, errPublisherToken) {
		t.Fatalf("publish error = %v, want errPublisherToken", err)
	}

	if called {
		t.Fatal("publish consulted GitHub without the publisher App token")
	}
}
