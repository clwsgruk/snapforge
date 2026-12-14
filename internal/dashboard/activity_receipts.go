package dashboard

import (
	"regexp"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/operation"
)

type receiptTimes struct {
	reruns, comments map[string]time.Time
	rerunOperations  map[string]bool
	pulls            map[string]operation.EffectReceipt
}

func activityReceipts(revision databranch.Revision) receiptTimes {
	times := receiptTimes{
		reruns: make(map[string]time.Time), comments: make(map[string]time.Time),
		rerunOperations: make(map[string]bool), pulls: make(map[string]operation.EffectReceipt),
	}
	if !revision.Trusted {
		return times
	}

	for _, op := range revision.Dashboard.Operations {
		if op.Kind != operation.KindApply || op.Status != operation.StatusSucceeded ||
			(op.Outcome != operation.OutcomeCompleted && op.Outcome != operation.OutcomeAlreadyApplied) {
			continue
		}

		parent := op.Lineage.ParentOperationID
		if pr, ok := op.ConfirmedPullRequest(); ok && parent != "" && pr.RecordedAt.After(times.pulls[parent].RecordedAt) {
			times.pulls[parent] = pr
		}

		for _, receipt := range op.Receipts {
			times.record(op, receipt)
		}
	}

	return times
}

var commentAnchor = regexp.MustCompile(`^issuecomment-[1-9][0-9]*$`)

func (times receiptTimes) record(op databranch.Operation, receipt operation.EffectReceipt) {
	if receipt.Repository != op.Subject.Repository {
		return
	}

	var (
		target map[string]time.Time
		action operation.Action
	)

	switch receipt.Effect {
	case operation.EffectRerun:
		action, target = operation.ActionRerun, times.reruns
	case operation.EffectComment:
		action, target = operation.ActionNotify, times.comments
		// Older snapshots link directly to the recorded comment.
		if discussion, anchor, found := strings.Cut(receipt.URL, "#"); found && commentAnchor.MatchString(anchor) {
			receipt.URL = discussion
		}
	default:
		return
	}

	if (op.Intent != nil && op.Intent.Action != action) || receipt.Validate() != nil {
		return
	}

	if action == operation.ActionRerun {
		times.rerunOperations[op.ID] = true
	}

	if receipt.RecordedAt.After(target[receipt.URL]) {
		target[receipt.URL] = receipt.RecordedAt
	}
}
