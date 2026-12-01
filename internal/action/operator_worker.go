package action

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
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

// ApplyWithApprovalRecheck guards pull request submission with a fresh trusted
// snapshot. A nil target records the outcome without a write credential.
func ApplyWithApprovalRecheck(ctx context.Context, dashboard snapshot.Dashboard, request Request, target GitHub, refresh func(context.Context) (snapshot.Dashboard, error), now func() time.Time) (operation.Envelope, error) {
	dependencies := Dependencies{GitHub: target}
	if target != nil {
		dependencies.PullRequests = GitHubPullRequests{BeforeSubmit: func(ctx context.Context) error {
			latest, err := refresh(ctx)
			if err != nil {
				return err
			}

			return RecheckApprovalForWrite(latest, request, now())
		}}
	}

	return Execute(ctx, dashboard, request, dependencies)
}
