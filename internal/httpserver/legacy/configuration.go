package legacy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/clwsgruk/snapforge/internal/features/configuration"
	"github.com/clwsgruk/snapforge/internal/httpserver"
	"github.com/clwsgruk/snapforge/internal/state"
)

// ConfigurationControl exposes revisioned dashboard configuration.
type ConfigurationControl interface {
	Snapshot() configuration.Snapshot
	Update(context.Context, configuration.Update) (configuration.Snapshot, error)
}

func (h *Handler) configurationSnapshot(writer http.ResponseWriter, request *http.Request) {
	if h.configuration == nil {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"error": "Dashboard configuration is not available."})

		return
	}

	token, err := httpserver.CSRFToken(writer, request)
	if err != nil {
		writeJSON(writer, http.StatusInternalServerError, map[string]string{"error": "Configuration token could not be created."})

		return
	}

	writer.Header().Set("Cache-Control", "no-store")
	writeJSON(writer, http.StatusOK, configurationResponse{Snapshot: h.configuration.Snapshot(), CSRFToken: token})
}

func (h *Handler) updateConfiguration(writer http.ResponseWriter, request *http.Request) {
	if h.configuration == nil {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"error": "Dashboard configuration is not available."})

		return
	}

	request.Body = http.MaxBytesReader(writer, request.Body, 64<<10)

	var update configuration.Update

	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()

	decodeErr := decoder.Decode(&update)
	if decodeErr != nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": "Configuration update was invalid."})

		return
	}

	snapshot, err := h.configuration.Update(request.Context(), update)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, configuration.ErrConflict) || errors.Is(err, state.ErrConflict) {
			status = http.StatusConflict
		}

		writeJSON(writer, status, map[string]string{"error": err.Error()})

		return
	}

	writeJSON(writer, http.StatusOK, configurationResponse{Snapshot: snapshot, CSRFToken: request.Header.Get("X-Csrf-Token")})
}

type configurationResponse struct {
	configuration.Snapshot
	CSRFToken string `json:"csrf_token"`
}
