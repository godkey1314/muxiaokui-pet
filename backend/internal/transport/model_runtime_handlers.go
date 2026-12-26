package transport

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/modelmgr"
	"muxiaokui-companion/internal/protocol"
)

const invalidBootstrapScopeMessage = "不支持的运行环境补齐范围，仅支持 all、chat、voice、voice-stt 或 voice-tts"

type modelRuntimeHandlers struct {
	logger  *slog.Logger
	models  *modelmgr.Manager
	petSync *PetSyncHub
}

func (h *modelRuntimeHandlers) handleListModels(w http.ResponseWriter, r *http.Request) {
	resp, err := h.models.ListModels(r.Context())
	if err != nil {
		h.logger.Error("list models failed", "requestId", requestIDFromContext(r.Context()), "error", err)
		writeCodedError(w, h.logger, errcode.ModelsListFailed, "")
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *modelRuntimeHandlers) handleSetModelsDir(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	var req protocol.SetModelsDirRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	updatedDir, err := h.models.SetModelsDir(r.Context(), req.ModelsDir)
	if err != nil {
		switch {
		case errors.Is(err, modelmgr.ErrInvalidModelsDir):
			writeCodedError(w, h.logger, errcode.InvalidModelsDir, err.Error())
		case errors.Is(err, modelmgr.ErrDownloadsInFlight):
			writeCodedError(w, h.logger, errcode.DownloadsInFlight, err.Error())
		default:
			h.logger.Error("set models dir failed", "requestId", reqID, "error", err)
			writeCodedError(w, h.logger, errcode.SetModelsDirFailed, "")
		}
		return
	}
	listResp, err := h.models.ListModels(r.Context())
	if err != nil {
		h.logger.Error("list models after dir switch failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.ModelsListFailed, "")
		return
	}
	listResp.ModelsDir = updatedDir
	publishPetSyncEvent(h.petSync, "companion_state_changed", "", nil)
	writeJSON(w, h.logger, http.StatusOK, listResp)
}

func (h *modelRuntimeHandlers) handleDownloadModel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	useMirror := r.URL.Query().Get("mirror") == "1" || r.URL.Query().Get("mirror") == "true"
	if err := h.models.StartDownload(r.Context(), modelmgr.KindModel, id, useMirror); err != nil {
		h.writeDownloadStartError(w, err)
		return
	}
	writeJSON(w, h.logger, http.StatusAccepted, protocol.DownloadStartedResponse{Status: "started", ID: id})
}

func (h *modelRuntimeHandlers) handleCancelModelDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cancelled := h.models.CancelDownload(modelmgr.KindModel, id)
	writeJSON(w, h.logger, http.StatusOK, protocol.DownloadCancelResponse{ID: id, Cancelled: cancelled})
}

func (h *modelRuntimeHandlers) handleCancelRuntimeDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cancelled := h.models.CancelDownload(modelmgr.KindRuntime, id)
	if cancelled {
		publishPetSyncEvent(h.petSync, "runtime_changed", "", nil)
	}
	writeJSON(w, h.logger, http.StatusOK, protocol.DownloadCancelResponse{ID: id, Cancelled: cancelled})
}

func (h *modelRuntimeHandlers) handleDeleteModel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.models.DeleteModel(r.Context(), id); err != nil {
		switch {
		case errors.Is(err, modelmgr.ErrUnknownItem):
			writeCodedError(w, h.logger, errcode.ModelNotFound, err.Error())
		case errors.Is(err, modelmgr.ErrModelDeleting):
			writeCodedError(w, h.logger, errcode.ModelDeleting, "")
		default:
			h.logger.Error("delete model failed", "requestId", requestIDFromContext(r.Context()), "id", id, "error", err)
			writeCodedError(w, h.logger, errcode.ModelDeleteFailed, "")
		}
		return
	}
	publishPetSyncEvent(h.petSync, "companion_state_changed", "", nil)
	writeJSON(w, h.logger, http.StatusOK, protocol.ModelDeletedResponse{Status: "deleted", ID: id})
}

func (h *modelRuntimeHandlers) handleStudioImportLocalModel(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	var req protocol.LocalModelImportRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	model, err := h.models.ImportLocalTTSModel(r.Context(), req.SourceDir)
	if err != nil {
		var importErr *modelmgr.ModelImportError
		if errors.As(err, &importErr) {
			writeCodedError(w, h.logger, errcode.InvalidModelImport, importErr.Message)
			return
		}
		h.logger.Error("import local model failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.ModelImportFailed, "")
		return
	}
	publishPetSyncEvent(h.petSync, "companion_state_changed", "", nil)
	writeJSON(w, h.logger, http.StatusCreated, protocol.LocalModelImportResponse{Model: model})
}

func (h *modelRuntimeHandlers) handleListRuntime(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, h.logger, http.StatusOK, h.models.ListRuntimeItems())
}

func (h *modelRuntimeHandlers) handleBootstrapRuntime(w http.ResponseWriter, r *http.Request) {
	rawMirror := strings.TrimSpace(r.URL.Query().Get("mirror"))
	useMirror := rawMirror != "0" && !strings.EqualFold(rawMirror, "false")
	rawScope := strings.TrimSpace(r.URL.Query().Get("scope"))
	scope, ok := modelmgr.NormalizeBootstrapScope(rawScope)
	if !ok {
		writeCodedError(w, h.logger, errcode.InvalidBootstrapScope, invalidBootstrapScopeMessage)
		return
	}
	if err := h.models.StartRuntimeBootstrapWithScope(useMirror, scope); err != nil {
		h.writeDownloadStartError(w, err)
		return
	}
	publishPetSyncEvent(h.petSync, "runtime_changed", "", nil)
	writeJSON(w, h.logger, http.StatusAccepted, protocol.DownloadStartedResponse{Status: "started", ID: "runtime-bootstrap"})
}

func (h *modelRuntimeHandlers) handleCancelBootstrapRuntime(w http.ResponseWriter, _ *http.Request) {
	cancelled := h.models.CancelRuntimeBootstrap()
	if cancelled {
		publishPetSyncEvent(h.petSync, "runtime_changed", "", nil)
	}
	writeJSON(w, h.logger, http.StatusOK, protocol.DownloadCancelResponse{ID: "runtime-bootstrap", Cancelled: cancelled})
}

func (h *modelRuntimeHandlers) handleInstallRuntime(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	useMirror := r.URL.Query().Get("mirror") == "1" || r.URL.Query().Get("mirror") == "true"
	if err := h.models.StartDownload(r.Context(), modelmgr.KindRuntime, id, useMirror); err != nil {
		h.writeDownloadStartError(w, err)
		return
	}
	publishPetSyncEvent(h.petSync, "runtime_changed", "", nil)
	writeJSON(w, h.logger, http.StatusAccepted, protocol.DownloadStartedResponse{Status: "started", ID: id})
}

func (h *modelRuntimeHandlers) writeDownloadStartError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, modelmgr.ErrInvalidBootstrapScope):
		writeCodedError(w, h.logger, errcode.InvalidBootstrapScope, invalidBootstrapScopeMessage)
	case errors.Is(err, modelmgr.ErrUnknownItem):
		writeCodedError(w, h.logger, errcode.ItemNotFound, err.Error())
	case errors.Is(err, modelmgr.ErrAlreadyDownloading):
		writeCodedError(w, h.logger, errcode.AlreadyDownloading, err.Error())
	case errors.Is(err, modelmgr.ErrModelDeleting):
		writeCodedError(w, h.logger, errcode.ModelDeleting, "")
	case errors.Is(err, modelmgr.ErrTooManyDownloads):
		writeCodedError(w, h.logger, errcode.TooManyDownloads, "")
	case errors.Is(err, modelmgr.ErrShuttingDown):
		writeCodedError(w, h.logger, errcode.ShuttingDown, err.Error())
	default:
		h.logger.Error("download start failed", "error", err)
		writeCodedError(w, h.logger, errcode.DownloadStartFailed, "")
	}
}
