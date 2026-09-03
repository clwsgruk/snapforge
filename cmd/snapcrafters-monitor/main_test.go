package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/clwsgruk/snapcrafters-monitor/internal/state"
	"github.com/spf13/cobra"
)

func TestHelpAndSubcommandHelp(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"collect", "--help"}, {"run-summary", "--help"}, {"serve", "--help"}} {
		if err := run(args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
}

func TestHealthcheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	t.Setenv("SNAPCRAFTERS_MONITOR_HEALTH_URL", "://invalid")
	if err := run([]string{"--state-dir", t.TempDir(), "healthcheck", "--url", server.URL}); err != nil {
		t.Fatalf("run(healthcheck) failed: %v", err)
	}
}

func TestCommandReadsViperConfigFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "monitor.yaml")
	if err := os.WriteFile(path, []byte("state-dir: "+t.TempDir()+"\nhealth-url: "+server.URL+"\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if err := run([]string{"--config", path, "healthcheck"}); err != nil {
		t.Fatalf("run(configured healthcheck) failed: %v", err)
	}
}

func TestConfigFileIsParsedStrictly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "monitor.yaml")
	if err := os.WriteFile(path, []byte(`
state-dir: /tmp/snapcrafters-test
interval: 30m
scheduler-enabled: false
model: test-model
`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	configured, err := newConfigLoader().load(path)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if configured.StateDir != "/tmp/snapcrafters-test" || configured.Interval != 30*time.Minute || configured.SchedulerEnabled || configured.Model != "test-model" {
		t.Fatalf("unexpected config: %#v", configured)
	}
	t.Setenv("SNAPCRAFTERS_MONITOR_CODEX_MODEL", "environment-model")
	configured, err = newConfigLoader().load(path)
	if err != nil {
		t.Fatalf("reload config with environment: %v", err)
	}
	if configured.Model != "environment-model" {
		t.Fatalf("environment must override config file, got %q", configured.Model)
	}

	if err := os.WriteFile(path, []byte("unknown-setting: true\n"), 0o600); err != nil {
		t.Fatalf("write invalid config: %v", err)
	}
	if _, err := newConfigLoader().load(path); err == nil {
		t.Fatal("unknown configuration key should fail")
	}
}

func TestConfigUsesExistingEnvironmentContract(t *testing.T) {
	t.Setenv("SNAPCRAFTERS_MONITOR_STATE_DIR", "/tmp/from-environment")
	t.Setenv("SNAPCRAFTERS_TOKENATOR_REPO", "example/tokenator")
	t.Setenv("SNAPCRAFTERS_MONITOR_INTERVAL", "15m")
	configured, err := newConfigLoader().load("")
	if err != nil {
		t.Fatalf("load environment config: %v", err)
	}
	if configured.StateDir != "/tmp/from-environment" || configured.TokenatorRepository != "example/tokenator" || configured.Interval != 15*time.Minute {
		t.Fatalf("environment was not loaded: %#v", configured)
	}
}

func TestLegacyClassifierTimeoutEnvironmentUpdatesAllCommands(t *testing.T) {
	t.Setenv("SNAPCRAFTERS_CLASSIFIER_TIMEOUT_SECONDS", "45")
	configured, err := newConfigLoader().load("")
	if err != nil {
		t.Fatalf("load legacy timeout config: %v", err)
	}
	if configured.ClassifierTimeout != 45*time.Second {
		t.Fatalf("classifier timeout=%s", configured.ClassifierTimeout)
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
	if err := root.PersistentFlags().Set("state-dir", stateDir); err != nil {
		t.Fatalf("set state directory: %v", err)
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
	if err := root.PersistentPreRunE(runnerCommand, nil); err != nil {
		t.Fatalf("runner preflight: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "monitor.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("runner preflight created application database: %v", err)
	}
}

func TestDatabaseConfigurationPersistsAndEnvironmentOverrides(t *testing.T) {
	stateDir := t.TempDir()
	loader := newConfigLoader()
	configured, err := loader.load("")
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	_, err = loader.loadDatabase(configured, stateDir, true)
	if err != nil {
		t.Fatalf("seed database configuration: %v", err)
	}
	store, err := state.New(stateDir)
	if err != nil {
		t.Fatalf("open state store: %v", err)
	}
	if err := store.SaveConfiguration(t.Context(), map[string]any{"model": "database-model"}); err != nil {
		t.Fatalf("update database model: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close state store: %v", err)
	}

	loader = newConfigLoader()
	configured, err = loader.load("")
	if err != nil {
		t.Fatalf("reload defaults: %v", err)
	}
	configured, err = loader.loadDatabase(configured, stateDir, true)
	if err != nil {
		t.Fatalf("load database configuration: %v", err)
	}
	if configured.Model != "database-model" {
		t.Fatalf("model=%q, want database-model", configured.Model)
	}

	t.Setenv("SNAPCRAFTERS_MONITOR_CODEX_MODEL", "environment-model")
	loader = newConfigLoader()
	configured, err = loader.load("")
	if err != nil {
		t.Fatalf("load environment settings: %v", err)
	}
	configured, err = loader.loadDatabase(configured, stateDir, true)
	if err != nil {
		t.Fatalf("merge environment settings: %v", err)
	}
	if configured.Model != "environment-model" {
		t.Fatalf("model=%q, want environment-model", configured.Model)
	}
}

func TestCobraRejectsInvalidArgumentsWithUsageExitCode(t *testing.T) {
	for _, args := range [][]string{{"collect", "unexpected"}, {"collect", "--runs-per-repo", "0"}, {"serve", "--interval", "0s"}, {"run", "--state-dir="}} {
		err := run(args)
		var exitError interface{ ExitCode() int }
		if !errors.As(err, &exitError) || exitError.ExitCode() != 2 {
			t.Fatalf("%v: expected usage exit code 2, got %v", args, err)
		}
	}
}

func TestWaitForScheduler(t *testing.T) {
	if err := waitForScheduler(nil, 0); err != nil {
		t.Fatalf("waitForScheduler(nil) failed: %v", err)
	}
	done := make(chan struct{})
	close(done)
	if err := waitForScheduler(done, time.Second); err != nil {
		t.Fatalf("waitForScheduler(closed) failed: %v", err)
	}
	if err := waitForScheduler(make(chan struct{}), 0); err == nil {
		t.Fatal("expected shutdown deadline error")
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
	if err := <-done; err != nil {
		t.Fatalf("serveUntilCanceled() failed: %v", err)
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
