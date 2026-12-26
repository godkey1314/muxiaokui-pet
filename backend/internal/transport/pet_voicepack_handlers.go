package transport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/sensory"
)

type voicePackHandlers struct {
	logger  *slog.Logger
	packs   *pack.Loader
	sensory *sensory.Service
	petSync *PetSyncHub
}

var (
	windowsAbsPathPattern = regexp.MustCompile(`(?i)\b[a-z]:[\\/][^\s"'<>|]+`)
	uncPathPattern        = regexp.MustCompile(`\\\\[^\s"'<>|]+`)
	unixSystemPathPattern = regexp.MustCompile(`(^|[\s"'(=])/(?:Users|home|tmp|var|etc|opt|srv|root|proc|sys|mnt|media|private)/[^\s"'<>|]*`)
)

func (h *voicePackHandlers) handleGetActiveVoicePack(w http.ResponseWriter, r *http.Request) {
	if h.packs == nil {
		writeCodedError(w, h.logger, errcode.PackNotFound, "角色包服务未初始化")
		return
	}
	view, err := h.packs.GetActiveVoicePack(r.Context())
	if err != nil {
		h.writeVoicePackError(w, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *voicePackHandlers) handleGetActiveVoicePackAudio(w http.ResponseWriter, r *http.Request) {
	if h.packs == nil {
		writeCodedError(w, h.logger, errcode.VoiceAudioNotFound, "角色包服务未初始化")
		return
	}
	lineID := r.PathValue("lineId")
	resolved, err := h.packs.ResolveActiveVoicePackAudio(r.Context(), lineID)
	if err != nil {
		h.writeVoicePackError(w, requestIDFromContext(r.Context()), err)
		return
	}
	reqPack := strings.TrimSpace(r.URL.Query().Get("p"))
	if reqPack != "" && !strings.EqualFold(reqPack, resolved.PackID) {
		writeCodedError(w, h.logger, errcode.VoiceAudioNotFound, "请求的角色包音频与当前激活角色包不匹配")
		return
	}
	reqV := strings.TrimSpace(r.URL.Query().Get("v"))
	immutable := reqPack != "" && strings.EqualFold(reqPack, resolved.PackID) && reqV != "" && reqV == resolved.VersionTag
	serveStaticMediaFile(w, r, h.logger, resolved.Path, resolved.MimeType, versionedCacheControl(immutable), errcode.VoiceAudioNotFound, "角色语音包音频")
}

func (h *voicePackHandlers) handleStudioGetVoicePack(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	view, err := h.packs.GetVoicePack(r.Context(), id, false)
	if err != nil {
		h.writeVoicePackError(w, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *voicePackHandlers) handleStudioUpdateVoicePack(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req protocol.UpdateVoicePackRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	view, err := h.packs.SaveVoicePackScripts(r.Context(), id, req)
	if err != nil {
		h.writeVoicePackError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *voicePackHandlers) handleStudioUploadVoicePackLineAudio(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	id := r.PathValue("id")
	lineID := r.PathValue("lineId")

	if err := h.packs.ValidateWritablePackID(id); err != nil {
		h.writeVoicePackError(w, reqID, err)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, pack.MaxVoicePackAudioBytes+(2<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, "请使用 multipart/form-data 上传语音文件")
		return
	}

	var (
		audioData    []byte
		origFilename string
		fileSeen     bool
	)
	for {
		part, nextErr := mr.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(nextErr, &maxBytesErr) {
				writeCodedError(w, h.logger, errcode.MediaTooLarge, "语音文件体积超出 16MB 限制")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "解析语音上传表单失败")
			return
		}
		if part.FormName() == "file" {
			if fileSeen {
				_ = part.Close()
				writeCodedError(w, h.logger, errcode.InvalidMultipart, "单次请求仅允许上传一个语音文件")
				return
			}
			fileSeen = true
			origFilename = strings.TrimSpace(part.FileName())
			raw, readErr := readBoundedPart(part, pack.MaxVoicePackAudioBytes)
			_ = part.Close()
			if readErr != nil {
				writeMultipartReadError(w, h.logger, readErr, "语音文件体积超出 16MB 限制")
				return
			}
			audioData = raw
		} else {
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			_ = part.Close()
		}
	}

	if !fileSeen || len(audioData) == 0 {
		writeCodedError(w, h.logger, errcode.MissingFile, "请选择要上传的 WAV / MP3 / OGG 语音文件")
		return
	}

	view, err := h.packs.SaveVoicePackLineAudio(r.Context(), id, lineID, audioData, origFilename)
	if err != nil {
		h.writeVoicePackError(w, reqID, err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *voicePackHandlers) handleStudioDeleteVoicePackLineAudio(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	lineID := r.PathValue("lineId")
	view, err := h.packs.DeleteVoicePackLineAudio(r.Context(), id, lineID)
	if err != nil {
		h.writeVoicePackError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *voicePackHandlers) handleStudioGetVoicePackAudio(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	lineID := r.PathValue("lineId")
	resolved, err := h.packs.ResolveVoicePackAudio(r.Context(), id, lineID)
	if err != nil {
		h.writeVoicePackError(w, requestIDFromContext(r.Context()), err)
		return
	}
	reqV := strings.TrimSpace(r.URL.Query().Get("v"))
	cacheControl := versionedCacheControl(reqV != "" && reqV == resolved.VersionTag)
	serveStaticMediaFile(w, r, h.logger, resolved.Path, resolved.MimeType, cacheControl, errcode.VoiceAudioNotFound, "角色语音包音频")
}

func (h *voicePackHandlers) handleStudioSynthesizeVoicePack(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	id := r.PathValue("id")
	if err := h.packs.ValidateWritablePackID(id); err != nil {
		h.writeVoicePackError(w, reqID, err)
		return
	}
	if h.sensory == nil {
		writeCodedError(w, h.logger, errcode.SensoryUnavailable, "语音合成服务未初始化")
		return
	}

	var req protocol.SynthesizeVoicePackRequest
	if err := decodeOptionalJSONBody(w, r, &req, maxJSONBytes); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}

	resp, err := h.packs.SynthesizeVoicePack(r.Context(), id, req, func(opCtx context.Context, text, language, speakerSlot string) ([]byte, string, error) {
		res, synthErr := h.sensory.SynthesizeForPack(opCtx, id, text, language, speakerSlot)
		if synthErr != nil {
			h.logger.Warn("voice pack line synthesize failed", "requestId", reqID, "packId", id, "error", sensory.SanitizeText(synthErr.Error()))
			return nil, "", errors.New(sanitizePublicSynthError(synthErr))
		}
		return res.Audio, res.MimeType, nil
	})
	if err != nil {
		h.writeVoicePackError(w, reqID, err)
		return
	}
	if resp.Synthesized > 0 {
		publishPetSyncEvent(h.petSync, "pet_assets_updated", "", nil)
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *voicePackHandlers) writeVoicePackError(w http.ResponseWriter, reqID string, err error) {
	switch {
	case errors.Is(err, pack.ErrInvalidPackID):
		writeCodedError(w, h.logger, errcode.InvalidPackID, publicPackErrorDetail(err, pack.ErrInvalidPackID, "角色包标识无效"))
	case errors.Is(err, pack.ErrInvalidVoicePack):
		writeCodedError(w, h.logger, errcode.InvalidVoicePack, publicPackErrorDetail(err, pack.ErrInvalidVoicePack, "语音包配置参数无效"))
	case errors.Is(err, pack.ErrInvalidMedia):
		writeCodedError(w, h.logger, errcode.InvalidMedia, publicPackErrorDetail(err, pack.ErrInvalidMedia, "音频文件格式或内容无效"))
	case errors.Is(err, pack.ErrPackNotFound), errors.Is(err, pack.ErrManifestMissing):
		writeCodedError(w, h.logger, errcode.PackNotFound, "角色包不存在")
	case errors.Is(err, pack.ErrVoiceLineNotFound):
		writeCodedError(w, h.logger, errcode.VoiceLineNotFound, "")
	case errors.Is(err, pack.ErrVoiceSlotNotFound):
		writeCodedError(w, h.logger, errcode.VoiceSlotNotFound, "")
	case errors.Is(err, pack.ErrVoiceAudioMissing):
		writeCodedError(w, h.logger, errcode.VoiceAudioNotFound, "该台词尚未生成或上传音频")
	case errors.Is(err, pack.ErrVoicePackSynthBusy):
		writeCodedError(w, h.logger, errcode.VoicePackSynthBusy, publicPackErrorDetail(err, pack.ErrVoicePackSynthBusy, "该角色包正在合成语音，请稍候"))
	case errors.Is(err, pack.ErrMediaTooLarge):
		writeCodedError(w, h.logger, errcode.MediaTooLarge, publicPackErrorDetail(err, pack.ErrMediaTooLarge, "音频文件体积超出上限"))
	default:
		h.logger.Error("voice pack operation failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.VoicePackOperationFailed, "")
	}
}

func sanitizePublicSynthError(err error) string {
	switch {
	case errors.Is(err, sensory.ErrSlotDisabled):
		return "语音合成槽位已关闭"
	case errors.Is(err, sensory.ErrTTSInterrupted):
		return "语音合成已打断"
	case errors.Is(err, context.DeadlineExceeded):
		return "语音合成超时，请稍后重试"
	case errors.Is(err, context.Canceled):
		return "语音合成已取消"
	case errors.Is(err, pack.ErrMediaTooLarge):
		return "合成音频体积超出 16MB 上限"
	case errors.Is(err, pack.ErrInvalidMedia):
		return "合成返回的音频格式无效"
	case errors.Is(err, pack.ErrVoiceLineNotFound):
		return "目标台词条目不存在"
	}
	msg := strings.TrimSpace(sensory.SanitizeText(err.Error()))
	msg = windowsAbsPathPattern.ReplaceAllString(msg, "[path]")
	msg = uncPathPattern.ReplaceAllString(msg, "[path]")
	msg = unixSystemPathPattern.ReplaceAllString(msg, "${1}[path]")
	if msg == "" || (strings.Contains(msg, "[path]") && len(strings.TrimSpace(strings.ReplaceAll(msg, "[path]", ""))) < 4) {
		return "语音合成失败，请检查本地语音模型或接口配置"
	}
	runes := []rune(msg)
	if len(runes) > 180 {
		return string(runes[:180]) + "..."
	}
	return msg
}
