package maintenance

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/clwsgruk/snapforge/internal/classifierstats"
)

// MigrateClassifierHistory projects one bounded, resumable batch of saved
// assessments without reevaluating rules, agents or external actions. Ambiguous
// historical bindings are counted as gaps instead of guessed from current findings.
func (s *Service) MigrateClassifierHistory(ctx context.Context) (bool, error) {
	coverage := classifierstats.Coverage{Key: "assessment-migration", Status: "catching-up"}

	checkpoints, err := s.store.ClassifierCoverage(ctx)
	if err != nil {
		return false, err
	}

	for _, c := range checkpoints {
		if c.Key == coverage.Key {
			coverage = c
		}
	}

	documents, err := s.store.ClassificationDocuments(ctx, coverage.Cursor, 100)
	if err != nil {
		return false, err
	}

	for _, d := range documents {
		var a classificationAssessment

		unmarshalErr := json.Unmarshal(d.Payload, &a)
		if unmarshalErr != nil {
			coverage.Skipped++
			coverage.Cursor = d.ID

			continue
		}

		origin := "live"
		if a.Source.Repository == "" {
			origin = "backfill"

			found, err := s.bindHistoricalAssessment(ctx, &a)
			if err != nil {
				return false, err
			}

			if !found {
				coverage.Skipped++
				coverage.Cursor = d.ID

				continue
			}
		}

		if a.Classification.CreatedAt.IsZero() {
			a.Classification.CreatedAt, _ = time.Parse(time.RFC3339Nano, d.CreatedAt)
		}

		if len(a.Jobs) == 0 {
			coverage.Skipped++
		} else {
			recordAssessmentErr := s.recordAssessment(ctx, a, d.Reference, origin)
			if recordAssessmentErr != nil {
				return false, recordAssessmentErr
			}
		}

		coverage.Cursor = d.ID
		if coverage.Since == "" {
			coverage.Since = d.CreatedAt
		}

		coverage.Through = d.CreatedAt
	}

	done := len(documents) < 100

	coverage.Status = "catching-up"
	if done {
		coverage.Status = "current"
	}

	if coverage.Skipped > 0 {
		coverage.Error = fmt.Sprintf("%d assessments lack a verified immutable binding or usable job evidence", coverage.Skipped)
		if done {
			coverage.Status = "partial"
		}
	}

	return done, s.store.SaveClassifierCoverage(ctx, coverage)
}

func (s *Service) bindHistoricalAssessment(ctx context.Context, a *classificationAssessment) (bool, error) {
	if len(a.Jobs) == 0 || a.Jobs[0].Job.ID == "" {
		return false, nil
	}

	candidates, err := s.store.ClassificationObservations(ctx, a.Jobs[0].Job.ID)
	if err != nil {
		return false, err
	}

	policies := []string{a.PolicyRevision}
	if a.PolicyRevision == "" {
		policies = []string{""}
		for v := 1; v <= 14; v++ {
			policies = append(policies, fmt.Sprintf("triage-v%d", v))
		}
	}

	for _, candidate := range candidates {
		bound := false

		for _, policy := range policies {
			sum := sha256.Sum256([]byte(a.Classification.FindingID + "\x00" + candidate.Reference + "\x00" + policy + "\x00" + a.Classification.ClassifierID))
			if a.Classification.ID == "classification-"+hex.EncodeToString(sum[:16]) {
				bound = true

				break
			}
		}

		if !bound {
			continue
		}

		observation, decodeErr := decodeHistoricalObservation(candidate.Payload)
		if decodeErr != nil {
			return false, decodeErr
		}

		var selected map[string]any

		for _, run := range objectList(observation["failed_runs"]) {
			details, _ := run["details"].(map[string]any)
			for _, job := range objectList(details["job_evidence"]) {
				if text(job["id"]) == a.Jobs[0].Job.ID {
					if selected != nil {
						return false, nil
					}

					selected = run
				}
			}
		}

		if selected == nil {
			return false, nil
		}

		details, _ := selected["details"].(map[string]any)
		complete, _ := details["evidence_complete"].(bool)
		a.Source = assessmentSource{
			Repository:     a.Classification.Repository,
			RunID:          integer64(selected["id"]),
			RunAttempt:     integer(selected["run_attempt"]),
			HeadSHA:        text(selected["head_sha"]),
			ObservationRef: candidate.Reference,
			CompletedAt:    text(selected["updated_at"]),
			Complete:       complete,
		}

		return a.Source.RunID > 0 && a.Source.RunAttempt > 0, nil
	}

	return false, nil
}

// decodeHistoricalObservation retains exact coordinates without changing the
// immutable source or the migration boundary's unwrapped JSON error contract.
func decodeHistoricalObservation(payload []byte) (map[string]any, error) {
	var validated json.RawMessage
	if err := json.Unmarshal(payload, &validated); err != nil {
		return nil, err
	}

	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()

	var observation map[string]any
	if err := decoder.Decode(&observation); err != nil {
		return nil, err
	}

	return observation, nil
}
