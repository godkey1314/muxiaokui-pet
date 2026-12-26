package dsh

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"muxiaokui-companion/internal/protocol"
)

func TestValidateModelReasoningEffortsMatrix(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{name: "absent keeps inherited capability", raw: ""},
		{name: "null clears override", raw: "null"},
		{name: "false declares non-reasoning model", raw: "false"},
		{name: "level map", raw: `{"low":"low","medium":"medium","high":"high"}`},
		{name: "off may be null", raw: `{"off":null,"low":"low"}`},
		{name: "off may name a wire value", raw: `{"off":"none","high":"high"}`},
		{name: "custom wire spelling", raw: `{"high":"max","max":"max"}`},
		{name: "reject true", raw: "true", wantErr: "只能为 false 或档位映射"},
		{name: "reject string", raw: `"high"`, wantErr: "必须为 false 或档位映射对象"},
		{name: "reject array", raw: `["low"]`, wantErr: "必须为 false 或档位映射对象"},
		{name: "reject empty object", raw: `{}`, wantErr: "至少需要声明一个 Off 以外的档位"},
		{name: "reject off-only map", raw: `{"off":null}`, wantErr: "至少需要声明一个 Off 以外的档位"},
		{name: "reject unknown level", raw: `{"turbo":"turbo"}`, wantErr: "未知档位"},
		{name: "reject null non-off level", raw: `{"high":null}`, wantErr: "必须填写 API 参数值"},
		{name: "reject empty wire value", raw: `{"high":""}`, wantErr: "不能为空"},
		{name: "whitespace wire follows DSH length check", raw: `{"high":"  "}`},
		{name: "reject non-string wire value", raw: `{"high":3}`, wantErr: "必须是字符串"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var raw json.RawMessage
			if tc.raw != "" {
				raw = json.RawMessage(tc.raw)
			}
			err := ValidateModelReasoningEfforts("m1", raw)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("want nil error, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestBuildWireModelEntriesKeepsUneditedFieldsAndThreeStateReasoning(t *testing.T) {
	existing := []map[string]any{
		{
			"id":               "m1",
			"name":             "Old Name",
			"contextWindow":    131072,
			"maxTokens":        8192,
			"compat":           map[string]any{"thinkingFormat": "deepseek"},
			"reasoningEfforts": map[string]any{"low": "low", "high": "high"},
		},
		{"id": "m2", "reasoningEfforts": false},
	}

	// 1) Absent reasoningEfforts keeps the stored value; compat survives the rewrite.
	out, err := buildWireModelEntries([]protocol.DSHModelEntry{
		{ID: "m1", Name: "New Name", ContextWindow: 131072, MaxTokens: 8192, Input: []string{"text", "image"}},
	}, existing, true)
	if err != nil {
		t.Fatalf("build keep: %v", err)
	}
	if len(out) != 1 || out[0]["name"] != "New Name" || out[0]["contextWindow"] != 131072 || out[0]["maxTokens"] != 8192 {
		t.Fatalf("edited fields not overlaid: %+v", out)
	}
	if _, ok := out[0]["compat"]; !ok {
		t.Fatalf("compat must survive rewrite: %+v", out[0])
	}
	rawKeep, _ := json.Marshal(out[0]["reasoningEfforts"])
	if string(rawKeep) != `{"high":"high","low":"low"}` {
		t.Fatalf("stored reasoningEfforts must survive absent request field: %s", rawKeep)
	}

	// 1b) Zero contextWindow/maxTokens remove the stored override; unedited fields survive.
	outClear, err := buildWireModelEntries([]protocol.DSHModelEntry{{ID: "m1"}}, existing, true)
	if err != nil {
		t.Fatalf("build clear limits: %v", err)
	}
	if _, ok := outClear[0]["contextWindow"]; ok {
		t.Fatalf("zero contextWindow must remove the stored override: %+v", outClear[0])
	}
	if _, ok := outClear[0]["maxTokens"]; ok {
		t.Fatalf("zero maxTokens must remove the stored override: %+v", outClear[0])
	}
	if _, ok := outClear[0]["compat"]; !ok {
		t.Fatalf("compat must survive clearing limits: %+v", outClear[0])
	}
	if outClear[0]["name"] != "Old Name" {
		t.Fatalf("empty request name keeps the stored name: %+v", outClear[0])
	}

	// 2) Object value overwrites the stored override.
	outObj, err := buildWireModelEntries([]protocol.DSHModelEntry{
		{ID: "m1", ReasoningEfforts: json.RawMessage(`{"off":null,"max":"max"}`)},
	}, existing, true)
	if err != nil {
		t.Fatalf("build object: %v", err)
	}
	rawObj, _ := json.Marshal(outObj[0]["reasoningEfforts"])
	if string(rawObj) != `{"off":null,"max":"max"}` {
		t.Fatalf("object reasoningEfforts not written verbatim: %s", rawObj)
	}

	// 3) JSON null removes the override so the catalog capability is inherited again.
	outNull, err := buildWireModelEntries([]protocol.DSHModelEntry{
		{ID: "m1", ReasoningEfforts: json.RawMessage("null")},
	}, existing, true)
	if err != nil {
		t.Fatalf("build null: %v", err)
	}
	if _, ok := outNull[0]["reasoningEfforts"]; ok {
		t.Fatalf("null reasoningEfforts must delete the stored field: %+v", outNull[0])
	}

	// 4) false is written as given.
	outFalse, err := buildWireModelEntries([]protocol.DSHModelEntry{
		{ID: "m1", ReasoningEfforts: json.RawMessage("false")},
	}, existing, true)
	if err != nil {
		t.Fatalf("build false: %v", err)
	}
	rawFalse, _ := json.Marshal(outFalse[0]["reasoningEfforts"])
	if string(rawFalse) != "false" {
		t.Fatalf("false reasoningEfforts not written verbatim: %s", rawFalse)
	}

	// 5) Single-provider namespaces (llm-deepseek*) reject reasoningEfforts.
	if _, err := buildWireModelEntries([]protocol.DSHModelEntry{
		{ID: "m1", ReasoningEfforts: json.RawMessage(`{"high":"high"}`)},
	}, existing, false); err == nil {
		t.Fatalf("expected reasoningEfforts under non llm-pi-ai namespace to be rejected")
	}

	// 6) Non-pi-ai entries keep their modalities spelling and unknown DeepSeek fields.
	outDS, err := buildWireModelEntries([]protocol.DSHModelEntry{
		{ID: "ds", Input: []string{"text", "image"}},
	}, []map[string]any{{"id": "ds", "systemPromptUpdate": "in-history"}}, false)
	if err != nil {
		t.Fatalf("build deepseek: %v", err)
	}
	if outDS[0]["systemPromptUpdate"] != "in-history" {
		t.Fatalf("deepseek model fields must survive rewrite: %+v", outDS[0])
	}
	if _, ok := outDS[0]["inputModalities"]; !ok {
		t.Fatalf("non-pi-ai entries must write inputModalities: %+v", outDS[0])
	}
	if _, ok := outDS[0]["input"]; ok {
		t.Fatalf("non-pi-ai entries must not write pi-ai input field: %+v", outDS[0])
	}
}

func TestParseReasoningEffortsConfigPreservesShape(t *testing.T) {
	var profile map[string]any
	if err := json.Unmarshal([]byte(`{
		"models": [
			{"id": "m1", "reasoningEfforts": {"low": "low", "off": null}},
			{"id": "m2", "reasoningEfforts": false},
			{"id": "m3", "reasoningEfforts": null},
			{"id": "m4"}
		]
	}`), &profile); err != nil {
		t.Fatalf("unmarshal profile: %v", err)
	}
	models := parseConfiguredModels(profile)
	if len(models) != 4 {
		t.Fatalf("expected 4 models, got %+v", models)
	}
	if string(models[0].ReasoningEfforts) != `{"low":"low","off":null}` {
		t.Fatalf("object reasoningEfforts lost: %s", models[0].ReasoningEfforts)
	}
	if string(models[1].ReasoningEfforts) != "false" {
		t.Fatalf("false reasoningEfforts lost: %s", models[1].ReasoningEfforts)
	}
	if models[2].ReasoningEfforts != nil || models[3].ReasoningEfforts != nil {
		t.Fatalf("null/absent reasoningEfforts must stay nil: %s / %s", models[2].ReasoningEfforts, models[3].ReasoningEfforts)
	}
}

func TestBuildWireModelEntriesDecodesJSONNullReasoningEfforts(t *testing.T) {
	var req protocol.UpdateDSHProviderRequest
	if err := json.Unmarshal([]byte(`{"models":[{"id":"m1","reasoningEfforts":null},{"id":"m2"}]}`), &req); err != nil {
		t.Fatalf("unmarshal request: %v", err)
	}
	if string(req.Models[0].ReasoningEfforts) != "null" {
		t.Fatalf("JSON null must decode to the literal null state, got %q", req.Models[0].ReasoningEfforts)
	}
	if req.Models[1].ReasoningEfforts != nil {
		t.Fatalf("absent reasoningEfforts must decode to nil, got %q", req.Models[1].ReasoningEfforts)
	}
	for _, m := range req.Models {
		if err := ValidateModelReasoningEfforts(m.ID, m.ReasoningEfforts); err != nil {
			t.Fatalf("validate %s: %v", m.ID, err)
		}
	}
	existing := []map[string]any{
		{"id": "m1", "reasoningEfforts": map[string]any{"low": "low"}},
		{"id": "m2", "reasoningEfforts": map[string]any{"high": "high"}},
	}
	out, err := buildWireModelEntries(req.Models, existing, true)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if _, ok := out[0]["reasoningEfforts"]; ok {
		t.Fatalf("decoded null must delete the stored override: %+v", out[0])
	}
	kept, _ := json.Marshal(out[1]["reasoningEfforts"])
	if string(kept) != `{"high":"high"}` {
		t.Fatalf("absent field must keep stored override: %s", kept)
	}
}

const gatewayProfileJSON = `{
	"api": "openai-completions",
	"baseURL": "https://gw.example/v1",
	"apiKeyEnv": "GW_API_KEY",
	"models": [{
		"id": "m1",
		"name": "Model 1",
		"contextWindow": 131072,
		"compat": {"thinkingFormat": "deepseek"},
		"reasoningEfforts": {"low": "low", "high": "high"}
	}]
}`

func TestProviderSnapshotAndSaveExposeReasoningMetadata(t *testing.T) {
	var (
		mu        sync.Mutex
		mutateOps [][]map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeOK := func(val any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"type":   "server-response",
				"rpcId":  "rpc-reasoning-test",
				"result": map[string]any{"ok": true, "value": val},
			})
		}
		switch r.URL.Path {
		case "/connect":
			http.SetCookie(w, &http.Cookie{Name: "dsh_session", Value: "tok"})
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
			writeOK([]ConfigurableProvider{{
				Provider:     "gw",
				DisplayName:  "Gateway",
				SettingsNs:   "llm-pi-ai",
				SettingsPath: []string{"providers", "gw"},
				Declared:     true,
			}})
		case "/api/settings/describe":
			value := json.RawMessage(`{"providers": {"gw": ` + gatewayProfileJSON + `}}`)
			writeOK(SettingsDescribeValue{
				Writable: true,
				Namespaces: []SettingsNamespaceView{{
					Ns:    "llm-pi-ai",
					Value: value,
					User:  value,
				}},
			})
		case "/api/models/catalog":
			writeOK(ModelCatalogValue{
				Default:           protocol.DSHModelSelection{Provider: "gw", Model: "m1", ReasoningEffort: "high"},
				RoutableProviders: []string{"gw"},
				Groups: []ModelProviderGroup{{
					ID:   "gw",
					Name: "Gateway",
					Models: []ModelCatalogModel{{
						ID:   "m1",
						Name: "Model 1",
						Reasoning: &protocol.DSHModelReasoning{
							Efforts: []protocol.DSHReasoningEffort{
								{ID: "off", Name: "Off"},
								{ID: "low", Name: "Low"},
								{ID: "high", Name: "High"},
								{ID: "max", Name: "Max"},
							},
							DefaultEffort: "high",
						},
					}},
				}},
			})
		case "/api/credentials/describe":
			writeOK(map[string]any{"GW_API_KEY": CredentialInfo{Ref: "GW_API_KEY", Configured: true, Writable: true}})
		case "/api/settings/mutate":
			var reqEnv rpcRequestEnvelope
			_ = json.NewDecoder(r.Body).Decode(&reqEnv)
			ops, _ := reqEnv.Payload.Args["ops"].([]any)
			var parsed []map[string]any
			for _, raw := range ops {
				if obj, ok := raw.(map[string]any); ok {
					parsed = append(parsed, obj)
				}
			}
			mu.Lock()
			mutateOps = append(mutateOps, parsed)
			mu.Unlock()
			writeOK(map[string]any{"ns": "llm-pi-ai", "revision": 2, "value": map[string]any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := Connect(ctx, srv.URL, "tok", ClientOptions{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = client.Close() }()

	snap, err := client.GetProvidersSnapshot(ctx)
	if err != nil {
		t.Fatalf("GetProvidersSnapshot: %v", err)
	}
	if snap.DefaultModel == nil || snap.DefaultModel.ReasoningEffort != "high" {
		t.Fatalf("default model must carry reasoningEffort from catalog: %+v", snap.DefaultModel)
	}
	var gw *protocol.DSHProviderView
	for i := range snap.Providers {
		if snap.Providers[i].ID == "gw" {
			gw = &snap.Providers[i]
		}
	}
	if gw == nil || len(gw.Models) != 1 {
		t.Fatalf("expected configured gw provider with one model, got %+v", snap.Providers)
	}
	if string(gw.Models[0].ReasoningEfforts) != `{"high":"high","low":"low"}` {
		t.Fatalf("configured reasoningEfforts not echoed: %s", gw.Models[0].ReasoningEfforts)
	}
	if gw.Models[0].Reasoning == nil || gw.Models[0].Reasoning.DefaultEffort != "high" || len(gw.Models[0].Reasoning.Efforts) != 4 {
		t.Fatalf("catalog reasoning metadata missing on provider model: %+v", gw.Models[0].Reasoning)
	}
	if len(snap.ModelGroups) != 1 || len(snap.ModelGroups[0].Models) != 1 || snap.ModelGroups[0].Models[0].Reasoning == nil {
		t.Fatalf("catalog group model must expose reasoning metadata: %+v", snap.ModelGroups)
	}

	lastMutateModels := func() []any {
		mu.Lock()
		defer mu.Unlock()
		if len(mutateOps) == 0 {
			t.Fatalf("no settings/mutate captured")
		}
		ops := mutateOps[len(mutateOps)-1]
		for _, op := range ops {
			if op["op"] != "set" {
				continue
			}
			if value, ok := op["value"].(map[string]any); ok {
				models, _ := value["models"].([]any)
				return models
			}
		}
		t.Fatalf("settings/mutate op without models payload: %+v", ops)
		return nil
	}

	// Saving without reasoningEfforts keeps stored override and compat alongside the edited name.
	if err := client.SaveProvider(ctx, "gw", protocol.UpdateDSHProviderRequest{
		Models: []protocol.DSHModelEntry{{ID: "m1", Name: "Model 1 Renamed"}},
	}); err != nil {
		t.Fatalf("SaveProvider keep: %v", err)
	}
	models := lastMutateModels()
	if len(models) != 1 {
		t.Fatalf("expected one model in mutate payload, got %+v", models)
	}
	m0, _ := models[0].(map[string]any)
	if m0["name"] != "Model 1 Renamed" {
		t.Fatalf("edited name not written: %+v", m0)
	}
	if _, ok := m0["compat"]; !ok {
		t.Fatalf("compat must survive companion save: %+v", m0)
	}
	kept, _ := json.Marshal(m0["reasoningEfforts"])
	if string(kept) != `{"high":"high","low":"low"}` {
		t.Fatalf("stored reasoningEfforts must survive companion save: %s", kept)
	}

	// Explicit object replaces the override.
	if err := client.SaveProvider(ctx, "gw", protocol.UpdateDSHProviderRequest{
		Models: []protocol.DSHModelEntry{{ID: "m1", ReasoningEfforts: json.RawMessage(`{"low":"low","max":"max"}`)}},
	}); err != nil {
		t.Fatalf("SaveProvider object: %v", err)
	}
	models = lastMutateModels()
	m0, _ = models[0].(map[string]any)
	replaced, _ := json.Marshal(m0["reasoningEfforts"])
	if string(replaced) != `{"low":"low","max":"max"}` {
		t.Fatalf("object reasoningEfforts not persisted: %s", replaced)
	}

	// JSON null clears the stored override.
	if err := client.SaveProvider(ctx, "gw", protocol.UpdateDSHProviderRequest{
		Models: []protocol.DSHModelEntry{{ID: "m1", ReasoningEfforts: json.RawMessage("null")}},
	}); err != nil {
		t.Fatalf("SaveProvider null: %v", err)
	}
	models = lastMutateModels()
	m0, _ = models[0].(map[string]any)
	if _, ok := m0["reasoningEfforts"]; ok {
		t.Fatalf("null reasoningEfforts must remove stored field: %+v", m0)
	}

	// false declares a non-reasoning model.
	if err := client.SaveProvider(ctx, "gw", protocol.UpdateDSHProviderRequest{
		Models: []protocol.DSHModelEntry{{ID: "m1", ReasoningEfforts: json.RawMessage("false")}},
	}); err != nil {
		t.Fatalf("SaveProvider false: %v", err)
	}
	models = lastMutateModels()
	m0, _ = models[0].(map[string]any)
	if flag, ok := m0["reasoningEfforts"].(bool); !ok || flag {
		t.Fatalf("false reasoningEfforts not persisted: %+v", m0)
	}
}

func newReasoningContractServer(t *testing.T) (*httptest.Server, *int, *int) {
	t.Helper()
	var (
		mu         sync.Mutex
		credWrites int
		mutates    int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeOK := func(val any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"type":   "server-response",
				"rpcId":  "rpc-reasoning-contract",
				"result": map[string]any{"ok": true, "value": val},
			})
		}
		switch r.URL.Path {
		case "/connect":
			http.SetCookie(w, &http.Cookie{Name: "dsh_session", Value: "tok"})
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
			writeOK([]ConfigurableProvider{
				{Provider: "gw", DisplayName: "Gateway", SettingsNs: "llm-pi-ai", SettingsPath: []string{"providers", "gw"}, Declared: true},
				{Provider: "ov", DisplayName: "Overrides", SettingsNs: "llm-pi-ai", SettingsPath: []string{"providers", "ov"}, Declared: true},
				{Provider: "ds", DisplayName: "DeepSeek", SettingsNs: "llm-deepseek-api-key", Declared: true},
			})
		case "/api/settings/describe":
			piAi := json.RawMessage(`{"providers": {
				"gw": ` + gatewayProfileJSON + `,
				"ov": {"apiKeyEnv": "OV_KEY", "models": [{"id": "m1"}], "modelOverrides": {"m1": {"reasoningEfforts": {"high": "high"}}}}
			}}`)
			ds := json.RawMessage(`{"apiKeyEnv": "DS_KEY"}`)
			writeOK(SettingsDescribeValue{
				Writable: true,
				Namespaces: []SettingsNamespaceView{
					{Ns: "llm-pi-ai", Value: piAi, User: piAi},
					{Ns: "llm-deepseek-api-key", Value: ds, User: ds},
				},
			})
		case "/api/models/catalog":
			writeOK(ModelCatalogValue{
				Default:           protocol.DSHModelSelection{Provider: "gw", Model: "m1", ReasoningEffort: "high"},
				RoutableProviders: []string{"gw"},
				Groups: []ModelProviderGroup{{
					ID:   "gw",
					Name: "Gateway",
					Models: []ModelCatalogModel{
						{
							ID:   "m1",
							Name: "Model 1",
							Reasoning: &protocol.DSHModelReasoning{
								Efforts:       []protocol.DSHReasoningEffort{{ID: "off", Name: "Off"}, {ID: "high", Name: "High"}},
								DefaultEffort: "high",
							},
						},
						{ID: "m2", Name: "Model 2", Reasoning: &protocol.DSHModelReasoning{DefaultEffort: "high"}},
					},
				}},
			})
		case "/api/llm/discoverModels":
			writeOK([]map[string]any{
				{"id": "m1", "name": "Model 1", "contextWindow": 131072},
				{"id": "m2", "name": "Model 2"},
			})
		case "/api/credentials/describe":
			writeOK(map[string]any{})
		case "/api/credentials/set":
			mu.Lock()
			credWrites++
			mu.Unlock()
			writeOK(map[string]any{})
		case "/api/settings/mutate":
			mu.Lock()
			mutates++
			mu.Unlock()
			writeOK(map[string]any{"ns": "llm-pi-ai", "revision": 2, "value": map[string]any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &credWrites, &mutates
}

func TestDiscoverModelsAttachesCatalogReasoningAndNormalizesEfforts(t *testing.T) {
	srv, _, _ := newReasoningContractServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := Connect(ctx, srv.URL, "tok", ClientOptions{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = client.Close() }()

	out, err := client.DiscoverModels(ctx, protocol.DiscoverDSHModelsRequest{SettingsNs: "llm-pi-ai", Provider: "gw"})
	if err != nil {
		t.Fatalf("DiscoverModels gw: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 discovered models, got %+v", out)
	}
	if out[0].Reasoning == nil || out[0].Reasoning.DefaultEffort != "high" || len(out[0].Reasoning.Efforts) != 2 {
		t.Fatalf("discovered catalog model must carry reasoning metadata: %+v", out[0].Reasoning)
	}
	rawM2, _ := json.Marshal(out[1].Reasoning)
	if string(rawM2) != `{"efforts":[],"defaultEffort":"high"}` {
		t.Fatalf("nil efforts must serialize as empty array, not null: %s", rawM2)
	}

	unknown, err := client.DiscoverModels(ctx, protocol.DiscoverDSHModelsRequest{SettingsNs: "llm-pi-ai", Provider: "unknown"})
	if err != nil {
		t.Fatalf("DiscoverModels unknown: %v", err)
	}
	if len(unknown) != 2 || unknown[0].Reasoning != nil {
		t.Fatalf("unknown provider must not receive reasoning metadata: %+v", unknown)
	}

	noProvider, err := client.DiscoverModels(ctx, protocol.DiscoverDSHModelsRequest{SettingsNs: "llm-pi-ai"})
	if err != nil {
		t.Fatalf("DiscoverModels no provider: %v", err)
	}
	if noProvider[0].Reasoning != nil {
		t.Fatalf("provider-less discovery must not attach reasoning metadata: %+v", noProvider[0].Reasoning)
	}

	deepseek, err := client.DiscoverModels(ctx, protocol.DiscoverDSHModelsRequest{SettingsNs: "llm-deepseek", Provider: "gw"})
	if err != nil {
		t.Fatalf("DiscoverModels llm-deepseek: %v", err)
	}
	if deepseek[0].Reasoning == nil || len(deepseek[0].Reasoning.Efforts) != 2 {
		t.Fatalf("single-provider namespace must expose catalog reasoning: %+v", deepseek[0].Reasoning)
	}
	rawDS2, _ := json.Marshal(deepseek[1].Reasoning)
	if string(rawDS2) != `{"efforts":[],"defaultEffort":"high"}` {
		t.Fatalf("single-provider namespace must normalize efforts: %s", rawDS2)
	}

	snap, err := client.GetProvidersSnapshot(ctx)
	if err != nil {
		t.Fatalf("GetProvidersSnapshot: %v", err)
	}
	for _, g := range snap.ModelGroups {
		if g.ID != "gw" {
			continue
		}
		rawGroupM2, _ := json.Marshal(g.Models[1].Reasoning)
		if string(rawGroupM2) != `{"efforts":[],"defaultEffort":"high"}` {
			t.Fatalf("snapshot group must normalize efforts: %s", rawGroupM2)
		}
	}
}

func TestSaveProviderRejectsReasoningEffortsBeforeCredentialWrite(t *testing.T) {
	srv, credWrites, mutates := newReasoningContractServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := Connect(ctx, srv.URL, "tok", ClientOptions{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = client.Close() }()

	err = client.SaveProvider(ctx, "ds", protocol.UpdateDSHProviderRequest{
		APIKey: "sk-test",
		Models: []protocol.DSHModelEntry{{ID: "m1", ReasoningEfforts: json.RawMessage(`{"high":"high"}`)}},
	})
	if err == nil || !strings.Contains(err.Error(), "不支持配置推理等级") {
		t.Fatalf("expected non-pi-ai reasoningEfforts rejection, got %v", err)
	}
	if *credWrites != 0 {
		t.Fatalf("rejected save must not write credentials, got %d writes", *credWrites)
	}
	if *mutates != 0 {
		t.Fatalf("rejected save must not mutate settings, got %d", *mutates)
	}
}

func TestSaveProviderRejectsModelsWhenModelOverridesPresent(t *testing.T) {
	srv, _, mutates := newReasoningContractServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := Connect(ctx, srv.URL, "tok", ClientOptions{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer func() { _ = client.Close() }()

	err = client.SaveProvider(ctx, "ov", protocol.UpdateDSHProviderRequest{
		Models: []protocol.DSHModelEntry{{ID: "m1"}},
	})
	if err == nil || !strings.Contains(err.Error(), "modelOverrides") {
		t.Fatalf("expected modelOverrides guard rejection, got %v", err)
	}
	if *mutates != 0 {
		t.Fatalf("rejected save must not mutate settings, got %d", *mutates)
	}
}
