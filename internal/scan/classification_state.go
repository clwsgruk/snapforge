package scan

import (
	"context"
	"errors"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/snapshot"
)

// ErrClassificationState indicates classification could not verify a current data snapshot.
var ErrClassificationState = errors.New("classification requires a trusted, current data snapshot")

// ClassificationDashboard reads the trusted and current classification state.
func ClassificationDashboard(ctx context.Context, client databranch.Client, controller string) (snapshot.Dashboard, error) {
	reader := databranch.Reader{Repository: controller}

	revision, err := reader.Current(ctx, client)
	if err != nil || !revision.Trusted {
		return snapshot.Dashboard{}, ErrClassificationState
	}

	return revision.Dashboard, nil
}
