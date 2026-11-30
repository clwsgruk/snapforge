package legacy

import (
	"encoding/json"
	"net/http"

	"github.com/clwsgruk/snapforge/internal/harness"
	"github.com/clwsgruk/snapforge/internal/httpserver"
)

func (h *Handler) startRun(writer http.ResponseWriter, _ *http.Request) {
	requestID, err := httpserver.RandomToken(12)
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

	requestID, err := httpserver.RandomToken(12)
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

	cancelErr := h.control.Cancel(request.PathValue("id"), actor)
	if cancelErr != nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": cancelErr.Error()})

		return
	}

	writeJSON(writer, http.StatusAccepted, map[string]string{"status": "cancellation-requested"})
}

func (h *Handler) rerunExecution(writer http.ResponseWriter, request *http.Request) {
	requestID, err := httpserver.RandomToken(12)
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

func (h *Handler) retryRemediation(writer http.ResponseWriter, request *http.Request) {
	request.Body = http.MaxBytesReader(writer, request.Body, 8<<10)

	var input struct {
		Guidance string `json:"guidance"`
	}

	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&input); err != nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": "Invalid remediation retry request."})

		return
	}

	actor, _ := request.Context().Value(actorContextKey{}).(string)

	executionID, err := h.control.RetryRemediation(request.PathValue("id"), input.Guidance, actor)
	if err != nil {
		writeJSON(writer, http.StatusConflict, map[string]string{"error": err.Error()})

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

	decodeErr := decoder.Decode(&input)
	if decodeErr != nil {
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

	deliverDecisionsErr := h.control.DeliverDecisions(request.Context())
	if deliverDecisionsErr != nil {
		status = "accepted-awaiting-delivery"

		h.logger.Warn("dashboard decision is waiting in durable outbox", "action_id", item.ID, "error", deliverDecisionsErr)
	}

	writeJSON(writer, http.StatusAccepted, map[string]any{"status": status, "action": item})
}
