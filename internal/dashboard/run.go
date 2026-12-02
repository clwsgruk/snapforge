package dashboard

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	gh "github.com/clwsgruk/snapforge/internal/github"
)

type operatorAuth interface {
	Verify(context.Context) error
	Client(context.Context) (*gh.Client, error)
}

type runtimeOptions struct {
	listen func(string, string) (net.Listener, error)
	logger *slog.Logger
	ready  chan<- struct{}
}

// Run verifies the operator App and serves the dashboard until cancellation,
// writing its runtime and HTTP diagnostics to logger when provided.
func Run(ctx context.Context, cfg Config, logger *slog.Logger) error {
	auth, err := gh.NewAppAuth(gh.AppOptions{
		AppID: cfg.GitHubAppID, InstallationID: cfg.GitHubAppInstallationID, Repository: cfg.Repository, PrivateKey: cfg.appKey,
	})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrConfig, err)
	}

	return runWithAuth(ctx, cfg, auth, runtimeOptions{logger: logger})
}

func runWithAuth(ctx context.Context, cfg Config, auth operatorAuth, options runtimeOptions) error {
	if err := auth.Verify(ctx); err != nil {
		return fmt.Errorf("snapforge-dashboard startup verification: %w", err)
	}

	logger := options.logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	source := NewSource(ClientProviderFunc(func(ctx context.Context) (databranch.Client, error) {
		return auth.Client(ctx)
	}), SourceOptions{Repository: cfg.Repository, StateRef: cfg.StateRef, SnapshotPath: cfg.SnapshotPath})

	if _, err := source.Current(ctx); err != nil {
		// A verified service still starts without its first snapshot so the UI can
		// explain an initial fetch failure and recover on the next browser poll.
		logger.Warn("initial data-branch snapshot fetch failed", "error", err)
	}

	dispatcher := NewDispatcher(DispatchClientProviderFunc(func(ctx context.Context) (DispatchClient, error) {
		return auth.Client(ctx)
	}), DispatcherOptions{Repository: cfg.Repository, Ref: cfg.WorkflowRef, Actor: cfg.Operator})
	handler := MustNewBranchHandler(BranchHandlerOptions{
		Reader: source, Evidence: source.Evidence, Dispatcher: dispatcher, AllowedHosts: cfg.AllowedHosts, PublicURL: cfg.PublicURL, Logger: logger,
	})
	server := &http.Server{
		Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute,
		ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	return serve(ctx, cfg, server, logger, options)
}

func serve(ctx context.Context, cfg Config, server *http.Server, logger *slog.Logger, options runtimeOptions) error {
	listen := options.listen
	if listen == nil {
		listen = net.Listen
	}

	listener, err := listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Listen, err)
	}

	serveContext, stopServer := context.WithCancel(ctx)

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)

		<-serveContext.Done()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Error("dashboard shutdown failed", "error", err)
		}
	}()

	if options.ready != nil {
		close(options.ready)
	}

	logger.Info("serving Snapforge dashboard", "listen", listener.Addr().String(), "repository", cfg.Repository, "state_ref", cfg.StateRef)
	err = server.Serve(listener)

	stopServer()
	<-shutdownDone

	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}

	return fmt.Errorf("serve dashboard: %w", err)
}
