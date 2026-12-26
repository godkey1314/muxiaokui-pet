package sensory

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/provider/stt"
	"muxiaokui-companion/internal/provider/tts"
	"muxiaokui-companion/internal/provider/voice"
)

const voiceReferenceSetupHint = "请到「模型与环境 → 语音合成」上传一段音频或录制一段声音"

// Transcribe routes audio transcription through the active stt slot configuration (local or API).
func (s *Service) Transcribe(ctx context.Context, audioWAV []byte, filename, language string) (stt.TranscribeResult, string, error) {
	if len(audioWAV) == 0 {
		return stt.TranscribeResult{}, "", fmt.Errorf("%w: 音频数据为空", ErrInvalidInput)
	}
	if len(audioWAV) > maxTestAudioInputBytes {
		return stt.TranscribeResult{}, "", fmt.Errorf("%w: 音频体积超过 8MB 限制", ErrInvalidInput)
	}
	cfg, err := s.configs.GetRuntime(ctx, "stt")
	if err != nil {
		return stt.TranscribeResult{}, "", err
	}
	if !voice.IsAdHocStart(ctx) {
		if guardErr := s.checkLiveVoiceAllowed("stt", cfg.Mode); guardErr != nil {
			return stt.TranscribeResult{}, cfg.Mode, guardErr
		}
	}
	s.mu.Lock()
	localProvider := s.localSTT
	apiProvider := s.apiSTT
	s.mu.Unlock()

	switch cfg.Mode {
	case "disabled":
		return stt.TranscribeResult{}, cfg.Mode, ErrSlotDisabled
	case "local":
		if s.checker == nil || localProvider == nil {
			return stt.TranscribeResult{}, cfg.Mode, errors.New("本地语音识别引擎尚未挂载")
		}
		modelPath, ok, err := s.checker.FindReadyModelForSlot(ctx, "stt", cfg.ProviderID)
		if err != nil {
			return stt.TranscribeResult{}, cfg.Mode, err
		}
		if !ok {
			return stt.TranscribeResult{}, cfg.Mode, errors.New("本地 SenseVoice 权重未完整下载（需含 model.int8.onnx 与 tokens.txt）")
		}
		res, err := localProvider.Transcribe(ctx, stt.TranscribeRequest{
			AudioWAV: audioWAV,
			Filename: filename,
			Language: language,
			ModelDir: filepath.Dir(modelPath),
		})
		return res, cfg.Mode, err
	case "api":
		if apiProvider == nil {
			return stt.TranscribeResult{}, cfg.Mode, errors.New("第三方语音识别适配器未初始化")
		}
		if cfg.Endpoint == "" {
			return stt.TranscribeResult{}, cfg.Mode, errors.New("未配置第三方语音识别 API 地址")
		}
		res, err := apiProvider.Transcribe(ctx, stt.TranscribeRequest{
			AudioWAV: audioWAV,
			Filename: filename,
			Language: language,
			Endpoint: cfg.Endpoint,
			Model:    cfg.Model,
			APIKey:   cfg.APIKey,
		})
		return res, cfg.Mode, err
	default:
		return stt.TranscribeResult{}, cfg.Mode, fmt.Errorf("%w: %q", ErrInvalidMode, cfg.Mode)
	}
}

// Synthesize routes speech synthesis through the active tts slot configuration (local or API).
func (s *Service) Synthesize(ctx context.Context, text, language, voiceOverride string) (tts.SynthesizeResult, string, error) {
	return s.synthesizeInternal(ctx, "", text, language, voiceOverride)
}

// SynthesizeForPack routes speech synthesis for a specific character pack ID so local base voice-cloning
// models strictly bind to that pack's ref.wav/refText without cross-pack contamination.
// Fine-tuned custom_voice models remain decoupled from pack ref.wav.
func (s *Service) SynthesizeForPack(ctx context.Context, packID, text, language, voiceOverride string) (tts.SynthesizeResult, error) {
	ctx = voice.WithAdHocStart(ctx)
	defer s.armAdHocIdleReleaseIfInactive("tts")
	res, _, err := s.synthesizeInternal(ctx, strings.TrimSpace(packID), text, language, voiceOverride)
	return res, err
}

func (s *Service) synthesizeInternal(ctx context.Context, packID, text, language, voiceOverride string) (tts.SynthesizeResult, string, error) {
	cleaned := strings.TrimSpace(text)
	if cleaned == "" {
		return tts.SynthesizeResult{}, "", fmt.Errorf("%w: 待合成文本不能为空", ErrInvalidInput)
	}
	if utf8.RuneCountInString(cleaned) > maxSynthesizeTextRunes {
		return tts.SynthesizeResult{}, "", fmt.Errorf("%w: 待合成文本不能超过 %d 字", ErrInvalidInput, maxSynthesizeTextRunes)
	}
	cfg, err := s.configs.GetRuntime(ctx, "tts")
	if err != nil {
		return tts.SynthesizeResult{}, "", err
	}
	if !voice.IsAdHocStart(ctx) {
		if guardErr := s.checkLiveVoiceAllowed("tts", cfg.Mode); guardErr != nil {
			return tts.SynthesizeResult{}, cfg.Mode, guardErr
		}
	}
	s.mu.Lock()
	localProvider := s.localTTS
	apiProvider := s.apiTTS
	packs := s.packs
	s.mu.Unlock()

	opCtx, opCancel := context.WithCancel(ctx)
	opID := s.ttsOps.Register(opCancel)
	defer func() {
		s.ttsOps.Unregister(opID)
		opCancel()
	}()

	switch cfg.Mode {
	case "disabled":
		return tts.SynthesizeResult{}, cfg.Mode, ErrSlotDisabled
	case "local":
		if s.checker == nil || localProvider == nil {
			return tts.SynthesizeResult{}, cfg.Mode, errors.New("本地语音合成引擎尚未挂载")
		}
		prepared, ready, prepErr := s.prepareLocalTTSRequest(opCtx, s.checker, packs, cfg, packID, voiceOverride, true)
		if prepErr != nil {
			return tts.SynthesizeResult{}, cfg.Mode, prepErr
		}
		if !ready {
			return tts.SynthesizeResult{}, cfg.Mode, errors.New("本地 Qwen3-TTS 权重未完整下载，请先点击下载补齐")
		}
		res, err := localProvider.Synthesize(opCtx, tts.SynthesizeRequest{
			Text:         cleaned,
			Language:     language,
			Voice:        prepared.speaker,
			ModelDir:     prepared.modelDir,
			ModelType:    prepared.modelType,
			RefAudioPath: prepared.refAudioPath,
			RefText:      prepared.refText,
		})
		if err != nil && opCtx.Err() != nil && ctx.Err() == nil {
			return tts.SynthesizeResult{}, cfg.Mode, ErrTTSInterrupted
		}
		return res, cfg.Mode, err
	case "api":
		if apiProvider == nil {
			return tts.SynthesizeResult{}, cfg.Mode, errors.New("第三方语音合成适配器未初始化")
		}
		if cfg.Endpoint == "" {
			return tts.SynthesizeResult{}, cfg.Mode, errors.New("未配置第三方语音合成 API 地址")
		}
		targetVoice := strings.TrimSpace(voiceOverride)
		if targetVoice == "" {
			targetVoice = cfg.Voice
		}
		res, err := apiProvider.Synthesize(opCtx, tts.SynthesizeRequest{
			Text:     cleaned,
			Language: language,
			Voice:    targetVoice,
			Endpoint: cfg.Endpoint,
			Model:    cfg.Model,
			APIKey:   cfg.APIKey,
		})
		if err != nil && opCtx.Err() != nil && ctx.Err() == nil {
			return tts.SynthesizeResult{}, cfg.Mode, ErrTTSInterrupted
		}
		return res, cfg.Mode, err
	default:
		return tts.SynthesizeResult{}, cfg.Mode, fmt.Errorf("%w: %q", ErrInvalidMode, cfg.Mode)
	}
}

// SynthesizeStream routes speech synthesis through low-latency chunked PCM streaming when using local Qwen3-TTS,
// falling back seamlessly to a single buffered audio stream for OpenAI-compatible API providers.
func (s *Service) SynthesizeStream(
	ctx context.Context,
	text, language, voiceOverride string,
	chunkSize int,
) (tts.StreamSynthesizeResult, string, error) {
	cleaned := strings.TrimSpace(text)
	if cleaned == "" {
		return tts.StreamSynthesizeResult{}, "", fmt.Errorf("%w: 待合成文本不能为空", ErrInvalidInput)
	}
	if utf8.RuneCountInString(cleaned) > maxSynthesizeTextRunes {
		return tts.StreamSynthesizeResult{}, "", fmt.Errorf("%w: 待合成文本不能超过 %d 字", ErrInvalidInput, maxSynthesizeTextRunes)
	}
	if chunkSize != 0 && (chunkSize < 2 || chunkSize > 16) {
		return tts.StreamSynthesizeResult{}, "", fmt.Errorf("%w: chunkSize 必须为 0 或在 2~16 之间", ErrInvalidInput)
	}
	cfg, err := s.configs.GetRuntime(ctx, "tts")
	if err != nil {
		return tts.StreamSynthesizeResult{}, "", err
	}
	if !voice.IsAdHocStart(ctx) {
		if guardErr := s.checkLiveVoiceAllowed("tts", cfg.Mode); guardErr != nil {
			return tts.StreamSynthesizeResult{}, cfg.Mode, guardErr
		}
	}
	s.mu.Lock()
	localProvider := s.localTTS
	packs := s.packs
	s.mu.Unlock()

	if cfg.Mode == "disabled" {
		return tts.StreamSynthesizeResult{}, cfg.Mode, ErrSlotDisabled
	}
	if cfg.Mode == "local" {
		if streamer, ok := localProvider.(tts.StreamProvider); ok && s.checker != nil {
			opCtx, opCancel := context.WithCancel(ctx)
			opID := s.ttsOps.Register(opCancel)
			cleanupOp := func() {
				s.ttsOps.Unregister(opID)
				opCancel()
			}
			prepared, ready, prepErr := s.prepareLocalTTSRequest(opCtx, s.checker, packs, cfg, "", voiceOverride, true)
			if prepErr != nil {
				cleanupOp()
				return tts.StreamSynthesizeResult{}, cfg.Mode, prepErr
			}
			if !ready {
				cleanupOp()
				return tts.StreamSynthesizeResult{}, cfg.Mode, errors.New("本地 Qwen3-TTS 权重未完整下载，请先点击下载补齐")
			}
			res, sErr := streamer.SynthesizeStream(opCtx, tts.SynthesizeRequest{
				Text:         cleaned,
				Language:     language,
				Voice:        prepared.speaker,
				ModelDir:     prepared.modelDir,
				ModelType:    prepared.modelType,
				RefAudioPath: prepared.refAudioPath,
				RefText:      prepared.refText,
				ChunkSize:    chunkSize,
			})
			if sErr != nil {
				wasInterrupted := opCtx.Err() != nil && ctx.Err() == nil
				cleanupOp()
				if wasInterrupted {
					return tts.StreamSynthesizeResult{}, cfg.Mode, ErrTTSInterrupted
				}
				return tts.StreamSynthesizeResult{}, cfg.Mode, sErr
			}
			res.Body = &cleanupReadCloser{ReadCloser: res.Body, cleanup: cleanupOp}
			return res, cfg.Mode, nil
		}
	}

	res, mode, err := s.Synthesize(ctx, cleaned, language, voiceOverride)
	if err != nil {
		return tts.StreamSynthesizeResult{}, mode, err
	}
	mimeType := res.MimeType
	if mimeType == "" {
		mimeType = "audio/wav"
	}
	return tts.StreamSynthesizeResult{
		Body:       io.NopCloser(bytes.NewReader(res.Audio)),
		MimeType:   mimeType,
		SampleRate: res.SampleRate,
		Channels:   1,
		Device:     res.Device,
	}, mode, nil
}

type cleanupReadCloser struct {
	io.ReadCloser
	cleanup func()
	once    sync.Once
}

func (c *cleanupReadCloser) Close() error {
	var err error
	c.once.Do(func() {
		if c.ReadCloser != nil {
			err = c.ReadCloser.Close()
		}
		if c.cleanup != nil {
			c.cleanup()
		}
	})
	return err
}

type preparedLocalTTS struct {
	modelDir     string
	modelType    string
	speaker      string
	refAudioPath string
	refText      string
}

func (s *Service) prepareLocalTTSRequest(
	ctx context.Context,
	checker LocalModelChecker,
	packs VoiceRefResolver,
	cfg slotRuntimeConfig,
	packID string,
	voiceOverride string,
	requireRefForBase bool,
) (preparedLocalTTS, bool, error) {
	modelPath, ready, err := checker.FindReadyModelForSlot(ctx, "tts", cfg.ProviderID)
	if err != nil {
		return preparedLocalTTS{}, false, err
	}
	if !ready {
		return preparedLocalTTS{}, false, nil
	}
	modelDir := filepath.Dir(modelPath)
	isCustomVoice, defaultSpeaker, speakers := tts.InspectCustomVoiceModelDir(modelDir)
	if isCustomVoice {
		// Fine-tuned custom_voice models are self-contained and never consume pack ref.wav.
		return preparedLocalTTS{
			modelDir:  modelDir,
			modelType: "custom_voice",
			speaker:   resolveCustomVoiceSpeaker(voiceOverride, cfg.Voice, defaultSpeaker, speakers),
		}, true, nil
	}
	var ref pack.VoiceRef
	targetPackID := strings.TrimSpace(packID)
	if packs != nil {
		var (
			resolvedRef pack.VoiceRef
			refErr      error
		)
		if targetPackID != "" {
			if byPack, ok := packs.(VoiceRefByPackResolver); ok {
				resolvedRef, refErr = byPack.ResolveVoiceByPackID(ctx, targetPackID)
			} else {
				refErr = errors.New("角色包加载器不支持按指定角色包解析参考音色")
			}
		} else {
			resolvedRef, refErr = packs.ResolveActiveVoice(ctx)
		}
		if refErr != nil {
			if requireRefForBase {
				return preparedLocalTTS{}, true, errVoiceReferenceUnavailable(refErr)
			}
		} else {
			ref = resolvedRef
		}
	} else if requireRefForBase {
		return preparedLocalTTS{}, true, errVoiceReferenceUnavailable(pack.ErrPackNotFound)
	}
	return preparedLocalTTS{
		modelDir:     modelDir,
		modelType:    "base",
		refAudioPath: ref.RefAudioPath,
		refText:      ref.RefText,
	}, true, nil
}

func matchAllowedSpeaker(candidate string, speakers []string) (string, bool) {
	trimmed := strings.TrimSpace(candidate)
	if trimmed == "" || len(speakers) == 0 {
		return "", false
	}
	for _, spk := range speakers {
		if spk == trimmed {
			return spk, true
		}
	}
	for _, spk := range speakers {
		if strings.EqualFold(spk, trimmed) {
			return spk, true
		}
	}
	return "", false
}

func resolveCustomVoiceSpeaker(voiceOverride, cfgVoice, defaultSpeaker string, speakers []string) string {
	if matched, ok := matchAllowedSpeaker(voiceOverride, speakers); ok {
		return matched
	}
	if matched, ok := matchAllowedSpeaker(cfgVoice, speakers); ok {
		return matched
	}
	if matched, ok := matchAllowedSpeaker(defaultSpeaker, speakers); ok {
		return matched
	}
	if len(speakers) > 0 {
		return speakers[0]
	}
	return ""
}

// errVoiceReferenceUnavailable maps internal lookup failures to actionable player-facing text.
func errVoiceReferenceUnavailable(cause error) error {
	switch {
	case errors.Is(cause, pack.ErrPackNotFound),
		errors.Is(cause, pack.ErrManifestMissing),
		errors.Is(cause, pack.ErrRefAudioMissing):
		return fmt.Errorf("还没有设置声音样本，%s", voiceReferenceSetupHint)
	default:
		return fmt.Errorf("读取声音样本失败，%s", voiceReferenceSetupHint)
	}
}
