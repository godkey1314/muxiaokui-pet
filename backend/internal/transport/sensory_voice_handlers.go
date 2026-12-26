package transport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/engine"
	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/sensory"
)

const maxVoiceAudioBodyBytes = 12 << 20 // Allows up to ~8 MiB audio encoded as base64 in JSON

type sensoryVoiceHandlers struct {
	logger  *slog.Logger
	sensory *sensory.Service
	voice   *engine.VoicePipeline
}

func (h *sensoryVoiceHandlers) handleGetVoiceStatus(w http.ResponseWriter, _ *http.Request) {
	if h.sensory == nil {
		writeJSON(w, h.logger, http.StatusOK, protocol.VoiceRuntimeStatusResponse{State: "stopped"})
		return
	}
	writeJSON(w, h.logger, http.StatusOK, h.sensory.VoiceRuntimeStatus())
}

func (h *sensoryVoiceHandlers) handleListSensory(w http.ResponseWriter, r *http.Request) {
	resp, err := h.sensory.ListConfigs(r.Context())
	if err != nil {
		h.logger.Error("list sensory configs failed", "requestId", requestIDFromContext(r.Context()), "error", err)
		writeCodedError(w, h.logger, errcode.SensoryListFailed, "")
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *sensoryVoiceHandlers) handleUpdateSensory(w http.ResponseWriter, r *http.Request) {
	slot := r.PathValue("slot")
	var req protocol.UpdateSensoryRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	view, err := h.sensory.UpdateConfig(r.Context(), slot, req)
	if err != nil {
		switch {
		case errors.Is(err, sensory.ErrInvalidSlot):
			writeCodedError(w, h.logger, errcode.InvalidSensoryConfig, "非法的感官槽位（仅支持 stt / tts；大脑配置归属 DSH）")
		case errors.Is(err, sensory.ErrInvalidMode):
			writeCodedError(w, h.logger, errcode.InvalidSensoryConfig, "非法的运行模式（仅支持 local / api / disabled）")
		case errors.Is(err, sensory.ErrInvalidEndpoint):
			writeCodedError(w, h.logger, errcode.InvalidSensoryConfig, "第三方 API 地址必须是合法的 http/https URL")
		default:
			h.logger.Error("update sensory config failed", "requestId", requestIDFromContext(r.Context()), "slot", slot, "error", err)
			writeCodedError(w, h.logger, errcode.SensoryUpdateFailed, "")
		}
		return
	}
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *sensoryVoiceHandlers) handleTestSensory(w http.ResponseWriter, r *http.Request) {
	slot := r.PathValue("slot")
	var req protocol.SensoryTestRequest
	if err := decodeOptionalJSONBody(w, r, &req, maxVoiceAudioBodyBytes); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}

	timeout := 20 * time.Second
	switch slot {
	case "tts":
		timeout = 180 * time.Second
	case "stt":
		timeout = 60 * time.Second
	}
	testCtx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	res, err := h.sensory.TestSlotWithOptions(testCtx, slot, req)
	if err != nil {
		if errors.Is(err, sensory.ErrInvalidSlot) {
			writeCodedError(w, h.logger, errcode.InvalidSlot, "非法的感官槽位")
			return
		}
		h.logger.Error("test sensory slot failed", "requestId", requestIDFromContext(r.Context()), "slot", slot, "error", err)
		writeCodedError(w, h.logger, errcode.SensoryTestFailed, "")
		return
	}
	writeJSON(w, h.logger, http.StatusOK, res)
}

func (h *sensoryVoiceHandlers) handleVoiceTranscribe(w http.ResponseWriter, r *http.Request) {
	var (
		audioWAV []byte
		language string
	)
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if strings.HasPrefix(mediaType, "audio/") || mediaType == "application/octet-stream" {
		r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeCodedError(w, h.logger, errcode.RequestTooLarge, "音频体积超出 8MB 限制")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidAudio, "")
			return
		}
		audioWAV = raw
		language = strings.TrimSpace(r.URL.Query().Get("language"))
	} else {
		var req protocol.VoiceTranscribeRequest
		if err := decodeJSONBodyWithLimit(w, r, &req, maxVoiceAudioBodyBytes); err != nil {
			writeDecodeError(w, h.logger, err)
			return
		}
		decoded, err := sensory.DecodeBase64Audio(req.AudioBase64, 8<<20)
		if err != nil {
			writeCodedError(w, h.logger, errcode.InvalidAudio, err.Error())
			return
		}
		audioWAV = decoded
		language = strings.TrimSpace(req.Language)
	}

	opCtx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res, mode, err := h.sensory.Transcribe(opCtx, audioWAV, "speech.wav", language)
	if err != nil {
		switch {
		case errors.Is(err, sensory.ErrInvalidInput):
			writeCodedError(w, h.logger, errcode.InvalidAudio, sensory.SanitizeText(err.Error()))
		case errors.Is(err, sensory.ErrVoiceFeatureDisabled):
			writeCodedError(w, h.logger, errcode.VoiceFeatureDisabled, "语音通话未开启，已拒绝启动语音识别引擎")
		case errors.Is(err, sensory.ErrVoiceStopping):
			writeCodedError(w, h.logger, errcode.VoiceStopping, "语音识别引擎正在停止并释放资源，请稍候")
		case errors.Is(err, sensory.ErrSlotDisabled):
			writeCodedError(w, h.logger, errcode.STTDisabled, "")
		default:
			writeCodedError(w, h.logger, errcode.VoiceTranscribeFailed, sensory.SanitizeText(err.Error()))
		}
		return
	}
	writeJSON(w, h.logger, http.StatusOK, protocol.VoiceTranscribeResponse{
		Text:            res.Text,
		Language:        res.Language,
		Emotion:         res.Emotion,
		Events:          res.Events,
		LatencyMS:       res.LatencyMS,
		AudioDurationMS: res.AudioDurationMS,
		Device:          res.Device,
		Mode:            mode,
	})
}

func (h *sensoryVoiceHandlers) handleVoiceTurnCheck(w http.ResponseWriter, r *http.Request) {
	var (
		audioWAV  []byte
		threshold float64
	)
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if strings.HasPrefix(mediaType, "audio/") || mediaType == "application/octet-stream" {
		r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				writeCodedError(w, h.logger, errcode.RequestTooLarge, "音频体积超出 8MB 限制")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidAudio, "")
			return
		}
		audioWAV = raw
		if rawTh := strings.TrimSpace(r.URL.Query().Get("threshold")); rawTh != "" {
			parsed, err := strconv.ParseFloat(rawTh, 64)
			if err != nil {
				writeCodedError(w, h.logger, errcode.InvalidThreshold, "")
				return
			}
			threshold = parsed
		}
	} else {
		var req protocol.VoiceTurnCheckRequest
		if err := decodeJSONBodyWithLimit(w, r, &req, maxVoiceAudioBodyBytes); err != nil {
			writeDecodeError(w, h.logger, err)
			return
		}
		decoded, err := sensory.DecodeBase64Audio(req.AudioBase64, 8<<20)
		if err != nil {
			writeCodedError(w, h.logger, errcode.InvalidAudio, err.Error())
			return
		}
		audioWAV = decoded
		threshold = req.Threshold
	}

	opCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	res, err := h.sensory.CheckVoiceTurn(opCtx, audioWAV, "turn.wav", threshold)
	if err != nil {
		switch {
		case errors.Is(err, sensory.ErrInvalidInput):
			writeCodedError(w, h.logger, errcode.InvalidTurnCheck, sensory.SanitizeText(err.Error()))
		case errors.Is(err, sensory.ErrVoiceFeatureDisabled):
			writeCodedError(w, h.logger, errcode.VoiceFeatureDisabled, "语音通话未开启，已拒绝启动语音识别引擎")
		case errors.Is(err, sensory.ErrVoiceStopping):
			writeCodedError(w, h.logger, errcode.VoiceStopping, "语音识别引擎正在停止并释放资源，请稍候")
		default:
			writeCodedError(w, h.logger, errcode.VoiceTurnCheckFailed, sensory.SanitizeText(err.Error()))
		}
		return
	}
	writeJSON(w, h.logger, http.StatusOK, res)
}

func (h *sensoryVoiceHandlers) handleVoiceSynthesize(w http.ResponseWriter, r *http.Request) {
	var req protocol.VoiceSynthesizeRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	started := time.Now()
	reqID := requestIDFromContext(r.Context())
	textChars := utf8.RuneCountInString(strings.TrimSpace(req.Text))
	opCtx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()

	res, mode, err := h.sensory.Synthesize(opCtx, req.Text, req.Language, req.Voice)
	if err != nil {
		elapsedMS := time.Since(started).Milliseconds()
		switch {
		case errors.Is(err, sensory.ErrInvalidInput):
			h.logger.Warn("voice synthesize rejected", "event", "voice_synth_done", "requestId", reqID, "textChars", textChars, "mode", mode, "totalMs", elapsedMS, "outcome", "invalid_input", "error", sensory.SanitizeText(err.Error()))
			writeCodedError(w, h.logger, errcode.InvalidText, sensory.SanitizeText(err.Error()))
		case errors.Is(err, sensory.ErrVoiceFeatureDisabled):
			writeCodedError(w, h.logger, errcode.VoiceFeatureDisabled, "对话语音播报未开启，已拒绝启动语音合成引擎")
		case errors.Is(err, sensory.ErrVoiceStopping):
			writeCodedError(w, h.logger, errcode.VoiceStopping, "语音合成引擎正在停止并释放显存，请稍候")
		case errors.Is(err, sensory.ErrSlotDisabled):
			h.logger.Warn("voice synthesize skipped", "event", "voice_synth_done", "requestId", reqID, "textChars", textChars, "mode", mode, "totalMs", elapsedMS, "outcome", "disabled")
			writeCodedError(w, h.logger, errcode.TTSDisabled, "")
		case errors.Is(err, sensory.ErrTTSInterrupted):
			h.logger.Info("voice synthesize interrupted", "event", "voice_synth_done", "requestId", reqID, "textChars", textChars, "mode", mode, "totalMs", elapsedMS, "outcome", "interrupted")
			writeCodedError(w, h.logger, errcode.TTSInterrupted, "")
		case errors.Is(err, context.Canceled):
			if r.Context().Err() != nil {
				h.logger.Info("voice synthesize client canceled", "event", "voice_synth_done", "requestId", reqID, "textChars", textChars, "mode", mode, "totalMs", elapsedMS, "outcome", "client_canceled")
				return
			}
			h.logger.Info("voice synthesize interrupted", "event", "voice_synth_done", "requestId", reqID, "textChars", textChars, "mode", mode, "totalMs", elapsedMS, "outcome", "interrupted")
			writeCodedError(w, h.logger, errcode.TTSInterrupted, "")
		default:
			h.logger.Warn("voice synthesize failed", "event", "voice_synth_done", "requestId", reqID, "textChars", textChars, "mode", mode, "totalMs", elapsedMS, "outcome", "error", "error", sensory.SanitizeText(err.Error()))
			writeCodedError(w, h.logger, errcode.VoiceSynthesizeFailed, sensory.SanitizeText(err.Error()))
		}
		return
	}
	h.logger.Info(
		"voice synthesize completed",
		"event", "voice_synth_done",
		"requestId", reqID,
		"textChars", textChars,
		"mode", mode,
		"audioDurationMs", res.AudioDurationMS,
		"latencyMs", res.LatencyMS,
		"totalMs", time.Since(started).Milliseconds(),
		"bytes", len(res.Audio),
		"device", res.Device,
		"outcome", "ok",
	)
	mimeType := res.MimeType
	if mimeType == "" {
		mimeType = "audio/wav"
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if res.SampleRate > 0 {
		w.Header().Set("X-Sample-Rate", strconv.Itoa(res.SampleRate))
	}
	if res.AudioDurationMS > 0 {
		w.Header().Set("X-Audio-Duration-Ms", strconv.FormatInt(res.AudioDurationMS, 10))
	}
	if res.LatencyMS > 0 {
		w.Header().Set("X-Latency-Ms", strconv.FormatInt(res.LatencyMS, 10))
	}
	if res.Device != "" {
		w.Header().Set("X-Inference-Device", res.Device)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(res.Audio)
}

func (h *sensoryVoiceHandlers) handleVoiceSynthesizeStream(w http.ResponseWriter, r *http.Request) {
	var req protocol.VoiceSynthesizeRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	started := time.Now()
	reqID := requestIDFromContext(r.Context())
	textChars := utf8.RuneCountInString(strings.TrimSpace(req.Text))
	opCtx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()

	streamRes, mode, err := h.sensory.SynthesizeStream(opCtx, req.Text, req.Language, req.Voice, req.ChunkSize)
	if err != nil {
		elapsedMS := time.Since(started).Milliseconds()
		switch {
		case errors.Is(err, sensory.ErrInvalidInput):
			h.logger.Warn("voice stream rejected", "event", "voice_stream_done", "requestId", reqID, "textChars", textChars, "mode", mode, "totalMs", elapsedMS, "outcome", "invalid_input", "error", sensory.SanitizeText(err.Error()))
			writeCodedError(w, h.logger, errcode.InvalidText, sensory.SanitizeText(err.Error()))
		case errors.Is(err, sensory.ErrVoiceFeatureDisabled):
			writeCodedError(w, h.logger, errcode.VoiceFeatureDisabled, "对话语音播报未开启，已拒绝启动语音合成引擎")
		case errors.Is(err, sensory.ErrVoiceStopping):
			writeCodedError(w, h.logger, errcode.VoiceStopping, "语音合成引擎正在停止并释放显存，请稍候")
		case errors.Is(err, sensory.ErrSlotDisabled):
			h.logger.Warn("voice stream skipped", "event", "voice_stream_done", "requestId", reqID, "textChars", textChars, "mode", mode, "totalMs", elapsedMS, "outcome", "disabled")
			writeCodedError(w, h.logger, errcode.TTSDisabled, "")
		case errors.Is(err, sensory.ErrTTSInterrupted):
			h.logger.Info("voice stream interrupted", "event", "voice_stream_done", "requestId", reqID, "textChars", textChars, "mode", mode, "totalMs", elapsedMS, "outcome", "interrupted")
			writeCodedError(w, h.logger, errcode.TTSInterrupted, "")
		case errors.Is(err, context.Canceled):
			if r.Context().Err() != nil {
				h.logger.Info("voice stream client canceled", "event", "voice_stream_done", "requestId", reqID, "textChars", textChars, "mode", mode, "totalMs", elapsedMS, "outcome", "client_canceled")
				return
			}
			h.logger.Info("voice stream interrupted", "event", "voice_stream_done", "requestId", reqID, "textChars", textChars, "mode", mode, "totalMs", elapsedMS, "outcome", "interrupted")
			writeCodedError(w, h.logger, errcode.TTSInterrupted, "")
		default:
			h.logger.Warn("voice stream failed", "event", "voice_stream_done", "requestId", reqID, "textChars", textChars, "mode", mode, "totalMs", elapsedMS, "outcome", "error", "error", sensory.SanitizeText(err.Error()))
			writeCodedError(w, h.logger, errcode.VoiceSynthesizeFailed, sensory.SanitizeText(err.Error()))
		}
		return
	}
	defer streamRes.Body.Close()

	mimeType := streamRes.MimeType
	if mimeType == "" {
		mimeType = "audio/pcm"
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if streamRes.SampleRate > 0 {
		w.Header().Set("X-Sample-Rate", strconv.Itoa(streamRes.SampleRate))
	}
	if streamRes.Channels > 0 {
		w.Header().Set("X-Channels", strconv.Itoa(streamRes.Channels))
	}
	if streamRes.SampleFormat != "" {
		w.Header().Set("X-Sample-Format", streamRes.SampleFormat)
	}
	if streamRes.Device != "" {
		w.Header().Set("X-Inference-Device", streamRes.Device)
	}
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	_ = rc.Flush()
	buf := make([]byte, 4096)
	var bytesWritten int64
	var ttfaMS int64 = -1
	outcome := "ok"
	var streamErr error
	for {
		n, readErr := streamRes.Body.Read(buf)
		if n > 0 {
			if ttfaMS < 0 {
				ttfaMS = time.Since(started).Milliseconds()
			}
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				outcome = "write_error"
				streamErr = writeErr
				break
			}
			bytesWritten += int64(n)
			_ = rc.Flush()
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				if r.Context().Err() != nil {
					outcome = "client_canceled"
				} else if errors.Is(readErr, context.Canceled) {
					outcome = "interrupted"
				} else {
					outcome = "read_error"
				}
				streamErr = readErr
			}
			break
		}
	}

	var audioApproxMS int64
	channels := streamRes.Channels
	if channels <= 0 {
		channels = 1
	}
	if strings.HasPrefix(strings.ToLower(mimeType), "audio/pcm") && streamRes.SampleRate > 0 && bytesWritten > 0 {
		audioApproxMS = (bytesWritten * 1000) / int64(streamRes.SampleRate*channels*2)
	}
	totalMS := time.Since(started).Milliseconds()
	if ttfaMS < 0 {
		ttfaMS = totalMS
	}
	if outcome == "read_error" || outcome == "write_error" {
		h.logger.Warn(
			"voice stream ended abnormally",
			"event", "voice_stream_done",
			"requestId", reqID,
			"textChars", textChars,
			"mode", mode,
			"bytes", bytesWritten,
			"audioApproxMs", audioApproxMS,
			"ttfaMs", ttfaMS,
			"totalMs", totalMS,
			"device", streamRes.Device,
			"outcome", outcome,
			"error", sensory.SanitizeText(streamErr.Error()),
		)
	} else {
		h.logger.Info(
			"voice stream completed",
			"event", "voice_stream_done",
			"requestId", reqID,
			"textChars", textChars,
			"mode", mode,
			"bytes", bytesWritten,
			"audioApproxMs", audioApproxMS,
			"ttfaMs", ttfaMS,
			"totalMs", totalMS,
			"device", streamRes.Device,
			"outcome", outcome,
		)
	}
}

func (h *sensoryVoiceHandlers) handleVoiceInterrupt(w http.ResponseWriter, r *http.Request) {
	interrupted := false
	if h.voice != nil {
		interrupted = h.voice.Interrupt()
	} else if h.sensory != nil {
		interrupted = h.sensory.InterruptTTS(r.Context())
	}
	h.logger.Info("voice interrupt handled", "event", "voice_interrupt", "requestId", requestIDFromContext(r.Context()), "interrupted", interrupted)
	writeJSON(w, h.logger, http.StatusOK, protocol.VoiceInterruptResponse{Interrupted: interrupted})
}
