package ledger

import (
	"context"
	"net/http"
	"slices"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

func (a *GitAPI) activeMonitors(ctx context.Context, head Head) (map[int64]databranch.MonitorReviews, error) {
	data, err := a.fileAtPath(ctx, databranch.ActiveMonitorsPath, head.CommitSHA)
	if isStatus(err, http.StatusNotFound) {
		return nil, nil // Checkpoints from before monitor completion tracking.
	}

	if err != nil {
		return nil, err
	}

	return databranch.DecodeActiveMonitors(data)
}

func (r *reduction) startMonitor(run operation.Run) {
	if r.state.ActiveMonitors == nil {
		r.state.ActiveMonitors = make(map[int64]databranch.MonitorReviews)
	}

	reviews := r.state.ActiveMonitors[run.ID]
	if run.Attempt > reviews.Attempt {
		reviews.Attempt = run.Attempt
		r.state.ActiveMonitors[run.ID] = reviews
		r.monitorsChanged = true
	}
}

func (r *reduction) deferReview(run operation.Run, subject string) {
	reviews, active := r.state.ActiveMonitors[run.ID]
	if !active || run.Workflow != operation.MonitorWorkflow || run.Attempt > reviews.Attempt {
		return
	}

	index, held := slices.BinarySearch(reviews.Subjects, subject)
	if !held {
		reviews.Subjects = slices.Insert(reviews.Subjects, index, subject)
		r.state.ActiveMonitors[run.ID] = reviews
		r.monitorsChanged = true
	}
}

func (r *reduction) reviewDeferred(subject string) bool {
	for _, reviews := range r.state.ActiveMonitors {
		if _, held := slices.BinarySearch(reviews.Subjects, subject); held {
			return true
		}
	}

	return false
}

// Classifiers can finish after a newer scan has been published. Both the
// producer and the scan whose observations qualify the action must settle.
func (r *reduction) deferScanReview(subject string) {
	r.deferReview(r.state.Dashboard.LastScan.Run, subject)
	r.deferReview(r.producer, subject)
}

// A scan or classifier can also make a historical repair eligible for retry.
// Preserve previously offered subjects and hold newly available controls until
// the publishing monitor finishes. Other runs retain their existing holds.
func (r *reduction) availableReviewControls(controls []databranch.Control) []databranch.Control {
	previous := r.state.Dashboard.OfferedBindings()

	return slices.DeleteFunc(controls, func(control databranch.Control) bool {
		if control.SubjectID == "" {
			return false
		}

		if r.reviewDeferred(control.SubjectID) {
			return true
		}

		binding, offered := previous[control.SubjectID]
		if !offered || binding != control.BindingHash {
			r.deferReview(r.producer, control.SubjectID)

			return r.reviewDeferred(control.SubjectID)
		}

		return false
	})
}
