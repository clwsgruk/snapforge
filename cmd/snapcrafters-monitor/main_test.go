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
	if err := run([]string{"healthcheck", "--url", server.URL}); err != nil {
		t.Fatal(err)
	}
}

func TestCommandReadsViperConfigFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "monitor.yaml")
	if err := os.WriteFile(path, []byte("health-url: "+server.URL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--config", path, "healthcheck"}); err != nil {
		t.Fatal(err)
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
		t.Fatal(err)
	}
	configured, err := newConfigLoader().load(path)
	if err != nil {
		t.Fatal(err)
	}
	if configured.StateDir != "/tmp/snapcrafters-test" || configured.Interval != 30*time.Minute || configured.SchedulerEnabled || configured.Model != "test-model" {
		t.Fatalf("unexpected config: %#v", configured)
	}
	t.Setenv("SNAPCRAFTERS_MONITOR_CODEX_MODEL", "environment-model")
	configured, err = newConfigLoader().load(path)
	if err != nil {
		t.Fatal(err)
	}
	if configured.Model != "environment-model" {
		t.Fatalf("environment must override config file, got %q", configured.Model)
	}

	if err := os.WriteFile(path, []byte("unknown-setting: true\n"), 0o600); err != nil {
		t.Fatal(err)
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
		t.Fatal(err)
	}
	if configured.StateDir != "/tmp/from-environment" || configured.TokenatorRepository != "example/tokenator" || configured.Interval != 15*time.Minute {
		t.Fatalf("environment was not loaded: %#v", configured)
	}
}

func TestLegacyClassifierTimeoutEnvironmentUpdatesAllCommands(t *testing.T) {
	t.Setenv("SNAPCRAFTERS_CLASSIFIER_TIMEOUT_SECONDS", "45")
	configured, err := newConfigLoader().load("")
	if err != nil {
		t.Fatal(err)
	}
	if configured.ClassifierTimeout != 45*time.Second {
		t.Fatalf("classifier timeout=%s", configured.ClassifierTimeout)
	}
}

func TestExampleConfigIsValidAndReadOnly(t *testing.T) {
	configured, err := newConfigLoader().load(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if configured.WriteActions {
		t.Fatal("example configuration must keep writes disabled")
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
		t.Fatal(err)
	}
	done := make(chan struct{})
	close(done)
	if err := waitForScheduler(done, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := waitForScheduler(make(chan struct{}), 0); err == nil {
		t.Fatal("expected shutdown deadline error")
	}
}

func TestServeUntilCanceledWaitsForShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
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
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- serveUntilCanceled(ctx, server, listener, time.Second) }()
	responseDone := make(chan struct{})
	go func() {
		response, requestErr := http.Get("http://" + listener.Addr().String())
		if requestErr == nil {
			_ = response.Body.Close()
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
		t.Fatal(err)
	}
	<-responseDone
}

func TestServeUntilCanceledForcesCloseAfterDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		close(started)
		<-request.Context().Done()
	})}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- serveUntilCanceled(ctx, server, listener, time.Millisecond) }()
	go func() {
		response, requestErr := http.Get("http://" + listener.Addr().String())
		if requestErr == nil {
			_ = response.Body.Close()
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
