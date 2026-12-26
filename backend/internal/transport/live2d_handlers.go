package transport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/minigame"
	"muxiaokui-companion/internal/petassets"
	"muxiaokui-companion/internal/protocol"
)

type live2dHandlers struct {
	logger    *slog.Logger
	live2d    *live2d.Manager
	petAssets *petassets.Manager
	minigames *minigame.Manager
	petSync   *PetSyncHub
}

func registerLive2DRoutes(mux *http.ServeMux, h *live2dHandlers, enableStudio bool) {
	mux.HandleFunc("GET /api/live2d/active", h.handleGetActiveLive2D)
	mux.HandleFunc("GET /api/live2d/active/{id}/{vTag}/files/{path...}", h.handleActiveLive2DFile)

	if enableStudio {
		mux.HandleFunc("GET /api/studio/live2d", h.handleStudioListLive2D)
		mux.HandleFunc("POST /api/studio/live2d/import", h.handleStudioImportLive2D)
		mux.HandleFunc("PUT /api/studio/live2d/active", h.handleStudioSetActiveLive2D)
		mux.HandleFunc("PUT /api/studio/live2d/{id}", h.handleStudioUpdateLive2D)
		mux.HandleFunc("PUT /api/studio/live2d/{id}/labels", h.handleStudioUpdateLive2DLabels)
		mux.HandleFunc("POST /api/studio/live2d/{id}/preview", h.handleStudioPreviewLive2DDisplay)
		mux.HandleFunc("DELETE /api/studio/live2d/{id}", h.handleStudioDeleteLive2D)
		mux.HandleFunc("GET /api/studio/live2d/{id}/{vTag}/files/{path...}", h.handleStudioGetLive2DFile)
	}
}

func (h *live2dHandlers) handleGetActiveLive2D(w http.ResponseWriter, r *http.Request) {
	if h.live2d == nil {
		writeCodedError(w, h.logger, errcode.Live2DNotFound, "Live2D 模型库未初始化")
		return
	}
	view, err := h.live2d.GetActiveModelView(r.Context())
	if err != nil {
		writeLive2DError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *live2dHandlers) handleActiveLive2DFile(w http.ResponseWriter, r *http.Request) {
	if h.live2d == nil {
		writeCodedError(w, h.logger, errcode.Live2DNotFound, "Live2D 模型库未初始化")
		return
	}
	id := r.PathValue("id")
	rel := r.PathValue("path")
	resolved, err := h.live2d.ResolveActiveModelFile(r.Context(), id, rel)
	if err != nil {
		writeLive2DError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	serveStaticMediaFile(w, r, h.logger, resolved.Path, resolved.MimeType, "public, max-age=31536000, immutable", errcode.Live2DFileNotFound, "Live2D 模型文件")
}

func (h *live2dHandlers) handleStudioListLive2D(w http.ResponseWriter, r *http.Request) {
	resp, err := h.live2d.ListModels(r.Context())
	if err != nil {
		writeLive2DError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *live2dHandlers) handleStudioSetActiveLive2D(w http.ResponseWriter, r *http.Request) {
	var req protocol.SetActiveLive2DRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	view, err := h.live2d.SetActiveModel(r.Context(), req.ModelID)
	if err != nil {
		writeLive2DError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "live2d_updated", view.ID, &view.Display)
	publishPetSyncEvent(h.petSync, "pet_assets_updated", view.ID, nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *live2dHandlers) handleStudioUpdateLive2D(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req protocol.UpdateLive2DModelRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	view, err := h.live2d.UpdateModel(r.Context(), id, req)
	if err != nil {
		writeLive2DError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	if view.Active {
		publishPetSyncEvent(h.petSync, "live2d_updated", view.ID, &view.Display)
	}
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *live2dHandlers) handleStudioUpdateLive2DLabels(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req protocol.UpdateLive2DLabelsRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	view, err := h.live2d.UpdateModelLabels(r.Context(), id, req)
	if err != nil {
		writeLive2DError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	if view.Active {
		publishPetSyncEvent(h.petSync, "live2d_updated", view.ID, &view.Display)
	}
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *live2dHandlers) handleStudioPreviewLive2DDisplay(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req protocol.PreviewLive2DDisplayRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	normalized, isActive, err := h.live2d.ValidatePreviewDisplay(r.Context(), id, req.Display)
	if err != nil {
		writeLive2DError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	if isActive {
		publishPetSyncEvent(h.petSync, "live2d_display_preview", strings.TrimSpace(id), &normalized)
	}
	writeJSON(w, h.logger, http.StatusOK, map[string]any{
		"synced":  isActive,
		"display": normalized,
	})
}

func (h *live2dHandlers) handleStudioDeleteLive2D(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	resp, err := h.live2d.DeleteModel(r.Context(), id)
	if err != nil {
		writeLive2DError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	if h.petAssets != nil {
		if rmErr := h.petAssets.DeleteCharacter(r.Context(), id); rmErr != nil {
			h.logger.Warn("cleanup deleted character pet assets failed", "modelId", id, "error", rmErr)
		}
	}
	if h.minigames != nil {
		if rmErr := h.minigames.DeleteCharacterBindings(r.Context(), id); rmErr != nil {
			h.logger.Warn("cleanup deleted character minigame bindings failed", "modelId", id, "error", rmErr)
		}
	}
	publishPetSyncEvent(h.petSync, "live2d_updated", resp.ActiveModelID, nil)
	publishPetSyncEvent(h.petSync, "pet_assets_updated", resp.ActiveModelID, nil)
	publishPetSyncEvent(h.petSync, "minigames_updated", resp.ActiveModelID, nil)
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *live2dHandlers) handleStudioGetLive2DFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rel := r.PathValue("path")
	resolved, err := h.live2d.ResolveModelFile(id, rel)
	if err != nil {
		writeLive2DError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	serveStaticMediaFile(w, r, h.logger, resolved.Path, resolved.MimeType, "public, max-age=31536000, immutable", errcode.Live2DFileNotFound, "Live2D 模型文件")
}

func (h *live2dHandlers) handleStudioImportLive2D(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	requestedID := strings.TrimSpace(r.URL.Query().Get("id"))
	if requestedID != "" {
		if err := h.live2d.ValidateWritableModelID(requestedID); err != nil {
			writeLive2DError(w, h.logger, reqID, err)
			return
		}
	}

	r.Body = http.MaxBytesReader(w, r.Body, live2d.MaxImportZipBytes+(2<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, "请使用 multipart/form-data 上传 Live2D .zip 模型包")
		return
	}

	stageDir, err := h.live2d.CreateStagingDir("http-import-")
	if err != nil {
		h.logger.Error("create live2d import staging dir failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.Live2DImportFailed, "准备 Live2D 导入暂存目录失败")
		return
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	var (
		zipPath     string
		displayName string
		description string
	)

	for {
		part, nextErr := mr.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(nextErr, &maxBytesErr) {
				writeCodedError(w, h.logger, errcode.Live2DTooLarge, "")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "解析 Live2D 导入表单失败")
			return
		}

		switch part.FormName() {
		case "file":
			if zipPath != "" {
				_ = part.Close()
				writeCodedError(w, h.logger, errcode.InvalidMultipart, "单次请求仅允许上传一个 .zip 压缩包")
				return
			}
			origName := strings.TrimSpace(part.FileName())
			if !strings.EqualFold(filepath.Ext(origName), ".zip") {
				_ = part.Close()
				writeCodedError(w, h.logger, errcode.InvalidArchive, "仅支持导入 .zip 格式 Live2D 模型包")
				return
			}
			dst := filepath.Join(stageDir, "import.zip")
			out, createErr := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if createErr != nil {
				_ = part.Close()
				writeCodedError(w, h.logger, errcode.Live2DImportFailed, "创建导入临时文件失败")
				return
			}
			_, copyErr := io.Copy(out, part)
			closeErr := out.Close()
			_ = part.Close()
			if copyErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(copyErr, &maxBytesErr) {
					writeCodedError(w, h.logger, errcode.Live2DTooLarge, "")
					return
				}
				writeCodedErrorWithStatus(w, h.logger, http.StatusBadRequest, errcode.Live2DImportFailed, "读取 Live2D 压缩包失败")
				return
			}
			if closeErr != nil {
				writeCodedError(w, h.logger, errcode.Live2DImportFailed, "保存导入临时文件失败")
				return
			}
			zipPath = dst
		case "id":
			raw, readErr := io.ReadAll(io.LimitReader(part, 129))
			_ = part.Close()
			if readErr != nil {
				writeCodedError(w, h.logger, errcode.InvalidMultipart, "读取目标 ID 失败")
				return
			}
			if len(raw) > 128 {
				writeCodedError(w, h.logger, errcode.InvalidLive2DID, "目标模型 ID 长度超出上限")
				return
			}
			if v := strings.TrimSpace(string(raw)); v != "" {
				requestedID = v
			}
		case "name":
			raw, readErr := io.ReadAll(io.LimitReader(part, 513))
			_ = part.Close()
			if readErr != nil {
				writeCodedError(w, h.logger, errcode.InvalidMultipart, "读取模型名称失败")
				return
			}
			if len(raw) > 512 {
				writeCodedError(w, h.logger, errcode.InvalidArchive, "模型名称字段长度超出上限")
				return
			}
			displayName = strings.TrimSpace(string(raw))
		case "description":
			raw, readErr := io.ReadAll(io.LimitReader(part, 2049))
			_ = part.Close()
			if readErr != nil {
				writeCodedError(w, h.logger, errcode.InvalidMultipart, "读取模型简介失败")
				return
			}
			if len(raw) > 2048 {
				writeCodedError(w, h.logger, errcode.InvalidArchive, "模型简介字段长度超出上限")
				return
			}
			description = strings.TrimSpace(string(raw))
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			_ = part.Close()
		}
	}

	if zipPath == "" {
		writeCodedError(w, h.logger, errcode.MissingFile, "请选择要导入的 Live2D .zip 压缩包")
		return
	}

	opCtx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	view, err := h.live2d.ImportModelZip(opCtx, zipPath, requestedID, displayName, description)
	if err != nil {
		writeLive2DError(w, h.logger, reqID, err)
		return
	}
	writeJSON(w, h.logger, http.StatusCreated, view)
}

func writeLive2DError(w http.ResponseWriter, logger *slog.Logger, reqID string, err error) {
	switch {
	case errors.Is(err, live2d.ErrInvalidModelID):
		writeCodedError(w, logger, errcode.InvalidLive2DID, publicPackErrorDetail(err, live2d.ErrInvalidModelID, "Live2D 模型标识无效"))
	case errors.Is(err, live2d.ErrInvalidArchive):
		writeCodedError(w, logger, errcode.InvalidArchive, publicPackErrorDetail(err, live2d.ErrInvalidArchive, "Live2D 压缩包格式或目录结构无效"))
	case errors.Is(err, live2d.ErrInvalidFilePath):
		writeCodedError(w, logger, errcode.InvalidFilePath, publicPackErrorDetail(err, live2d.ErrInvalidFilePath, "Live2D 资源路径无效"))
	case errors.Is(err, live2d.ErrInvalidDisplayParam):
		writeCodedError(w, logger, errcode.InvalidDisplayParam, publicPackErrorDetail(err, live2d.ErrInvalidDisplayParam, "模型参数超出允许范围"))
	case errors.Is(err, live2d.ErrBuiltinReadOnly):
		writeCodedError(w, logger, errcode.BuiltinLive2DReadOnly, publicPackErrorDetail(err, live2d.ErrBuiltinReadOnly, "内置默认模型受保护只读"))
	case errors.Is(err, live2d.ErrModelNotFound):
		writeCodedError(w, logger, errcode.Live2DNotFound, publicPackErrorDetail(err, live2d.ErrModelNotFound, "Live2D 模型或资源文件不存在"))
	case errors.Is(err, live2d.ErrModelAlreadyExists):
		writeCodedError(w, logger, errcode.Live2DAlreadyExists, publicPackErrorDetail(err, live2d.ErrModelAlreadyExists, "目标 Live2D 模型标识已存在"))
	case errors.Is(err, live2d.ErrModelBusy):
		writeCodedError(w, logger, errcode.Live2DBusy, publicPackErrorDetail(err, live2d.ErrModelBusy, "Live2D 模型正在使用中，请稍后重试"))
	case errors.Is(err, live2d.ErrArchiveTooLarge):
		writeCodedError(w, logger, errcode.Live2DTooLarge, publicPackErrorDetail(err, live2d.ErrArchiveTooLarge, "压缩包体积超出限制"))
	case errors.Is(err, live2d.ErrSettingsReadOnly):
		writeCodedError(w, logger, errcode.Live2DStoreUnavailable, "")
	case errors.Is(err, context.DeadlineExceeded):
		writeCodedError(w, logger, errcode.Live2DTimeout, "")
	default:
		logger.Error("live2d operation failed", "requestId", reqID, "error", err)
		writeCodedError(w, logger, errcode.Live2DOperationFailed, "")
	}
}
