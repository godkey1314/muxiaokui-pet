package engine

import (
	"context"
	"encoding/json"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

func canReuseActiveSession(mode, curID, curDate, today string, rolledLaunch bool) bool {
	if curID == "" {
		return false
	}
	switch mode {
	case protocol.SessionRolloverManual:
		return true
	case protocol.SessionRolloverOnLaunch:
		return rolledLaunch
	default:
		return curDate == today
	}
}

// EnsureActiveSession resolves or creates the primary companion DSH session according to the configured
// session rollover policy ("daily" | "on_launch" | "manual") and ensures a live follow stream.
// Serialized via sessionInitMu to prevent concurrent cold-start or rollover calls from creating duplicate sessions.
func (s *ChatService) EnsureActiveSession(ctx context.Context) (string, error) {
	client, err := s.requireClient(ctx)
	if err != nil {
		return "", err
	}

	mode := s.GetCompanionFeatures(ctx).SessionRolloverMode
	today := s.currentTime().Format("2006-01-02")

	s.mu.Lock()
	cur := s.activeSessionID
	curDate := s.activeSessionDate
	rolledLaunch := s.rolledOverOnLaunch
	s.mu.Unlock()
	if canReuseActiveSession(mode, cur, curDate, today, rolledLaunch) {
		s.ensureFollowStream(cur)
		return cur, nil
	}

	resolved, broadcastSID, err := func() (string, string, error) {
		s.sessionInitMu.Lock()
		defer s.sessionInitMu.Unlock()

		mode = s.GetCompanionFeatures(ctx).SessionRolloverMode
		today = s.currentTime().Format("2006-01-02")

		s.mu.Lock()
		cur = s.activeSessionID
		curDate = s.activeSessionDate
		rolledLaunch = s.rolledOverOnLaunch
		s.mu.Unlock()
		if canReuseActiveSession(mode, cur, curDate, today, rolledLaunch) {
			s.ensureFollowStream(cur)
			return cur, "", nil
		}

		var savedID string
		var savedDate string
		if s.store != nil {
			if v, ok, err := s.store.GetSetting(ctx, settingKeyActiveDSHSessionID); err == nil && ok {
				savedID = strings.TrimSpace(v)
			}
			if v, ok, err := s.store.GetSetting(ctx, settingKeyActiveDSHSessionDate); err == nil && ok {
				savedDate = strings.TrimSpace(v)
			}
		}

		// Policy 1: on_launch creates a fresh session once per process lifecycle (never mid-conversation after an active session is already established).
		if mode == protocol.SessionRolloverOnLaunch && !rolledLaunch && cur == "" {
			created, cErr := client.CreateSession(ctx, s.host.WorkDir())
			if cErr != nil {
				return "", "", s.classifyError(ctx, cErr)
			}
			s.setActiveSessionForDate(ctx, created, today, true)
			s.ensureFollowStream(created)
			return created, "", nil
		}

		// Active in-memory session exists: only daily rollover needs handling here;
		// hot-switching to on_launch keeps the active session and takes effect on next process launch.
		if cur != "" {
			effectiveDate := curDate
			if effectiveDate == "" {
				effectiveDate = savedDate
			}
			if mode == protocol.SessionRolloverDaily && effectiveDate != "" && effectiveDate != today {
				created, cErr := client.CreateSession(ctx, s.host.WorkDir())
				if cErr != nil {
					return "", "", s.classifyError(ctx, cErr)
				}
				s.setActiveSessionForDate(ctx, created, today, true)
				s.ensureFollowStream(created)
				return created, created, nil
			}
			s.mu.Lock()
			s.rolledOverOnLaunch = true
			if mode == protocol.SessionRolloverDaily {
				s.activeSessionDate = today
			}
			s.mu.Unlock()
			if mode == protocol.SessionRolloverDaily && s.store != nil {
				if err := s.store.SetSetting(ctx, settingKeyActiveDSHSessionDate, today); err != nil {
					s.logger.Warn("persist active_dsh_session_date failed", "error", err)
				}
			}
			s.ensureFollowStream(cur)
			return cur, "", nil
		}

		// Cold start in daily mode: if the persisted session belongs to a prior day, roll over immediately
		// so fish-memory consolidates yesterday's conversation and recalls it across days.
		if mode == protocol.SessionRolloverDaily && savedID != "" && savedDate != "" && savedDate != today {
			created, cErr := client.CreateSession(ctx, s.host.WorkDir())
			if cErr != nil {
				return "", "", s.classifyError(ctx, cErr)
			}
			s.setActiveSessionForDate(ctx, created, today, true)
			s.ensureFollowStream(created)
			return created, "", nil
		}

		probeSet := s.loadProbeSessionSet(ctx)
		sessions, listErr := client.ListSessions(ctx)
		resolvedID := ""
		canReusePriorList := mode != protocol.SessionRolloverDaily || savedDate == "" || savedDate == today
		if listErr == nil && canReusePriorList {
			if savedID != "" && !probeSet[savedID] {
				for _, item := range sessions {
					if item.SessionID == savedID {
						resolvedID = savedID
						break
					}
				}
			}
			if resolvedID == "" {
				// Reuse the most recently active non-blank companion session (never diagnostic probe sessions).
				var bestUpdated int64 = -1
				for _, item := range sessions {
					if probeSet[item.SessionID] {
						continue
					}
					if !item.Blank && item.UpdatedAt > bestUpdated {
						bestUpdated = item.UpdatedAt
						resolvedID = item.SessionID
					}
				}
			}
		}

		createdFresh := false
		if resolvedID == "" {
			created, cErr := client.CreateSession(ctx, s.host.WorkDir())
			if cErr != nil {
				return "", "", s.classifyError(ctx, cErr)
			}
			resolvedID = created
			createdFresh = true
		}

		dateToStore := today
		persistDate := createdFresh || mode == protocol.SessionRolloverDaily
		if !persistDate {
			dateToStore = savedDate
		}
		s.setActiveSessionForDate(ctx, resolvedID, dateToStore, persistDate)
		s.ensureFollowStream(resolvedID)
		return resolvedID, "", nil
	}()
	if err != nil {
		return "", err
	}
	if broadcastSID != "" {
		s.broadcastActiveSessionStatus(ctx, broadcastSID)
	}
	return resolved, nil
}

// NewSession starts a fresh DSH session (e.g. for a new day) while plugins hand over memory & mood automatically.
func (s *ChatService) NewSession(ctx context.Context) (string, int64, error) {
	client, err := s.requireClient(ctx)
	if err != nil {
		return "", 0, err
	}
	s.sessionInitMu.Lock()
	created, err := client.CreateSession(ctx, s.host.WorkDir())
	if err != nil {
		s.sessionInitMu.Unlock()
		return "", 0, s.classifyError(ctx, err)
	}
	today := s.currentTime().Format("2006-01-02")
	s.setActiveSessionForDate(ctx, created, today, true)
	s.ensureFollowStream(created)
	s.sessionInitMu.Unlock()

	s.broadcastActiveSessionStatus(ctx, created)
	return created, s.CurrentEventSeq(created), nil
}

func (s *ChatService) broadcastActiveSessionStatus(ctx context.Context, sessionID string) {
	status := s.Status(ctx)
	s.broadcastControl(protocol.ChatWSServerFrame{
		Type:      "status",
		SessionID: sessionID,
		Status:    &status,
	})
}

func (s *ChatService) setActiveSessionForDate(ctx context.Context, sessionID, sessionDate string, persistDate bool) {
	s.flushDeltaBatch()
	s.mu.Lock()
	prevSessionID := s.activeSessionID
	s.activeSessionID = sessionID
	s.activeSessionDate = sessionDate
	s.rolledOverOnLaunch = true
	s.pendingUserReqIDs = nil
	s.deltas.firstFlushedKey = ""
	s.turnState.reset()
	if prevSessionID != "" && prevSessionID != sessionID {
		delete(s.activeStreamText, prevSessionID)
		delete(s.cancelSuppressed, prevSessionID)
		delete(s.pendingInterrupts, prevSessionID)
		s.inbox.deleteSession(prevSessionID)
	}
	s.inbox.deleteSession(sessionID)
	s.mu.Unlock()

	if s.store != nil {
		if err := s.store.SetSetting(ctx, settingKeyActiveDSHSessionID, sessionID); err != nil {
			s.logger.Warn("persist active_dsh_session_id failed", "error", err)
		}
		if persistDate && sessionDate != "" {
			if err := s.store.SetSetting(ctx, settingKeyActiveDSHSessionDate, sessionDate); err != nil {
				s.logger.Warn("persist active_dsh_session_date failed", "error", err)
			}
		}
	}
}

func (s *ChatService) GetHistory(ctx context.Context, limit int) (protocol.ChatHistoryResponse, error) {
	client, err := s.requireClient(ctx)
	if err != nil {
		return protocol.ChatHistoryResponse{}, err
	}
	sessionID, err := s.EnsureActiveSession(ctx)
	if err != nil {
		return protocol.ChatHistoryResponse{}, err
	}
	if limit <= 0 || limit > 200 {
		limit = defaultHistoryLimit
	}
	snapshotSeq := s.CurrentEventSeq(sessionID)
	page, err := client.SessionEvents(ctx, sessionID, limit)
	if err != nil {
		return protocol.ChatHistoryResponse{}, s.classifyError(ctx, err)
	}
	messages := make([]protocol.ChatMessage, 0, len(page.Records))
	var turn turnAttributionState
	for _, rec := range page.Records {
		if rec.Type != "event" {
			continue
		}
		ev := rec.Event
		switch ev.Type {
		case "turn/start":
			turn.onTurnStart()
		case "user/message":
			msg, role, ok, parsed := parseUserWireEvent(ev)
			if parsed {
				turn.onUserMessage(role, extractUserRPCID(ev.Data), false)
			}
			if ok && role == userWireRoleUser {
				if markedPrev, cleanUser, hadSync := extractVoiceInterruptSync(msg.Content); hadSync {
					if markedPrev != "" {
						for idx := len(messages) - 1; idx >= 0; idx-- {
							if messages[idx].Role == "assistant" {
								messages[idx].Content = markedPrev
								messages[idx].Interrupted = true
								break
							}
						}
					}
					msg.Content = cleanUser
				}
				msg.Content = stripUserAffectPrefix(msg.Content)
				if msg.Content != "" {
					messages = append(messages, msg)
				}
			}
		case "assistant/message":
			if msg, ok := parseAssistantWireEvent(ev, turn.isProactiveAssistant()); ok {
				messages = append(messages, msg)
				turn.onAssistantMessage(msg.Content != "")
			}
		case "turn/end":
			turn.onTurnEnd()
		}
	}
	return protocol.ChatHistoryResponse{
		SessionID: sessionID,
		EventSeq:  snapshotSeq,
		Messages:  messages,
	}, nil
}

func (s *ChatService) loadProbeSessionSet(ctx context.Context) map[string]bool {
	set := make(map[string]bool)
	if s.store == nil {
		return set
	}
	raw, ok, err := s.store.GetSetting(ctx, settingKeyProbeDSHSessions)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return set
	}
	var ids []string
	if json.Unmarshal([]byte(raw), &ids) == nil {
		for _, id := range ids {
			if t := strings.TrimSpace(id); t != "" {
				set[t] = true
			}
		}
	}
	return set
}

func (s *ChatService) createFreshProbeSession(ctx context.Context, client DSHClient) (string, error) {
	created, err := client.CreateSession(ctx, s.host.WorkDir())
	if err != nil {
		return "", err
	}
	if s.store != nil {
		var ids []string
		if raw, ok, rErr := s.store.GetSetting(ctx, settingKeyProbeDSHSessions); rErr == nil && ok && strings.TrimSpace(raw) != "" {
			_ = json.Unmarshal([]byte(raw), &ids)
		}
		ids = append(ids, created)
		if len(ids) > maxTrackedProbeSessions {
			ids = ids[len(ids)-maxTrackedProbeSessions:]
		}
		if encoded, mErr := json.Marshal(ids); mErr == nil {
			_ = s.store.SetSetting(ctx, settingKeyProbeDSHSessions, string(encoded))
		}
	}
	return created, nil
}
