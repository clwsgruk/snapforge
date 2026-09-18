package collection

import (
	"context"
	"fmt"
)

// Bound inventory reads to 1,000 entries per resource. A full final page is
// incomplete, so absence from that inventory cannot exclude an observed run.
const (
	inventoryPageSize  = 100
	inventoryPageLimit = 10
)

func (s *Service) listWorkflows(ctx context.Context, repo, now string, errorsFound *[]any) ([]map[string]any, bool) {
	var workflows []map[string]any

	for page := 1; page <= inventoryPageLimit; page++ {
		var response struct {
			Workflows []map[string]any `json:"workflows"`
		}

		path := fmt.Sprintf("repos/%s/actions/workflows?per_page=%d", repo, inventoryPageSize)
		if page > 1 {
			path += fmt.Sprintf("&page=%d", page)
		}

		if !s.get(ctx, path, &response, repo+" workflows", now, errorsFound) {
			return workflows, false
		}

		workflows = append(workflows, response.Workflows...)
		if len(response.Workflows) < inventoryPageSize {
			return workflows, true
		}
	}

	*errorsFound = append(*errorsFound, collectorError(now, repo+" workflows", "GitHub inventory pagination limit reached", "workflow inventory may be incomplete"))

	return workflows, false
}

func (s *Service) listOpenPullRequests(ctx context.Context, repo, now string, errorsFound *[]any) ([]map[string]any, bool) {
	var pullRequests []map[string]any

	for page := 1; page <= inventoryPageLimit; page++ {
		var response []map[string]any

		path := fmt.Sprintf("repos/%s/pulls?state=open&per_page=%d", repo, inventoryPageSize)
		if page > 1 {
			path += fmt.Sprintf("&page=%d", page)
		}

		if !s.get(ctx, path, &response, repo+" prs", now, errorsFound) {
			return pullRequests, false
		}

		pullRequests = append(pullRequests, response...)
		if len(response) < inventoryPageSize {
			return pullRequests, true
		}
	}

	*errorsFound = append(*errorsFound, collectorError(now, repo+" prs", "GitHub inventory pagination limit reached", "open pull request inventory may be incomplete"))

	return pullRequests, false
}
