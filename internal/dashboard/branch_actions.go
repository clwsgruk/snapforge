package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

const maxActionRequestBytes = 16 << 10

// ActionDispatcher validates and submits an allowlisted operator action.
type ActionDispatcher interface {
	Submit(context.Context, View, DispatchRequest) (Submission, error)
}

func (h *BranchHandler) submitAction(writer http.ResponseWriter, request *http.Request) {
	if request.URL.Query().Has("revision") {
		writeBranchJSON(writer, http.StatusForbidden, map[string]string{"error": "Historical snapshots are read-only."})

		return
	}

	if !ValidMutationRequest(request) {
		writeBranchJSON(writer, http.StatusForbidden, map[string]string{"error": "Dashboard request verification failed."})

		return
	}

	if h.dispatcher == nil {
		writeBranchJSON(writer, http.StatusServiceUnavailable, map[string]string{"error": "Operator dispatch is not configured."})

		return
	}

	var input DispatchRequest

	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxActionRequestBytes))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&input); err != nil {
		writeBranchJSON(writer, http.StatusBadRequest, map[string]string{"error": "Action request is invalid."})

		return
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		writeBranchJSON(writer, http.StatusBadRequest, map[string]string{"error": "Action request must contain one JSON value."})

		return
	}

	view, err := h.reader.Current(request.Context())
	if err != nil {
		writeBranchJSON(writer, http.StatusServiceUnavailable, map[string]string{"error": "A current trusted snapshot is required before dispatch."})

		return
	}

	submission, err := h.dispatcher.Submit(request.Context(), view, input)
	if err != nil {
		status := http.StatusBadGateway

		switch {
		case errors.Is(err, ErrRequestConflict):
			status = http.StatusConflict
		case errors.Is(err, ErrActionRefused):
			status = http.StatusUnprocessableEntity
		}

		h.logger.Warn("operator action dispatch failed", "request_id", input.RequestID, "action", input.Action, "error", err)
		writeBranchJSON(writer, status, map[string]string{"error": "Action was not dispatched.", "request_id": input.RequestID})

		return
	}

	writer.Header().Set("Cache-Control", "no-store")
	writeBranchJSON(writer, http.StatusAccepted, submission)
}
