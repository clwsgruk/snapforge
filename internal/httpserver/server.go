package httpserver

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"github.com/clwsgruk/snapcrafters-monitor/internal/features/dashboard"
	monitorapp "github.com/clwsgruk/snapcrafters-monitor/internal/features/monitor"
	"github.com/clwsgruk/snapcrafters-monitor/internal/telemetry"
	"github.com/felixge/httpsnoop"
)

// StatusProvider returns current monitor scheduling status.
type StatusProvider interface {
	Status() monitorapp.Status
}

// Handler owns the dashboard HTTP endpoints and embedded frontend assets.
type Handler struct {
	dashboard *dashboard.Service
	monitor   StatusProvider
	logger    *slog.Logger
	assetFS   fs.FS
	assets    http.Handler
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

func newHandler(service *dashboard.Service, monitor StatusProvider, logger *slog.Logger, assets fs.FS, metricSets ...*telemetry.Metrics) http.Handler {
	var metrics *telemetry.Metrics
	if len(metricSets) > 0 {
		metrics = metricSets[0]
	}
	h := &Handler{
		dashboard: service,
		monitor:   monitor,
		logger:    logger,
		assetFS:   assets,
		assets:    http.FileServer(http.FS(assets)),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", h.health)
	mux.HandleFunc("GET /api/v1/dashboard", h.currentDashboard)
	mux.HandleFunc("GET /api/v1/", func(writer http.ResponseWriter, _ *http.Request) {
		writeJSON(writer, http.StatusNotFound, map[string]string{"error": "API endpoint not found."})
	})
	if metrics != nil {
		mux.Handle("GET /metrics", metrics.Handler())
	}
	mux.HandleFunc("GET /", h.frontend)
	return requestLog(logger, metrics, mux, securityHeaders(mux))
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
	writeJSON(writer, http.StatusOK, struct {
		dashboard.View
		Monitor monitorapp.Status `json:"monitor"`
	}{View: view, Monitor: h.monitorStatus()})
}

func (h *Handler) monitorStatus() monitorapp.Status {
	if h.monitor == nil {
		return monitorapp.Status{}
	}
	return h.monitor.Status()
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
