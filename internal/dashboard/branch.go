package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
)

// SnapshotReader loads current and historical views. Only Cached guarantees no I/O.
type SnapshotReader interface {
	Current(context.Context) (View, error)
	Historical(context.Context, string) (View, error)
	Cached() (View, error)
}

// BranchHandlerOptions configures the data-branch dashboard and operator dispatch.
type BranchHandlerOptions struct {
	Evidence     func(context.Context, string, string, string) ([]byte, error)
	Reader       SnapshotReader
	Dispatcher   ActionDispatcher
	AllowedHosts []string
	PublicURL    string
	Logger       *slog.Logger
}

// BranchHandler serves the UI, snapshot API and operator actions.
type BranchHandler struct {
	evidence   func(context.Context, string, string, string) ([]byte, error)
	reader     SnapshotReader
	dispatcher ActionDispatcher
	logger     *slog.Logger
	publicURL  string
	assetFS    fs.FS
	assets     http.Handler
}

// MustNewBranchHandler builds the dashboard handler or panics if the embedded asset subtree cannot be opened.
func MustNewBranchHandler(options BranchHandlerOptions) http.Handler {
	assets, err := fs.Sub(FrontendAssets, "dist")
	if err != nil {
		panic(err)
	}

	return newBranchHandler(options, assets)
}

func newBranchHandler(options BranchHandlerOptions, assets fs.FS) http.Handler {
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	h := &BranchHandler{
		reader: options.Reader, evidence: options.Evidence, dispatcher: options.Dispatcher, logger: logger, publicURL: options.PublicURL,
		assetFS: assets, assets: http.FileServer(http.FS(assets)),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/evidence/{operation}/{digest}", h.readEvidence)
	mux.HandleFunc("GET /api/v1/health", h.health)
	mux.HandleFunc("GET /api/v1/dashboard", h.currentDashboard)
	mux.HandleFunc("GET /api/v1/action-events", h.actionEvents)
	mux.HandleFunc("POST /api/v1/actions", h.submitAction)
	mux.HandleFunc("POST /api/v1/", h.readOnlyMutation)
	mux.HandleFunc("GET /api/v1/", func(writer http.ResponseWriter, _ *http.Request) {
		writeBranchJSON(writer, http.StatusNotFound, map[string]string{"error": "API endpoint not found."})
	})
	mux.HandleFunc("GET /", h.frontend)

	return HostAllowlist(options.AllowedHosts, SecurityHeaders(mux))
}

func (h *BranchHandler) currentDashboard(writer http.ResponseWriter, request *http.Request) {
	view, err := h.requestedView(request)

	writer.Header().Set("Cache-Control", "no-store")

	if errors.Is(err, ErrNoSnapshot) {
		writeBranchJSON(writer, http.StatusServiceUnavailable, map[string]any{
			"error": "Initial snapshot fetch failed: " + view.FetchError, "fetch_status": "initial-fetch-failed",
			"stale": false, "mutations_enabled": false,
		})

		return
	}

	if err != nil {
		h.logger.Error("load data-branch dashboard failed", "error", err)
		writeBranchJSON(writer, http.StatusInternalServerError, map[string]string{"error": "Dashboard data could not be loaded."})

		return
	}

	if request.URL.Query().Has("revision") {
		writeBranchJSON(writer, http.StatusOK, view)

		return
	}

	token, err := CSRFTokenWithPublicURL(writer, request, h.publicURL)
	if err != nil {
		h.logger.Error("create dashboard CSRF token failed", "error", err)
		writeBranchJSON(writer, http.StatusInternalServerError, map[string]string{"error": "Dashboard token could not be created."})

		return
	}

	writeBranchJSON(writer, http.StatusOK, struct {
		View
		CSRFToken string `json:"csrf_token"`
	}{View: view, CSRFToken: token})
}

func (h *BranchHandler) health(writer http.ResponseWriter, _ *http.Request) {
	view, err := h.reader.Cached()

	writer.Header().Set("Cache-Control", "no-store")

	if errors.Is(err, ErrNoSnapshot) {
		writeBranchJSON(writer, http.StatusServiceUnavailable, map[string]any{
			"status": "starting", "error": view.FetchError, "fetch_status": "initial-fetch-failed",
		})

		return
	}

	if err != nil {
		h.logger.Error("dashboard health check failed", "error", err)
		writeBranchJSON(writer, http.StatusServiceUnavailable, map[string]string{"status": "unhealthy"})

		return
	}

	writeBranchJSON(writer, http.StatusOK, map[string]any{
		"status": view.Summary.Health, "collected_at": view.CollectedAt, "snapshot_generated_at": view.GeneratedAt,
		"stale": view.Stale, "trusted": view.Trusted, "scan_overdue": view.ScanOverdue,
	})
}

func (h *BranchHandler) readOnlyMutation(writer http.ResponseWriter, request *http.Request) {
	if !ValidMutationRequest(request) {
		writeBranchJSON(writer, http.StatusForbidden, map[string]string{"error": "Dashboard request verification failed."})

		return
	}

	writeBranchJSON(writer, http.StatusServiceUnavailable, map[string]any{
		"error": "Snapshot actions are unavailable: this dashboard is read-only.", "mutations_enabled": false,
	})
}

func (h *BranchHandler) frontend(writer http.ResponseWriter, request *http.Request) {
	requested := strings.TrimPrefix(path.Clean(request.URL.Path), "/")
	if requested != "." && requested != "" {
		statInfo, statErr := fs.Stat(h.assetFS, requested)
		if statErr == nil && !statInfo.IsDir() {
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

func writeBranchJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value) // Encoding failures cannot change a committed response status.
}

func (h *BranchHandler) requestedView(request *http.Request) (View, error) {
	query := request.URL.Query()
	if query.Has("revision") {
		return h.reader.Historical(request.Context(), query.Get("revision"))
	}

	return h.reader.Current(request.Context())
}
