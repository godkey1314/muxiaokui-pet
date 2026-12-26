package transport

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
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
	"muxiaokui-companion/internal/store"
)

type transportBundleEnv struct {
	logger    *slog.Logger
	live2d    *live2d.Manager
	petAssets *petassets.Manager
	packs     *pack.Loader
	minigames *minigame.Manager
	svc       *bundle.Service
	mux       http.Handler
}

func newTransportBundleEnv(t *testing.T, enableStudio bool) *transportBundleEnv {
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
	svc := bundle.NewService(l2d, pa, pk, mg, nil, nil, st, logger)
	mux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: enableStudio,
		Live2D:       l2d,
		PetAssets:    pa,
		Packs:        pk,
		Minigames:    mg,
		Bundle:       svc,
	})
	return &transportBundleEnv{logger: logger, live2d: l2d, petAssets: pa, packs: pk, minigames: mg, svc: svc, mux: mux}
}

func (e *transportBundleEnv) seedModel(t *testing.T, id, name string, pngBytes []byte) {
	t.Helper()
	dir := filepath.Join(e.live2d.RootDir(), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "m.model3.json"), []byte(`{"Version":3,"FileReferences":{"Moc":"m.moc3","Textures":["t.png"]}}`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "m.moc3"), []byte("MOC3stub"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "t.png"), pngBytes, 0o644)
	// Match live2d.writeModelMetaAtomic's canonical indented format so content fingerprints stay comparable.
	meta := struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		EntryFile   string `json:"entryFile"`
	}{ID: id, Name: name, EntryFile: "m.model3.json"}
	metaRaw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "live2d-meta.json"), append(metaRaw, '\n'), 0o644)
}

func (e *transportBundleEnv) seedPack(t *testing.T, id, name string) {
	t.Helper()
	dir := filepath.Join(e.packs.PacksDir(), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"` + id + `","name":"` + name + `","version":"0.1.0","voice":{"refAudio":"ref.wav","refText":"你好"}}`
	_ = os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "ref.wav"), makeTransportTestWAV(16000, 16000), 0o644)
}

func buildBundleMultipart(t *testing.T, fields map[string]string, zipBytes []byte) (*bytes.Buffer, string) {
	t.Helper()
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	fw, err := mw.CreateFormFile("file", "bundle.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(zipBytes); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &mp, mw.FormDataContentType()
}

func TestStudioBundlePreviewIncrementalModesAndMinigameExport(t *testing.T) {
	ctx := context.Background()
	pngBytes := makeTransportTestPNG(t, 16, 16)

	// Creator environment: build live2d + voice-pack + private minigame and export a bundle over HTTP.
	creator := newTransportBundleEnv(t, true)
	creator.seedModel(t, "local-beta", "测试角色B", pngBytes)
	creator.seedPack(t, "local-vp", "测试音色")
	if _, err := creator.packs.SaveVoicePackScripts(ctx, "local-vp", protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{{Slot: "greet", Label: "打招呼", Lines: []protocol.VoicePackLineInput{{ID: "greet_01", Text: "你好呀"}}}},
	}); err != nil {
		t.Fatalf("seed voice pack scripts: %v", err)
	}
	tplZip, err := minigame.BuildTemplateZip()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := creator.minigames.ImportZip(ctx, bytes.NewReader(tplZip), int64(len(tplZip)), "local-demo-game", "local-beta", false); err != nil {
		t.Fatalf("seed minigame: %v", err)
	}
	expRec := httptest.NewRecorder()
	creator.mux.ServeHTTP(expRec, loopbackReq(http.MethodPost, "/api/studio/bundle/export", strings.NewReader(`{"live2dModelId":"local-beta","voicePackId":"local-vp","minigameIds":["local-demo-game"],"archiveName":"preview-test"}`)))
	if expRec.Code != http.StatusOK {
		t.Fatalf("bundle export expected 200, got %d: %s", expRec.Code, expRec.Body.String())
	}
	zipBytes := expRec.Body.Bytes()

	// Receiver environment: fresh, handles preview + incremental/overwrite import + minigame export.
	receiver := newTransportBundleEnv(t, true)
	mux := receiver.mux

	// 1. Preview before import: everything is new.
	pvMP, pvCT := buildBundleMultipart(t, nil, zipBytes)
	pvReq := loopbackReq(http.MethodPost, "/api/studio/bundle/preview", pvMP)
	pvReq.Header.Set("Content-Type", pvCT)
	pvRec := httptest.NewRecorder()
	mux.ServeHTTP(pvRec, pvReq)
	if pvRec.Code != http.StatusOK {
		t.Fatalf("bundle preview expected 200, got %d: %s", pvRec.Code, pvRec.Body.String())
	}
	var pv protocol.BundlePreviewResponse
	if err := json.Unmarshal(pvRec.Body.Bytes(), &pv); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if pv.DetectedFormat != "bundle" || pv.Live2D == nil || pv.Live2D.Exists || pv.VoicePack == nil || pv.VoicePack.Exists {
		t.Fatalf("unexpected fresh preview: %+v", pv)
	}
	if len(pv.Minigames) != 1 || pv.Minigames[0].ID != "local-demo-game" || pv.Minigames[0].Exists {
		t.Fatalf("unexpected minigame preview: %+v", pv.Minigames)
	}

	postImport := func(fields map[string]string) *httptest.ResponseRecorder {
		mp, ct := buildBundleMultipart(t, fields, zipBytes)
		req := loopbackReq(http.MethodPost, "/api/studio/bundle/import", mp)
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// 2. Parameter validation.
	if rec := postImport(map[string]string{"mode": "bogus"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "INVALID_BUNDLE_PARAM") {
		t.Fatalf("expected 400 INVALID_BUNDLE_PARAM for bogus mode, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := postImport(map[string]string{"mode": "incremental", "selection": "{not-json"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "INVALID_BUNDLE_PARAM") {
		t.Fatalf("expected 400 INVALID_BUNDLE_PARAM for malformed selection, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := postImport(map[string]string{"mode": "incremental", "selection": "{}"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "INVALID_BUNDLE") {
		t.Fatalf("expected 400 INVALID_BUNDLE for empty selection, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Incremental import on a fresh receiver creates every locally-absent module whole (model + pack),
	// while modules with per-entry selection (minigame) are only applied when selected.
	incRec := postImport(map[string]string{"mode": "incremental", "selection": `{"model":true}`})
	if incRec.Code != http.StatusCreated {
		t.Fatalf("incremental import expected 201, got %d: %s", incRec.Code, incRec.Body.String())
	}
	var incRes protocol.BundleImportResult
	if err := json.Unmarshal(incRec.Body.Bytes(), &incRes); err != nil {
		t.Fatalf("decode incremental result: %v", err)
	}
	if incRes.Live2D == nil || incRes.Live2D.ID != "local-beta" || incRes.VoicePack == nil || incRes.VoicePack.ID != "local-vp" {
		t.Fatalf("fresh incremental import should create absent modules whole: %+v", incRes)
	}
	if incRes.Applied == nil {
		t.Fatalf("expected applied summary on incremental result")
	}
	if _, _, exists, _ := receiver.minigames.DescribeLocalGame(ctx, "local-demo-game"); exists {
		t.Fatalf("unselected minigame must not be created by incremental import")
	}

	// Preview now reports live2d & voice pack existing with no pending diff, while minigame remains new.
	pvMP2, pvCT2 := buildBundleMultipart(t, nil, zipBytes)
	pvReq2 := loopbackReq(http.MethodPost, "/api/studio/bundle/preview", pvMP2)
	pvReq2.Header.Set("Content-Type", pvCT2)
	pvRec2 := httptest.NewRecorder()
	mux.ServeHTTP(pvRec2, pvReq2)
	var pvAfter protocol.BundlePreviewResponse
	if err := json.Unmarshal(pvRec2.Body.Bytes(), &pvAfter); err != nil {
		t.Fatalf("decode preview after incremental: %v (code=%d body=%s)", err, pvRec2.Code, pvRec2.Body.String())
	}
	if !pvAfter.Live2D.Exists || pvAfter.Live2D.ModelChanged {
		t.Fatalf("unexpected live2d preview after incremental import: %+v", pvAfter.Live2D)
	}
	if !pvAfter.VoicePack.Exists || len(pvAfter.VoicePack.Groups)+len(pvAfter.VoicePack.Slots)+len(pvAfter.VoicePack.Lines) != 0 {
		t.Fatalf("voice pack should exist with no pending diff: %+v", pvAfter.VoicePack)
	}
	if len(pvAfter.Minigames) != 1 || pvAfter.Minigames[0].Exists {
		t.Fatalf("minigame should still be new: %+v", pvAfter.Minigames)
	}

	// 4. Overwrite mode performs the full replace import (201) and reports all includes.
	owRec := postImport(map[string]string{"mode": "overwrite"})
	if owRec.Code != http.StatusCreated {
		t.Fatalf("overwrite import expected 201, got %d: %s", owRec.Code, owRec.Body.String())
	}
	var owRes protocol.BundleImportResult
	if err := json.Unmarshal(owRec.Body.Bytes(), &owRes); err != nil {
		t.Fatalf("decode overwrite result: %v", err)
	}
	if owRes.Live2D == nil || owRes.Live2D.ID != "local-beta" || owRes.VoicePack == nil || owRes.VoicePack.ID != "local-vp" {
		t.Fatalf("unexpected overwrite result: %+v", owRes)
	}
	foundMG := false
	for _, inc := range owRes.Includes {
		if inc == protocol.BundleFolderMinigames {
			foundMG = true
		}
	}
	if !foundMG {
		t.Fatalf("overwrite import should include minigames, got %v", owRes.Includes)
	}
	if _, _, exists, _ := receiver.minigames.DescribeLocalGame(ctx, "local-demo-game"); !exists {
		t.Fatalf("minigame should be imported by overwrite mode")
	}

	// 5. Minigame standalone export endpoint: private game downloads a zip with root game.json; builtin rejected.
	expGameRec := httptest.NewRecorder()
	mux.ServeHTTP(expGameRec, loopbackReq(http.MethodGet, "/api/studio/minigames/local-demo-game/export", nil))
	if expGameRec.Code != http.StatusOK || expGameRec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("minigame export expected 200 zip, got %d ct=%q body=%s", expGameRec.Code, expGameRec.Header().Get("Content-Type"), expGameRec.Body.String())
	}
	if cd := expGameRec.Header().Get("Content-Disposition"); !strings.Contains(cd, "local-demo-game.zip") {
		t.Fatalf("unexpected minigame export filename: %q", cd)
	}
	zr, err := zip.NewReader(bytes.NewReader(expGameRec.Body.Bytes()), int64(expGameRec.Body.Len()))
	if err != nil {
		t.Fatalf("open exported minigame zip: %v", err)
	}
	hasRootGameJSON := false
	for _, f := range zr.File {
		if f.Name == "game.json" {
			hasRootGameJSON = true
		}
	}
	if !hasRootGameJSON {
		t.Fatalf("exported minigame zip must contain root game.json")
	}
	builtinRec := httptest.NewRecorder()
	mux.ServeHTTP(builtinRec, loopbackReq(http.MethodGet, "/api/studio/minigames/protocol_demo/export", nil))
	if builtinRec.Code != http.StatusForbidden || !strings.Contains(builtinRec.Body.String(), "BUILTIN_MINIGAME_READONLY") {
		t.Fatalf("expected 403 for builtin minigame export, got %d: %s", builtinRec.Code, builtinRec.Body.String())
	}
	badIDRec := httptest.NewRecorder()
	mux.ServeHTTP(badIDRec, loopbackReq(http.MethodGet, "/api/studio/minigames/BAD!ID/export", nil))
	if badIDRec.Code != http.StatusBadRequest || !strings.Contains(badIDRec.Body.String(), "INVALID_MINIGAME_ID") {
		t.Fatalf("expected 400 for invalid minigame id export, got %d: %s", badIDRec.Code, badIDRec.Body.String())
	}

	// 6. Release mode strips both new routes to 404.
	releaseMux := NewMux(RouterConfig{
		Logger:       receiver.logger,
		EnableStudio: false,
		Live2D:       receiver.live2d,
		PetAssets:    receiver.petAssets,
		Packs:        receiver.packs,
		Minigames:    receiver.minigames,
		Bundle:       receiver.svc,
	})
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/studio/bundle/preview"},
		{http.MethodGet, "/api/studio/minigames/local-demo-game/export"},
	} {
		rec := httptest.NewRecorder()
		releaseMux.ServeHTTP(rec, loopbackReq(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("release mode expected 404 for %s %s, got %d", tc.method, tc.path, rec.Code)
		}
	}
}
