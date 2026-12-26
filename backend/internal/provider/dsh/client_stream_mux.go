package dsh

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// StreamFrame is one logical frame delivered on an opened /api/remote.mux stream.
type StreamFrame struct {
	Type  string          `json:"type"` // item | end | error
	Value json.RawMessage `json:"value,omitempty"`
	Error *RPCError       `json:"error,omitempty"`
}

// StreamHandle manages one logical stream over the shared /api/remote.mux WebSocket.
// Its channel is closed exclusively under mu to prevent send-on-closed or double-close panics.
type StreamHandle struct {
	id     string
	client *Client
	ch     chan StreamFrame

	mu     sync.Mutex
	closed bool
	once   sync.Once
}

func (s *StreamHandle) Events() <-chan StreamFrame {
	return s.ch
}

func (s *StreamHandle) deliver(frame StreamFrame, closeAfter bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.ch <- frame:
	default:
		// Drop the oldest queued frame so newer frames (especially terminal end/error) are never lost.
		select {
		case <-s.ch:
		default:
		}
		select {
		case s.ch <- frame:
		default:
		}
	}
	if closeAfter {
		s.closed = true
		close(s.ch)
	}
}

func (s *StreamHandle) closeChan() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	close(s.ch)
}

func (s *StreamHandle) Cancel(ctx context.Context) error {
	var err error
	s.once.Do(func() {
		err = s.client.cancelStream(ctx, s.id)
	})
	return err
}

func (c *Client) readMuxLoop() {
	defer close(c.wsDone)
	var readErr error
	for {
		_, data, err := c.wsConn.Read(c.wsCtx)
		if err != nil {
			readErr = err
			break
		}
		var env struct {
			Type     string          `json:"type"`
			StreamID string          `json:"streamId"`
			Value    json.RawMessage `json:"value"`
			Error    *RPCError       `json:"error"`
		}
		if err := json.Unmarshal(data, &env); err != nil {
			c.logger.Warn("dsh mux frame decode failed", "error", err)
			continue
		}
		if env.StreamID == "" {
			continue
		}
		c.streamReg.Dispatch(env.StreamID, StreamFrame{
			Type:  env.Type,
			Value: env.Value,
			Error: env.Error,
		})
	}

	c.streamReg.CloseAll()

	if c.closed.CompareAndSwap(false, true) && c.onClosed != nil {
		c.onClosed(readErr)
	}
}

func (c *Client) writeMuxJSON(ctx context.Context, payload any) error {
	if c.IsClosed() {
		return ErrNotConnected
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	c.wsWrite.Lock()
	defer c.wsWrite.Unlock()
	writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return c.wsConn.Write(writeCtx, websocket.MessageText, raw)
}

func (c *Client) OpenStream(ctx context.Context, endpoint string, args map[string]any) (*StreamHandle, error) {
	if c.IsClosed() {
		return nil, ErrNotConnected
	}
	h := c.streamReg.Register(c)

	if args == nil {
		args = map[string]any{}
	}
	openMsg := map[string]any{
		"type":     "open",
		"streamId": h.id,
		"endpoint": endpoint,
		"payload": map[string]any{
			"args": args,
		},
	}
	if err := c.writeMuxJSON(ctx, openMsg); err != nil {
		c.streamReg.RemoveIf(h.id, h)
		h.closeChan()
		return nil, fmt.Errorf("open dsh stream %s: %w", endpoint, err)
	}
	return h, nil
}

func (c *Client) cancelStream(ctx context.Context, streamID string) error {
	if h, existed := c.streamReg.Remove(streamID); existed {
		h.closeChan()
	}
	if c.IsClosed() {
		return nil
	}
	return c.writeMuxJSON(ctx, map[string]any{
		"type":     "cancel",
		"streamId": streamID,
	})
}
