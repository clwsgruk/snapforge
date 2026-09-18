package maintenance

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
	"github.com/clwsgruk/snapforge/internal/features/triage"
)

func digest(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

func assessmentKey(input findingInput) string {
	identity := fmt.Sprintf("%s\x00%d\x00%d\x00%s\x00%s",
		input.Finding.Repository,
		input.RunID,
		input.RunAttempt,
		input.ObservationRef,
		triage.PolicyRevision,
	)

	return "resolved:" + digest([]byte(identity))
}

func evaluationIdentity(evaluation classifierstats.Evaluation) string {
	identity := strings.Join([]string{
		evaluation.Attempt.ID,
		evaluation.PolicyRevision,
		evaluation.Digest,
		evaluation.Profile,
		evaluation.Origin,
		evaluation.Error,
	}, "\x00")

	return digest([]byte(identity))
}

func applicationRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "development"
	}

	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" {
			return setting.Value
		}
	}

	return "development"
}

func recordedAttempt(assessment classificationAssessment, job triage.JobEvidence, index int) classifierstats.Attempt {
	source := assessment.Source

	jobIdentity := job.ID
	if jobIdentity == "" {
		jobIdentity = fmt.Sprintf("unknown-%d", index)
	}

	identity := fmt.Sprintf("%s\x00%d\x00%d\x00%s",
		source.Repository, source.RunID, source.RunAttempt, jobIdentity)

	attemptURL := ""
	if source.RunID > 0 && source.RunAttempt > 0 {
		attemptURL = fmt.Sprintf("https://github.com/%s/actions/runs/%d/attempts/%d",
			source.Repository, source.RunID, source.RunAttempt)
	}

	failedAt, timeSource := failureTimestamp(job, source, assessment.Classification.CreatedAt)

	return classifierstats.Attempt{
		ID:           digest([]byte(identity)),
		Repository:   source.Repository,
		RunID:        source.RunID,
		RunAttempt:   source.RunAttempt,
		JobID:        job.ID,
		JobName:      job.Name,
		HeadSHA:      source.HeadSHA,
		WorkflowPath: assessment.WorkflowPath,
		JobURL:       job.URL,
		AttemptURL:   attemptURL,
		FailedAt:     failedAt,
		TimeSource:   timeSource,
	}
}

func failureTimestamp(job triage.JobEvidence, source assessmentSource, recordedAt time.Time) (string, string) {
	parseCompletedAt, parseErr := time.Parse(time.RFC3339Nano, job.CompletedAt)
	if parseErr == nil {
		return parseCompletedAt.UTC().Format(time.RFC3339Nano), "job-completed-at"
	}

	parseCompletedAt2, parseErr2 := time.Parse(time.RFC3339Nano, source.CompletedAt)
	if parseErr2 == nil {
		return parseCompletedAt2.UTC().Format(time.RFC3339Nano), "run-updated-at"
	}

	return recordedAt.UTC().Format(time.RFC3339Nano), "recorded-at"
}

func assessmentProfile(matches []triage.Match) string {
	for _, match := range matches {
		if match.Family == "agent" {
			return "rules+agent"
		}
	}

	return "rules"
}
