package httpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/clwsgruk/snapforge/internal/execution"
)

var errInvalidQueryRange = errors.New("query value is out of range")

type executionRunResponse struct {
	execution.Run
	Artifacts    []executionArtifact `json:"artifacts"`
	Remediations []remediationRun    `json:"remediations"`
}

type executionPageResponse struct {
	Latest      *executionRunResponse  `json:"latest,omitempty"`
	Runs        []executionRunResponse `json:"runs"`
	Page        int                    `json:"page"`
	PageSize    int                    `json:"page_size"`
	HasPrevious bool                   `json:"has_previous"`
	HasNext     bool                   `json:"has_next"`
}

func (h *Handler) executionPage(writer http.ResponseWriter, request *http.Request) {
	if h.executionPages == nil {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"error": "Execution history is not configured."})

		return
	}

	page, err := positiveQueryInt(request, "page", 1, 100000)
	if err != nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": err.Error()})

		return
	}

	pageSize, err := positiveQueryInt(request, "page_size", 10, 50)
	if err != nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": err.Error()})

		return
	}

	filter := execution.RunFilter(request.URL.Query().Get("view"))
	if filter == "" {
		filter = execution.RunFilterInFlight
	}

	if !filter.Valid() {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": "Unsupported execution history view."})

		return
	}

	result, err := h.executionPages.ExecutionPage(execution.PageQuery{
		Filter: filter,
		Offset: (page - 1) * pageSize,
		Limit:  pageSize,
	})
	if err != nil {
		h.logger.Error("load execution history failed", "error", err)
		writeJSON(writer, http.StatusInternalServerError, map[string]string{"error": "Execution history could not be loaded."})

		return
	}

	response := executionPageResponse{
		Runs: make([]executionRunResponse, 0, len(result.Runs)), Page: page, PageSize: pageSize,
		HasPrevious: page > 1, HasNext: result.HasMore,
	}
	enriched := make(map[string]executionRunResponse, len(result.Runs)+1)

	enrich := func(run execution.Run) executionRunResponse {
		if cached, ok := enriched[run.Root.ID]; ok {
			return cached
		}

		item := h.executionRun(request.Context(), run)
		enriched[run.Root.ID] = item

		return item
	}
	if result.Latest != nil {
		latest := enrich(*result.Latest)
		response.Latest = &latest
	}

	for _, run := range result.Runs {
		response.Runs = append(response.Runs, enrich(run))
	}

	writer.Header().Set("Cache-Control", "no-store")
	writeJSON(writer, http.StatusOK, response)
}

func (h *Handler) executionRun(ctx context.Context, run execution.Run) executionRunResponse {
	response := executionRunResponse{Run: run, Artifacts: []executionArtifact{}}
	if h.executions == nil || h.artifacts == nil {
		return response
	}

	detail, err := h.executions.Execution(run.Root.ID)
	if err != nil {
		return response
	}

	response.Remediations = h.remediationRuns(ctx, detail)
	direct := h.executionArtifacts(ctx, detail)
	direct = append(direct, h.relatedExecutionArtifacts(ctx, detail, direct)...)
	response.Artifacts = direct

	return response
}

func positiveQueryInt(request *http.Request, name string, fallback, maximum int) (int, error) {
	raw := request.URL.Query().Get(name)
	if raw == "" {
		return fallback, nil
	}

	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 || value > maximum {
		return 0, fmt.Errorf("%w: %s must be between 1 and %d", errInvalidQueryRange, name, maximum)
	}

	return value, nil
}
