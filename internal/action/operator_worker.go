package action

import (
	"context"
	"errors"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

var errUntrustedOperatorSnapshot = errors.New("operator decision snapshot is not trusted and current")

// ReadTrustedDashboard reads one current dashboard revision and requires publisher verification.
func ReadTrustedDashboard(ctx context.Context, client databranch.Client, repository, stateRef string) (snapshot.Dashboard, error) {
	reader := databranch.Reader{Repository: repository, StateRef: stateRef}

	revision, err := reader.Current(ctx, client)
	if err != nil {
		return snapshot.Dashboard{}, fmt.Errorf("read operator decision snapshot: %w", err)
	}

	if !revision.Trusted {
		return snapshot.Dashboard{}, errUntrustedOperatorSnapshot
	}

	return revision.Dashboard, nil
}
