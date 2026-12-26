package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/dsh"
)

type requestIDCtxKey struct{}

// WithRequestID attaches an inbound transport request ID to ctx for end-to-end log correlation.
func WithRequestID(ctx context.Context, reqID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	trimmed := strings.TrimSpace(reqID)
	if trimmed == "" {
		return ctx
	}
	return context.WithValue(ctx, requestIDCtxKey{}, trimmed)
}

func requestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(requestIDCtxKey{}).(string); ok {
		return v
	}
	return ""
}

// companionFeatureGate isolates companion feature flags, persistence caching, and voice/LLM
// transition hooks under its own dedicated mutex (mu).
type companionFeatureGate struct {
	mu                  sync.Mutex
	loaded              bool
	current             protocol.CompanionFeatures
	onFeaturesChange    func(protocol.CompanionFeatures)
	onStateChange       func()
	voiceStatusProvider func() protocol.VoiceRuntimeStatusResponse
	ttsTransitionMark   func(enabled bool)
	sttTransitionMark   func(enabled bool)
}

func normalizeSessionRolloverMode(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	switch mode {
	case "", protocol.SessionRolloverDaily:
		return protocol.SessionRolloverDaily, nil
	case protocol.SessionRolloverOnLaunch, protocol.SessionRolloverManual:
		return mode, nil
	default:
		return "", &DomainError{
			Sentinel: ErrInvalidArgument,
			Message:  fmt.Sprintf("不支持的会话轮转策略 %q（仅支持 daily / on_launch / manual）", strings.TrimSpace(raw)),
		}
	}
}

// SetOnFeaturesChange registers a listener invoked after companion feature toggles are persisted.
func (s *ChatService) SetOnFeaturesChange(fn func(protocol.CompanionFeatures)) {
	s.features.mu.Lock()
	s.features.onFeaturesChange = fn
	s.features.mu.Unlock()
}

// SetOnStateChange registers a non-blocking listener notified on DSH, local LLM, or feature state transitions.
func (s *ChatService) SetOnStateChange(fn func()) {
	s.features.mu.Lock()
	s.features.onStateChange = fn
	s.features.mu.Unlock()
}

func (s *ChatService) notifyExternalStateChange() {
	s.features.mu.Lock()
	fn := s.features.onStateChange
	s.features.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// SetVoiceStatusProvider injects a read-only probe for local voice lifecycle state so feature
// toggles refuse conflicting rapid flips while the voice sidecar is starting, warming, or releasing.
func (s *ChatService) SetVoiceStatusProvider(fn func() protocol.VoiceRuntimeStatusResponse) {
	s.features.mu.Lock()
	s.features.voiceStatusProvider = fn
	s.features.mu.Unlock()
}

// SetSplitVoiceTransitionMarkers injects independent leaf-lock transition markers for TTS and STT engines.
func (s *ChatService) SetSplitVoiceTransitionMarkers(ttsMark, sttMark func(enabled bool)) {
	s.features.mu.Lock()
	s.features.ttsTransitionMark = ttsMark
	s.features.sttTransitionMark = sttMark
	s.features.mu.Unlock()
}

func (s *ChatService) loadCompanionFeaturesLocked(ctx context.Context) (protocol.CompanionFeatures, error) {
	if s.features.loaded {
		return s.features.current, nil
	}
	if s.store == nil {
		if s.features.current.SessionRolloverMode == "" {
			s.features.current.SessionRolloverMode = protocol.SessionRolloverDaily
		}
		s.features.loaded = true
		return s.features.current, nil
	}
	if ctx == nil {
		ctx = s.baseCtx
	}
	raw, ok, err := s.store.GetSetting(ctx, settingKeyCompanionFeatures)
	if err != nil {
		return protocol.CompanionFeatures{}, err
	}
	var parsed protocol.CompanionFeatures
	if ok && strings.TrimSpace(raw) != "" {
		if uErr := json.Unmarshal([]byte(raw), &parsed); uErr != nil {
			s.logger.Warn("corrupted companion_features_json in store, falling back to defaults", "error", uErr)
			parsed = protocol.CompanionFeatures{}
		}
	}
	if normMode, modeErr := normalizeSessionRolloverMode(parsed.SessionRolloverMode); modeErr == nil {
		parsed.SessionRolloverMode = normMode
	} else {
		parsed.SessionRolloverMode = protocol.SessionRolloverDaily
	}
	s.features.current = parsed
	s.features.loaded = true
	return s.features.current, nil
}

// GetCompanionFeatures returns cached or persisted companion feature toggles (all false by default,
// with SessionRolloverMode normalized to "daily").
func (s *ChatService) GetCompanionFeatures(ctx context.Context) protocol.CompanionFeatures {
	s.features.mu.Lock()
	defer s.features.mu.Unlock()
	cur, err := s.loadCompanionFeaturesLocked(ctx)
	if err != nil {
		s.logger.Warn("load companion_features_json failed, returning defaults", "error", err)
		return protocol.CompanionFeatures{SessionRolloverMode: protocol.SessionRolloverDaily}
	}
	return cur
}

// UpdateCompanionFeatures applies partial updates, persists them to app_settings,
// enforces resource-lifecycle transition guards so rapid toggles cannot race against in-flight
// startup/VRAM release, lazily starts/stops heavy engines, and notifies registered runtime hooks.
func (s *ChatService) UpdateCompanionFeatures(ctx context.Context, req protocol.UpdateCompanionFeaturesRequest) (protocol.CompanionFeatures, error) {
	reqID := requestIDFromContext(ctx)
	rejectBusy := func(reason, msg string) (protocol.CompanionFeatures, error) {
		s.features.mu.Unlock()
		s.logger.Warn("companion feature toggle rejected: resource busy", "requestId", reqID, "reason", reason)
		return protocol.CompanionFeatures{}, &DomainError{
			Sentinel: ErrFeatureResourceBusy,
			Message:  msg,
		}
	}

	s.features.mu.Lock()
	cur, err := s.loadCompanionFeaturesLocked(ctx)
	if err != nil {
		s.features.mu.Unlock()
		return protocol.CompanionFeatures{}, fmt.Errorf("load companion features: %w", err)
	}
	next := cur
	if req.AIChatEnabled != nil {
		next.AIChatEnabled = *req.AIChatEnabled
	}
	if req.VoiceSpeakEnabled != nil {
		next.VoiceSpeakEnabled = *req.VoiceSpeakEnabled
	}
	if req.VoiceCallEnabled != nil {
		next.VoiceCallEnabled = *req.VoiceCallEnabled
	}
	if req.SessionRolloverMode != nil {
		normMode, modeErr := normalizeSessionRolloverMode(*req.SessionRolloverMode)
		if modeErr != nil {
			s.features.mu.Unlock()
			return protocol.CompanionFeatures{}, modeErr
		}
		next.SessionRolloverMode = normMode
	}
	if next == cur {
		s.features.mu.Unlock()
		return cur, nil
	}

	speakChanged := cur.VoiceSpeakEnabled != next.VoiceSpeakEnabled
	callChanged := cur.VoiceCallEnabled != next.VoiceCallEnabled
	voiceChanged := speakChanged || callChanged
	curAnyVoice := cur.VoiceSpeakEnabled || cur.VoiceCallEnabled
	nextAnyVoice := next.VoiceSpeakEnabled || next.VoiceCallEnabled
	anyVoiceTransition := curAnyVoice != nextAnyVoice
	aiChanged := cur.AIChatEnabled != next.AIChatEnabled

	if voiceChanged && s.features.voiceStatusProvider != nil {
		vs := s.features.voiceStatusProvider()
		hasSplitStatus := vs.TTS != nil || vs.STT != nil
		if hasSplitStatus {
			if speakChanged && vs.TTS != nil {
				switch vs.TTS.State {
				case "stopping":
					return rejectBusy("tts_stopping", "对话语音播报引擎正在释放显存与进程，请等释放完成后再切换")
				case "starting", "warming":
					return rejectBusy("tts_"+vs.TTS.State, "对话语音播报引擎正在启动预热中，请稍候完成后再切换")
				}
			}
			if callChanged && vs.STT != nil {
				switch vs.STT.State {
				case "stopping":
					return rejectBusy("stt_stopping", "语音通话识别引擎正在释放进程，请等释放完成后再切换")
				case "starting", "warming":
					return rejectBusy("stt_"+vs.STT.State, "语音通话识别引擎正在启动预热中，请稍候完成后再切换")
				}
			}
		} else {
			switch vs.State {
			case "stopping":
				return rejectBusy("voice_stopping", "语音引擎正在释放显存与进程，请等释放完成后再切换")
			case "starting", "warming":
				if anyVoiceTransition {
					return rejectBusy("voice_"+vs.State, "语音引擎正在启动预热中，请稍候完成后再切换")
				}
			}
		}
	}

	if aiChanged {
		s.mu.Lock()
		localHost := s.localLLM
		releasingLocal := s.localLLMReleasing
		s.mu.Unlock()
		if releasingLocal {
			return rejectBusy("local_llm_releasing", "本地对话模型正在释放显存，请等释放完成后再切换")
		}
		if localHost != nil {
			lv := localHost.Status()
			switch lv.State {
			case "stopping":
				return rejectBusy("local_llm_stopping", "本地对话模型正在释放显存，请等释放完成后再切换")
			case "starting":
				return rejectBusy("local_llm_starting", "本地对话模型正在加载预热中，请稍候完成后再切换")
			}
		}
	}

	encoded, err := json.Marshal(next)
	if err != nil {
		s.features.mu.Unlock()
		return protocol.CompanionFeatures{}, fmt.Errorf("marshal companion features: %w", err)
	}
	if s.store != nil {
		if err := s.store.SetSetting(ctx, settingKeyCompanionFeatures, string(encoded)); err != nil {
			s.features.mu.Unlock()
			return protocol.CompanionFeatures{}, fmt.Errorf("persist companion features: %w", err)
		}
	}
	s.features.current = next
	s.features.loaded = true

	// Atomically arm resource transition markers BEFORE releasing features.mu so a concurrent second
	// toggle request can never sneak past the 409 FEATURE_RESOURCE_BUSY guard during the unlock window.
	var stopLocalHost LocalLLMHost
	if cur.AIChatEnabled && !next.AIChatEnabled {
		stopLocalHost = s.reserveLocalLLMRelease()
	}
	if speakChanged && s.features.ttsTransitionMark != nil {
		s.features.ttsTransitionMark(next.VoiceSpeakEnabled)
	}
	if callChanged && s.features.sttTransitionMark != nil {
		s.features.sttTransitionMark(next.VoiceCallEnabled)
	}
	onChange := s.features.onFeaturesChange
	s.features.mu.Unlock()

	s.logger.Info("companion features updated",
		"requestId", reqID,
		"prevAIChat", cur.AIChatEnabled,
		"nextAIChat", next.AIChatEnabled,
		"prevVoiceSpeak", cur.VoiceSpeakEnabled,
		"nextVoiceSpeak", next.VoiceSpeakEnabled,
		"prevVoiceCall", cur.VoiceCallEnabled,
		"nextVoiceCall", next.VoiceCallEnabled,
		"prevRollover", cur.SessionRolloverMode,
		"nextRollover", next.SessionRolloverMode,
	)

	if !cur.AIChatEnabled && next.AIChatEnabled {
		if startErr := s.EnsureDSHStarted(); startErr != nil {
			s.logger.Info("on-demand dsh start deferred after enabling ai chat", "requestId", reqID, "reason", dsh.SanitizeSensitiveText(startErr.Error()))
		}
		if s.host != nil && s.host.Client() != nil {
			s.restoreLocalLLMAfterEnableAsync()
		}
	} else if cur.AIChatEnabled && !next.AIChatEnabled {
		s.CancelLocalActivation()
		if stopLocalHost != nil {
			go func() {
				defer s.wg.Done()
				defer func() {
					s.mu.Lock()
					s.localLLMReleasing = false
					s.mu.Unlock()
					s.notifyExternalStateChange()
				}()
				stopLocalHost.Stop()
			}()
		}
	}
	if onChange != nil {
		onChange(next)
	}
	s.notifyExternalStateChange()
	return next, nil
}

// reserveLocalLLMRelease atomically marks localLLMReleasing and registers s.wg if a local model
// process is active, calling localHost.Status() strictly outside s.mu to preserve lock hierarchy.
func (s *ChatService) reserveLocalLLMRelease() LocalLLMHost {
	s.mu.Lock()
	localHost := s.localLLM
	alreadyReleasing := s.localLLMReleasing
	shuttingDown := s.shuttingDown
	s.mu.Unlock()
	if shuttingDown || localHost == nil || alreadyReleasing {
		return nil
	}
	if localHost.Status().State == "stopped" {
		return nil
	}
	s.mu.Lock()
	if s.shuttingDown || s.localLLM != localHost || s.localLLMReleasing {
		s.mu.Unlock()
		return nil
	}
	s.localLLMReleasing = true
	s.wg.Add(1)
	s.mu.Unlock()
	return localHost
}

func (s *ChatService) restoreLocalLLMAfterEnableAsync() {
	s.mu.Lock()
	localHost := s.localLLM
	hasModels := s.localModels != nil
	shuttingDown := s.shuttingDown
	s.mu.Unlock()
	if shuttingDown || localHost == nil || !hasModels {
		return
	}
	if st := localHost.Status(); st.State == "ready" || st.State == "starting" {
		return
	}

	s.mu.Lock()
	if s.shuttingDown || s.localLLM == nil || s.localModels == nil {
		s.mu.Unlock()
		return
	}
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(s.baseCtx, 15*time.Second)
		defer cancel()
		if !s.GetCompanionFeatures(ctx).AIChatEnabled {
			return
		}
		status := s.Status(ctx)
		if status.State == "ready" && s.GetCompanionFeatures(ctx).AIChatEnabled {
			s.autoRestoreLocalLLMAsync(status)
		}
	}()
}
