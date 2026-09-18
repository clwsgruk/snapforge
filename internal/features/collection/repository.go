package collection

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/clwsgruk/snapforge/internal/snapshot"
)

func (s *Service) loadTokenator(ctx context.Context, options Options, now string, errorsFound *[]any) (string, bool) {
	var response struct {
		Content string `json:"content"`
	}

	path := fmt.Sprintf("repos/%s/contents/%s", options.TokenatorRepository, strings.TrimPrefix(options.TokenatorPath, "/"))
	if !s.get(ctx, path, &response, "tokenator", now, errorsFound) {
		return "", false
	}

	payload := strings.TrimSpace(response.Content)

	decoded, decodeErr := base64.StdEncoding.DecodeString(payload)
	if decodeErr == nil {
		return string(decoded), true
	}

	return payload, true
}

type repositoryFacts struct {
	workflows, drifts, issues, pullRequests, failedRuns, inProgressRuns []any
	issuesScanned, pullRequestsScanned, runsScanned                     bool
}

func (s *Service) collectRepository(ctx context.Context, name string, options Options, now string, errorsFound *[]any) (*repositoryFacts, error) {
	repo := "snapcrafters/" + name
	metadata := map[string]any{}

	metadataOK := s.get(ctx, "repos/"+repo, &metadata, repo+" metadata", now, errorsFound)
	if metadataOK && (truth(metadata["archived"]) || truth(metadata["disabled"])) {
		return nil, nil
	}

	workflowResponse := struct {
		Workflows []map[string]any `json:"workflows"`
	}{}
	s.get(ctx, "repos/"+repo+"/actions/workflows?per_page=100", &workflowResponse, repo+" workflows", now, errorsFound)
	workflows := workflowResponse.Workflows

	workflowValues := make([]snapshot.Workflow, 0, len(workflows))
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
	issuesOK := s.get(ctx, "repos/"+repo+"/issues?state=open&labels=testing&per_page=100", &issues, repo+" issues", now, errorsFound)

	issues = withoutPullRequests(issues)
	for _, item := range issues {
		item["repo"] = repo
		item["url"] = item["html_url"]
		item["createdAt"] = item["created_at"]
		item["updatedAt"] = item["updated_at"]
	}

	pullRequests := []map[string]any{}

	pullRequestsOK := s.get(ctx, "repos/"+repo+"/pulls?state=open&per_page=100", &pullRequests, repo+" prs", now, errorsFound)
	for _, item := range pullRequests {
		item["repo"] = repo
		normalizePullRequest(item)
	}

	runResponse := struct {
		Runs []map[string]any `json:"workflow_runs"`
	}{}
	runsOK := s.get(ctx, fmt.Sprintf("repos/%s/actions/runs?per_page=%d", repo, options.RunsPerRepository), &runResponse, repo+" runs", now, errorsFound)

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

	typedRuns, err := decodeRuns(runs)
	if err != nil {
		return nil, fmt.Errorf("decode runs for %s: %w", repo, err)
	}

	typedPRs, err := decodePullRequests(pullRequests)
	if err != nil {
		return nil, fmt.Errorf("decode pull requests for %s: %w", repo, err)
	}

	typedRuns = runsForExistingWorkflows(typedRuns, workflowValues)
	typedRuns = runsForOpenPullRequests(typedRuns, typedPRs, pullRequestsOK)

	failed, err := encodeRuns(latestFailingRunsByKind(typedRuns))
	if err != nil {
		return nil, fmt.Errorf("encode failed runs for %s: %w", repo, err)
	}

	inProgress, err := encodeRuns(latestInProgressRunsByKind(typedRuns))
	if err != nil {
		return nil, fmt.Errorf("encode active runs for %s: %w", repo, err)
	}

	drifts, err := workflowsToAny(workflowFilenameDrift(workflowValues))
	if err != nil {
		return nil, fmt.Errorf("encode workflow drift for %s: %w", repo, err)
	}

	return &repositoryFacts{
		workflows:           mapsToAny(workflows),
		drifts:              drifts,
		issues:              mapsToAny(issues),
		pullRequests:        mapsToAny(pullRequests),
		failedRuns:          failed,
		inProgressRuns:      inProgress,
		issuesScanned:       issuesOK,
		pullRequestsScanned: pullRequestsOK,
		runsScanned:         runsOK,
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
