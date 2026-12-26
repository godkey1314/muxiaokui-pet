package sensory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/voice"
)

const (
	ttsWarmupOutcomeMessage   = "本地语音模型预热未完成，请检查模型文件是否完整或稍后重试"
	sttWarmupOutcomeMessage   = "本地语音识别模型预热未完成，请检查模型文件是否完整或稍后重试"
	voiceWarmupOutcomeMessage = "本地语音服务预热未完成，请检查模型文件是否完整或稍后重试"
	voiceWarmupGenericError   = "本地语音服务暂时不可用，可先文字聊，稍后会自动重试"
)

// WarmupLocalTTS preloads only local GPU Qwen3-TTS weights (and base clone prompt when applicable).
func (s *Service) WarmupLocalTTS(ctx context.Context) {
	if s.warmup.IsWarmupInFlight("tts") || ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	warmer := s.voiceWarmer
	checker := s.checker
	packs := s.packs
	s.mu.Unlock()
	if warmer == nil || checker == nil {
		return
	}

	var payload voice.WarmupPayload
	if ttsCfg, err := s.configs.GetRuntime(ctx, "tts"); err == nil && ttsCfg.Mode == "local" {
		if prepared, ready, prepErr := s.prepareLocalTTSRequest(ctx, checker, packs, ttsCfg, "", "", false); prepErr == nil && ready {
			payload.TTSModelDir = prepared.modelDir
			payload.TTSSpeaker = prepared.speaker
			payload.RefAudioPath = prepared.refAudioPath
			payload.RefText = prepared.refText
		}
	}
	if payload.TTSModelDir == "" {
		s.warmup.ClearIdle("tts")
		s.notifyStateChange()
		return
	}
	if ctrl, ok := warmer.(VoiceSidecarIdleController); ok {
		ctrl.ClearIdleStopOverride()
	}
	targetKey := strings.Join([]string{payload.TTSModelDir, payload.TTSSpeaker, payload.RefAudioPath, payload.RefText}, "\x00")
	if inspector, ok := warmer.(VoiceWarmupInspector); ok {
		snap := inspector.WarmupSnapshot()
		if snap.State == "ready" && snap.Warmed["tts"] && s.warmup.IsAlreadyWarmed("tts", targetKey) {
			return
		}
	}

	if ctx.Err() != nil || !s.warmup.TryBeginWarmup("tts") {
		return
	}
	s.notifyStateChange()
	defer func() {
		s.warmup.EndWarmup("tts")
		s.notifyStateChange()
	}()

	out, err := warmer.Warmup(ctx, payload)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, voice.ErrSidecarStopped) {
			rawErr := voice.SanitizeText(err.Error())
			s.warmup.RecordFailure("tts", voiceWarmupErrorMessage(err))
			s.logger.Info("background local tts warmup skipped", "reason", rawErr)
		}
		return
	}
	sanitizedErrors := make(map[string]string, len(out.Errors))
	for k, v := range out.Errors {
		sanitizedErrors[k] = voice.SanitizeText(v)
	}
	if !out.OK {
		s.warmup.RecordFailure("tts", ttsWarmupOutcomeMessage)
	} else {
		s.warmup.RecordSuccess("tts", targetKey)
	}
	s.logger.Info("local tts sidecar warmup completed",
		"elapsedMs", out.ElapsedMS,
		"ttsDevice", out.TTSDevice,
		"warmed", out.Warmed,
		"errors", sanitizedErrors,
	)
}

// WarmupLocalSTT preloads only pure-CPU SenseVoice STT and Smart Turn ONNX models (0 MB VRAM).
func (s *Service) WarmupLocalSTT(ctx context.Context) {
	if s.warmup.IsWarmupInFlight("stt") || ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	warmer := s.sttWarmer
	checker := s.checker
	rtDir := s.runtimeDir
	s.mu.Unlock()
	if warmer == nil || checker == nil {
		return
	}

	var payload voice.WarmupPayload
	if sttCfg, err := s.configs.GetRuntime(ctx, "stt"); err == nil && sttCfg.Mode == "local" {
		if modelPath, ok, findErr := checker.FindReadyModelForSlot(ctx, "stt", sttCfg.ProviderID); findErr == nil && ok {
			payload.STTModelDir = filepath.Dir(modelPath)
			payload.STTLanguage = defaultSTTLanguage
		}
	}
	if rtDir != "" && payload.STTModelDir != "" {
		turnPath := filepath.Join(rtDir, filepath.FromSlash(protocol.SmartTurnModelRelPath))
		if info, err := os.Stat(turnPath); err == nil && !info.IsDir() && info.Size() == protocol.SmartTurnModelSizeBytes {
			payload.TurnModelPath = turnPath
		}
	}
	if payload.STTModelDir == "" {
		s.warmup.ClearIdle("stt")
		s.notifyStateChange()
		return
	}
	if ctrl, ok := warmer.(VoiceSidecarIdleController); ok {
		ctrl.ClearIdleStopOverride()
	}
	targetKey := strings.Join([]string{payload.STTModelDir, payload.STTLanguage, payload.TurnModelPath}, "\x00")
	if inspector, ok := warmer.(VoiceWarmupInspector); ok {
		snap := inspector.WarmupSnapshot()
		if snap.State == "ready" && snap.Warmed["stt"] && (payload.TurnModelPath == "" || snap.Warmed["turn"]) && s.warmup.IsAlreadyWarmed("stt", targetKey) {
			return
		}
	}

	if ctx.Err() != nil || !s.warmup.TryBeginWarmup("stt") {
		return
	}
	s.notifyStateChange()
	defer func() {
		s.warmup.EndWarmup("stt")
		s.notifyStateChange()
	}()

	out, err := warmer.Warmup(ctx, payload)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, voice.ErrSidecarStopped) {
			rawErr := voice.SanitizeText(err.Error())
			s.warmup.RecordFailure("stt", voiceWarmupErrorMessage(err))
			s.logger.Info("background local stt warmup skipped", "reason", rawErr)
		}
		return
	}
	sanitizedErrors := make(map[string]string, len(out.Errors))
	for k, v := range out.Errors {
		sanitizedErrors[k] = voice.SanitizeText(v)
	}
	if !out.OK {
		s.warmup.RecordFailure("stt", sttWarmupOutcomeMessage)
	} else {
		s.warmup.RecordSuccess("stt", targetKey)
	}
	s.logger.Info("local stt sidecar warmup completed",
		"elapsedMs", out.ElapsedMS,
		"warmed", out.Warmed,
		"errors", sanitizedErrors,
	)
}

// WarmupLocalVoice inspects active local STT/TTS/SmartTurn readiness and preloads installed local assets
// in the voice sidecar so first-turn speech does not stall behind cold PyTorch/Qwen3-TTS initialization.
func (s *Service) WarmupLocalVoice(ctx context.Context) {
	s.mu.Lock()
	split := s.splitVoice
	s.mu.Unlock()
	if split {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			s.WarmupLocalTTS(ctx)
		}()
		go func() {
			defer wg.Done()
			s.WarmupLocalSTT(ctx)
		}()
		wg.Wait()
		return
	}

	if s.warmup.IsWarmupInFlight("tts") || ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	warmer := s.voiceWarmer
	checker := s.checker
	packs := s.packs
	rtDir := s.runtimeDir
	s.mu.Unlock()
	if warmer == nil || checker == nil {
		return
	}

	var payload voice.WarmupPayload
	if ttsCfg, err := s.configs.GetRuntime(ctx, "tts"); err == nil && ttsCfg.Mode == "local" {
		if prepared, ready, prepErr := s.prepareLocalTTSRequest(ctx, checker, packs, ttsCfg, "", "", false); prepErr == nil && ready {
			payload.TTSModelDir = prepared.modelDir
			payload.TTSSpeaker = prepared.speaker
			payload.RefAudioPath = prepared.refAudioPath
			payload.RefText = prepared.refText
		}
	}
	if sttCfg, err := s.configs.GetRuntime(ctx, "stt"); err == nil && sttCfg.Mode == "local" {
		if modelPath, ok, findErr := checker.FindReadyModelForSlot(ctx, "stt", sttCfg.ProviderID); findErr == nil && ok {
			payload.STTModelDir = filepath.Dir(modelPath)
			payload.STTLanguage = defaultSTTLanguage
		}
	}
	if rtDir != "" && (payload.TTSModelDir != "" || payload.STTModelDir != "") {
		turnPath := filepath.Join(rtDir, filepath.FromSlash(protocol.SmartTurnModelRelPath))
		if info, err := os.Stat(turnPath); err == nil && !info.IsDir() && info.Size() == protocol.SmartTurnModelSizeBytes {
			payload.TurnModelPath = turnPath
		}
	}
	if payload.TTSModelDir == "" && payload.STTModelDir == "" {
		s.warmup.ClearIdle("tts")
		return
	}

	if ctx.Err() != nil || !s.warmup.TryBeginWarmup("tts") {
		return
	}
	s.notifyStateChange()
	defer func() {
		s.warmup.EndWarmup("tts")
		s.notifyStateChange()
	}()

	out, err := warmer.Warmup(ctx, payload)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, voice.ErrSidecarStopped) {
			rawErr := voice.SanitizeText(err.Error())
			s.warmup.RecordFailure("tts", voiceWarmupErrorMessage(err))
			s.logger.Info("background local voice warmup skipped", "reason", rawErr)
		}
		return
	}
	sanitizedErrors := make(map[string]string, len(out.Errors))
	for k, v := range out.Errors {
		sanitizedErrors[k] = voice.SanitizeText(v)
	}
	if !out.OK {
		s.warmup.RecordFailure("tts", voiceWarmupOutcomeMessage)
	} else {
		s.warmup.RecordSuccess("tts", "")
	}
	s.logger.Info("local voice sidecar warmup completed",
		"elapsedMs", out.ElapsedMS,
		"ttsDevice", out.TTSDevice,
		"warmed", out.Warmed,
		"errors", sanitizedErrors,
	)
}

// voiceWarmupErrorMessage maps low-level sidecar failures to concise player-facing text.
func voiceWarmupErrorMessage(err error) string {
	switch {
	case errors.Is(err, voice.ErrSidecarVenvNotReady),
		errors.Is(err, voice.ErrSidecarNotFound),
		errors.Is(err, context.DeadlineExceeded):
		return voice.FriendlyError(err)
	default:
		return voiceWarmupGenericError
	}
}
