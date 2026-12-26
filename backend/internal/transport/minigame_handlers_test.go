package transport

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/minigame"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

func setupMinigameTestMux(t *testing.T, enableStudio bool) (http.Handler, *minigame.Manager) {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	gamesDir := filepath.Join(root, "minigames")
	if err := os.MkdirAll(gamesDir, 0o755); err != nil {
		t.Fatalf("mkdir minigames: %v", err)
	}
	mgMgr := minigame.NewManager(gamesDir, st)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: enableStudio,
		Minigames:    mgMgr,
	})
	return mux, mgMgr
}

func TestMinigameStudioGateAndSandboxCSP(t *testing.T) {
	// 1. EnableStudio=false must return 404 for all /api/studio/minigames/* endpoints.
	playerMux, _ := setupMinigameTestMux(t, false)
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/studio/minigames"},
		{http.MethodGet, "/api/studio/minigames/template.zip"},
		{http.MethodPost, "/api/studio/minigames/import"},
		{http.MethodPut, "/api/studio/minigames/protocol_demo"},
		{http.MethodDelete, "/api/studio/minigames/local-foo"},
		{http.MethodPost, "/api/studio/minigames/protocol_demo/cover"},
		{http.MethodDelete, "/api/studio/minigames/protocol_demo/cover"},
		{http.MethodGet, "/api/studio/minigames/protocol_demo/bindings"},
		{http.MethodPut, "/api/studio/minigames/protocol_demo/bindings"},
	} {
		rec := httptest.NewRecorder()
		playerMux.ServeHTTP(rec, loopbackReq(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("EnableStudio=false %s %s: expected 404, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// 2. EnableStudio=true: download template zip, import it via multipart, verify static CSP & cross-site rules.
	studioMux, _ := setupMinigameTestMux(t, true)

	tplRec := httptest.NewRecorder()
	studioMux.ServeHTTP(tplRec, loopbackReq(http.MethodGet, "/api/studio/minigames/template.zip", nil))
	if tplRec.Code != http.StatusOK {
		t.Fatalf("template.zip expected 200, got %d", tplRec.Code)
	}
	tplBytes := tplRec.Body.Bytes()
	if len(tplBytes) < 100 {
		t.Fatalf("template.zip unexpectedly tiny: %d bytes", len(tplBytes))
	}

	var formBuf bytes.Buffer
	mw := multipart.NewWriter(&formBuf)
	part, err := mw.CreateFormFile("file", "template.zip")
	if err != nil {
		t.Fatalf("create multipart file: %v", err)
	}
	if _, err := part.Write(tplBytes); err != nil {
		t.Fatalf("write multipart zip: %v", err)
	}
	_ = mw.Close()

	impReq := loopbackReq(http.MethodPost, "/api/studio/minigames/import", &formBuf)
	impReq.Header.Set("Content-Type", mw.FormDataContentType())
	impRec := httptest.NewRecorder()
	studioMux.ServeHTTP(impRec, impReq)
	if impRec.Code != http.StatusCreated {
		t.Fatalf("import template expected 201, got %d: %s", impRec.Code, impRec.Body.String())
	}
	var impResp protocol.ImportMinigameResponse
	if err := json.NewDecoder(impRec.Body).Decode(&impResp); err != nil {
		t.Fatalf("decode import response: %v", err)
	}

	// 3. Opaque-origin sandbox iframe loads SDK and game HTML with Sec-Fetch-Site: cross-site -> MUST succeed with HTTP sandbox CSP + CORP + CORS!
	sdkReq := loopbackReq(http.MethodGet, "/minigames/sdk/pet-game-sdk.js", nil)
	sdkReq.Header.Set("Sec-Fetch-Site", "cross-site")
	sdkReq.Header.Set("Sec-Fetch-Mode", "cors")
	sdkReq.Header.Set("Sec-Fetch-Dest", "script")
	sdkReq.Header.Set("Origin", "null")
	sdkRec := httptest.NewRecorder()
	studioMux.ServeHTTP(sdkRec, sdkReq)
	if sdkRec.Code != http.StatusOK {
		t.Fatalf("sandbox GET SDK expected 200, got %d: %s", sdkRec.Code, sdkRec.Body.String())
	}
	if csp := sdkRec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox; default-src 'none'") {
		t.Fatalf("unexpected SDK asset CSP: %q", csp)
	}
	if acao := sdkRec.Header().Get("Access-Control-Allow-Origin"); acao != "null" {
		t.Fatalf("expected Access-Control-Allow-Origin: null for Origin: null CORS fetch, got %q", acao)
	}
	if corp := sdkRec.Header().Get("Cross-Origin-Resource-Policy"); corp != "cross-origin" {
		t.Fatalf("expected CORP cross-origin, got %q", corp)
	}

	// Same-origin / iframe load of entry HTML must carry HTTP-level `sandbox allow-scripts;` and scoped game prefix.
	htmlReq := loopbackReq(http.MethodGet, impResp.Game.EntryURL, nil)
	htmlReq.Header.Set("Sec-Fetch-Site", "same-origin")
	htmlReq.Header.Set("Sec-Fetch-Dest", "iframe")
	htmlRec := httptest.NewRecorder()
	studioMux.ServeHTTP(htmlRec, htmlReq)
	if htmlRec.Code != http.StatusOK {
		t.Fatalf("iframe GET HTML expected 200, got %d: %s", htmlRec.Code, htmlRec.Body.String())
	}
	htmlCSP := htmlRec.Header().Get("Content-Security-Policy")
	if !strings.Contains(htmlCSP, "sandbox allow-scripts;") ||
		!strings.Contains(htmlCSP, "connect-src 'none'") ||
		!strings.Contains(htmlCSP, "http://127.0.0.1:18080/minigames/local-my-minigame/") {
		t.Fatalf("unexpected HTML sandbox CSP: %q", htmlCSP)
	}

	// Cross-site top-level document navigation directly to /minigames/.../index.html MUST be 403!
	crossDocReq := loopbackReq(http.MethodGet, impResp.Game.EntryURL, nil)
	crossDocReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossDocReq.Header.Set("Sec-Fetch-Mode", "navigate")
	crossDocReq.Header.Set("Sec-Fetch-Dest", "document")
	crossDocRec := httptest.NewRecorder()
	studioMux.ServeHTTP(crossDocRec, crossDocReq)
	if crossDocRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site top-level navigation to minigame HTML, got %d", crossDocRec.Code)
	}

	// Cross-site generic fetch/XHR (Sec-Fetch-Dest: empty, e.g. from external sandboxed srcdoc) MUST be 403!
	crossFetchReq := loopbackReq(http.MethodGet, "/minigames/local-my-minigame/"+impResp.Game.VersionTag+"/game.json", nil)
	crossFetchReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossFetchReq.Header.Set("Sec-Fetch-Mode", "cors")
	crossFetchReq.Header.Set("Sec-Fetch-Dest", "empty")
	crossFetchReq.Header.Set("Origin", "null")
	crossFetchRec := httptest.NewRecorder()
	studioMux.ServeHTTP(crossFetchRec, crossFetchReq)
	if crossFetchRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site Sec-Fetch-Dest: empty fetch to /minigames/*, got %d", crossFetchRec.Code)
	}

	// External Origin on /minigames/* MUST be 403!
	extOriginReq := loopbackReq(http.MethodGet, "/minigames/sdk/pet-game-sdk.js", nil)
	extOriginReq.Header.Set("Origin", "https://evil.example")
	extOriginRec := httptest.NewRecorder()
	studioMux.ServeHTTP(extOriginRec, extOriginReq)
	if extOriginRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for external Origin on minigame asset, got %d", extOriginRec.Code)
	}

	// 4. External Referer hitting /minigames/* cross-site must still be blocked (403).
	extRefReq := loopbackReq(http.MethodGet, "/minigames/sdk/pet-game-sdk.js", nil)
	extRefReq.Header.Set("Sec-Fetch-Site", "cross-site")
	extRefReq.Header.Set("Referer", "https://evil.example/steal")
	extRefRec := httptest.NewRecorder()
	studioMux.ServeHTTP(extRefRec, extRefReq)
	if extRefRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site minigame fetch with external referer, got %d", extRefRec.Code)
	}

	// 5. Sandboxed iframe trying to call /api/studio/minigames or POST /api/minigames/{id}/score with Origin: null / cross-site MUST be 403!
	apiGetReq := loopbackReq(http.MethodGet, "/api/studio/minigames", nil)
	apiGetReq.Header.Set("Sec-Fetch-Site", "cross-site")
	apiGetReq.Header.Set("Origin", "null")
	apiGetRec := httptest.NewRecorder()
	studioMux.ServeHTTP(apiGetRec, apiGetReq)
	if apiGetRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site /api/studio/minigames, got %d", apiGetRec.Code)
	}

	scoreNullReq := loopbackReq(http.MethodPost, "/api/minigames/local-my-minigame/score", strings.NewReader(`{"score":999}`))
	scoreNullReq.Header.Set("Origin", "null")
	scoreNullRec := httptest.NewRecorder()
	studioMux.ServeHTTP(scoreNullRec, scoreNullReq)
	if scoreNullRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Origin: null POST /api/minigames/{id}/score, got %d", scoreNullRec.Code)
	}

	// 6. Legitimate host-origin POST /api/minigames/{id}/score succeeds.
	scoreOkReq := loopbackReq(http.MethodPost, "/api/minigames/local-my-minigame/score", strings.NewReader(`{"score":777}`))
	scoreOkReq.Header.Set("Origin", "http://127.0.0.1:18080")
	scoreOkRec := httptest.NewRecorder()
	studioMux.ServeHTTP(scoreOkRec, scoreOkReq)
	if scoreOkRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for loopback host score report, got %d: %s", scoreOkRec.Code, scoreOkRec.Body.String())
	}
}

func makeMinigameTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 240, G: 180, B: 70, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestMinigameCoverUploadServeResetAndLive2DDeleteCleanup(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	gamesDir := filepath.Join(root, "minigames")
	l2dDir := filepath.Join(root, "live2d")
	if err := os.MkdirAll(gamesDir, 0o755); err != nil {
		t.Fatalf("mkdir minigames: %v", err)
	}
	pngBytes := makeMinigameTestPNG(t, 64, 64)
	for _, m := range []struct{ id, name string }{
		{"muxiaokui", "默认形象"},
		{"local-del-char", "待删角色"},
	} {
		dir := filepath.Join(l2dDir, m.id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir live2d %s: %v", m.id, err)
		}
		_ = os.WriteFile(filepath.Join(dir, "m.model3.json"), []byte(`{"Version":3,"FileReferences":{"Moc":"m.moc3","Textures":["t.png"]}}`), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "m.moc3"), []byte("MOC3stub"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "t.png"), pngBytes, 0o644)
		_ = os.WriteFile(filepath.Join(dir, "live2d-meta.json"), []byte(`{"id":"`+m.id+`","name":"`+m.name+`","entryFile":"m.model3.json"}`), 0o644)
	}

	mgMgr := minigame.NewManager(gamesDir, st)
	l2dMgr := live2d.NewManager(l2dDir, st)
	petSync := NewPetSyncHub()
	sseCh, unsubscribe := petSync.Subscribe()
	defer unsubscribe()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: true,
		Minigames:    mgMgr,
		Live2D:       l2dMgr,
		PetSync:      petSync,
	})
	drainMinigamesUpdated := func(step string) {
		t.Helper()
		for {
			select {
			case ev := <-sseCh:
				if ev.Type == "minigames_updated" {
					return
				}
			default:
				t.Fatalf("expected minigames_updated SSE broadcast after %s", step)
			}
		}
	}

	// 1. Import template zip so we have a valid game to test cover override + bindings.
	tplBytes, err := minigame.BuildTemplateZip()
	if err != nil {
		t.Fatalf("BuildTemplateZip: %v", err)
	}
	imp, err := mgMgr.ImportZip(context.Background(), bytes.NewReader(tplBytes), int64(len(tplBytes)), "", "local-del-char", false)
	if err != nil {
		t.Fatalf("ImportZip: %v", err)
	}
	gameID := imp.Game.ID

	// 1b. HTTP POST /api/studio/minigames/import validates overwrite flag strictly, rejects 409 without overwrite,
	// succeeds with overwrite=true/1 broadcasting SSE, and rejects broken overwrite zip with 400 + diagnostics + no SSE.
	uploadZip := func(payload []byte, overwriteVal string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fp, _ := mw.CreateFormFile("file", "template.zip")
		_, _ = fp.Write(payload)
		if overwriteVal != "" {
			_ = mw.WriteField("overwrite", overwriteVal)
		}
		_ = mw.Close()
		req := loopbackReq(http.MethodPost, "/api/studio/minigames/import", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	invalidOvRec := uploadZip(tplBytes, "yes")
	if invalidOvRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid overwrite=yes, got %d: %s", invalidOvRec.Code, invalidOvRec.Body.String())
	}
	dupRec := uploadZip(tplBytes, "")
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate HTTP import without overwrite, got %d: %s", dupRec.Code, dupRec.Body.String())
	}
	ovRec := uploadZip(tplBytes, "1")
	if ovRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on duplicate HTTP import with overwrite=1, got %d: %s", ovRec.Code, ovRec.Body.String())
	}
	var ovResp protocol.ImportMinigameResponse
	if err := json.NewDecoder(ovRec.Body).Decode(&ovResp); err != nil || ovResp.Game.ID != gameID {
		t.Fatalf("unexpected overwrite import JSON response: err=%v resp=%+v", err, ovResp)
	}
	drainMinigamesUpdated("overwrite import")

	// Broken manifest overwrite zip returns 400 with diagnostics and emits NO SSE event.
	var brokenZipBuf bytes.Buffer
	zw := zip.NewWriter(&brokenZipBuf)
	f, _ := zw.Create("game.json")
	_, _ = f.Write([]byte(`{"protocolVersion":1,"id":"local-my-minigame","name":"坏包","version":"9.0.0","entry":"missing.html","frame":{"orientation":"portrait","baseWidth":360,"baseHeight":560},"events":[]}`))
	_ = zw.Close()
	brokenOvRec := uploadZip(brokenZipBuf.Bytes(), "true")
	if brokenOvRec.Code != http.StatusBadRequest || !strings.Contains(brokenOvRec.Body.String(), "diagnostics") {
		t.Fatalf("expected 400 with diagnostics on broken overwrite zip, got %d: %s", brokenOvRec.Code, brokenOvRec.Body.String())
	}
	select {
	case ev := <-sseCh:
		t.Fatalf("expected NO SSE broadcast after failed overwrite import, got %+v", ev)
	default:
	}

	// 1c. HTTP PUT /api/studio/minigames/{id}/bindings accepts canonical eventKey and legacy eventId,
	// while rejecting conflicting eventKey+eventId and unknown fields with 400.
	putBindings := func(body string) *httptest.ResponseRecorder {
		req := loopbackReq(http.MethodPut, "/api/studio/minigames/"+gameID+"/bindings", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	okBindRec := putBindings(`{"globalThrottleMs":3000,"bindings":[{"eventKey":"round_start","enabled":true,"mode":"custom","custom":{"bubbleText":"开局冲！","durationMs":2000}}]}`)
	if okBindRec.Code != http.StatusOK || !strings.Contains(okBindRec.Body.String(), `"eventKey":"round_start"`) {
		t.Fatalf("expected 200 canonical bindings save, got %d: %s", okBindRec.Code, okBindRec.Body.String())
	}
	drainMinigamesUpdated("canonical bindings put")

	legacyBindRec := putBindings(`{"globalThrottleMs":3000,"bindings":[{"eventId":"round_start","enabled":true,"mode":"custom","custom":{"bubbleText":"兼容旧键","durationMs":2000}}]}`)
	if legacyBindRec.Code != http.StatusOK || !strings.Contains(legacyBindRec.Body.String(), `"eventKey":"round_start"`) || strings.Contains(legacyBindRec.Body.String(), `"eventId"`) {
		t.Fatalf("expected 200 normalized legacy eventId -> eventKey, got %d: %s", legacyBindRec.Code, legacyBindRec.Body.String())
	}
	drainMinigamesUpdated("legacy bindings put")

	conflictBindRec := putBindings(`{"globalThrottleMs":3000,"bindings":[{"eventKey":"round_start","eventId":"catch_fish","enabled":true,"mode":"custom"}]}`)
	if conflictBindRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for conflicting eventKey and eventId, got %d: %s", conflictBindRec.Code, conflictBindRec.Body.String())
	}
	unknownFieldBindRec := putBindings(`{"globalThrottleMs":3000,"bindings":[{"eventKey":"round_start","enabled":true,"mode":"custom","unexpectedTypo":123}]}`)
	if unknownFieldBindRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown field inside binding object, got %d: %s", unknownFieldBindRec.Code, unknownFieldBindRec.Body.String())
	}

	// 2. Reject invalid SVG, fake PNG header (400), and >8MB upload (413) on POST /api/studio/minigames/{id}/cover.
	var svgBuf bytes.Buffer
	svgMW := multipart.NewWriter(&svgBuf)
	svgPart, _ := svgMW.CreateFormFile("file", "bad.svg")
	_, _ = svgPart.Write([]byte(`<svg onload="alert(1)"></svg>`))
	_ = svgMW.Close()
	badReq := loopbackReq(http.MethodPost, "/api/studio/minigames/"+gameID+"/cover", &svgBuf)
	badReq.Header.Set("Content-Type", svgMW.FormDataContentType())
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for SVG cover upload, got %d: %s", badRec.Code, badRec.Body.String())
	}

	var fakePNGBuf bytes.Buffer
	fakePNGMW := multipart.NewWriter(&fakePNGBuf)
	fakePNGPart, _ := fakePNGMW.CreateFormFile("file", "fake.png")
	_, _ = fakePNGPart.Write([]byte("\x89PNG\r\n\x1a\nnot-a-valid-png"))
	_ = fakePNGMW.Close()
	fakeReq := loopbackReq(http.MethodPost, "/api/studio/minigames/"+gameID+"/cover", &fakePNGBuf)
	fakeReq.Header.Set("Content-Type", fakePNGMW.FormDataContentType())
	fakeRec := httptest.NewRecorder()
	mux.ServeHTTP(fakeRec, fakeReq)
	if fakeRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for fake PNG cover upload, got %d: %s", fakeRec.Code, fakeRec.Body.String())
	}

	var bigBuf bytes.Buffer
	bigMW := multipart.NewWriter(&bigBuf)
	bigPart, _ := bigMW.CreateFormFile("file", "huge.png")
	_, _ = bigPart.Write(make([]byte, minigame.MaxOverrideAssetBytes+1024))
	_ = bigMW.Close()
	bigReq := loopbackReq(http.MethodPost, "/api/studio/minigames/"+gameID+"/cover", &bigBuf)
	bigReq.Header.Set("Content-Type", bigMW.FormDataContentType())
	bigRec := httptest.NewRecorder()
	mux.ServeHTTP(bigRec, bigReq)
	if bigRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >8MB cover upload, got %d: %s", bigRec.Code, bigRec.Body.String())
	}

	// 3. Upload valid PNG cover and verify public GET /minigames/{id}/cover?v=... serves with sandbox CSP + immutable cache.
	var pngBuf bytes.Buffer
	pngMW := multipart.NewWriter(&pngBuf)
	pngPart, _ := pngMW.CreateFormFile("file", "icon.png")
	_, _ = pngPart.Write(pngBytes)
	_ = pngMW.Close()
	upReq := loopbackReq(http.MethodPost, "/api/studio/minigames/"+gameID+"/cover", &pngBuf)
	upReq.Header.Set("Content-Type", pngMW.FormDataContentType())
	upRec := httptest.NewRecorder()
	mux.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for PNG cover upload, got %d: %s", upRec.Code, upRec.Body.String())
	}
	var upView protocol.MinigameView
	if err := json.NewDecoder(upRec.Body).Decode(&upView); err != nil {
		t.Fatalf("decode cover upload view: %v", err)
	}
	if !upView.CoverOverridden || !strings.HasPrefix(upView.CoverURL, "/minigames/"+gameID+"/cover?v=") {
		t.Fatalf("expected overridden cover URL, got overridden=%v url=%q", upView.CoverOverridden, upView.CoverURL)
	}

	getCoverReq := loopbackReq(http.MethodGet, upView.CoverURL, nil)
	getCoverRec := httptest.NewRecorder()
	mux.ServeHTTP(getCoverRec, getCoverReq)
	if getCoverRec.Code != http.StatusOK {
		t.Fatalf("GET cover expected 200, got %d: %s", getCoverRec.Code, getCoverRec.Body.String())
	}
	if csp := getCoverRec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox; default-src 'none'") {
		t.Fatalf("unexpected cover CSP: %q", csp)
	}
	if corp := getCoverRec.Header().Get("Cross-Origin-Resource-Policy"); corp != "cross-origin" {
		t.Fatalf("expected CORP cross-origin on cover, got %q", corp)
	}
	if cc := getCoverRec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("expected immutable cache-control for matched vTag, got %q", cc)
	}
	drainMinigamesUpdated("upload cover")

	// Missing/mismatched ?v= must downgrade to non-immutable cache, and cross-site document nav / external Origin must be 403.
	staleCoverRec := httptest.NewRecorder()
	mux.ServeHTTP(staleCoverRec, loopbackReq(http.MethodGet, "/minigames/"+gameID+"/cover?v=stale000", nil))
	if staleCoverRec.Code != http.StatusOK || strings.Contains(staleCoverRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("expected 200 non-immutable for stale ?v=, got code=%d cc=%q", staleCoverRec.Code, staleCoverRec.Header().Get("Cache-Control"))
	}
	extCoverReq := loopbackReq(http.MethodGet, "/minigames/"+gameID+"/cover", nil)
	extCoverReq.Header.Set("Origin", "https://evil.example")
	extCoverRec := httptest.NewRecorder()
	mux.ServeHTTP(extCoverRec, extCoverReq)
	if extCoverRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for external Origin on cover, got %d", extCoverRec.Code)
	}
	crossDocCoverReq := loopbackReq(http.MethodGet, "/minigames/"+gameID+"/cover", nil)
	crossDocCoverReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossDocCoverReq.Header.Set("Sec-Fetch-Dest", "document")
	crossDocCoverRec := httptest.NewRecorder()
	mux.ServeHTTP(crossDocCoverRec, crossDocCoverReq)
	if crossDocCoverRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site document nav to cover, got %d", crossDocCoverRec.Code)
	}

	// 4. DELETE /api/studio/minigames/{id}/cover resets override and broadcasts minigames_updated.
	delCoverRec := httptest.NewRecorder()
	mux.ServeHTTP(delCoverRec, loopbackReq(http.MethodDelete, "/api/studio/minigames/"+gameID+"/cover", nil))
	if delCoverRec.Code != http.StatusOK {
		t.Fatalf("DELETE cover expected 200, got %d: %s", delCoverRec.Code, delCoverRec.Body.String())
	}
	var resetView protocol.MinigameView
	if err := json.NewDecoder(delCoverRec.Body).Decode(&resetView); err != nil {
		t.Fatalf("decode reset cover view: %v", err)
	}
	if resetView.CoverOverridden {
		t.Fatalf("expected CoverOverridden=false after reset")
	}
	drainMinigamesUpdated("delete cover")

	// 5. Save character-scoped minigame bindings for local-del-char, delete Live2D model, verify bindings cleared + SSE broadcast.
	if _, err := mgMgr.SaveBindings(context.Background(), gameID, "local-del-char", protocol.UpdateMinigameBindingsRequest{
		Bindings: []protocol.MinigameEventBinding{{
			EventKey: "round_start",
			Enabled:  true,
			Mode:     "custom",
			Custom:   &protocol.MinigameCustomReaction{BubbleText: "加油！", DurationMS: 2000},
		}},
	}); err != nil {
		t.Fatalf("SaveBindings(local-del-char): %v", err)
	}
	delCharRec := httptest.NewRecorder()
	mux.ServeHTTP(delCharRec, loopbackReq(http.MethodDelete, "/api/studio/live2d/local-del-char", nil))
	if delCharRec.Code != http.StatusOK {
		t.Fatalf("DELETE live2d model expected 200, got %d: %s", delCharRec.Code, delCharRec.Body.String())
	}
	if _, hasAfter, err := mgMgr.ExportCharacterBindingsJSON(context.Background(), "local-del-char"); err != nil || hasAfter {
		t.Fatalf("expected minigame bindings cleared after deleting live2d model, got hasAfter=%v err=%v", hasAfter, err)
	}
	drainMinigamesUpdated("delete live2d character")
}
