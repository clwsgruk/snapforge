package httpserver

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/clwsgruk/snapforge/internal/features/analytics"
	"github.com/clwsgruk/snapforge/internal/state"
)

func (h *Handler) classifierAnalytics(w http.ResponseWriter, r *http.Request) {
	if h.analytics == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Classifier analytics is unavailable."})

		return
	}

	query, err := h.analytics.Query(r.Context(), r.URL.Query())
	if errors.Is(err, analytics.ErrInvalidQuery) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})

		return
	}

	if err != nil {
		h.logger.Error("read classifier snapshot", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Could not read classifier analytics."})

		return
	}

	var value any
	if r.URL.Path == "/api/v1/analytics/classifiers" {
		value, err = h.analytics.Overview(r.Context(), query)
	} else {
		value, err = h.analytics.Page(r.Context(), query)
	}

	if err != nil {
		h.logger.Error("read classifier analytics", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Could not read classifier analytics."})

		return
	}

	writeJSON(w, http.StatusOK, value)
}

func (h *Handler) classifierMatch(w http.ResponseWriter, r *http.Request) {
	if h.analytics == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Classifier analytics is unavailable."})

		return
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Match ID must be a positive integer."})

		return
	}

	value, err := h.analytics.Detail(r.Context(), id)
	if errors.Is(err, state.ErrNoDocument) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Classifier match not found."})

		return
	}

	if err != nil {
		h.logger.Error("read classifier match", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Could not read classifier match."})

		return
	}

	writeJSON(w, http.StatusOK, value)
}
