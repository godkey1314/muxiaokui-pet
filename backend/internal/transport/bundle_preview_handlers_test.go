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
	missingRec := httptest.NewRecorder()
	mux.ServeHTTP(missingRec, loopbackReq(http.MethodGet, "/api/studio/minigames/protocol_demo/export", nil))
	if missingRec.Code != http.StatusNotFound || !strings.Contains(missingRec.Body.String(), "MINIGAME_NOT_FOUND") {
		t.Fatalf("expected 404 for missing valid minigame export, got %d: %s", missingRec.Code, missingRec.Body.String())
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

func TestStudioDefaultBundlePreviewAndImportUniformly(t *testing.T) {
	ctx := context.Background()
	pngBytes := makeTransportTestPNG(t, 16, 16)

	creator := newTransportBundleEnv(t, true)
	creator.seedModel(t, "muxiaokui", "沐小葵形象", pngBytes)
	creator.seedPack(t, "local-muxiaokui", "沐小葵")
	tplZip, err := minigame.BuildTemplateZip()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := creator.minigames.ImportZip(ctx, bytes.NewReader(tplZip), int64(len(tplZip)), "local-demo-game", "muxiaokui", false); err != nil {
		t.Fatalf("seed minigame: %v", err)
	}
	expRec := httptest.NewRecorder()
	creator.mux.ServeHTTP(expRec, loopbackReq(http.MethodPost, "/api/studio/bundle/export", strings.NewReader(`{"live2dModelId":"muxiaokui","voicePackId":"local-muxiaokui","minigameIds":["local-demo-game"],"archiveName":"default-bundle"}`)))
	if expRec.Code != http.StatusOK {
		t.Fatalf("export default bundle expected 200, got %d: %s", expRec.Code, expRec.Body.String())
	}
	zipBytes := expRec.Body.Bytes()

	// 1. Empty open-source receiver: preview resolves directly to muxiaokui (exists=false, builtin=false).
	emptyRecv := newTransportBundleEnv(t, true)
	post := func(mux http.Handler, path string, fields map[string]string) *httptest.ResponseRecorder {
		mp, ct := buildBundleMultipart(t, fields, zipBytes)
		req := loopbackReq(http.MethodPost, path, mp)
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	pvRec := post(emptyRecv.mux, "/api/studio/bundle/preview", nil)
	if pvRec.Code != http.StatusOK {
		t.Fatalf("preview expected 200, got %d: %s", pvRec.Code, pvRec.Body.String())
	}
	var pv1 protocol.BundlePreviewResponse
	if err := json.Unmarshal(pvRec.Body.Bytes(), &pv1); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if pv1.Live2D == nil || pv1.Live2D.ID != "muxiaokui" || pv1.Live2D.Exists || pv1.Live2D.Builtin {
		t.Fatalf("unexpected empty receiver default bundle preview: %+v", pv1.Live2D)
	}

	// Incremental import omitting activate (as Studio sends) auto-activates empty model & pack domains.
	impRec := post(emptyRecv.mux, "/api/studio/bundle/import", map[string]string{
		"mode":      "incremental",
		"selection": `{"minigames":["local-demo-game"]}`,
	})
	if impRec.Code != http.StatusCreated {
		t.Fatalf("incremental import on empty receiver expected 201, got %d: %s", impRec.Code, impRec.Body.String())
	}
	var impRes protocol.BundleImportResult
	if err := json.Unmarshal(impRec.Body.Bytes(), &impRes); err != nil {
		t.Fatalf("decode import result: %v", err)
	}
	if impRes.Live2D == nil || impRes.Live2D.ID != "muxiaokui" || impRes.Live2D.Builtin {
		t.Fatalf("expected imported muxiaokui (builtin=false), got %+v", impRes.Live2D)
	}
	if emptyRecv.packs.ActivePackID(ctx) != "local-muxiaokui" {
		t.Fatalf("expected local-muxiaokui voice pack activated, got %q", emptyRecv.packs.ActivePackID(ctx))
	}
	if activeModel, err := emptyRecv.live2d.GetActiveModelView(ctx); err != nil || activeModel.ID != "muxiaokui" {
		t.Fatalf("expected active model muxiaokui, got %+v err=%v", activeModel, err)
	}

	// Re-preview reports exists=true, builtin=false, modelChanged=false and zero pending diffs.
	pvRec2 := post(emptyRecv.mux, "/api/studio/bundle/preview", nil)
	var pv2 protocol.BundlePreviewResponse
	if err := json.Unmarshal(pvRec2.Body.Bytes(), &pv2); err != nil {
		t.Fatalf("decode second preview: %v", err)
	}
	if pv2.Live2D == nil || !pv2.Live2D.Exists || pv2.Live2D.Builtin || pv2.Live2D.ModelChanged {
		t.Fatalf("expected up-to-date muxiaokui preview, got %+v", pv2.Live2D)
	}

	// 2. Receiver WITH existing muxiaokui treats it uniformly: supports incremental merge AND in-place overwrite.
	existingRecv := newTransportBundleEnv(t, true)
	existingRecv.seedModel(t, "muxiaokui", "本机已有沐小葵", pngBytes)
	pvExistingRec := post(existingRecv.mux, "/api/studio/bundle/preview", nil)
	var pvExisting protocol.BundlePreviewResponse
	if err := json.Unmarshal(pvExistingRec.Body.Bytes(), &pvExisting); err != nil {
		t.Fatalf("decode existing preview: %v", err)
	}
	if pvExisting.Live2D == nil || !pvExisting.Live2D.Exists || pvExisting.Live2D.Builtin {
		t.Fatalf("expected existing muxiaokui previewed uniformly with builtin=false, got %+v", pvExisting.Live2D)
	}
	incExistingRec := post(existingRecv.mux, "/api/studio/bundle/import", map[string]string{"mode": "incremental"})
	if incExistingRec.Code != http.StatusCreated {
		t.Fatalf("expected incremental import against existing muxiaokui 201, got %d: %s", incExistingRec.Code, incExistingRec.Body.String())
	}
	var incExistingRes protocol.BundleImportResult
	if err := json.Unmarshal(incExistingRec.Body.Bytes(), &incExistingRes); err != nil {
		t.Fatalf("decode incremental result: %v", err)
	}
	if incExistingRes.Live2D == nil || incExistingRes.Live2D.ID != "muxiaokui" || incExistingRes.Live2D.Builtin {
		t.Fatalf("expected incremental import to update muxiaokui in place, got %+v", incExistingRes.Live2D)
	}
	owExistingRec := post(existingRecv.mux, "/api/studio/bundle/import", map[string]string{"mode": "overwrite"})
	if owExistingRec.Code != http.StatusCreated {
		t.Fatalf("expected overwrite against existing muxiaokui 201, got %d: %s", owExistingRec.Code, owExistingRec.Body.String())
	}
	var owExistingRes protocol.BundleImportResult
	if err := json.Unmarshal(owExistingRec.Body.Bytes(), &owExistingRes); err != nil {
		t.Fatalf("decode overwrite result: %v", err)
	}
	if owExistingRes.Live2D == nil || owExistingRes.Live2D.ID != "muxiaokui" || owExistingRes.Live2D.Builtin {
		t.Fatalf("expected overwrite to replace muxiaokui in place, got %+v", owExistingRes.Live2D)
	}

	// 3. Empty receiver with explicit activate=false must keep persisted active model & pack empty.
	noActRecv := newTransportBundleEnv(t, true)
	noActRec := post(noActRecv.mux, "/api/studio/bundle/import", map[string]string{
		"mode":      "incremental",
		"activate":  "false",
		"selection": `{"minigames":["local-demo-game"]}`,
	})
	if noActRec.Code != http.StatusCreated {
		t.Fatalf("explicit activate=false import expected 201, got %d: %s", noActRec.Code, noActRec.Body.String())
	}
	if gotModel := noActRecv.live2d.ActiveModelID(ctx); gotModel != "" {
		t.Fatalf("explicit activate=false must not persist active Live2D model, got %q", gotModel)
	}
	if gotPack := noActRecv.packs.ActivePackID(ctx); gotPack != "" {
		t.Fatalf("explicit activate=false must not activate voice pack, got %q", gotPack)
	}
}
