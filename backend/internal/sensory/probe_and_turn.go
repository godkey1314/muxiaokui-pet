package sensory

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/voice"
)

const voiceReferenceTestPrompt = "还没有可用的声音样本，请先到「模型与环境 → 语音合成」上传或录制一段声音"

// CheckVoiceTurn invokes the built-in CPU Smart Turn v3.2 model to determine whether the speaker
// has finished their turn or merely paused to think. When the bundled ONNX file or sidecar is unavailable,
// it degrades gracefully (`Fallback: true, Complete: true`) so live conversation is never blocked.
func (s *Service) CheckVoiceTurn(ctx context.Context, audioWAV []byte, filename string, threshold float64) (protocol.VoiceTurnCheckResponse, error) {
	if len(audioWAV) == 0 {
		return protocol.VoiceTurnCheckResponse{}, fmt.Errorf("%w: 音频数据为空", ErrInvalidInput)
	}
	if len(audioWAV) > maxTestAudioInputBytes {
		return protocol.VoiceTurnCheckResponse{}, fmt.Errorf("%w: 音频体积超过 8MB 限制", ErrInvalidInput)
	}
	if math.IsNaN(threshold) || math.IsInf(threshold, 0) || threshold < 0 || threshold >= 1 {
		return protocol.VoiceTurnCheckResponse{}, fmt.Errorf("%w: threshold 必须在 [0, 1) 区间内", ErrInvalidInput)
	}
	if threshold == 0 {
		threshold = 0.5
	}

	sttCfg, cfgErr := s.configs.GetRuntime(ctx, "stt")
	if cfgErr != nil {
		return protocol.VoiceTurnCheckResponse{}, cfgErr
	}
	if !voice.IsAdHocStart(ctx) {
		if guardErr := s.checkLiveVoiceAllowed("stt", sttCfg.Mode); guardErr != nil {
			return protocol.VoiceTurnCheckResponse{}, guardErr
		}
	}
	// API / disabled STT modes exempt local voice runtime completely: never spin up local CPU sidecar for turn checks.
	if sttCfg.Mode != "local" {
		return protocol.VoiceTurnCheckResponse{
			Complete:    true,
			Probability: 1,
			Threshold:   threshold,
			Fallback:    true,
			Reason:      "stt_not_local",
		}, nil
	}

	s.mu.Lock()
	rtDir := s.runtimeDir
	analyzer := s.turnAnalyzer
	s.mu.Unlock()

	if rtDir == "" || analyzer == nil {
		return protocol.VoiceTurnCheckResponse{
			Complete:    true,
			Probability: 1,
			Threshold:   threshold,
			Fallback:    true,
			Reason:      "smart_turn_not_configured",
		}, nil
	}

	modelPath := filepath.Join(rtDir, filepath.FromSlash(protocol.SmartTurnModelRelPath))
	info, statErr := os.Stat(modelPath)
	if statErr != nil || info.IsDir() || info.Size() != protocol.SmartTurnModelSizeBytes {
		return protocol.VoiceTurnCheckResponse{
			Complete:    true,
			Probability: 1,
			Threshold:   threshold,
			Fallback:    true,
			Reason:      "smart_turn_model_missing",
		}, nil
	}

	out, err := analyzer.AnalyzeTurn(ctx, voice.AnalyzeTurnPayload{
		ModelPath: modelPath,
		AudioWAV:  audioWAV,
		Filename:  filename,
		Threshold: threshold,
	})
	if err != nil {
		if ctx.Err() != nil {
			return protocol.VoiceTurnCheckResponse{}, ctx.Err()
		}
		s.logger.Warn("smart turn cpu inference failed, falling back to basic silence vad", "error", voice.SanitizeText(err.Error()))
		return protocol.VoiceTurnCheckResponse{
			Complete:    true,
			Probability: 1,
			Threshold:   threshold,
			Fallback:    true,
			Reason:      "smart_turn_inference_unavailable",
		}, nil
	}
	device := strings.TrimSpace(out.Device)
	if device == "" {
		device = "cpu"
	}
	return protocol.VoiceTurnCheckResponse{
		Complete:        out.Complete,
		Probability:     out.Probability,
		Threshold:       out.Threshold,
		InferenceMS:     out.InferenceMS,
		AudioDurationMS: out.AudioDurationMS,
		Device:          device,
		Fallback:        false,
	}, nil
}

func (s *Service) TestSlot(ctx context.Context, slot string) (protocol.SensoryTestResult, error) {
	return s.TestSlotWithOptions(ctx, slot, protocol.SensoryTestRequest{})
}

// TestSlotWithOptions executes real inference probes for stt/tts (both local and API modes).
func (s *Service) TestSlotWithOptions(ctx context.Context, slot string, req protocol.SensoryTestRequest) (protocol.SensoryTestResult, error) {
	if !isValidSlot(slot) {
		return protocol.SensoryTestResult{}, fmt.Errorf("%w: %q", ErrInvalidSlot, slot)
	}

	start := time.Now()
	current, err := s.configs.GetRuntime(ctx, slot)
	if err != nil {
		return protocol.SensoryTestResult{}, err
	}

	if current.Mode == "disabled" {
		return protocol.SensoryTestResult{
			Slot:        slot,
			Mode:        current.Mode,
			OK:          true,
			LatencyMS:   time.Since(start).Milliseconds(),
			Rating:      protocol.BenchmarkTierOptimal,
			RatingLabel: "已关闭",
			Detail:      "当前槽位已关闭（使用基础降级态）",
		}, nil
	}

	ctx = voice.WithAdHocStart(ctx)
	switch slot {
	case "stt":
		defer s.armAdHocIdleReleaseIfInactive("stt")
		return s.testSTTSlot(ctx, current, req, start), nil
	case "tts":
		defer s.armAdHocIdleReleaseIfInactive("tts")
		return s.testTTSSlot(ctx, current, req, start), nil
	default:
		return protocol.SensoryTestResult{}, fmt.Errorf("%w: %q", ErrInvalidSlot, slot)
	}
}

func (s *Service) testSTTSlot(ctx context.Context, current slotRuntimeConfig, req protocol.SensoryTestRequest, start time.Time) protocol.SensoryTestResult {
	var (
		audioWAV     []byte
		expectedText string
	)
	if rawB64 := strings.TrimSpace(req.AudioBase64); rawB64 != "" {
		decoded, decErr := DecodeBase64Audio(rawB64, maxTestAudioInputBytes)
		if decErr != nil {
			return failedSensoryTest("stt", current.Mode, time.Since(start).Milliseconds(), decErr.Error())
		}
		audioWAV = decoded
	} else {
		s.mu.Lock()
		packs := s.packs
		s.mu.Unlock()
		if packs == nil {
			return failedSensoryTest("stt", current.Mode, time.Since(start).Milliseconds(), voiceReferenceTestPrompt)
		}
		ref, refErr := packs.ResolveActiveVoice(ctx)
		if refErr != nil {
			return failedSensoryTest("stt", current.Mode, time.Since(start).Milliseconds(), voiceReferenceTestPrompt)
		}
		info, statErr := os.Stat(ref.RefAudioPath)
		if statErr != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxTestAudioInputBytes {
			return failedSensoryTest("stt", current.Mode, time.Since(start).Milliseconds(), "当前角色参考干声文件无效或超出 8MB 上限")
		}
		rawBytes, readErr := os.ReadFile(ref.RefAudioPath)
		if readErr != nil || len(rawBytes) == 0 {
			return failedSensoryTest("stt", current.Mode, time.Since(start).Milliseconds(), "读取测试参考音频失败")
		}
		audioWAV = rawBytes
		expectedText = ref.RefText
	}

	res, mode, err := s.Transcribe(ctx, audioWAV, "test.wav", defaultSTTLanguage)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return failedSensoryTest("stt", mode, elapsed, voice.SanitizeText(err.Error()))
	}
	latency := res.LatencyMS
	if latency <= 0 {
		latency = elapsed
	}
	rating, label := classifySTTLatency(latency)
	if strings.TrimSpace(res.Text) == "" {
		return failedSensoryTest("stt", mode, latency, "未识别到清晰人声，请靠近麦克风重试或检查系统默认录音设备")
	}
	sourceLabel := "实录音频识别成功"
	if expectedText != "" {
		sourceLabel = "内置参考干声自检通过"
	}
	detail := fmt.Sprintf("%s（耗时 %dms，设备 %s）", sourceLabel, latency, res.Device)
	return protocol.SensoryTestResult{
		Slot:            "stt",
		Mode:            mode,
		OK:              true,
		LatencyMS:       latency,
		Rating:          rating,
		RatingLabel:     label,
		Device:          res.Device,
		Transcript:      res.Text,
		ExpectedText:    expectedText,
		AudioDurationMS: res.AudioDurationMS,
		Detail:          detail,
	}
}

func (s *Service) testTTSSlot(ctx context.Context, current slotRuntimeConfig, req protocol.SensoryTestRequest, start time.Time) protocol.SensoryTestResult {
	sampleText := strings.TrimSpace(req.Text)
	if sampleText == "" {
		sampleText = defaultTTSTestSentence
	}
	if utf8.RuneCountInString(sampleText) > maxTestTextRunes {
		return failedSensoryTest("tts", current.Mode, time.Since(start).Milliseconds(), fmt.Sprintf("测试句长度不能超过 %d 字", maxTestTextRunes))
	}

	res, mode, err := s.Synthesize(ctx, sampleText, "zh", "")
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return failedSensoryTest("tts", mode, elapsed, voice.SanitizeText(err.Error()))
	}
	if len(res.Audio) == 0 {
		return failedSensoryTest("tts", mode, elapsed, "语音合成返回空音频")
	}
	if len(res.Audio) > maxTestAudioReplyBytes {
		return failedSensoryTest("tts", mode, elapsed, "测试音频体积超出试听传输上限")
	}
	totalMS := res.LatencyMS
	if totalMS <= 0 {
		totalMS = elapsed
	}
	firstMS := res.FirstAudioMS
	if firstMS <= 0 {
		firstMS = totalMS
	}
	rating, label := classifyTTSPerformance(firstMS, res.AudioDurationMS)
	mimeType := res.MimeType
	if mimeType == "" {
		mimeType = "audio/wav"
	}
	detail := fmt.Sprintf("合成成功（推理 %dms · 音频 %.1fs · %s）", firstMS, float64(res.AudioDurationMS)/1000.0, res.Device)
	if res.AudioDurationMS <= 0 {
		detail = fmt.Sprintf("合成成功（耗时 %dms · %s）", totalMS, res.Device)
	}
	return protocol.SensoryTestResult{
		Slot:            "tts",
		Mode:            mode,
		OK:              true,
		LatencyMS:       totalMS,
		FirstAudioMS:    firstMS,
		Rating:          rating,
		RatingLabel:     label,
		Device:          res.Device,
		SampleRate:      res.SampleRate,
		AudioDurationMS: res.AudioDurationMS,
		AudioMime:       mimeType,
		AudioBase64:     base64.StdEncoding.EncodeToString(res.Audio),
		Detail:          detail,
	}
}

func failedSensoryTest(slot, mode string, latencyMS int64, detail string) protocol.SensoryTestResult {
	return protocol.SensoryTestResult{
		Slot:        slot,
		Mode:        mode,
		OK:          false,
		LatencyMS:   latencyMS,
		Rating:      protocol.BenchmarkTierError,
		RatingLabel: "测试失败",
		Detail:      detail,
	}
}

func classifySTTLatency(latencyMS int64) (protocol.BenchmarkTier, string) {
	switch {
	case latencyMS <= 800:
		return protocol.BenchmarkTierOptimal, "流畅适配"
	case latencyMS <= 2500:
		return protocol.BenchmarkTierUsable, "偏慢可用"
	default:
		return protocol.BenchmarkTierUnsuitable, "硬件吃力"
	}
}

func classifyTTSPerformance(inferMS, audioDurationMS int64) (protocol.BenchmarkTier, string) {
	if audioDurationMS > 0 {
		rtf := float64(inferMS) / float64(audioDurationMS)
		switch {
		case rtf <= 0.65:
			return protocol.BenchmarkTierOptimal, "流畅适配"
		case rtf <= 1.1:
			return protocol.BenchmarkTierUsable, "偏慢可用"
		default:
			return protocol.BenchmarkTierUnsuitable, "硬件吃力"
		}
	}
	switch {
	case inferMS <= 2000:
		return protocol.BenchmarkTierOptimal, "流畅适配"
	case inferMS <= 4500:
		return protocol.BenchmarkTierUsable, "偏慢可用"
	default:
		return protocol.BenchmarkTierUnsuitable, "硬件吃力"
	}
}

// DecodeBase64Audio strips optional data URI prefixes and enforces a strict decoded size limit.
func DecodeBase64Audio(raw string, maxBytes int) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(trimmed), "data:") {
		if idx := strings.Index(trimmed, ","); idx >= 0 {
			trimmed = trimmed[idx+1:]
		}
	}
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: 音频 base64 为空", ErrInvalidInput)
	}
	if base64.StdEncoding.DecodedLen(len(trimmed)) > maxBytes+4 {
		return nil, fmt.Errorf("%w: 音频体积超出限制", ErrInvalidInput)
	}
	decoded, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(trimmed)
		if err != nil {
			return nil, fmt.Errorf("%w: 音频 base64 编码无效", ErrInvalidInput)
		}
	}
	if len(decoded) == 0 || len(decoded) > maxBytes {
		return nil, fmt.Errorf("%w: 音频字节数无效或超限", ErrInvalidInput)
	}
	return decoded, nil
}
