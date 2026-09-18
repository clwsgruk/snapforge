package runner

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestServeHTTPReturnsListenerFailureBeforeCancellation(t *testing.T) {
	listener := runnerTestListener(t)
	if err := listener.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}

	workers := startRunnerServer(t, &http.Server{}, listener, time.Second, func() {})
	result := workers.result

	if err := awaitRunnerResult(t, result); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("serveHTTP error = %v, want net.ErrClosed", err)
	}

	if workers.context.Err() != nil {
		t.Fatalf("caller context ended: %v", workers.context.Err())
	}
}

func TestServeHTTPWaitsForActiveRequestDuringGracefulShutdown(t *testing.T) {
	listener := runnerTestListener(t)
	started := make(chan struct{})

	release := make(chan struct{})
	releaseRequest := sync.OnceFunc(func() { close(release) })

	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release

		_, _ = io.WriteString(w, "finished")
	})}
	shutdownStarted := make(chan struct{})

	server.RegisterOnShutdown(func() { close(shutdownStarted) })

	workers := startRunnerServer(t, server, listener, 5*time.Second, releaseRequest)
	result := workers.result
	requestResult := workers.startRequest(t, listener)

	awaitRunnerSignal(t, started)
	workers.cancel()
	awaitRunnerSignal(t, shutdownStarted)

	select {
	case err := <-result:
		t.Fatalf("returned before active request finished: %v", err)
	default:
	}

	releaseRequest()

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

	workers := startRunnerServer(t, server, listener, 0, func() {})
	result := workers.result
	requestResult := workers.startRequest(t, listener)

	awaitRunnerSignal(t, started)
	workers.cancel()

	if err := awaitRunnerResult(t, result); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown error = %v, want deadline exceeded", err)
	}

	awaitRunnerSignal(t, requestCanceled)

	if err := awaitRunnerResult(t, requestResult); err == nil {
		t.Fatal("active request succeeded after forced connection close")
	}
}

// runnerWorkers owns both serving and client goroutines, including early test
// failures. Done signals remain available after assertions consume results.
type runnerWorkers struct {
	context        context.Context
	cancel         context.CancelFunc
	requestContext context.Context
	cancelRequest  context.CancelFunc
	result         <-chan error
	done           []<-chan struct{}
}

func startRunnerServer(t *testing.T, server *http.Server, listener net.Listener, timeout time.Duration, release func()) *runnerWorkers {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	requestContext, cancelRequest := context.WithCancel(t.Context())
	result := make(chan error, 1)
	done := make(chan struct{})
	workers := &runnerWorkers{context: ctx, cancel: cancel, requestContext: requestContext, cancelRequest: cancelRequest, result: result, done: []<-chan struct{}{done}}

	t.Cleanup(func() {
		cancel()
		cancelRequest()
		release()

		if err := server.Close(); err != nil {
			t.Errorf("close runner test server: %v", err)
		}

		_ = listener.Close() // Serve or the listener fixture also closes it.

		for _, done := range workers.done {
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("timed out joining runner test worker")
			}
		}
	})

	go func() {
		defer close(done)

		result <- serveHTTP(ctx, server, listener, timeout)
	}()

	return workers
}

func (w *runnerWorkers) startRequest(t *testing.T, listener net.Listener) <-chan error {
	t.Helper()

	request, err := http.NewRequestWithContext(w.requestContext, http.MethodGet, "http://"+listener.Addr().String(), nil)
	if err != nil {
		t.Fatalf("create runner test request: %v", err)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	result := make(chan error, 1)
	done := make(chan struct{})

	w.done = append(w.done, done)
	go func() {
		defer close(done)

		response, err := client.Do(request)
		if response != nil {
			_, readErr := io.ReadAll(response.Body)
			err = errors.Join(err, readErr, response.Body.Close())
		}

		client.CloseIdleConnections()

		result <- err
	}()

	return result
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
