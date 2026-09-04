package httpserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/artifact"
	"github.com/clwsgruk/snapcrafters-monitor/internal/execution"
	"github.com/clwsgruk/snapcrafters-monitor/internal/features/dashboard"
	"github.com/clwsgruk/snapcrafters-monitor/internal/harness"
	"github.com/clwsgruk/snapcrafters-monitor/internal/telemetry"
	"github.com/felixge/httpsnoop"
)

// StatusProvider returns current monitor scheduling status.
type StatusProvider interface {
	RuntimeStatus() execution.RuntimeStatus
}

// Control exposes authenticated maintenance mutations to the HTTP adapter.
type Control interface {
	Scan(string, string) (string, error)
	Cancel(string) error
	ManualRerun(string, string) (string, error)
	DeliverDecisions(context.Context) error
}

// ExecutionReader exposes read-only durable execution details.
type ExecutionReader interface {
	Execution(string) (execution.Detail, error)
}

// ExecutionPageReader exposes repository-backed parent-run pagination.
type ExecutionPageReader interface {
	ExecutionPage(execution.PageQuery) (execution.Page, error)
}

// DecisionStore atomically records dashboard decisions before DBOS delivery.
type DecisionStore interface {
	DecideActionItem(context.Context, harness.Decision) (harness.ActionItem, error)
}

// ApprovalConfig defines the trusted Tailscale identity boundary for mutations.
type ApprovalConfig struct {
	Approver       string
	IdentityHeader string
	TrustedProxies []netip.Prefix
}

type actorContextKey struct{}

// Handler owns the dashboard HTTP endpoints and embedded frontend assets.
type Handler struct {
	dashboard      *dashboard.Service
	monitor        StatusProvider
	logger         *slog.Logger
	assetFS        fs.FS
	assets         http.Handler
	control        Control
	executions     ExecutionReader
	executionPages ExecutionPageReader
	artifacts      *artifact.Store
	decisions      DecisionStore
	approval       ApprovalConfig
}

// MustNewHandler returns the production dashboard HTTP handler.
// It panics if the compile-time embedded asset tree is internally invalid.
func MustNewHandler(service *dashboard.Service, monitor StatusProvider, logger *slog.Logger, metricSets ...*telemetry.Metrics) http.Handler {
	assets, err := fs.Sub(frontendAssets, "dist")
	if err != nil {
		panic(err)
	}
	return newHandler(service, monitor, logger, assets, metricSets...)
}

// MustNewControlHandler returns the dashboard with authenticated maintenance endpoints.
func MustNewControlHandler(service *dashboard.Service, monitor StatusProvider, control Control, decisions DecisionStore, artifacts *artifact.Store, approval ApprovalConfig, logger *slog.Logger, metricSets ...*telemetry.Metrics) http.Handler {
	assets, err := fs.Sub(frontendAssets, "dist")
	if err != nil {
		panic(err)
	}
	return newControlHandler(service, monitor, logger, assets, control, decisions, artifacts, approval, metricSets...)
}

func newHandler(service *dashboard.Service, monitor StatusProvider, logger *slog.Logger, assets fs.FS, metricSets ...*telemetry.Metrics) http.Handler {
	return newControlHandler(service, monitor, logger, assets, nil, nil, nil, ApprovalConfig{}, metricSets...)
}

func newControlHandler(service *dashboard.Service, monitor StatusProvider, logger *slog.Logger, assets fs.FS, control Control, decisions DecisionStore, artifacts *artifact.Store, approval ApprovalConfig, metricSets ...*telemetry.Metrics) http.Handler {
	var metrics *telemetry.Metrics
	if len(metricSets) > 0 {
		metrics = metricSets[0]
	}
	executions, _ := control.(ExecutionReader)
	executionPages, _ := control.(ExecutionPageReader)
	h := &Handler{
		dashboard: service,
		monitor:   monitor,
		logger:    logger,
		assetFS:   assets,
		assets:    http.FileServer(http.FS(assets)),
		control:   control, executions: executions, executionPages: executionPages, artifacts: artifacts,
		decisions: decisions, approval: approval,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", h.health)
	mux.HandleFunc("GET /api/v1/dashboard", h.currentDashboard)
	mux.HandleFunc("GET /api/v1/executions", h.executionPage)
	mux.HandleFunc("GET /api/v1/executions/{id}", h.executionDetail)
	mux.HandleFunc("GET /api/v1/executions/{id}/artifacts/{digest}", h.executionArtifact)
	mux.HandleFunc("GET /api/v1/executions/{id}/steps/{step}/output", h.executionStepOutput)
	mux.HandleFunc("POST /api/v1/repositories/{owner}/{repository}/scans", h.authorize(h.scanRepository))
	mux.HandleFunc("POST /api/v1/executions/{id}/cancel", h.authorize(h.cancelExecution))
	mux.HandleFunc("POST /api/v1/executions/{id}/rerun", h.authorize(h.rerunExecution))
	mux.HandleFunc("POST /api/v1/actions/{id}/decision", h.authorize(h.decideAction))
	mux.HandleFunc("GET /api/v1/", func(writer http.ResponseWriter, _ *http.Request) {
		writeJSON(writer, http.StatusNotFound, map[string]string{"error": "API endpoint not found."})
	})
	if metrics != nil {
		mux.Handle("GET /metrics", metrics.Handler())
	}
	mux.HandleFunc("GET /", h.frontend)
	return requestLog(logger, metrics, mux, securityHeaders(mux))
}

type executionRunResponse struct {
	execution.Run
	Artifacts []executionArtifact `json:"artifacts"`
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
		Detail: detail, Artifacts: artifacts,
		RelatedArtifacts: h.relatedExecutionArtifacts(request.Context(), detail, artifacts),
	})
}

func (h *Handler) health(writer http.ResponseWriter, request *http.Request) {
	status := h.monitorStatus()
	if status.LastError != "" {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{
			"status":        "unhealthy",
			"last_error":    status.LastError,
			"last_finished": status.LastFinished,
		})
		return
	}
	view, err := h.dashboard.Current(request.Context())
	if errors.Is(err, dashboard.ErrNoSnapshot) {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"status": "starting"})
		return
	}
	if err != nil {
		h.logger.Error("health check failed", "error", err)
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"status": "unhealthy"})
		return
	}
	writeJSON(writer, http.StatusOK, map[string]string{
		"status":       view.Summary.Health,
		"collected_at": view.CollectedAt,
	})
}

func (h *Handler) currentDashboard(writer http.ResponseWriter, request *http.Request) {
	view, err := h.dashboard.Current(request.Context())
	if errors.Is(err, dashboard.ErrNoSnapshot) {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{
			"error": "No monitor snapshot is available yet.",
		})
		return
	}
	if err != nil {
		h.logger.Error("load dashboard failed", "error", err)
		writeJSON(writer, http.StatusInternalServerError, map[string]string{"error": "Dashboard data could not be loaded."})
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	csrfToken, err := randomToken(32)
	if err != nil {
		h.logger.Error("create CSRF token failed", "error", err)
		writeJSON(writer, http.StatusInternalServerError, map[string]string{"error": "Dashboard token could not be created."})
		return
	}
	http.SetCookie(writer, &http.Cookie{Name: "monitor_csrf", Value: csrfToken, Path: "/api/v1/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	writeJSON(writer, http.StatusOK, struct {
		dashboard.View
		Monitor   execution.RuntimeStatus `json:"monitor"`
		CSRFToken string                  `json:"csrf_token"`
	}{View: view, Monitor: h.monitorStatus(), CSRFToken: csrfToken})
}

func (h *Handler) authorize(next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if h.control == nil || h.approval.Approver == "" || h.approval.IdentityHeader == "" || len(h.approval.TrustedProxies) == 0 {
			writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"error": "Dashboard mutations are not configured."})
			return
		}
		if !h.trustedProxy(request.RemoteAddr) {
			writeJSON(writer, http.StatusForbidden, map[string]string{"error": "Request did not arrive through a trusted identity proxy."})
			return
		}
		actor := strings.TrimSpace(request.Header.Get(h.approval.IdentityHeader))
		if actor != h.approval.Approver {
			writeJSON(writer, http.StatusForbidden, map[string]string{"error": "This dashboard identity cannot approve actions."})
			return
		}
		cookie, err := request.Cookie("monitor_csrf")
		token := request.Header.Get("X-CSRF-Token")
		if err != nil || token == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(token)) != 1 || !sameOrigin(request) {
			writeJSON(writer, http.StatusForbidden, map[string]string{"error": "Dashboard request verification failed."})
			return
		}
		next(writer, request.WithContext(context.WithValue(request.Context(), actorContextKey{}, actor)))
	}
}

func (h *Handler) trustedProxy(remoteAddress string) bool {
	host, _, err := net.SplitHostPort(remoteAddress)
	if err != nil {
		host = remoteAddress
	}
	address, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	for _, prefix := range h.approval.TrustedProxies {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

func (h *Handler) scanRepository(writer http.ResponseWriter, request *http.Request) {
	repository := request.PathValue("owner") + "/" + request.PathValue("repository")
	requestID, err := randomToken(12)
	if err != nil {
		writeJSON(writer, http.StatusInternalServerError, map[string]string{"error": "Scan request could not be created."})
		return
	}
	executionID, err := h.control.Scan(repository, requestID)
	if err != nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(writer, http.StatusAccepted, map[string]string{"execution_id": executionID})
}

func (h *Handler) cancelExecution(writer http.ResponseWriter, request *http.Request) {
	if err := h.control.Cancel(request.PathValue("id")); err != nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(writer, http.StatusAccepted, map[string]string{"status": "cancellation-requested"})
}

func (h *Handler) rerunExecution(writer http.ResponseWriter, request *http.Request) {
	requestID, err := randomToken(12)
	if err != nil {
		writeJSON(writer, http.StatusInternalServerError, map[string]string{"error": "Rerun request could not be created."})
		return
	}
	executionID, err := h.control.ManualRerun(request.PathValue("id"), requestID)
	if err != nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(writer, http.StatusAccepted, map[string]string{"execution_id": executionID})
}

func (h *Handler) decideAction(writer http.ResponseWriter, request *http.Request) {
	if h.decisions == nil {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"error": "Dashboard decisions are not configured."})
		return
	}
	request.Body = http.MaxBytesReader(writer, request.Body, 16<<10)
	var input struct {
		Nonce       string              `json:"nonce"`
		BindingHash string              `json:"binding_hash"`
		State       harness.ActionState `json:"state"`
		Guidance    string              `json:"guidance"`
		Disposition harness.Disposition `json:"disposition"`
	}
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": "Invalid decision request."})
		return
	}
	actor, _ := request.Context().Value(actorContextKey{}).(string)
	item, err := h.decisions.DecideActionItem(request.Context(), harness.Decision{
		ActionID: request.PathValue("id"), Nonce: input.Nonce,
		BindingHash: input.BindingHash, State: input.State, Actor: actor, Guidance: input.Guidance, Disposition: input.Disposition,
	})
	if err != nil {
		writeJSON(writer, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	status := "accepted"
	if err := h.control.DeliverDecisions(request.Context()); err != nil {
		status = "accepted-awaiting-delivery"
		h.logger.Warn("dashboard decision is waiting in durable outbox", "action_id", item.ID, "error", err)
	}
	writeJSON(writer, http.StatusAccepted, map[string]any{"status": status, "action": item})
}

func randomToken(bytes int) (string, error) {
	value := make([]byte, bytes)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", value), nil
}

func sameOrigin(request *http.Request) bool {
	origin := request.Header.Get("Origin")
	if origin == "" {
		return false
	}
	parsed, err := url.Parse(origin)
	return err == nil && parsed.Host == request.Host && (parsed.Scheme == "https" || parsed.Scheme == "http")
}

func (h *Handler) monitorStatus() execution.RuntimeStatus {
	if h.monitor == nil {
		return execution.RuntimeStatus{}
	}
	return h.monitor.RuntimeStatus()
}

func (h *Handler) frontend(writer http.ResponseWriter, request *http.Request) {
	requested := strings.TrimPrefix(path.Clean(request.URL.Path), "/")
	if requested != "." && requested != "" {
		if info, err := fs.Stat(h.assetFS, requested); err == nil && !info.IsDir() {
			writer.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			h.assets.ServeHTTP(writer, request)
			return
		}
	}
	index, err := fs.ReadFile(h.assetFS, "index.html")
	if err != nil {
		http.Error(writer, "frontend unavailable", http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-cache")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(index) // The status and headers are already committed.
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value) // Encoding failures cannot change a committed response status.
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("Content-Security-Policy", "default-src 'self'; font-src 'self' https://assets.ubuntu.com; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'")
		next.ServeHTTP(writer, request)
	})
}

func requestLog(logger *slog.Logger, metrics *telemetry.Metrics, mux *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, route := mux.Handler(request)
		if route == "" {
			route = "unmatched"
		}
		metrics.HTTPStarted()
		result := httpsnoop.CaptureMetrics(next, writer, request)
		metrics.HTTPFinished(route, request.Method, result.Code, result.Duration)
		logger.Info("HTTP request", "method", request.Method, "route", route, "path", request.URL.Path, "status", result.Code, "bytes", result.Written, "duration", result.Duration)
	})
}
