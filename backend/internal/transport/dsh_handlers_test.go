package transport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"muxiaokui-companion/internal/engine"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/dsh"
	"muxiaokui-companion/internal/provider/voice"
	"muxiaokui-companion/internal/sensory"
	"muxiaokui-companion/internal/store"
)

type stubTransportDSHClient struct {
	mu            sync.Mutex
	activeModel   protocol.DSHModelSelection
	sessions      []dsh.SessionSummary
	lastPrompt    string
	webSessionErr error
	onWebSession  func()
}

func (c *stubTransportDSHClient) ListSessions(_ context.Context) ([]dsh.SessionSummary, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]dsh.SessionSummary(nil), c.sessions...), nil
}
func (c *stubTransportDSHClient) CreateSession(_ context.Context, _ string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessions = append(c.sessions, dsh.SessionSummary{SessionID: "sess-route-1"})
	return "sess-route-1", nil
}
func (c *stubTransportDSHClient) SelectModel(_ context.Context, _ string, sel protocol.DSHModelSelection) (protocol.DSHModelSelection, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.activeModel = sel
	return sel, nil
}
func (c *stubTransportDSHClient) PromptSession(_ context.Context, _, _, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastPrompt = text
	return nil
}
func (c *stubTransportDSHClient) CancelSession(_ context.Context, _ string) error { return nil }
func (c *stubTransportDSHClient) SessionEvents(_ context.Context, _ string, _ int) (dsh.SessionEventsPage, error) {
	return dsh.SessionEventsPage{}, nil
}
func (c *stubTransportDSHClient) FollowSession(_ context.Context, _ string) (*dsh.StreamHandle, error) {
	return nil, dsh.ErrNotConnected
}
func (c *stubTransportDSHClient) GetProvidersSnapshot(_ context.Context) (protocol.DSHProvidersResponse, error) {
	return protocol.DSHProvidersResponse{
		Ready: true,
		Providers: []protocol.DSHProviderView{
			{ID: "deepseek", DisplayName: "DeepSeek", SettingsNs: "llm-pi-ai", HasAPIKey: true, Routable: true},
		},
		ModelGroups: []protocol.DSHModelGroupView{
			{ID: "deepseek", Name: "DeepSeek", Models: []protocol.DSHModelEntry{{ID: "deepseek-chat", Name: "DeepSeek Chat"}}},
		},
	}, nil
}
func (c *stubTransportDSHClient) SaveProvider(_ context.Context, _ string, _ protocol.UpdateDSHProviderRequest) error {
	return nil
}
func (c *stubTransportDSHClient) DiscoverModels(_ context.Context, req protocol.DiscoverDSHModelsRequest) ([]protocol.DSHModelEntry, error) {
	if req.SettingsNs != "" && req.SettingsNs != "llm-pi-ai" && !strings.HasPrefix(req.SettingsNs, "llm-") {
		return nil, dsh.ErrInvalidInput
	}
	if req.Provider == "empty-provider" {
		return nil, nil
	}
	return []protocol.DSHModelEntry{{ID: "deepseek-chat", Name: "DeepSeek Chat"}}, nil
}
func (c *stubTransportDSHClient) WebSession(context.Context) (string, []*http.Cookie, error) {
	c.mu.Lock()
	err := c.webSessionErr
	hook := c.onWebSession
	c.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err != nil {
		return "", nil, err
	}
	return "http://127.0.0.1:50123", []*http.Cookie{{Name: "dsh-auth-test", Value: "v1.browser-cookie-secret", MaxAge: 3600}}, nil
}

type stubTransportHost struct {
	mu     sync.Mutex
	client *stubTransportDSHClient
	status *protocol.DSHStatusResponse
}

func (h *stubTransportHost) Client() engine.DSHClient {
	h.mu.Lock()
	c := h.client
	h.mu.Unlock()
	if c == nil {
		return nil
	}
	return c
}
func (h *stubTransportHost) WorkDir() string { return "." }
func (h *stubTransportHost) Status(_ context.Context, activeSessionID string) protocol.DSHStatusResponse {
	h.mu.Lock()
	st := h.status
	h.mu.Unlock()
	if st != nil {
		cp := *st
		cp.ActiveSessionID = activeSessionID
		return cp
	}
	return protocol.DSHStatusResponse{
		State:           "ready",
		Profile:         protocol.DSHCompanionProfileName,
		ProfileReady:    true,
		ActiveSessionID: activeSessionID,
		Plugins:         []protocol.DSHPluginStatusView{},
	}
}
func (h *stubTransportHost) Restart(_ context.Context) error { return nil }

func TestDSHRoutesStudioIsolationAndChatWSHandshake(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := &stubTransportDSHClient{}
	host := &stubTransportHost{client: client}
	chatSvc := engine.NewChatService(host, st, logger)
	t.Cleanup(chatSvc.Shutdown)

	// 1. Verify EnableStudio=false physically hides /api/studio/dsh/* while keeping /api/dsh/* and /ws/chat working.
	var wsConnectCalls atomic.Int32
	releaseMux := NewMux(RouterConfig{
		Logger:          logger,
		EnableStudio:    false,
		Chat:            chatSvc,
		OnChatWSConnect: func() { wsConnectCalls.Add(1) },
	})
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/studio/dsh/web-session"},
	} {
		rec := httptest.NewRecorder()
		releaseMux.ServeHTTP(rec, loopbackReq(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %s %s when EnableStudio=false, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// Player-facing DSH endpoints must succeed when EnableStudio=false.
	provRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(provRec, loopbackReq(http.MethodGet, "/api/dsh/providers", nil))
	provBody := provRec.Body.String()
	if provRec.Code != http.StatusOK || !strings.Contains(provBody, `"deepseek"`) {
		t.Fatalf("expected 200 providers in release mode, got %d %s", provRec.Code, provBody)
	}
	for _, forbidden := range []string{`"models":null`, `"settingsPath":null`, `"providers":null`, `"modelGroups":null`} {
		if strings.Contains(provBody, forbidden) {
			t.Fatalf("providers HTTP response must not contain %s: %s", forbidden, provBody)
		}
	}

	sendRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(sendRec, loopbackReq(http.MethodPost, "/api/chat/send", strings.NewReader(`{"text":"你好"}`)))
	if sendRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 on /api/chat/send, got %d %s", sendRec.Code, sendRec.Body.String())
	}

	// Trigger one cancel event with spoken truncation progress BEFORE opening WS so replay buffer has seq=1 ready.
	cancelRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(cancelRec, loopbackReq(http.MethodPost, "/api/chat/cancel", strings.NewReader(`{"fullText":"今天天气真好，我们去郊游吧。","spokenText":"今天天气真好","spokenChars":6,"totalChars":14,"playedMs":900}`)))
	if cancelRec.Code != http.StatusOK || !strings.Contains(cancelRec.Body.String(), `"truncated":true`) {
		t.Fatalf("expected 200 truncated=true on /api/chat/cancel, got %d %s", cancelRec.Code, cancelRec.Body.String())
	}

	// Next /api/chat/send with emotion & events must carry both <<VOICE_INTERRUPT_SYNC>> and affect cues into DSH.
	affectSendRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(affectSendRec, loopbackReq(http.MethodPost, "/api/chat/send", strings.NewReader(`{"text":"太棒了","emotion":"HAPPY","events":["Laughter"]}`)))
	if affectSendRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 on affect /api/chat/send, got %d %s", affectSendRec.Code, affectSendRec.Body.String())
	}
	client.mu.Lock()
	gotPrompt := client.lastPrompt
	client.mu.Unlock()
	if !strings.Contains(gotPrompt, "今天天气真好 [被打断]") || !strings.Contains(gotPrompt, "[用户开心地笑着说]：太棒了") {
		t.Fatalf("expected interrupt sync + affect cue forwarded to DSH, got %q", gotPrompt)
	}

	// 2. Verify real WebSocket /ws/chat handshake + ordered cursor replay (P0-2 regression guard).
	ts := httptest.NewServer(releaseMux)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/chat"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Cross-origin WS upgrade must be rejected.
	badHeaders := http.Header{"Origin": []string{"https://evil.example"}}
	if badConn, resp, dialErr := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: badHeaders}); dialErr == nil {
		_ = badConn.Close(websocket.StatusNormalClosure, "")
		t.Fatalf("expected cross-origin /ws/chat rejected, got HTTP %v", resp)
	}

	// Loopback WS upgrade succeeds (verifies statusTrackingWriter.Unwrap() supports Hijacker).
	wsConn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{ts.URL}},
	})
	if err != nil {
		t.Fatalf("loopback /ws/chat dial failed: %v", err)
	}
	defer wsConn.Close(websocket.StatusNormalClosure, "done")

	// Read initial status frame.
	_, rawInit, err := wsConn.Read(ctx)
	if err != nil {
		t.Fatalf("read initial ws frame: %v", err)
	}
	if got := wsConnectCalls.Load(); got != 1 {
		t.Fatalf("expected OnChatWSConnect invoked once after /ws/chat accept, got %d", got)
	}
	var initFrame protocol.ChatWSServerFrame
	if err := json.Unmarshal(rawInit, &initFrame); err != nil || initFrame.Type != "status" {
		t.Fatalf("expected initial status frame, got %q err=%v", string(rawInit), err)
	}

	// Send session_init(lastEventSeq=0, skipReplay=false) + heartbeat.
	// Verify session_ready does NOT jump LastEventSeq past replayed frames (seq=1 must arrive after session_ready).
	initCmd, _ := json.Marshal(protocol.ChatWSClientFrame{Type: "session_init", LastEventSeq: 0, SkipReplay: false})
	if err := wsConn.Write(ctx, websocket.MessageText, initCmd); err != nil {
		t.Fatalf("write session_init: %v", err)
	}
	hbCmd, _ := json.Marshal(protocol.ChatWSClientFrame{Type: "heartbeat"})
	if err := wsConn.Write(ctx, websocket.MessageText, hbCmd); err != nil {
		t.Fatalf("write heartbeat: %v", err)
	}

	seenReady, seenTruncMsg, seenReplay, seenAck := false, false, false, false
	for !seenReady || !seenTruncMsg || !seenReplay || !seenAck {
		_, raw, rErr := wsConn.Read(ctx)
		if rErr != nil {
			t.Fatalf("read ws frame: %v", rErr)
		}
		var f protocol.ChatWSServerFrame
		if json.Unmarshal(raw, &f) != nil {
			continue
		}
		switch f.Type {
		case "session_ready":
			if f.LastEventSeq != 0 {
				t.Fatalf("session_ready must preserve requested watermark (0) when replay frames follow, got %d", f.LastEventSeq)
			}
			seenReady = true
		case "message":
			if !seenReady || f.Seq != 1 || f.Message == nil || !f.Message.Interrupted || f.Message.Content != "今天天气真好 [被打断]" {
				t.Fatalf("expected replayed interrupted message frame seq=1 AFTER session_ready, got seenReady=%v frame=%+v", seenReady, f)
			}
			seenTruncMsg = true
		case "cancelled":
			if !seenReady || f.Seq != 2 {
				t.Fatalf("expected replayed cancelled frame seq=2 AFTER interrupted message, got seenReady=%v frame=%+v", seenReady, f)
			}
			seenReplay = true
		case "heartbeat_ack":
			seenAck = true
		}
	}

	// 3. Verify EnableStudio=true exposes the DSH console web-session: loopback URL in the body, DSH's login
	// cookie only as an HttpOnly Set-Cookie (never in the JSON body).
	studioMux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: true,
		Chat:         chatSvc,
	})
	webReq := loopbackReq(http.MethodGet, "/api/studio/dsh/web-session", nil)
	webReq.AddCookie(&http.Cookie{Name: "dsh-auth-old-port-1", Value: "stale1"})
	webReq.AddCookie(&http.Cookie{Name: "dsh-auth-old-port-2", Value: "stale2"})
	webReq.AddCookie(&http.Cookie{Name: "unrelated", Value: "keep"})
	webRec := httptest.NewRecorder()
	studioMux.ServeHTTP(webRec, webReq)
	if webRec.Code != http.StatusOK || !strings.Contains(webRec.Body.String(), `"url":"http://127.0.0.1:50123"`) {
		t.Fatalf("expected 200 web-session with DSH url, got %d %s", webRec.Code, webRec.Body.String())
	}
	if strings.Contains(webRec.Body.String(), "v1.browser-cookie-secret") {
		t.Fatalf("login cookie value must never appear in the JSON body: %s", webRec.Body.String())
	}
	byName := map[string]*http.Cookie{}
	for _, ck := range webRec.Result().Cookies() {
		byName[ck.Name] = ck
	}
	liveCk := byName["dsh-auth-test"]
	if liveCk == nil || liveCk.Value != "v1.browser-cookie-secret" || !liveCk.HttpOnly ||
		liveCk.Path != "/" || liveCk.SameSite != http.SameSiteStrictMode || liveCk.MaxAge != 0 || !liveCk.Expires.IsZero() {
		t.Fatalf("expected HttpOnly Strict session-scoped DSH login cookie, got %+v", liveCk)
	}
	for _, staleName := range []string{"dsh-auth-old-port-1", "dsh-auth-old-port-2"} {
		cleared := byName[staleName]
		if cleared == nil || cleared.Value != "" || cleared.MaxAge != -1 || !cleared.HttpOnly || cleared.SameSite != http.SameSiteStrictMode {
			t.Fatalf("expected stale cookie %s to be cleared, got %+v", staleName, cleared)
		}
	}
	if _, touched := byName["unrelated"]; touched {
		t.Fatalf("must not touch non-dsh cookies, got %+v", byName["unrelated"])
	}

	// Loopback host alias mismatch (localhost vs DSH's 127.0.0.1) must fail loudly with 400 and set no cookie.
	localhostReq := loopbackReq(http.MethodGet, "/api/studio/dsh/web-session", nil)
	localhostReq.Host = "localhost:18080"
	localhostRec := httptest.NewRecorder()
	studioMux.ServeHTTP(localhostRec, localhostReq)
	if localhostRec.Code != http.StatusBadRequest || !strings.Contains(localhostRec.Body.String(), "DSH_HOST_MISMATCH") || len(localhostRec.Result().Cookies()) != 0 {
		t.Fatalf("localhost host mismatch must return 400 DSH_HOST_MISMATCH without cookies, got %d %s cookies=%+v",
			localhostRec.Code, localhostRec.Body.String(), localhostRec.Result().Cookies())
	}

	client.mu.Lock()
	client.webSessionErr = dsh.ErrNotConnected
	client.mu.Unlock()
	closedRec := httptest.NewRecorder()
	studioMux.ServeHTTP(closedRec, loopbackReq(http.MethodGet, "/api/studio/dsh/web-session", nil))
	if closedRec.Code != http.StatusServiceUnavailable || !strings.Contains(closedRec.Body.String(), `"code":"DSH_NOT_READY"`) || len(closedRec.Result().Cookies()) != 0 {
		t.Fatalf("closed DSH client must answer 503 DSH_NOT_READY without any cookie, got %d %s", closedRec.Code, closedRec.Body.String())
	}
	client.mu.Lock()
	client.webSessionErr = nil
	client.mu.Unlock()
	notReadyChatSvc := engine.NewChatService(engine.SupervisorAdapter{}, st, logger)
	t.Cleanup(notReadyChatSvc.Shutdown)
	notReadyStudioMux := NewMux(RouterConfig{Logger: logger, EnableStudio: true, Chat: notReadyChatSvc})
	notReadyRec := httptest.NewRecorder()
	notReadyStudioMux.ServeHTTP(notReadyRec, loopbackReq(http.MethodGet, "/api/studio/dsh/web-session", nil))
	if notReadyRec.Code != http.StatusServiceUnavailable || !strings.Contains(notReadyRec.Body.String(), `"code":"DSH_NOT_INSTALLED"`) || len(notReadyRec.Result().Cookies()) != 0 {
		t.Fatalf("nil supervisor must answer 503 DSH_NOT_INSTALLED without any cookie, got %d %s", notReadyRec.Code, notReadyRec.Body.String())
	}
	badDiscoverRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(badDiscoverRec, loopbackReq(http.MethodPost, "/api/dsh/models/discover", strings.NewReader(`{"settingsNs":"soul-md"}`)))
	if badDiscoverRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-llm settingsNs in discoverModels, got %d %s", badDiscoverRec.Code, badDiscoverRec.Body.String())
	}

	// Empty discover result must serialize as {"models":[]} rather than {"models":null}.
	emptyDiscoverRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(emptyDiscoverRec, loopbackReq(http.MethodPost, "/api/dsh/models/discover", strings.NewReader(`{"provider":"empty-provider"}`)))
	if emptyDiscoverRec.Code != http.StatusOK || !strings.Contains(emptyDiscoverRec.Body.String(), `"models":[]`) {
		t.Fatalf("expected 200 with empty models array, got %d %s", emptyDiscoverRec.Code, emptyDiscoverRec.Body.String())
	}

	// Stopped/nil SupervisorAdapter must serialize plugins and providers as [] rather than null.
	nilChatSvc := engine.NewChatService(engine.SupervisorAdapter{}, st, logger)
	t.Cleanup(nilChatSvc.Shutdown)
	nilMux := NewMux(RouterConfig{Logger: logger, EnableStudio: false, Chat: nilChatSvc})
	nilStatusRec := httptest.NewRecorder()
	nilMux.ServeHTTP(nilStatusRec, loopbackReq(http.MethodGet, "/api/dsh/status", nil))
	if nilStatusRec.Code != http.StatusOK || !strings.Contains(nilStatusRec.Body.String(), `"plugins":[]`) {
		t.Fatalf("expected 200 with empty plugins array on nil supervisor, got %d %s", nilStatusRec.Code, nilStatusRec.Body.String())
	}
	nilProvRec := httptest.NewRecorder()
	nilMux.ServeHTTP(nilProvRec, loopbackReq(http.MethodGet, "/api/dsh/providers", nil))
	if nilProvRec.Code != http.StatusOK || !strings.Contains(nilProvRec.Body.String(), `"providers":[]`) || !strings.Contains(nilProvRec.Body.String(), `"modelGroups":[]`) {
		t.Fatalf("expected 200 with empty providers/modelGroups arrays when not ready, got %d %s", nilProvRec.Code, nilProvRec.Body.String())
	}

	// Benchmarks endpoint returns {"items":[]} when empty and local activate rejects empty modelId with 400.
	benchRec := httptest.NewRecorder()
	nilMux.ServeHTTP(benchRec, loopbackReq(http.MethodGet, "/api/dsh/benchmarks", nil))
	if benchRec.Code != http.StatusOK || !strings.Contains(benchRec.Body.String(), `"items":[]`) {
		t.Fatalf("expected 200 empty benchmarks array, got %d %s", benchRec.Code, benchRec.Body.String())
	}
	badLocalRec := httptest.NewRecorder()
	nilMux.ServeHTTP(badLocalRec, loopbackReq(http.MethodPost, "/api/dsh/local/activate", strings.NewReader(`{"modelId":""}`)))
	if badLocalRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty local modelId, got %d %s", badLocalRec.Code, badLocalRec.Body.String())
	}
	badLocalCtxRec := httptest.NewRecorder()
	nilMux.ServeHTTP(badLocalCtxRec, loopbackReq(http.MethodPost, "/api/dsh/local/activate", strings.NewReader(`{"modelId":"qwen3.5-4b-q4km","contextWindow":1024}`)))
	if badLocalCtxRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for out-of-range local contextWindow, got %d %s", badLocalCtxRec.Code, badLocalCtxRec.Body.String())
	}
	badCloudCtxRec := httptest.NewRecorder()
	nilMux.ServeHTTP(badCloudCtxRec, loopbackReq(http.MethodPut, "/api/dsh/providers/openai", strings.NewReader(`{"models":[{"id":"gpt-4o","contextWindow":4096,"maxTokens":8192}]}`)))
	if badCloudCtxRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid cloud contextWindow/maxTokens, got %d %s", badCloudCtxRec.Code, badCloudCtxRec.Body.String())
	}
	cancelLocalRec := httptest.NewRecorder()
	nilMux.ServeHTTP(cancelLocalRec, loopbackReq(http.MethodPost, "/api/dsh/local/cancel", nil))
	if cancelLocalRec.Code != http.StatusOK || !strings.Contains(cancelLocalRec.Body.String(), `"cancelled":false`) {
		t.Fatalf("expected 200 cancelled=false when idle, got %d %s", cancelLocalRec.Code, cancelLocalRec.Body.String())
	}
	testBrainRec := httptest.NewRecorder()
	nilMux.ServeHTTP(testBrainRec, loopbackReq(http.MethodPost, "/api/dsh/test", strings.NewReader(`{"mode":"api","provider":"","model":""}`)))
	if testBrainRec.Code != http.StatusOK || !strings.Contains(testBrainRec.Body.String(), `"rating":"error"`) {
		t.Fatalf("expected 200 with rating=error when brain test target missing, got %d %s", testBrainRec.Code, testBrainRec.Body.String())
	}
}

func TestDSHWebSessionDistinguishesStartingNotInstalledAndError(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	host := &stubTransportHost{}
	chatSvc := engine.NewChatService(host, st, logger)
	t.Cleanup(chatSvc.Shutdown)
	mux := NewMux(RouterConfig{Logger: logger, EnableStudio: true, Chat: chatSvc})

	check := func(name string, client *stubTransportDSHClient, status protocol.DSHStatusResponse, wantCode, wantSubstr, forbidSubstr string) {
		t.Helper()
		host.mu.Lock()
		host.client = client
		cp := status
		host.status = &cp
		host.mu.Unlock()

		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, loopbackReq(http.MethodGet, "/api/studio/dsh/web-session", nil))
		if rec.Code != http.StatusServiceUnavailable || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("%s: expected 503 with zero cookies, got %d body=%s cookies=%v", name, rec.Code, rec.Body.String(), rec.Result().Cookies())
		}
		var payload struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("%s: decode error json: %v (%s)", name, err, rec.Body.String())
		}
		if payload.Error.Code != wantCode {
			t.Fatalf("%s: code = %q, want %q (body=%s)", name, payload.Error.Code, wantCode, rec.Body.String())
		}
		if wantSubstr != "" && !strings.Contains(payload.Error.Message, wantSubstr) {
			t.Fatalf("%s: message %q missing %q", name, payload.Error.Message, wantSubstr)
		}
		if forbidSubstr != "" && strings.Contains(payload.Error.Message, forbidSubstr) {
			t.Fatalf("%s: message %q must not contain misleading %q", name, payload.Error.Message, forbidSubstr)
		}
	}

	// 1. Installed & cold-starting -> DSH_STARTING (never tells user to install/bootstrap!).
	check("starting", nil, protocol.DSHStatusResponse{State: "starting", ProfileReady: true}, "DSH_STARTING", "正在启动", "补齐")

	// 2. Profile missing -> DSH_NOT_INSTALLED with dual-frontend neutral copy (must not hardcode Studio-only nav labels).
	check("profile-missing", nil, protocol.DSHStatusResponse{State: "stopped", ProfileReady: false}, "DSH_NOT_INSTALLED", "尚未安装", "运行状态")

	// 3. Profile present on disk but runtime binary missing -> DSH_NOT_INSTALLED preserving concrete message.
	check("runtime-binary-missing", nil, protocol.DSHStatusResponse{
		State:          "error",
		ProfileReady:   true,
		RuntimeMissing: true,
		Error:          "未检测到便携 Node.js，请先执行环境一键补齐",
	}, "DSH_NOT_INSTALLED", "未检测到便携 Node.js", "")

	// 4. Everything installed, DSH crashed -> DSH_NOT_READY with real startup error (NOT DSH_NOT_INSTALLED).
	check("startup-crashed", nil, protocol.DSHStatusResponse{
		State:          "error",
		ProfileReady:   true,
		RuntimeMissing: false,
		Error:          "DSH 进程异常退出",
	}, "DSH_NOT_READY", "DSH 进程异常退出", "")

	// 5. Transient ErrNotConnected while supervisor already transitioned to starting -> DSH_STARTING.
	check("disconnect-while-restarting", &stubTransportDSHClient{webSessionErr: dsh.ErrNotConnected}, protocol.DSHStatusResponse{
		State:        "starting",
		ProfileReady: true,
	}, "DSH_STARTING", "正在启动", "补齐")

	// 6. Mid-flight transport EOF while host drops client and transitions to starting -> DSH_STARTING (never leaks 502).
	check("eof-while-restarting", &stubTransportDSHClient{
		webSessionErr: errors.New("unexpected EOF"),
		onWebSession: func() {
			host.mu.Lock()
			host.client = nil
			host.mu.Unlock()
		},
	}, protocol.DSHStatusResponse{
		State:        "starting",
		ProfileReady: true,
	}, "DSH_STARTING", "正在启动", "补齐")

	// 7. Real end-to-end chain: dsh.NewSupervisor -> engine.SupervisorAdapter -> engine.ChatService -> transport.NewMux.
	rtRoot := t.TempDir()
	rtDir := filepath.Join(rtRoot, ".runtime")
	dshHome := filepath.Join(rtRoot, ".dsh-home")
	sup := dsh.NewSupervisor(dsh.SupervisorConfig{
		RuntimeDir: rtDir,
		DSHHome:    dshHome,
		WorkDir:    filepath.Join(dshHome, "workspace"),
	}, logger)
	t.Cleanup(sup.Shutdown)

	realChatSvc := engine.NewChatService(engine.SupervisorAdapter{Supervisor: sup}, st, logger)
	t.Cleanup(realChatSvc.Shutdown)
	realMux := NewMux(RouterConfig{Logger: logger, EnableStudio: true, Chat: realChatSvc})

	assertRealWebSession := func(name, wantCode, wantSubstr string) {
		t.Helper()
		rec := httptest.NewRecorder()
		realMux.ServeHTTP(rec, loopbackReq(http.MethodGet, "/api/studio/dsh/web-session", nil))
		if rec.Code != http.StatusServiceUnavailable || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("%s: expected 503 with zero cookies, got %d body=%s", name, rec.Code, rec.Body.String())
		}
		var payload struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("%s: decode json: %v (%s)", name, err, rec.Body.String())
		}
		if payload.Error.Code != wantCode {
			t.Fatalf("%s: code = %q, want %q (body=%s)", name, payload.Error.Code, wantCode, rec.Body.String())
		}
		if wantSubstr != "" && !strings.Contains(payload.Error.Message, wantSubstr) {
			t.Fatalf("%s: message %q missing %q", name, payload.Error.Message, wantSubstr)
		}
	}

	// 7a. Completely empty runtime dir -> DSH_NOT_INSTALLED.
	if stMissing := sup.Status(context.Background(), ""); !stMissing.RuntimeMissing || stMissing.ProfileReady {
		t.Fatalf("empty runtime dir must report RuntimeMissing=true ProfileReady=false, got %+v", stMissing)
	}
	assertRealWebSession("real-empty-dir", "DSH_NOT_INSTALLED", "尚未安装")

	// Populate companion profile + 5 pinned plugins.
	profileDir := filepath.Join(dshHome, "profiles", protocol.DSHCompanionProfileName)
	for _, rel := range []string{
		filepath.Join(profileDir, "package.json"),
		filepath.Join(profileDir, "cordis.patch.yml"),
	} {
		if err := os.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(rel, []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, spec := range protocol.DefaultDSHPlugins() {
		p := filepath.Join(profileDir, "node_modules", filepath.FromSlash(spec.Package), "package.json")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(`{"name":"ok"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 7b. Profile + DSH entry present, but Node missing -> DSH_NOT_INSTALLED.
	dshEntryPath := filepath.Join(rtDir, "dsh", "node_modules", "@deepseek-ai", "dsh", "lib", "bin.js")
	if err := os.MkdirAll(filepath.Dir(dshEntryPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dshEntryPath, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	assertRealWebSession("real-missing-node", "DSH_NOT_INSTALLED", "")

	// 7c. Build a tiny real executable acting as an outdated portable node (prints v18.0.0)
	// so Supervisor.StartAsync probes a real binary without mutating private fields.
	nodeBinPath := filepath.Join(rtDir, "node", "bin", "node")
	if runtime.GOOS == "windows" {
		nodeBinPath = filepath.Join(rtDir, "node", "node.exe")
	}
	if err := os.MkdirAll(filepath.Dir(nodeBinPath), 0o755); err != nil {
		t.Fatal(err)
	}
	helperSrc := filepath.Join(t.TempDir(), "oldnode.go")
	if err := os.WriteFile(helperSrc, []byte("package main\nimport \"fmt\"\nfunc main(){ fmt.Println(\"v18.0.0\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	buildCmd := exec.Command("go", "build", "-o", nodeBinPath, helperSrc)
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake old node binary: %v (%s)", err, string(out))
	}

	// Missing DSH entry with Node present -> DSH_NOT_INSTALLED.
	if err := os.Remove(dshEntryPath); err != nil {
		t.Fatal(err)
	}
	assertRealWebSession("real-missing-dsh-entry", "DSH_NOT_INSTALLED", "")
	if err := os.WriteFile(dshEntryPath, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 7d. Everything on disk before start -> RuntimeMissing=false, ProfileReady=true.
	if stReady := sup.Status(context.Background(), ""); stReady.RuntimeMissing || !stReady.ProfileReady {
		t.Fatalf("populated runtime + profile must report RuntimeMissing=false ProfileReady=true, got %+v", stReady)
	}

	// 7e. StartAsync probes old node -> error + RuntimeMissing=true -> 503 DSH_NOT_INSTALLED.
	if err := sup.StartAsync(); err != nil {
		t.Fatalf("StartAsync failed: %v", err)
	}
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer waitCancel()
	if err := sup.WaitReady(waitCtx); err == nil {
		t.Fatalf("expected WaitReady to fail on outdated node v18.0.0")
	}
	stOldNode := sup.Status(context.Background(), "")
	if stOldNode.State != "error" || stOldNode.NodeVersion != "v18.0.0" || !stOldNode.RuntimeMissing {
		t.Fatalf("outdated node must report state=error nodeVersion=v18.0.0 RuntimeMissing=true, got %+v", stOldNode)
	}
	assertRealWebSession("real-old-node", "DSH_NOT_INSTALLED", "v18.0.0")

	// 7f. StopProcess clears stale nodeVersion so upgrading node resets RuntimeMissing to false;
	// Studio WebSession then lazily triggers StartAsync instead of reporting DSH_NOT_INSTALLED -> DSH_STARTING.
	sup.StopProcess()
	stAfterStop := sup.Status(context.Background(), "")
	if stAfterStop.State != "stopped" || stAfterStop.NodeVersion != "" || stAfterStop.RuntimeMissing {
		t.Fatalf("StopProcess must clear stale nodeVersion and reset RuntimeMissing=false, got %+v", stAfterStop)
	}
	assertRealWebSession("real-after-stop-cleared", "DSH_STARTING", "正在启动")
}

type stubRouteVoiceInspector struct {
	snap voice.WarmupSnapshotView
}

func (s *stubRouteVoiceInspector) Warmup(_ context.Context, _ voice.WarmupPayload) (voice.WarmupOutcome, error) {
	return voice.WarmupOutcome{OK: true}, nil
}

func (s *stubRouteVoiceInspector) WarmupSnapshot() voice.WarmupSnapshotView {
	return s.snap
}

func TestCompanionFeaturesAndVoiceStatusRoutes(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	chatSvc := engine.NewChatService(&stubTransportHost{client: &stubTransportDSHClient{}}, st, logger)
	t.Cleanup(chatSvc.Shutdown)

	sensorySvc := sensory.NewService(st, nil, nil, logger)
	sensorySvc.SetVoiceWarmer(&stubRouteVoiceInspector{
		snap: voice.WarmupSnapshotView{
			State:     "ready",
			Warmed:    map[string]bool{"tts": true, "clonePrompt": true},
			TTSDevice: "rocm-graph (RX 9070 XT)",
		},
	})

	// 1. Both Chat and Sensory mounted (production wiring) without duplicate route panic.
	fullMux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: false,
		Chat:         chatSvc,
		Sensory:      sensorySvc,
	})

	// Default GET /api/companion/features returns all false.
	getInit := httptest.NewRecorder()
	fullMux.ServeHTTP(getInit, loopbackReq(http.MethodGet, "/api/companion/features", nil))
	if getInit.Code != http.StatusOK {
		t.Fatalf("GET /api/companion/features status=%d body=%s", getInit.Code, getInit.Body.String())
	}
	var gotInit protocol.CompanionFeatures
	if err := json.Unmarshal(getInit.Body.Bytes(), &gotInit); err != nil {
		t.Fatalf("decode features: %v", err)
	}
	if gotInit.AIChatEnabled || gotInit.VoiceSpeakEnabled || gotInit.VoiceCallEnabled {
		t.Fatalf("expected all-false default features, got %+v", gotInit)
	}

	// Malformed JSON and unknown fields must return 400 INVALID_JSON.
	for _, badBody := range []string{`{invalid`, `{"unknownFlag":true}`} {
		badRec := httptest.NewRecorder()
		fullMux.ServeHTTP(badRec, loopbackReq(http.MethodPut, "/api/companion/features", strings.NewReader(badBody)))
		if badRec.Code != http.StatusBadRequest || !strings.Contains(badRec.Body.String(), `"INVALID_JSON"`) {
			t.Fatalf("expected 400 INVALID_JSON for body %q, got %d %s", badBody, badRec.Code, badRec.Body.String())
		}
	}

	// Partial PUT updates only specified field and persists across requests.
	put1 := httptest.NewRecorder()
	fullMux.ServeHTTP(put1, loopbackReq(http.MethodPut, "/api/companion/features", strings.NewReader(`{"voiceSpeakEnabled":true}`)))
	if put1.Code != http.StatusOK {
		t.Fatalf("PUT #1 status=%d body=%s", put1.Code, put1.Body.String())
	}
	var f1 protocol.CompanionFeatures
	if err := json.Unmarshal(put1.Body.Bytes(), &f1); err != nil || f1.AIChatEnabled || !f1.VoiceSpeakEnabled || f1.VoiceCallEnabled {
		t.Fatalf("unexpected features after PUT #1: %+v err=%v", f1, err)
	}

	put2 := httptest.NewRecorder()
	fullMux.ServeHTTP(put2, loopbackReq(http.MethodPut, "/api/companion/features", strings.NewReader(`{"aiChatEnabled":true}`)))
	if put2.Code != http.StatusOK {
		t.Fatalf("PUT #2 status=%d body=%s", put2.Code, put2.Body.String())
	}
	var f2 protocol.CompanionFeatures
	if err := json.Unmarshal(put2.Body.Bytes(), &f2); err != nil || !f2.AIChatEnabled || !f2.VoiceSpeakEnabled || f2.VoiceCallEnabled {
		t.Fatalf("expected voiceSpeakEnabled preserved across PUT #2, got %+v err=%v", f2, err)
	}

	// Explicit false resets voiceSpeakEnabled while preserving aiChatEnabled=true.
	put3 := httptest.NewRecorder()
	fullMux.ServeHTTP(put3, loopbackReq(http.MethodPut, "/api/companion/features", strings.NewReader(`{"voiceSpeakEnabled":false}`)))
	if put3.Code != http.StatusOK {
		t.Fatalf("PUT #3 status=%d body=%s", put3.Code, put3.Body.String())
	}
	getAfter := httptest.NewRecorder()
	fullMux.ServeHTTP(getAfter, loopbackReq(http.MethodGet, "/api/companion/features", nil))
	var fAfter protocol.CompanionFeatures
	if err := json.Unmarshal(getAfter.Body.Bytes(), &fAfter); err != nil || !fAfter.AIChatEnabled || fAfter.VoiceSpeakEnabled || fAfter.VoiceCallEnabled {
		t.Fatalf("expected persisted {true,false,false} on GET, got %+v err=%v", fAfter, err)
	}

	// AND semantics via HTTP: "AI 对话" and "语音通话" are independent switches and never mutate
	// each other; combined readiness is resolved by the frontend capability state machine.
	putAIOff := httptest.NewRecorder()
	fullMux.ServeHTTP(putAIOff, loopbackReq(http.MethodPut, "/api/companion/features", strings.NewReader(`{"aiChatEnabled":false}`)))
	var fAIOff protocol.CompanionFeatures
	if putAIOff.Code != http.StatusOK || json.Unmarshal(putAIOff.Body.Bytes(), &fAIOff) != nil || fAIOff.AIChatEnabled || fAIOff.VoiceCallEnabled {
		t.Fatalf("expected PUT aiChatEnabled=false to keep voiceCallEnabled=false, got %d %s", putAIOff.Code, putAIOff.Body.String())
	}
	putCallOnly := httptest.NewRecorder()
	fullMux.ServeHTTP(putCallOnly, loopbackReq(http.MethodPut, "/api/companion/features", strings.NewReader(`{"voiceCallEnabled":true}`)))
	var fCallOnly protocol.CompanionFeatures
	if putCallOnly.Code != http.StatusOK || json.Unmarshal(putCallOnly.Body.Bytes(), &fCallOnly) != nil || fCallOnly.AIChatEnabled || !fCallOnly.VoiceCallEnabled {
		t.Fatalf("expected PUT voiceCallEnabled=true to leave aiChatEnabled=false, got %d %s", putCallOnly.Code, putCallOnly.Body.String())
	}
	putAIOn := httptest.NewRecorder()
	fullMux.ServeHTTP(putAIOn, loopbackReq(http.MethodPut, "/api/companion/features", strings.NewReader(`{"aiChatEnabled":true}`)))
	var fAIOn protocol.CompanionFeatures
	if putAIOn.Code != http.StatusOK || json.Unmarshal(putAIOn.Body.Bytes(), &fAIOn) != nil || !fAIOn.AIChatEnabled || !fAIOn.VoiceCallEnabled {
		t.Fatalf("expected PUT aiChatEnabled=true to preserve voiceCallEnabled=true, got %d %s", putAIOn.Code, putAIOn.Body.String())
	}
	putAIOffAgain := httptest.NewRecorder()
	fullMux.ServeHTTP(putAIOffAgain, loopbackReq(http.MethodPut, "/api/companion/features", strings.NewReader(`{"aiChatEnabled":false}`)))
	var fAIOffAgain protocol.CompanionFeatures
	if putAIOffAgain.Code != http.StatusOK || json.Unmarshal(putAIOffAgain.Body.Bytes(), &fAIOffAgain) != nil || fAIOffAgain.AIChatEnabled || !fAIOffAgain.VoiceCallEnabled {
		t.Fatalf("expected PUT aiChatEnabled=false to leave voiceCallEnabled=true, got %d %s", putAIOffAgain.Code, putAIOffAgain.Body.String())
	}

	// GET /api/voice/status returns live aggregated status from sensory.Service.
	voiceRec := httptest.NewRecorder()
	fullMux.ServeHTTP(voiceRec, loopbackReq(http.MethodGet, "/api/voice/status", nil))
	if voiceRec.Code != http.StatusOK {
		t.Fatalf("GET /api/voice/status status=%d body=%s", voiceRec.Code, voiceRec.Body.String())
	}
	var vs protocol.VoiceRuntimeStatusResponse
	if err := json.Unmarshal(voiceRec.Body.Bytes(), &vs); err != nil {
		t.Fatalf("decode voice status: %v", err)
	}
	if vs.State != "ready" || !vs.Warmed["tts"] || !vs.Warmed["clonePrompt"] || vs.TTSDevice != "rocm-graph (RX 9070 XT)" {
		t.Fatalf("unexpected voice status payload: %+v", vs)
	}

	// 2. Chat-only mux (Sensory=nil) serves GET /api/voice/status cleanly as stopped.
	chatOnlyMux := NewMux(RouterConfig{Logger: logger, Chat: chatSvc})
	chatOnlyVoice := httptest.NewRecorder()
	chatOnlyMux.ServeHTTP(chatOnlyVoice, loopbackReq(http.MethodGet, "/api/voice/status", nil))
	if chatOnlyVoice.Code != http.StatusOK || !strings.Contains(chatOnlyVoice.Body.String(), `"state":"stopped"`) {
		t.Fatalf("expected 200 stopped when Sensory=nil, got %d %s", chatOnlyVoice.Code, chatOnlyVoice.Body.String())
	}

	// 3. Sensory-only mux (Chat=nil) serves GET /api/voice/status cleanly without panic.
	sensoryOnlyMux := NewMux(RouterConfig{Logger: logger, Sensory: sensorySvc})
	sensoryOnlyVoice := httptest.NewRecorder()
	sensoryOnlyMux.ServeHTTP(sensoryOnlyVoice, loopbackReq(http.MethodGet, "/api/voice/status", nil))
	if sensoryOnlyVoice.Code != http.StatusOK || !strings.Contains(sensoryOnlyVoice.Body.String(), `"state":"ready"`) {
		t.Fatalf("expected 200 ready when Chat=nil, got %d %s", sensoryOnlyVoice.Code, sensoryOnlyVoice.Body.String())
	}

	// 4. PUT /api/companion/features returns 409 FEATURE_RESOURCE_BUSY while voice sidecar is releasing.
	chatSvc.SetVoiceStatusProvider(func() protocol.VoiceRuntimeStatusResponse {
		return protocol.VoiceRuntimeStatusResponse{State: "stopping"}
	})
	busyRec := httptest.NewRecorder()
	fullMux.ServeHTTP(busyRec, loopbackReq(http.MethodPut, "/api/companion/features", strings.NewReader(`{"voiceSpeakEnabled":true}`)))
	if busyRec.Code != http.StatusConflict || !strings.Contains(busyRec.Body.String(), `"FEATURE_RESOURCE_BUSY"`) {
		t.Fatalf("expected 409 FEATURE_RESOURCE_BUSY while stopping, got %d %s", busyRec.Code, busyRec.Body.String())
	}
}
