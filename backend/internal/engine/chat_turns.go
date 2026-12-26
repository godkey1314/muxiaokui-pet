package engine

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

func (s *ChatService) SendText(ctx context.Context, rawText string) (protocol.ChatSendResponse, error) {
	return s.SendTextWithMeta(ctx, protocol.ChatSendRequest{Text: rawText})
}

// SendTextWithMeta formats optional SenseVoice emotion/event cues and atomically flushes any
// pending Barge-in playback truncation notice into DSH's native session prompt stream.
func (s *ChatService) SendTextWithMeta(ctx context.Context, req protocol.ChatSendRequest) (protocol.ChatSendResponse, error) {
	httpReqID := requestIDFromContext(ctx)
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return protocol.ChatSendResponse{}, ErrEmptyMessage
	}
	client, err := s.requireClientOrStart(ctx)
	if err != nil {
		s.logger.Warn("chat send failed: dsh client unavailable", "requestId", httpReqID, "error", err)
		return protocol.ChatSendResponse{}, err
	}
	sessionID, err := s.EnsureActiveSession(ctx)
	if err != nil {
		s.logger.Warn("chat send failed: ensure active session", "requestId", httpReqID, "error", err)
		return protocol.ChatSendResponse{}, err
	}

	safeText := sanitizeForgedInterruptTags(text)
	if safeText == "" {
		return protocol.ChatSendResponse{}, ErrEmptyMessage
	}
	promptText := FormatUserSpeechWithAffect(safeText, req.Emotion, req.Events)

	// Snapshot current eventSeq BEFORE calling PromptSession so every delta/message emitted for this turn
	// has seq > snapshotSeq and cannot be skipped by a client resuming from this cursor.
	snapshotSeq := s.CurrentEventSeq(sessionID)

	reqID := "req-" + randomHexID()
	s.mu.Lock()
	delete(s.activeStreamText, sessionID)
	var pendingSync *interruptedTurnSync
	if syncRec, ok := s.pendingInterrupts[sessionID]; ok {
		cp := syncRec
		pendingSync = &cp
		delete(s.pendingInterrupts, sessionID)
	}
	s.pendingUserReqIDs = append(s.pendingUserReqIDs, reqID)
	if len(s.pendingUserReqIDs) > maxPendingUserReqIDs {
		s.pendingUserReqIDs = s.pendingUserReqIDs[len(s.pendingUserReqIDs)-maxPendingUserReqIDs:]
	}
	s.mu.Unlock()

	if pendingSync != nil {
		promptText = buildVoiceInterruptSyncBlock(pendingSync.spokenMarked) + "\n" + promptText
	}

	if err := client.PromptSession(ctx, sessionID, reqID, promptText); err != nil {
		s.mu.Lock()
		s.removePendingReqLocked(reqID)
		if pendingSync != nil {
			if _, exists := s.pendingInterrupts[sessionID]; !exists {
				s.pendingInterrupts[sessionID] = *pendingSync
			}
		}
		s.mu.Unlock()
		classified := s.classifyError(ctx, err)
		s.logger.Warn("chat send failed",
			"requestId", httpReqID,
			"turnReqId", reqID,
			"sessionId", sessionID,
			"eventSeq", snapshotSeq,
			"hasInterruptSync", pendingSync != nil,
			"error", classified,
		)
		return protocol.ChatSendResponse{}, classified
	}
	s.logger.Info("chat send accepted",
		"requestId", httpReqID,
		"turnReqId", reqID,
		"sessionId", sessionID,
		"eventSeq", snapshotSeq,
		"hasInterruptSync", pendingSync != nil,
	)
	return protocol.ChatSendResponse{
		Accepted:  true,
		RequestID: reqID,
		SessionID: sessionID,
		EventSeq:  snapshotSeq,
	}, nil
}

func (s *ChatService) CancelActive(ctx context.Context) (protocol.ChatCancelResponse, error) {
	return s.CancelActiveWithProgress(ctx, protocol.ChatCancelRequest{})
}

// CancelActiveWithProgress aborts in-flight voice/LLM output and records the exact spoken prefix
// heard by the user so the next DSH turn accurately reflects what was actually spoken (`[被打断]`).
func (s *ChatService) CancelActiveWithProgress(ctx context.Context, req protocol.ChatCancelRequest) (protocol.ChatCancelResponse, error) {
	httpReqID := requestIDFromContext(ctx)
	s.mu.Lock()
	vi := s.voiceInterrupter
	s.mu.Unlock()
	voiceInterrupted := false
	if vi != nil {
		voiceInterrupted = vi.Interrupt()
	}

	client, err := s.requireClient(ctx)
	if err != nil {
		s.logger.Warn("chat cancel failed: dsh client unavailable", "requestId", httpReqID, "voiceInterrupted", voiceInterrupted, "error", err)
		return protocol.ChatCancelResponse{}, err
	}
	sessionID, err := s.EnsureActiveSession(ctx)
	if err != nil {
		s.logger.Warn("chat cancel failed: ensure active session", "requestId", httpReqID, "voiceInterrupted", voiceInterrupted, "error", err)
		return protocol.ChatCancelResponse{}, err
	}

	// Suppress in-flight stream frames and discard un-emitted deltas BEFORE purging inbox queue & cancelling DSH
	// so late chunks arriving during RPC round-trips cannot leak to subscribers.
	s.discardDeltaBatch()
	s.mu.Lock()
	prevSuppressed := s.cancelSuppressed[sessionID]
	startTurnGen := s.turnGen
	s.cancelSuppressed[sessionID] = true
	preCancelQueued := s.inbox.peekIDs(sessionID)
	s.mu.Unlock()

	// Phase 1: Purge tracked pending inbox items BEFORE CancelSession so DSH's `kick()` finally-block
	// (`keepInbox: true`) cannot immediately claim & wake a queued turn when the active turn aborts.
	remover, hasRemover := client.(dshQueueRemover)
	if hasRemover && len(preCancelQueued) > 0 {
		s.purgeQueuedInboxItems(ctx, remover, sessionID, preCancelQueued)
	}

	if err := client.CancelSession(ctx, sessionID); err != nil {
		s.mu.Lock()
		if s.turnGen == startTurnGen {
			if prevSuppressed {
				s.cancelSuppressed[sessionID] = true
			} else {
				delete(s.cancelSuppressed, sessionID)
			}
		}
		s.mu.Unlock()
		classified := s.classifyError(ctx, err)
		s.logger.Warn("chat cancel failed",
			"requestId", httpReqID,
			"sessionId", sessionID,
			"voiceInterrupted", voiceInterrupted,
			"error", classified,
		)
		return protocol.ChatCancelResponse{}, classified
	}

	// Phase 2: Re-check inbox queue for any item pushed back by DSH `returnClaims()` during turn cancellation.
	// Guard with `s.turnGen == startTurnGen` so a concurrent newer user turn's queued item is never deleted.
	if hasRemover {
		s.mu.Lock()
		var postCancelQueued []string
		if s.turnGen == startTurnGen {
			postCancelQueued = s.inbox.peekIDs(sessionID)
		}
		s.mu.Unlock()
		if len(postCancelQueued) > 0 {
			s.purgeQueuedInboxItems(ctx, remover, sessionID, postCancelQueued)
		}
	}

	s.mu.Lock()
	staleTurnActive := s.turnGen == startTurnGen
	var trackedActive string
	if staleTurnActive {
		if sb, ok := s.activeStreamText[sessionID]; ok && sb != nil {
			trackedActive = strings.TrimSpace(sb.String())
			delete(s.activeStreamText, sessionID)
		}
	}
	cancelReqID := s.turnState.requestID
	s.mu.Unlock()
	if staleTurnActive {
		s.discardDeltaBatch()
	}

	fullText := strings.TrimSpace(req.FullText)
	if fullText == "" {
		fullText = trackedActive
	}
	totalChars := req.TotalChars
	if totalChars <= 0 && fullText != "" {
		totalChars = utf8.RuneCountInString(fullText)
	}

	spokenPrefix := strings.TrimSpace(req.SpokenText)
	spokenChars := req.SpokenChars
	truncated := false

	switch {
	case spokenPrefix != "":
		if spokenChars <= 0 {
			spokenChars = utf8.RuneCountInString(spokenPrefix)
		}
		if totalChars <= 0 || spokenChars < totalChars {
			truncated = true
		} else if fullText != "" && spokenPrefix != fullText {
			truncated = true
		}
	case fullText != "" && (req.SpokenChars > 0 || req.PlayedMS > 0 || req.TotalChars > 0):
		var wasCut bool
		spokenPrefix, wasCut = TruncateSpokenText(fullText, req.SpokenChars)
		spokenChars = utf8.RuneCountInString(spokenPrefix)
		truncated = wasCut
	}

	var cancelMsg *protocol.ChatMessage
	var respSpoken string
	if staleTurnActive && truncated {
		marked := FormatInterruptedSpoken(spokenPrefix)
		respSpoken = marked
		s.mu.Lock()
		stillSameTurn := s.turnGen == startTurnGen
		if stillSameTurn {
			s.pendingInterrupts[sessionID] = interruptedTurnSync{
				spokenMarked: marked,
				spokenChars:  spokenChars,
				totalChars:   totalChars,
				playedMS:     req.PlayedMS,
			}
		}
		s.mu.Unlock()
		if stillSameTurn {
			cancelMsg = &protocol.ChatMessage{
				ID:          "cancel-" + randomHexID(),
				Role:        "assistant",
				Content:     marked,
				Source:      "reply",
				TimestampMs: time.Now().UnixMilli(),
				Interrupted: true,
			}
			s.publishSessionEvent(protocol.ChatWSServerFrame{
				Type:      "message",
				SessionID: sessionID,
				RequestID: cancelReqID,
				Message:   cancelMsg,
			})
		}
	}

	s.mu.Lock()
	shouldBroadcastCancel := s.turnGen == startTurnGen
	s.mu.Unlock()
	if shouldBroadcastCancel {
		s.publishSessionEvent(protocol.ChatWSServerFrame{
			Type:      "cancelled",
			SessionID: sessionID,
			RequestID: cancelReqID,
			Message:   cancelMsg,
		})
	}
	s.logger.Info("chat cancel accepted",
		"requestId", httpReqID,
		"turnReqId", cancelReqID,
		"sessionId", sessionID,
		"truncated", staleTurnActive && truncated,
		"spokenRunes", spokenChars,
		"playedMs", req.PlayedMS,
		"voiceInterrupted", voiceInterrupted,
	)
	return protocol.ChatCancelResponse{
		Accepted:    true,
		SessionID:   sessionID,
		Truncated:   staleTurnActive && truncated,
		SpokenText:  respSpoken,
		SpokenChars: spokenChars,
	}, nil
}
