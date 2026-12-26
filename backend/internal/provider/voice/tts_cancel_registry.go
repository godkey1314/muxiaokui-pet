package voice

import (
	"context"
	"sync"
)

// ttsCancelRegistry tracks in-flight TTS cancel functions under its own leaf mutex so
// cancellation never nests inside SidecarSupervisor.mu or executes callbacks while locked.
type ttsCancelRegistry struct {
	mu     sync.Mutex
	seq    uint64
	active map[uint64]context.CancelFunc
}

func newTTSCancelRegistry() *ttsCancelRegistry {
	return &ttsCancelRegistry{
		active: make(map[uint64]context.CancelFunc),
	}
}

func (r *ttsCancelRegistry) Register(cancel context.CancelFunc) uint64 {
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

func (r *ttsCancelRegistry) Unregister(id uint64) {
	if r == nil || id == 0 {
		return
	}
	r.mu.Lock()
	delete(r.active, id)
	r.mu.Unlock()
}

func (r *ttsCancelRegistry) CancelAll() int {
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
