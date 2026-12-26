package sensory

import (
	"strings"
	"sync"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/voice"
)

func buildVoiceEngineStatus(
	warmer VoiceWarmer,
	inFlight bool,
	stopping bool,
	lastErr string,
	phaseFn func() string,
) protocol.VoiceEngineStatusView {
	coordPhase := ""
	if phaseFn != nil {
		coordPhase = phaseFn()
	}
	if stopping || coordPhase == "stopping" {
		return protocol.VoiceEngineStatusView{State: "stopping"}
	}

	if insp, ok := warmer.(VoiceWarmupInspector); ok {
		snap := insp.WarmupSnapshot()
		switch {
		case snap.State == "stopping":
			return protocol.VoiceEngineStatusView{State: "stopping"}
		case snap.State == "starting":
			return protocol.VoiceEngineStatusView{State: "starting"}
		case snap.State == "ready" && len(snap.Warmed) > 0 && lastErr == "":
			// Already warmed on this live process: keep monotonic "ready" even if reconnect probes re-enter Warmup.
			warmed := make(map[string]bool, len(snap.Warmed))
			for k, v := range snap.Warmed {
				warmed[k] = v
			}
			return protocol.VoiceEngineStatusView{
				State:     "ready",
				Warmed:    warmed,
				Device:    snap.TTSDevice,
				TurnReady: warmed["turn"],
			}
		case inFlight:
			if snap.State == "ready" {
				return protocol.VoiceEngineStatusView{State: "warming"}
			}
			return protocol.VoiceEngineStatusView{State: "starting"}
		case coordPhase == "starting":
			if snap.State == "ready" {
				return protocol.VoiceEngineStatusView{State: "warming"}
			}
			return protocol.VoiceEngineStatusView{State: "starting"}
		case snap.State == "ready":
			if lastErr != "" {
				return protocol.VoiceEngineStatusView{
					State: "error",
					Error: voice.SanitizeText(lastErr),
				}
			}
			var warmed map[string]bool
			if len(snap.Warmed) > 0 {
				warmed = make(map[string]bool, len(snap.Warmed))
				for k, v := range snap.Warmed {
					warmed[k] = v
				}
			}
			return protocol.VoiceEngineStatusView{
				State:     "ready",
				Warmed:    warmed,
				Device:    snap.TTSDevice,
				TurnReady: warmed["turn"],
			}
		case snap.State == "error":
			return protocol.VoiceEngineStatusView{
				State: "error",
				Error: voice.SanitizeText(snap.Error),
			}
		default:
			return protocol.VoiceEngineStatusView{State: "stopped"}
		}
	}
	if inFlight {
		return protocol.VoiceEngineStatusView{State: "warming"}
	}
	if coordPhase == "starting" {
		return protocol.VoiceEngineStatusView{State: "starting"}
	}
	if lastErr != "" {
		return protocol.VoiceEngineStatusView{
			State: "error",
			Error: voice.SanitizeText(lastErr),
		}
	}
	return protocol.VoiceEngineStatusView{State: "stopped"}
}

func voiceStateRank(state string) int {
	switch state {
	case "stopping":
		return 6
	case "starting":
		return 5
	case "warming":
		return 4
	case "ready":
		return 3
	case "error":
		return 2
	default:
		return 1
	}
}

// VoiceRuntimeStatus aggregates the live local voice sidecar lifecycle and in-flight warmup/stop state.
// State progression stays monotonic (stopped -> starting -> warming -> ready -> stopping -> stopped / error).
func (s *Service) VoiceRuntimeStatus() protocol.VoiceRuntimeStatusResponse {
	s.mu.Lock()
	split := s.splitVoice
	ttsWarmer := s.voiceWarmer
	ttsPhaseFn := s.lifecyclePhaseFn
	sttWarmer := s.sttWarmer
	sttPhaseFn := s.sttLifecyclePhaseFn
	s.mu.Unlock()

	ttsInFlight, ttsStopping, ttsLastErr := s.warmup.Snapshot("tts")
	ttsView := buildVoiceEngineStatus(ttsWarmer, ttsInFlight, ttsStopping, ttsLastErr, ttsPhaseFn)
	if !split {
		// Shared single-sidecar compatibility mode: mirror status into both subviews and top-level fields.
		ttsCopy := ttsView
		sttCopy := ttsView
		return protocol.VoiceRuntimeStatusResponse{
			State:     ttsView.State,
			Warmed:    ttsView.Warmed,
			TTSDevice: ttsView.Device,
			Error:     ttsView.Error,
			TTS:       &ttsCopy,
			STT:       &sttCopy,
		}
	}

	sttInFlight, sttStopping, sttLastErr := s.warmup.Snapshot("stt")
	sttView := buildVoiceEngineStatus(sttWarmer, sttInFlight, sttStopping, sttLastErr, sttPhaseFn)
	topState := ttsView.State
	if voiceStateRank(sttView.State) > voiceStateRank(topState) {
		topState = sttView.State
	}

	var mergedWarmed map[string]bool
	if len(ttsView.Warmed) > 0 || len(sttView.Warmed) > 0 {
		mergedWarmed = make(map[string]bool, len(ttsView.Warmed)+len(sttView.Warmed))
		for k, v := range sttView.Warmed {
			if v {
				mergedWarmed[k] = true
			}
		}
		for k, v := range ttsView.Warmed {
			if v {
				mergedWarmed[k] = true
			}
		}
	}

	var errParts []string
	if ttsView.Error != "" {
		errParts = append(errParts, ttsView.Error)
	}
	if sttView.Error != "" && sttView.Error != ttsView.Error {
		errParts = append(errParts, sttView.Error)
	}

	ttsCopy := ttsView
	sttCopy := sttView
	return protocol.VoiceRuntimeStatusResponse{
		State:     topState,
		Warmed:    mergedWarmed,
		TTSDevice: ttsView.Device,
		Error:     strings.Join(errParts, "; "),
		TTS:       &ttsCopy,
		STT:       &sttCopy,
	}
}

// StopLocalTTS terminates the GPU TTS sidecar process tree, releasing 100% of TTS VRAM immediately.
func (s *Service) StopLocalTTS() {
	s.mu.Lock()
	warmer := s.voiceWarmer
	s.mu.Unlock()

	s.warmup.BeginStop("tts")
	s.notifyStateChange()
	defer func() {
		s.warmup.EndStop("tts")
		s.notifyStateChange()
	}()
	if stopper, ok := warmer.(VoiceSidecarStopper); ok {
		stopper.Stop()
	}
}

// StopLocalSTT terminates the CPU STT/SmartTurn sidecar process tree without disturbing GPU TTS.
func (s *Service) StopLocalSTT() {
	s.mu.Lock()
	warmer := s.sttWarmer
	s.mu.Unlock()

	s.warmup.BeginStop("stt")
	s.notifyStateChange()
	defer func() {
		s.warmup.EndStop("stt")
		s.notifyStateChange()
	}()
	if stopper, ok := warmer.(VoiceSidecarStopper); ok {
		stopper.Stop()
	}
}

// StopLocalVoice stops all mounted local voice sidecar processes, releasing Python memory and VRAM.
func (s *Service) StopLocalVoice() {
	s.mu.Lock()
	split := s.splitVoice
	s.mu.Unlock()
	if !split {
		s.StopLocalTTS()
		return
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		s.StopLocalTTS()
	}()
	go func() {
		defer wg.Done()
		s.StopLocalSTT()
	}()
	wg.Wait()
}
