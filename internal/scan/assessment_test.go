package scan

import (
	"context"
	"fmt"
	"io"
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/clwsgruk/snapforge/internal/databranch"
	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/triage"
)

type assessedRepositoryGateway struct{}

func (assessedRepositoryGateway) Get(_ context.Context, path string, target any) error {
	const repository = "snapcrafters/example"

	responses := map[string]any{
		"repos/" + repository: map[string]any{},
		"repos/" + repository + "/actions/workflows?per_page=100": map[string]any{"workflows": []any{map[string]any{
			"id": 7, "name": "Release", "path": ".github/workflows/release-to-candidate.yml", "state": "active",
		}}},
		"repos/" + repository + "/issues?state=open&labels=testing&per_page=100": []any{},
		"repos/" + repository + "/pulls?state=open&per_page=100":                 []any{},
	}
	run := map[string]any{
		"id": 99, "workflow_id": 7, "name": "Release", "path": ".github/workflows/release-to-candidate.yml",
		"status": "completed", "conclusion": "failure", "run_attempt": 1,
		"created_at": "2026-11-30T11:00:00Z", "updated_at": "2026-11-30T11:05:00Z",
		"head_sha": "0123456789012345678901234567890123456789",
	}
	responses["repos/"+repository+"/actions/runs?per_page=20"] = map[string]any{"workflow_runs": []any{run}}
	responses["repos/"+repository+"/actions/workflows/7/runs?per_page=10"] = map[string]any{"workflow_runs": []any{run}}
	responses["repos/"+repository+"/actions/runs/99/attempts/1/jobs?per_page=100"] = map[string]any{"jobs": []any{map[string]any{
		"id": 9, "name": "build", "conclusion": "failure", "completed_at": "2026-11-30T11:05:00Z",
		"html_url":      "https://github.com/snapcrafters/example/actions/runs/99/job/9",
		"check_run_url": "https://api.github.com/repos/snapcrafters/example/check-runs/9",
	}}}
	responses["repos/"+repository+"/check-runs/9/annotations?per_page=20"] = []any{}

	response, ok := responses[path]
	if !ok {
		return fmt.Errorf("%w: GitHub path %s", io.ErrUnexpectedEOF, path)
	}

	return convertJSON(response, target)
}

func (assessedRepositoryGateway) JobLog(_ context.Context, repository, jobID string) (string, error) {
	if repository != "snapcrafters/example" || jobID != "9" {
		return "", fmt.Errorf("%w: job log %s %s", io.ErrUnexpectedEOF, repository, jobID)
	}

	return "Cloning into 'snapcraft-example'...\nfatal: early EOF\nfatal: fetch-pack: invalid index-pack output", nil
}

func assessedRepository(t *testing.T) RepositoryResult {
	t.Helper()

	return assessedRepositoryWithRules(t, triage.Registry())
}

func assessedRepositoryWithRules(t *testing.T, rules []triage.Rule) RepositoryResult {
	t.Helper()

	service := New(assessedRepositoryGateway{})
	service.now = func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) }

	return service.collectRepositoryResult(t.Context(), (Options{}).withDefaults(), triage.New(rules, nil),
		"snapcrafters/example", "scan:scan-1:snapcrafters/example")
}

func TestCollectRepositoryRunsDeterministicClassification(t *testing.T) {
	repository := assessedRepository(t)
	if !repository.Complete || len(repository.Findings) != 1 || len(repository.Assessments) != 1 {
		t.Fatalf("unexpected assessed repository: %#v", repository)
	}

	assessment := repository.Assessments[0]
	if assessment.Classification.ClassifierID != "git-fetch-eof" || !assessment.Classification.Authoritative ||
		assessment.Classification.Disposition != observation.Transient || assessment.AgentRequired {
		t.Fatalf("unexpected deterministic assessment: %#v", assessment)
	}

	ref, data, err := prepareScanRepository(repository)
	if err != nil {
		t.Fatalf("encode assessed repository: %v", err)
	}

	if _, err := operation.DecodeScanRepository(data, ref); err != nil {
		t.Fatalf("decode assessed repository: %v", err)
	}
}

func TestTimeoutRecoverySurvivesScanPublication(t *testing.T) {
	const timeout = "The job has exceeded the maximum execution time of 6h0m0s"

	for _, tc := range []struct {
		name        string
		annotations []string
		wantRerun   bool
	}{
		{"single timeout", []string{timeout}, true},
		{"matrix timeouts", []string{timeout, timeout}, true},
		{"manual cancellation", []string{"The operation was canceled."}, false},
		{"inconclusive sibling", []string{timeout, "The operation was canceled."}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := assessedRepository(t)
			finding := repo.Findings[0]
			objectList(repo.Observation["failed_runs"])[0]["conclusion"] = "cancelled"

			jobs := make([]triage.JobEvidence, len(tc.annotations))
			for i, annotation := range tc.annotations {
				jobs[i] = triage.JobEvidence{
					ID: strconv.Itoa(i + 1), Complete: true, EvidenceVersion: triage.EvidenceVersion,
					Conclusion: "cancelled", Annotations: []string{annotation},
				}
			}

			assessment, err := triage.New(triage.Registry(), nil).Assess(t.Context(), triage.AssessmentInput{
				Finding: finding, ObservationRef: finding.ObservationRef, AssessedAt: finding.LastSeenAt, Jobs: jobs, Complete: true,
			})
			if err != nil {
				t.Fatal(err)
			}

			repo.Assessments = []triage.Assessment{assessment}

			ref, payload, err := prepareScanRepository(repo)
			if err != nil {
				t.Fatal(err)
			}

			published, err := operation.DecodeScanRepository(payload, ref)
			if err != nil {
				t.Fatal(err)
			}

			d := databranch.Dashboard{Observations: databranch.Snapshot{FailedRuns: published.Observation.FailedRuns}, Classifications: published.Classifications}

			binding := databranch.CurrentRerunBinding(d, published.Findings[0])
			if tc.wantRerun && (binding == nil || binding.TimeoutConclusion != "cancelled") || !tc.wantRerun && binding != nil {
				t.Fatalf("unexpected rerun binding %+v for published verdict %+v", binding, published.Classifications)
			}
		})
	}
}

func TestFailedRunRecoverySurvivesScanPublication(t *testing.T) {
	const (
		conflict   = "Deployment failed, try again later."
		outage     = "No server is currently available to service your request"
		badRequest = "snapcraft internal error: BadRequest()"
	)
	for _, tc := range []struct {
		name     string
		failures []string
		id       string
		rerun    bool
	}{
		{"pages deployment", []string{conflict}, "github-pages-state", false},
		{"multiple deployments", []string{conflict, conflict}, "job-consensus", false},
		{"pages outage", []string{outage}, "github-pages-unavailable", true},
		{"multiple outages", []string{outage, outage}, "job-consensus", true},
		{"deployment after outage", []string{outage, conflict}, "mixed-job-evidence", false},
		{"snapcraft bad request", []string{badRequest}, "snapcraft-bad-request", true},
		{"different retry contracts", []string{outage, badRequest}, "mixed-job-evidence", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jobs := make([]replayJob, len(tc.failures))
			for i, line := range tc.failures {
				jobs[i] = replayJob{ID: strconv.Itoa(i + 1), Conclusion: "failure", Log: "##[group]Run actions/deploy-pages@v4\n" + line}
			}

			gateway := replayGateway{jobs: jobs, path: ".github/workflows/release.yml"}

			repo := New(gateway).collectRepositoryResult(t.Context(), (Options{}).withDefaults(), triage.New(triage.Registry(), nil), "snapcrafters/example", "scan:fixture")
			if len(repo.Assessments) != 1 || repo.Assessments[0].AgentRequired || repo.Assessments[0].ReviewRequired == tc.rerun {
				t.Errorf("unexpected diagnosis routing %+v", repo.Assessments)
			}

			ref, data, err := prepareScanRepository(repo)
			if err != nil {
				t.Fatal(err)
			}

			result, err := operation.DecodeScanRepository(data, ref)
			if err != nil || !result.Complete || len(result.Classifications) != 1 || len(result.ClassificationSources) != 0 || result.Classifications[0].ClassifierID != tc.id {
				t.Fatalf("published diagnosis %+v, err %v", result, err)
			}

			d := databranch.Dashboard{Observations: databranch.Snapshot{FailedRuns: result.Observation.FailedRuns}, Classifications: result.Classifications}
			if got := databranch.CurrentRerunBinding(d, result.Findings[0]); (got != nil) != tc.rerun {
				t.Fatalf("rerun binding %+v for %+v", got, d.Classifications[0])
			}
		})
	}
}

func TestScanMemberBindsClassificationToObservedFailure(t *testing.T) {
	repo := assessedRepositoryWithRules(t, nil)
	for _, tc := range []struct {
		name   string
		change func(*observation.Classification, *operation.ClassificationSource)
		valid  bool
	}{
		{"unchanged", func(*observation.Classification, *operation.ClassificationSource) {}, true},
		{"legacy absent link", func(c *observation.Classification, _ *operation.ClassificationSource) { c.SourceURL = "" }, true},
		{"finding", func(c *observation.Classification, _ *operation.ClassificationSource) { c.FindingID = "finding-other" }, false},
		{"repository", func(c *observation.Classification, _ *operation.ClassificationSource) {
			c.Repository = "snapcrafters/other"
		}, false},
		{"confidence", func(c *observation.Classification, _ *operation.ClassificationSource) { c.Confidence = math.NaN() }, false},
		{"link", func(c *observation.Classification, _ *operation.ClassificationSource) { c.SourceURL += "3" }, false},
		{"timestamp", func(c *observation.Classification, _ *operation.ClassificationSource) {
			c.CreatedAt = c.CreatedAt.Add(time.Second)
		}, false},
		{"reference", func(_ *observation.Classification, s *operation.ClassificationSource) {
			s.ObservationRef = "scan:other"
		}, false},
		{"attempt", func(_ *observation.Classification, s *operation.ClassificationSource) { s.RunAttempt++ }, false},
		{"assessment", func(_ *observation.Classification, s *operation.ClassificationSource) {
			s.AssessmentID = "classification-other"
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			member, err := projectRepository(repo)
			if err != nil || len(member.ClassificationSources) != 1 || len(member.Classifications) != 1 {
				t.Fatalf("missing agent source: %+v, %v", member, err)
			}

			source := member.ClassificationSources[0]
			tc.change(&member.Classifications[0], &source)
			member.ClassificationSources = []operation.ClassificationSource{source}

			_, _, err = operation.EncodeScanRepository(member, repo.CollectedAt)
			if (err == nil) != tc.valid {
				t.Fatalf("valid = %t, want %t, err = %v", err == nil, tc.valid, err)
			}
		})
	}
}
