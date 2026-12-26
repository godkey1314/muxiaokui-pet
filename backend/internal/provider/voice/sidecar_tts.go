package voice

import "context"

// InterruptTTS cancels all in-flight Go TTS requests immediately and signals the running Python sidecar
// (`/tts/interrupt`) to abort any active GPU synthesis and release `_tts_lock` without starting a stopped sidecar.
func (s *SidecarSupervisor) InterruptTTS(ctx context.Context) (bool, error) {
	localInterrupted := s.ttsCancels.CancelAll() > 0

	s.mu.RLock()
	running := s.state == "ready" && s.endpoint != "" && !s.stopping
	endpoint := s.endpoint
	token := s.token
	s.mu.RUnlock()
	if !running {
		return localInterrupted, nil
	}

	parentCtx := ctx
	if parentCtx == nil {
		parentCtx = s.baseCtx
	}
	remoteInterrupted, err := s.apiClient.InterruptTTS(parentCtx, endpoint, token)
	if err != nil {
		return localInterrupted, err
	}
	return localInterrupted || remoteInterrupted, nil
}

func (s *SidecarSupervisor) Synthesize(ctx context.Context, payload SynthesizePayload) (SynthesizeOutcome, error) {
	endpoint, token, release, err := s.acquire(ctx)
	if err != nil {
		return SynthesizeOutcome{}, err
	}
	defer release()

	opCtx, opCancel := context.WithCancelCause(ctx)
	cancelID := s.ttsCancels.Register(func() { opCancel(ErrTTSInterrupted) })
	defer func() {
		s.ttsCancels.Unregister(cancelID)
		opCancel(nil)
	}()

	return s.apiClient.Synthesize(opCtx, endpoint, token, payload)
}

// SynthesizeStream opens a chunked PCM16 streaming response against Sidecar `/tts/stream`.
// Callers MUST close the returned Body so the sidecar inFlight counter and TTS lock release cleanly.
func (s *SidecarSupervisor) SynthesizeStream(ctx context.Context, payload SynthesizePayload) (SynthesizeStreamOutcome, error) {
	endpoint, token, release, err := s.acquire(ctx)
	if err != nil {
		return SynthesizeStreamOutcome{}, err
	}

	opCtx, opCancel := context.WithCancelCause(ctx)
	cancelID := s.ttsCancels.Register(func() { opCancel(ErrTTSInterrupted) })
	cleanup := func() {
		s.ttsCancels.Unregister(cancelID)
		opCancel(nil)
		release()
	}

	return s.apiClient.SynthesizeStream(opCtx, endpoint, token, payload, cleanup)
}
