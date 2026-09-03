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

type StatusProvider interface {
	Status() monitorapp.Status
}

type Handler struct {
	dashboard *dashboard.Service
	monitor   StatusProvider
	logger    *slog.Logger
	assetFS   fs.FS
	assets    http.Handler
}

func NewHandler(service *dashboard.Service, monitor StatusProvider, logger *slog.Logger, metricSets ...*telemetry.Metrics) http.Handler {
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
	handler := &Handler{
		dashboard: service,
		monitor:   monitor,
		logger:    logger,
		assetFS:   assets,
		assets:    http.FileServer(http.FS(assets)),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", handler.health)
	mux.HandleFunc("GET /api/v1/dashboard", handler.currentDashboard)
	mux.HandleFunc("GET /api/v1/", func(writer http.ResponseWriter, _ *http.Request) {
		writeJSON(writer, http.StatusNotFound, map[string]string{"error": "API endpoint not found."})
	})
	if metrics != nil {
		mux.Handle("GET /metrics", metrics.Handler())
	}
	mux.HandleFunc("GET /", handler.frontend)
	return requestLog(logger, metrics, mux, securityHeaders(mux))
}

func (handler *Handler) health(writer http.ResponseWriter, request *http.Request) {
	status := handler.monitorStatus()
	if status.LastError != "" {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{
			"status":        "unhealthy",
			"last_error":    status.LastError,
			"last_finished": status.LastFinished,
		})
		return
	}
	view, err := handler.dashboard.Current(request.Context())
	if errors.Is(err, dashboard.ErrNoSnapshot) {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"status": "starting"})
		return
	}
	if err != nil {
		handler.logger.Error("health check failed", "error", err)
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"status": "unhealthy"})
		return
	}
	writeJSON(writer, http.StatusOK, map[string]string{
		"status":       view.Summary.Health,
		"collected_at": view.CollectedAt,
	})
}

func (handler *Handler) currentDashboard(writer http.ResponseWriter, request *http.Request) {
	view, err := handler.dashboard.Current(request.Context())
	if errors.Is(err, dashboard.ErrNoSnapshot) {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{
			"error": "No monitor snapshot is available yet.",
		})
		return
	}
	if err != nil {
		handler.logger.Error("load dashboard failed", "error", err)
		writeJSON(writer, http.StatusInternalServerError, map[string]string{"error": "Dashboard data could not be loaded."})
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	writeJSON(writer, http.StatusOK, struct {
		dashboard.View
		Monitor monitorapp.Status `json:"monitor"`
	}{View: view, Monitor: handler.monitorStatus()})
}

func (handler *Handler) monitorStatus() monitorapp.Status {
	if handler.monitor == nil {
		return monitorapp.Status{}
	}
	return handler.monitor.Status()
}

func (handler *Handler) frontend(writer http.ResponseWriter, request *http.Request) {
	requested := strings.TrimPrefix(path.Clean(request.URL.Path), "/")
	if requested != "." && requested != "" {
		if info, err := fs.Stat(handler.assetFS, requested); err == nil && !info.IsDir() {
			writer.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			handler.assets.ServeHTTP(writer, request)
			return
		}
	}
	index, err := fs.ReadFile(handler.assetFS, "index.html")
	if err != nil {
		http.Error(writer, "frontend unavailable", http.StatusInternalServerError)
		return
	}
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-cache")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(index)
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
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
