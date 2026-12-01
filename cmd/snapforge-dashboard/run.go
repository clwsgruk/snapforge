package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/features/dashboard/branch"
	gh "github.com/clwsgruk/snapforge/internal/github"
	"github.com/clwsgruk/snapforge/internal/httpserver"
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

func run(ctx context.Context, cfg config) error {
	auth, err := gh.NewAppAuth(gh.AppOptions{
		AppID: cfg.GitHubAppID, InstallationID: cfg.GitHubAppInstallationID, Repository: cfg.Repository, PrivateKey: cfg.appKey,
	})
	if err != nil {
		return fmt.Errorf("%w: %w", errConfig, err)
	}

	return runWithAuth(ctx, cfg, auth, runtimeOptions{})
}

func runWithAuth(ctx context.Context, cfg config, auth operatorAuth, options runtimeOptions) error {
	if err := auth.Verify(ctx); err != nil {
		return fmt.Errorf("snapforge-dashboard startup verification: %w", err)
	}

	logger := options.logger
	if logger == nil {
		logger = slog.Default()
	}

	source := branch.NewSource(branch.ClientProviderFunc(func(ctx context.Context) (databranch.Client, error) {
		return auth.Client(ctx)
	}), branch.SourceOptions{Repository: cfg.Repository, StateRef: cfg.StateRef, SnapshotPath: cfg.SnapshotPath})

	if _, err := source.Current(ctx); err != nil {
		// A verified service still starts without its first snapshot so the UI can
		// explain an initial fetch failure and recover on the next browser poll.
		logger.Warn("initial data-branch snapshot fetch failed", "error", err)
	}

	dispatcher := branch.NewDispatcher(branch.DispatchClientProviderFunc(func(ctx context.Context) (branch.DispatchClient, error) {
		return auth.Client(ctx)
	}), branch.DispatcherOptions{Repository: cfg.Repository, Ref: cfg.WorkflowRef, Actor: cfg.Operator})
	handler := httpserver.MustNewBranchHandler(httpserver.BranchHandlerOptions{
		Reader: source, Dispatcher: dispatcher, AllowedHosts: cfg.AllowedHosts, PublicURL: cfg.PublicURL, Logger: logger,
	})
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}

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
