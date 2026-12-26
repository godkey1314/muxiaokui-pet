package sensory

import "sync"

type engineWarmupSlot struct {
	inFlight         bool
	stoppingInFlight int
	lastErr          string
	lastKey          string
}

// warmupStateTracker encapsulates TTS and STT warmup/stop lifecycle state under a leaf mutex.
// Its mutex is never held while invoking Service.mu or external callbacks.
type warmupStateTracker struct {
	mu  sync.Mutex
	tts engineWarmupSlot
	stt engineWarmupSlot
}

func newWarmupStateTracker() *warmupStateTracker {
	return &warmupStateTracker{}
}

func (w *warmupStateTracker) slotLocked(slot string) *engineWarmupSlot {
	if slot == "stt" {
		return &w.stt
	}
	return &w.tts
}

func (w *warmupStateTracker) IsWarmupInFlight(slot string) bool {
	w.mu.Lock()
	inFlight := w.slotLocked(slot).inFlight
	w.mu.Unlock()
	return inFlight
}

func (w *warmupStateTracker) TryBeginWarmup(slot string) bool {
	w.mu.Lock()
	st := w.slotLocked(slot)
	if st.inFlight {
		w.mu.Unlock()
		return false
	}
	st.inFlight = true
	st.lastErr = ""
	w.mu.Unlock()
	return true
}

func (w *warmupStateTracker) EndWarmup(slot string) {
	w.mu.Lock()
	w.slotLocked(slot).inFlight = false
	w.mu.Unlock()
}

func (w *warmupStateTracker) IsAlreadyWarmed(slot, targetKey string) bool {
	if targetKey == "" {
		return false
	}
	w.mu.Lock()
	st := w.slotLocked(slot)
	warmed := st.lastKey == targetKey && st.lastErr == ""
	w.mu.Unlock()
	return warmed
}

func (w *warmupStateTracker) RecordSuccess(slot, key string) {
	w.mu.Lock()
	st := w.slotLocked(slot)
	st.lastErr = ""
	if key != "" {
		st.lastKey = key
	}
	w.mu.Unlock()
}

func (w *warmupStateTracker) RecordFailure(slot, errMsg string) {
	w.mu.Lock()
	st := w.slotLocked(slot)
	st.lastErr = errMsg
	st.lastKey = ""
	w.mu.Unlock()
}

func (w *warmupStateTracker) ClearIdle(slot string) {
	w.mu.Lock()
	st := w.slotLocked(slot)
	st.lastErr = ""
	st.lastKey = ""
	w.mu.Unlock()
}

func (w *warmupStateTracker) BeginStop(slot string) {
	w.mu.Lock()
	st := w.slotLocked(slot)
	st.stoppingInFlight++
	st.lastErr = ""
	st.lastKey = ""
	w.mu.Unlock()
}

func (w *warmupStateTracker) EndStop(slot string) {
	w.mu.Lock()
	st := w.slotLocked(slot)
	if st.stoppingInFlight > 0 {
		st.stoppingInFlight--
	}
	st.lastErr = ""
	st.lastKey = ""
	w.mu.Unlock()
}

func (w *warmupStateTracker) Snapshot(slot string) (inFlight bool, stopping bool, lastErr string) {
	w.mu.Lock()
	st := w.slotLocked(slot)
	inFlight = st.inFlight
	stopping = st.stoppingInFlight > 0
	lastErr = st.lastErr
	w.mu.Unlock()
	return inFlight, stopping, lastErr
}
