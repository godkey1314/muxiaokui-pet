package sensory

import (
	"context"
	"sync"
)

// ttsOpRegistry tracks active TTS synthesis cancellation functions under a dedicated leaf mutex
// so InterruptTTS cancels in-flight operations without contending with Service.mu or config I/O.
type ttsOpRegistry struct {
	mu     sync.Mutex
	seq    uint64
	active map[uint64]context.CancelFunc
}

func newTTSOpRegistry() *ttsOpRegistry {
	return &ttsOpRegistry{
		active: make(map[uint64]context.CancelFunc),
	}
}

func (r *ttsOpRegistry) Register(cancel context.CancelFunc) uint64 {
	if r == nil || cancel == nil {
		return 0
	}
	r.mu.Lock()
	r.seq++
	id := r.seq
	if r.active == nil {
		r.active = make(map[uint64]context.CancelFunc)
	}
	r.active[id] = cancel
	r.mu.Unlock()
	return id
}

func (r *ttsOpRegistry) Unregister(id uint64) {
	if r == nil || id == 0 {
		return
	}
	r.mu.Lock()
	delete(r.active, id)
	r.mu.Unlock()
}

// CancelAll snapshots and removes all tracked cancellation callbacks under lock,
// then invokes them after releasing mu so callbacks never run while holding the lock.
func (r *ttsOpRegistry) CancelAll() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(r.active))
	for id, fn := range r.active {
		cancels = append(cancels, fn)
		delete(r.active, id)
	}
	r.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	return len(cancels)
}
