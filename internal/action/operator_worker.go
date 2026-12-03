package action

import (
	"context"
	"errors"
	"fmt"

	"github.com/clwsgruk/snapforge/internal/databranch"
)

var errUntrustedOperatorSnapshot = errors.New("operator decision snapshot is not trusted and current")

// ReadTrustedDashboard reads one current dashboard revision and requires publisher verification.
func ReadTrustedDashboard(ctx context.Context, client databranch.Client, repository, stateRef string) (databranch.Dashboard, error) {
	reader := databranch.Reader{Repository: repository, StateRef: stateRef}

	revision, err := reader.Current(ctx, client)
	if err != nil {
		return databranch.Dashboard{}, fmt.Errorf("read operator decision snapshot: %w", err)
	}

	if !revision.Trusted {
		return databranch.Dashboard{}, errUntrustedOperatorSnapshot
	}

	return revision.Dashboard, nil
}
