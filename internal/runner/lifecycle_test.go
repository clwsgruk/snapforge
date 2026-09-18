package runner

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestServeHTTPReturnsListenerFailureBeforeCancellation(t *testing.T) {
	listener := runnerTestListener(t)
	if err := listener.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	result := make(chan error, 1)
	go func() { result <- serveHTTP(ctx, &http.Server{}, listener, time.Second) }()

	if err := awaitRunnerResult(t, result); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("serveHTTP error = %v, want net.ErrClosed", err)
	}

	if ctx.Err() != nil {
		t.Fatalf("caller context ended: %v", ctx.Err())
	}
}

func TestServeHTTPWaitsForActiveRequestDuringGracefulShutdown(t *testing.T) {
	listener := runnerTestListener(t)
	started := make(chan struct{})

	release := make(chan struct{})
	defer close(release)

	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release

		_, _ = io.WriteString(w, "finished")
	})}
	shutdownStarted := make(chan struct{})

	server.RegisterOnShutdown(func() { close(shutdownStarted) })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	result := make(chan error, 1)
	go func() { result <- serveHTTP(ctx, server, listener, 5*time.Second) }()

	requestResult := make(chan error, 1)

	go func() {
		response, err := http.Get("http://" + listener.Addr().String())
		if err == nil {
			_, readErr := io.ReadAll(response.Body)
			err = errors.Join(readErr, response.Body.Close())
		}

		requestResult <- err
	}()

	awaitRunnerSignal(t, started)
	cancel()
	awaitRunnerSignal(t, shutdownStarted)

	select {
	case err := <-result:
		t.Fatalf("returned before active request finished: %v", err)
	default:
	}

	release <- struct{}{}

	if err := awaitRunnerResult(t, result); err != nil {
		t.Fatalf("graceful shutdown: %v", err)
	}

	if err := awaitRunnerResult(t, requestResult); err != nil {
		t.Fatalf("active request: %v", err)
	}
}

func TestServeHTTPDeadlineClosesActiveRequest(t *testing.T) {
	listener := runnerTestListener(t)
	started := make(chan struct{})
	requestCanceled := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(requestCanceled)
	})}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	result := make(chan error, 1)
	go func() { result <- serveHTTP(ctx, server, listener, 0) }()

	requestResult := make(chan error, 1)

	go func() {
		response, err := http.Get("http://" + listener.Addr().String())
		if response != nil {
			err = errors.Join(err, response.Body.Close())
		}

		requestResult <- err
	}()

	awaitRunnerSignal(t, started)
	cancel()

	if err := awaitRunnerResult(t, result); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown error = %v, want deadline exceeded", err)
	}

	awaitRunnerSignal(t, requestCanceled)

	if err := awaitRunnerResult(t, requestResult); err == nil {
		t.Fatal("active request succeeded after forced connection close")
	}
}

func runnerTestListener(t *testing.T) net.Listener {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for runner test: %v", err)
	}

	t.Cleanup(func() { _ = listener.Close() })

	return listener
}

func awaitRunnerSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()

	select {
	case <-signal:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for runner lifecycle signal")
	}
}

func awaitRunnerResult(t *testing.T, result <-chan error) error {
	t.Helper()

	select {
	case err := <-result:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for runner lifecycle result")

		return nil
	}
}
