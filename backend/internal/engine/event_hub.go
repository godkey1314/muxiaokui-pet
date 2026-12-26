package engine

import (
	"log/slog"
	"sync"
	"sync/atomic"

	"muxiaokui-companion/internal/protocol"
)

type subscriber struct {
	id           uint64
	ch           chan protocol.ChatWSServerFrame
	sessionID    string
	visible      bool
	replaying    bool
	stagedFrames []protocol.ChatWSServerFrame
}

func (sub *subscriber) sendLive(frame protocol.ChatWSServerFrame) bool {
	select {
	case sub.ch <- frame:
		return true
	default:
		// For terminal/non-delta frames, drop oldest queued frame so frontend never stalls in generating=true.
		if frame.Type != "delta" {
			select {
			case <-sub.ch:
			default:
			}
			select {
			case sub.ch <- frame:
				return true
			default:
			}
		}
		return false
	}
}

type sessionEventBuffer struct {
	seq    int64
	frames []protocol.ChatWSServerFrame
}

func (b *sessionEventBuffer) append(frame protocol.ChatWSServerFrame) protocol.ChatWSServerFrame {
	b.seq++
	frame.Seq = b.seq
	b.frames = append(b.frames, frame)
	if len(b.frames) > eventReplayRingCapacity {
		drop := len(b.frames) - eventReplayRingCapacity
		copy(b.frames, b.frames[drop:])
		b.frames = b.frames[:eventReplayRingCapacity]
	}
	return frame
}

func (b *sessionEventBuffer) replayAfter(lastSeq int64) []protocol.ChatWSServerFrame {
	if len(b.frames) == 0 || lastSeq >= b.seq {
		return nil
	}
	out := make([]protocol.ChatWSServerFrame, 0, len(b.frames))
	for _, f := range b.frames {
		if f.Seq > lastSeq {
			out = append(out, f)
		}
	}
	return out
}

// chatEventHub owns the per-session monotonic event replay ring buffers and WebSocket subscriber table
// under its own dedicated mutex (subMu), completely isolated from ChatService's session/turn locks.
type chatEventHub struct {
	logger      *slog.Logger
	subMu       sync.Mutex
	subClosed   bool
	subSeq      atomic.Uint64
	subs        map[uint64]*subscriber
	buffers     map[string]*sessionEventBuffer
	bufferOrder []string
}

func newChatEventHub(logger *slog.Logger) *chatEventHub {
	return &chatEventHub{
		logger:  logger,
		subs:    make(map[uint64]*subscriber),
		buffers: make(map[string]*sessionEventBuffer),
	}
}

func (h *chatEventHub) closeAll() {
	h.subMu.Lock()
	h.subClosed = true
	for id, sub := range h.subs {
		delete(h.subs, id)
		close(sub.ch)
	}
	h.subMu.Unlock()
}

func (h *chatEventHub) subscribe() (uint64, <-chan protocol.ChatWSServerFrame, func(), bool) {
	id := h.subSeq.Add(1)
	sub := &subscriber{
		id:      id,
		ch:      make(chan protocol.ChatWSServerFrame, subscriberChannelCapacity),
		visible: true,
	}
	h.subMu.Lock()
	if h.subClosed {
		h.subMu.Unlock()
		return 0, nil, func() {}, false
	}
	h.subs[id] = sub
	h.subMu.Unlock()

	cancel := func() {
		h.subMu.Lock()
		if existing, ok := h.subs[id]; ok {
			delete(h.subs, id)
			close(existing.ch)
		}
		h.subMu.Unlock()
	}
	return id, sub.ch, cancel, true
}

func (h *chatEventHub) beginReplay(subID uint64, sessionID string, lastEventSeq int64, skipReplay bool) ([]protocol.ChatWSServerFrame, int64) {
	h.subMu.Lock()
	defer h.subMu.Unlock()

	var replay []protocol.ChatWSServerFrame
	var curSeq int64
	if sessionID != "" {
		buf := h.ensureBufferLocked(sessionID)
		curSeq = buf.seq
		if !skipReplay {
			replay = buf.replayAfter(lastEventSeq)
		}
	}
	if sub, ok := h.subs[subID]; ok {
		sub.sessionID = sessionID
		sub.replaying = true
		sub.stagedFrames = nil
	}
	return replay, curSeq
}

func (h *chatEventHub) finishReplay(subID uint64) []protocol.ChatWSServerFrame {
	h.subMu.Lock()
	defer h.subMu.Unlock()
	sub, ok := h.subs[subID]
	if !ok {
		return nil
	}
	staged := sub.stagedFrames
	sub.stagedFrames = nil
	sub.replaying = false
	return staged
}

func (h *chatEventHub) setVisible(subID uint64, visible bool) {
	h.subMu.Lock()
	if sub, ok := h.subs[subID]; ok {
		sub.visible = visible
	}
	h.subMu.Unlock()
}

func (h *chatEventHub) hasVisible() bool {
	h.subMu.Lock()
	defer h.subMu.Unlock()
	for _, sub := range h.subs {
		if sub.visible && sub.sessionID != "" {
			return true
		}
	}
	return false
}

func (h *chatEventHub) currentSeq(sessionID string) int64 {
	if sessionID == "" {
		return 0
	}
	h.subMu.Lock()
	defer h.subMu.Unlock()
	if buf, ok := h.buffers[sessionID]; ok {
		return buf.seq
	}
	return 0
}

func (h *chatEventHub) ensureBufferLocked(sessionID string) *sessionEventBuffer {
	buf, ok := h.buffers[sessionID]
	if ok {
		return buf
	}
	buf = &sessionEventBuffer{}
	h.buffers[sessionID] = buf
	h.bufferOrder = append(h.bufferOrder, sessionID)
	for len(h.bufferOrder) > maxSessionReplayBuffers {
		oldest := h.bufferOrder[0]
		h.bufferOrder = h.bufferOrder[1:]
		if oldest != sessionID {
			delete(h.buffers, oldest)
		}
	}
	return buf
}

func (h *chatEventHub) broadcastControl(frame protocol.ChatWSServerFrame) {
	h.subMu.Lock()
	defer h.subMu.Unlock()
	for _, sub := range h.subs {
		if sub.replaying {
			sub.stagedFrames = append(sub.stagedFrames, frame)
			continue
		}
		_ = sub.sendLive(frame)
	}
}

func (h *chatEventHub) publishSessionEvent(frame protocol.ChatWSServerFrame) {
	h.subMu.Lock()
	defer h.subMu.Unlock()
	if frame.SessionID != "" {
		buf := h.ensureBufferLocked(frame.SessionID)
		frame = buf.append(frame)
	}
	for _, sub := range h.subs {
		if frame.SessionID != "" && sub.sessionID != frame.SessionID {
			continue
		}
		if sub.replaying {
			sub.stagedFrames = append(sub.stagedFrames, frame)
			continue
		}
		if !sub.sendLive(frame) && h.logger != nil {
			h.logger.Warn("chat ws subscriber queue saturated", "subId", sub.id, "type", frame.Type, "seq", frame.Seq)
		}
	}
}

// Subscribe registers a WebSocket connection; call BeginSessionReplay upon `session_init`
// followed by FinishSessionReplay after flushing replay frames so live events never overtake replay.
func (s *ChatService) Subscribe() (uint64, <-chan protocol.ChatWSServerFrame, func(), bool) {
	return s.events.subscribe()
}

// BeginSessionReplay atomically binds subID to sessionID, enters staging mode so concurrent live frames
// cannot race ahead of replay, and snapshots all buffered frames with seq > lastEventSeq (unless skipReplay).
func (s *ChatService) BeginSessionReplay(subID uint64, sessionID string, lastEventSeq int64, skipReplay bool) ([]protocol.ChatWSServerFrame, int64) {
	s.flushDeltaBatch()
	return s.events.beginReplay(subID, sessionID, lastEventSeq, skipReplay)
}

// FinishSessionReplay drains any live frames staged while replay was being written to the socket
// and atomically transitions the subscriber back to live push mode (guaranteed strict seq ordering).
func (s *ChatService) FinishSessionReplay(subID uint64) []protocol.ChatWSServerFrame {
	return s.events.finishReplay(subID)
}

// BindSubscriberSession is a convenience helper for single-step replay without separate WS writer staging.
func (s *ChatService) BindSubscriberSession(subID uint64, sessionID string, lastEventSeq int64, skipReplay bool) ([]protocol.ChatWSServerFrame, int64) {
	replay, curSeq := s.BeginSessionReplay(subID, sessionID, lastEventSeq, skipReplay)
	staged := s.FinishSessionReplay(subID)
	if len(staged) > 0 {
		replay = append(replay, staged...)
	}
	return replay, curSeq
}

func (s *ChatService) SetSubscriberVisible(subID uint64, visible bool) {
	s.events.setVisible(subID, visible)
}

func (s *ChatService) HasVisibleSubscriber() bool {
	return s.events.hasVisible()
}

func (s *ChatService) CurrentEventSeq(sessionID string) int64 {
	return s.events.currentSeq(sessionID)
}

func (s *ChatService) broadcastControl(frame protocol.ChatWSServerFrame) {
	s.events.broadcastControl(frame)
}

func (s *ChatService) publishSessionEvent(frame protocol.ChatWSServerFrame) {
	s.events.publishSessionEvent(frame)
}
