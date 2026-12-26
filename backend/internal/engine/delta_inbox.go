package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/dsh"
)

// deltaBatcher encapsulates 50ms / 64KB token delta micro-batching state (first delta per attempt flushes immediately).
type deltaBatcher struct {
	buf             strings.Builder
	sessionID       string
	requestID       string
	attemptID       string
	firstFlushedKey string
	timer           *time.Timer
}

func (d *deltaBatcher) stopTimer() {
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
}

func (d *deltaBatcher) resetAll() {
	d.stopTimer()
	d.buf.Reset()
	d.sessionID = ""
	d.requestID = ""
	d.attemptID = ""
	d.firstFlushedKey = ""
}

func (d *deltaBatcher) takeFrame() protocol.ChatWSServerFrame {
	d.stopTimer()
	f := protocol.ChatWSServerFrame{
		Type:      "delta",
		SessionID: d.sessionID,
		RequestID: d.requestID,
		AttemptID: d.attemptID,
		Delta:     d.buf.String(),
	}
	d.buf.Reset()
	d.sessionID = ""
	d.requestID = ""
	d.attemptID = ""
	return f
}

// inboxQueueTracker tracks queued DSH inbox items (next-turn / next-step) per session so explicit cancellation
// can purge pending inbox prompts before DSH kick() wakes them up.
type inboxQueueTracker struct {
	bySession map[string]map[string][]string
}

func newInboxQueueTracker() inboxQueueTracker {
	return inboxQueueTracker{
		bySession: make(map[string]map[string][]string),
	}
}

func (q *inboxQueueTracker) deleteSession(sessionID string) {
	delete(q.bySession, sessionID)
}

func (q *inboxQueueTracker) applySplice(sessionID string, raw json.RawMessage) {
	var payload struct {
		Target       string `json:"target"`
		Start        int    `json:"start"`
		RemovedCount int    `json:"removedCount"`
		Inserted     []struct {
			ID string `json:"id"`
		} `json:"inserted"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return
	}
	target := strings.TrimSpace(payload.Target)
	if target == "" {
		target = "next-turn"
	}
	if q.bySession == nil {
		q.bySession = make(map[string]map[string][]string)
	}
	byTarget := q.bySession[sessionID]
	if byTarget == nil {
		byTarget = make(map[string][]string)
		q.bySession[sessionID] = byTarget
	}
	cur := byTarget[target]
	start := payload.Start
	if start < 0 {
		start = 0
	}
	if start > len(cur) {
		start = len(cur)
	}
	removed := payload.RemovedCount
	if removed < 0 {
		removed = 0
	}
	end := start + removed
	if end > len(cur) {
		end = len(cur)
	}
	inserted := make([]string, 0, len(payload.Inserted))
	for _, item := range payload.Inserted {
		if id := strings.TrimSpace(item.ID); id != "" {
			inserted = append(inserted, id)
		}
	}
	next := make([]string, 0, len(cur)-(end-start)+len(inserted))
	next = append(next, cur[:start]...)
	next = append(next, inserted...)
	next = append(next, cur[end:]...)
	if len(next) == 0 {
		delete(byTarget, target)
	} else {
		byTarget[target] = next
	}
	if len(byTarget) == 0 {
		delete(q.bySession, sessionID)
	}
}

func (q *inboxQueueTracker) applySnapshot(sessionID string, rawProjections, rawInbox json.RawMessage) {
	type inboxItem struct {
		ID string `json:"id"`
	}
	type inboxShape struct {
		NextTurn     []inboxItem `json:"nextTurn"`
		NextTurnDash []inboxItem `json:"next-turn"`
		NextStep     []inboxItem `json:"nextStep"`
		NextStepDash []inboxItem `json:"next-step"`
	}
	var inbox inboxShape
	parsed := false
	trimmedInbox := strings.TrimSpace(string(rawInbox))
	if trimmedInbox != "" && trimmedInbox != "null" && json.Unmarshal(rawInbox, &inbox) == nil {
		parsed = true
	}
	if !parsed && len(rawProjections) > 0 {
		var proj struct {
			Inbox  *inboxShape `json:"inbox"`
			Values struct {
				Inbox *inboxShape `json:"inbox"`
			} `json:"values"`
		}
		if json.Unmarshal(rawProjections, &proj) == nil {
			if proj.Inbox != nil {
				inbox = *proj.Inbox
				parsed = true
			} else if proj.Values.Inbox != nil {
				inbox = *proj.Values.Inbox
				parsed = true
			}
		}
	}
	if !parsed {
		return
	}
	delete(q.bySession, sessionID)
	byTarget := make(map[string][]string)
	collect := func(target string, list ...[]inboxItem) {
		var ids []string
		for _, slice := range list {
			for _, it := range slice {
				if id := strings.TrimSpace(it.ID); id != "" {
					ids = append(ids, id)
				}
			}
		}
		if len(ids) > 0 {
			byTarget[target] = ids
		}
	}
	collect("next-turn", inbox.NextTurn, inbox.NextTurnDash)
	collect("next-step", inbox.NextStep, inbox.NextStepDash)
	if len(byTarget) > 0 {
		if q.bySession == nil {
			q.bySession = make(map[string]map[string][]string)
		}
		q.bySession[sessionID] = byTarget
	}
}

func (q *inboxQueueTracker) peekIDs(sessionID string) []string {
	byTarget := q.bySession[sessionID]
	if len(byTarget) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	out := make([]string, 0)
	for _, list := range byTarget {
		for _, id := range list {
			if id == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}

func (q *inboxQueueTracker) removeID(sessionID, itemID string) {
	byTarget := q.bySession[sessionID]
	if len(byTarget) == 0 {
		return
	}
	for target, list := range byTarget {
		filtered := list[:0]
		for _, id := range list {
			if id != itemID {
				filtered = append(filtered, id)
			}
		}
		if len(filtered) == 0 {
			delete(byTarget, target)
		} else {
			byTarget[target] = filtered
		}
	}
	if len(byTarget) == 0 {
		delete(q.bySession, sessionID)
	}
}

func (s *ChatService) enqueueDelta(sessionID, requestID, attemptID, text string) {
	if text == "" {
		return
	}
	var flushFrame *protocol.ChatWSServerFrame

	s.mu.Lock()
	if s.shuttingDown {
		s.mu.Unlock()
		return
	}
	if s.deltas.buf.Len() > 0 && (s.deltas.sessionID != sessionID || s.deltas.attemptID != attemptID) {
		f := s.deltas.takeFrame()
		flushFrame = &f
	}
	s.deltas.sessionID = sessionID
	s.deltas.requestID = requestID
	s.deltas.attemptID = attemptID
	s.deltas.buf.WriteString(text)

	firstKey := sessionID + "\x00" + attemptID + "\x00" + requestID
	isFirstForAttempt := s.deltas.firstFlushedKey != firstKey
	if isFirstForAttempt || s.deltas.buf.Len() >= deltaBatchMaxBytes {
		s.deltas.firstFlushedKey = firstKey
		f := s.deltas.takeFrame()
		s.mu.Unlock()
		if flushFrame != nil {
			s.publishSessionEvent(*flushFrame)
		}
		s.publishSessionEvent(f)
		return
	}
	if s.deltas.timer == nil {
		s.deltas.timer = time.AfterFunc(deltaBatchWindow, s.flushDeltaBatch)
	}
	s.mu.Unlock()

	if flushFrame != nil {
		s.publishSessionEvent(*flushFrame)
	}
}

func (s *ChatService) flushDeltaBatch() {
	s.mu.Lock()
	if s.shuttingDown || s.deltas.buf.Len() == 0 {
		s.deltas.stopTimer()
		s.mu.Unlock()
		return
	}
	f := s.deltas.takeFrame()
	s.mu.Unlock()
	s.publishSessionEvent(f)
}

func (s *ChatService) discardDeltaBatch() {
	s.mu.Lock()
	s.deltas.resetAll()
	s.mu.Unlock()
}

func (s *ChatService) removePendingReqLocked(reqID string) bool {
	for i, id := range s.pendingUserReqIDs {
		if id == reqID {
			s.pendingUserReqIDs = append(s.pendingUserReqIDs[:i], s.pendingUserReqIDs[i+1:]...)
			return true
		}
	}
	return false
}

func (s *ChatService) purgeQueuedInboxItems(ctx context.Context, remover dshQueueRemover, sessionID string, ids []string) {
	for _, itemID := range ids {
		rmErr := remover.RemoveQueueItem(ctx, sessionID, itemID)
		if rmErr == nil || isQueueItemNotFoundErr(rmErr) {
			s.mu.Lock()
			s.inbox.removeID(sessionID, itemID)
			s.mu.Unlock()
		} else {
			s.logger.Warn("remove queued dsh inbox item on cancel failed", "sessionId", sessionID, "itemId", itemID, "error", rmErr)
		}
	}
}

func isQueueItemNotFoundErr(err error) bool {
	if err == nil {
		return false
	}
	var rpcErr *dsh.RPCError
	if errors.As(err, &rpcErr) && rpcErr.Code == "session/queue-item-not-found" {
		return true
	}
	return strings.Contains(err.Error(), "session/queue-item-not-found")
}
