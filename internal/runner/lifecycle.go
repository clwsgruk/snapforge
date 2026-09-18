package runner

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

// serveHTTP owns and joins its serving goroutine on every exit. Shutdown uses
// an independent deadline so caller cancellation still permits graceful work.
func serveHTTP(ctx context.Context, server *http.Server, listener net.Listener, shutdownTimeout time.Duration) error {
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()

	select {
	case err := <-served:
		return servingError(err)
	case <-ctx.Done():
	}

	shutdownContext, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	shutdownErr := server.Shutdown(shutdownContext)
	if shutdownErr != nil {
		shutdownErr = errors.Join(shutdownErr, server.Close())
	}

	return errors.Join(shutdownErr, servingError(<-served))
}

func servingError(err error) error {
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}

	return err
}
