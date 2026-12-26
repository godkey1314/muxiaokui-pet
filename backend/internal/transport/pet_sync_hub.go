package transport

import (
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
)

const (
	petSyncClientBuffer = 32
	petSyncMaxClients   = 64
)

// PetSyncHub broadcasts lightweight real-time Studio changes (such as Live2D framing slider
// previews, active model switches, or pet asset saves) to subscribed Player SSE clients
// without requiring DSH or /ws/chat to be enabled.
type PetSyncHub struct {
	mu      sync.Mutex
	closed  bool
	clients map[chan protocol.PetSyncEvent]struct{}
}

func NewPetSyncHub() *PetSyncHub {
	return &PetSyncHub{
		clients: make(map[chan protocol.PetSyncEvent]struct{}),
	}
}

// Subscribe registers a new event channel and returns an idempotent unsubscribe function.
// Returns (nil, nil) when the hub is closed or at subscriber capacity.
func (h *PetSyncHub) Subscribe() (<-chan protocol.PetSyncEvent, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || len(h.clients) >= petSyncMaxClients {
		return nil, nil
	}
	ch := make(chan protocol.PetSyncEvent, petSyncClientBuffer)
	h.clients[ch] = struct{}{}
	var once sync.Once
	unsub := func() {
		once.Do(func() {
			h.mu.Lock()
			if _, ok := h.clients[ch]; ok {
				delete(h.clients, ch)
				close(ch)
			}
			h.mu.Unlock()
		})
	}
	return ch, unsub
}

// Publish fans out ev to all subscribers without ever blocking on a slow client.
// When a client's buffer is full, the oldest queued event is evicted in favor of the latest state.
func (h *PetSyncHub) Publish(ev protocol.PetSyncEvent) {
	if ev.TimestampMS == 0 {
		ev.TimestampMS = time.Now().UnixMilli()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	for ch := range h.clients {
		select {
		case ch <- ev:
		default:
			// Drop one stale event so latest slider preview always wins.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

// Close closes all active subscriber channels so SSE handlers exit promptly on server shutdown.
func (h *PetSyncHub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	for ch := range h.clients {
		delete(h.clients, ch)
		close(ch)
	}
}
