package scan

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/observation"
	"github.com/clwsgruk/snapforge/internal/operation"
	"github.com/clwsgruk/snapforge/internal/triage"
)

type repositoryFacts struct {
	workflows, drifts, issues, pullRequests, failedRuns, inProgressRuns []any
}

func (s *Service) collectRepository(ctx context.Context, name string, options Options, now string, errorsFound *[]any) (*repositoryFacts, error) {
	repo := "snapcrafters/" + name
	metadata := map[string]any{}

	metadataOK := s.get(ctx, "repos/"+repo, &metadata, repo+" metadata", now, errorsFound)
	if metadataOK && (truth(metadata["archived"]) || truth(metadata["disabled"])) {
		return nil, nil
	}

	workflows, workflowsComplete := s.listWorkflows(ctx, repo, now, errorsFound)

	workflowValues := make([]observation.Workflow, 0, len(workflows))
	for _, workflow := range workflows {
		workflow["repo"] = repo
		workflow["role"] = inferWorkflowRole(text(workflow["path"]), text(workflow["name"]), "", "")

		value, err := decodeWorkflow(workflow)
		if err != nil {
			return nil, fmt.Errorf("decode workflow for %s: %w", repo, err)
		}

		workflowValues = append(workflowValues, value)
	}

	issues := []map[string]any{}
	s.get(ctx, "repos/"+repo+"/issues?state=open&labels=testing&per_page=100", &issues, repo+" issues", now, errorsFound)

	if len(issues) >= 100 {
		*errorsFound = append(*errorsFound, collectorError(now, repo+" issues", "GitHub testing issue page is full", "testing issue inventory may be incomplete"))
	}

	issues = withoutPullRequests(issues)
	for _, item := range issues {
		item["repo"] = repo
		item["url"] = item["html_url"]
		item["createdAt"] = item["created_at"]
		item["updatedAt"] = item["updated_at"]
	}

	pullRequests, pullRequestsComplete := s.listOpenPullRequests(ctx, repo, now, errorsFound)
	for _, item := range pullRequests {
		item["repo"] = repo
		normalizePullRequest(item)
	}

	runResponse := struct {
		Runs []map[string]any `json:"workflow_runs"`
	}{}
	s.get(ctx, fmt.Sprintf("repos/%s/actions/runs?per_page=%d", repo, options.RunsPerRepository), &runResponse, repo+" runs", now, errorsFound)

	runs := runResponse.Runs
	for _, item := range runs {
		item["repo"] = repo
	}

	for _, workflow := range workflows {
		role := text(workflow["role"])
		if role == "other" || text(workflow["id"]) == "" {
			continue
		}

		scopedResponse := struct {
			Runs []map[string]any `json:"workflow_runs"`
		}{}
		s.get(ctx, fmt.Sprintf("repos/%s/actions/workflows/%s/runs?per_page=%d", repo, text(workflow["id"]), options.WorkflowRunsPerWorkflow), &scopedResponse, repo+" workflow runs", now, errorsFound)

		scoped := scopedResponse.Runs
		for _, item := range scoped {
			item["repo"] = repo
			if text(item["path"]) == "" {
				item["path"] = workflow["path"]
			}

			if text(item["workflow_id"]) == "" {
				item["workflow_id"] = workflow["id"]
			}
		}

		runs = mergeRuns(runs, scoped)
	}

	typedRuns, err := convertJSONItems[observation.WorkflowRun](runs)
	if err != nil {
		return nil, fmt.Errorf("decode runs for %s: %w", repo, err)
	}

	typedPRs, err := convertJSONItems[observation.PullRequest](pullRequests)
	if err != nil {
		return nil, fmt.Errorf("decode pull requests for %s: %w", repo, err)
	}

	if workflowsComplete {
		typedRuns = runsForExistingWorkflows(typedRuns, workflowValues)
	}

	typedRuns = runsForOpenPullRequests(typedRuns, typedPRs, pullRequestsComplete)

	failed, err := encodeInventory(latestFailingRunsByKind(typedRuns))
	if err != nil {
		return nil, fmt.Errorf("encode failed runs for %s: %w", repo, err)
	}

	inProgress, err := encodeInventory(latestInProgressRunsByKind(typedRuns))
	if err != nil {
		return nil, fmt.Errorf("encode active runs for %s: %w", repo, err)
	}

	drifts, err := encodeInventory(workflowFilenameDrift(workflowValues))
	if err != nil {
		return nil, fmt.Errorf("encode workflow drift for %s: %w", repo, err)
	}

	return &repositoryFacts{
		workflows:      mapsToAny(workflows),
		drifts:         drifts,
		issues:         mapsToAny(issues),
		pullRequests:   mapsToAny(pullRequests),
		failedRuns:     failed,
		inProgressRuns: inProgress,
	}, nil
}

func (s *Service) get(ctx context.Context, path string, target any, scope, now string, errorsFound *[]any) bool {
	getErr := s.github.Get(ctx, path, target)
	if getErr != nil {
		*errorsFound = append(*errorsFound, collectorError(now, scope, "GitHub API request failed", getErr.Error()))

		return false
	}

	return true
}

// RepositoryResult is the redacted observation and stable finding set for one
// expected repository. Complete is false when any acquisition or decoding gap
// makes absence unsafe; reducers must then retain previous unresolved findings.
type RepositoryResult struct {
	Repository  string
	Complete    bool
	CollectedAt time.Time
	sources     []operation.ClassificationSource
	Observation map[string]any
	Findings    []observation.Finding
	Assessments []triage.Assessment
	Error       string
}

// collectRepositoryResult is the shared acquisition and deterministic triage path.
func (s *Service) collectRepositoryResult(ctx context.Context, options Options, classifier *triage.Service, repository, reference string) RepositoryResult {
	result := RepositoryResult{
		Repository:  repository,
		Findings:    []observation.Finding{},
		Assessments: []triage.Assessment{},
	}
	name := strings.TrimPrefix(repository, "snapcrafters/")

	observed, collectedAt, err := s.observeRepository(ctx, options, name)

	result.CollectedAt = collectedAt.UTC().Truncate(time.Second)
	if err != nil {
		result.Error = "repository observation could not be completed"

		return result
	}

	observed["repositories"] = []any{repository}

	redacted, err := redactObservation(observed)
	if err != nil {
		result.Error = "repository observation could not be redacted"

		return result
	}

	result.Observation = redacted

	result.Complete = collectorErrors(redacted) == 0
	if !result.Complete {
		result.Error = "repository observation is incomplete"
	}

	var runs map[string]failedRun

	result.Findings, runs, err = extractFindings(repository, reference, redacted, result.CollectedAt)
	if err != nil {
		result.Complete = false
		result.Error = "repository findings could not be decoded"
		result.Findings = []observation.Finding{}

		return result
	}

	err = result.assessFailedRuns(ctx, classifier, runs)
	if err != nil {
		result.Complete = false
		result.Error = "repository findings could not be classified"
		result.Assessments = []triage.Assessment{}
		result.sources = nil
	}

	return result
}

func (options Options) withDefaults() Options {
	if options.FailedLogLines <= 0 {
		options.FailedLogLines = 80
	}

	if options.FailedAnnotationLimit <= 0 {
		options.FailedAnnotationLimit = 20
	}

	if options.RunsPerRepository <= 0 {
		options.RunsPerRepository = 20
	}

	if options.WorkflowRunsPerWorkflow <= 0 {
		options.WorkflowRunsPerWorkflow = 10
	}

	return options
}

func collectorErrors(observation map[string]any) int {
	errorsFound, _ := observation["collector_errors"].([]any)

	return len(errorsFound)
}
