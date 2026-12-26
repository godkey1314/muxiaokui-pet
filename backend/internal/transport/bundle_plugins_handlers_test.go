package transport

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muxiaokui-companion/internal/bundle"
	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/minigame"
	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/petassets"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/dsh"
	"muxiaokui-companion/internal/store"
)

func newPluginTransportMux(t *testing.T) (http.Handler, string) {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	l2d := live2d.NewManager(filepath.Join(root, "live2d"), st)
	pa := petassets.NewManager(filepath.Join(root, "pet-assets"))
	pa.SetSettingsStore(st)
	pk := pack.NewLoader(filepath.Join(root, "packs"), st)
	mg := minigame.NewManager(filepath.Join(root, "minigames"), st)
	dshHome := filepath.Join(root, "dsh-home")
	if err := os.MkdirAll(dshHome, 0o755); err != nil {
		t.Fatal(err)
	}
	pm := dsh.NewProfileManager(filepath.Join(dshHome, "runtime"), dshHome, filepath.Join(dshHome, "workspace"), nil, false)
	svc := bundle.NewService(l2d, pa, pk, mg, nil, pm, st, logger)
	mux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: true,
		Live2D:       l2d,
		PetAssets:    pa,
		Packs:        pk,
		Minigames:    mg,
		Bundle:       svc,
	})
	return mux, dshHome
}

func readZipEntryBytes(t *testing.T, zipBytes []byte, name string) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, oErr := f.Open()
		if oErr != nil {
			t.Fatal(oErr)
		}
		raw, rErr := io.ReadAll(rc)
		_ = rc.Close()
		if rErr != nil {
			t.Fatal(rErr)
		}
		return raw
	}
	t.Fatalf("zip entry %s not found", name)
	return nil
}

func postZipMultipart(t *testing.T, mux http.Handler, path string, fields map[string]string, zipBytes []byte) *httptest.ResponseRecorder {
	t.Helper()
	mp, ct := buildBundleMultipart(t, fields, zipBytes)
	req := loopbackReq(http.MethodPost, path, mp)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestStudioBundlePluginConfigExportPreviewImportRoundTrip(t *testing.T) {
	// Creator: real fish-memory-config.json with machine-local keys that must never leave the machine.
	creatorMux, creatorHome := newPluginTransportMux(t)
	creatorCfg := `{
		"enabled": true,
		"全局开关": true,
		"模式": "workspace",
		"sessions": {"session-a": false},
		"switchMigrated": true,
		"userPronoun": "ta",
		"selfPronoun": "我",
		"selfNames": {"ws_a": "沐小葵"},
		"ownerNames": {"ws_a": "主人"},
		"policy": {"threshold": 0.25, "maxItems": 8, "unknownKey": 3}
	}`
	if err := os.WriteFile(filepath.Join(creatorHome, "fish-memory-config.json"), []byte(creatorCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	expRec := httptest.NewRecorder()
	creatorMux.ServeHTTP(expRec, loopbackReq(http.MethodPost, "/api/studio/bundle/export", strings.NewReader(`{"includePluginConfig":true,"archiveName":"plugin-share"}`)))
	if expRec.Code != http.StatusOK {
		t.Fatalf("export expected 200, got %d: %s", expRec.Code, expRec.Body.String())
	}
	if ct := expRec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("export content-type = %q", ct)
	}
	zipBytes := expRec.Body.Bytes()
	cfgRaw := readZipEntryBytes(t, zipBytes, "dsh-plugins/fish-memory-config.json")
	var exported map[string]any
	if err := json.Unmarshal(cfgRaw, &exported); err != nil {
		t.Fatalf("exported config is not valid JSON: %v (%s)", err, cfgRaw)
	}
	if exported["全局开关"] != true || exported["模式"] != "workspace" || exported["userPronoun"] != "ta" || exported["selfPronoun"] != "我" {
		t.Fatalf("unexpected exported portable config: %s", cfgRaw)
	}
	policy := exported["policy"].(map[string]any)
	if policy["threshold"] != 0.25 || policy["maxItems"] != 8.0 || policy["unknownKey"] != nil {
		t.Fatalf("expected whitelisted numeric policy only, got %v", policy)
	}
	for _, forbidden := range []string{"sessions", "selfNames", "ownerNames", "enabled", "switchMigrated"} {
		if strings.Contains(string(cfgRaw), forbidden) {
			t.Fatalf("exported config must not contain machine-local key %q: %s", forbidden, cfgRaw)
		}
	}
	var manifest protocol.BundleManifest
	if err := json.Unmarshal(readZipEntryBytes(t, zipBytes, "bundle.json"), &manifest); err != nil {
		t.Fatalf("decode bundle.json: %v", err)
	}
	if len(manifest.Includes) != 1 || manifest.Includes[0] != protocol.BundleFolderDSHPlugins {
		t.Fatalf("manifest includes = %v", manifest.Includes)
	}

	// Receiver: starts with its own session-mode config and a workspace memory store.
	receiverMux, receiverHome := newPluginTransportMux(t)
	receiverCfg := `{"enabled": true, "模式": "session", "sessions": {"s1": false}, "switchMigrated": true, "policy": {"threshold": 0.3, "dailyQuota": 5}}`
	if err := os.WriteFile(filepath.Join(receiverHome, "fish-memory-config.json"), []byte(receiverCfg), 0o644); err != nil {
		t.Fatal(err)
	}
	storeDir := filepath.Join(receiverHome, "fish-memory")
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(storeDir, "ws_b.json")
	storeBefore := `{"version":2,"policy":{"threshold":0.3,"unknown":1},"memories":[{"id":"m1","text":"ta爱吃水饺。"}],"traces":[],"deleted":[],"purgeEpoch":""}`
	if err := os.WriteFile(storePath, []byte(storeBefore), 0o644); err != nil {
		t.Fatal(err)
	}

	pvRec := postZipMultipart(t, receiverMux, "/api/studio/bundle/preview", nil, zipBytes)
	if pvRec.Code != http.StatusOK {
		t.Fatalf("preview expected 200, got %d: %s", pvRec.Code, pvRec.Body.String())
	}
	var pv protocol.BundlePreviewResponse
	if err := json.Unmarshal(pvRec.Body.Bytes(), &pv); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if pv.Plugins == nil || pv.Plugins.FishMemory == nil || !pv.Plugins.FishMemory.Changed {
		t.Fatalf("expected changed plugin preview, got %+v", pv.Plugins)
	}

	impRec := postZipMultipart(t, receiverMux, "/api/studio/bundle/import", map[string]string{
		"mode":      "incremental",
		"selection": `{"plugins":true}`,
	}, zipBytes)
	if impRec.Code != http.StatusCreated {
		t.Fatalf("import expected 201, got %d: %s", impRec.Code, impRec.Body.String())
	}
	var imp protocol.BundleImportResult
	if err := json.Unmarshal(impRec.Body.Bytes(), &imp); err != nil {
		t.Fatalf("decode import result: %v", err)
	}
	if imp.Applied == nil || !imp.Applied.PluginsApplied {
		t.Fatalf("expected pluginsApplied=true, got %+v", imp.Applied)
	}
	if len(imp.Includes) != 1 || imp.Includes[0] != protocol.BundleFolderDSHPlugins {
		t.Fatalf("unexpected includes: %v", imp.Includes)
	}

	// Local config merged: bundle fields applied, machine-local keys and unrelated policy preserved.
	mergedRaw, err := os.ReadFile(filepath.Join(receiverHome, "fish-memory-config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var merged map[string]any
	if err := json.Unmarshal(mergedRaw, &merged); err != nil {
		t.Fatalf("decode merged config: %v", err)
	}
	if merged["全局开关"] != true || merged["模式"] != "workspace" || merged["userPronoun"] != "ta" || merged["selfPronoun"] != "我" {
		t.Fatalf("bundle fields not applied: %s", mergedRaw)
	}
	if merged["enabled"] != true || merged["switchMigrated"] != true {
		t.Fatalf("local flags lost: %s", mergedRaw)
	}
	if sessions, ok := merged["sessions"].(map[string]any); !ok || sessions["s1"] != false {
		t.Fatalf("local sessions lost: %s", mergedRaw)
	}
	mergedPolicy := merged["policy"].(map[string]any)
	if mergedPolicy["threshold"] != 0.25 || mergedPolicy["maxItems"] != 8.0 || mergedPolicy["dailyQuota"] != 5.0 {
		t.Fatalf("policy merge wrong: %s", mergedRaw)
	}
	storeRaw, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	var mergedStore map[string]any
	if err := json.Unmarshal(storeRaw, &mergedStore); err != nil {
		t.Fatalf("decode store: %v", err)
	}
	storePolicy := mergedStore["policy"].(map[string]any)
	if storePolicy["threshold"] != 0.25 || storePolicy["maxItems"] != 8.0 || storePolicy["unknown"] != 1.0 {
		t.Fatalf("store policy not synchronized: %s", storeRaw)
	}
	if mems := mergedStore["memories"].([]any); len(mems) != 1 || mems[0].(map[string]any)["text"] != "ta爱吃水饺。" {
		t.Fatalf("store memories must stay intact: %s", storeRaw)
	}

	// Re-preview after import reports no change, and receiver can now export its own plugin config.
	pvRec2 := postZipMultipart(t, receiverMux, "/api/studio/bundle/preview", nil, zipBytes)
	if pvRec2.Code != http.StatusOK {
		t.Fatalf("second preview expected 200, got %d: %s", pvRec2.Code, pvRec2.Body.String())
	}
	var pv2 protocol.BundlePreviewResponse
	if err := json.Unmarshal(pvRec2.Body.Bytes(), &pv2); err != nil {
		t.Fatalf("decode second preview: %v", err)
	}
	if pv2.Plugins == nil || pv2.Plugins.FishMemory == nil || pv2.Plugins.FishMemory.Changed {
		t.Fatalf("expected unchanged preview after import, got %+v", pv2.Plugins)
	}
	reExpRec := httptest.NewRecorder()
	receiverMux.ServeHTTP(reExpRec, loopbackReq(http.MethodPost, "/api/studio/bundle/export", strings.NewReader(`{"includePluginConfig":true}`)))
	if reExpRec.Code != http.StatusOK {
		t.Fatalf("receiver export expected 200, got %d: %s", reExpRec.Code, reExpRec.Body.String())
	}

	// Invalid payload is rejected at HTTP level with 400 INVALID_BUNDLE and leaves local config untouched.
	badZip := buildBadPluginZip(t)
	beforeBad, _ := os.ReadFile(filepath.Join(receiverHome, "fish-memory-config.json"))
	badRec := postZipMultipart(t, receiverMux, "/api/studio/bundle/import", nil, badZip)
	if badRec.Code != http.StatusBadRequest || !strings.Contains(badRec.Body.String(), `"code":"INVALID_BUNDLE"`) {
		t.Fatalf("bad config import expected 400 INVALID_BUNDLE, got %d: %s", badRec.Code, badRec.Body.String())
	}
	afterBad, _ := os.ReadFile(filepath.Join(receiverHome, "fish-memory-config.json"))
	if string(beforeBad) != string(afterBad) {
		t.Fatalf("rejected import must not touch local config")
	}
}

func TestStudioBundlePluginConfigExportMissingConfigConflict(t *testing.T) {
	mux, _ := newPluginTransportMux(t)

	// No fish-memory-config.json yet -> 409 DSH_NOT_INSTALLED carrying the actionable Chinese detail.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, loopbackReq(http.MethodPost, "/api/studio/bundle/export", strings.NewReader(`{"includePluginConfig":true}`)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"code":"DSH_NOT_INSTALLED"`) || !strings.Contains(body, "未找到 DSH 记忆插件配置（fish-memory-config.json）") {
		t.Fatalf("unexpected conflict body: %s", body)
	}
	if strings.Contains(body, "dsh plugin config not found") {
		t.Fatalf("sentinel must not leak into public message: %s", body)
	}

	// Empty export selection still returns 400 INVALID_BUNDLE mentioning 插件配置.
	emptyRec := httptest.NewRecorder()
	mux.ServeHTTP(emptyRec, loopbackReq(http.MethodPost, "/api/studio/bundle/export", strings.NewReader(`{}`)))
	if emptyRec.Code != http.StatusBadRequest || !strings.Contains(emptyRec.Body.String(), "插件配置") {
		t.Fatalf("empty selection expected 400 mentioning 插件配置, got %d: %s", emptyRec.Code, emptyRec.Body.String())
	}
}

func buildBadPluginZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entries := map[string]string{
		"bundle.json":                         `{"schemaVersion":1,"name":"bad","includes":["dsh-plugins"]}`,
		"dsh-plugins/fish-memory-config.json": `{"模式":"workspace","policy":{"threshold":"bad"}}`,
	}
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
