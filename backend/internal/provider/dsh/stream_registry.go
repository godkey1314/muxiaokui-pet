package dsh

import (
	"fmt"
	"sync"
	"sync/atomic"
)

// streamRegistry owns the active /api/remote.mux logical stream table under its own leaf mutex.
type streamRegistry struct {
	mu      sync.Mutex
	streams map[string]*StreamHandle
	seq     atomic.Uint64
}

func newStreamRegistry() *streamRegistry {
	return &streamRegistry{
		streams: make(map[string]*StreamHandle),
	}
}

// Register allocates a unique stream ID, binds a StreamHandle to client, and records it.
func (r *streamRegistry) Register(client *Client) *StreamHandle {
	streamID := fmt.Sprintf("s-%d-%s", r.seq.Add(1), randomShortID())
	h := &StreamHandle{
		id:     streamID,
		client: client,
		ch:     make(chan StreamFrame, streamEventQueueSize),
	}
	r.mu.Lock()
	r.streams[streamID] = h
	r.mu.Unlock()
	return h
}

// Remove detaches streamID from the registry and returns the removed handle if present.
func (r *streamRegistry) Remove(id string) (*StreamHandle, bool) {
	r.mu.Lock()
	h, ok := r.streams[id]
	if ok {
		delete(r.streams, id)
	}
	r.mu.Unlock()
	return h, ok
}

// RemoveIf detaches streamID only when the registered handle matches target.
func (r *streamRegistry) RemoveIf(id string, target *StreamHandle) bool {
	r.mu.Lock()
	cur, ok := r.streams[id]
	if ok && cur == target {
		delete(r.streams, id)
		r.mu.Unlock()
		return true
	}
	r.mu.Unlock()
	return false
}

// Dispatch routes one inbound mux frame to its handle, removing terminal streams under mu
// before delivering outside the lock.
func (r *streamRegistry) Dispatch(id string, frame StreamFrame) {
	isTerminal := frame.Type == "end" || frame.Type == "error"
	r.mu.Lock()
	h, ok := r.streams[id]
	if ok && isTerminal {
		delete(r.streams, id)
	}
	r.mu.Unlock()
	if !ok {
		return
	}
	h.deliver(frame, isTerminal)
}

// CloseAll detaches every active stream under mu and closes their event channels outside the lock.
func (r *streamRegistry) CloseAll() {
	r.mu.Lock()
	toClose := make([]*StreamHandle, 0, len(r.streams))
	for id, h := range r.streams {
		delete(r.streams, id)
		toClose = append(toClose, h)
	}
	r.mu.Unlock()
	for _, h := range toClose {
		h.closeChan()
	}
}
