package voice

import (
	"context"
	"encoding/json"
	"fmt"
)

func (s *SidecarSupervisor) Transcribe(ctx context.Context, payload TranscribePayload) (TranscribeOutcome, error) {
	endpoint, token, release, err := s.acquire(ctx)
	if err != nil {
		return TranscribeOutcome{}, err
	}
	defer release()

	return s.apiClient.Transcribe(ctx, endpoint, token, payload)
}

// AnalyzeTurn executes CPU-only Smart Turn v3 semantic endpoint detection via Sidecar `/turn/analyze`.
func (s *SidecarSupervisor) AnalyzeTurn(ctx context.Context, payload AnalyzeTurnPayload) (AnalyzeTurnOutcome, error) {
	endpoint, token, release, err := s.acquire(ctx)
	if err != nil {
		return AnalyzeTurnOutcome{}, err
	}
	defer release()

	return s.apiClient.AnalyzeTurn(ctx, endpoint, token, payload)
}

// Warmup starts the local voice sidecar if needed and preloads local TTS/STT/SmartTurn models
// and active reference clone prompt in the background so first-turn speech has zero cold-load stall.
// Repeated calls with the same payload against an already-warmed live sidecar return immediately without HTTP RPC.
func (s *SidecarSupervisor) Warmup(ctx context.Context, payload WarmupPayload) (WarmupOutcome, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return WarmupOutcome{}, fmt.Errorf("marshal voice warmup request: %w", err)
	}
	payloadKey := string(bodyBytes)

	endpoint, token, release, err := s.acquire(ctx)
	if err != nil {
		return WarmupOutcome{}, err
	}
	defer release()

	s.mu.RLock()
	var activeProcID uint64
	if s.state == "ready" && s.endpoint == endpoint {
		activeProcID = s.procID
	}
	s.mu.RUnlock()

	if activeProcID > 0 {
		if cached, ok := s.warmup.Lookup(activeProcID, payloadKey); ok {
			return cached, nil
		}
	}

	out, err := s.apiClient.Warmup(ctx, endpoint, token, bodyBytes)
	if err != nil {
		return WarmupOutcome{}, err
	}
	if out.OK && len(out.Errors) == 0 && activeProcID > 0 {
		s.mu.RLock()
		stillLive := s.procID == activeProcID && s.state == "ready"
		s.mu.RUnlock()
		if stillLive && s.warmup.Store(activeProcID, payloadKey, out) {
			s.notifyStateChange()
		}
	}
	return out, nil
}
