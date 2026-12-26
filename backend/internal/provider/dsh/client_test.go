package dsh

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"muxiaokui-companion/internal/protocol"
)

func TestClientConnectAuthRPCAndMuxFollowStream(t *testing.T) {
	const (
		launchToken      = "secret-launch-token-123"
		cookieName       = "dsh-auth-test"
		cookieVal        = "signed-owner-cookie"
		browserCookieVal = "v1.signed-browser-cookie"
	)

	var (
		mu             sync.Mutex
		savedCreds     = map[string]string{}
		savedPersona   = ""
		lastMutateOps  []SettingsPathOp
		streamCanceled = make(chan string, 1)
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/connect":
			if r.URL.Query().Get("token") != launchToken {
				http.Error(w, "invalid token", http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: cookieVal, Path: "/"})
			w.Header().Set("Location", "./api/remote.mux")
			w.WriteHeader(http.StatusFound)
			return
		case r.URL.Path == "/":
			if r.URL.Query().Get("token") != launchToken {
				http.Error(w, "invalid token", http.StatusUnauthorized)
				return
			}
			if r.Header.Get("Cookie") != "" {
				http.Error(w, "unexpected cookie on browser token exchange", http.StatusBadRequest)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: browserCookieVal, Path: "/", MaxAge: 86400, HttpOnly: true})
			w.Header().Set("Location", "./")
			w.WriteHeader(http.StatusSeeOther)
			return


		case r.URL.Path == "/api/remote.mux":
			if !strings.Contains(r.Header.Get("Cookie"), cookieName+"="+cookieVal) {
				http.Error(w, "missing cookie", http.StatusUnauthorized)
				return
			}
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
					itemFrame, _ := json.Marshal(map[string]any{
						"type":     "item",
						"streamId": msg.StreamID,
						"value": map[string]any{
							"type": "assistant-stream",
							"frame": map[string]any{
								"type":      "chunk",
								"attemptId": "att-1",
								"chunk": map[string]any{
									"type": "text-delta",
									"text": "小葵收到啦",
								},
							},
						},
					})
					_ = conn.Write(r.Context(), websocket.MessageText, itemFrame)
				} else if msg.Type == "cancel" {
					select {
					case streamCanceled <- msg.StreamID:
					default:
					}
					endFrame, _ := json.Marshal(map[string]any{
						"type":     "end",
						"streamId": msg.StreamID,
					})
					_ = conn.Write(r.Context(), websocket.MessageText, endFrame)
				}
			}

		case strings.HasPrefix(r.URL.Path, "/api/"):
			if !strings.Contains(r.Header.Get("Cookie"), cookieName+"="+cookieVal) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			var reqEnv rpcRequestEnvelope
			if err := json.NewDecoder(r.Body).Decode(&reqEnv); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			writeOK := func(val any) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"type":  "server-response",
					"rpcId": reqEnv.RPCID,
					"result": map[string]any{
						"ok":    true,
						"value": val,
					},
				})
			}
			writeErr := func(code, msg string) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"type":  "server-response",
					"rpcId": reqEnv.RPCID,
					"result": map[string]any{
						"ok": false,
						"error": map[string]any{
							"code":    code,
							"message": msg,
						},
					},
				})
			}

			switch reqEnv.Method {
			case "llm/listConfigurableProviders":
				writeOK([]map[string]any{
					{
						"provider":       "deepseek",
						"displayName":    "DeepSeek",
						"settingsNs":     "llm-pi-ai",
						"settingsPath":   []string{"providers", "deepseek"},
						"declared":       false,
						"defaultBaseURL": "https://api.deepseek.com/v1",
						"nativeAuth": map[string]any{
							"env":   []string{"DEEPSEEK_API_KEY"},
							"oauth": false,
						},
					},
					{
						"provider":     "deepseek-account",
						"displayName":  "DeepSeek Account",
						"settingsNs":   "llm-deepseek-account",
						"settingsPath": []string{},
					},
				})
			case "models/catalog":
				writeOK(map[string]any{
					"default":           map[string]string{"provider": "deepseek", "model": "deepseek-chat"},
					"routableProviders": []string{"deepseek", "deepseek-account"},
					"groups": []map[string]any{
						{
							"id":   "deepseek",
							"name": "DeepSeek",
							"models": []map[string]any{
								{"id": "deepseek-chat", "name": "DeepSeek Chat"},
							},
						},
						{
							"id":   "deepseek-account",
							"name": "deepseek",
							"models": []map[string]any{
								{"id": "deepseek-flash", "name": "DeepSeek Flash"},
							},
						},
					},
				})
			case "settings/describe":
				mu.Lock()
				personaVal := savedPersona
				mu.Unlock()
				cards := map[string]any{}
				if personaVal != "" {
					cards[protocol.DSHDefaultPersonaName] = personaVal
				}
				writeOK(map[string]any{
					"writable":    true,
					"hasDocument": true,
					"namespaces": []map[string]any{
						{
							"ns":       "llm-pi-ai",
							"revision": 1,
							"value": map[string]any{
								"providers": map[string]any{
									"deepseek": map[string]any{
										"apiKeyEnv": "DEEPSEEK_API_KEY",
									},
								},
							},
						},
						{
							"ns":       "soul-md",
							"revision": 2,
							"value": map[string]any{
								"active": protocol.DSHDefaultPersonaName,
								"cards":  cards,
							},
						},
					},
				})
			case "credentials/describe":
				rawRefs, _ := json.Marshal(reqEnv.Payload.Args["refs"])
				var refs []string
				_ = json.Unmarshal(rawRefs, &refs)
				mu.Lock()
				// Match real DSH CredentialsController.describe wire format: JSON object map keyed by ref name.
				infos := make(map[string]map[string]any, len(refs))
				for _, ref := range refs {
					_, ok := savedCreds[ref]
					infos[ref] = map[string]any{
						"configured": ok,
						"writable":   true,
					}
				}
				mu.Unlock()
				writeOK(infos)
			case "credentials/set":
				ref, _ := reqEnv.Payload.Args["ref"].(string)
				val, _ := reqEnv.Payload.Args["value"].(string)
				mu.Lock()
				savedCreds[ref] = val
				mu.Unlock()
				writeOK(map[string]any{"configured": true})
			case "settings/mutate":
				rawOps, _ := json.Marshal(reqEnv.Payload.Args["ops"])
				mu.Lock()
				_ = json.Unmarshal(rawOps, &lastMutateOps)
				mu.Unlock()
				writeOK(map[string]any{"ns": reqEnv.Payload.Args["ns"], "revision": 3, "value": map[string]any{}})
			case "settings/update":
				patch, _ := reqEnv.Payload.Args["patch"].(map[string]any)
				if cards, ok := patch["cards"].(map[string]any); ok {
					if content, ok := cards[protocol.DSHDefaultPersonaName].(string); ok {
						mu.Lock()
						savedPersona = content
						mu.Unlock()
					}
				}
				// Verify soul-md memory disabledCards guard is always written.
				mem, _ := patch["memory"].(map[string]any)
				disabledRaw, _ := json.Marshal(mem["disabledCards"])
				if !strings.Contains(string(disabledRaw), protocol.DSHDefaultPersonaName) {
					writeErr("settings/rejected", "missing memory.disabledCards guard")
					return
				}
				writeOK(map[string]any{"ns": "soul-md", "revision": 4, "value": patch})
			case "llm/discoverModels":
				writeErr("llm/model-discovery-rejected", "invalid draft key")
			default:
				writeErr("gateway/method-unavailable", "unknown method "+reqEnv.Method)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := Connect(ctx, srv.URL, launchToken, ClientOptions{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	// 1. SaveProvider writes write-only credential + settings/mutate and reflects HasAPIKey=true without leaking plaintext.
	if err := client.SaveProvider(ctx, "deepseek", protocol.UpdateDSHProviderRequest{
		APIKey:  "sk-secret-key-999",
		BaseURL: "https://api.deepseek.com/v1",
	}); err != nil {
		t.Fatalf("SaveProvider failed: %v", err)
	}
	snap, err := client.GetProvidersSnapshot(ctx)
	if err != nil {
		t.Fatalf("GetProvidersSnapshot failed: %v", err)
	}
	if !snap.Ready || len(snap.Providers) != 1 || !snap.Providers[0].HasAPIKey {
		t.Fatalf("expected deepseek provider with HasAPIKey=true, got %+v", snap)
	}
	if len(snap.ModelGroups) != 1 || snap.ModelGroups[0].ID != "deepseek" {
		t.Fatalf("expected deepseek-account filtered out of modelGroups, got %+v", snap.ModelGroups)
	}
	snapJSON, _ := json.Marshal(snap)
	if strings.Contains(string(snapJSON), "sk-secret-key-999") {
		t.Fatalf("plaintext API key leaked into provider snapshot!")
	}
	mu.Lock()
	if len(lastMutateOps) != 1 || lastMutateOps[0].Op != "set" {
		t.Fatalf("expected 1 settings/mutate set op, got %+v", lastMutateOps)
	}
	mu.Unlock()

	// 2. EnsureDefaultPersona seeds soul-md card with memory.disabledCards guard (the fake DSH rejects a write without it).
	if err := client.EnsureDefaultPersona(ctx); err != nil {
		t.Fatalf("EnsureDefaultPersona failed: %v", err)
	}
	desc, err := client.DescribeSettings(ctx)
	if err != nil {
		t.Fatalf("DescribeSettings after seeding: %v", err)
	}
	seeded := false
	for _, ns := range desc.Namespaces {
		if ns.Ns == "soul-md" && strings.Contains(string(ns.Value), "沐小葵") {
			seeded = true
		}
	}
	if !seeded {
		t.Fatalf("expected seeded Mu Xiaokui persona card in soul-md, got %+v", desc.Namespaces)
	}

	// WebSession exchanges the launch token at GET /?token=... for an independent v1 browser session cookie
	// (distinct from /connect's single-socket v2 API Peer cookie, and never exposing the launch token).
	webBase, webCookies, err := client.WebSession(ctx)
	if err != nil {
		t.Fatalf("WebSession failed: %v", err)
	}
	if webBase != srv.URL || len(webCookies) != 1 || webCookies[0].Name != cookieName || webCookies[0].Value != browserCookieVal {
		t.Fatalf("unexpected web session base=%q cookies=%+v", webBase, webCookies)
	}
	if webCookies[0].Value == cookieVal {
		t.Fatal("WebSession must mint a browser cookie via GET /?token=, not reuse /connect's API Peer cookie")
	}
	if strings.Contains(webBase, launchToken) {
		t.Fatal("web session URL must not embed the launch token")
	}

	// 3. Structured RPCError propagation on rejected discoverModels.
	_, err = client.DiscoverModels(ctx, protocol.DiscoverDSHModelsRequest{BaseURL: "https://bad.local"})
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != "llm/model-discovery-rejected" {
		t.Fatalf("expected structured RPCError llm/model-discovery-rejected, got %v", err)
	}

	// 4. /api/remote.mux session/follow stream + explicit cancel.
	stream, err := client.FollowSession(ctx, "sess-1")
	if err != nil {
		t.Fatalf("FollowSession failed: %v", err)
	}
	select {
	case frame := <-stream.Events():
		if frame.Type != "item" || !strings.Contains(string(frame.Value), "小葵收到啦") {
			t.Fatalf("unexpected follow frame: %+v", frame)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for follow frame")
	}
	if err := stream.Cancel(ctx); err != nil {
		t.Fatalf("stream.Cancel failed: %v", err)
	}
	select {
	case <-streamCanceled:
	case <-time.After(2 * time.Second):
		t.Fatalf("server never observed stream cancel frame")
	}
}

func TestClientWebSessionRejectsClosedClientAndRedactsToken(t *testing.T) {
	const launchToken = "VerySecretLaunchTok_987"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/connect":
			http.SetCookie(w, &http.Cookie{Name: "dsh-auth-test", Value: "v2.api-cookie", Path: "/"})
			w.WriteHeader(http.StatusFound)
		case "/api/remote.mux":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			for {
				if _, _, err := conn.Read(r.Context()); err != nil {
					return
				}
			}
		case "/":
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := Connect(ctx, srv.URL, launchToken, ClientOptions{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}

	if _, _, err := client.WebSession(ctx); err == nil {
		t.Fatal("expected WebSession to fail when DSH returns 401")
	} else if strings.Contains(err.Error(), launchToken) {
		t.Fatalf("WebSession error leaked launch token: %v", err)
	}

	// Transport-level *url.Error includes the full request URL (?token=...); verify SanitizeSensitiveText redacts it.
	canceledCtx, cancelNow := context.WithCancel(ctx)
	cancelNow()
	if _, _, err := client.WebSession(canceledCtx); err == nil {
		t.Fatal("expected WebSession to fail on canceled context")
	} else if strings.Contains(err.Error(), launchToken) || !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected transport error to redact launch token with [REDACTED], got: %v", err)
	}

	_ = client.Close()
	if _, _, err := client.WebSession(ctx); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("expected ErrNotConnected after Close, got %v", err)
	}
}

func TestExtractLaunchURLAndRedactSensitiveToken(t *testing.T) {
	line := "dsh web: http://127.0.0.1:41234/?token=SuperSecretTok_99"
	baseURL, tok, ok := extractLaunchURL(line)
	if !ok || baseURL != "http://127.0.0.1:41234" || tok != "SuperSecretTok_99" {
		t.Fatalf("unexpected extractLaunchURL result: ok=%v base=%q tok=%q", ok, baseURL, tok)
	}
	redacted := redactSensitiveURL(line + " Authorization: Bearer sk-12345 https://user:pass@example.com api_key=abc")
	for _, secret := range []string{"SuperSecretTok_99", "sk-12345", "user:pass", "abc"} {
		if strings.Contains(redacted, secret) {
			t.Fatalf("secret %q leaked after sanitization: %q", secret, redacted)
		}
	}
}

func TestStreamHandleConcurrentDeliverCloseAndTerminalDelivery(t *testing.T) {
	// Verify saturated buffer still delivers terminal error frame (drop-oldest) and concurrent close never panics.
	h := &StreamHandle{
		id: "s-stress",
		ch: make(chan StreamFrame, 2),
	}
	h.deliver(StreamFrame{Type: "item", Value: json.RawMessage(`1`)}, false)
	h.deliver(StreamFrame{Type: "item", Value: json.RawMessage(`2`)}, false)
	h.deliver(StreamFrame{Type: "error", Error: &RPCError{Code: "test/err", Message: "boom"}}, true)

	var frames []StreamFrame
	for f := range h.Events() {
		frames = append(frames, f)
	}
	if len(frames) == 0 || frames[len(frames)-1].Type != "error" {
		t.Fatalf("expected terminal error frame delivered on saturated queue, got %+v", frames)
	}

	// Concurrent deliver + closeChan must never panic (send-on-closed / double-close guard).
	h2 := &StreamHandle{id: "s-race", ch: make(chan StreamFrame, 4)}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				h2.deliver(StreamFrame{Type: "item"}, false)
			}
		}()
	}
	wg.Add(2)
	go func() { defer wg.Done(); h2.closeChan() }()
	go func() { defer wg.Done(); h2.closeChan() }()
	wg.Wait()
}

func TestSupervisorWaitReadyReturnsImmediatelyWhenStopped(t *testing.T) {
	sup := NewSupervisor(SupervisorConfig{
		RuntimeDir: t.TempDir(),
		DSHHome:    t.TempDir(),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer sup.Shutdown()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	err := sup.WaitReady(ctx)
	if err == nil || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("expected WaitReady to fail immediately on stopped supervisor, err=%v elapsed=%v", err, time.Since(start))
	}
}

func TestProviderSnapshotJSONNeverSerializesNilSlices(t *testing.T) {
	launchToken := "tok-nil-slice-check"
	var lastUpdatePatch map[string]any
	var lastMutateArgs map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeOK := func(val any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"type":  "server-response",
				"rpcId": "rpc-nil-check",
				"result": map[string]any{
					"ok":    true,
					"value": val,
				},
			})
		}
		switch r.URL.Path {
		case "/connect":
			http.SetCookie(w, &http.Cookie{Name: "dsh_session", Value: "signed-v2"})
			w.WriteHeader(http.StatusOK)
		case "/api/remote.mux":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "bye")
			for {
				if _, _, err := conn.Read(r.Context()); err != nil {
					return
				}
			}
		case "/api/llm/listConfigurableProviders":
			// Built-in provider with no catalog models and empty settingsPath reproduces Go nil-slice -> JSON null.
			writeOK([]ConfigurableProvider{
				{
					Provider:       "unconfigured-vendor",
					DisplayName:    "Unconfigured Vendor",
					SettingsNs:     "llm-pi-ai",
					SettingsPath:   nil,
					Declared:       false,
					DefaultBaseURL: "https://api.example.com/v1",
				},
				{
					Provider:     "deepseek-official",
					DisplayName:  "DeepSeek API",
					SettingsNs:   "llm-deepseek-api-key",
					SettingsPath: []string{},
					Declared:     false,
				},
			})
		case "/api/settings/describe":
			writeOK(SettingsDescribeValue{
				Writable: true,
				Namespaces: []SettingsNamespaceView{
					{
						Ns: "llm-pi-ai",
						Value: json.RawMessage(`{
							"providers": {
								"empty-custom": {
									"displayName": "Empty Custom",
									"models": [{"id": ""}]
								}
							}
						}`),
					},
					{
						Ns:    "llm-deepseek-api-key",
						Value: json.RawMessage(`{"apiKeyEnv":"DEEPSEEK_API_KEY","maxTokens":256000}`),
					},
				},
			})
		case "/api/models/catalog":
			writeOK(ModelCatalogValue{
				Default: protocol.DSHModelSelection{Provider: "deepseek-account", Model: "deepseek-flash"},
				Groups: []ModelProviderGroup{
					{ID: "deepseek-account", Name: "deepseek", Models: []ModelCatalogModel{{ID: "deepseek-flash", Name: "Flash"}}},
					{ID: "deepseek-official", Name: "DeepSeek API", Models: []ModelCatalogModel{{ID: "deepseek-flash", Name: "DeepSeek-V4.1-Flash"}}},
					{ID: "empty-group", Name: "Empty Group", Models: nil},
				},
			})
		case "/api/credentials/describe":
			writeOK(map[string]any{})
		case "/api/credentials/set":
			writeOK(map[string]any{"configured": true})
		case "/api/settings/update":
			var reqEnv rpcRequestEnvelope
			_ = json.NewDecoder(r.Body).Decode(&reqEnv)
			lastUpdatePatch, _ = reqEnv.Payload.Args["patch"].(map[string]any)
			writeOK(map[string]any{"ns": "llm-deepseek-api-key", "revision": 2, "value": lastUpdatePatch})
		case "/api/settings/mutate":
			var reqEnv rpcRequestEnvelope
			_ = json.NewDecoder(r.Body).Decode(&reqEnv)
			lastMutateArgs = reqEnv.Payload.Args
			writeOK(map[string]any{"ns": "llm-deepseek-api-key", "revision": 3, "value": map[string]any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := Connect(ctx, srv.URL, launchToken, ClientOptions{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer func() { _ = client.Close() }()

	snap, err := client.GetProvidersSnapshot(ctx)
	if err != nil {
		t.Fatalf("GetProvidersSnapshot failed: %v", err)
	}
	if len(snap.Providers) != 3 {
		t.Fatalf("expected 3 providers (unconfigured-vendor, deepseek-official, empty-custom), got %d: %+v", len(snap.Providers), snap.Providers)
	}
	if snap.DefaultModel != nil {
		t.Fatalf("expected deepseek-account default filtered out to nil, got %+v", snap.DefaultModel)
	}
	if len(snap.ModelGroups) != 2 || snap.ModelGroups[0].ID != "deepseek-official" || snap.ModelGroups[1].ID != "empty-group" {
		t.Fatalf("expected deepseek-account group filtered out while keeping deepseek-official and empty-group, got %+v", snap.ModelGroups)
	}
	// DiscoverModels on single-provider llm-deepseek namespace must read live ModelCatalog without calling llm/discoverModels.
	dsModels, err := client.DiscoverModels(ctx, protocol.DiscoverDSHModelsRequest{
		SettingsNs: "llm-deepseek",
		Provider:   "deepseek-official",
	})
	if err != nil || len(dsModels) != 1 || dsModels[0].ID != "deepseek-flash" {
		t.Fatalf("expected DiscoverModels(llm-deepseek) to return catalog models, got %+v err=%v", dsModels, err)
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	body := string(raw)
	for _, forbidden := range []string{`"models":null`, `"settingsPath":null`, `"providers":null`, `"modelGroups":null`} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("snapshot JSON must serialize empty slices as [] rather than null; found %s in %s", forbidden, body)
		}
	}
	for _, required := range []string{`"models":[]`, `"settingsPath":[]`, `"id":"unconfigured-vendor"`, `"id":"empty-custom"`, `"apiKeyEnv":"DEEPSEEK_API_KEY"`} {
		if !strings.Contains(body, required) {
			t.Fatalf("expected %s in snapshot JSON: %s", required, body)
		}
	}

	// Saving llm-deepseek-api-key (empty settingsPath) must NOT send displayName or unsupported modalities.
	if err := client.SaveProvider(ctx, "deepseek-official", protocol.UpdateDSHProviderRequest{
		DisplayName: "DeepSeek API",
		APIKey:      "sk-test-deepseek",
		Models: []protocol.DSHModelEntry{
			{ID: "deepseek-chat", Name: "DeepSeek Chat", Input: []string{"text", "image", "audio", "video"}},
		},
	}); err != nil {
		t.Fatalf("SaveProvider deepseek-official failed: %v", err)
	}
	if _, hasDisplay := lastUpdatePatch["displayName"]; hasDisplay {
		t.Fatalf("llm-deepseek-api-key patch must not include displayName: %+v", lastUpdatePatch)
	}
	if lastUpdatePatch["apiKeyEnv"] != "DEEPSEEK_API_KEY" {
		t.Fatalf("expected DEEPSEEK_API_KEY, got %+v", lastUpdatePatch)
	}
	patchJSON, _ := json.Marshal(lastUpdatePatch)
	if strings.Contains(string(patchJSON), "audio") || strings.Contains(string(patchJSON), "video") {
		t.Fatalf("unsupported modalities must be stripped before saving: %s", string(patchJSON))
	}

	// Clearing models on single-provider built-in namespace (empty settingsPath) must invoke settings/mutate unset ["models"].
	lastMutateArgs = nil
	if err := client.SaveProvider(ctx, "deepseek-official", protocol.UpdateDSHProviderRequest{
		ClearModels: true,
	}); err != nil {
		t.Fatalf("SaveProvider deepseek-official clearModels failed: %v", err)
	}
	mutateJSON, _ := json.Marshal(lastMutateArgs)
	if !strings.Contains(string(mutateJSON), `"op":"unset"`) || !strings.Contains(string(mutateJSON), `"models"`) {
		t.Fatalf("expected settings/mutate unset models for deepseek-official, got %s", string(mutateJSON))
	}
}

func TestGetProvidersSnapshotRunsMetadataRPCsConcurrentlyAndReadDSHVersion(t *testing.T) {
	var (
		active atomic.Int32
		peak   atomic.Int32
	)
	recordConcurrency := func() func() {
		cur := active.Add(1)
		for {
			prev := peak.Load()
			if cur <= prev || peak.CompareAndSwap(prev, cur) {
				break
			}
		}
		return func() { active.Add(-1) }
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/connect":
			http.SetCookie(w, &http.Cookie{Name: "dsh-auth-test", Value: "v2.parallel", Path: "/"})
			w.WriteHeader(http.StatusFound)
		case "/api/remote.mux":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			for {
				if _, _, err := conn.Read(r.Context()); err != nil {
					return
				}
			}
		case "/api/llm/listConfigurableProviders":
			done := recordConcurrency()
			defer done()
			time.Sleep(120 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"1","result":{"ok":true,"value":[]}}`))
		case "/api/settings/describe":
			done := recordConcurrency()
			defer done()
			time.Sleep(120 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"2","result":{"ok":true,"value":{"writable":true,"hasDocument":true,"namespaces":[]}}}`))
		case "/api/models/catalog":
			done := recordConcurrency()
			defer done()
			time.Sleep(120 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"3","result":{"ok":true,"value":{"default":{},"routableProviders":[],"groups":[]}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := Connect(ctx, srv.URL, "tok-par", ClientOptions{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close()

	snap, err := client.GetProvidersSnapshot(ctx)
	if err != nil || !snap.Ready {
		t.Fatalf("GetProvidersSnapshot failed: snap=%+v err=%v", snap, err)
	}
	if got := peak.Load(); got < 3 {
		t.Fatalf("expected all 3 metadata RPCs to run in parallel (peak >= 3), got peak=%d", got)
	}

	// Verify readDSHPackageVersion parses package.json cleanly without spawning a subprocess.
	rtDir := t.TempDir()
	pkgPath := filepath.Join(rtDir, "dsh", "node_modules", "@deepseek-ai", "dsh", "package.json")
	if err := os.MkdirAll(filepath.Dir(pkgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pkgPath, []byte(`{"name":"@deepseek-ai/dsh","version":"0.3.0-rc.3"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if ver := readDSHPackageVersion(rtDir); ver != "0.3.0-rc.3" {
		t.Fatalf("readDSHPackageVersion = %q, want 0.3.0-rc.3", ver)
	}
}

func TestGetProvidersSnapshotCancelsSiblingsFailFastOnError(t *testing.T) {
	var canceled atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/connect":
			http.SetCookie(w, &http.Cookie{Name: "dsh-auth-test", Value: "v2.ff", Path: "/"})
			w.WriteHeader(http.StatusFound)
		case "/api/remote.mux":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			for {
				if _, _, err := conn.Read(r.Context()); err != nil {
					return
				}
			}
		case "/api/llm/listConfigurableProviders":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"1","result":{"ok":false,"error":{"code":"boom","message":"immediate failure"}}}`))
		case "/api/settings/describe", "/api/models/catalog":
			select {
			case <-r.Context().Done():
				canceled.Add(1)
			case <-time.After(3 * time.Second):
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"2","result":{"ok":true,"value":{}}}`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := Connect(ctx, srv.URL, "tok-ff", ClientOptions{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close()

	t0 := time.Now()
	_, err = client.GetProvidersSnapshot(ctx)
	elapsed := time.Since(t0)
	if err == nil {
		t.Fatalf("expected error from GetProvidersSnapshot")
	}
	if elapsed > 1*time.Second {
		t.Fatalf("GetProvidersSnapshot did not fail-fast cancel sibling RPCs: elapsed=%v", elapsed)
	}
}

func TestClientRemoveQueueItemAndPersonaUpgradeMatrix(t *testing.T) {
	var (
		mu              sync.Mutex
		activeCard      = protocol.DSHDefaultPersonaName
		cards           = map[string]any{}
		updateCount     int
		lastQueueReq    map[string]any
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/connect":
			http.SetCookie(w, &http.Cookie{Name: "dsh-auth-test", Value: "v2.persona", Path: "/"})
			w.WriteHeader(http.StatusFound)
		case "/api/remote.mux":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			for {
				if _, _, err := conn.Read(r.Context()); err != nil {
					return
				}
			}
		case "/api/session/updateQueue":
			var reqEnv rpcRequestEnvelope
			_ = json.NewDecoder(r.Body).Decode(&reqEnv)
			mu.Lock()
			lastQueueReq, _ = reqEnv.Payload.Args["request"].(map[string]any)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"q1","result":{"ok":true,"value":{}}}`))
		case "/api/settings/describe":
			mu.Lock()
			cardsCopy := make(map[string]any, len(cards))
			for k, v := range cards {
				cardsCopy[k] = v
			}
			act := activeCard
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"type":  "server-response",
				"rpcId": "d1",
				"result": map[string]any{
					"ok": true,
					"value": map[string]any{
						"writable":    true,
						"hasDocument": true,
						"namespaces": []map[string]any{
							{
								"ns":       "soul-md",
								"revision": 1,
								"value": map[string]any{
									"active": act,
									"cards":  cardsCopy,
								},
							},
						},
					},
				},
			})
		case "/api/settings/update":
			var reqEnv rpcRequestEnvelope
			_ = json.NewDecoder(r.Body).Decode(&reqEnv)
			patch, _ := reqEnv.Payload.Args["patch"].(map[string]any)
			mu.Lock()
			updateCount++
			if patchCards, ok := patch["cards"].(map[string]any); ok {
				for k, v := range patchCards {
					cards[k] = v
				}
			}
			if a, ok := patch["active"].(string); ok && a != "" {
				activeCard = a
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"u1","result":{"ok":true,"value":{}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := Connect(ctx, srv.URL, "tok-matrix", ClientOptions{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close()

	// 1. RemoveQueueItem sends exact session/updateQueue remove payload.
	if err := client.RemoveQueueItem(ctx, "sess-42", "item-9"); err != nil {
		t.Fatalf("RemoveQueueItem failed: %v", err)
	}
	mu.Lock()
	rawQ, _ := json.Marshal(lastQueueReq)
	mu.Unlock()
	if !strings.Contains(string(rawQ), `"sessionId":"sess-42"`) || !strings.Contains(string(rawQ), `"itemId":"item-9"`) || !strings.Contains(string(rawQ), `"kind":"remove"`) {
		t.Fatalf("unexpected session/updateQueue payload: %s", string(rawQ))
	}

	// 2. Both v1 and v2 legacy default persona cards are automatically upgraded to the latest built-in prompt.
	for _, legacyCard := range []string{legacyDefaultMuXiaokuiPersonaMD, legacyOralDefaultMuXiaokuiPersonaMD} {
		mu.Lock()
		cards[protocol.DSHDefaultPersonaName] = legacyCard
		updateCount = 0
		mu.Unlock()
		if err := client.EnsureDefaultPersona(ctx); err != nil {
			t.Fatalf("EnsureDefaultPersona legacy upgrade failed: %v", err)
		}
		mu.Lock()
		if updateCount != 1 || cards[protocol.DSHDefaultPersonaName] != strings.TrimSpace(DefaultMuXiaokuiPersonaMD) {
			t.Fatalf("expected legacy default card upgraded once, count=%d card=%v", updateCount, cards[protocol.DSHDefaultPersonaName])
		}
		mu.Unlock()
	}

	// 3. Re-running on already upgraded card is a no-op (0 writes).
	if err := client.EnsureDefaultPersona(ctx); err != nil {
		t.Fatalf("EnsureDefaultPersona idempotent failed: %v", err)
	}
	mu.Lock()
	if updateCount != 1 {
		t.Fatalf("expected 0 extra updates on current default card, got %d", updateCount)
	}
	// 4. User-customized default card is never overwritten.
	cards[protocol.DSHDefaultPersonaName] = "# 用户自己写的人设\n请勿覆盖"
	mu.Unlock()
	if err := client.EnsureDefaultPersona(ctx); err != nil {
		t.Fatalf("EnsureDefaultPersona custom default failed: %v", err)
	}
	mu.Lock()
	if updateCount != 1 || cards[protocol.DSHDefaultPersonaName] != "# 用户自己写的人设\n请勿覆盖" {
		t.Fatalf("user-customized default card was overwritten: count=%d card=%v", updateCount, cards[protocol.DSHDefaultPersonaName])
	}
	// 5. Active non-default user persona card is never hijacked even if default card is legacy/missing.
	delete(cards, protocol.DSHDefaultPersonaName)
	activeCard = "my-other-persona"
	cards["my-other-persona"] = "# 另一位角色\n正常生效中"
	mu.Unlock()
	if err := client.EnsureDefaultPersona(ctx); err != nil {
		t.Fatalf("EnsureDefaultPersona non-default active failed: %v", err)
	}
	mu.Lock()
	if updateCount != 1 || activeCard != "my-other-persona" {
		t.Fatalf("non-default active persona was hijacked: count=%d active=%q", updateCount, activeCard)
	}
	mu.Unlock()
}

func TestUpsertPersonaFailClosedOnDescribeErrorAndPreservesOtherCards(t *testing.T) {
	var (
		mu             sync.Mutex
		failDescribe   atomic.Bool
		updateCalled   atomic.Int32
		lastMemoryKeys map[string]any
		storedCards    = map[string]any{"已有角色": "# 已有正文"}
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/connect":
			http.SetCookie(w, &http.Cookie{Name: "dsh-auth-test", Value: "v2.upsert", Path: "/"})
			w.WriteHeader(http.StatusFound)
		case "/api/remote.mux":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			for {
				if _, _, err := conn.Read(r.Context()); err != nil {
					return
				}
			}
		case "/api/settings/describe":
			w.Header().Set("Content-Type", "application/json")
			if failDescribe.Load() {
				_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"d1","result":{"ok":false,"error":{"code":"io","message":"describe failed"}}}`))
				return
			}
			mu.Lock()
			cardsCopy := make(map[string]any, len(storedCards))
			for k, v := range storedCards {
				cardsCopy[k] = v
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"type":  "server-response",
				"rpcId": "d1",
				"result": map[string]any{
					"ok": true,
					"value": map[string]any{
						"writable":    true,
						"hasDocument": true,
						"namespaces": []map[string]any{
							{
								"ns":       "soul-md",
								"revision": 1,
								"value": map[string]any{
									"active": "已有角色",
									"cards":  cardsCopy,
									"memory": map[string]any{
										"disabledCards": []string{"已有角色"},
										"extraFlag":     true,
									},
								},
							},
						},
					},
				},
			})
		case "/api/settings/update":
			var reqEnv rpcRequestEnvelope
			_ = json.NewDecoder(r.Body).Decode(&reqEnv)
			patch, _ := reqEnv.Payload.Args["patch"].(map[string]any)
			updateCalled.Add(1)
			mu.Lock()
			if patchCards, ok := patch["cards"].(map[string]any); ok {
				storedCards = patchCards
			}
			if mem, ok := patch["memory"].(map[string]any); ok {
				lastMemoryKeys = mem
			}
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"type":"server-response","rpcId":"u1","result":{"ok":true,"value":{}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := Connect(ctx, srv.URL, "tok-upsert", ClientOptions{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer client.Close()

	// 1. DescribeSettings failure must fail-closed without calling UpdateSettings.
	failDescribe.Store(true)
	if err := client.UpsertPersona(ctx, "新角色", "# 新正文", false); err == nil {
		t.Fatal("expected UpsertPersona to fail when DescribeSettings fails")
	}
	if got := updateCalled.Load(); got != 0 {
		t.Fatalf("expected 0 UpdateSettings calls on DescribeSettings error, got %d", got)
	}

	// 2. Normal upsert must preserve existing cards and unknown memory keys.
	failDescribe.Store(false)
	if err := client.UpsertPersona(ctx, "新角色", "# 新正文", false); err != nil {
		t.Fatalf("UpsertPersona failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if storedCards["已有角色"] != "# 已有正文" || storedCards["新角色"] != "# 新正文" {
		t.Fatalf("existing card not preserved during upsert: %+v", storedCards)
	}
	if extra, ok := lastMemoryKeys["extraFlag"].(bool); !ok || !extra {
		t.Fatalf("expected extra memory key preserved, got %+v", lastMemoryKeys)
	}
}
