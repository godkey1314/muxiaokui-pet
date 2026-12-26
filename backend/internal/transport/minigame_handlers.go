package transport

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/minigame"
	"muxiaokui-companion/internal/protocol"
)

type minigameHandlers struct {
	logger    *slog.Logger
	minigames *minigame.Manager
	live2d    *live2d.Manager
	petSync   *PetSyncHub
}

type minigameErrorResponse struct {
	Error       protocol.ErrorBody                 `json:"error"`
	Diagnostics []protocol.MinigameDiagnosticIssue `json:"diagnostics,omitempty"`
}

func (h *minigameHandlers) resolveModelScope(r *http.Request) string {
	modelID := strings.TrimSpace(r.URL.Query().Get("modelId"))
	if modelID == "" && h.live2d != nil {
		modelID = strings.TrimSpace(h.live2d.EffectiveActiveModelID(r.Context()))
	}
	return modelID
}

func (h *minigameHandlers) handleStudioListMinigames(w http.ResponseWriter, r *http.Request) {
	modelID := h.resolveModelScope(r)
	resp, err := h.minigames.ListGames(r.Context(), modelID, true)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *minigameHandlers) handleStudioDownloadTemplateZip(w http.ResponseWriter, r *http.Request) {
	data, err := minigame.BuildTemplateZip()
	if err != nil {
		h.logger.Error("build minigame template zip failed", "requestId", requestIDFromContext(r.Context()), "error", err)
		writeCodedError(w, h.logger, errcode.MinigameTemplateFailed, "")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="muxiaokui-minigame-template-v1.zip"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func (h *minigameHandlers) handleStudioImportMinigame(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	modelID := h.resolveModelScope(r)
	r.Body = http.MaxBytesReader(w, r.Body, minigame.MaxImportZipBytes+(2<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, "请使用 multipart/form-data 上传小游戏 ZIP 压缩包")
		return
	}

	var (
		zipBytes   []byte
		overrideID string
		overwrite  bool
	)
	for {
		part, nextErr := mr.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(nextErr, &maxBytesErr) {
				writeCodedError(w, h.logger, errcode.MinigameArchiveTooLarge, "小游戏压缩包超出 32MB 上限")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "解析小游戏上传表单失败")
			return
		}
		switch part.FormName() {
		case "file":
			raw, readErr := readBoundedPart(part, minigame.MaxImportZipBytes)
			_ = part.Close()
			if readErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(readErr, &maxBytesErr) || errors.Is(readErr, errPartTooLarge) {
					writeCodedError(w, h.logger, errcode.MinigameArchiveTooLarge, "小游戏压缩包超出 32MB 上限")
					return
				}
				writeCodedError(w, h.logger, errcode.InvalidMultipart, "读取小游戏压缩包失败")
				return
			}
			zipBytes = raw
		case "id":
			raw, readErr := io.ReadAll(io.LimitReader(part, 129))
			_ = part.Close()
			if readErr != nil || len(raw) > 128 {
				writeCodedError(w, h.logger, errcode.InvalidMinigameID, "自定义小游戏标识长度无效")
				return
			}
			overrideID = strings.TrimSpace(string(raw))
			if overrideID != "" {
				if err := minigame.ValidateGameID(overrideID); err != nil {
					writeCodedError(w, h.logger, errcode.InvalidMinigameID, "自定义小游戏标识格式无效")
					return
				}
			}
		case "overwrite":
			parsed, parseErr := parseStrictMultipartBool(part)
			if parseErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(parseErr, &maxBytesErr) {
					writeCodedError(w, h.logger, errcode.MinigameArchiveTooLarge, "小游戏压缩包超出 32MB 上限")
					return
				}
				writeCodedError(w, h.logger, errcode.InvalidMinigameParam, "overwrite 参数必须为 true/false 或 1/0")
				return
			}
			overwrite = parsed
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			_ = part.Close()
		}
	}

	if len(zipBytes) == 0 {
		writeCodedError(w, h.logger, errcode.MissingFile, "请上传包含 game.json 与 index.html 的小游戏 .zip 压缩包")
		return
	}

	resp, err := h.minigames.ImportZip(r.Context(), bytes.NewReader(zipBytes), int64(len(zipBytes)), overrideID, modelID, overwrite)
	if err != nil {
		h.writeMinigameError(w, reqID, err)
		return
	}
	publishPetSyncEvent(h.petSync, "minigames_updated", "", nil)
	writeJSON(w, h.logger, http.StatusCreated, resp)
}

func (h *minigameHandlers) handleStudioUpdateMinigame(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	modelID := h.resolveModelScope(r)
	var req protocol.UpdateMinigameRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	view, err := h.minigames.UpdateGame(r.Context(), id, modelID, req)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "minigames_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *minigameHandlers) handleStudioDeleteMinigame(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	resp, err := h.minigames.DeleteGame(r.Context(), id)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "minigames_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *minigameHandlers) handleStudioGetBindings(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	modelID := h.resolveModelScope(r)
	cfg, err := h.minigames.GetBindings(r.Context(), id, modelID)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, cfg)
}

func (h *minigameHandlers) handleStudioSaveBindings(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	modelID := h.resolveModelScope(r)
	var req protocol.UpdateMinigameBindingsRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	cfg, err := h.minigames.SaveBindings(r.Context(), id, modelID, req)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "minigames_updated", cfg.ModelID, nil)
	writeJSON(w, h.logger, http.StatusOK, cfg)
}

func (h *minigameHandlers) readUploadedImageMultipart(w http.ResponseWriter, r *http.Request, label string) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, minigame.MaxOverrideAssetBytes+(1<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, fmt.Sprintf("请使用 multipart/form-data 上传%s", label))
		return nil, false
	}
	var imgData []byte
	for {
		part, nextErr := mr.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(nextErr, &maxBytesErr) {
				writeCodedError(w, h.logger, errcode.MinigameOverrideTooLarge, fmt.Sprintf("%s超出 8MB 上限", label))
				return nil, false
			}
			writeCodedError(w, h.logger, errcode.InvalidMultipart, fmt.Sprintf("解析%s表单失败", label))
			return nil, false
		}
		if part.FormName() == "file" {
			raw, readErr := readBoundedPart(part, minigame.MaxOverrideAssetBytes)
			_ = part.Close()
			if readErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(readErr, &maxBytesErr) || errors.Is(readErr, errPartTooLarge) {
					writeCodedError(w, h.logger, errcode.MinigameOverrideTooLarge, fmt.Sprintf("%s超出 8MB 上限", label))
					return nil, false
				}
				writeCodedError(w, h.logger, errcode.InvalidMultipart, fmt.Sprintf("读取%s流失败", label))
				return nil, false
			}
			imgData = raw
		} else {
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			_ = part.Close()
		}
	}
	if len(imgData) == 0 {
		writeCodedError(w, h.logger, errcode.MissingFile, "请选择要上传的 PNG / WebP / GIF / JPEG 图片")
		return nil, false
	}
	return imgData, true
}

func (h *minigameHandlers) handleStudioUploadCover(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	id := r.PathValue("id")
	modelID := h.resolveModelScope(r)

	imgData, ok := h.readUploadedImageMultipart(w, r, "自定义图标")
	if !ok {
		return
	}
	view, err := h.minigames.SetCoverOverride(r.Context(), id, modelID, imgData)
	if err != nil {
		h.writeMinigameError(w, reqID, err)
		return
	}
	publishPetSyncEvent(h.petSync, "minigames_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *minigameHandlers) handleStudioDeleteCover(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	modelID := h.resolveModelScope(r)
	view, err := h.minigames.DeleteCoverOverride(r.Context(), id, modelID)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "minigames_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *minigameHandlers) handleStudioUploadOverrideAsset(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	id := r.PathValue("id")
	key := r.PathValue("key")
	modelID := h.resolveModelScope(r)

	imgData, ok := h.readUploadedImageMultipart(w, r, "替换图片")
	if !ok {
		return
	}
	view, err := h.minigames.SetAssetOverride(r.Context(), id, key, modelID, imgData)
	if err != nil {
		h.writeMinigameError(w, reqID, err)
		return
	}
	publishPetSyncEvent(h.petSync, "minigames_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *minigameHandlers) handleStudioDeleteOverrideAsset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	key := r.PathValue("key")
	modelID := h.resolveModelScope(r)
	view, err := h.minigames.DeleteAssetOverride(r.Context(), id, key, modelID)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "minigames_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *minigameHandlers) handleStudioUpdateOverrideTexts(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	modelID := h.resolveModelScope(r)
	var req protocol.UpdateMinigameTextsRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	view, err := h.minigames.SetTextOverrides(r.Context(), id, modelID, req.Texts)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "minigames_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *minigameHandlers) handleStudioResetOverrideTexts(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	modelID := h.resolveModelScope(r)
	view, err := h.minigames.ResetTextOverrides(r.Context(), id, modelID)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "minigames_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *minigameHandlers) handleStudioResetScore(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, err := h.minigames.ResetScore(r.Context(), id)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "minigames_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, rec)
}

func (h *minigameHandlers) writeMinigameError(w http.ResponseWriter, reqID string, err error) {
	if diags := minigame.ExtractDiagnostics(err); len(diags) > 0 {
		code := errcode.InvalidMinigameManifest
		msg := publicPackErrorDetail(err, minigame.ErrInvalidManifest, "小游戏 game.json 协议校验未通过")
		if errors.Is(err, minigame.ErrInvalidArchive) {
			code = errcode.InvalidMinigameArchive
			msg = publicPackErrorDetail(err, minigame.ErrInvalidArchive, "小游戏压缩包格式不合法或存在安全风险")
		}
		def := errcode.MustLookup(code)
		writeJSON(w, h.logger, def.HTTPStatus, minigameErrorResponse{
			Error: protocol.ErrorBody{
				Code:    string(def.Code),
				Message: msg,
			},
			Diagnostics: diags,
		})
		return
	}
	switch {
	case errors.Is(err, minigame.ErrInvalidGameID):
		writeCodedError(w, h.logger, errcode.InvalidMinigameID, publicPackErrorDetail(err, minigame.ErrInvalidGameID, "小游戏标识无效"))
	case errors.Is(err, minigame.ErrInvalidManifest):
		writeCodedError(w, h.logger, errcode.InvalidMinigameManifest, publicPackErrorDetail(err, minigame.ErrInvalidManifest, "game.json 协议格式无效"))
	case errors.Is(err, minigame.ErrInvalidArchive):
		writeCodedError(w, h.logger, errcode.InvalidMinigameArchive, publicPackErrorDetail(err, minigame.ErrInvalidArchive, "小游戏压缩包格式不合法或存在安全风险"))
	case errors.Is(err, minigame.ErrArchiveTooLarge):
		writeCodedError(w, h.logger, errcode.MinigameArchiveTooLarge, publicPackErrorDetail(err, minigame.ErrArchiveTooLarge, "小游戏压缩包体积超出上限"))
	case errors.Is(err, minigame.ErrInvalidFilePath):
		writeCodedError(w, h.logger, errcode.InvalidFilePath, publicPackErrorDetail(err, minigame.ErrInvalidFilePath, "小游戏资源路径无效"))
	case errors.Is(err, minigame.ErrInvalidParam):
		writeCodedError(w, h.logger, errcode.InvalidMinigameParam, publicPackErrorDetail(err, minigame.ErrInvalidParam, "小游戏参数超出允许范围"))
	case errors.Is(err, minigame.ErrInvalidOverride):
		writeCodedError(w, h.logger, errcode.InvalidMinigameOverride, publicPackErrorDetail(err, minigame.ErrInvalidOverride, "替换图片格式或内容无效"))
	case errors.Is(err, minigame.ErrOverrideTooLarge):
		writeCodedError(w, h.logger, errcode.MinigameOverrideTooLarge, publicPackErrorDetail(err, minigame.ErrOverrideTooLarge, "替换图片超出体积上限"))
	case errors.Is(err, minigame.ErrGameNotFound):
		writeCodedError(w, h.logger, errcode.MinigameNotFound, publicPackErrorDetail(err, minigame.ErrGameNotFound, "小游戏不存在"))
	case errors.Is(err, minigame.ErrSlotNotFound):
		writeCodedError(w, h.logger, errcode.MinigameSlotNotFound, publicPackErrorDetail(err, minigame.ErrSlotNotFound, "指定的素材或文案槽位不存在"))
	case errors.Is(err, minigame.ErrGameAlreadyExists):
		writeCodedError(w, h.logger, errcode.MinigameAlreadyExists, publicPackErrorDetail(err, minigame.ErrGameAlreadyExists, "小游戏标识已存在"))
	case errors.Is(err, minigame.ErrGameBusy):
		writeCodedError(w, h.logger, errcode.MinigameBusy, publicPackErrorDetail(err, minigame.ErrGameBusy, "小游戏目录正被占用，请稍后重试"))
	case errors.Is(err, minigame.ErrSettingsReadOnly):
		writeCodedError(w, h.logger, errcode.MinigameStoreUnavailable, "")
	default:
		h.logger.Error("minigame operation failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.MinigameOperationFailed, "")
	}
}
