package transport

import (
	"fmt"
	"net/http"
	"strings"
)

// handleStudioExportMinigame streams a private local-* minigame directory as a standalone zip
// (game.json at archive root) for sharing outside of a character bundle.
func (h *minigameHandlers) handleStudioExportMinigame(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	id := strings.TrimSpace(r.PathValue("id"))
	data, err := h.minigames.ExportGameZip(r.Context(), id)
	if err != nil {
		h.writeMinigameError(w, reqID, err)
		return
	}
	dlName := sanitizeDownloadASCIIFilename(id)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, dlName))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}
