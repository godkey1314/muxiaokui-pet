package engine

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/dsh"
)

func (s *ChatService) stopFollow() {
	s.mu.Lock()
	cancel := s.followCancel
	s.followCancel = nil
	s.followSessionID = ""
	s.followToken++
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *ChatService) ensureFollowStream(sessionID string) {
	s.mu.Lock()
	if s.shuttingDown {
		s.mu.Unlock()
		return
	}
	if s.followSessionID == sessionID && s.followCancel != nil {
		s.mu.Unlock()
		return
	}
	oldCancel := s.followCancel
	followCtx, followCancel := context.WithCancel(s.baseCtx)
	s.followToken++
	token := s.followToken
	s.followSessionID = sessionID
	s.followCancel = followCancel
	s.wg.Add(1)
	s.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}

	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			if s.followToken == token {
				s.followSessionID = ""
				s.followCancel = nil
			}
			s.mu.Unlock()
		}()
		s.runFollowLoop(followCtx, sessionID)
	}()
}

func (s *ChatService) runFollowLoop(ctx context.Context, sessionID string) {
	for {
		if ctx.Err() != nil {
			return
		}
		client := s.host.Client()
		if client == nil {
			return
		}
		stream, err := client.FollowSession(ctx, sessionID)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.logger.Warn("dsh session/follow open failed, retrying", "sessionId", sessionID, "error", err)
			timer := time.NewTimer(2 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				continue
			}
		}

		// Reset attribution & queued inbox state cleanly before consuming a fresh follow stream so interrupted prior turns cannot bleed across reconnects.
		s.mu.Lock()
		s.turnState.reset()
		s.inbox.deleteSession(sessionID)
		s.mu.Unlock()

		s.consumeFollowStream(ctx, sessionID, stream)

		if ctx.Err() != nil {
			cancelCtx, cancelFn := context.WithTimeout(context.Background(), 2*time.Second)
			_ = stream.Cancel(cancelCtx)
			cancelFn()
			return
		}
		timer := time.NewTimer(1500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (s *ChatService) consumeFollowStream(ctx context.Context, sessionID string, stream *dsh.StreamHandle) {
	for {
		select {
		case <-ctx.Done():
			return
		case frame, ok := <-stream.Events():
			if !ok {
				return
			}
			if frame.Type == "error" {
				if frame.Error != nil {
					s.logger.Warn("dsh follow stream error", "sessionId", sessionID, "code", frame.Error.Code, "message", frame.Error.Message)
				}
				return
			}
			if frame.Type == "end" {
				return
			}
			if frame.Type != "item" || len(frame.Value) == 0 {
				continue
			}
			s.handleFollowItem(sessionID, frame.Value)
		}
	}
}

func (s *ChatService) handleFollowItem(sessionID string, raw json.RawMessage) {
	var envelope struct {
		Type        string                `json:"type"`
		Event       *dsh.SessionWireEvent `json:"event,omitempty"`
		Frame       json.RawMessage       `json:"frame,omitempty"`
		Projections json.RawMessage       `json:"projections,omitempty"`
		Inbox       json.RawMessage       `json:"inbox,omitempty"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return
	}

	switch envelope.Type {
	case "snapshot":
		s.mu.Lock()
		s.inbox.applySnapshot(sessionID, envelope.Projections, envelope.Inbox)
		s.mu.Unlock()
	case "assistant-stream":
		s.handleAssistantStreamFrame(sessionID, envelope.Frame)
	case "event":
		if envelope.Event != nil {
			s.handleSessionEvent(sessionID, *envelope.Event)
		}
	}
}

func (s *ChatService) handleAssistantStreamFrame(sessionID string, rawFrame json.RawMessage) {
	var frame struct {
		Type      string          `json:"type"`
		AttemptID string          `json:"attemptId"`
		Chunk     json.RawMessage `json:"chunk,omitempty"`
		Outcome   struct {
			Kind string `json:"kind"`
		} `json:"outcome,omitempty"`
	}
	if err := json.Unmarshal(rawFrame, &frame); err != nil {
		return
	}
	switch frame.Type {
	case "chunk":
		var chunk struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(frame.Chunk, &chunk) == nil && chunk.Type == "text-delta" && chunk.Text != "" {
			s.mu.Lock()
			if s.cancelSuppressed[sessionID] {
				s.mu.Unlock()
				return
			}
			reqID := s.turnState.requestID
			sb := s.activeStreamText[sessionID]
			if sb == nil {
				sb = &strings.Builder{}
				s.activeStreamText[sessionID] = sb
			}
			sb.WriteString(chunk.Text)
			s.mu.Unlock()
			s.enqueueDelta(sessionID, reqID, frame.AttemptID, chunk.Text)
		}
	case "end":
		if frame.Outcome.Kind == "abandoned" {
			s.discardDeltaBatch()
			s.mu.Lock()
			reqID := s.turnState.requestID
			suppressed := s.cancelSuppressed[sessionID]
			delete(s.activeStreamText, sessionID)
			s.turnState.reset()
			s.mu.Unlock()
			if !suppressed {
				s.publishSessionEvent(protocol.ChatWSServerFrame{
					Type:      "cancelled",
					SessionID: sessionID,
					RequestID: reqID,
					AttemptID: frame.AttemptID,
				})
			}
		}
	}
}

func (s *ChatService) handleSessionEvent(sessionID string, ev dsh.SessionWireEvent) {
	switch ev.Type {
	case "agent/inbox/spliced":
		s.mu.Lock()
		s.inbox.applySplice(sessionID, ev.Data)
		s.mu.Unlock()

	case "turn/start":
		s.mu.Lock()
		s.turnGen++
		delete(s.cancelSuppressed, sessionID)
		delete(s.activeStreamText, sessionID)
		s.deltas.firstFlushedKey = ""
		s.turnState.onTurnStart()
		s.mu.Unlock()

	case "user/message":
		_, role, _, parsed := parseUserWireEvent(ev)
		if !parsed {
			return
		}
		rpcID := extractUserRPCID(ev.Data)
		s.mu.Lock()
		// Only genuine new user or proactive messages clear cancel suppression;
		// per-turn context snapshots (<system-reminder> / latest-reminder) must never re-open a cancelled turn.
		if role == userWireRoleUser || role == userWireRoleProactive {
			s.turnGen++
			delete(s.cancelSuppressed, sessionID)
		}
		matchedPending := rpcID != "" && s.removePendingReqLocked(rpcID)
		s.turnState.onUserMessage(role, rpcID, matchedPending)
		s.mu.Unlock()

	case "assistant/message":
		s.mu.Lock()
		suppressed := s.cancelSuppressed[sessionID]
		isProactive := s.turnState.isProactiveAssistant()
		reqID := s.turnState.requestID
		s.mu.Unlock()

		msg, ok := parseAssistantWireEvent(ev, isProactive)
		if suppressed {
			s.discardDeltaBatch()
			s.mu.Lock()
			delete(s.activeStreamText, sessionID)
			s.turnState.onAssistantMessage(false)
			s.mu.Unlock()
			return
		}

		// Always flush pending 50ms micro-batched deltas before emitting terminal message/done.
		if !msg.Interrupted {
			s.flushDeltaBatch()
		} else {
			s.discardDeltaBatch()
		}

		s.mu.Lock()
		s.turnState.onAssistantMessage(ok && msg.Content != "")
		delete(s.activeStreamText, sessionID)
		s.deltas.firstFlushedKey = ""
		s.mu.Unlock()

		if !ok {
			// Skip non-text intermediate assistant frames (e.g. tool-call only) without terminating the active turn.
			return
		}
		cp := msg
		msgPtr := &cp
		s.publishSessionEvent(protocol.ChatWSServerFrame{
			Type:      "message",
			SessionID: sessionID,
			RequestID: reqID,
			Message:   msgPtr,
		})
		if msg.Interrupted {
			if !suppressed {
				s.publishSessionEvent(protocol.ChatWSServerFrame{
					Type:      "cancelled",
					SessionID: sessionID,
					RequestID: reqID,
				})
			}
		} else {
			s.publishSessionEvent(protocol.ChatWSServerFrame{
				Type:      "done",
				SessionID: sessionID,
				RequestID: reqID,
				Message:   msgPtr,
			})
		}

	case "turn/end":
		errText := extractTurnEndError(ev.Data)
		if errText != "" {
			s.flushDeltaBatch()
		}
		s.mu.Lock()
		reqID := s.turnState.requestID
		s.deltas.firstFlushedKey = ""
		s.turnState.onTurnEnd()
		s.mu.Unlock()
		if errText != "" {
			s.publishSessionEvent(protocol.ChatWSServerFrame{
				Type:      "error",
				SessionID: sessionID,
				RequestID: reqID,
				Code:      "TURN_FAILED",
				Error:     errText,
			})
		}
	}
}
