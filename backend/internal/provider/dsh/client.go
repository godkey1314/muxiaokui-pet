package dsh

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"muxiaokui-companion/internal/redact"
)

const (
	defaultRPCTimeout    = 20 * time.Second
	discoverRPCTimeout   = 30 * time.Second
	streamEventQueueSize = 128
	maxRPCResponseBytes  = 8 * 1024 * 1024
	maxErrorBodyRunes    = 240
)

var (
	ErrNotConnected = errors.New("dsh client is not connected")
	ErrInvalidInput = errors.New("invalid dsh input")

	reValidRoute = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

// SanitizeSensitiveText strips launch tokens, URL credentials, Bearer headers, and secret KV pairs.
func SanitizeSensitiveText(s string) string {
	return redact.Text(s)
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "..."
}

// RPCError represents a structured RemoteError returned by DSH Gateway.
type RPCError struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Details json.RawMessage `json:"details,omitempty"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	if e.Code != "" {
		return fmt.Sprintf("dsh rpc %s: %s", e.Code, e.Message)
	}
	return e.Message
}

// Client owns one authenticated loopback session (HTTP RPC + /api/remote.mux WS) to a running DSH host.
type Client struct {
	baseURL     string
	launchToken string
	cookie      string
	httpClient  *http.Client
	logger      *slog.Logger

	wsConn  *websocket.Conn
	wsWrite sync.Mutex
	wsCtx   context.Context
	wsStop  context.CancelFunc
	wsDone  chan struct{}

	streamReg *streamRegistry

	closed   atomic.Bool
	onClosed func(err error)
}

type ClientOptions struct {
	HTTPClient *http.Client
	Logger     *slog.Logger
	OnClosed   func(err error)
}

// Connect authenticates against DSH `/connect?token=...`, captures the signed API v2 Cookie,
// and immediately opens the `/api/remote.mux` WebSocket to keep the owner API Peer alive.
func Connect(ctx context.Context, baseURL, launchToken string, opts ClientOptions) (*Client, error) {
	parsedBase, err := url.Parse(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	if err != nil || parsedBase.Host == "" {
		return nil, fmt.Errorf("invalid dsh base url")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		tr := &http.Transport{
			Proxy: nil, // Loopback only: never route through host proxy.
		}
		httpClient = &http.Client{
			Transport: tr,
			Timeout:   defaultRPCTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}

	connectURL := fmt.Sprintf("%s/connect?token=%s", parsedBase.String(), url.QueryEscape(launchToken))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, connectURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build dsh /connect request: %s", SanitizeSensitiveText(err.Error()))
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("dsh /connect failed: %s", SanitizeSensitiveText(err.Error()))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return nil, fmt.Errorf("dsh /connect rejected with HTTP %d", resp.StatusCode)
	}
	cookieParts := make([]string, 0, len(resp.Cookies()))
	for _, ck := range resp.Cookies() {
		if ck.Name != "" && ck.Value != "" {
			cookieParts = append(cookieParts, ck.Name+"="+ck.Value)
		}
	}
	if len(cookieParts) == 0 {
		return nil, errors.New("dsh /connect returned no authentication cookie")
	}
	cookieHeader := strings.Join(cookieParts, "; ")

	wsScheme := "ws"
	if parsedBase.Scheme == "https" {
		wsScheme = "wss"
	}
	wsURL := fmt.Sprintf("%s://%s/api/remote.mux", wsScheme, parsedBase.Host)
	dialHeaders := http.Header{}
	dialHeaders.Set("Cookie", cookieHeader)
	dialHeaders.Set("Origin", parsedBase.Scheme+"://"+parsedBase.Host)

	wsConn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: httpClient,
		HTTPHeader: dialHeaders,
	})
	if err != nil {
		return nil, fmt.Errorf("dsh /api/remote.mux dial failed: %w", err)
	}
	wsConn.SetReadLimit(maxRPCResponseBytes)

	wsCtx, wsStop := context.WithCancel(context.Background())
	c := &Client{
		baseURL:     parsedBase.String(),
		launchToken: launchToken,
		cookie:      cookieHeader,
		httpClient:  httpClient,
		logger:      logger,
		wsConn:      wsConn,
		wsCtx:       wsCtx,
		wsStop:      wsStop,
		wsDone:      make(chan struct{}),
		streamReg:   newStreamRegistry(),
		onClosed:    opts.OnClosed,
	}
	go c.readMuxLoop()
	return c, nil
}

func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	if !c.closed.CompareAndSwap(false, true) {
		<-c.wsDone
		return nil
	}
	c.wsStop()
	err := c.wsConn.Close(websocket.StatusNormalClosure, "client shutdown")
	<-c.wsDone
	return err
}

func (c *Client) IsClosed() bool {
	return c == nil || c.closed.Load()
}

// WebSession exchanges the process launch token at DSH's browser login entry (`GET /?token=...`)
// to mint an independent v1 browser-session cookie. Reusing `/connect`'s v2 API Peer cookie would
// collide with this Client's single-socket `/api/remote.mux` claim (HTTP 409 on browser WS upgrade).
// The launch token stays inside provider/dsh and is never returned or logged.
func (c *Client) WebSession(ctx context.Context) (baseURL string, cookies []*http.Cookie, err error) {
	if c.IsClosed() {
		return "", nil, ErrNotConnected
	}
	if c.launchToken == "" {
		return "", nil, errors.New("dsh launch token unavailable")
	}
	loginURL := fmt.Sprintf("%s/?token=%s", c.baseURL, url.QueryEscape(c.launchToken))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, loginURL, nil)
	if err != nil {
		return "", nil, fmt.Errorf("build dsh browser login request: %s", SanitizeSensitiveText(err.Error()))
	}
	noRedirectClient := *c.httpClient
	noRedirectClient.Jar = nil
	noRedirectClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := noRedirectClient.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("dsh browser login failed: %s", SanitizeSensitiveText(err.Error()))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return "", nil, fmt.Errorf("dsh browser login rejected with HTTP %d", resp.StatusCode)
	}
	cookies = make([]*http.Cookie, 0, len(resp.Cookies()))
	for _, ck := range resp.Cookies() {
		if ck.Name != "" && ck.Value != "" {
			dup := *ck
			cookies = append(cookies, &dup)
		}
	}
	if len(cookies) == 0 {
		return "", nil, errors.New("dsh browser login returned no session cookie")
	}
	return c.baseURL, cookies, nil
}

type rpcRequestEnvelope struct {
	Type    string            `json:"type"`
	RPCID   string            `json:"rpcId"`
	Method  string            `json:"method"`
	Payload rpcRequestPayload `json:"payload"`
}

type rpcRequestPayload struct {
	Args map[string]any `json:"args"`
}

type rpcResponseEnvelope struct {
	Type   string `json:"type"`
	RPCID  string `json:"rpcId"`
	Result struct {
		OK    bool            `json:"ok"`
		Value json.RawMessage `json:"value"`
		Error *RPCError       `json:"error"`
	} `json:"result"`
}

// CallRPC executes one HTTP Unary RPC against DSH `/api/<namespace>/<method>`.
func (c *Client) CallRPC(ctx context.Context, method string, args map[string]any, out any) error {
	if c.IsClosed() {
		return ErrNotConnected
	}
	if args == nil {
		args = map[string]any{}
	}
	rpcID := randomShortID()
	bodyBytes, err := json.Marshal(rpcRequestEnvelope{
		Type:   "client-request",
		RPCID:  rpcID,
		Method: method,
		Payload: rpcRequestPayload{
			Args: args,
		},
	})
	if err != nil {
		return fmt.Errorf("marshal rpc %s: %w", method, err)
	}

	endpointURL := c.baseURL + "/api/" + strings.TrimLeft(method, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return fmt.Errorf("build rpc request %s: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", c.cookie)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("dsh rpc %s transport error: %w", method, err)
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxRPCResponseBytes+1))
	if err != nil {
		return fmt.Errorf("read dsh rpc %s response: %w", method, err)
	}
	if len(rawResp) > maxRPCResponseBytes {
		return fmt.Errorf("dsh rpc %s response exceeded %d bytes", method, maxRPCResponseBytes)
	}
	if resp.StatusCode != http.StatusOK {
		var errEnv rpcResponseEnvelope
		if json.Unmarshal(rawResp, &errEnv) == nil && errEnv.Result.Error != nil {
			return errEnv.Result.Error
		}
		safeBody := truncateRunes(SanitizeSensitiveText(strings.TrimSpace(string(rawResp))), maxErrorBodyRunes)
		return fmt.Errorf("dsh rpc %s HTTP %d: %s", method, resp.StatusCode, safeBody)
	}

	var env rpcResponseEnvelope
	if err := json.Unmarshal(rawResp, &env); err != nil {
		return fmt.Errorf("decode dsh rpc %s envelope: %w", method, err)
	}
	if !env.Result.OK {
		if env.Result.Error != nil {
			return env.Result.Error
		}
		return &RPCError{Code: "gateway/internal", Message: "unknown dsh rpc failure"}
	}
	if out != nil && len(env.Result.Value) > 0 && string(env.Result.Value) != "null" {
		if err := json.Unmarshal(env.Result.Value, out); err != nil {
			return fmt.Errorf("decode dsh rpc %s value: %w", method, err)
		}
	}
	return nil
}

func randomShortID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}
