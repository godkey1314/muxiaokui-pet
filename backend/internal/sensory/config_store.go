package sensory

import (
	"context"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/voice"
)

func (s *Service) ListConfigs(ctx context.Context) (protocol.SensoryListResponse, error) {
	return s.configs.List(ctx)
}

func (s *Service) UpdateConfig(ctx context.Context, slot string, req protocol.UpdateSensoryRequest) (protocol.SensoryConfigView, error) {
	view, err := s.configs.Update(ctx, slot, req)
	if err != nil {
		return protocol.SensoryConfigView{}, err
	}

	// Strictly after releasing config store locks, notify coordinators/listeners.
	// When an onConfigChange coordinator hook is mounted, the coordinator owns cancelling any in-flight
	// warmup and executing StopLocalTTS/StopLocalSTT serially (eliminating HTTP blocking & warmup races).
	s.mu.Lock()
	split := s.splitVoice
	onCfg := s.onConfigChange
	s.mu.Unlock()

	if onCfg != nil {
		onCfg(slot, req.Mode)
	} else if split && req.Mode != "local" {
		switch slot {
		case "tts":
			s.StopLocalTTS()
		case "stt":
			s.StopLocalSTT()
		}
	}
	s.notifyStateChange()
	return view, nil
}

// IsSlotLocal reports whether the given sensory slot ("stt" or "tts") is currently configured for local execution.
func (s *Service) IsSlotLocal(ctx context.Context, slot string) bool {
	cfg, err := s.configs.GetRuntime(ctx, slot)
	if err != nil {
		return s.configs.IsSlotLocalCached(slot)
	}
	return cfg.Mode == "local"
}

// IsSlotLocalCached returns the last observed slot mode strictly from memory (leaf cacheMu only, safe under featuresMu).
func (s *Service) IsSlotLocalCached(slot string) bool {
	return s.configs.IsSlotLocalCached(slot)
}

// checkLiveVoiceAllowed enforces business-layer anti-resurrection guards for real-time companion calls.
// API mode is never blocked by a local sidecar that is releasing VRAM.
func (s *Service) checkLiveVoiceAllowed(slot, mode string) error {
	s.mu.Lock()
	featureFn := s.featureStateFn
	s.mu.Unlock()
	if featureFn == nil {
		return nil
	}
	features := featureFn()
	switch slot {
	case "stt":
		if !features.VoiceCallEnabled {
			return ErrVoiceFeatureDisabled
		}
	case "tts":
		if !features.VoiceSpeakEnabled {
			return ErrVoiceFeatureDisabled
		}
	}
	if mode == "local" {
		vs := s.VoiceRuntimeStatus()
		var subState string
		if slot == "tts" && vs.TTS != nil {
			subState = vs.TTS.State
		} else if slot == "stt" && vs.STT != nil {
			subState = vs.STT.State
		} else {
			subState = vs.State
		}
		if subState == "stopping" {
			return ErrVoiceStopping
		}
	}
	return nil
}

// SanitizeText redacts credentials/tokens from error messages at the sensory service boundary
// so transport handlers never need to import provider packages directly.
func SanitizeText(raw string) string {
	return voice.SanitizeText(raw)
}
