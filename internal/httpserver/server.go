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
	"time"

	"github.com/clwsgruk/snapforge/internal/artifact"
	"github.com/clwsgruk/snapforge/internal/execution"
	"github.com/clwsgruk/snapforge/internal/features/analytics"
	"github.com/clwsgruk/snapforge/internal/features/dashboard"
	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/state"
	"github.com/clwsgruk/snapforge/internal/telemetry"
	"github.com/felixge/httpsnoop"
)

var applicationVersion = "development"

// StatusProvider returns current monitor scheduling status.
type StatusProvider interface {
	RuntimeStatus() execution.RuntimeStatus
}

// Control exposes authenticated maintenance mutations to the HTTP adapter.
type Control interface {
	Discover(string) (string, error)
	Scan(string, string) (string, error)
	Cancel(string, string) error
	ManualRerun(string, string, string) (string, error)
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

// ActionEventReader returns filtered pages of completed action history.
type ActionEventReader interface {
	ActionEvents(context.Context, state.ActionEventQuery) (state.ActionEventPage, error)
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
	analytics      *analytics.Service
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
	actionEvents   ActionEventReader
	configuration  ConfigurationControl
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

// ControlHandlerOptions configures the dashboard and authenticated maintenance endpoints.
type ControlHandlerOptions struct {
	Analytics     *analytics.Service
	Dashboard     *dashboard.Service
	Monitor       StatusProvider
	Control       Control
	Decisions     DecisionStore
	ActionEvents  ActionEventReader
	Configuration ConfigurationControl
	Artifacts     *artifact.Store
	Approval      ApprovalConfig
	Logger        *slog.Logger
}

// MustNewControlHandler returns the dashboard with authenticated maintenance endpoints.
func MustNewControlHandler(options ControlHandlerOptions, metricSets ...*telemetry.Metrics) http.Handler {
	assets, err := fs.Sub(frontendAssets, "dist")
	if err != nil {
		panic(err)
	}
	return newControlHandler(options, assets, metricSets...)
}

func newHandler(service *dashboard.Service, monitor StatusProvider, logger *slog.Logger, assets fs.FS, metricSets ...*telemetry.Metrics) http.Handler {
	return newControlHandler(ControlHandlerOptions{Dashboard: service, Monitor: monitor, Logger: logger}, assets, metricSets...)
}

func newControlHandler(options ControlHandlerOptions, assets fs.FS, metricSets ...*telemetry.Metrics) http.Handler {
	var metrics *telemetry.Metrics
	if len(metricSets) > 0 {
		metrics = metricSets[0]
	}
	executions, _ := options.Control.(ExecutionReader)
	executionPages, _ := options.Control.(ExecutionPageReader)
	h := &Handler{
		dashboard: options.Dashboard,
		analytics: options.Analytics,
		monitor:   options.Monitor,
		logger:    options.Logger,
		assetFS:   assets,
		assets:    http.FileServer(http.FS(assets)),
		control:   options.Control, executions: executions, executionPages: executionPages, artifacts: options.Artifacts,
		decisions: options.Decisions, actionEvents: options.ActionEvents, configuration: options.Configuration, approval: options.Approval,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/analytics/classifiers", h.classifierAnalytics)
	mux.HandleFunc("GET /api/v1/analytics/matches", h.classifierAnalytics)
	mux.HandleFunc("GET /api/v1/analytics/matches/{id}", h.classifierMatch)
	mux.HandleFunc("GET /api/v1/health", h.health)
	mux.HandleFunc("GET /api/v1/dashboard", h.currentDashboard)
	mux.HandleFunc("GET /api/v1/configuration", h.configurationSnapshot)
	mux.HandleFunc("PATCH /api/v1/configuration", h.authorize(h.updateConfiguration))
	mux.HandleFunc("GET /api/v1/action-events", h.actionEventPage)
	mux.HandleFunc("GET /api/v1/executions", h.executionPage)
	mux.HandleFunc("GET /api/v1/executions/{id}", h.executionDetail)
	mux.HandleFunc("GET /api/v1/executions/{id}/artifacts/{digest}", h.executionArtifact)
	mux.HandleFunc("GET /api/v1/executions/{id}/steps/{step}/output", h.executionStepOutput)
	mux.HandleFunc("POST /api/v1/runs", h.authorize(h.startRun))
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
	return requestLog(options.Logger, metrics, mux, securityHeaders(mux))
}

func (h *Handler) actionEventPage(writer http.ResponseWriter, request *http.Request) {
	if h.actionEvents == nil {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"error": "Action history is not configured."})
		return
	}
	query, err := parseActionEventQuery(request)
	if err != nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	page, err := h.actionEvents.ActionEvents(request.Context(), query)
	if err != nil {
		h.logger.Error("load action history failed", "error", err)
		writeJSON(writer, http.StatusInternalServerError, map[string]string{"error": "Action history could not be loaded."})
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	writeJSON(writer, http.StatusOK, page)
}

func parseActionEventQuery(request *http.Request) (state.ActionEventQuery, error) {
	values := request.URL.Query()
	query := state.ActionEventQuery{
		Repository: values.Get("repository"), Action: values.Get("action"), Actor: values.Get("actor"),
	}
	var err error
	if value := values.Get("page"); value != "" {
		query.Page, err = strconv.Atoi(value)
		if err != nil || query.Page <= 0 {
			return state.ActionEventQuery{}, errors.New("page must be a positive integer")
		}
	}
	if value := values.Get("page_size"); value != "" {
		query.PageSize, err = strconv.Atoi(value)
		if err != nil || query.PageSize <= 0 || query.PageSize > 100 {
			return state.ActionEventQuery{}, errors.New("page_size must be between 1 and 100")
		}
	}
	for value, target := range map[string]*time.Time{"from": &query.From, "to": &query.To} {
		if raw := values.Get(value); raw != "" {
			*target, err = time.Parse(time.RFC3339, raw)
			if err != nil {
				return state.ActionEventQuery{}, fmt.Errorf("%s must be an RFC3339 timestamp", value)
			}
		}
	}
	if !query.From.IsZero() && !query.To.IsZero() && query.From.After(query.To) {
		return state.ActionEventQuery{}, errors.New("from must not be after to")
	}
	return query, nil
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
	token, err := csrfToken(writer, request)
	if err != nil {
		h.logger.Error("create CSRF token failed", "error", err)
		writeJSON(writer, http.StatusInternalServerError, map[string]string{"error": "Dashboard token could not be created."})
		return
	}
	writeJSON(writer, http.StatusOK, struct {
		dashboard.View
		ApplicationVersion string                  `json:"application_version"`
		Monitor            execution.RuntimeStatus `json:"monitor"`
		CSRFToken          string                  `json:"csrf_token"`
	}{View: view, ApplicationVersion: applicationVersion, Monitor: h.monitorStatus(), CSRFToken: token})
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

func (h *Handler) startRun(writer http.ResponseWriter, _ *http.Request) {
	requestID, err := randomToken(12)
	if err != nil {
		writeJSON(writer, http.StatusInternalServerError, map[string]string{"error": "Run request could not be created."})
		return
	}
	executionID, err := h.control.Discover(requestID)
	if err != nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(writer, http.StatusAccepted, map[string]string{"execution_id": executionID})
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
	actor, _ := request.Context().Value(actorContextKey{}).(string)
	if err := h.control.Cancel(request.PathValue("id"), actor); err != nil {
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
	actor, _ := request.Context().Value(actorContextKey{}).(string)
	executionID, err := h.control.ManualRerun(request.PathValue("id"), requestID, actor)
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
