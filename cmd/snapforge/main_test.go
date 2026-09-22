package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/agent"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/spf13/cobra"
)

func TestHelpAndSubcommandHelp(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"collect", "--help"}, {"run-summary", "--help"}, {"serve", "--help"}} {
		runErr := run(args)
		if runErr != nil {
			t.Fatalf("%v: %v", args, runErr)
		}
	}
}

func TestHealthcheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	t.Setenv("SNAPFORGE_HEALTH_URL", "://invalid")

	runErr := run([]string{"--state-dir", t.TempDir(), "healthcheck", "--url", server.URL})
	if runErr != nil {
		t.Fatalf("run(healthcheck) failed: %v", runErr)
	}
}

func TestCommandReadsViperConfigFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	path := filepath.Join(t.TempDir(), "monitor.yaml")

	writeFileErr := os.WriteFile(path, []byte("state-dir: "+t.TempDir()+"\nhealth-url: "+server.URL+"\n"), 0o600)
	if writeFileErr != nil {
		t.Fatalf("write config: %v", writeFileErr)
	}

	runErr := run([]string{"--config", path, "healthcheck"})
	if runErr != nil {
		t.Fatalf("run(configured healthcheck) failed: %v", runErr)
	}
}

func TestConfigFileIsParsedStrictly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "monitor.yaml")

	writeFileErr := os.WriteFile(path, []byte(`
state-dir: /tmp/snapcrafters-test
scheduler-enabled: false
`), 0o600)
	if writeFileErr != nil {
		t.Fatalf("write config: %v", writeFileErr)
	}

	configured, err := newConfigLoader().load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	if configured.StateDir != "/tmp/snapcrafters-test" || configured.SchedulerEnabled {
		t.Fatalf("unexpected config: %#v", configured)
	}

	t.Setenv("SNAPFORGE_TOKENATOR_REPOSITORY", "example/tokenator")

	configured, err = newConfigLoader().load(path)
	if err != nil {
		t.Fatalf("reload config with environment: %v", err)
	}

	if configured.TokenatorRepository != "example/tokenator" {
		t.Fatalf("environment must override config file, got %q", configured.TokenatorRepository)
	}

	writeFileErr2 := os.WriteFile(path, []byte("unknown-setting: true\n"), 0o600)
	if writeFileErr2 != nil {
		t.Fatalf("write invalid config: %v", writeFileErr2)
	}

	_, loadErr := newConfigLoader().load(path)
	if loadErr == nil {
		t.Fatal("unknown configuration key should fail")
	}
}

func TestConfigUsesCurrentEnvironmentNames(t *testing.T) {
	t.Setenv("SNAPFORGE_STATE_DIR", "/tmp/from-environment")
	t.Setenv("SNAPFORGE_TOKENATOR_REPOSITORY", "example/tokenator")

	configured, err := newConfigLoader().load("")
	if err != nil {
		t.Fatalf("load environment config: %v", err)
	}

	if configured.StateDir != "/tmp/from-environment" || configured.TokenatorRepository != "example/tokenator" {
		t.Fatalf("environment was not loaded: %#v", configured)
	}
}

func TestAgentEnvironmentKeysUseEnvironmentCase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "monitor.yaml")

	writeFileErr := os.WriteFile(path, []byte(`
agent-profiles:
  - name: codex
    environment:
      codex_model: gpt-5.6-sol
`), 0o600)
	if writeFileErr != nil {
		t.Fatalf("write config: %v", writeFileErr)
	}

	configured, err := newConfigLoader().load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	if len(configured.AgentProfiles) != 1 || configured.AgentProfiles[0].Environment["CODEX_MODEL"] != "gpt-5.6-sol" {
		t.Fatalf("agent environment=%v", configured.AgentProfiles)
	}
}

func TestCodexProfileDefaultsModelWithoutChangingOtherProfiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "monitor.yaml")
	if err := os.WriteFile(path, []byte(`
agent-profiles:
  - name: codex
    environment:
      OTHER: unchanged
  - name: other
    environment: {}
`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	configured, err := newConfigLoader().load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	if got := configured.AgentProfiles[0].Environment["CODEX_MODEL"]; got != defaultCodexModel {
		t.Errorf("codex model = %q, want %q", got, defaultCodexModel)
	}

	if got := configured.AgentProfiles[0].Environment["OTHER"]; got != "unchanged" {
		t.Errorf("other codex environment = %q, want unchanged", got)
	}

	if _, exists := configured.AgentProfiles[1].Environment["CODEX_MODEL"]; exists {
		t.Error("non-Codex profile gained a model")
	}
}

func TestLegacyEnvironmentNamesAreIgnored(t *testing.T) {
	t.Setenv("SNAPCRAFTERS_TOKENATOR_REPO", "legacy/tokenator")

	configured, err := newConfigLoader().load("")
	if err != nil {
		t.Fatalf("load environment config: %v", err)
	}

	if configured.TokenatorRepository != "snapcrafters/tokenator" {
		t.Fatalf("legacy environment changed repository to %q", configured.TokenatorRepository)
	}
}

func TestExampleConfigIsValidAndReadOnly(t *testing.T) {
	configured, err := newConfigLoader().load(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatalf("load example config: %v", err)
	}

	if configured.WriteActions {
		t.Fatal("example configuration must keep writes disabled")
	}
}

func TestRunnerPreflightDoesNotOpenApplicationDatabase(t *testing.T) {
	stateDir := t.TempDir()
	root := newRootCommand()

	setErr := root.PersistentFlags().Set("state-dir", stateDir)
	if setErr != nil {
		t.Fatalf("set state directory: %v", setErr)
	}

	var runnerCommand *cobra.Command

	for _, command := range root.Commands() {
		if command.Name() == "runner" {
			runnerCommand = command

			break
		}
	}

	if runnerCommand == nil {
		t.Fatal("runner command was not registered")
	}

	persistentPreRunEErr := root.PersistentPreRunE(runnerCommand, nil)
	if persistentPreRunEErr != nil {
		t.Fatalf("runner preflight: %v", persistentPreRunEErr)
	}

	_, statErr := os.Stat(filepath.Join(stateDir, "monitor.db"))
	if !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("runner preflight created application database: %v", statErr)
	}
}

func TestEffectiveConfigurationIsPersistedForDashboard(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("SNAPFORGE_NOTIFICATION_USER", "current-operator")

	loader := newConfigLoader()

	configured, err := loader.load("")
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}

	configured, err = loader.prepareState(configured, stateDir, true)
	if err != nil {
		t.Fatalf("persist database configuration: %v", err)
	}

	store, err := state.New(stateDir)
	if err != nil {
		t.Fatalf("open state store: %v", err)
	}

	defer func() { _ = store.Close() }()

	stored, err := store.Configuration(t.Context())
	if err != nil {
		t.Fatalf("read database configuration: %v", err)
	}

	if configured.NotificationUser != "current-operator" || string(stored["notification-user"]) != `"current-operator"` {
		t.Fatalf("effective=%q stored=%s", configured.NotificationUser, stored["notification-user"])
	}
}

func TestEffectiveConfigurationPublishesSafeAgentProfile(t *testing.T) {
	configured := settings{AgentProfiles: []agent.Profile{{
		Name: "codex", Image: "localhost/codex@sha256:abc", Command: []string{"--run"},
		Capabilities: []agent.Purpose{agent.Classify, agent.Remediate},
		Credentials:  []agent.CredentialMount{{Source: "/secret/auth.json", Target: "/run/auth.json"}},
		Environment:  map[string]string{"CODEX_MODEL": "gpt-5.6-sol", "API_KEY": "secret"},
		Network:      "slirp4netns", CPUs: "4", Memory: "8g", PIDs: 512, Timeout: 45 * time.Minute,
	}}}

	values := configured.configuration()
	if values["agent-profile-1-name"] != "codex" || values["agent-profile-1-model"] != "gpt-5.6-sol" ||
		values["agent-profile-1-capabilities"] != "classify, remediate" || values["agent-profile-1-read-only-auth-mounts"] != 1 {
		t.Fatalf("agent profile was not published: %v", values)
	}

	encoded := fmt.Sprint(values)
	if strings.Contains(encoded, "/secret/auth.json") || strings.Contains(encoded, "API_KEY") || strings.Contains(encoded, "secret") {
		t.Fatalf("sensitive agent profile data was published: %v", values)
	}
}

func TestCurrentConfigurationRoundTripsWithoutOverrides(t *testing.T) {
	configured, err := newConfigLoader().load("")
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}

	resolved, err := configured.withConfiguration(configured.configuration())
	if err != nil {
		t.Fatalf("resolve current configuration: %v", err)
	}

	if resolved.ValidationTimeout != configured.ValidationTimeout || resolved.RepositoryConcurrency != configured.RepositoryConcurrency {
		t.Fatalf("resolved settings = %+v, want validation timeout %s and concurrency %d", resolved, configured.ValidationTimeout, configured.RepositoryConcurrency)
	}
}

func TestStoredConfigurationIsNotImported(t *testing.T) {
	stateDir := t.TempDir()

	store, err := state.New(stateDir)
	if err != nil {
		t.Fatalf("open state store: %v", err)
	}

	saveConfigurationErr := store.SaveConfiguration(t.Context(), map[string]any{"notification-user": "old-operator"})
	if saveConfigurationErr != nil {
		t.Fatalf("seed stored configuration: %v", saveConfigurationErr)
	}

	closeErr := store.Close()
	if closeErr != nil {
		t.Fatalf("close state store: %v", closeErr)
	}

	loader := newConfigLoader()

	configured, err := loader.load("")
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}

	configured, err = loader.prepareState(configured, stateDir, true)
	if err != nil {
		t.Fatalf("prepare state: %v", err)
	}

	if configured.NotificationUser != "jnsgruk" {
		t.Fatalf("stored configuration was imported: %q", configured.NotificationUser)
	}
}

func TestCobraRejectsInvalidArgumentsWithUsageExitCode(t *testing.T) {
	for _, args := range [][]string{{"collect", "unexpected"}, {"collect", "--runs-per-repo", "0"}, {"run", "--state-dir="}} {
		err := run(args)

		var exitError interface{ ExitCode() int }
		if !errors.As(err, &exitError) || exitError.ExitCode() != 2 {
			t.Fatalf("%v: expected usage exit code 2, got %v", args, err)
		}
	}
}

func TestServeUntilCanceledWaitsForShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	handlerStarted := make(chan struct{})
	handlerRelease := make(chan struct{})
	server := &http.Server{
		Handler: http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			close(handlerStarted)
			<-handlerRelease
			writer.WriteHeader(http.StatusNoContent)
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- serveUntilCanceled(ctx, server, listener, time.Second) }()

	responseDone := make(chan struct{})

	go func() {
		response, requestErr := http.Get("http://" + listener.Addr().String())
		if requestErr == nil {
			_ = response.Body.Close() // The helper goroutine has no test-safe error channel.
		}

		close(responseDone)
	}()

	<-handlerStarted
	cancel()

	select {
	case err := <-done:
		t.Fatalf("server returned before active request drained: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	close(handlerRelease)

	operationErr := <-done
	if operationErr != nil {
		t.Fatalf("serveUntilCanceled() failed: %v", operationErr)
	}

	<-responseDone
}

func TestServeUntilCanceledForcesCloseAfterDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		close(started)
		<-request.Context().Done()
	})}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- serveUntilCanceled(ctx, server, listener, time.Millisecond) }()
	go func() {
		response, requestErr := http.Get("http://" + listener.Addr().String())
		if requestErr == nil {
			_ = response.Body.Close() // The helper goroutine has no test-safe error channel.
		}
	}()

	<-started
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err=%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not force-close after the shutdown deadline")
	}
}
