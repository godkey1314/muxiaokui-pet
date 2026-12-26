package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/dsh"
	"muxiaokui-companion/internal/provider/localllm"
	"muxiaokui-companion/internal/store"
)

type testDSHHost struct {
	client *dsh.Client
	dir    string
}

func (h *testDSHHost) Client() DSHClient {
	if h.client == nil {
		return nil
	}
	return h.client
}

func (h *testDSHHost) WorkDir() string { return h.dir }

func (h *testDSHHost) Status(_ context.Context, activeSessionID string) protocol.DSHStatusResponse {
	return protocol.DSHStatusResponse{
		State:           "ready",
		Profile:         protocol.DSHCompanionProfileName,
		ProfileReady:    true,
		ActiveSessionID: activeSessionID,
		Plugins:         []protocol.DSHPluginStatusView{},
	}
}

func (h *testDSHHost) Restart(_ context.Context) error { return nil }

func TestChatServiceBatchingReplayProactiveAndSessionPersistence(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var (
		mu             sync.Mutex
		sessions       = []dsh.SessionSummary{}
		nextSessionSeq = 0
		followCh       = make(chan json.RawMessage, 32)
		followOpened   = make(chan string, 4)
		canceledSID    = make(chan string, 4)
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/connect":
			http.SetCookie(w, &http.Cookie{Name: "dsh-auth-e", Value: "tok", Path: "/"})
			w.WriteHeader(http.StatusFound)
			return
		case r.URL.Path == "/api/remote.mux":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "bye")

			var streamMu sync.Mutex
			activeStreamID := ""
			go func() {
				for {
					select {
					case <-r.Context().Done():
						return
					case rawVal := <-followCh:
						streamMu.Lock()
						sid := activeStreamID
						streamMu.Unlock()
						if sid == "" {
							continue
						}
						msg, _ := json.Marshal(map[string]any{
							"type":     "item",
							"streamId": sid,
							"value":    json.RawMessage(rawVal),
						})
						_ = conn.Write(r.Context(), websocket.MessageText, msg)
					}
				}
			}()

			for {
				_, data, err := conn.Read(r.Context())
				if err != nil {
					return
				}
				var cmd struct {
					Type     string `json:"type"`
					StreamID string `json:"streamId"`
					Endpoint string `json:"endpoint"`
				}
				if json.Unmarshal(data, &cmd) != nil {
					continue
				}
				if cmd.Type == "open" && cmd.Endpoint == "session/follow" {
					streamMu.Lock()
					activeStreamID = cmd.StreamID
					streamMu.Unlock()
					select {
					case followOpened <- cmd.StreamID:
					default:
					}
				}
			}
		case strings.HasPrefix(r.URL.Path, "/api/"):
			var reqEnv struct {
				RPCID   string `json:"rpcId"`
				Method  string `json:"method"`
				Payload struct {
					Args map[string]any `json:"args"`
				} `json:"payload"`
			}
			_ = json.NewDecoder(r.Body).Decode(&reqEnv)
			writeOK := func(val any) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"type":   "server-response",
					"rpcId":  reqEnv.RPCID,
					"result": map[string]any{"ok": true, "value": val},
				})
			}

			switch reqEnv.Method {
			case "models/catalog":
				writeOK(map[string]any{
					"default":           map[string]any{"provider": "deepseek-official", "model": "deepseek-flash"},
					"routableProviders": []string{"deepseek-official", "openai"},
					"groups":            []any{},
				})
			case "llm/listConfigurableProviders":
				writeOK([]any{})
			case "settings/describe":
				writeOK(map[string]any{"writable": true, "hasDocument": true, "namespaces": []any{}})
			case "session/list":
				mu.Lock()
				list := append([]dsh.SessionSummary(nil), sessions...)
				mu.Unlock()
				writeOK(map[string]any{"items": list})
			case "session/create":
				mu.Lock()
				nextSessionSeq++
				sid := fmt.Sprintf("sess-%d", nextSessionSeq)
				sessions = append(sessions, dsh.SessionSummary{SessionID: sid, UpdatedAt: time.Now().UnixMilli()})
				mu.Unlock()
				writeOK(map[string]any{"sessionId": sid})
			case "session/prompt":
				reqObj, _ := reqEnv.Payload.Args["request"].(map[string]any)
				reqID, _ := reqObj["requestId"].(string)
				// Simulate streaming text-delta fragments followed by committed assistant/message.
				go func() {
					uEv, _ := json.Marshal(map[string]any{
						"type": "event",
						"event": map[string]any{
							"type": "user/message",
							"seq":  1,
							"time": time.Now().UnixMilli(),
							"data": map[string]any{
								"id":      "u1",
								"role":    "user",
								"content": []map[string]any{{"type": "text", "text": "你好小葵"}},
								"source":  map[string]any{"kind": "user", "rpcId": reqID},
							},
						},
					})
					followCh <- uEv
					for _, piece := range []string{"你好呀，", "今天剑法练得怎么样？"} {
						cEv, _ := json.Marshal(map[string]any{
							"type": "assistant-stream",
							"frame": map[string]any{
								"type":      "chunk",
								"attemptId": "att-1",
								"chunk":     map[string]any{"type": "text-delta", "text": piece},
							},
						})
						followCh <- cEv
					}
					aEv, _ := json.Marshal(map[string]any{
						"type": "event",
						"event": map[string]any{
							"type": "assistant/message",
							"seq":  2,
							"time": time.Now().UnixMilli(),
							"data": map[string]any{
								"message": map[string]any{
									"id":      "a1",
									"content": []map[string]any{{"type": "text", "text": "你好呀，今天剑法练得怎么样？"}},
								},
							},
						},
					})
					followCh <- aEv
				}()
				writeOK(map[string]any{"accepted": true})
			case "session/cancel":
				reqObj, _ := reqEnv.Payload.Args["request"].(map[string]any)
				sid, _ := reqObj["sessionId"].(string)
				canceledSID <- sid
				writeOK(map[string]any{"accepted": true})
			default:
				writeOK(map[string]any{})
			}
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := dsh.Connect(ctx, srv.URL, "tok", dsh.ClientOptions{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("connect test dsh client: %v", err)
	}
	defer func() { _ = client.Close() }()

	host := &testDSHHost{client: client, dir: root}
	svc := NewChatService(host, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(svc.Shutdown)

	// Verify concurrent EnsureActiveSession calls only create a single session.
	var ensureWG sync.WaitGroup
	resolvedIDs := make([]string, 6)
	for i := range resolvedIDs {
		ensureWG.Add(1)
		go func(idx int) {
			defer ensureWG.Done()
			if sid, eErr := svc.EnsureActiveSession(ctx); eErr == nil {
				resolvedIDs[idx] = sid
			}
		}(i)
	}
	ensureWG.Wait()
	for i, sid := range resolvedIDs {
		if sid != "sess-1" {
			t.Fatalf("concurrent EnsureActiveSession[%d] expected sess-1, got %q", i, sid)
		}
	}

	// Attach live subscriber and wait for mock session/follow stream open before sending prompt
	// (avoids mock server dropping followCh items when prompt races ahead of stream open under load).
	subID, ch, unsub, ok := svc.Subscribe()
	if !ok {
		t.Fatalf("Subscribe returned ok=false")
	}
	defer unsub()
	<-followOpened

	sendRes, err := svc.SendText(ctx, "你好小葵")
	if err != nil || !sendRes.Accepted || sendRes.SessionID != "sess-1" {
		t.Fatalf("SendText failed: res=%+v err=%v", sendRes, err)
	}
	// Verify active session pointer persisted to SQLite.
	savedSID, ok, err := st.GetSetting(ctx, settingKeyActiveDSHSessionID)
	if err != nil || !ok || savedSID != "sess-1" {
		t.Fatalf("expected active_dsh_session_id=sess-1 in SQLite, got %q ok=%v err=%v", savedSID, ok, err)
	}

	// Bind subscriber with cursor=0 (allowZero replay semantics) so even fast events are received in order.
	replay, _ := svc.BindSubscriberSession(subID, sendRes.SessionID, 0, false)

	collected := append([]protocol.ChatWSServerFrame(nil), replay...)
	deadline := time.After(4 * time.Second)
	gotDone := false
	for !gotDone {
		for _, f := range collected {
			if f.Type == "done" {
				gotDone = true
			}
		}
		if gotDone {
			break
		}
		select {
		case f := <-ch:
			collected = append(collected, f)
		case <-deadline:
			t.Fatalf("timed out waiting for done frame, collected=%+v", collected)
		}
	}

	// Verify micro-batched delta arrived BEFORE committed message & done with strictly increasing Seq.
	var deltaIdx, msgIdx, doneIdx = -1, -1, -1
	var lastSeq int64
	var deltaJoined strings.Builder
	for i, f := range collected {
		if f.Seq > 0 {
			if f.Seq <= lastSeq {
				t.Fatalf("non-monotonic event seq: prev=%d cur=%d frame=%+v", lastSeq, f.Seq, f)
			}
			lastSeq = f.Seq
		}
		switch f.Type {
		case "delta":
			if deltaIdx < 0 {
				deltaIdx = i
			}
			deltaJoined.WriteString(f.Delta)
		case "message":
			msgIdx = i
			if f.Message == nil || f.Message.Source != "reply" {
				t.Fatalf("expected reply message, got %+v", f.Message)
			}
		case "done":
			doneIdx = i
		}
	}
	if deltaIdx < 0 || msgIdx < deltaIdx || doneIdx < msgIdx {
		t.Fatalf("expected ordered delta -> message -> done, got indices delta=%d msg=%d done=%d", deltaIdx, msgIdx, doneIdx)
	}
	if deltaJoined.String() != "你好呀，今天剑法练得怎么样？" {
		t.Fatalf("expected full flushed delta text, got %q", deltaJoined.String())
	}

	// Verify cursor replay on a late reconnecting subscriber returns exact missed events.
	sub2ID, _, unsub2, ok2 := svc.Subscribe()
	if !ok2 {
		t.Fatalf("second Subscribe returned ok=false")
	}
	defer unsub2()
	replayed, curSeq := svc.BindSubscriberSession(sub2ID, "sess-1", 1, false)
	if curSeq < 3 || len(replayed) == 0 || replayed[0].Seq != 2 {
		t.Fatalf("expected cursor replay starting at seq=2, got curSeq=%d replayed=%+v", curSeq, replayed)
	}

	// Verify proactive speech triggered by heartbeat/schedule (non-user source) is tagged source="proactive".
	pUser, _ := json.Marshal(map[string]any{
		"type": "event",
		"event": map[string]any{
			"type": "user/message",
			"seq":  3,
			"time": time.Now().UnixMilli(),
			"data": map[string]any{
				"id":      "hb-1",
				"role":    "user",
				"content": []map[string]any{{"type": "text", "text": "[heartbeat wake]"}},
				"source":  map[string]any{"kind": "heartbeat"},
			},
		},
	})
	pAsst, _ := json.Marshal(map[string]any{
		"type": "event",
		"event": map[string]any{
			"type": "assistant/message",
			"seq":  4,
			"time": time.Now().UnixMilli(),
			"data": map[string]any{
				"message": map[string]any{
					"id":      "a-proactive-1",
					"content": []map[string]any{{"type": "text", "text": "夜深了，还没歇着呢？"}},
				},
			},
		},
	})
	followCh <- pUser
	followCh <- pAsst

	proactiveDeadline := time.After(3 * time.Second)
	gotProactive := false
	for !gotProactive {
		select {
		case f := <-ch:
			if f.Type == "message" && f.Message != nil && f.Message.Source == "proactive" {
				gotProactive = true
			}
		case <-proactiveDeadline:
			t.Fatalf("timed out waiting for proactive message broadcast")
		}
	}

	// Verify CancelActive forwards cancel to DSH and emits cancelled frame.
	if _, err := svc.CancelActive(ctx); err != nil {
		t.Fatalf("CancelActive failed: %v", err)
	}
	select {
	case sid := <-canceledSID:
		if sid != "sess-1" {
			t.Fatalf("expected cancel for sess-1, got %q", sid)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for DSH cancel RPC")
	}

	// Verify NewSession switches session pointer cleanly.
	newSID, _, err := svc.NewSession(ctx)
	if err != nil || newSID != "sess-2" {
		t.Fatalf("expected NewSession=sess-2, got %q err=%v", newSID, err)
	}
}

type fakeLocalLLMHost struct {
	mu               sync.Mutex
	ensureN          int
	stopN            int
	armIdleCalls     []string
	cancelIdleN      int
	stopIfCalls      []string
	ensureBlock      chan struct{}
	ensureBlockModel string
	ensureErrFor     map[string]error
	stopEntered      chan struct{}
	stopRelease      chan struct{}
	lastSpec         localllm.StartSpec
	status           protocol.LocalLLMStatusView
	benchEntered     chan struct{}
	benchBlock       chan struct{}
	benchRes         protocol.BrainBenchmarkResult
}

func (f *fakeLocalLLMHost) EnsureModel(ctx context.Context, spec localllm.StartSpec) (localllm.ActiveInstance, error) {
	f.mu.Lock()
	var blk chan struct{}
	if f.ensureBlock != nil && (f.ensureBlockModel == "" || f.ensureBlockModel == spec.ModelID) {
		blk = f.ensureBlock
		// Mirror real localllm.Supervisor.EnsureModel stopping the prior process before starting the next model.
		f.status = protocol.LocalLLMStatusView{State: "stopped", Phase: "stopped", Backend: "vulkan"}
	}
	f.mu.Unlock()
	if blk != nil {
		select {
		case <-ctx.Done():
			return localllm.ActiveInstance{}, ctx.Err()
		case <-blk:
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ensureErrFor != nil {
		if e := f.ensureErrFor[spec.ModelID]; e != nil {
			f.status = protocol.LocalLLMStatusView{State: "error", Phase: "error", Error: e.Error(), Backend: "vulkan"}
			return localllm.ActiveInstance{}, e
		}
	}
	f.ensureN++
	f.lastSpec = spec
	f.status = protocol.LocalLLMStatusView{
		State:         "ready",
		Phase:         "ready",
		ModelID:       spec.ModelID,
		Endpoint:      "http://127.0.0.1:29999/v1",
		ContextWindow: spec.ContextWindow,
		Backend:       "vulkan",
	}
	return localllm.ActiveInstance{
		ModelID:       spec.ModelID,
		ModelName:     spec.ModelName,
		ModelPath:     spec.ModelPath,
		BaseURL:       "http://127.0.0.1:29999/v1",
		APIKey:        "local-test-tok",
		ContextWindow: spec.ContextWindow,
		MaxTokens:     spec.MaxTokens,
	}, nil
}

func (f *fakeLocalLLMHost) ArmIdleStop(modelID string, _ time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.armIdleCalls = append(f.armIdleCalls, modelID)
}

func (f *fakeLocalLLMHost) CancelIdleStop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelIdleN++
}

func (f *fakeLocalLLMHost) BenchmarkActive(ctx context.Context) protocol.BrainBenchmarkResult {
	f.mu.Lock()
	entered := f.benchEntered
	blk := f.benchBlock
	f.benchEntered = nil
	f.mu.Unlock()
	if entered != nil {
		close(entered)
	}
	if blk != nil {
		select {
		case <-ctx.Done():
			return localllm.ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, f.Status().ModelID, false, 0, 0, 0, 0, "", "已取消测速")
		case <-blk:
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.benchRes
}

func (f *fakeLocalLLMHost) Status() protocol.LocalLLMStatusView {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *fakeLocalLLMHost) Stop() {
	f.mu.Lock()
	entered := f.stopEntered
	release := f.stopRelease
	f.stopEntered = nil
	f.stopRelease = nil
	if entered != nil || release != nil {
		f.status = protocol.LocalLLMStatusView{State: "stopping", Phase: "stopping", Backend: "vulkan"}
	}
	f.mu.Unlock()
	if entered != nil {
		close(entered)
	}
	if release != nil {
		<-release
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopN++
	f.status = protocol.LocalLLMStatusView{State: "stopped", Phase: "stopped", Backend: "vulkan"}
}

func (f *fakeLocalLLMHost) StopIfModel(modelID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopIfCalls = append(f.stopIfCalls, modelID)
	if f.status.ModelID == modelID {
		f.stopN++
		f.status = protocol.LocalLLMStatusView{State: "stopped", Backend: "vulkan"}
	}
}

type fakeLocalModelFinder struct {
	models map[string]protocol.ModelView
}

func (f fakeLocalModelFinder) FindModelByID(_ context.Context, id string) (protocol.ModelView, bool, error) {
	m, ok := f.models[id]
	return m, ok, nil
}

type stubDSHClientForLocal struct {
	mu          sync.Mutex
	savedProvID string
	savedReq    protocol.UpdateDSHProviderRequest
	selected    protocol.DSHModelSelection
	prevDefault *protocol.DSHModelSelection
	settlePolls int
	sessions    []dsh.SessionSummary
	saveErr     error
	selectErr   error
}

func (c *stubDSHClientForLocal) ListSessions(context.Context) ([]dsh.SessionSummary, error) {
	return c.sessions, nil
}
func (c *stubDSHClientForLocal) CreateSession(context.Context, string) (string, error) {
	return "sess-local-1", nil
}
func (c *stubDSHClientForLocal) SelectModel(_ context.Context, _ string, sel protocol.DSHModelSelection) (protocol.DSHModelSelection, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.selectErr != nil {
		return protocol.DSHModelSelection{}, c.selectErr
	}
	c.selected = sel
	return sel, nil
}
func (c *stubDSHClientForLocal) PromptSession(context.Context, string, string, string) error {
	return nil
}
func (c *stubDSHClientForLocal) CancelSession(context.Context, string) error { return nil }
func (c *stubDSHClientForLocal) SessionEvents(context.Context, string, int) (dsh.SessionEventsPage, error) {
	return dsh.SessionEventsPage{}, nil
}
func (c *stubDSHClientForLocal) FollowSession(context.Context, string) (*dsh.StreamHandle, error) {
	return nil, dsh.ErrNotConnected
}
func (c *stubDSHClientForLocal) GetProvidersSnapshot(context.Context) (protocol.DSHProvidersResponse, error) {
	return protocol.DSHProvidersResponse{Ready: true}, nil
}
func (c *stubDSHClientForLocal) SaveProvider(_ context.Context, providerID string, req protocol.UpdateDSHProviderRequest) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.saveErr != nil {
		return c.saveErr
	}
	c.savedProvID = providerID
	c.savedReq = req
	return nil
}
func (c *stubDSHClientForLocal) DiscoverModels(context.Context, protocol.DiscoverDSHModelsRequest) ([]protocol.DSHModelEntry, error) {
	return nil, nil
}
func (c *stubDSHClientForLocal) WebSession(context.Context) (string, []*http.Cookie, error) {
	return "", nil, nil
}

type stubHostWithCustomClient struct {
	client DSHClient
}

func (h stubHostWithCustomClient) Client() DSHClient { return h.client }
func (h stubHostWithCustomClient) WorkDir() string   { return "." }
func (h stubHostWithCustomClient) Status(_ context.Context, sid string) protocol.DSHStatusResponse {
	st := protocol.DSHStatusResponse{State: "ready", ActiveSessionID: sid, Plugins: []protocol.DSHPluginStatusView{}}
	if sc, ok := h.client.(*stubDSHClientForLocal); ok && sc != nil {
		sc.mu.Lock()
		if sc.settlePolls > 0 {
			sc.settlePolls--
			if sc.prevDefault != nil {
				cp := *sc.prevDefault
				st.DefaultModel = &cp
			}
		} else if sc.selected.Provider != "" && sc.selected.Model != "" {
			cp := sc.selected
			st.DefaultModel = &cp
		} else if sc.prevDefault != nil {
			cp := *sc.prevDefault
			st.DefaultModel = &cp
		}
		sc.mu.Unlock()
	}
	return st
}
func (h stubHostWithCustomClient) Restart(context.Context) error { return nil }

func TestActivateLocalModelBenchmarkPersistenceAndCloudSwitchStop(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	stubClient := &stubDSHClientForLocal{}
	svc := NewChatService(stubHostWithCustomClient{client: stubClient}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(svc.Shutdown)

	localHost := &fakeLocalLLMHost{
		benchRes: localllm.ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, protocol.DefaultLLMModel9BID, true, 420, 1100, 62.5, 42, "今天过得不错呀。", ""),
	}
	finder := fakeLocalModelFinder{
		models: map[string]protocol.ModelView{
			protocol.DefaultLLMModel9BID: {
				ID:            protocol.DefaultLLMModel9BID,
				Slot:          "llm",
				Name:          "Qwen3.5-9B",
				ContextWindow: 16384,
				MaxTokens:     1024,
				Status:        "ready",
				LocalPath:     filepath.Join(root, "qwen3.5-9b.gguf"),
			},
		},
	}
	svc.SetLocalLLM(localHost, finder)

	ctx := context.Background()
	status, err := svc.ActivateLocalModel(ctx, protocol.ActivateLocalLLMRequest{ModelID: protocol.DefaultLLMModel9BID})
	if err != nil {
		t.Fatalf("ActivateLocalModel failed: %v", err)
	}
	if status.LocalLLM == nil || status.LocalLLM.State != "ready" || status.LocalLLM.ModelID != protocol.DefaultLLMModel9BID {
		t.Fatalf("expected ready localLlm status, got %+v", status.LocalLLM)
	}
	if stubClient.savedProvID != protocol.DSHLocalProviderID || len(stubClient.savedReq.Models) != 1 || stubClient.savedReq.Models[0].ContextWindow != 16384 {
		t.Fatalf("expected DSH local-llm saved with contextWindow=16384, got prov=%q req=%+v", stubClient.savedProvID, stubClient.savedReq)
	}
	if stubClient.selected.Provider != protocol.DSHLocalProviderID || stubClient.selected.Model != protocol.DefaultLLMModel9BID {
		t.Fatalf("expected DSH default model switched to local-llm/%s, got %+v", protocol.DefaultLLMModel9BID, stubClient.selected)
	}

	// Run real benchmark and verify persistence across GetBrainBenchmarks.
	bench, err := svc.TestBrain(ctx, protocol.TestBrainRequest{Mode: "local", Model: protocol.DefaultLLMModel9BID})
	if err != nil || !bench.OK || bench.Rating != protocol.BenchmarkTierOptimal {
		t.Fatalf("expected optimal local benchmark, got bench=%+v err=%v", bench, err)
	}
	savedBench := svc.GetBrainBenchmarks(ctx)
	if len(savedBench.Items) != 1 || savedBench.Items[0].TokensPerSec != 62.5 {
		t.Fatalf("expected 1 persisted benchmark with 62.5 tok/s, got %+v", savedBench.Items)
	}

	// Switching default model to a cloud provider must stop llama-server to free VRAM.
	if _, err := svc.SetDefaultModel(ctx, protocol.SetDSHDefaultModelRequest{Provider: "deepseek-official", Model: "deepseek-flash"}); err != nil {
		t.Fatalf("SetDefaultModel cloud: %v", err)
	}
	if localHost.stopN != 1 {
		t.Fatalf("expected llama-server Stop() called once on cloud switch, got %d", localHost.stopN)
	}
}

func TestActivateLocalModelRollbackTemporaryBenchmarkStopDeleteAndShutdownRace(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	stubClient := &stubDSHClientForLocal{saveErr: fmt.Errorf("dsh rejected provider")}
	svc := NewChatService(stubHostWithCustomClient{client: stubClient}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(svc.Shutdown)

	localHost := &fakeLocalLLMHost{
		benchRes: localllm.ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, protocol.DefaultLLMModel4BID, true, 300, 900, 75.0, 30, "小葵收到！", ""),
	}
	finder := fakeLocalModelFinder{
		models: map[string]protocol.ModelView{
			protocol.DefaultLLMModel4BID: {
				ID:            protocol.DefaultLLMModel4BID,
				Slot:          "llm",
				Name:          "Qwen 3.5 · 4B",
				ContextWindow: 16384,
				MaxTokens:     1024,
				Status:        "ready",
				LocalPath:     filepath.Join(root, "qwen3.5-4b.gguf"),
			},
		},
	}
	svc.SetLocalLLM(localHost, finder)

	ctx := context.Background()

	// 1. ActivateLocalModel must roll back llama-server via Stop() when DSH SaveProvider fails.
	if _, err := svc.ActivateLocalModel(ctx, protocol.ActivateLocalLLMRequest{ModelID: protocol.DefaultLLMModel4BID}); err == nil {
		t.Fatal("expected error when SaveProvider fails")
	}
	if localHost.stopN != 1 {
		t.Fatalf("expected rollback Stop() after SaveProvider failure, got stopN=%d", localHost.stopN)
	}

	// 2. Benchmarking an inactive local model keeps it warm briefly via ArmIdleStop (for instant follow-up activation)
	// while a failed benchmark stops immediately to release VRAM.
	stubClient.mu.Lock()
	stubClient.saveErr = nil
	stubClient.mu.Unlock()
	benchOK, err := svc.TestBrain(ctx, protocol.TestBrainRequest{Mode: "local", Model: protocol.DefaultLLMModel4BID})
	if err != nil || !benchOK.OK {
		t.Fatalf("expected OK temporary local benchmark, got %+v err=%v", benchOK, err)
	}
	if len(localHost.armIdleCalls) != 1 || localHost.armIdleCalls[0] != protocol.DefaultLLMModel4BID || localHost.stopN != 1 {
		t.Fatalf("expected ArmIdleStop(%s) without immediate Stop() after OK benchmark, got arm=%v stopN=%d", protocol.DefaultLLMModel4BID, localHost.armIdleCalls, localHost.stopN)
	}

	// 3. A subsequent failed benchmark must NOT overwrite the persisted OK benchmark in SQLite and must release VRAM.
	localHost.mu.Lock()
	localHost.benchRes = localllm.ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, protocol.DefaultLLMModel4BID, false, 0, 500, 0, 0, "", "transient timeout")
	localHost.mu.Unlock()
	benchFail, err := svc.TestBrain(ctx, protocol.TestBrainRequest{Mode: "local", Model: protocol.DefaultLLMModel4BID})
	if err != nil || benchFail.OK {
		t.Fatalf("expected failure result returned to caller, got %+v err=%v", benchFail, err)
	}
	if localHost.stopN != 2 {
		t.Fatalf("expected failed temporary benchmark to Stop() immediately, got stopN=%d", localHost.stopN)
	}
	persisted := svc.GetBrainBenchmarks(ctx)
	if len(persisted.Items) != 1 || !persisted.Items[0].OK || persisted.Items[0].TokensPerSec != 75.0 {
		t.Fatalf("transient failure overwrote persisted OK benchmark: %+v", persisted.Items)
	}

	// 4. Deleting an active local model clears persisted active_local_llm_model_id and calls StopIfModel.
	if _, err := svc.ActivateLocalModel(ctx, protocol.ActivateLocalLLMRequest{ModelID: protocol.DefaultLLMModel4BID}); err != nil {
		t.Fatalf("ActivateLocalModel: %v", err)
	}
	if localHost.cancelIdleN == 0 {
		t.Fatal("expected ActivateLocalModel to cancel idle stop timer")
	}

	// 4b. CancelLocalActivation interrupts an in-flight ActivateLocalModel without blocking on brainOpMu.
	blockCh := make(chan struct{})
	localHost.mu.Lock()
	localHost.ensureBlock = blockCh
	localHost.mu.Unlock()
	activateErrCh := make(chan error, 1)
	go func() {
		_, aErr := svc.ActivateLocalModel(ctx, protocol.ActivateLocalLLMRequest{ModelID: protocol.DefaultLLMModel4BID})
		activateErrCh <- aErr
	}()
	cancelled := false
	for i := 0; i < 40; i++ {
		if svc.CancelLocalActivation() {
			cancelled = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !cancelled {
		close(blockCh)
		t.Fatal("expected CancelLocalActivation to cancel in-flight local startup")
	}
	if aErr := <-activateErrCh; aErr == nil || !strings.Contains(aErr.Error(), "已取消") {
		t.Fatalf("expected cancelled activation message, got %v", aErr)
	}
	localHost.mu.Lock()
	localHost.ensureBlock = nil
	localHost.mu.Unlock()
	svc.OnLocalModelDeleted(ctx, protocol.DefaultLLMModel4BID)
	savedID, _, _ := st.GetSetting(ctx, settingKeyActiveLocalLLMModel)
	if savedID != "" {
		t.Fatalf("expected active_local_llm_model_id cleared after OnLocalModelDeleted, got %q", savedID)
	}
	if afterDelBench := svc.GetBrainBenchmarks(ctx); len(afterDelBench.Items) != 0 {
		t.Fatalf("expected deleted local model benchmark removed, got %+v", afterDelBench.Items)
	}
	localHost.mu.Lock()
	gotStopIf := append([]string(nil), localHost.stopIfCalls...)
	localHost.mu.Unlock()
	if len(gotStopIf) == 0 || gotStopIf[len(gotStopIf)-1] != protocol.DefaultLLMModel4BID {
		t.Fatalf("expected StopIfModel(%s), got %v", protocol.DefaultLLMModel4BID, gotStopIf)
	}

	// 5. Concurrent autoRestoreLocalLLMAsync + Shutdown must never panic on WaitGroup race.
	var raceWG sync.WaitGroup
	raceWG.Add(2)
	go func() {
		defer raceWG.Done()
		svc.autoRestoreLocalLLMAsync(protocol.DSHStatusResponse{
			State: "ready",
			DefaultModel: &protocol.DSHModelSelection{
				Provider: protocol.DSHLocalProviderID,
				Model:    protocol.DefaultLLMModel4BID,
			},
		})
	}()
	go func() {
		defer raceWG.Done()
		svc.Shutdown()
	}()
	raceWG.Wait()
}

func TestCloudBrainBenchmarkStreamingRestoreDefaultAndTurnEndExit(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var (
		mu             sync.Mutex
		sessions       = []dsh.SessionSummary{}
		nextSeq        = 0
		selectHistory  []protocol.DSHModelSelection
		promptBehavior = "ok" // "ok" | "turn-end-error" | "turn-end-empty"
		streamWriters  = map[string]func(json.RawMessage){}
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/connect":
			http.SetCookie(w, &http.Cookie{Name: "dsh-auth-e", Value: "tok", Path: "/"})
			w.WriteHeader(http.StatusFound)
			return
		case r.URL.Path == "/api/remote.mux":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "bye")

			var writeMu sync.Mutex
			for {
				_, data, err := conn.Read(r.Context())
				if err != nil {
					return
				}
				var cmd struct {
					Type     string         `json:"type"`
					StreamID string         `json:"streamId"`
					Endpoint string         `json:"endpoint"`
					Payload  map[string]any `json:"payload"`
				}
				if json.Unmarshal(data, &cmd) != nil {
					continue
				}
				if cmd.Type == "open" && cmd.Endpoint == "session/follow" {
					sid := ""
					if args, ok := cmd.Payload["args"].(map[string]any); ok {
						if req, ok := args["request"].(map[string]any); ok {
							if addr, ok := req["address"].(map[string]any); ok {
								sid, _ = addr["sessionId"].(string)
							}
						}
					}
					streamID := cmd.StreamID
					mu.Lock()
					streamWriters[sid] = func(raw json.RawMessage) {
						msg, _ := json.Marshal(map[string]any{
							"type":     "item",
							"streamId": streamID,
							"value":    raw,
						})
						writeMu.Lock()
						_ = conn.Write(r.Context(), websocket.MessageText, msg)
						writeMu.Unlock()
					}
					mu.Unlock()
				}
			}
		case strings.HasPrefix(r.URL.Path, "/api/"):
			var reqEnv struct {
				RPCID   string `json:"rpcId"`
				Method  string `json:"method"`
				Payload struct {
					Args map[string]any `json:"args"`
				} `json:"payload"`
			}
			_ = json.NewDecoder(r.Body).Decode(&reqEnv)
			writeOK := func(val any) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"type":   "server-response",
					"rpcId":  reqEnv.RPCID,
					"result": map[string]any{"ok": true, "value": val},
				})
			}

			switch reqEnv.Method {
			case "models/catalog":
				writeOK(map[string]any{
					"default":           map[string]any{"provider": "deepseek-official", "model": "deepseek-flash", "reasoningEffort": "max"},
					"routableProviders": []string{"deepseek-official", "openai"},
					"groups":            []any{},
				})
			case "llm/listConfigurableProviders":
				writeOK([]any{})
			case "settings/describe":
				writeOK(map[string]any{"writable": true, "hasDocument": true, "namespaces": []any{}})
			case "session/list":
				mu.Lock()
				list := append([]dsh.SessionSummary(nil), sessions...)
				mu.Unlock()
				writeOK(map[string]any{"items": list})
			case "session/create":
				mu.Lock()
				nextSeq++
				sid := fmt.Sprintf("probe-sess-%d", nextSeq)
				sessions = append(sessions, dsh.SessionSummary{SessionID: sid, UpdatedAt: time.Now().UnixMilli()})
				mu.Unlock()
				writeOK(map[string]any{"sessionId": sid})
			case "session/selectModel":
				reqObj, _ := reqEnv.Payload.Args["request"].(map[string]any)
				prov, _ := reqObj["provider"].(string)
				mod, _ := reqObj["model"].(string)
				eff, _ := reqObj["reasoningEffort"].(string)
				mu.Lock()
				selectHistory = append(selectHistory, protocol.DSHModelSelection{Provider: prov, Model: mod, ReasoningEffort: eff})
				mu.Unlock()
				writeOK(map[string]any{"provider": prov, "model": mod})
			case "session/prompt":
				reqObj, _ := reqEnv.Payload.Args["request"].(map[string]any)
				sid, _ := reqObj["sessionId"].(string)
				reqID, _ := reqObj["requestId"].(string)
				mu.Lock()
				behavior := promptBehavior
				emit := streamWriters[sid]
				mu.Unlock()
				go func() {
					// Wait briefly if WS open frame is still racing.
					for i := 0; i < 20 && emit == nil; i++ {
						time.Sleep(10 * time.Millisecond)
						mu.Lock()
						emit = streamWriters[sid]
						mu.Unlock()
					}
					if emit == nil {
						return
					}
					uEv, _ := json.Marshal(map[string]any{
						"type": "event",
						"event": map[string]any{
							"type": "user/message",
							"seq":  1,
							"time": time.Now().UnixMilli(),
							"data": map[string]any{
								"id":      "u-probe",
								"role":    "user",
								"content": []map[string]any{{"type": "text", "text": "ping"}},
								"source":  map[string]any{"kind": "user", "rpcId": reqID},
							},
						},
					})
					emit(uEv)
					switch behavior {
					case "ok":
						for _, piece := range []string{"云端响应", "流畅稳定。"} {
							raw, _ := json.Marshal(map[string]any{
								"type": "assistant-stream",
								"frame": map[string]any{
									"type":      "chunk",
									"attemptId": "p1",
									"chunk":     map[string]any{"type": "text-delta", "text": piece},
								},
							})
							emit(raw)
						}
						rawMsg, _ := json.Marshal(map[string]any{
							"type": "event",
							"event": map[string]any{
								"type": "assistant/message",
								"data": map[string]any{
									"message": map[string]any{
										"id":      "m1",
										"content": []map[string]any{{"type": "text", "text": "云端响应流畅稳定。"}},
									},
								},
							},
						})
						emit(rawMsg)
					case "turn-end-error":
						rawErr, _ := json.Marshal(map[string]any{
							"type": "event",
							"event": map[string]any{
								"type": "turn/end",
								"data": map[string]any{
									"reason": map[string]any{
										"kind":    "error",
										"message": "Select an available model before prompting",
									},
								},
							},
						})
						emit(rawErr)
					case "turn-end-empty":
						rawDone, _ := json.Marshal(map[string]any{
							"type": "event",
							"event": map[string]any{
								"type": "turn/end",
								"data": map[string]any{"reason": "completed"},
							},
						})
						emit(rawDone)
					}
				}()
				writeOK(map[string]any{"accepted": true})
			default:
				writeOK(map[string]any{})
			}
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := dsh.Connect(ctx, srv.URL, "tok", dsh.ClientOptions{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("connect dsh client: %v", err)
	}
	defer func() { _ = client.Close() }()

	// Custom host reporting an existing cloud default model even while ActiveSessionID is empty.
	host := &testDSHHostWithDefault{
		testDSHHost: testDSHHost{client: client, dir: root},
		defaultMod:  &protocol.DSHModelSelection{Provider: "deepseek-official", Model: "deepseek-flash", ReasoningEffort: "max"},
	}
	svc := NewChatService(host, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(svc.Shutdown)

	// 1. Successful cloud streaming benchmark restores prevDefault even when ActiveSessionID was empty.
	res, err := svc.TestBrain(ctx, protocol.TestBrainRequest{Mode: "api", Provider: "openai", Model: "gpt-4.1"})
	if err != nil || !res.OK || !strings.Contains(res.ReplyPreview, "云端响应") {
		t.Fatalf("expected OK cloud benchmark, got res=%+v err=%v", res, err)
	}
	mu.Lock()
	hist := append([]protocol.DSHModelSelection(nil), selectHistory...)
	mu.Unlock()
	if len(hist) < 2 || hist[0].Provider != "openai" || hist[len(hist)-1].Provider != "deepseek-official" {
		t.Fatalf("expected selectModel openai then restore deepseek-official, got %+v", hist)
	}

	// EnsureActiveSession must ignore probe sessions and create a clean chat session.
	chatSID, err := svc.EnsureActiveSession(ctx)
	if err != nil || chatSID == "probe-sess-1" {
		t.Fatalf("EnsureActiveSession must skip probe session probe-sess-1, got %q err=%v", chatSID, err)
	}

	// 2. turn/end error exits immediately with friendly Chinese guidance.
	mu.Lock()
	promptBehavior = "turn-end-error"
	mu.Unlock()
	start := time.Now()
	errRes, err := svc.TestBrain(ctx, protocol.TestBrainRequest{Mode: "api", Provider: "openai", Model: "gpt-4.1"})
	if err != nil || errRes.OK || errRes.Rating != protocol.BenchmarkTierError || time.Since(start) > 4*time.Second {
		t.Fatalf("expected fast friendly error on turn/end error, got %+v elapsed=%v err=%v", errRes, time.Since(start), err)
	}
	if !strings.Contains(errRes.Error, "API 密钥") {
		t.Fatalf("expected friendly Chinese guidance for 'Select an available model', got %q", errRes.Error)
	}

	// 3. Non-error turn/end with zero text exits immediately instead of hanging until timeout.
	mu.Lock()
	promptBehavior = "turn-end-empty"
	mu.Unlock()
	start = time.Now()
	emptyRes, err := svc.TestBrain(ctx, protocol.TestBrainRequest{Mode: "api", Provider: "openai", Model: "gpt-4.1"})
	if err != nil || emptyRes.OK || time.Since(start) > 4*time.Second {
		t.Fatalf("expected fast exit on empty turn/end, got %+v elapsed=%v err=%v", emptyRes, time.Since(start), err)
	}

	// 4. Probing the already-selected provider/model keeps its stored reasoning effort and skips the restore.
	mu.Lock()
	promptBehavior = "ok"
	selectHistory = nil
	mu.Unlock()
	sameRes, err := svc.TestBrain(ctx, protocol.TestBrainRequest{Mode: "api", Provider: "deepseek-official", Model: "deepseek-flash"})
	if err != nil || !sameRes.OK {
		t.Fatalf("expected OK same-model benchmark, got %+v err=%v", sameRes, err)
	}
	mu.Lock()
	sameHist := append([]protocol.DSHModelSelection(nil), selectHistory...)
	mu.Unlock()
	wantProbe := protocol.DSHModelSelection{Provider: "deepseek-official", Model: "deepseek-flash", ReasoningEffort: "max"}
	if len(sameHist) != 1 || sameHist[0] != wantProbe {
		t.Fatalf("same-model probe must carry stored effort and skip restore, got %+v", sameHist)
	}
}

type testDSHHostWithDefault struct {
	testDSHHost
	defaultMod *protocol.DSHModelSelection
}

func (h *testDSHHostWithDefault) Status(ctx context.Context, activeSessionID string) protocol.DSHStatusResponse {
	st := h.testDSHHost.Status(ctx, activeSessionID)
	st.DefaultModel = h.defaultMod
	return st
}

func TestLocalActivationDelayedDefaultSettleCancelBenchmarkNoPersistAndFailureRestore(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// 1. Delayed DSH agentDefaultModel.saveSelection settle: first 2 Status polls still report cloud model.
	stubClient := &stubDSHClientForLocal{
		prevDefault: &protocol.DSHModelSelection{Provider: "deepseek-official", Model: "deepseek-flash"},
		settlePolls: 2,
	}
	svc := NewChatService(stubHostWithCustomClient{client: stubClient}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(svc.Shutdown)

	localHost := &fakeLocalLLMHost{
		benchRes: localllm.ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, protocol.DefaultLLMModel4BID, true, 120, 700, 118.0, 48, "小葵收到。", ""),
	}
	finder := fakeLocalModelFinder{
		models: map[string]protocol.ModelView{
			protocol.DefaultLLMModel4BID: {
				ID:            protocol.DefaultLLMModel4BID,
				Slot:          "llm",
				Name:          "Qwen 3.5 · 4B",
				ContextWindow: 65536,
				MaxTokens:     2048,
				Status:        "ready",
				LocalPath:     filepath.Join(root, "qwen3.5-4b.gguf"),
			},
			protocol.DefaultLLMModel9BID: {
				ID:            protocol.DefaultLLMModel9BID,
				Slot:          "llm",
				Name:          "Qwen 3.5 · 9B",
				ContextWindow: 65536,
				MaxTokens:     2048,
				Status:        "ready",
				LocalPath:     filepath.Join(root, "qwen3.5-9b.gguf"),
			},
		},
	}
	svc.SetLocalLLM(localHost, finder)
	ctx := context.Background()

	actStatus, err := svc.ActivateLocalModel(ctx, protocol.ActivateLocalLLMRequest{ModelID: protocol.DefaultLLMModel4BID})
	if err != nil {
		t.Fatalf("ActivateLocalModel: %v", err)
	}
	if actStatus.DefaultModel == nil || actStatus.DefaultModel.Provider != protocol.DSHLocalProviderID || actStatus.DefaultModel.Model != protocol.DefaultLLMModel4BID {
		t.Fatalf("expected ActivateLocalModel to wait until defaultModel settles to local-llm/4B, got %+v", actStatus.DefaultModel)
	}

	// 2. Cancelling a local benchmark via CancelLocalActivation must NOT persist an error row in SQLite
	// and must automatically restore previously active local model 4B in the background.
	blockCh := make(chan struct{})
	localHost.mu.Lock()
	beforeRestoreN := localHost.ensureN
	localHost.ensureBlock = blockCh
	localHost.ensureBlockModel = protocol.DefaultLLMModel9BID
	localHost.mu.Unlock()
	benchCh := make(chan protocol.BrainBenchmarkResult, 1)
	go func() {
		r, _ := svc.TestBrain(ctx, protocol.TestBrainRequest{Mode: "local", Model: protocol.DefaultLLMModel9BID})
		benchCh <- r
	}()
	cancelled := false
	for i := 0; i < 40; i++ {
		if svc.CancelLocalActivationForModel(protocol.DefaultLLMModel9BID) {
			cancelled = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !cancelled {
		close(blockCh)
		t.Fatal("expected CancelLocalActivationForModel to cancel in-flight benchmark")
	}
	cancelRes := <-benchCh
	if cancelRes.OK || cancelRes.Error != "已取消测速" {
		t.Fatalf("expected cancelled benchmark result, got %+v", cancelRes)
	}
	if saved := svc.GetBrainBenchmarks(ctx); len(saved.Items) != 0 {
		t.Fatalf("cancelled local benchmark must not be persisted to SQLite, got %+v", saved.Items)
	}
	// Wait for background restore of 4B to genuinely invoke EnsureModel(4B) and return to ready.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		localHost.mu.Lock()
		restored := localHost.ensureN > beforeRestoreN && localHost.status.State == "ready" && localHost.status.ModelID == protocol.DefaultLLMModel4BID
		localHost.mu.Unlock()
		if restored {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	localHost.mu.Lock()
	gotEnsureN := localHost.ensureN
	gotStatus := localHost.status
	localHost.mu.Unlock()
	if gotEnsureN <= beforeRestoreN || gotStatus.State != "ready" || gotStatus.ModelID != protocol.DefaultLLMModel4BID {
		t.Fatalf("expected background restore to re-invoke EnsureModel(4B) (ensureN %d -> %d), got %+v", beforeRestoreN, gotEnsureN, gotStatus)
	}

	// 3. Benchmarking another local model B whose EnsureModel fails must restore previously active local model A.
	localHost.mu.Lock()
	localHost.ensureBlock = nil
	localHost.ensureBlockModel = ""
	localHost.ensureErrFor = map[string]error{protocol.DefaultLLMModel9BID: fmt.Errorf("vram oom")}
	localHost.mu.Unlock()
	failRes, err := svc.TestBrain(ctx, protocol.TestBrainRequest{Mode: "local", Model: protocol.DefaultLLMModel9BID})
	if err != nil || failRes.OK {
		t.Fatalf("expected failed benchmark for 9B, got res=%+v err=%v", failRes, err)
	}
	if stAfter := localHost.Status(); stAfter.State != "ready" || stAfter.ModelID != protocol.DefaultLLMModel4BID {
		t.Fatalf("expected previous active local model 4B restored after failed 9B benchmark, got %+v", stAfter)
	}

	// 4. extractTurnEndError must redact embedded credentials before WS broadcast or persistence.
	rawTurnEnd := json.RawMessage(`{"reason":{"kind":"error","message":"upstream https://u:topsecret@proxy.local?api_key=sk-123456 Bearer sk-abc"}}`)
	sanitized := extractTurnEndError(rawTurnEnd)
	if strings.Contains(sanitized, "topsecret") || strings.Contains(sanitized, "sk-123456") || strings.Contains(sanitized, "sk-abc") {
		t.Fatalf("extractTurnEndError leaked sensitive credential: %q", sanitized)
	}
}

type stubHistoryDSHClient struct {
	stubDSHClientForLocal
	historyPage dsh.SessionEventsPage
}

func (c *stubHistoryDSHClient) SessionEvents(context.Context, string, int) (dsh.SessionEventsPage, error) {
	return c.historyPage, nil
}

func TestProactiveAttributionIgnoresPerTurnSnapshotsAndPreservesRealHeartbeat(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Exact wire event shape observed in real DSH v4 sessions:
	// Turn 1: real user prompt followed by runtime-context, heartbeat-time, latest-reminder, and model-selection snapshots.
	// Turn 2: genuine proactive heartbeat wake-up (no user message in turn) followed by runtime-context snapshot.
	wireEvents := []dsh.SessionWireEvent{
		{Type: "turn/start", Seq: 1, Time: 1000, Data: json.RawMessage(`{"turn":1}`)},
		{Type: "user/message", Seq: 2, Time: 1001, Data: json.RawMessage(`{"id":"u-real-1","role":"user","content":[{"type":"text","text":"你好，今天风很轻。"}],"source":{"kind":"user","rpcId":"req-1"}}`)},
		{Type: "user/message", Seq: 3, Time: 1002, Data: json.RawMessage(`{"id":"ctx-1","role":"user","content":[{"type":"text","text":"<system-reminder>cwd</system-reminder>"}],"source":{"kind":"runtime-context","form":"snapshot","sections":[{"name":"working-directory:current","text":"cwd"}]}}`)},
		{Type: "user/message", Seq: 4, Time: 1003, Data: json.RawMessage(`{"id":"hb-time-1","role":"user","content":[{"type":"text","text":"当前本地时间：2026-12-18 07:00"}],"source":{"kind":"heartbeat","plugin":"heartbeat","form":"snapshot","sections":[{"name":"heartbeat-time","text":"now"}]}}`)},
		{Type: "user/message", Seq: 5, Time: 1004, Data: json.RawMessage(`{"id":"rem-1","role":"user","content":[{"type":"text","text":"<system-reminder>date</system-reminder>"}],"source":{"kind":"latest-reminder","form":"snapshot","sections":[{"name":"latest-reminder","text":"date"}]}}`)},
		{Type: "user/message", Seq: 6, Time: 1005, Data: json.RawMessage(`{"id":"ms-1","role":"user","content":[{"type":"text","text":"[model changed]"}],"source":{"kind":"model-selection","form":"notice"}}`)},
		{Type: "assistant/message", Seq: 7, Time: 1006, Data: json.RawMessage(`{"message":{"id":"a-reply-1","content":[{"type":"text","text":"风是轻的，你也是。"}]}}`)},
		{Type: "turn/end", Seq: 8, Time: 1007, Data: json.RawMessage(`{"reason":"completed"}`)},
		{Type: "turn/start", Seq: 9, Time: 2000, Data: json.RawMessage(`{"turn":2}`)},
		{Type: "user/message", Seq: 10, Time: 2001, Data: json.RawMessage(`{"id":"hb-wake-1","role":"user","content":[{"type":"text","text":"[heartbeat trigger]"}],"source":{"kind":"heartbeat","plugin":"heartbeat","form":"snapshot","sections":[{"name":"heartbeat","text":"check-in"}]}}`)},
		{Type: "user/message", Seq: 11, Time: 2002, Data: json.RawMessage(`{"id":"ctx-2","role":"user","content":[{"type":"text","text":"<system-reminder>cwd</system-reminder>"}],"source":{"kind":"runtime-context","form":"snapshot","sections":[{"name":"working-directory:current","text":"cwd"}]}}`)},
		{Type: "assistant/message", Seq: 12, Time: 2003, Data: json.RawMessage(`{"message":{"id":"a-proactive-2","content":[{"type":"text","text":"忙完没有？出来透透气呀。"}]}}`)},
		{Type: "turn/end", Seq: 13, Time: 2004, Data: json.RawMessage(`{"reason":"completed"}`)},
	}

	records := make([]dsh.SessionHistoryRecord, 0, len(wireEvents))
	for _, ev := range wireEvents {
		records = append(records, dsh.SessionHistoryRecord{Type: "event", Event: ev})
	}
	client := &stubHistoryDSHClient{
		historyPage: dsh.SessionEventsPage{Records: records},
	}
	svc := NewChatService(stubHostWithCustomClient{client: client}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(svc.Shutdown)

	// 1. Verify GetHistory skips context snapshots and attributes Turn 1 as "reply" and Turn 2 as "proactive".
	hist, err := svc.GetHistory(context.Background(), 60)
	if err != nil {
		t.Fatalf("GetHistory failed: %v", err)
	}
	if len(hist.Messages) != 3 {
		t.Fatalf("expected 3 messages (1 user + 1 reply + 1 proactive), got %d: %+v", len(hist.Messages), hist.Messages)
	}
	if hist.Messages[0].Role != "user" || hist.Messages[0].Content != "你好，今天风很轻。" {
		t.Fatalf("unexpected msg[0]: %+v", hist.Messages[0])
	}
	if hist.Messages[1].Role != "assistant" || hist.Messages[1].Source != "reply" {
		t.Fatalf("normal reply after DSH context snapshots must be source=reply, got %+v", hist.Messages[1])
	}
	if hist.Messages[2].Role != "assistant" || hist.Messages[2].Source != "proactive" {
		t.Fatalf("genuine heartbeat turn must be source=proactive, got %+v", hist.Messages[2])
	}

	// 2. Verify live handleSessionEvent produces identical attribution via normal wire sequence (no private-field mutation).
	subID, ch, unsub, ok := svc.Subscribe()
	if !ok {
		t.Fatal("Subscribe failed")
	}
	defer unsub()
	svc.BindSubscriberSession(subID, "sess-attr", 0, true)

	for _, ev := range wireEvents {
		svc.handleSessionEvent("sess-attr", ev)
	}

	var liveMessages []protocol.ChatWSServerFrame
	for len(liveMessages) < 2 {
		select {
		case f := <-ch:
			if f.Type == "message" {
				liveMessages = append(liveMessages, f)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for live message frames, got %+v", liveMessages)
		}
	}
	if liveMessages[0].Message == nil || liveMessages[0].Message.Source != "reply" || liveMessages[0].RequestID != "req-1" {
		t.Fatalf("live Turn 1 must be source=reply with requestId=req-1, got %+v", liveMessages[0])
	}
	if liveMessages[1].Message == nil || liveMessages[1].Message.Source != "proactive" {
		t.Fatalf("live Turn 2 must be source=proactive, got %+v", liveMessages[1])
	}

	// 3. Regression (P1-5): implicit proactive turn must NOT be hijacked if SendText fails or queues concurrently,
	// and malformed user/message JSON or non-text tool-call assistant/message must not corrupt attribution or emit premature done.
	svc.handleSessionEvent("sess-attr", dsh.SessionWireEvent{
		Type: "user/message",
		Seq:  20,
		Time: 3000,
		Data: json.RawMessage(`{"id":"hb-implicit","role":"user","content":[{"type":"text","text":"wake"}],"source":{"kind":"heartbeat","plugin":"heartbeat","form":"snapshot","sections":[{"name":"heartbeat","text":"ping"}]}}`),
	})
	// Simulate concurrent SendText (stub PromptSession returns error) while implicit proactive turn is active.
	_, _ = svc.SendText(context.Background(), "queued-or-failed")
	// Malformed user/message event must be ignored safely.
	svc.handleSessionEvent("sess-attr", dsh.SessionWireEvent{Type: "user/message", Seq: 21, Data: json.RawMessage(`{invalid`)})
	// Non-text tool-call assistant/message must NOT emit done.
	svc.handleSessionEvent("sess-attr", dsh.SessionWireEvent{
		Type: "assistant/message",
		Seq:  22,
		Data: json.RawMessage(`{"message":{"id":"a-tool","content":[{"type":"tool-use","name":"mood"}]}}`),
	})
	svc.handleSessionEvent("sess-attr", dsh.SessionWireEvent{
		Type: "assistant/message",
		Seq:  23,
		Time: 3005,
		Data: json.RawMessage(`{"message":{"id":"a-proactive-3","content":[{"type":"text","text":"还在忙吗？"}]}}`),
	})

	var thirdMsg *protocol.ChatWSServerFrame
	var sawPrematureDone bool
	for thirdMsg == nil {
		select {
		case f := <-ch:
			if f.Type == "done" && f.Message == nil {
				sawPrematureDone = true
			}
			if f.Type == "message" && f.Message != nil && f.Message.ID == "a-proactive-3" {
				cp := f
				thirdMsg = &cp
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for implicit proactive message after SendText failure")
		}
	}
	if sawPrematureDone {
		t.Fatal("non-text tool-call assistant/message must not broadcast premature done frame")
	}
	if thirdMsg.Message.Source != "proactive" {
		t.Fatalf("implicit proactive message was hijacked to %q", thirdMsg.Message.Source)
	}
}

func TestLocalModelContextWindowOverridePersistenceAndValidation(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	stubClient := &stubDSHClientForLocal{}
	svc := NewChatService(stubHostWithCustomClient{client: stubClient}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(svc.Shutdown)

	localHost := &fakeLocalLLMHost{}
	finder := fakeLocalModelFinder{
		models: map[string]protocol.ModelView{
			protocol.DefaultLLMModel4BID: {
				ID:            protocol.DefaultLLMModel4BID,
				Slot:          "llm",
				Name:          "Qwen 3.5 · 4B",
				ContextWindow: 65536,
				MaxTokens:     2048,
				Status:        "ready",
				LocalPath:     filepath.Join(root, "qwen3.5-4b.gguf"),
			},
		},
	}
	svc.SetLocalLLM(localHost, finder)
	ctx := context.Background()

	// Out-of-bounds contextWindow must be rejected before launching llama-server.
	for _, badCtx := range []int{-1, 4096, 524288} {
		if _, err := svc.ActivateLocalModel(ctx, protocol.ActivateLocalLLMRequest{
			ModelID:       protocol.DefaultLLMModel4BID,
			ContextWindow: badCtx,
		}); err == nil {
			t.Fatalf("expected validation error for contextWindow=%d", badCtx)
		}
	}

	// Custom 128K override launches EnsureModel with 131072, syncs DSH, and persists in Status().LocalLLM.ContextWindowPrefs.
	st1, err := svc.ActivateLocalModel(ctx, protocol.ActivateLocalLLMRequest{
		ModelID:       protocol.DefaultLLMModel4BID,
		ContextWindow: 131072,
	})
	if err != nil {
		t.Fatalf("ActivateLocalModel 128K failed: %v", err)
	}
	if localHost.lastSpec.ContextWindow != 131072 || stubClient.savedReq.Models[0].ContextWindow != 131072 {
		t.Fatalf("expected 131072 applied to llama-server & DSH, got spec=%+v saved=%+v", localHost.lastSpec, stubClient.savedReq.Models)
	}
	if st1.LocalLLM == nil || st1.LocalLLM.ContextWindowPrefs[protocol.DefaultLLMModel4BID] != 131072 {
		t.Fatalf("expected persisted ContextWindowPrefs[4B]=131072, got %+v", st1.LocalLLM)
	}

	// Subsequent activation omitting contextWindow (e.g., auto-restore on restart) reuses persisted 131072.
	if _, err := svc.ActivateLocalModel(ctx, protocol.ActivateLocalLLMRequest{ModelID: protocol.DefaultLLMModel4BID}); err != nil {
		t.Fatalf("ActivateLocalModel restore failed: %v", err)
	}
	if localHost.lastSpec.ContextWindow != 131072 {
		t.Fatalf("expected persisted 131072 reused on restart, got %d", localHost.lastSpec.ContextWindow)
	}

	// Switching back to catalog default 65536 clears the override entry cleanly.
	st2, err := svc.ActivateLocalModel(ctx, protocol.ActivateLocalLLMRequest{
		ModelID:       protocol.DefaultLLMModel4BID,
		ContextWindow: 65536,
	})
	if err != nil {
		t.Fatalf("ActivateLocalModel default 64K failed: %v", err)
	}
	if localHost.lastSpec.ContextWindow != 65536 {
		t.Fatalf("expected 65536 restored, got %d", localHost.lastSpec.ContextWindow)
	}
	if st2.LocalLLM != nil && st2.LocalLLM.ContextWindowPrefs[protocol.DefaultLLMModel4BID] != 0 {
		t.Fatalf("expected default 65536 to clear override map entry, got %+v", st2.LocalLLM.ContextWindowPrefs)
	}

	// Regression (P1-6): SaveProvider must reject invalid cloud model contextWindow / maxTokens bounds.
	badProviderReqs := []protocol.UpdateDSHProviderRequest{
		{Models: []protocol.DSHModelEntry{{ID: "m1", ContextWindow: -1}}},
		{Models: []protocol.DSHModelEntry{{ID: "m1", ContextWindow: 512}}},
		{Models: []protocol.DSHModelEntry{{ID: "m1", MaxTokens: 32}}},
		{Models: []protocol.DSHModelEntry{{ID: "m1", ContextWindow: 8192, MaxTokens: 8192}}},
	}
	for i, badReq := range badProviderReqs {
		if err := svc.SaveProvider(ctx, "openai", badReq); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("case %d: expected ErrInvalidArgument for %+v, got %v", i, badReq, err)
		}
	}
}

type stubAffectInterruptDSHClient struct {
	stubDSHClientForLocal
	mu       sync.Mutex
	prompts  []string
	failNext bool
	history  []dsh.SessionHistoryRecord
}

func (c *stubAffectInterruptDSHClient) PromptSession(_ context.Context, _, _, text string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failNext {
		c.failNext = false
		return errors.New("transient dsh error")
	}
	c.prompts = append(c.prompts, text)
	return nil
}

func (c *stubAffectInterruptDSHClient) SessionEvents(_ context.Context, _ string, _ int) (dsh.SessionEventsPage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return dsh.SessionEventsPage{Records: append([]dsh.SessionHistoryRecord(nil), c.history...)}, nil
}

func TestAffectFormattingAndInterruptTruncationSyncWithDSH(t *testing.T) {
	// 1. FormatUserSpeechWithAffect maps SenseVoice emotions & events cleanly and stays silent on NEUTRAL/Speech.
	if got := FormatUserSpeechWithAffect("今天天气不错", "NEUTRAL", []string{"Speech", "BGM"}); got != "今天天气不错" {
		t.Fatalf("expected neutral text unchanged, got %q", got)
	}
	if got := FormatUserSpeechWithAffect("哈哈太好了", "HAPPY", []string{"Laughter", "laughter"}); got != "[用户开心地笑着说]：哈哈太好了" {
		t.Fatalf("unexpected happy+laughter affect format: %q", got)
	}
	if got := FormatUserSpeechWithAffect("有点累了", "", []string{"Sigh", "Cough"}); got != "[用户叹了口气、咳嗽了一声说]：有点累了" {
		t.Fatalf("unexpected events-only affect format: %q", got)
	}
	if got := FormatUserSpeechWithAffect("别这样", "ANGRY", nil); got != "[用户生气地说]：别这样" {
		t.Fatalf("unexpected emotion-only affect format: %q", got)
	}

	// 2. End-to-end interrupt truncation sync -> prompt injection -> failed prompt retry restore -> GetHistory reconciliation.
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	client := &stubAffectInterruptDSHClient{}
	svc := NewChatService(stubHostWithCustomClient{client: client}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(svc.Shutdown)

	ctx := context.Background()
	fullAssistant := "今天风很轻，我们一起去南城吃桂花糕顺便看看落日吧。"
	cancelRes, err := svc.CancelActiveWithProgress(ctx, protocol.ChatCancelRequest{
		FullText:    fullAssistant,
		SpokenText:  "今天风很轻，我们一起",
		SpokenChars: 10,
		TotalChars:  len([]rune(fullAssistant)),
		PlayedMS:    1250,
	})
	if err != nil || !cancelRes.Accepted || !cancelRes.Truncated || cancelRes.SpokenText != "今天风很轻，我们一起 [被打断]" {
		t.Fatalf("unexpected CancelActiveWithProgress response: res=%+v err=%v", cancelRes, err)
	}

	// If next PromptSession fails, pending truncation notice MUST be restored for retry.
	client.failNext = true
	if _, err := svc.SendTextWithMeta(ctx, protocol.ChatSendRequest{
		Text:    "先别去了，我有点饿",
		Emotion: "SAD",
		Events:  []string{"Sigh"},
	}); err == nil {
		t.Fatalf("expected transient error on first send")
	}

	// Retry succeeds and injects <<VOICE_INTERRUPT_SYNC>> + affect-tagged user text.
	if _, err := svc.SendTextWithMeta(ctx, protocol.ChatSendRequest{
		Text:    "先别去了，我有点饿",
		Emotion: "SAD",
		Events:  []string{"Sigh"},
	}); err != nil {
		t.Fatalf("retry SendTextWithMeta failed: %v", err)
	}
	if len(client.prompts) != 1 {
		t.Fatalf("expected 1 prompt delivered to DSH, got %d", len(client.prompts))
	}
	delivered := client.prompts[0]
	if !strings.Contains(delivered, voiceInterruptSyncStartTag) ||
		!strings.Contains(delivered, "今天风很轻，我们一起 [被打断]") ||
		!strings.Contains(delivered, "[用户难过地叹了口气说]：先别去了，我有点饿") {
		t.Fatalf("unexpected delivered prompt with interrupt sync + affect: %q", delivered)
	}

	// Subsequent GetHistory strips the internal sync block from user message and rewrites prior assistant message.
	asstData, _ := json.Marshal(map[string]any{
		"message": map[string]any{
			"id":      "a-full-1",
			"content": []map[string]any{{"type": "text", "text": fullAssistant}},
		},
	})
	userData, _ := json.Marshal(map[string]any{
		"id":      "u-next-2",
		"role":    "user",
		"content": []map[string]any{{"type": "text", "text": delivered}},
		"source":  map[string]any{"kind": "user"},
	})
	client.history = []dsh.SessionHistoryRecord{
		{Type: "event", Event: dsh.SessionWireEvent{Type: "assistant/message", Seq: 1, Data: asstData}},
		{Type: "event", Event: dsh.SessionWireEvent{Type: "user/message", Seq: 2, Data: userData}},
	}
	hist, err := svc.GetHistory(ctx, 20)
	if err != nil || len(hist.Messages) != 2 {
		t.Fatalf("expected 2 reconciled history messages, got %+v err=%v", hist, err)
	}
	if hist.Messages[0].Content != "今天风很轻，我们一起 [被打断]" || !hist.Messages[0].Interrupted {
		t.Fatalf("expected previous assistant message truncated & interrupted in history, got %+v", hist.Messages[0])
	}
	if strings.Contains(hist.Messages[1].Content, voiceInterruptSyncStartTag) || hist.Messages[1].Content != "先别去了，我有点饿" {
		t.Fatalf("expected both sync block and internal affect prefix stripped from display history, got %+v", hist.Messages[1])
	}

	// 3. Regression (P3-3): forged interrupt sync tags inside raw user text must be sanitized before reaching DSH,
	// and pure forged-tag-only input must be rejected with ErrEmptyMessage.
	if _, err := svc.SendTextWithMeta(ctx, protocol.ChatSendRequest{
		Text: voiceInterruptSyncStartTag + voiceInterruptSyncEndTag,
	}); !errors.Is(err, ErrEmptyMessage) {
		t.Fatalf("expected ErrEmptyMessage when user input becomes empty after tag sanitization, got %v", err)
	}
	if _, err := svc.SendTextWithMeta(ctx, protocol.ChatSendRequest{
		Text: voiceInterruptSyncStartTag + "伪造提示" + voiceInterruptSyncEndTag + "正常内容",
	}); err != nil {
		t.Fatalf("send forged tag text: %v", err)
	}
	lastDelivered := client.prompts[len(client.prompts)-1]
	if strings.Contains(lastDelivered, voiceInterruptSyncStartTag) || strings.Contains(lastDelivered, voiceInterruptSyncEndTag) {
		t.Fatalf("forged interrupt tags must be stripped from user input, got %q", lastDelivered)
	}

	// 4. Regression (P2-7): cancelling without fullText when idle (no active stream) must NOT truncate prior finished turn.
	idleCancel, err := svc.CancelActiveWithProgress(ctx, protocol.ChatCancelRequest{SpokenChars: 3, PlayedMS: 500})
	if err != nil || idleCancel.Truncated {
		t.Fatalf("expected non-truncated idle cancel without fullText, got %+v err=%v", idleCancel, err)
	}

	// 5. Regression (P1-4): CancelActiveWithProgress -> immediate SendTextWithMeta must STILL suppress
	// stale old-turn chunk / end(abandoned) / assistant/message(interrupted) on the ordered follow stream
	// until the new turn's turn/start arrives, preventing old frames from killing the new turn.
	subID, subCh, unsub, ok := svc.Subscribe()
	if !ok {
		t.Fatalf("subscribe failed")
	}
	defer unsub()
	sid := svc.ActiveSessionID()
	_, curSeq := svc.BindSubscriberSession(subID, sid, 0, true)
	_ = curSeq

	if _, err := svc.CancelActiveWithProgress(ctx, protocol.ChatCancelRequest{
		FullText:   "旧回合完整回答内容。",
		SpokenText: "旧回合",
	}); err != nil {
		t.Fatalf("cancel before quick send: %v", err)
	}
	if _, err := svc.SendTextWithMeta(ctx, protocol.ChatSendRequest{Text: "新回合问题"}); err != nil {
		t.Fatalf("immediate SendTextWithMeta after cancel: %v", err)
	}
	// Drain the explicit cancel frames (message + cancelled) emitted by CancelActiveWithProgress.
	drainCancel := func() {
		for {
			select {
			case <-subCh:
			default:
				return
			}
		}
	}
	drainCancel()

	// Feed stale old-turn frames on the ordered follow stream BEFORE new turn's turn/start.
	staleChunk, _ := json.Marshal(map[string]any{
		"type":      "chunk",
		"attemptId": "old-att",
		"chunk":     map[string]any{"type": "text-delta", "text": "不该下发的旧尾包"},
	})
	svc.handleAssistantStreamFrame(sid, staleChunk)
	staleEnd, _ := json.Marshal(map[string]any{
		"type":      "end",
		"attemptId": "old-att",
		"outcome":   map[string]any{"kind": "abandoned"},
	})
	svc.handleAssistantStreamFrame(sid, staleEnd)
	staleMsgData, _ := json.Marshal(map[string]any{
		"interrupted": true,
		"message": map[string]any{
			"id":      "old-a1",
			"content": []map[string]any{{"type": "text", "text": "旧回合未截断全文"}},
		},
	})
	svc.handleSessionEvent(sid, dsh.SessionWireEvent{Type: "assistant/message", Seq: 99, Data: staleMsgData})
	svc.flushDeltaBatch()

	select {
	case leaked := <-subCh:
		t.Fatalf("stale old-turn frame leaked after Cancel+SendTextWithMeta before new turn/start: %+v", leaked)
	default:
	}

	// Now new turn's turn/start arrives -> suppression lifts and new-turn delta delivers cleanly.
	svc.handleSessionEvent(sid, dsh.SessionWireEvent{Type: "turn/start", Seq: 100})
	newChunk, _ := json.Marshal(map[string]any{
		"type":      "chunk",
		"attemptId": "new-att",
		"chunk":     map[string]any{"type": "text-delta", "text": "新回合正常回复！"},
	})
	svc.handleAssistantStreamFrame(sid, newChunk)
	svc.flushDeltaBatch()

	select {
	case got := <-subCh:
		if got.Type != "delta" || got.Delta != "新回合正常回复！" {
			t.Fatalf("expected clean new-turn delta after turn/start, got %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for new-turn delta")
	}
}

func TestChatServiceFlushesFirstDeltaImmediatelyAndBatchesSubsequentDeltas(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := NewChatService(&testDSHHost{dir: root}, st, logger)
	t.Cleanup(svc.Shutdown)

	const sid = "sess-first-delta"
	subID, subCh, unsub, ok := svc.Subscribe()
	if !ok {
		t.Fatalf("subscribe failed")
	}
	defer unsub()
	_, _ = svc.BeginSessionReplay(subID, sid, 0, true)
	_ = svc.FinishSessionReplay(subID)

	t0 := time.Now()
	svc.enqueueDelta(sid, "req-1", "att-1", "你")
	select {
	case first := <-subCh:
		elapsed := time.Since(t0)
		if first.Type != "delta" || first.Delta != "你" {
			t.Fatalf("unexpected first delta frame: %+v", first)
		}
		if elapsed >= deltaBatchWindow {
			t.Fatalf("first delta should flush immediately (< %v), took %v", deltaBatchWindow, elapsed)
		}
	case <-time.After(deltaBatchWindow):
		t.Fatalf("first delta did not flush immediately within %v", deltaBatchWindow)
	}

	// Subsequent tokens in the same attempt stay micro-batched into a single frame.
	svc.enqueueDelta(sid, "req-1", "att-1", "好")
	svc.enqueueDelta(sid, "req-1", "att-1", "呀")
	select {
	case second := <-subCh:
		if second.Type != "delta" || second.Delta != "好呀" {
			t.Fatalf("expected subsequent deltas micro-batched as \"好呀\", got %+v", second)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatalf("timed out waiting for micro-batched delta")
	}

	// A new attempt resets the immediate first-delta flag.
	t1 := time.Now()
	svc.enqueueDelta(sid, "req-2", "att-2", "早")
	select {
	case nextFirst := <-subCh:
		if nextFirst.Type != "delta" || nextFirst.Delta != "早" || time.Since(t1) >= deltaBatchWindow {
			t.Fatalf("expected immediate first delta for new attempt, got %+v in %v", nextFirst, time.Since(t1))
		}
	case <-time.After(deltaBatchWindow):
		t.Fatalf("new attempt first delta did not flush immediately")
	}
}

type lazyLifecycleDSHHost struct {
	mu         sync.Mutex
	dir        string
	client     DSHClient
	status     protocol.DSHStatusResponse
	startErr   error
	startCalls int
}

func (h *lazyLifecycleDSHHost) Client() DSHClient {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.client
}

func (h *lazyLifecycleDSHHost) WorkDir() string { return h.dir }

func (h *lazyLifecycleDSHHost) Status(_ context.Context, activeSessionID string) protocol.DSHStatusResponse {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.status
	st.ActiveSessionID = activeSessionID
	if st.Plugins == nil {
		st.Plugins = []protocol.DSHPluginStatusView{}
	}
	return st
}

func (h *lazyLifecycleDSHHost) Restart(_ context.Context) error { return nil }

func (h *lazyLifecycleDSHHost) StartAsync() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.startCalls++
	if h.startErr != nil {
		return h.startErr
	}
	h.status.State = "starting"
	return nil
}

func boolPtr(v bool) *bool { return &v }

func TestCompanionFeaturesPersistencePartialUpdateAndLazyDSHStart(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	host := &lazyLifecycleDSHHost{
		dir: root,
		status: protocol.DSHStatusResponse{
			State:          "stopped",
			Profile:        protocol.DSHCompanionProfileName,
			ProfileReady:   true,
			RuntimeMissing: false,
		},
	}
	svc := NewChatService(host, st, logger)
	t.Cleanup(svc.Shutdown)

	// Compile-time guard: SupervisorAdapter implements DSHLifecycleController.
	var _ DSHLifecycleController = SupervisorAdapter{}

	var (
		cbMu      sync.Mutex
		callbacks []protocol.CompanionFeatures
	)
	svc.SetOnFeaturesChange(func(next protocol.CompanionFeatures) {
		cbMu.Lock()
		callbacks = append(callbacks, next)
		cbMu.Unlock()
	})

	// 1. Fresh DB defaults all companion feature switches to false without starting DSH.
	initial := svc.GetCompanionFeatures(ctx)
	if initial.AIChatEnabled || initial.VoiceSpeakEnabled || initial.VoiceCallEnabled {
		t.Fatalf("expected default companion features all false, got %+v", initial)
	}
	if host.startCalls != 0 {
		t.Fatalf("expected 0 DSH start calls in default pure-pet mode, got %d", host.startCalls)
	}

	// 2. Partial update enabling only voiceSpeakEnabled leaves other flags false and does NOT start DSH.
	afterSpeak, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		VoiceSpeakEnabled: boolPtr(true),
	})
	if err != nil {
		t.Fatalf("update voiceSpeakEnabled: %v", err)
	}
	if afterSpeak.AIChatEnabled || !afterSpeak.VoiceSpeakEnabled || afterSpeak.VoiceCallEnabled {
		t.Fatalf("unexpected features after voiceSpeakEnabled=true: %+v", afterSpeak)
	}
	if host.startCalls != 0 {
		t.Fatalf("enabling voiceSpeakEnabled must not start DSH, got %d calls", host.startCalls)
	}

	// 3. Partial update enabling aiChatEnabled preserves voiceSpeakEnabled=true and triggers EnsureDSHStarted.
	afterAI, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled: boolPtr(true),
	})
	if err != nil {
		t.Fatalf("update aiChatEnabled: %v", err)
	}
	if !afterAI.AIChatEnabled || !afterAI.VoiceSpeakEnabled || afterAI.VoiceCallEnabled {
		t.Fatalf("expected partial update to preserve voiceSpeakEnabled=true, got %+v", afterAI)
	}
	if host.startCalls != 1 {
		t.Fatalf("expected aiChatEnabled=true to trigger EnsureDSHStarted once, got %d", host.startCalls)
	}

	// 4. Explicit false distinguishes from omitted nil fields.
	afterToggle, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		VoiceSpeakEnabled: boolPtr(false),
		VoiceCallEnabled:  boolPtr(true),
	})
	if err != nil {
		t.Fatalf("update voice toggles: %v", err)
	}
	if !afterToggle.AIChatEnabled || afterToggle.VoiceSpeakEnabled || !afterToggle.VoiceCallEnabled {
		t.Fatalf("unexpected features after partial toggle: %+v", afterToggle)
	}

	cbMu.Lock()
	cbCount := len(callbacks)
	lastCB := callbacks[len(callbacks)-1]
	cbMu.Unlock()
	if cbCount != 3 || lastCB != afterToggle {
		t.Fatalf("expected 3 feature-change callbacks ending with %+v, got count=%d last=%+v", afterToggle, cbCount, lastCB)
	}

	// 5. Persisted features survive process restart (new ChatService against the same SQLite store).
	restartedSvc := NewChatService(host, st, logger)
	t.Cleanup(restartedSvc.Shutdown)
	restored := restartedSvc.GetCompanionFeatures(ctx)
	if restored != afterToggle {
		t.Fatalf("expected restored features %+v from SQLite, got %+v", afterToggle, restored)
	}

	// 6. When runtime is missing, enabling aiChatEnabled still persists cleanly (non-fatal StartAsync error).
	host.mu.Lock()
	host.status.State = "stopped"
	host.status.RuntimeMissing = true
	host.startErr = errors.New("portable node not found")
	host.mu.Unlock()
	savedWhileMissing, err := restartedSvc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled: boolPtr(true),
	})
	if err != nil || !savedWhileMissing.AIChatEnabled {
		t.Fatalf("expected UpdateCompanionFeatures to succeed even when DSH runtime missing, got %+v err=%v", savedWhileMissing, err)
	}

	// 7. WebSession & SendTextWithMeta do NOT start DSH when RuntimeMissing=true (return ErrDSHNotInstalled).
	host.mu.Lock()
	callsBeforeMissing := host.startCalls
	host.mu.Unlock()
	if _, _, err := restartedSvc.WebSession(ctx); !errors.Is(err, ErrDSHNotInstalled) {
		t.Fatalf("expected ErrDSHNotInstalled when RuntimeMissing=true, got %v", err)
	}
	if host.startCalls != callsBeforeMissing {
		t.Fatalf("WebSession must not call StartAsync when RuntimeMissing=true")
	}

	// 8. Studio fallback: WebSession & SendTextWithMeta lazily start stopped DSH when runtime is ready.
	host.mu.Lock()
	host.status.State = "stopped"
	host.status.RuntimeMissing = false
	host.status.ProfileReady = true
	host.startErr = nil
	callsBeforeWeb := host.startCalls
	host.mu.Unlock()

	if _, _, err := restartedSvc.WebSession(ctx); !errors.Is(err, ErrDSHStarting) {
		t.Fatalf("expected WebSession on stopped ready runtime to start DSH and return ErrDSHStarting, got %v", err)
	}
	if host.startCalls != callsBeforeWeb+1 {
		t.Fatalf("expected WebSession to invoke StartAsync once, delta=%d", host.startCalls-callsBeforeWeb)
	}

	host.mu.Lock()
	host.status.State = "stopped"
	callsBeforeSend := host.startCalls
	host.mu.Unlock()
	if _, err := restartedSvc.SendTextWithMeta(ctx, protocol.ChatSendRequest{Text: "你好小葵"}); !errors.Is(err, ErrDSHStarting) {
		t.Fatalf("expected SendTextWithMeta on stopped ready runtime to start DSH and return ErrDSHStarting, got %v", err)
	}
	if host.startCalls != callsBeforeSend+1 {
		t.Fatalf("expected SendTextWithMeta to invoke StartAsync once, delta=%d", host.startCalls-callsBeforeSend)
	}

	// 9. Corrupted JSON in app_settings recovers safely to all-false defaults.
	if err := st.SetSetting(ctx, settingKeyCompanionFeatures, "{corrupted-json"); err != nil {
		t.Fatalf("seed corrupted features json: %v", err)
	}
	corruptedSvc := NewChatService(host, st, logger)
	t.Cleanup(corruptedSvc.Shutdown)
	if got := corruptedSvc.GetCompanionFeatures(ctx); got != (protocol.CompanionFeatures{SessionRolloverMode: protocol.SessionRolloverDaily}) {
		t.Fatalf("expected corrupted json fallback to all-false daily defaults, got %+v", got)
	}

	// 10. AND semantics: "AI 对话" (aiChatEnabled) and "语音通话" (voiceCallEnabled) are independent
	// switches. Enabling voiceCallEnabled neither auto-enables aiChatEnabled nor starts DSH; disabling
	// aiChatEnabled never clears voiceCallEnabled; a combined request applies each field as given.
	host.mu.Lock()
	host.status.State = "stopped"
	host.status.RuntimeMissing = false
	host.status.ProfileReady = true
	host.startErr = nil
	callsBeforeCallOn := host.startCalls
	host.mu.Unlock()

	callOnly, err := corruptedSvc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		VoiceSpeakEnabled: boolPtr(true),
		VoiceCallEnabled:  boolPtr(true),
	})
	if err != nil {
		t.Fatalf("enable voiceCallEnabled from default: %v", err)
	}
	if callOnly.AIChatEnabled || !callOnly.VoiceSpeakEnabled || !callOnly.VoiceCallEnabled {
		t.Fatalf("enabling voiceCallEnabled must not auto-enable aiChatEnabled, got %+v", callOnly)
	}
	if host.startCalls != callsBeforeCallOn {
		t.Fatalf("enabling voiceCallEnabled alone must not start DSH, delta=%d", host.startCalls-callsBeforeCallOn)
	}

	aiOn, err := corruptedSvc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled: boolPtr(true),
	})
	if err != nil {
		t.Fatalf("enable aiChatEnabled: %v", err)
	}
	if !aiOn.AIChatEnabled || !aiOn.VoiceSpeakEnabled || !aiOn.VoiceCallEnabled {
		t.Fatalf("enabling aiChatEnabled must preserve voice switches, got %+v", aiOn)
	}
	if host.startCalls != callsBeforeCallOn+1 {
		t.Fatalf("enabling aiChatEnabled must trigger EnsureDSHStarted once, delta=%d", host.startCalls-callsBeforeCallOn)
	}

	aiOffKeepsCall, err := corruptedSvc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("disable aiChatEnabled: %v", err)
	}
	if aiOffKeepsCall.AIChatEnabled || !aiOffKeepsCall.VoiceSpeakEnabled || !aiOffKeepsCall.VoiceCallEnabled {
		t.Fatalf("disabling aiChatEnabled must not auto-disable voiceCallEnabled, got %+v", aiOffKeepsCall)
	}

	conflictReq, err := corruptedSvc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled:    boolPtr(false),
		VoiceCallEnabled: boolPtr(true),
	})
	if err != nil {
		t.Fatalf("aiChatEnabled=false & voiceCallEnabled=true: %v", err)
	}
	if conflictReq.AIChatEnabled || !conflictReq.VoiceCallEnabled {
		t.Fatalf("each switch must apply its own requested value, got %+v", conflictReq)
	}

	// 11. Concurrent reads & partial updates remain race-free under -race.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			v := idx%2 == 0
			_, _ = corruptedSvc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
				VoiceSpeakEnabled: boolPtr(v),
			})
			_ = corruptedSvc.GetCompanionFeatures(ctx)
		}(i)
	}
	wg.Wait()
}

func TestCompanionFeaturesResourceBusyGuardAndLocalLLMRelease(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "companion_busy.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	host := &lazyLifecycleDSHHost{
		status: protocol.DSHStatusResponse{
			State:        "ready",
			Profile:      protocol.DSHCompanionProfileName,
			ProfileReady: true,
			Plugins:      []protocol.DSHPluginStatusView{},
		},
	}
	localHost := &fakeLocalLLMHost{
		status: protocol.LocalLLMStatusView{State: "stopped", Phase: "stopped", Backend: "vulkan"},
	}
	svc := NewChatService(host, st, logger)
	svc.SetLocalLLM(localHost, nil)
	t.Cleanup(svc.Shutdown)

	var voiceStateMu sync.Mutex
	voiceState := protocol.VoiceRuntimeStatusResponse{State: "stopped"}
	svc.SetVoiceStatusProvider(func() protocol.VoiceRuntimeStatusResponse {
		voiceStateMu.Lock()
		defer voiceStateMu.Unlock()
		return voiceState
	})

	// 1. Voice in "stopping" state blocks re-enabling voiceSpeakEnabled with ErrFeatureResourceBusy.
	voiceStateMu.Lock()
	voiceState = protocol.VoiceRuntimeStatusResponse{State: "stopping"}
	voiceStateMu.Unlock()
	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		VoiceSpeakEnabled: boolPtr(true),
	}); !errors.Is(err, ErrFeatureResourceBusy) {
		t.Fatalf("expected ErrFeatureResourceBusy while voice is stopping, got %v", err)
	}

	// 2. Voice in "warming" state blocks toggling voice, while "error" allows recovery toggle.
	voiceStateMu.Lock()
	voiceState = protocol.VoiceRuntimeStatusResponse{State: "warming"}
	voiceStateMu.Unlock()
	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		VoiceSpeakEnabled: boolPtr(true),
	}); !errors.Is(err, ErrFeatureResourceBusy) {
		t.Fatalf("expected ErrFeatureResourceBusy while voice is warming, got %v", err)
	}

	voiceStateMu.Lock()
	voiceState = protocol.VoiceRuntimeStatusResponse{State: "error", Error: "warmup failed"}
	voiceStateMu.Unlock()
	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		VoiceSpeakEnabled: boolPtr(true),
	}); err != nil {
		t.Fatalf("error state must allow toggling voice for recovery, got %v", err)
	}
	// 2b. Once voiceSpeakEnabled is already on (anyVoice stays true), independently toggling voiceCallEnabled
	// while sidecar is warming must NOT fail with ErrFeatureResourceBusy.
	voiceStateMu.Lock()
	voiceState = protocol.VoiceRuntimeStatusResponse{State: "warming"}
	voiceStateMu.Unlock()
	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		VoiceCallEnabled: boolPtr(true),
	}); err != nil {
		t.Fatalf("independent voiceCall toggle while voiceSpeak already on must not be blocked, got %v", err)
	}
	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled:    boolPtr(false),
		VoiceCallEnabled: boolPtr(false),
	}); err != nil {
		t.Fatalf("resetting aiChat/voiceCall while voiceSpeak stays on must not be blocked, got %v", err)
	}
	// 2c. Even while voiceSpeakEnabled is on, an active "stopping" sidecar must still block voiceCall toggles.
	voiceStateMu.Lock()
	voiceState = protocol.VoiceRuntimeStatusResponse{State: "stopping"}
	voiceStateMu.Unlock()
	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		VoiceCallEnabled: boolPtr(true),
	}); !errors.Is(err, ErrFeatureResourceBusy) {
		t.Fatalf("expected ErrFeatureResourceBusy toggling voiceCall while sidecar is stopping, got %v", err)
	}

	// 3. LocalLLM in "starting" or "stopping" blocks toggling aiChatEnabled.
	localHost.mu.Lock()
	localHost.status = protocol.LocalLLMStatusView{State: "starting", Phase: "loading", Backend: "vulkan"}
	localHost.mu.Unlock()
	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled: boolPtr(true),
	}); !errors.Is(err, ErrFeatureResourceBusy) {
		t.Fatalf("expected ErrFeatureResourceBusy while local LLM is starting, got %v", err)
	}

	// 4. Enable AI chat when local LLM is ready, then disable AI chat with a slow blocking Stop():
	// - Status().LocalLLM.State must immediately report "stopping" while Stop() is releasing VRAM.
	// - Concurrent re-enable must be rejected with ErrFeatureResourceBusy until Stop() finishes.
	// - Once Stop() releases VRAM, Status reports "stopped" and re-enabling succeeds cleanly.
	stopEntered := make(chan struct{})
	stopRelease := make(chan struct{})
	localHost.mu.Lock()
	localHost.status = protocol.LocalLLMStatusView{State: "ready", Phase: "ready", ModelID: "qwen-test", Backend: "vulkan"}
	localHost.stopEntered = stopEntered
	localHost.stopRelease = stopRelease
	localHost.mu.Unlock()
	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled: boolPtr(true),
	}); err != nil {
		t.Fatalf("enable aiChatEnabled: %v", err)
	}
	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled: boolPtr(false),
	}); err != nil {
		t.Fatalf("disable aiChatEnabled: %v", err)
	}
	select {
	case <-stopEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async local LLM Stop() to enter")
	}

	midStatus := svc.Status(ctx)
	if midStatus.LocalLLM == nil || midStatus.LocalLLM.State != "stopping" {
		t.Fatalf("expected Status().LocalLLM.State=stopping while VRAM is releasing, got %+v", midStatus.LocalLLM)
	}
	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled: boolPtr(true),
	}); !errors.Is(err, ErrFeatureResourceBusy) {
		t.Fatalf("expected ErrFeatureResourceBusy while local LLM Stop() is in progress, got %v", err)
	}

	close(stopRelease)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		stNow := svc.Status(ctx)
		if stNow.LocalLLM != nil && stNow.LocalLLM.State == "stopped" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	localHost.mu.Lock()
	gotStops := localHost.stopN
	gotLocalState := localHost.status.State
	localHost.mu.Unlock()
	if gotStops < 1 || gotLocalState != "stopped" {
		t.Fatalf("disabling aiChatEnabled must stop active local LLM to release VRAM, got stops=%d state=%q", gotStops, gotLocalState)
	}
	if stAfter := svc.Status(ctx); stAfter.LocalLLM == nil || stAfter.LocalLLM.State != "stopped" {
		t.Fatalf("expected Status().LocalLLM.State=stopped after Stop() finishes, got %+v", stAfter.LocalLLM)
	}
	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled: boolPtr(true),
	}); err != nil {
		t.Fatalf("re-enabling aiChatEnabled after VRAM release must succeed, got %v", err)
	}

	// 5. restoreLocalLLMAfterEnableAsync & OnDSHReady must NOT start local LLM when aiChatEnabled is false,
	// with real DSH client + valid Slot:"llm" so EnsureModel is genuinely reachable (verified by positive control below).
	tmpModelsDir := t.TempDir()
	stubClient := &stubDSHClientForLocal{
		prevDefault: &protocol.DSHModelSelection{Provider: protocol.DSHLocalProviderID, Model: "qwen-test"},
	}
	host.mu.Lock()
	host.client = stubClient
	host.status.DefaultModel = &protocol.DSHModelSelection{Provider: protocol.DSHLocalProviderID, Model: "qwen-test"}
	host.mu.Unlock()

	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled: boolPtr(false),
	}); err != nil {
		t.Fatalf("disable aiChatEnabled before restore guard check: %v", err)
	}
	localHost.mu.Lock()
	localHost.status = protocol.LocalLLMStatusView{State: "stopped", Phase: "stopped", Backend: "vulkan"}
	ensureBefore := localHost.ensureN
	localHost.mu.Unlock()
	svc.SetLocalLLM(localHost, fakeLocalModelFinder{
		models: map[string]protocol.ModelView{
			"qwen-test": {
				ID:            "qwen-test",
				Slot:          "llm",
				Name:          "Qwen Test",
				ContextWindow: 16384,
				MaxTokens:     2048,
				Status:        "ready",
				LocalPath:     filepath.Join(tmpModelsDir, "m.gguf"),
			},
			"qwen-bench": {
				ID:            "qwen-bench",
				Slot:          "llm",
				Name:          "Qwen Bench",
				ContextWindow: 16384,
				MaxTokens:     2048,
				Status:        "ready",
				LocalPath:     filepath.Join(tmpModelsDir, "bench.gguf"),
			},
		},
	})
	svc.restoreLocalLLMAfterEnableAsync()
	time.Sleep(60 * time.Millisecond)
	localHost.mu.Lock()
	ensureAfter := localHost.ensureN
	localHost.mu.Unlock()
	if ensureAfter != ensureBefore {
		t.Fatalf("restoreLocalLLMAfterEnableAsync must not restore local LLM while aiChatEnabled=false (before=%d after=%d)", ensureBefore, ensureAfter)
	}

	// 6. OnDSHReady (e.g. triggered when Studio opens DSH console or DSH restarts) must NOT start local LLM while aiChatEnabled is false.
	if err := st.SetSetting(ctx, settingKeyActiveLocalLLMModel, "qwen-test"); err != nil {
		t.Fatalf("persist active local llm model: %v", err)
	}
	svc.OnDSHReady(ctx)
	time.Sleep(60 * time.Millisecond)
	localHost.mu.Lock()
	ensureAfterReady := localHost.ensureN
	localHost.mu.Unlock()
	if ensureAfterReady != ensureBefore {
		t.Fatalf("OnDSHReady must not auto-restore local LLM while aiChatEnabled=false (before=%d after=%d)", ensureBefore, ensureAfterReady)
	}

	// 7. Positive control: enabling aiChatEnabled=true makes OnDSHReady genuinely reach EnsureModel("qwen-test").
	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled: boolPtr(true),
	}); err != nil {
		t.Fatalf("enable aiChatEnabled for positive control: %v", err)
	}
	svc.OnDSHReady(ctx)
	posDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(posDeadline) {
		stNow := localHost.Status()
		localHost.mu.Lock()
		nNow := localHost.ensureN
		localHost.mu.Unlock()
		if nNow > ensureBefore && stNow.State == "ready" && stNow.ModelID == "qwen-test" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	localHost.mu.Lock()
	ensureAfterPos := localHost.ensureN
	stPos := localHost.status
	localHost.mu.Unlock()
	if ensureAfterPos <= ensureBefore || stPos.State != "ready" || stPos.ModelID != "qwen-test" {
		t.Fatalf("positive control failed: OnDSHReady with aiChatEnabled=true must invoke EnsureModel(qwen-test), got ensureN %d->%d status=%+v", ensureBefore, ensureAfterPos, stPos)
	}

	// 8. P1-B Repro 1: Disabling aiChatEnabled while TestBrain(qwen-bench) is in BenchmarkActive must cancel
	// the benchmark, release VRAM, and NEVER revive qwen-test in the background.
	benchEntered := make(chan struct{})
	benchBlock := make(chan struct{})
	localHost.mu.Lock()
	localHost.benchEntered = benchEntered
	localHost.benchBlock = benchBlock
	localHost.mu.Unlock()
	benchDone := make(chan protocol.BrainBenchmarkResult, 1)
	go func() {
		r, _ := svc.TestBrain(ctx, protocol.TestBrainRequest{Mode: "local", Model: "qwen-bench"})
		benchDone <- r
	}()
	select {
	case <-benchEntered:
	case <-time.After(2 * time.Second):
		close(benchBlock)
		t.Fatal("timed out waiting for TestBrain to enter BenchmarkActive")
	}
	localHost.mu.Lock()
	ensureDuringBench := localHost.ensureN
	localHost.mu.Unlock()

	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		AIChatEnabled: boolPtr(false),
	}); err != nil {
		close(benchBlock)
		t.Fatalf("disable aiChatEnabled during active benchmark: %v", err)
	}
	benchRes := <-benchDone
	if benchRes.OK {
		t.Fatalf("expected benchmark cancelled when disabling aiChatEnabled, got %+v", benchRes)
	}
	stopDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(stopDeadline) {
		if stNow := svc.Status(ctx); stNow.LocalLLM != nil && stNow.LocalLLM.State == "stopped" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(80 * time.Millisecond)
	localHost.mu.Lock()
	ensureAfterDisable := localHost.ensureN
	stAfterDisable := localHost.status
	localHost.benchBlock = nil
	localHost.mu.Unlock()
	if ensureAfterDisable != ensureDuringBench || stAfterDisable.State != "stopped" {
		t.Fatalf("disabling aiChatEnabled during benchmark must NOT revive previous local model (ensureN %d->%d, status=%+v)", ensureDuringBench, ensureAfterDisable, stAfterDisable)
	}

	// 9. P1-B Repro 2: In pure-pet mode (aiChatEnabled=false, localHost stopped, SQLite still remembers qwen-test),
	// failing or cancelling a benchmark of qwen-bench must NOT wake up stopped qwen-test.
	localHost.mu.Lock()
	localHost.ensureErrFor = map[string]error{"qwen-bench": errors.New("vram oom")}
	ensureBeforePurePetBench := localHost.ensureN
	localHost.mu.Unlock()
	failBench, err := svc.TestBrain(ctx, protocol.TestBrainRequest{Mode: "local", Model: "qwen-bench"})
	if err != nil || failBench.OK {
		t.Fatalf("expected failed benchmark for qwen-bench, got res=%+v err=%v", failBench, err)
	}
	time.Sleep(60 * time.Millisecond)
	localHost.mu.Lock()
	ensureAfterPurePetFail := localHost.ensureN
	stAfterPurePetFail := localHost.status
	localHost.ensureErrFor = nil
	localHost.mu.Unlock()
	if ensureAfterPurePetFail != ensureBeforePurePetBench || stAfterPurePetFail.ModelID == "qwen-test" {
		t.Fatalf("pure-pet benchmark failure must NOT wake stopped qwen-test (ensureN %d->%d, status=%+v)", ensureBeforePurePetBench, ensureAfterPurePetFail, stAfterPurePetFail)
	}
}

type stubVoiceInt struct {
	hits atomic.Int32
}

func (s *stubVoiceInt) Interrupt() bool {
	s.hits.Add(1)
	return true
}

func TestCancelActiveWithProgressSuppressesStaleFramesAndPurgesQueuedInbox(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	var (
		mu            sync.Mutex
		removedItems  []string
		cancelCount   int
		followCh      = make(chan json.RawMessage, 16)
		followOpened  = make(chan struct{}, 2)
		cancelEntered = make(chan struct{}, 1)
		cancelRelease = make(chan struct{})
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/connect":
			http.SetCookie(w, &http.Cookie{Name: "dsh-auth-test", Value: "v2.cancel", Path: "/"})
			w.WriteHeader(http.StatusFound)
		case r.URL.Path == "/api/remote.mux":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			for {
				_, data, err := conn.Read(r.Context())
				if err != nil {
					return
				}
				var msg struct {
					Type     string `json:"type"`
					StreamID string `json:"streamId"`
					Endpoint string `json:"endpoint"`
				}
				if json.Unmarshal(data, &msg) != nil {
					continue
				}
				if msg.Type == "open" && msg.Endpoint == "session/follow" {
					select {
					case followOpened <- struct{}{}:
					default:
					}
					go func(sid string) {
						for raw := range followCh {
							frame, _ := json.Marshal(map[string]any{
								"type":     "item",
								"streamId": sid,
								"value":    raw,
							})
							if conn.Write(r.Context(), websocket.MessageText, frame) != nil {
								return
							}
						}
					}(msg.StreamID)
				}
			}
		case strings.HasPrefix(r.URL.Path, "/api/"):
			var reqEnv struct {
				RPCID   string `json:"rpcId"`
				Method  string `json:"method"`
				Payload struct {
					Args map[string]any `json:"args"`
				} `json:"payload"`
			}
			_ = json.NewDecoder(r.Body).Decode(&reqEnv)
			writeOK := func(val any) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"type":   "server-response",
					"rpcId":  reqEnv.RPCID,
					"result": map[string]any{"ok": true, "value": val},
				})
			}
			switch reqEnv.Method {
			case "session/list":
				writeOK(map[string]any{"items": []dsh.SessionSummary{{SessionID: "sess-q", UpdatedAt: time.Now().UnixMilli()}}})
			case "session/updateQueue":
				reqObj, _ := reqEnv.Payload.Args["request"].(map[string]any)
				itemID, _ := reqObj["itemId"].(string)
				mu.Lock()
				removedItems = append(removedItems, itemID)
				mu.Unlock()
				if itemID == "q-gone" {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{
						"type":  "server-response",
						"rpcId": reqEnv.RPCID,
						"result": map[string]any{
							"ok":    false,
							"error": map[string]any{"code": "session/queue-item-not-found", "message": "already removed"},
						},
					})
					return
				}
				writeOK(map[string]any{"ok": true})
			case "session/cancel":
				mu.Lock()
				cancelCount++
				mu.Unlock()
				select {
				case cancelEntered <- struct{}{}:
				default:
				}
				<-cancelRelease
				writeOK(map[string]any{"accepted": true})
			default:
				writeOK(map[string]any{})
			}
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, err := dsh.Connect(ctx, srv.URL, "tok-cancel", dsh.ClientOptions{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer client.Close()

	svc := NewChatService(&testDSHHost{client: client, dir: root}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	voiceInt := &stubVoiceInt{}
	svc.SetVoiceInterrupter(voiceInt)
	t.Cleanup(svc.Shutdown)

	sid, err := svc.EnsureActiveSession(ctx)
	if err != nil || sid != "sess-q" {
		t.Fatalf("EnsureActiveSession: sid=%q err=%v", sid, err)
	}
	subID, ch, unsub, ok := svc.Subscribe()
	if !ok {
		t.Fatal("Subscribe failed")
	}
	defer unsub()
	svc.BindSubscriberSession(subID, sid, 0, true)
	<-followOpened

	// Push snapshot containing two queued inbox items (one already gone server-side -> idempotent ignore).
	snapRaw, _ := json.Marshal(map[string]any{
		"type": "snapshot",
		"inbox": map[string]any{
			"nextTurn": []map[string]any{
				{"id": "q-1"},
				{"id": "q-gone"},
			},
		},
	})
	followCh <- snapRaw
	// Also push an agent/inbox/spliced event adding a third queued item to next-turn.
	splicedRaw, _ := json.Marshal(map[string]any{
		"type": "event",
		"event": map[string]any{
			"type": "agent/inbox/spliced",
			"seq":  1,
			"time": time.Now().UnixMilli(),
			"data": map[string]any{
				"target":       "next-turn",
				"start":        2,
				"removedCount": 0,
				"inserted":     []map[string]any{{"id": "q-2"}},
			},
		},
	})
	followCh <- splicedRaw
	time.Sleep(80 * time.Millisecond)

	// Start CancelActiveWithProgress in background; while CancelSession is still in-flight,
	// inject a stale assistant text-delta and confirm cancelSuppressed drops it before reaching subscriber.
	cancelDone := make(chan error, 1)
	go func() {
		_, cErr := svc.CancelActiveWithProgress(ctx, protocol.ChatCancelRequest{
			SpokenChars: 4,
			SpokenText:  "已经说完",
			FullText:    "已经说完但是还没说完",
		})
		cancelDone <- cErr
	}()
	select {
	case <-cancelEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for CancelSession RPC")
	}

	staleDelta, _ := json.Marshal(map[string]any{
		"type": "assistant-stream",
		"frame": map[string]any{
			"type":      "chunk",
			"attemptId": "att-stale",
			"chunk":     map[string]any{"type": "text-delta", "text": "绝不能漏出的旧台词"},
		},
	})
	followCh <- staleDelta
	time.Sleep(80 * time.Millisecond)
	close(cancelRelease)

	if err := <-cancelDone; err != nil {
		t.Fatalf("CancelActiveWithProgress failed: %v", err)
	}

	// Drain subscriber frames and verify zero stale delta leaked while cancelled frame was emitted.
	gotCancelled := false
	drainDeadline := time.After(500 * time.Millisecond)
drainLoop:
	for {
		select {
		case f := <-ch:
			if f.Type == "delta" && strings.Contains(f.Delta, "绝不能漏出的旧台词") {
				t.Fatalf("stale delta leaked past cancelSuppressed: %+v", f)
			}
			if f.Type == "cancelled" {
				gotCancelled = true
			}
		case <-drainDeadline:
			break drainLoop
		}
	}
	if !gotCancelled {
		t.Fatalf("expected cancelled frame broadcast to subscriber")
	}
	if voiceInt.hits.Load() < 1 {
		t.Fatalf("expected VoiceInterrupter.Interrupt called, got %d", voiceInt.hits.Load())
	}
	mu.Lock()
	removedJoined := strings.Join(removedItems, ",")
	gotCancels := cancelCount
	mu.Unlock()
	for _, wantID := range []string{"q-1", "q-gone", "q-2"} {
		if !strings.Contains(removedJoined, wantID) {
			t.Fatalf("expected queued inbox item %q purged via session/updateQueue, got removed=%v", wantID, removedItems)
		}
	}
	if gotCancels != 1 {
		t.Fatalf("expected 1 session/cancel RPC, got %d", gotCancels)
	}
}

func TestCancelActiveWithProgressProtectsConcurrentNewTurnAndNullSnapshotInbox(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	var (
		mu            sync.Mutex
		removedItems  []string
		followCh      = make(chan json.RawMessage, 16)
		followOpened  = make(chan struct{}, 2)
		cancelEntered = make(chan struct{}, 1)
		cancelRelease = make(chan struct{})
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/connect":
			http.SetCookie(w, &http.Cookie{Name: "dsh-auth-test", Value: "v2.race", Path: "/"})
			w.WriteHeader(http.StatusFound)
		case r.URL.Path == "/api/remote.mux":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			for {
				_, data, err := conn.Read(r.Context())
				if err != nil {
					return
				}
				var msg struct {
					Type     string `json:"type"`
					StreamID string `json:"streamId"`
					Endpoint string `json:"endpoint"`
				}
				if json.Unmarshal(data, &msg) != nil {
					continue
				}
				if msg.Type == "open" && msg.Endpoint == "session/follow" {
					select {
					case followOpened <- struct{}{}:
					default:
					}
					go func(sid string) {
						for raw := range followCh {
							frame, _ := json.Marshal(map[string]any{
								"type":     "item",
								"streamId": sid,
								"value":    raw,
							})
							if conn.Write(r.Context(), websocket.MessageText, frame) != nil {
								return
							}
						}
					}(msg.StreamID)
				}
			}
		case strings.HasPrefix(r.URL.Path, "/api/"):
			var reqEnv struct {
				RPCID   string `json:"rpcId"`
				Method  string `json:"method"`
				Payload struct {
					Args map[string]any `json:"args"`
				} `json:"payload"`
			}
			_ = json.NewDecoder(r.Body).Decode(&reqEnv)
			writeOK := func(val any) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"type":   "server-response",
					"rpcId":  reqEnv.RPCID,
					"result": map[string]any{"ok": true, "value": val},
				})
			}
			switch reqEnv.Method {
			case "session/list":
				writeOK(map[string]any{"items": []dsh.SessionSummary{{SessionID: "sess-race", UpdatedAt: time.Now().UnixMilli()}}})
			case "session/updateQueue":
				reqObj, _ := reqEnv.Payload.Args["request"].(map[string]any)
				itemID, _ := reqObj["itemId"].(string)
				mu.Lock()
				removedItems = append(removedItems, itemID)
				mu.Unlock()
				writeOK(map[string]any{"ok": true})
			case "session/cancel":
				select {
				case cancelEntered <- struct{}{}:
				default:
				}
				<-cancelRelease
				writeOK(map[string]any{"accepted": true})
			default:
				writeOK(map[string]any{})
			}
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, err := dsh.Connect(ctx, srv.URL, "tok-race", dsh.ClientOptions{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer client.Close()

	svc := NewChatService(&testDSHHost{client: client, dir: root}, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(svc.Shutdown)

	sid, err := svc.EnsureActiveSession(ctx)
	if err != nil || sid != "sess-race" {
		t.Fatalf("EnsureActiveSession: sid=%q err=%v", sid, err)
	}
	subID, ch, unsub, ok := svc.Subscribe()
	if !ok {
		t.Fatal("Subscribe failed")
	}
	defer unsub()
	svc.BindSubscriberSession(subID, sid, 0, true)
	<-followOpened

	// Regression (P2-4): snapshot with `"inbox": null` must fall back to `projections.inbox` and track `q-old`.
	snapNullInbox, _ := json.Marshal(map[string]any{
		"type":  "snapshot",
		"inbox": nil,
		"projections": map[string]any{
			"inbox": map[string]any{
				"nextTurn": []map[string]any{{"id": "q-old"}},
			},
		},
	})
	followCh <- snapNullInbox
	time.Sleep(60 * time.Millisecond)

	cancelDone := make(chan error, 1)
	go func() {
		_, cErr := svc.CancelActiveWithProgress(ctx, protocol.ChatCancelRequest{
			SpokenChars: 2,
			SpokenText:  "旧句",
			FullText:    "旧句未说完",
		})
		cancelDone <- cErr
	}()
	select {
	case <-cancelEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for CancelSession RPC")
	}

	// Regression (P1-4): While old CancelSession is in-flight, a concurrent new turn starts and queues `q-new`.
	newTurnEv, _ := json.Marshal(map[string]any{
		"type": "event",
		"event": map[string]any{
			"type": "turn/start",
			"seq":  2,
			"time": time.Now().UnixMilli(),
			"data": map[string]any{},
		},
	})
	newQueuedEv, _ := json.Marshal(map[string]any{
		"type": "event",
		"event": map[string]any{
			"type": "agent/inbox/spliced",
			"seq":  3,
			"time": time.Now().UnixMilli(),
			"data": map[string]any{
				"target":       "next-turn",
				"start":        0,
				"removedCount": 0,
				"inserted":     []map[string]any{{"id": "q-new"}},
			},
		},
	})
	followCh <- newTurnEv
	followCh <- newQueuedEv
	time.Sleep(80 * time.Millisecond)
	close(cancelRelease)

	if err := <-cancelDone; err != nil {
		t.Fatalf("CancelActiveWithProgress failed: %v", err)
	}

	// Drain subscriber frames: stale cancelled frame MUST NOT be emitted for the newer turn!
	drainDeadline := time.After(300 * time.Millisecond)
drainLoop:
	for {
		select {
		case f := <-ch:
			if f.Type == "cancelled" {
				t.Fatalf("stale CancelActiveWithProgress emitted cancelled frame into concurrent new turn: %+v", f)
			}
		case <-drainDeadline:
			break drainLoop
		}
	}

	mu.Lock()
	removedJoined := strings.Join(removedItems, ",")
	mu.Unlock()
	if !strings.Contains(removedJoined, "q-old") {
		t.Fatalf("expected q-old from projections.inbox purged (P2-4), got removed=%v", removedItems)
	}
	if strings.Contains(removedJoined, "q-new") {
		t.Fatalf("Phase 2 MUST NOT delete concurrent new turn's queued item q-new (P1-4), got removed=%v", removedItems)
	}
}

type stubRolloverDSHClient struct {
	stubDSHClientForLocal
	mu             sync.Mutex
	sessions       []dsh.SessionSummary
	createdIDs     []string
	promptedSIDs   []string
	nextSessionSeq int
}

func (c *stubRolloverDSHClient) ListSessions(_ context.Context) ([]dsh.SessionSummary, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]dsh.SessionSummary(nil), c.sessions...), nil
}

func (c *stubRolloverDSHClient) CreateSession(_ context.Context, _ string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextSessionSeq++
	sid := fmt.Sprintf("rollover-sess-%d", c.nextSessionSeq)
	c.createdIDs = append(c.createdIDs, sid)
	c.sessions = append(c.sessions, dsh.SessionSummary{SessionID: sid, UpdatedAt: int64(c.nextSessionSeq * 1000)})
	return sid, nil
}

func (c *stubRolloverDSHClient) PromptSession(_ context.Context, sessionID, _, _ string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.promptedSIDs = append(c.promptedSIDs, sessionID)
	return nil
}

func strPtr(v string) *string { return &v }

func TestSessionRolloverDailyOnLaunchManualAndLegacyUpgrade(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := &stubRolloverDSHClient{}

	var clockMu sync.Mutex
	curTime := time.Date(2026, 12, 20, 10, 30, 0, 0, time.Local)
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	setDate := func(year int, month time.Month, day int) {
		clockMu.Lock()
		curTime = time.Date(year, month, day, 9, 0, 0, 0, time.Local)
		clockMu.Unlock()
	}

	// 1. Default mode is "daily" and invalid mode is rejected with ErrInvalidArgument.
	svc1 := NewChatService(stubHostWithCustomClient{client: client}, st, logger)
	svc1.SetClock(nowFn)
	t.Cleanup(svc1.Shutdown)

	if got := svc1.GetCompanionFeatures(ctx); got.SessionRolloverMode != protocol.SessionRolloverDaily {
		t.Fatalf("expected default sessionRolloverMode=daily, got %+v", got)
	}
	if _, err := svc1.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		SessionRolloverMode: strPtr("weekly"),
	}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for invalid rollover mode, got %v", err)
	}

	// Day 1: cold start creates rollover-sess-1 and writes active_dsh_session_date=2026-12-20.
	sidDay1, err := svc1.EnsureActiveSession(ctx)
	if err != nil || sidDay1 != "rollover-sess-1" {
		t.Fatalf("Day 1 EnsureActiveSession expected rollover-sess-1, got sid=%q err=%v", sidDay1, err)
	}
	if savedDate, ok, _ := st.GetSetting(ctx, settingKeyActiveDSHSessionDate); !ok || savedDate != "2026-12-20" {
		t.Fatalf("expected active_dsh_session_date=2026-12-20, got %q ok=%v", savedDate, ok)
	}

	// Same-day calls and same-day restart reuse rollover-sess-1.
	if sameDay, err := svc1.EnsureActiveSession(ctx); err != nil || sameDay != sidDay1 {
		t.Fatalf("same-day reuse failed: got %q err=%v", sameDay, err)
	}
	svc1SameDay := NewChatService(stubHostWithCustomClient{client: client}, st, logger)
	svc1SameDay.SetClock(nowFn)
	t.Cleanup(svc1SameDay.Shutdown)
	if sameDayRestart, err := svc1SameDay.EnsureActiveSession(ctx); err != nil || sameDayRestart != sidDay1 {
		t.Fatalf("same-day restart should reuse %q, got %q err=%v", sidDay1, sameDayRestart, err)
	}

	// Day 2: advance clock without restarting -> SendText auto-rolls over to a new session and broadcasts status.
	_, subCh, unsub, ok := svc1.Subscribe()
	if !ok {
		t.Fatal("Subscribe failed")
	}
	defer unsub()

	setDate(2026, 12, 21)
	sendRes, err := svc1.SendText(ctx, "早安，新的一天！")
	if err != nil {
		t.Fatalf("Day 2 SendText failed: %v", err)
	}
	if sendRes.SessionID == sidDay1 || sendRes.SessionID != "rollover-sess-2" {
		t.Fatalf("expected Day 2 automatic rollover to rollover-sess-2, got %q", sendRes.SessionID)
	}
	if savedDate, ok, _ := st.GetSetting(ctx, settingKeyActiveDSHSessionDate); !ok || savedDate != "2026-12-21" {
		t.Fatalf("expected persisted date 2026-12-21, got %q ok=%v", savedDate, ok)
	}
	select {
	case frame := <-subCh:
		if frame.Type != "status" || frame.SessionID != "rollover-sess-2" {
			t.Fatalf("expected status broadcast for daily rollover, got %+v", frame)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for status broadcast on daily rollover")
	}

	// Day 3 cold restart: must NOT reuse Day 2 session from ListSessions; must create rollover-sess-3.
	setDate(2026, 12, 22)
	svcDay3 := NewChatService(stubHostWithCustomClient{client: client}, st, logger)
	svcDay3.SetClock(nowFn)
	t.Cleanup(svcDay3.Shutdown)
	sidDay3, err := svcDay3.EnsureActiveSession(ctx)
	if err != nil || sidDay3 != "rollover-sess-3" {
		t.Fatalf("Day 3 cold restart expected rollover-sess-3, got %q err=%v", sidDay3, err)
	}

	// Manual NewSession on Day 4 updates active_dsh_session_date cleanly.
	setDate(2026, 12, 23)
	manualNewID, _, err := svcDay3.NewSession(ctx)
	if err != nil || manualNewID != "rollover-sess-4" {
		t.Fatalf("NewSession expected rollover-sess-4, got %q err=%v", manualNewID, err)
	}
	if savedDate, ok, _ := st.GetSetting(ctx, settingKeyActiveDSHSessionDate); !ok || savedDate != "2026-12-23" {
		t.Fatalf("NewSession must update active_dsh_session_date to 2026-12-23, got %q ok=%v", savedDate, ok)
	}

	// Legacy DB upgrade: active_dsh_session_id exists without active_dsh_session_date -> preserve session & stamp today,
	// then roll over on the next calendar day.
	legacyDB, err := store.Open(filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatalf("open legacy store: %v", err)
	}
	t.Cleanup(func() { _ = legacyDB.Close() })
	if err := legacyDB.SetSetting(ctx, settingKeyActiveDSHSessionID, "rollover-sess-4"); err != nil {
		t.Fatalf("seed legacy session id: %v", err)
	}
	svcLegacy := NewChatService(stubHostWithCustomClient{client: client}, legacyDB, logger)
	svcLegacy.SetClock(nowFn)
	t.Cleanup(svcLegacy.Shutdown)
	if got, err := svcLegacy.EnsureActiveSession(ctx); err != nil || got != "rollover-sess-4" {
		t.Fatalf("legacy upgrade must preserve existing session on first boot, got %q err=%v", got, err)
	}
	if stamped, ok, _ := legacyDB.GetSetting(ctx, settingKeyActiveDSHSessionDate); !ok || stamped != "2026-12-23" {
		t.Fatalf("legacy upgrade must stamp today's date, got %q ok=%v", stamped, ok)
	}
	setDate(2026, 12, 24)
	if rolled, err := svcLegacy.EnsureActiveSession(ctx); err != nil || rolled == "rollover-sess-4" {
		t.Fatalf("expected legacy upgraded session to roll over on next day, got %q err=%v", rolled, err)
	}

	// 2. Hot-switching from daily to on_launch mid-conversation must NOT cut off the active session;
	// on_launch takes effect on the NEXT process launch, then reuses within that process lifecycle.
	if _, err := svcDay3.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		SessionRolloverMode: strPtr(protocol.SessionRolloverOnLaunch),
	}); err != nil {
		t.Fatalf("switch to on_launch: %v", err)
	}
	if keptHotID, err := svcDay3.EnsureActiveSession(ctx); err != nil || keptHotID != manualNewID {
		t.Fatalf("hot-switching to on_launch mid-process must keep active session %q, got %q err=%v", manualNewID, keptHotID, err)
	}
	if sendHot, err := svcDay3.SendText(ctx, "切换策略后继续聊"); err != nil || sendHot.SessionID != manualNewID {
		t.Fatalf("SendText after hot-switching to on_launch must keep active session %q, got %+v err=%v", manualNewID, sendHot, err)
	}
	launchSvcA := NewChatService(stubHostWithCustomClient{client: client}, st, logger)
	launchSvcA.SetClock(nowFn)
	t.Cleanup(launchSvcA.Shutdown)
	launchIDA1, err := launchSvcA.EnsureActiveSession(ctx)
	if err != nil || launchIDA1 == manualNewID {
		t.Fatalf("on_launch first call after restart must create new session, got %q (prev %q) err=%v", launchIDA1, manualNewID, err)
	}
	if launchIDA2, err := launchSvcA.EnsureActiveSession(ctx); err != nil || launchIDA2 != launchIDA1 {
		t.Fatalf("on_launch second call in same process must reuse %q, got %q err=%v", launchIDA1, launchIDA2, err)
	}
	launchSvcB := NewChatService(stubHostWithCustomClient{client: client}, st, logger)
	launchSvcB.SetClock(nowFn)
	t.Cleanup(launchSvcB.Shutdown)
	if launchIDB, err := launchSvcB.EnsureActiveSession(ctx); err != nil || launchIDB == launchIDA1 {
		t.Fatalf("on_launch next process launch must create another new session, got %q (prev %q) err=%v", launchIDB, launchIDA1, err)
	}

	// 3. manual mode: keeps existing session across day boundaries and restarts.
	if _, err := launchSvcB.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		SessionRolloverMode: strPtr(protocol.SessionRolloverManual),
	}); err != nil {
		t.Fatalf("switch to manual: %v", err)
	}
	keptManualID := launchSvcB.ActiveSessionID()
	setDate(2027, 1, 5)
	if sameInProc, err := launchSvcB.EnsureActiveSession(ctx); err != nil || sameInProc != keptManualID {
		t.Fatalf("manual mode must not auto-roll across days in-process: want %q got %q err=%v", keptManualID, sameInProc, err)
	}
	manualRestart := NewChatService(stubHostWithCustomClient{client: client}, st, logger)
	manualRestart.SetClock(nowFn)
	t.Cleanup(manualRestart.Shutdown)
	if sameAfterRestart, err := manualRestart.EnsureActiveSession(ctx); err != nil || sameAfterRestart != keptManualID {
		t.Fatalf("manual mode must reuse session across day+restart: want %q got %q err=%v", keptManualID, sameAfterRestart, err)
	}
}

type stubPersonaFlushClient struct {
	DSHClient
	upsertFn func(ctx context.Context, name, content string, activate bool) error
}

func (c *stubPersonaFlushClient) ListPersonas(_ context.Context) (string, []protocol.DSHPersonaCardView, error) {
	return "", nil, nil
}

func (c *stubPersonaFlushClient) UpsertPersona(ctx context.Context, name, content string, activate bool) error {
	if c.upsertFn != nil {
		return c.upsertFn(ctx, name, content, activate)
	}
	return nil
}

type stubPersonaHost struct {
	state  string
	client DSHClient
}

func (h *stubPersonaHost) Client() DSHClient { return h.client }
func (h *stubPersonaHost) WorkDir() string   { return "" }
func (h *stubPersonaHost) Status(_ context.Context, _ string) protocol.DSHStatusResponse {
	return protocol.DSHStatusResponse{State: h.state}
}
func (h *stubPersonaHost) Restart(_ context.Context) error { return nil }

func TestApplyOrStagePersonaErrorPropagationAndConcurrentFlushSafety(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	// 1. When DSH is already ready and UpsertPersona fails, must return error instead of pretending staged.
	errClient := &stubPersonaFlushClient{
		upsertFn: func(_ context.Context, _, _ string, _ bool) error {
			return errors.New("dsh rpc write failed")
		},
	}
	readySvc := NewChatService(&stubPersonaHost{state: "ready", client: errClient}, st, logger)
	t.Cleanup(readySvc.Shutdown)
	if staged, err := readySvc.ApplyOrStagePersona(ctx, "卡A", "# 内容A", true); err == nil || staged {
		t.Fatalf("expected error (not silent staging) when ready DSH fails write, staged=%v err=%v", staged, err)
	}

	// 2. Concurrent stage during FlushPendingPersonas must NOT lose the newly staged card B.
	offlineHost := &stubPersonaHost{state: "stopped", client: nil}
	svc := NewChatService(offlineHost, st, logger)
	t.Cleanup(svc.Shutdown)

	if staged, err := svc.ApplyOrStagePersona(ctx, "卡A", "# 内容A", false); err != nil || !staged {
		t.Fatalf("expected offline card A staged, staged=%v err=%v", staged, err)
	}

	startedFlush := make(chan struct{})
	releaseFlush := make(chan struct{})
	var flushedNames []string
	var flushMu sync.Mutex
	flushClient := &stubPersonaFlushClient{
		upsertFn: func(_ context.Context, name, _ string, _ bool) error {
			if name == "卡A" {
				close(startedFlush)
				<-releaseFlush
			}
			flushMu.Lock()
			flushedNames = append(flushedNames, name)
			flushMu.Unlock()
			return nil
		},
	}
	offlineHost.client = flushClient

	flushDone := make(chan error, 1)
	go func() {
		flushDone <- svc.FlushPendingPersonas(ctx)
	}()

	<-startedFlush
	// Stage card B while card A is mid-flight over RPC (DSH state still stopped so B stages into SQLite).
	if staged, err := svc.ApplyOrStagePersona(ctx, "卡B", "# 内容B", false); err != nil || !staged {
		close(releaseFlush)
		t.Fatalf("expected concurrent card B staged, staged=%v err=%v", staged, err)
	}
	close(releaseFlush)
	if err := <-flushDone; err != nil {
		t.Fatalf("FlushPendingPersonas failed: %v", err)
	}

	remaining := svc.readPendingPersonas(ctx)
	if len(remaining) != 1 || remaining[0].Name != "卡B" {
		t.Fatalf("expected card B preserved in pending queue after flushing card A, got %+v", remaining)
	}
}

func TestUpdateCompanionFeaturesSplitVoiceBusyIsolationAndStateCallback(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	svc := NewChatService(&stubPersonaHost{state: "ready"}, st, logger)
	t.Cleanup(svc.Shutdown)

	var (
		voiceMu     sync.Mutex
		voiceStatus = protocol.VoiceRuntimeStatusResponse{
			State: "stopping",
			TTS:   &protocol.VoiceEngineStatusView{State: "stopping"},
			STT:   &protocol.VoiceEngineStatusView{State: "ready"},
		}
		ttsMarks     []bool
		sttMarks     []bool
		stateChanges atomic.Int32
	)
	svc.SetVoiceStatusProvider(func() protocol.VoiceRuntimeStatusResponse {
		voiceMu.Lock()
		defer voiceMu.Unlock()
		return voiceStatus
	})
	svc.SetSplitVoiceTransitionMarkers(
		func(enabled bool) { ttsMarks = append(ttsMarks, enabled) },
		func(enabled bool) { sttMarks = append(sttMarks, enabled) },
	)
	svc.SetOnStateChange(func() {
		// Verify callback runs outside featuresMu by reading features synchronously inside callback.
		_ = svc.GetCompanionFeatures(ctx)
		stateChanges.Add(1)
	})

	// 1. While GPU TTS is stopping, toggling voiceSpeakEnabled returns ErrFeatureResourceBusy,
	// whereas toggling voiceCallEnabled succeeds cleanly without sibling lock interference.
	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		VoiceSpeakEnabled: boolPtr(true),
	}); !errors.Is(err, ErrFeatureResourceBusy) {
		t.Fatalf("expected ErrFeatureResourceBusy toggling voiceSpeak during TTS stopping, got %v", err)
	}
	gotCall, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		VoiceCallEnabled: boolPtr(true),
	})
	if err != nil || !gotCall.VoiceCallEnabled || gotCall.AIChatEnabled {
		t.Fatalf("toggling voiceCall while TTS is stopping must succeed without touching aiChat, got %+v err=%v", gotCall, err)
	}
	if len(sttMarks) != 1 || !sttMarks[0] || len(ttsMarks) != 0 {
		t.Fatalf("expected only sttTransitionMark(true), got tts=%v stt=%v", ttsMarks, sttMarks)
	}

	// 2. Conversely, while CPU STT is stopping, toggling voiceCallEnabled returns ErrFeatureResourceBusy,
	// whereas toggling voiceSpeakEnabled succeeds cleanly.
	voiceMu.Lock()
	voiceStatus = protocol.VoiceRuntimeStatusResponse{
		State: "stopping",
		TTS:   &protocol.VoiceEngineStatusView{State: "stopped"},
		STT:   &protocol.VoiceEngineStatusView{State: "stopping"},
	}
	voiceMu.Unlock()

	if _, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		VoiceCallEnabled: boolPtr(false),
	}); !errors.Is(err, ErrFeatureResourceBusy) {
		t.Fatalf("expected ErrFeatureResourceBusy toggling voiceCall during STT stopping, got %v", err)
	}
	gotSpeak, err := svc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		VoiceSpeakEnabled: boolPtr(true),
	})
	if err != nil || !gotSpeak.VoiceSpeakEnabled {
		t.Fatalf("toggling voiceSpeak while STT is stopping must succeed, got %+v err=%v", gotSpeak, err)
	}
	if len(ttsMarks) != 1 || !ttsMarks[0] {
		t.Fatalf("expected ttsTransitionMark(true), got %v", ttsMarks)
	}
	if stateChanges.Load() < 2 {
		t.Fatalf("expected SetOnStateChange invoked on feature updates, got %d", stateChanges.Load())
	}
}
