package transport

import (
	"net/http"

	"muxiaokui-companion/internal/protocol"
)

// handleSaveState persists or deletes one key of a minigame's host-persisted state (public player API).
func (h *minigameHandlers) handleSaveState(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req protocol.SetMinigameStateRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	resp, err := h.minigames.SaveState(r.Context(), id, req)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}
