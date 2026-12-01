package dashboard

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"testing"

	gh "github.com/clwsgruk/snapforge/internal/github"
)

var errLoggingFixture = errors.New("logging fixture ends the server")

type loggingFixtureAuth struct{}

func (loggingFixtureAuth) Verify(context.Context) error { return nil }

func (loggingFixtureAuth) Client(context.Context) (*gh.Client, error) {
	return nil, errLoggingFixture
}

type loggingFixtureListener struct {
	retried bool
}

func (l *loggingFixtureListener) Accept() (net.Conn, error) {
	if !l.retried {
		l.retried = true

		return nil, retryableAcceptError{}
	}

	return nil, errLoggingFixture
}

func (*loggingFixtureListener) Close() error { return nil }

func (*loggingFixtureListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
}

type retryableAcceptError struct{}

func (retryableAcceptError) Error() string   { return "fixture temporary accept error" }
func (retryableAcceptError) Timeout() bool   { return false }
func (retryableAcceptError) Temporary() bool { return true }

func TestHTTPServerUsesInjectedErrorLogger(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelError}))
	options := runtimeOptions{
		listen: func(_, _ string) (net.Listener, error) { return &loggingFixtureListener{}, nil },
		logger: logger,
	}

	err := runWithAuth(t.Context(), defaultConfig(), loggingFixtureAuth{}, options)
	if !errors.Is(err, errLoggingFixture) {
		t.Fatalf("serve dashboard error = %v, want fixture error", err)
	}

	log := output.String()
	if !strings.Contains(log, "level=ERROR") || !strings.Contains(log, "http: Accept error: fixture temporary accept error") ||
		strings.Contains(log, "initial data-branch snapshot fetch failed") || strings.Contains(log, "serving Snapforge dashboard") {
		t.Fatalf("unexpected dashboard runtime log: %q", log)
	}
}
