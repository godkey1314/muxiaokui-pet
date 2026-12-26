package transport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/pack"
)

const maxVoiceReferenceUploadBytes = pack.MaxUploadAudioBytes + (2 << 20)

// handleUploadVoiceReferenceAudio accepts a user-recorded or uploaded voice sample on the player-facing
// route, creates/activates the default voice pack when needed, and stores it as the active reference voice.
func (h *packHandlers) handleUploadVoiceReferenceAudio(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	if h.packs == nil {
		writeCodedError(w, h.logger, errcode.PacksUnavailable, "")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxVoiceReferenceUploadBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, "请使用 multipart/form-data 上传音频文件")
		return
	}

	stageDir, err := h.packs.CreateStagingDir("voice-ref-http-")
	if err != nil {
		h.logger.Error("create voice reference staging dir failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.PackUploadFailed, "准备上传暂存目录失败")
		return
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	var (
		filePath     string
		origFilename string
		refText      string
	)
	for {
		part, nextErr := mr.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(nextErr, &maxBytesErr) {
				writeCodedError(w, h.logger, errcode.MediaTooLarge, "")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "解析上传表单失败")
			return
		}
		switch part.FormName() {
		case "file":
			if filePath != "" {
				_ = part.Close()
				writeCodedError(w, h.logger, errcode.InvalidMultipart, "单次请求仅允许上传一个音频文件")
				return
			}
			origFilename = strings.TrimSpace(part.FileName())
			dst := filepath.Join(stageDir, "upload.bin")
			out, createErr := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if createErr != nil {
				_ = part.Close()
				h.logger.Error("create staged voice reference file failed", "requestId", reqID, "error", createErr)
				writeCodedError(w, h.logger, errcode.PackUploadFailed, "创建上传临时文件失败")
				return
			}
			_, copyErr := io.Copy(out, part)
			closeErr := out.Close()
			_ = part.Close()
			if copyErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(copyErr, &maxBytesErr) {
					writeCodedError(w, h.logger, errcode.MediaTooLarge, "")
					return
				}
				writeCodedErrorWithStatus(w, h.logger, http.StatusBadRequest, errcode.PackUploadFailed, "读取音频文件流失败")
				return
			}
			if closeErr != nil {
				writeCodedError(w, h.logger, errcode.PackUploadFailed, "保存上传临时文件失败")
				return
			}
			filePath = dst
		case "refText":
			raw, readErr := io.ReadAll(io.LimitReader(part, 8192))
			_ = part.Close()
			if readErr != nil {
				writeCodedError(w, h.logger, errcode.InvalidMultipart, "读取参考文字字段失败")
				return
			}
			refText = strings.TrimSpace(string(raw))
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			_ = part.Close()
		}
	}
	if filePath == "" || origFilename == "" {
		writeCodedError(w, h.logger, errcode.MissingFile, "请选择要上传的音频文件")
		return
	}

	opCtx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	view, err := h.packs.SaveVoiceReferenceAudio(opCtx, origFilename, refText, filePath)
	if err != nil {
		writePackError(w, h.logger, reqID, err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

// handleClearVoiceReferenceAudio drops the process-scoped test voice so local TTS falls back to the
// active pack's own reference audio.
func (h *packHandlers) handleClearVoiceReferenceAudio(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	if h.packs == nil {
		writeCodedError(w, h.logger, errcode.PacksUnavailable, "")
		return
	}
	h.packs.ClearTestVoice()
	publishPetSyncEvent(h.petSync, "pet_assets_updated", "", nil)
	view, err := h.packs.GetActivePackView(r.Context())
	if err != nil {
		writePackError(w, h.logger, reqID, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, view)
}
