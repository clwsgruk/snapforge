package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/clwsgruk/snapforge/internal/execution"
)

const (
	artifactReferencePrefix  = "artifact://sha256/"
	maximumArtifactRefs      = 100
	maximumManifestSize      = 2 << 20
	maximumRelatedExecutions = 1000
	maximumAgentSummaryScan  = 256 << 10
	maximumAgentSummaryRunes = 2000
)

var artifactDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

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
	response.Artifacts = append(direct, h.relatedExecutionArtifacts(ctx, detail, direct)...)
	return response
}

func positiveQueryInt(request *http.Request, name string, fallback, maximum int) (int, error) {
	raw := request.URL.Query().Get(name)
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 || value > maximum {
		return 0, fmt.Errorf("%s must be between 1 and %d", name, maximum)
	}
	return value, nil
}

func (h *Handler) executionDetail(writer http.ResponseWriter, request *http.Request) {
	if h.executions == nil {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"error": "Execution details are not configured."})
		return
	}
	detail, err := h.executions.Execution(request.PathValue("id"))
	if err != nil {
		writeJSON(writer, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	artifacts := h.executionArtifacts(request.Context(), detail)
	writeJSON(writer, http.StatusOK, executionDetailResponse{
		Detail: detail, Artifacts: artifacts, Remediations: h.remediationRuns(request.Context(), detail),
		RelatedArtifacts: h.relatedExecutionArtifacts(request.Context(), detail, artifacts),
	})
}

type executionArtifact struct {
	Reference   string    `json:"-"`
	Digest      string    `json:"id"`
	Kind        string    `json:"kind"`
	Label       string    `json:"label"`
	Size        int64     `json:"size"`
	CreatedAt   time.Time `json:"created_at"`
	URL         string    `json:"url"`
	Repository  string    `json:"repository,omitempty"`
	ExecutionID string    `json:"execution_id,omitempty"`
	Summary     string    `json:"summary,omitempty"`
	Disposition string    `json:"disposition,omitempty"`
}

type executionDetailResponse struct {
	execution.Detail
	Artifacts        []executionArtifact `json:"artifacts"`
	RelatedArtifacts []executionArtifact `json:"related_artifacts"`
	Remediations     []remediationRun    `json:"remediations"`
}

func (h *Handler) relatedExecutionArtifacts(ctx context.Context, root execution.Detail,
	direct []executionArtifact,
) []executionArtifact {
	if h.executions == nil || h.artifacts == nil {
		return []executionArtifact{}
	}
	if root.Kind != "maintenance.scheduled-discovery" && root.Kind != "maintenance.discovery" && root.Kind != "repository-scan" {
		return []executionArtifact{}
	}
	seen := make(map[string]bool, len(direct))
	for _, item := range direct {
		seen[item.Digest] = true
	}
	result := make([]executionArtifact, 0)
	visited := map[string]bool{root.ID: true}
	type descendant struct {
		id       string
		parentID string
	}
	queue := make([]descendant, 0)
	for _, step := range root.Steps {
		if step.ChildExecutionID != "" {
			queue = append(queue, descendant{id: step.ChildExecutionID, parentID: root.ID})
		}
	}
	for len(queue) > 0 && len(visited) < maximumRelatedExecutions {
		candidate := queue[0]
		queue = queue[1:]
		executionID := candidate.id
		if visited[executionID] {
			continue
		}
		visited[executionID] = true
		detail, detailErr := h.executions.Execution(executionID)
		if detailErr != nil {
			continue
		}
		// RunWorkflow returns an existing execution when an ID is reused. It
		// may therefore appear in a new step result without being a descendant
		// of this run. Trust the persisted parent binding before attributing
		// its artifacts to the current execution tree.
		if detail.ParentID != candidate.parentID {
			continue
		}
		for _, step := range detail.Steps {
			if step.ChildExecutionID != "" && !visited[step.ChildExecutionID] {
				queue = append(queue, descendant{id: step.ChildExecutionID, parentID: detail.ID})
			}
		}
		for _, item := range h.executionArtifacts(ctx, detail) {
			if seen[item.Digest] {
				continue
			}
			seen[item.Digest] = true
			item.Repository = detail.Repository
			item.ExecutionID = detail.ID
			result = append(result, item)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].Repository != result[j].Repository {
			return result[i].Repository < result[j].Repository
		}
		return artifactKindOrder(result[i].Kind) < artifactKindOrder(result[j].Kind)
	})
	return result
}

func (h *Handler) executionArtifacts(ctx context.Context, detail execution.Detail) []executionArtifact {
	if h.artifacts == nil {
		return []executionArtifact{}
	}
	references := make([]string, 0)
	current := detail
	for depth := 0; depth < 10; depth++ {
		for _, step := range current.Steps {
			collectArtifactReferences(step.Output, &references)
		}
		if current.ParentID == "" || len(references) >= maximumArtifactRefs {
			break
		}
		parent, err := h.executions.Execution(current.ParentID)
		if err != nil || parent.Repository != detail.Repository {
			break
		}
		current = parent
	}

	seen := make(map[string]bool)
	result := make([]executionArtifact, 0)
	for index := 0; index < len(references) && index < maximumArtifactRefs; index++ {
		reference := references[index]
		if seen[reference] {
			continue
		}
		seen[reference] = true
		file, record, err := h.artifacts.Open(ctx, reference)
		if err != nil || record.Repository != detail.Repository {
			if file != nil {
				_ = file.Close() // A rejected artifact contributes no response data.
			}
			continue
		}
		if record.Kind == "validation" {
			payload, readErr := io.ReadAll(io.LimitReader(file, maximumManifestSize+1))
			_ = file.Close() // Read errors already exclude the manifest from discovery.
			if readErr == nil && len(payload) <= maximumManifestSize {
				collectArtifactReferences(payload, &references)
			}
			continue
		}
		agentResult := agentLogResult{}
		if record.Kind == "agent-log" {
			agentResult = extractAgentResult(file, record.Size)
		}
		_ = file.Close() // The artifact metadata and bounded agent result are already copied.
		if !browserArtifactKind(record.Kind) {
			continue
		}
		result = append(result, executionArtifact{
			Reference: record.Reference, Digest: record.SHA256, Kind: record.Kind,
			Label: artifactLabel(record.Kind), Size: record.Size, CreatedAt: record.CreatedAt,
			Summary: agentResult.Summary, Disposition: agentResult.Disposition,
		})
	}

	sort.SliceStable(result, func(i, j int) bool {
		return artifactKindOrder(result[i].Kind) < artifactKindOrder(result[j].Kind)
	})
	counts := make(map[string]int)
	for _, item := range result {
		counts[item.Label]++
	}
	seenLabels := make(map[string]int)
	for index := range result {
		label := result[index].Label
		seenLabels[label]++
		if counts[label] > 1 {
			result[index].Label = fmt.Sprintf("%s %d", label, seenLabels[label])
		}
		result[index].URL = "/api/v1/executions/" + url.PathEscape(detail.ID) + "/artifacts/" + result[index].Digest
	}
	return result
}

type agentLogResult struct {
	Summary     string `json:"summary"`
	Disposition string `json:"disposition"`
}

func extractAgentResult(reader io.ReadSeeker, size int64) agentLogResult {
	start := size - maximumAgentSummaryScan
	if start < 0 {
		start = 0
	}
	if _, err := reader.Seek(start, io.SeekStart); err != nil {
		return agentLogResult{}
	}
	payload, err := io.ReadAll(io.LimitReader(reader, maximumAgentSummaryScan))
	if err != nil {
		return agentLogResult{}
	}
	lines := bytes.Split(payload, []byte("\n"))
	for index := len(lines) - 1; index >= 0; index-- {
		var result agentLogResult
		if json.Unmarshal(bytes.TrimSpace(lines[index]), &result) != nil {
			continue
		}
		summary := strings.TrimSpace(result.Summary)
		if summary == "" {
			continue
		}
		runes := []rune(summary)
		if len(runes) > maximumAgentSummaryRunes {
			summary = string(runes[:maximumAgentSummaryRunes]) + "…"
		}
		result.Summary = summary
		result.Disposition = strings.TrimSpace(result.Disposition)
		return result
	}
	return agentLogResult{}
}

func collectArtifactReferences(raw []byte, references *[]string) {
	if len(raw) == 0 || len(*references) >= maximumArtifactRefs {
		return
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return
	}
	collectReferences(value, references)
}

func collectReferences(value any, references *[]string) {
	if len(*references) >= maximumArtifactRefs {
		return
	}
	switch typed := value.(type) {
	case string:
		if strings.HasPrefix(typed, artifactReferencePrefix) {
			*references = append(*references, typed)
		}
	case []any:
		for _, item := range typed {
			collectReferences(item, references)
		}
	case map[string]any:
		for _, item := range typed {
			collectReferences(item, references)
		}
	}
}

func browserArtifactKind(kind string) bool {
	return kind == "patch" || kind == "agent-log" || kind == "validation-log"
}

func artifactLabel(kind string) string {
	switch kind {
	case "patch":
		return "Patch"
	case "agent-log":
		return "Agent log"
	case "validation-log":
		return "Validation log"
	default:
		return "Output"
	}
}

func artifactKindOrder(kind string) int {
	switch kind {
	case "patch":
		return 0
	case "agent-log":
		return 1
	case "validation-log":
		return 2
	default:
		return 3
	}
}

func (h *Handler) executionArtifact(writer http.ResponseWriter, request *http.Request) {
	digest := request.PathValue("digest")
	if h.executions == nil || h.artifacts == nil || !artifactDigestPattern.MatchString(digest) {
		writeJSON(writer, http.StatusNotFound, map[string]string{"error": "Execution artifact was not found."})
		return
	}
	detail, err := h.executions.Execution(request.PathValue("id"))
	if err != nil {
		writeJSON(writer, http.StatusNotFound, map[string]string{"error": "Execution artifact was not found."})
		return
	}
	var selected *executionArtifact
	for _, item := range h.executionArtifacts(request.Context(), detail) {
		if item.Digest == digest {
			candidate := item
			selected = &candidate
			break
		}
	}
	if selected == nil {
		writeJSON(writer, http.StatusNotFound, map[string]string{"error": "Execution artifact was not found."})
		return
	}
	file, record, err := h.artifacts.Open(request.Context(), selected.Reference)
	if err != nil {
		writeJSON(writer, http.StatusNotFound, map[string]string{"error": "Execution artifact was not found."})
		return
	}
	defer func() { _ = file.Close() }() // The response consumes the local artifact before returning.
	writer.Header().Set("Cache-Control", "private, no-store")
	filename := fmt.Sprintf("%s-%s%s", record.Kind, record.SHA256[:12], artifactExtension(record.Kind))
	writer.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, filename))
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	http.ServeContent(writer, request, filename, record.CreatedAt, file)
}

func artifactExtension(kind string) string {
	if kind == "patch" {
		return ".diff"
	}
	return ".log"
}

func (h *Handler) executionStepOutput(writer http.ResponseWriter, request *http.Request) {
	if h.executions == nil {
		writeJSON(writer, http.StatusNotFound, map[string]string{"error": "Execution step output was not found."})
		return
	}
	stepID, err := strconv.Atoi(request.PathValue("step"))
	if err != nil {
		writeJSON(writer, http.StatusNotFound, map[string]string{"error": "Execution step output was not found."})
		return
	}
	detail, err := h.executions.Execution(request.PathValue("id"))
	if err != nil {
		writeJSON(writer, http.StatusNotFound, map[string]string{"error": "Execution step output was not found."})
		return
	}
	var output json.RawMessage
	for _, step := range detail.Steps {
		if step.ID == stepID {
			output = step.Output
			break
		}
	}
	if len(output) == 0 {
		writeJSON(writer, http.StatusNotFound, map[string]string{"error": "Execution step output was not found."})
		return
	}
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, output, "", "  "); err != nil {
		writeJSON(writer, http.StatusNotFound, map[string]string{"error": "Execution step output was not found."})
		return
	}
	disposition := "inline"
	if request.URL.Query().Get("download") == "1" {
		disposition = "attachment"
	}
	writer.Header().Set("Cache-Control", "private, no-store")
	writer.Header().Set("Content-Disposition", fmt.Sprintf(`%s; filename="step-%d-result.json"`, disposition, stepID))
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(writer, formatted.String()+"\n") // The status and headers are already committed.
}
