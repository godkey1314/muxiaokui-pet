package transport

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/protocol"
)

// ── Live WebSocket Chat Channel (/ws/chat) ───────────────────────────────────

func (h *dshHandlers) handleChatWS(w http.ResponseWriter, r *http.Request) {
	// Validate loopback origin explicitly (localSecurityMiddleware skips GET Origin checks).
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !isLoopbackOrigin(origin) {
		writeCodedError(w, h.logger, errcode.ForbiddenOrigin, "拒绝非本机来源的 WebSocket 连接")
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: []string{
			"127.0.0.1", "127.0.0.1:*",
			"localhost", "localhost:*",
			"[::1]", "[::1]:*",
		},
	})
	if err != nil {
		h.logger.Warn("ws chat accept failed", "requestId", requestIDFromContext(r.Context()), "error", err)
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "bye")
	conn.SetReadLimit(64 * 1024)

	subID, subCh, unsubscribe, ok := h.chat.Subscribe()
	if !ok {
		_ = conn.Close(websocket.StatusGoingAway, "server shutting down")
		return
	}
	defer unsubscribe()
	if h.onChatWSConnect != nil {
		h.onChatWSConnect()
	}

	wsCtx, wsCancel := context.WithCancel(r.Context())
	defer wsCancel()

	writeFrame := func(frame protocol.ChatWSServerFrame) error {
		payload, mErr := json.Marshal(frame)
		if mErr != nil {
			return mErr
		}
		wCtx, cancel := context.WithTimeout(wsCtx, 8*time.Second)
		defer cancel()
		return conn.Write(wCtx, websocket.MessageText, payload)
	}

	// Send initial status snapshot right after connecting.
	initCtx, initCancel := context.WithTimeout(wsCtx, 3*time.Second)
	status := h.chat.Status(initCtx)
	initCancel()
	if err := writeFrame(protocol.ChatWSServerFrame{
		Type:      "status",
		SessionID: status.ActiveSessionID,
		Status:    &status,
	}); err != nil {
		return
	}

	// Strict read/write separation & ordered replay barrier (aligned with ai_stock):
	// Writer goroutine executes BeginSessionReplay -> send session_ready + replay -> FinishSessionReplay
	// so live frames never overtake replay frames.
	controlCh := make(chan protocol.ChatWSClientFrame, 16)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer wsCancel()
		for {
			_, data, readErr := conn.Read(wsCtx)
			if readErr != nil {
				return
			}
			var cmd protocol.ChatWSClientFrame
			if json.Unmarshal(data, &cmd) != nil {
				continue
			}
			select {
			case controlCh <- cmd:
			case <-wsCtx.Done():
				return
			}
		}
	}()

	handleControl := func(cmd protocol.ChatWSClientFrame) error {
		switch cmd.Type {
		case "heartbeat":
			return writeFrame(protocol.ChatWSServerFrame{Type: "heartbeat_ack"})
		case "page_visibility":
			if cmd.Visible != nil {
				h.chat.SetSubscriberVisible(subID, *cmd.Visible)
			}
			return nil
		case "session_init":
			targetSID := strings.TrimSpace(cmd.SessionID)
			if targetSID == "" {
				targetSID = h.chat.ActiveSessionID()
			}
			if targetSID == "" {
				ensCtx, ensCancel := context.WithTimeout(wsCtx, 6*time.Second)
				if resolved, ensErr := h.chat.EnsureActiveSession(ensCtx); ensErr == nil {
					targetSID = resolved
				}
				ensCancel()
			}
			replay, curSeq := h.chat.BeginSessionReplay(subID, targetSID, cmd.LastEventSeq, cmd.SkipReplay)
			// Only report watermark in session_ready when no replay frames follow; otherwise replay frames
			// advance the client's monotonic lastEventSeq one by one so nothing gets dropped as duplicate.
			readyWatermark := curSeq
			if len(replay) > 0 {
				readyWatermark = cmd.LastEventSeq
			}
			if err := writeFrame(protocol.ChatWSServerFrame{
				Type:         "session_ready",
				SessionID:    targetSID,
				LastEventSeq: readyWatermark,
			}); err != nil {
				_ = h.chat.FinishSessionReplay(subID)
				return err
			}
			for _, rf := range replay {
				if err := writeFrame(rf); err != nil {
					_ = h.chat.FinishSessionReplay(subID)
					return err
				}
			}
			staged := h.chat.FinishSessionReplay(subID)
			for _, sf := range staged {
				if err := writeFrame(sf); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for {
		// Prioritize control frames (session_init / heartbeat) over live stream frames.
		select {
		case cmd := <-controlCh:
			if err := handleControl(cmd); err != nil {
				wsCancel()
				<-readDone
				return
			}
			continue
		default:
		}

		select {
		case <-wsCtx.Done():
			<-readDone
			return
		case cmd := <-controlCh:
			if err := handleControl(cmd); err != nil {
				wsCancel()
				<-readDone
				return
			}
		case frame, ok := <-subCh:
			if !ok {
				wsCancel()
				<-readDone
				return
			}
			if err := writeFrame(frame); err != nil {
				wsCancel()
				<-readDone
				return
			}
		}
	}
}
