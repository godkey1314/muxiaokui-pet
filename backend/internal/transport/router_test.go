package transport

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muxiaokui-companion/internal/buildinfo"
	"muxiaokui-companion/internal/bundle"
	"muxiaokui-companion/internal/diaglog"
	"muxiaokui-companion/internal/engine"
	"muxiaokui-companion/internal/envcheck"
	"muxiaokui-companion/internal/lifecycle"
	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/modelmgr"
	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/petassets"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/stt"
	"muxiaokui-companion/internal/provider/tts"
	"muxiaokui-companion/internal/provider/voice"
	"muxiaokui-companion/internal/sensory"
	"muxiaokui-companion/internal/store"
	"muxiaokui-companion/internal/updater"
)

func setupTestMux(t *testing.T, enableStudio bool) http.Handler {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       filepath.Join(root, ".runtime"),
		DefaultModelsDir: filepath.Join(root, "models"),
	}, st, logger)
	t.Cleanup(mgr.Shutdown)

	det := envcheck.NewDetector(filepath.Join(root, ".runtime"), filepath.Join(root, ".dsh-home"), nil)
	sensorySvc := sensory.NewService(st, mgr, nil, logger)
	updaterSvc := updater.NewService(updater.Config{
		BaseDir:    root,
		RuntimeDir: filepath.Join(root, ".runtime"),
		DataDir:    filepath.Join(root, "data"),
		Settings:   st,
		BackupDB:   st.BackupTo,
		Logger:     logger,
	})
	t.Cleanup(updaterSvc.Shutdown)
	return NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: enableStudio,
		Env:          det,
		Models:       mgr,
		Sensory:      sensorySvc,
		Updater:      updaterSvc,
	})
}

func loopbackReq(method, path string, body io.Reader) *http.Request {
	return httptest.NewRequest(method, "http://127.0.0.1:18080"+path, body)
}

func TestHealthEndpoint(t *testing.T) {
	mux := setupTestMux(t, true)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, loopbackReq(http.MethodGet, "/api/health", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if rec.Header().Get("X-Request-Id") == "" {
		t.Fatalf("expected X-Request-Id header")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", rec.Header().Get("Cache-Control"))
	}

	var got protocol.HealthResponse
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Status != "ok" || got.Service != serviceName || got.Version != buildinfo.Current().Version {
		t.Fatalf("unexpected health response: %+v", got)
	}
}

func TestAppVersionEndpointAndSecurityGuard(t *testing.T) {
	mux := setupTestMux(t, false)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, loopbackReq(http.MethodGet, "/api/app/version", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 on player-only mux, got %d", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Request-Id") == "" {
		t.Fatalf("expected security headers on /api/app/version, got cc=%q reqId=%q", rec.Header().Get("Cache-Control"), rec.Header().Get("X-Request-Id"))
	}
	var got protocol.AppVersionResponse
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode version response: %v", err)
	}
	want := buildinfo.Current()
	if got.Service != serviceName || got.Version != want.Version || got.Commit != want.Commit || got.Channel != want.Channel || got.OS != want.OS || got.Arch != want.Arch {
		t.Fatalf("unexpected /api/app/version response: got=%+v want=%+v", got, want)
	}

	crossReq := loopbackReq(http.MethodGet, "/api/app/version", nil)
	crossReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossRec := httptest.NewRecorder()
	mux.ServeHTTP(crossRec, crossReq)
	if crossRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site /api/app/version, got %d", crossRec.Code)
	}
}

func TestUpdateEndpointsStageLocalAndSecurityGuard(t *testing.T) {
	mux := setupTestMux(t, false)

	// 1. GET /api/app/update/status returns initial idle state.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, loopbackReq(http.MethodGet, "/api/app/update/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/app/update/status got %d: %s", rec.Code, rec.Body.String())
	}
	var st protocol.UpdateStatus
	if err := json.NewDecoder(rec.Body).Decode(&st); err != nil {
		t.Fatalf("decode update status: %v", err)
	}
	if st.State != protocol.UpdateStateIdle {
		t.Fatalf("expected idle state, got %+v", st)
	}

	// 2. PUT /api/app/update/config rejects insecure non-loopback HTTP URL and persists valid HTTPS URL.
	badCfgReq := loopbackReq(http.MethodPut, "/api/app/update/config", strings.NewReader(`{"manifestUrl":"http://evil.example/latest.json","channel":"release","autoCheck":true}`))
	badCfgReq.Header.Set("Content-Type", "application/json")
	badCfgReq.Header.Set("Origin", "http://127.0.0.1:18080")
	badCfgRec := httptest.NewRecorder()
	mux.ServeHTTP(badCfgRec, badCfgReq)
	if badCfgRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-HTTPS manifestUrl, got %d: %s", badCfgRec.Code, badCfgRec.Body.String())
	}

	okCfgReq := loopbackReq(http.MethodPut, "/api/app/update/config", strings.NewReader(`{"manifestUrl":"https://dl.example.com/releases/latest.json","channel":"release","autoCheck":false}`))
	okCfgReq.Header.Set("Content-Type", "application/json")
	okCfgReq.Header.Set("Origin", "http://127.0.0.1:18080")
	okCfgRec := httptest.NewRecorder()
	mux.ServeHTTP(okCfgRec, okCfgReq)
	if okCfgRec.Code != http.StatusOK {
		t.Fatalf("expected 200 saving valid update config, got %d: %s", okCfgRec.Code, okCfgRec.Body.String())
	}

	// 2b. Partial PUT /api/app/update/config with only {"autoCheck": true} must preserve existing manifestUrl and channel.
	patchCfgReq := loopbackReq(http.MethodPut, "/api/app/update/config", strings.NewReader(`{"autoCheck":true}`))
	patchCfgReq.Header.Set("Content-Type", "application/json")
	patchCfgReq.Header.Set("Origin", "http://127.0.0.1:18080")
	patchCfgRec := httptest.NewRecorder()
	mux.ServeHTTP(patchCfgRec, patchCfgReq)
	if patchCfgRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for partial autoCheck patch, got %d: %s", patchCfgRec.Code, patchCfgRec.Body.String())
	}
	var patchedCfg protocol.UpdateConfig
	if err := json.Unmarshal(patchCfgRec.Body.Bytes(), &patchedCfg); err != nil {
		t.Fatalf("decode patched update config: %v", err)
	}
	if patchedCfg.ManifestURL != "https://dl.example.com/releases/latest.json" || patchedCfg.Channel != "release" || !patchedCfg.AutoCheck {
		t.Fatalf("partial autoCheck patch must preserve manifestUrl and channel, got %+v", patchedCfg)
	}

	// 3. POST /api/app/update/stage-local accepts valid .mkupdate archive and rejects disallowed extensions.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	w, err := zw.Create("app/player-dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("<html>patched</html>"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	var mpBody bytes.Buffer
	mw := multipart.NewWriter(&mpBody)
	fw, err := mw.CreateFormFile("file", "muxiaokui-patch-0.2.0.mkupdate")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(zipBuf.Bytes())
	_ = mw.Close()

	upReq := loopbackReq(http.MethodPost, "/api/app/update/stage-local", &mpBody)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.Header.Set("Origin", "http://127.0.0.1:18080")
	upRec := httptest.NewRecorder()
	mux.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusOK {
		t.Fatalf("expected 200 staging local .mkupdate, got %d: %s", upRec.Code, upRec.Body.String())
	}
	var stagedSt protocol.UpdateStatus
	if err := json.NewDecoder(upRec.Body).Decode(&stagedSt); err != nil {
		t.Fatalf("decode staged status: %v", err)
	}
	if stagedSt.State != protocol.UpdateStateStaged || stagedSt.Staged == nil || stagedSt.Staged.Source != "local" {
		t.Fatalf("expected staged local patch status, got %+v", stagedSt)
	}

	// Disallowed upload extension (.exe) must be rejected with 400.
	var badExtBody bytes.Buffer
	badExtMW := multipart.NewWriter(&badExtBody)
	badFW, err := badExtMW.CreateFormFile("file", "payload.exe")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = badFW.Write([]byte("MZ"))
	_ = badExtMW.Close()
	badExtReq := loopbackReq(http.MethodPost, "/api/app/update/stage-local", &badExtBody)
	badExtReq.Header.Set("Content-Type", badExtMW.FormDataContentType())
	badExtReq.Header.Set("Origin", "http://127.0.0.1:18080")
	badExtRec := httptest.NewRecorder()
	mux.ServeHTTP(badExtRec, badExtReq)
	if badExtRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for disallowed .exe upload, got %d: %s", badExtRec.Code, badExtRec.Body.String())
	}

	// 4. POST /api/app/update/check rejects invalid override URL with 400.
	chkReq := loopbackReq(http.MethodPost, "/api/app/update/check", strings.NewReader(`{"manifestUrl":"http://127.0.0.1/latest.json"}`))
	chkReq.Header.Set("Content-Type", "application/json")
	chkReq.Header.Set("Origin", "http://127.0.0.1:18080")
	chkRec := httptest.NewRecorder()
	mux.ServeHTTP(chkRec, chkReq)
	if chkRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid override manifestUrl, got %d: %s", chkRec.Code, chkRec.Body.String())
	}

	// 5. POST /api/app/update/download without prior check returns 502 UPDATE_CHECK_FAILED.
	dlReq := loopbackReq(http.MethodPost, "/api/app/update/download", nil)
	dlReq.Header.Set("Origin", "http://127.0.0.1:18080")
	dlRec := httptest.NewRecorder()
	mux.ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 starting download before check, got %d: %s", dlRec.Code, dlRec.Body.String())
	}

	// 6. POST /api/app/update/cancel returns 200 with cancelled=false when idle/staged.
	cancelReq := loopbackReq(http.MethodPost, "/api/app/update/cancel", nil)
	cancelReq.Header.Set("Origin", "http://127.0.0.1:18080")
	cancelRec := httptest.NewRecorder()
	mux.ServeHTTP(cancelRec, cancelReq)
	if cancelRec.Code != http.StatusOK || !strings.Contains(cancelRec.Body.String(), `"cancelled":false`) {
		t.Fatalf("unexpected cancel response: code=%d body=%s", cancelRec.Code, cancelRec.Body.String())
	}

	// 7. POST /api/app/update/apply rejects invalid relaunchMode with 400.
	applyBadReq := loopbackReq(http.MethodPost, "/api/app/update/apply", strings.NewReader(`{"relaunchMode":"shell"}`))
	applyBadReq.Header.Set("Content-Type", "application/json")
	applyBadReq.Header.Set("Origin", "http://127.0.0.1:18080")
	applyBadRec := httptest.NewRecorder()
	mux.ServeHTTP(applyBadRec, applyBadReq)
	if applyBadRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid relaunchMode, got %d: %s", applyBadRec.Code, applyBadRec.Body.String())
	}

	// Cross-site request to update status must be blocked.
	crossUp := loopbackReq(http.MethodGet, "/api/app/update/status", nil)
	crossUp.Header.Set("Sec-Fetch-Site", "cross-site")
	crossUpRec := httptest.NewRecorder()
	mux.ServeHTTP(crossUpRec, crossUp)
	if crossUpRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site /api/app/update/status, got %d", crossUpRec.Code)
	}
}

func TestSecurityMiddlewareBlocksDNSRebindingAndCSRF(t *testing.T) {
	mux := setupTestMux(t, true)

	// Non-loopback Host header (DNS rebinding) -> 403
	evilHostReq := httptest.NewRequest(http.MethodGet, "http://evil.example/api/health", nil)
	rec1 := httptest.NewRecorder()
	mux.ServeHTTP(rec1, evilHostReq)
	if rec1.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback host, got %d", rec1.Code)
	}

	// Cross-site GET via Sec-Fetch-Site must ALSO be blocked (prevents local /api/env?refresh=1 DoS).
	crossGetReq := loopbackReq(http.MethodGet, "/api/health", nil)
	crossGetReq.Header.Set("Sec-Fetch-Site", "cross-site")
	recGet := httptest.NewRecorder()
	mux.ServeHTTP(recGet, crossGetReq)
	if recGet.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site GET, got %d", recGet.Code)
	}

	// Cross-site POST via Sec-Fetch-Site -> 403
	csrfReq := loopbackReq(http.MethodPost, "/api/models/sensevoice-small-int8/cancel", nil)
	csrfReq.Header.Set("Sec-Fetch-Site", "cross-site")
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, csrfReq)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site POST, got %d", rec2.Code)
	}

	// External Origin / Origin: null / External Referer fallback on POST -> 403
	for _, tc := range []struct {
		name   string
		header string
		value  string
	}{
		{"external origin", "Origin", "https://attacker.com"},
		{"null origin", "Origin", "null"},
		{"userinfo origin", "Origin", "http://user@127.0.0.1:5174"},
		{"external referer", "Referer", "https://attacker.com/form"},
	} {
		req := loopbackReq(http.MethodPost, "/api/models/sensevoice-small-int8/cancel", nil)
		req.Header.Set(tc.header, tc.value)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403, got %d", tc.name, rec.Code)
		}
	}

	// Same-machine loopback Origin (Vite dev server) -> allowed (200)
	localOriginReq := loopbackReq(http.MethodPost, "/api/models/sensevoice-small-int8/cancel", nil)
	localOriginReq.Header.Set("Origin", "http://127.0.0.1:5174")
	rec4 := httptest.NewRecorder()
	mux.ServeHTTP(rec4, localOriginReq)
	if rec4.Code != http.StatusOK {
		t.Fatalf("expected 200 for loopback origin POST, got %d", rec4.Code)
	}
}

func TestModelsAndSensoryRESTEndpoints(t *testing.T) {
	mux := setupTestMux(t, true)

	// GET /api/models
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, loopbackReq(http.MethodGet, "/api/models", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /api/models, got %d", rec.Code)
	}
	var modelsResp protocol.ModelsResponse
	if err := json.NewDecoder(rec.Body).Decode(&modelsResp); err != nil {
		t.Fatalf("decode models: %v", err)
	}
	if len(modelsResp.Items) == 0 {
		t.Fatalf("expected default catalog models")
	}

	// PUT /api/models/dir with trailing extra JSON object -> 400
	trailReq := loopbackReq(http.MethodPut, "/api/models/dir", bytes.NewBufferString(`{"modelsDir":"./m"}{"extra":1}`))
	trailRec := httptest.NewRecorder()
	mux.ServeHTTP(trailRec, trailReq)
	if trailRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on trailing json garbage, got %d", trailRec.Code)
	}

	// PUT /api/models/dir with empty dir -> 400
	badReq := loopbackReq(http.MethodPut, "/api/models/dir", bytes.NewBufferString(`{"modelsDir":""}`))
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on empty modelsDir, got %d", badRec.Code)
	}

	// PUT /api/sensory/tts with secret -> 200 & masked
	updReq := loopbackReq(http.MethodPut, "/api/sensory/tts", bytes.NewBufferString(
		`{"mode":"api","providerId":"custom","endpoint":"https://example.com/tts","model":"tts-1","voice":"v1","apiKey":"sk-live-secret-5555"}`,
	))
	updRec := httptest.NewRecorder()
	mux.ServeHTTP(updRec, updReq)
	if updRec.Code != http.StatusOK {
		t.Fatalf("expected 200 updating sensory tts, got %d: %s", updRec.Code, updRec.Body.String())
	}
	if strings.Contains(updRec.Body.String(), "sk-live-secret") {
		t.Fatalf("plaintext api key leaked in response body!")
	}

	// PUT /api/sensory/brain -> 400 (brain belongs to DSH)
	brainReq := loopbackReq(http.MethodPut, "/api/sensory/brain", bytes.NewBufferString(`{"mode":"local"}`))
	brainRec := httptest.NewRecorder()
	mux.ServeHTTP(brainRec, brainReq)
	if brainRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for brain slot, got %d", brainRec.Code)
	}

	// PUT /api/models/dir success path + oversized JSON body -> 413
	validDir := t.TempDir()
	okBody, err := json.Marshal(protocol.SetModelsDirRequest{ModelsDir: validDir})
	if err != nil {
		t.Fatalf("marshal dir req: %v", err)
	}
	okDirRec := httptest.NewRecorder()
	mux.ServeHTTP(okDirRec, loopbackReq(http.MethodPut, "/api/models/dir", bytes.NewReader(okBody)))
	if okDirRec.Code != http.StatusOK {
		t.Fatalf("expected 200 setting valid models dir, got %d: %s", okDirRec.Code, okDirRec.Body.String())
	}

	oversized := `{"modelsDir":"` + strings.Repeat("a", maxJSONBytes+64) + `"}`
	largeRec := httptest.NewRecorder()
	mux.ServeHTTP(largeRec, loopbackReq(http.MethodPut, "/api/models/dir", strings.NewReader(oversized)))
	if largeRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on oversized json body, got %d", largeRec.Code)
	}

	// DELETE /api/models/{id} -> 200 for known model, 404 for unknown
	delRec := httptest.NewRecorder()
	mux.ServeHTTP(delRec, loopbackReq(http.MethodDelete, "/api/models/sensevoice-small-int8", nil))
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting known model, got %d", delRec.Code)
	}
	delUnknownRec := httptest.NewRecorder()
	mux.ServeHTTP(delUnknownRec, loopbackReq(http.MethodDelete, "/api/models/does-not-exist", nil))
	if delUnknownRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting unknown model, got %d", delUnknownRec.Code)
	}

	// Public runtime & sensory endpoints -> 200
	rtRec := httptest.NewRecorder()
	mux.ServeHTTP(rtRec, loopbackReq(http.MethodGet, "/api/runtime", nil))
	if rtRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/runtime, got %d", rtRec.Code)
	}
	testRec := httptest.NewRecorder()
	mux.ServeHTTP(testRec, loopbackReq(http.MethodPost, "/api/sensory/stt/test", nil))
	if testRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for stt test, got %d", testRec.Code)
	}
	deprecatedAvatarRec := httptest.NewRecorder()
	mux.ServeHTTP(deprecatedAvatarRec, loopbackReq(http.MethodPost, "/api/sensory/avatar/test", nil))
	if deprecatedAvatarRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for deprecated avatar slot, got %d", deprecatedAvatarRec.Code)
	}
}

func TestReleaseModeStripsStudioRoutes(t *testing.T) {
	mux := setupTestMux(t, false)

	// Player-safe routes still work in release mode (models, runtime inspection/bootstrap, sensory test).
	modelsRec := httptest.NewRecorder()
	mux.ServeHTTP(modelsRec, loopbackReq(http.MethodGet, "/api/models", nil))
	if modelsRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/models in release mode, got %d", modelsRec.Code)
	}
	rtRec := httptest.NewRecorder()
	mux.ServeHTTP(rtRec, loopbackReq(http.MethodGet, "/api/runtime", nil))
	if rtRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/runtime in release mode, got %d", rtRec.Code)
	}
	testRec := httptest.NewRecorder()
	mux.ServeHTTP(testRec, loopbackReq(http.MethodPost, "/api/sensory/stt/test", nil))
	if testRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/sensory/stt/test in release mode, got %d", testRec.Code)
	}

	// Studio-only single-item debug routes (and removed legacy /api/studio/runtime* routes) must be 404 in release mode.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/studio/runtime"},
		{http.MethodPost, "/api/studio/runtime/bootstrap"},
		{http.MethodPost, "/api/studio/runtime/bootstrap/cancel"},
		{http.MethodPost, "/api/studio/runtime/runtime-node/install"},
		{http.MethodPost, "/api/studio/runtime/runtime-node/cancel"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, loopbackReq(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %s %s when EnableStudio=false, got %d", tc.method, tc.path, rec.Code)
		}
	}
}

type blockingRouterRunner struct {
	mu      sync.Mutex
	npmArgs []string
	started chan struct{}
}

func (r *blockingRouterRunner) RunWithEnv(ctx context.Context, _ []string, _, _ string, args ...string) ([]byte, error) {
	if len(args) == 1 && (args[0] == "-v" || args[0] == "--version" || args[0] == "-version") {
		if args[0] == "-v" {
			return []byte("v24.24.0"), nil
		}
		return []byte("v1.0.0"), nil
	}
	isNPM := strings.Contains(strings.Join(args, " "), "npm-cli.js")
	if isNPM {
		r.mu.Lock()
		r.npmArgs = append([]string(nil), args...)
		r.mu.Unlock()
		// Only the DSH npm install signals; parallel voice chains block independently on ctx.
		select {
		case r.started <- struct{}{}:
		default:
		}
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (r *blockingRouterRunner) hasRegistryFlag() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.npmArgs {
		if strings.HasPrefix(a, "--registry=") {
			return true
		}
	}
	return false
}

func TestRuntimeBootstrapRoutes(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	dshHome := filepath.Join(root, ".dsh-home")
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Pre-place dummy portable node/npm-cli.js plus ready sibling runtimes so parallel bootstrap
	// branches skip without network I/O and only DSH blocks inside blockingRouterRunner.
	for _, rel := range []string{
		"node/node.exe",
		"node/node_modules/npm/bin/npm-cli.js",
		"uv/uv.exe",
		"python/cpython-3.12/python.exe",
		"bin/ffmpeg.exe",
		"llama/llama-server.exe",
	} {
		p := filepath.Join(rtDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	stPath := filepath.Join(rtDir, filepath.FromSlash(protocol.SmartTurnModelRelPath))
	if err := os.MkdirAll(filepath.Dir(stPath), 0o755); err != nil {
		t.Fatalf("mkdir smart-turn: %v", err)
	}
	if err := os.WriteFile(stPath, []byte("smart-turn-stub"), 0o644); err != nil {
		t.Fatalf("write smart-turn: %v", err)
	}

	runner := &blockingRouterRunner{started: make(chan struct{}, 1)}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       rtDir,
		DSHHome:          dshHome,
		DefaultModelsDir: filepath.Join(root, "models"),
		CommandRunner:    runner,
		RuntimeCatalog: []modelmgr.CatalogItem{
			{ID: protocol.RuntimeIDSmartTurn, Kind: modelmgr.KindRuntime, Name: "Smart Turn", Version: "v3.2-cpu", RelPath: protocol.SmartTurnModelRelPath, VerifyRelBin: protocol.SmartTurnModelRelPath},
		},
	}, st, logger)
	t.Cleanup(mgr.Shutdown)

	det := envcheck.NewDetector(rtDir, dshHome, nil)
	sensorySvc := sensory.NewService(st, mgr, nil, logger)
	petSync := NewPetSyncHub()
	t.Cleanup(petSync.Close)
	evCh, unsub := petSync.Subscribe()
	if evCh == nil {
		t.Fatalf("expected PetSyncHub subscription channel")
	}
	t.Cleanup(unsub)

	expectRuntimeChanged := func(stage string) {
		t.Helper()
		select {
		case ev := <-evCh:
			if ev.Type != "runtime_changed" {
				t.Fatalf("%s: expected runtime_changed event, got %+v", stage, ev)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s: timed out waiting for runtime_changed event", stage)
		}
	}
	assertNoEvent := func(stage string) {
		t.Helper()
		select {
		case ev := <-evCh:
			t.Fatalf("%s: expected no SSE event, got %+v", stage, ev)
		default:
		}
	}

	// Verify runtime auto-bootstrap routes work even in release mode (EnableStudio=false) for Player.
	mux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: false,
		Env:          det,
		Models:       mgr,
		Sensory:      sensorySvc,
		PetSync:      petSync,
	})

	// Idle cancel returns 200 with cancelled=false and emits no runtime_changed noise.
	idleCancelRec := httptest.NewRecorder()
	mux.ServeHTTP(idleCancelRec, loopbackReq(http.MethodPost, "/api/runtime/bootstrap/cancel", nil))
	if idleCancelRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on idle bootstrap cancel, got %d", idleCancelRec.Code)
	}
	var idleCancelResp protocol.DownloadCancelResponse
	if err := json.NewDecoder(idleCancelRec.Body).Decode(&idleCancelResp); err != nil {
		t.Fatalf("decode idle cancel resp: %v", err)
	}
	if idleCancelResp.Cancelled {
		t.Fatalf("expected cancelled=false when idle")
	}
	assertNoEvent("idle bootstrap cancel")

	// Start bootstrap -> 202 Accepted and publishes runtime_changed.
	startRec := httptest.NewRecorder()
	mux.ServeHTTP(startRec, loopbackReq(http.MethodPost, "/api/runtime/bootstrap", nil))
	if startRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 starting bootstrap, got %d: %s", startRec.Code, startRec.Body.String())
	}
	expectRuntimeChanged("start bootstrap")

	select {
	case <-runner.started:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for bootstrap subprocess to start")
	}
	// Default POST /api/runtime/bootstrap without ?mirror must enable domestic mirror (--registry=...).
	if !runner.hasRegistryFlag() {
		t.Fatalf("expected default /api/runtime/bootstrap to enable domestic mirror (--registry)")
	}

	// Duplicate start while active is an idempotent no-op: 202 Accepted (no busy/409 rejection),
	// running chains keep running untouched, and the handler still publishes runtime_changed.
	dupRec := httptest.NewRecorder()
	mux.ServeHTTP(dupRec, loopbackReq(http.MethodPost, "/api/runtime/bootstrap?mirror=0", nil))
	if dupRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 on duplicate bootstrap start, got %d: %s", dupRec.Code, dupRec.Body.String())
	}
	expectRuntimeChanged("duplicate bootstrap start")

	// Active cancel -> 200 OK with cancelled=true and publishes runtime_changed.
	cancelRec := httptest.NewRecorder()
	mux.ServeHTTP(cancelRec, loopbackReq(http.MethodPost, "/api/runtime/bootstrap/cancel", nil))
	if cancelRec.Code != http.StatusOK {
		t.Fatalf("expected 200 cancelling active bootstrap, got %d", cancelRec.Code)
	}
	var cancelResp protocol.DownloadCancelResponse
	if err := json.NewDecoder(cancelRec.Body).Decode(&cancelResp); err != nil {
		t.Fatalf("decode cancel resp: %v", err)
	}
	if !cancelResp.Cancelled {
		t.Fatalf("expected cancelled=true on active bootstrap cancel")
	}
	expectRuntimeChanged("active bootstrap cancel")

	// Wait until GET /api/runtime reports active=false & cancelled=true.
	waitInactive := func() protocol.RuntimeBootstrapStatus {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			statusRec := httptest.NewRecorder()
			mux.ServeHTTP(statusRec, loopbackReq(http.MethodGet, "/api/runtime", nil))
			if statusRec.Code != http.StatusOK {
				t.Fatalf("expected 200 getting runtime status, got %d", statusRec.Code)
			}
			var listResp protocol.RuntimeListResponse
			if err := json.NewDecoder(statusRec.Body).Decode(&listResp); err != nil {
				t.Fatalf("decode runtime list: %v", err)
			}
			if !listResp.Bootstrap.Active {
				return listResp.Bootstrap
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for bootstrap to become inactive")
		return protocol.RuntimeBootstrapStatus{}
	}
	if st1 := waitInactive(); !st1.Cancelled {
		t.Fatalf("expected bootstrap.cancelled=true after cancel, got %+v", st1)
	}

	// Explicit ?mirror=0 must disable domestic mirror (no --registry flag passed to npm).
	noMirrorRec := httptest.NewRecorder()
	mux.ServeHTTP(noMirrorRec, loopbackReq(http.MethodPost, "/api/runtime/bootstrap?mirror=0", nil))
	if noMirrorRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 starting mirror=0 bootstrap, got %d", noMirrorRec.Code)
	}
	expectRuntimeChanged("start mirror=0 bootstrap")
	select {
	case <-runner.started:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for mirror=0 subprocess")
	}
	if runner.hasRegistryFlag() {
		t.Fatalf("expected /api/runtime/bootstrap?mirror=0 to disable domestic mirror")
	}
	cancel2Rec := httptest.NewRecorder()
	mux.ServeHTTP(cancel2Rec, loopbackReq(http.MethodPost, "/api/runtime/bootstrap/cancel", nil))
	expectRuntimeChanged("cancel mirror=0 bootstrap")
	beforeChat := waitInactive()

	// Invalid ?scope must return 400 INVALID_BOOTSTRAP_SCOPE and emit no event.
	badScopeRec := httptest.NewRecorder()
	mux.ServeHTTP(badScopeRec, loopbackReq(http.MethodPost, "/api/runtime/bootstrap?scope=bogus", nil))
	if badScopeRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid bootstrap scope, got %d: %s", badScopeRec.Code, badScopeRec.Body.String())
	}
	if !strings.Contains(badScopeRec.Body.String(), "INVALID_BOOTSTRAP_SCOPE") {
		t.Fatalf("expected INVALID_BOOTSTRAP_SCOPE error code, got %s", badScopeRec.Body.String())
	}
	for _, scopeName := range []string{"voice-stt", "voice-tts"} {
		if !strings.Contains(badScopeRec.Body.String(), scopeName) {
			t.Fatalf("expected invalid scope message to list %s, got %s", scopeName, badScopeRec.Body.String())
		}
	}
	assertNoEvent("invalid bootstrap scope")

	// Valid ?scope=chat must start cleanly, expose bootstrap.scope="chat", leave voice steps pending
	// (chains are independent; voice is only installed when voice chains are requested),
	// and publish runtime_changed on both start and cancel.
	chatScopeRec := httptest.NewRecorder()
	mux.ServeHTTP(chatScopeRec, loopbackReq(http.MethodPost, "/api/runtime/bootstrap?scope=chat", nil))
	if chatScopeRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 starting chat-scoped bootstrap, got %d: %s", chatScopeRec.Code, chatScopeRec.Body.String())
	}
	expectRuntimeChanged("start chat-scoped bootstrap")
	select {
	case <-runner.started:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for chat-scoped subprocess")
	}
	statusRec := httptest.NewRecorder()
	mux.ServeHTTP(statusRec, loopbackReq(http.MethodGet, "/api/runtime", nil))
	if statusRec.Code != http.StatusOK {
		t.Fatalf("expected 200 getting runtime status, got %d", statusRec.Code)
	}
	var listResp protocol.RuntimeListResponse
	if err := json.NewDecoder(statusRec.Body).Decode(&listResp); err != nil {
		t.Fatalf("decode runtime list: %v", err)
	}
	if listResp.Bootstrap.Scope != protocol.BootstrapScopeChat {
		t.Fatalf("expected bootstrap.scope=%q, got %q", protocol.BootstrapScopeChat, listResp.Bootstrap.Scope)
	}
	// Voice chains are independent and were not requested here: their steps keep exactly the status
	// left by the previous cancelled batch and none of them is running.
	for _, voiceIdx := range []int{2, 3, 4, 6, 7, 8} {
		got := listResp.Bootstrap.Steps[voiceIdx].Status
		if got == "running" {
			t.Fatalf("expected voice step %d untouched (not running) in chat scope HTTP response, got %+v", voiceIdx, listResp.Bootstrap.Steps[voiceIdx])
		}
		if got != beforeChat.Steps[voiceIdx].Status {
			t.Fatalf("expected voice step %d unchanged by chat scope (was %q), got %q", voiceIdx, beforeChat.Steps[voiceIdx].Status, got)
		}
	}
	cancel3Rec := httptest.NewRecorder()
	mux.ServeHTTP(cancel3Rec, loopbackReq(http.MethodPost, "/api/runtime/bootstrap/cancel", nil))
	expectRuntimeChanged("cancel chat-scoped bootstrap")
	waitInactive()

	// Role-specific voice scopes only touch their own environment step (sidecars/voice is absent
	// here, so the env step skips) and report the requested scope in GET /api/runtime.
	for _, tc := range []struct {
		scope  string
		stepID string
	}{
		{protocol.BootstrapScopeVoiceStt, protocol.RuntimeIDVoiceSttEnv},
		{protocol.BootstrapScopeVoiceTts, protocol.RuntimeIDVoiceTtsEnv},
	} {
		scopeRec := httptest.NewRecorder()
		mux.ServeHTTP(scopeRec, loopbackReq(http.MethodPost, "/api/runtime/bootstrap?scope="+tc.scope, nil))
		if scopeRec.Code != http.StatusAccepted {
			t.Fatalf("expected 202 starting %s bootstrap, got %d: %s", tc.scope, scopeRec.Code, scopeRec.Body.String())
		}
		deadline := time.Now().Add(3 * time.Second)
		var got protocol.RuntimeBootstrapStatus
		for {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, loopbackReq(http.MethodGet, "/api/runtime", nil))
			var resp protocol.RuntimeListResponse
			if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
				t.Fatalf("decode runtime list for %s: %v", tc.scope, err)
			}
			got = resp.Bootstrap
			if !got.Active {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s bootstrap to finish, got %+v", tc.scope, got)
			}
			time.Sleep(20 * time.Millisecond)
		}
		if got.Scope != tc.scope {
			t.Fatalf("expected terminal bootstrap.scope=%q, got %q", tc.scope, got.Scope)
		}
		for _, step := range got.Steps {
			if step.ID == tc.stepID {
				if step.Status != "skipped" {
					t.Fatalf("expected %s skipped without sidecars/voice, got %+v", tc.stepID, step)
				}
			}
		}
	}
}

func TestPetEventsSSEStreamsRuntimeChanged(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	dshHome := filepath.Join(root, ".dsh-home")
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	for _, rel := range []string{
		"node/node.exe",
		"node/node_modules/npm/bin/npm-cli.js",
		"llama/llama-server.exe",
	} {
		p := filepath.Join(rtDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	// Local stub download server supporting blocking (for active cancel) and immediate valid completion.
	payload := bytes.Repeat([]byte("S"), protocol.SmartTurnModelSizeBytes)
	sum := sha256.Sum256(payload)
	payloadSHA := hex.EncodeToString(sum[:])
	var blockDownloads atomic.Bool
	blockDownloads.Store(true)
	dlStarted := make(chan struct{}, 2)
	dlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if blockDownloads.Load() {
			w.Header().Set("Content-Length", "1048576")
			w.WriteHeader(http.StatusOK)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			select {
			case dlStarted <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(payload)
	}))
	t.Cleanup(dlSrv.Close)

	runner := &blockingRouterRunner{started: make(chan struct{}, 1)}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	petSync := NewPetSyncHub()
	t.Cleanup(petSync.Close)
	det := envcheck.NewDetector(rtDir, dshHome, nil)
	var onRuntimeChangedCalls atomic.Int32
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       rtDir,
		DSHHome:          dshHome,
		DefaultModelsDir: filepath.Join(root, "models"),
		HTTPClient:       dlSrv.Client(),
		CommandRunner:    runner,
		RuntimeCatalog: []modelmgr.CatalogItem{
			{
				ID:              protocol.RuntimeIDSmartTurn,
				Kind:            modelmgr.KindRuntime,
				Name:            "Smart Turn",
				Version:         "v3.2-cpu",
				SizeHintMB:      9,
				DownloadURL:     dlSrv.URL + "/smart-turn.onnx",
				SHA256:          payloadSHA,
				RequireChecksum: true,
				RelPath:         protocol.SmartTurnModelRelPath,
				VerifyRelBin:    protocol.SmartTurnModelRelPath,
			},
		},
		OnRuntimeChanged: func() {
			onRuntimeChangedCalls.Add(1)
			det.InvalidateRuntimeCache()
			petSync.Publish(protocol.PetSyncEvent{
				Type:        "runtime_changed",
				TimestampMS: time.Now().UnixMilli(),
			})
		},
	}, st, logger)
	t.Cleanup(mgr.Shutdown)

	sensorySvc := sensory.NewService(st, mgr, nil, logger)
	mux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: true,
		Env:          det,
		Models:       mgr,
		Sensory:      sensorySvc,
		PetSync:      petSync,
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	sseCtx, cancelSSE := context.WithCancel(context.Background())
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, srv.URL+"/api/pet/events", nil)
	if err != nil {
		cancelSSE()
		t.Fatalf("new sse req: %v", err)
	}
	sseResp, err := srv.Client().Do(sseReq)
	if err != nil {
		cancelSSE()
		t.Fatalf("connect sse: %v", err)
	}
	if sseResp.StatusCode != http.StatusOK {
		cancelSSE()
		_ = sseResp.Body.Close()
		t.Fatalf("expected 200 on /api/pet/events, got %d", sseResp.StatusCode)
	}

	connectedCh := make(chan struct{}, 1)
	eventsCh := make(chan protocol.PetSyncEvent, 32)
	var sseWG sync.WaitGroup
	sseWG.Add(1)
	go func() {
		defer sseWG.Done()
		scanner := bufio.NewScanner(sseResp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if line == ": connected" {
				select {
				case connectedCh <- struct{}{}:
				default:
				}
				continue
			}
			if strings.HasPrefix(line, "data: ") {
				var ev protocol.PetSyncEvent
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev) == nil {
					select {
					case eventsCh <- ev:
					case <-sseCtx.Done():
						return
					}
				}
			}
		}
	}()
	t.Cleanup(func() {
		cancelSSE()
		_ = sseResp.Body.Close()
		sseWG.Wait()
	})

	expectSSEEvent := func(stage string) protocol.PetSyncEvent {
		t.Helper()
		select {
		case ev := <-eventsCh:
			if ev.Type != "runtime_changed" || ev.TimestampMS <= 0 {
				t.Fatalf("%s: unexpected SSE event payload: %+v", stage, ev)
			}
			return ev
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: timed out waiting for runtime_changed SSE frame", stage)
			return protocol.PetSyncEvent{}
		}
	}

	select {
	case <-connectedCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for SSE : connected greeting")
	}

	// Prime the 60s envcheck runtime cache before any runtime mutation (smart-turn should be not ready).
	getSmartTurnReady := func() bool {
		t.Helper()
		resp, err := srv.Client().Get(srv.URL + "/api/env")
		if err != nil {
			t.Fatalf("GET /api/env: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 on GET /api/env, got %d", resp.StatusCode)
		}
		var rep protocol.EnvReport
		if err := json.NewDecoder(resp.Body).Decode(&rep); err != nil {
			t.Fatalf("decode env report: %v", err)
		}
		for _, rt := range rep.Runtimes {
			if rt.ID == protocol.RuntimeIDSmartTurn {
				return rt.Ready
			}
		}
		t.Fatalf("runtime-smart-turn missing from env report")
		return false
	}
	if getSmartTurnReady() {
		t.Fatalf("expected runtime-smart-turn ready=false before install")
	}

	// Idle Studio single-runtime cancel returns 200 with cancelled=false and emits no runtime_changed event.
	idleSingleReq, err := http.NewRequest(http.MethodPost, srv.URL+"/api/studio/runtime/"+protocol.RuntimeIDSmartTurn+"/cancel", nil)
	if err != nil {
		t.Fatalf("new idle single cancel req: %v", err)
	}
	idleSingleResp, err := srv.Client().Do(idleSingleReq)
	if err != nil {
		t.Fatalf("post idle single cancel: %v", err)
	}
	_ = idleSingleResp.Body.Close()
	if idleSingleResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on idle Studio runtime cancel, got %d", idleSingleResp.StatusCode)
	}
	select {
	case ev := <-eventsCh:
		t.Fatalf("expected no SSE event on idle single runtime cancel, got %+v", ev)
	case <-time.After(80 * time.Millisecond):
	}

	// 1) Bootstrap ?scope=chat: pre-placed node & llama skip without firing OnRuntimeChanged burst;
	// handleBootstrapRuntime emits 1 SSE frame, then active cancel emits 1 handler frame + 1 OnRuntimeChanged frame.
	startReq, err := http.NewRequest(http.MethodPost, srv.URL+"/api/runtime/bootstrap?scope=chat", nil)
	if err != nil {
		t.Fatalf("new start req: %v", err)
	}
	startResp, err := srv.Client().Do(startReq)
	if err != nil {
		t.Fatalf("post bootstrap: %v", err)
	}
	_ = startResp.Body.Close()
	if startResp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 starting chat bootstrap over HTTP, got %d", startResp.StatusCode)
	}
	expectSSEEvent("bootstrap start")

	select {
	case <-runner.started:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for DSH subprocess to start")
	}
	// Skipped node/llama steps must not have triggered OnRuntimeChanged cache invalidation storms.
	if got := onRuntimeChangedCalls.Load(); got != 0 {
		t.Fatalf("expected 0 OnRuntimeChanged calls from skipped steps, got %d", got)
	}

	cancelReq, err := http.NewRequest(http.MethodPost, srv.URL+"/api/runtime/bootstrap/cancel", nil)
	if err != nil {
		t.Fatalf("new cancel req: %v", err)
	}
	cancelResp, err := srv.Client().Do(cancelReq)
	if err != nil {
		t.Fatalf("post cancel: %v", err)
	}
	_ = cancelResp.Body.Close()
	if cancelResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 cancelling chat bootstrap over HTTP, got %d", cancelResp.StatusCode)
	}
	// Expect both the handler's cancel broadcast and bootstrap's terminal OnRuntimeChanged broadcast.
	expectSSEEvent("bootstrap active cancel (1/2)")
	expectSSEEvent("bootstrap terminal OnRuntimeChanged (2/2)")
	if got := onRuntimeChangedCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 OnRuntimeChanged call after bootstrap cancel, got %d", got)
	}

	// Wait for bootstrap to settle inactive before starting single-runtime install.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := srv.Client().Get(srv.URL + "/api/runtime")
		if err != nil {
			t.Fatalf("GET /api/runtime: %v", err)
		}
		var list protocol.RuntimeListResponse
		_ = json.NewDecoder(resp.Body).Decode(&list)
		_ = resp.Body.Close()
		if !list.Bootstrap.Active {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 2) Studio single-runtime install + active cancel over real HTTP SSE.
	instReq, err := http.NewRequest(http.MethodPost, srv.URL+"/api/studio/runtime/"+protocol.RuntimeIDSmartTurn+"/install", nil)
	if err != nil {
		t.Fatalf("new single install req: %v", err)
	}
	instResp, err := srv.Client().Do(instReq)
	if err != nil {
		t.Fatalf("post single install: %v", err)
	}
	_ = instResp.Body.Close()
	if instResp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 starting single runtime install, got %d", instResp.StatusCode)
	}
	expectSSEEvent("single runtime install start")

	select {
	case <-dlStarted:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for single runtime download request")
	}

	activeCancelReq, err := http.NewRequest(http.MethodPost, srv.URL+"/api/studio/runtime/"+protocol.RuntimeIDSmartTurn+"/cancel", nil)
	if err != nil {
		t.Fatalf("new active single cancel req: %v", err)
	}
	activeCancelResp, err := srv.Client().Do(activeCancelReq)
	if err != nil {
		t.Fatalf("post active single cancel: %v", err)
	}
	var activeCancelBody protocol.DownloadCancelResponse
	if err := json.NewDecoder(activeCancelResp.Body).Decode(&activeCancelBody); err != nil {
		_ = activeCancelResp.Body.Close()
		t.Fatalf("decode active single cancel resp: %v", err)
	}
	_ = activeCancelResp.Body.Close()
	if activeCancelResp.StatusCode != http.StatusOK || !activeCancelBody.Cancelled {
		t.Fatalf("expected 200 cancelled=true on active single runtime cancel, got %d %+v", activeCancelResp.StatusCode, activeCancelBody)
	}
	// Expect both handleCancelRuntimeDownload and runDownloadTask's terminal OnRuntimeChanged frame.
	expectSSEEvent("single runtime active cancel (1/2)")
	expectSSEEvent("single runtime cancel terminal OnRuntimeChanged (2/2)")

	// Wait for cancelled single-runtime task to exit and verify exact OnRuntimeChanged count.
	waitSingleIdle := func() {
		t.Helper()
		dl := time.Now().Add(3 * time.Second)
		for time.Now().Before(dl) {
			resp, err := srv.Client().Get(srv.URL + "/api/runtime")
			if err != nil {
				t.Fatalf("GET /api/runtime: %v", err)
			}
			var list protocol.RuntimeListResponse
			_ = json.NewDecoder(resp.Body).Decode(&list)
			_ = resp.Body.Close()
			active := false
			for _, it := range list.Items {
				if it.ID == protocol.RuntimeIDSmartTurn && it.Download.Active {
					active = true
				}
			}
			if !active {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for single runtime task to finish")
	}
	waitSingleIdle()
	if got := onRuntimeChangedCalls.Load(); got != 2 {
		t.Fatalf("expected exactly 2 OnRuntimeChanged calls after cancelled single runtime task, got %d", got)
	}

	// Re-prime the 60s envcheck runtime cache right before Stage 3 so completion truly proves cache invalidation.
	if getSmartTurnReady() {
		t.Fatalf("expected runtime-smart-turn ready=false right before Stage 3 install")
	}

	// 3) Real single-runtime completion triggers OnRuntimeChanged -> SSE frame + 60s envcheck cache invalidation.
	blockDownloads.Store(false)
	inst2Req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/studio/runtime/"+protocol.RuntimeIDSmartTurn+"/install", nil)
	if err != nil {
		t.Fatalf("new single install 2 req: %v", err)
	}
	inst2Resp, err := srv.Client().Do(inst2Req)
	if err != nil {
		t.Fatalf("post single install 2: %v", err)
	}
	_ = inst2Resp.Body.Close()
	if inst2Resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 starting single runtime install 2, got %d", inst2Resp.StatusCode)
	}
	expectSSEEvent("single runtime install 2 start")
	expectSSEEvent("single runtime install 2 completion OnRuntimeChanged")
	waitSingleIdle()

	if got := onRuntimeChangedCalls.Load(); got != 3 {
		t.Fatalf("expected exactly 3 OnRuntimeChanged calls after Stage 3 completion, got %d", got)
	}
	// Cached GET /api/env (without ?refresh=1) must now see runtime-smart-turn ready=true immediately.
	if !getSmartTurnReady() {
		t.Fatalf("expected GET /api/env without ?refresh=1 to see runtime-smart-turn ready=true after OnRuntimeChanged")
	}
}

func TestVoiceRoutesAvailableInReleaseModeAndCSRFProtected(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       filepath.Join(root, ".runtime"),
		DefaultModelsDir: filepath.Join(root, "models"),
	}, st, logger)
	t.Cleanup(mgr.Shutdown)

	sensorySvc := sensory.NewService(st, mgr, nil, logger)
	voicePipe := engine.NewVoicePipeline(sensorySvc, logger)
	t.Cleanup(voicePipe.Shutdown)

	mux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: false,
		Models:       mgr,
		Sensory:      sensorySvc,
		Voice:        voicePipe,
	})

	// POST /api/voice/interrupt works in release mode and returns 200 JSON.
	intRec := httptest.NewRecorder()
	mux.ServeHTTP(intRec, loopbackReq(http.MethodPost, "/api/voice/interrupt", nil))
	if intRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/voice/interrupt, got %d: %s", intRec.Code, intRec.Body.String())
	}

	// Cross-site POST /api/voice/interrupt must be blocked by CSRF middleware.
	csrfReq := loopbackReq(http.MethodPost, "/api/voice/interrupt", nil)
	csrfReq.Header.Set("Sec-Fetch-Site", "cross-site")
	csrfRec := httptest.NewRecorder()
	mux.ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-site /api/voice/interrupt, got %d", csrfRec.Code)
	}

	// POST /api/sensory/tts/test accepts optional JSON body cleanly.
	ttsRec := httptest.NewRecorder()
	mux.ServeHTTP(ttsRec, loopbackReq(http.MethodPost, "/api/sensory/tts/test", strings.NewReader(`{"text":"测试短句"}`)))
	if ttsRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/sensory/tts/test with JSON body, got %d: %s", ttsRec.Code, ttsRec.Body.String())
	}
	var ttsRes protocol.SensoryTestResult
	if err := json.NewDecoder(ttsRec.Body).Decode(&ttsRes); err != nil {
		t.Fatalf("decode tts test result: %v", err)
	}
	if ttsRes.Slot != "tts" || ttsRes.OK {
		t.Fatalf("expected tts test OK=false without weights, got %+v", ttsRes)
	}

	// POST /api/voice/synthesize rejects empty text with 400.
	emptySynthRec := httptest.NewRecorder()
	mux.ServeHTTP(emptySynthRec, loopbackReq(http.MethodPost, "/api/voice/synthesize", strings.NewReader(`{"text":"   "}`)))
	if emptySynthRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty synthesize text, got %d", emptySynthRec.Code)
	}

	// POST /api/voice/transcribe rejects invalid base64 with 400.
	badAudioRec := httptest.NewRecorder()
	mux.ServeHTTP(badAudioRec, loopbackReq(http.MethodPost, "/api/voice/transcribe", strings.NewReader(`{"audioBase64":"!!!invalid!!!"}`)))
	if badAudioRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid transcribe base64, got %d", badAudioRec.Code)
	}

	// POST /api/voice/synthesize/stream rejects empty text with 400 and enforces CSRF.
	emptyStreamRec := httptest.NewRecorder()
	mux.ServeHTTP(emptyStreamRec, loopbackReq(http.MethodPost, "/api/voice/synthesize/stream", strings.NewReader(`{"text":"   "}`)))
	if emptyStreamRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty synthesize stream text, got %d", emptyStreamRec.Code)
	}
	csrfStreamReq := loopbackReq(http.MethodPost, "/api/voice/synthesize/stream", strings.NewReader(`{"text":"你好"}`))
	csrfStreamReq.Header.Set("Sec-Fetch-Site", "cross-site")
	csrfStreamRec := httptest.NewRecorder()
	mux.ServeHTTP(csrfStreamRec, csrfStreamReq)
	if csrfStreamRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-site /api/voice/synthesize/stream, got %d", csrfStreamRec.Code)
	}

	// POST /api/voice/turn-check returns graceful fallback 200 JSON in release mode when smart-turn model is absent.
	turnReq := loopbackReq(http.MethodPost, "/api/voice/turn-check", bytes.NewReader([]byte("RIFF0000WAVE")))
	turnReq.Header.Set("Content-Type", "audio/wav")
	turnRec := httptest.NewRecorder()
	mux.ServeHTTP(turnRec, turnReq)
	if turnRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/voice/turn-check fallback, got %d: %s", turnRec.Code, turnRec.Body.String())
	}
	var turnResp protocol.VoiceTurnCheckResponse
	if err := json.NewDecoder(turnRec.Body).Decode(&turnResp); err != nil {
		t.Fatalf("decode turn-check response: %v", err)
	}
	if !turnResp.Fallback || !turnResp.Complete {
		t.Fatalf("expected fallback complete=true from /api/voice/turn-check, got %+v", turnResp)
	}
	badTurnRec := httptest.NewRecorder()
	mux.ServeHTTP(badTurnRec, loopbackReq(http.MethodPost, "/api/voice/turn-check", strings.NewReader(`{"audioBase64":"***bad***"}`)))
	if badTurnRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid /api/voice/turn-check base64, got %d", badTurnRec.Code)
	}
}

type blockingStreamTTS struct {
	firstChunk  []byte
	secondChunk []byte
	releaseCh   chan struct{}
}

func (b *blockingStreamTTS) Synthesize(_ context.Context, _ tts.SynthesizeRequest) (tts.SynthesizeResult, error) {
	return tts.SynthesizeResult{}, nil
}

func (b *blockingStreamTTS) SynthesizeStream(_ context.Context, _ tts.SynthesizeRequest) (tts.StreamSynthesizeResult, error) {
	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		_, _ = pw.Write(b.firstChunk)
		<-b.releaseCh
		_, _ = pw.Write(b.secondChunk)
	}()
	return tts.StreamSynthesizeResult{
		Body:         pr,
		MimeType:     "audio/pcm",
		SampleRate:   24000,
		Channels:     1,
		SampleFormat: "s16le",
		Device:       "rocm-graph",
	}, nil
}

// Regression (P1-1): statusTrackingWriter + http.NewResponseController must flush sub-2KB PCM chunks immediately.
func TestVoiceSynthesizeStreamZeroBufferFlushThroughMiddleware(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	voiceDir := filepath.Join(root, "packs", "local-voice")
	if err := os.MkdirAll(voiceDir, 0o755); err != nil {
		t.Fatalf("mkdir local-voice: %v", err)
	}
	if err := os.WriteFile(filepath.Join(voiceDir, "ref.wav"), []byte("RIFF0000WAVE"), 0o644); err != nil {
		t.Fatalf("write ref.wav: %v", err)
	}
	if err := os.WriteFile(filepath.Join(voiceDir, "manifest.json"), []byte(`{"id":"local-voice","voice":{"refAudio":"ref.wav","refText":"测"}}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	ttsWeight := filepath.Join(root, "models", "tts", "model.safetensors")
	if err := os.MkdirAll(filepath.Dir(ttsWeight), 0o755); err != nil {
		t.Fatalf("mkdir tts weight: %v", err)
	}
	if err := os.WriteFile(ttsWeight, []byte("ok"), 0o644); err != nil {
		t.Fatalf("write tts weight: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       filepath.Join(root, ".runtime"),
		DefaultModelsDir: filepath.Join(root, "models"),
		ModelCatalog: []modelmgr.CatalogItem{
			{ID: protocol.DefaultTTSModelID, Kind: modelmgr.KindModel, Slot: "tts", Name: "Qwen3-TTS", Version: "v1", RelPath: "tts/model.safetensors"},
		},
	}, st, logger)
	t.Cleanup(mgr.Shutdown)

	packLoader := pack.NewLoader(filepath.Join(root, "packs"), st)
	if _, err := packLoader.SetActivePack(context.Background(), "local-voice"); err != nil {
		t.Fatalf("SetActivePack(local-voice): %v", err)
	}
	releaseCh := make(chan struct{})
	streamTTS := &blockingStreamTTS{
		firstChunk:  bytes.Repeat([]byte{0x2A}, 128), // far smaller than net/http 2KB chunk buffer
		secondChunk: bytes.Repeat([]byte{0x5B}, 128),
		releaseCh:   releaseCh,
	}
	sensorySvc := sensory.NewService(st, mgr, nil, logger)
	sensorySvc.SetVoiceRuntime(packLoader, nil, nil, streamTTS, nil)
	if _, err := sensorySvc.UpdateConfig(context.Background(), "tts", protocol.UpdateSensoryRequest{
		Mode:       "local",
		ProviderID: protocol.DefaultTTSModelID,
	}); err != nil {
		t.Fatalf("enable local tts: %v", err)
	}

	mux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: false,
		Models:       mgr,
		Sensory:      sensorySvc,
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/voice/synthesize/stream", strings.NewReader(`{"text":"首句测试","chunkSize":4}`))
	if err != nil {
		t.Fatalf("new req: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do stream req: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Sample-Format") != "s16le" || resp.Header.Get("X-Channels") != "1" {
		t.Fatalf("unexpected stream status/headers: code=%d hdr=%+v", resp.StatusCode, resp.Header)
	}

	// Read first 128 bytes BEFORE releasing releaseCh; this deadlocks/times out if middleware swallows Flush().
	firstReadDone := make(chan error, 1)
	firstBuf := make([]byte, 128)
	go func() {
		_, rErr := io.ReadFull(resp.Body, firstBuf)
		firstReadDone <- rErr
	}()
	select {
	case rErr := <-firstReadDone:
		if rErr != nil {
			t.Fatalf("read first chunk failed: %v", rErr)
		}
		if !bytes.Equal(firstBuf, streamTTS.firstChunk) {
			t.Fatalf("unexpected first chunk payload")
		}
	case <-time.After(2 * time.Second):
		close(releaseCh)
		t.Fatalf("timed out waiting for sub-2KB first PCM chunk: Flush() did not penetrate middleware")
	}

	close(releaseCh)
	rest, err := io.ReadAll(resp.Body)
	if err != nil || !bytes.Equal(rest, streamTTS.secondChunk) {
		t.Fatalf("unexpected second chunk payload: len=%d err=%v", len(rest), err)
	}
}

func TestLive2DHTTPFlowAndReleaseIsolation(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	live2dDir := filepath.Join(root, "live2d")
	primaryDir := filepath.Join(live2dDir, "muxiaokui")
	if err := os.MkdirAll(filepath.Join(primaryDir, "muxiaokui_sit.2048"), 0o755); err != nil {
		t.Fatalf("mkdir muxiaokui: %v", err)
	}
	if err := os.WriteFile(filepath.Join(primaryDir, "muxiaokui_sit.model3.json"), []byte(`{"Version":3,"FileReferences":{"Moc":"muxiaokui_sit.moc3","Textures":["muxiaokui_sit.2048/texture_00.png"]},"Groups":[{"Target":"Parameter","Name":"LipSync","Ids":["ParamMouthOpenY"]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(primaryDir, "muxiaokui_sit.moc3"), []byte("MOC3DATA"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(primaryDir, "muxiaokui_sit.2048", "texture_00.png"), []byte("\x89PNG\r\n\x1a\nmuxiaokui"), 0o644); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	live2dMgr := live2d.NewManager(live2dDir, st)
	studioMux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: true,
		Live2D:       live2dMgr,
	})
	releaseMux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: false,
		Live2D:       live2dMgr,
	})

	// 1. Deprecated avatar/idle routes must return 404.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/avatar/lipsync"},
		{http.MethodGet, "/api/pack/active/media/idle"},
	} {
		rec := httptest.NewRecorder()
		studioMux.ServeHTTP(rec, loopbackReq(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("deprecated route %s %s expected 404, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// 2. Release mode strips /api/studio/live2d* with 404 while keeping /api/live2d/active & /api/live2d/active/files/*.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/studio/live2d"},
		{http.MethodPost, "/api/studio/live2d/import"},
		{http.MethodPut, "/api/studio/live2d/active"},
		{http.MethodPut, "/api/studio/live2d/muxiaokui"},
		{http.MethodDelete, "/api/studio/live2d/local-x"},
		{http.MethodGet, "/api/studio/live2d/muxiaokui/v1/files/muxiaokui_sit.model3.json"},
	} {
		rec := httptest.NewRecorder()
		releaseMux.ServeHTTP(rec, loopbackReq(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("release mode expected 404 for %s %s, got %d", tc.method, tc.path, rec.Code)
		}
	}

	activeRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(activeRec, loopbackReq(http.MethodGet, "/api/live2d/active", nil))
	if activeRec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET /api/live2d/active, got %d: %s", activeRec.Code, activeRec.Body.String())
	}
	var activeResp protocol.ActiveLive2DResponse
	if err := json.NewDecoder(activeRec.Body).Decode(&activeResp); err != nil {
		t.Fatalf("decode active live2d: %v", err)
	}
	if activeResp.ID != "muxiaokui" || len(activeResp.LipSyncParams) != 1 || activeResp.LipSyncParams[0] != "ParamMouthOpenY" {
		t.Fatalf("unexpected active live2d resp: %+v", activeResp)
	}
	activeBase := "/api/live2d/active/" + activeResp.ID + "/" + activeResp.VersionTag + "/files/"
	if !strings.HasPrefix(activeResp.ModelURL, activeBase) {
		t.Fatalf("expected version-isolated ModelURL prefix %q, got %q", activeBase, activeResp.ModelURL)
	}

	fileRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(fileRec, loopbackReq(http.MethodGet, activeBase+"muxiaokui_sit.2048/texture_00.png", nil))
	if fileRec.Code != http.StatusOK || fileRec.Header().Get("Content-Type") != "image/png" || fileRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected active live2d file response: code=%d headers=%+v", fileRec.Code, fileRec.Header())
	}
	if cc := fileRec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("expected immutable Cache-Control on versioned active live2d file, got %q", cc)
	}

	// Reading internal metadata file must fail closed with 400.
	metaRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(metaRec, loopbackReq(http.MethodGet, activeBase+"live2d-meta.json", nil))
	if metaRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for live2d-meta.json, got %d", metaRec.Code)
	}

	// Cross-site request to live2d assets must be blocked by CSRF middleware.
	crossReq := loopbackReq(http.MethodGet, activeBase+"muxiaokui_sit.model3.json", nil)
	crossReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(crossRec, crossReq)
	if crossRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site live2d file, got %d", crossRec.Code)
	}

	// 3. Studio flow: list -> import zip -> update display -> activate -> preview file -> delete -> auto fallback.
	listRec := httptest.NewRecorder()
	studioMux.ServeHTTP(listRec, loopbackReq(http.MethodGet, "/api/studio/live2d", nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET /api/studio/live2d, got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listResp protocol.Live2DListResponse
	if err := json.NewDecoder(listRec.Body).Decode(&listResp); err != nil {
		t.Fatalf("decode studio live2d list: %v", err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].ID != "muxiaokui" {
		t.Fatalf("unexpected initial studio live2d list: %+v", listResp)
	}

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	for name, data := range map[string][]byte{
		"Custom/Custom.model3.json": []byte(`{"Version":3,"FileReferences":{"Moc":"Custom.moc3","Textures":["tex.png"]}}`),
		"Custom/Custom.moc3":        []byte("MOC3CUSTOM"),
		"Custom/tex.png":            []byte("\x89PNG\r\n\x1a\ncustom"),
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(data)
	}
	_ = zw.Close()

	impBody, impCT := makeMultipartFileBody(t, "file", "custom.zip", zipBuf.Bytes(), map[string]string{"name": "测试角色"})
	impReq := loopbackReq(http.MethodPost, "/api/studio/live2d/import", impBody)
	impReq.Header.Set("Content-Type", impCT)
	impRec := httptest.NewRecorder()
	studioMux.ServeHTTP(impRec, impReq)
	if impRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 importing live2d zip, got %d: %s", impRec.Code, impRec.Body.String())
	}
	var imported protocol.Live2DModelView
	if err := json.NewDecoder(impRec.Body).Decode(&imported); err != nil {
		t.Fatalf("decode imported live2d: %v", err)
	}

	// Studio preview endpoint must serve non-active model files while public active endpoint rejects non-active ID.
	studioFileRec := httptest.NewRecorder()
	studioMux.ServeHTTP(studioFileRec, loopbackReq(http.MethodGet, imported.PreviewModelURL, nil))
	if studioFileRec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET studio preview file %s, got %d", imported.PreviewModelURL, studioFileRec.Code)
	}
	if cc := studioFileRec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("expected immutable Cache-Control on versioned studio live2d preview file, got %q", cc)
	}
	nonActivePubRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(nonActivePubRec, loopbackReq(http.MethodGet, "/api/live2d/active/"+imported.ID+"/"+imported.VersionTag+"/files/Custom.model3.json", nil))
	if nonActivePubRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 accessing non-active model via public active route, got %d", nonActivePubRec.Code)
	}

	updRec := httptest.NewRecorder()
	studioMux.ServeHTTP(updRec, loopbackReq(http.MethodPut, "/api/studio/live2d/"+imported.ID, strings.NewReader(`{"display":{"scale":1.25,"offsetX":0.1,"offsetY":-0.05}}`)))
	if updRec.Code != http.StatusOK {
		t.Fatalf("expected 200 updating live2d display, got %d: %s", updRec.Code, updRec.Body.String())
	}

	actRec := httptest.NewRecorder()
	studioMux.ServeHTTP(actRec, loopbackReq(http.MethodPut, "/api/studio/live2d/active", strings.NewReader(`{"modelId":"`+imported.ID+`"}`)))
	if actRec.Code != http.StatusOK {
		t.Fatalf("expected 200 activating live2d model, got %d: %s", actRec.Code, actRec.Body.String())
	}

	// Updating metadata on muxiaokui succeeds uniformly.
	renameMuxRec := httptest.NewRecorder()
	studioMux.ServeHTTP(renameMuxRec, loopbackReq(http.MethodPut, "/api/studio/live2d/muxiaokui", strings.NewReader(`{"name":"沐小葵重命名"}`)))
	if renameMuxRec.Code != http.StatusOK {
		t.Fatalf("expected 200 renaming muxiaokui, got %d: %s", renameMuxRec.Code, renameMuxRec.Body.String())
	}

	delCustomRec := httptest.NewRecorder()
	studioMux.ServeHTTP(delCustomRec, loopbackReq(http.MethodDelete, "/api/studio/live2d/"+imported.ID, nil))
	if delCustomRec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting live2d model, got %d: %s", delCustomRec.Code, delCustomRec.Body.String())
	}

	// After deleting the active model, GET /api/live2d/active falls back cleanly to remaining muxiaokui.
	fallbackRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(fallbackRec, loopbackReq(http.MethodGet, "/api/live2d/active", nil))
	if fallbackRec.Code != http.StatusOK {
		t.Fatalf("expected 200 GET /api/live2d/active after delete, got %d", fallbackRec.Code)
	}
	var fallbackResp protocol.ActiveLive2DResponse
	if err := json.NewDecoder(fallbackRec.Body).Decode(&fallbackResp); err != nil {
		t.Fatalf("decode fallback active live2d: %v", err)
	}
	if fallbackResp.ID != "muxiaokui" {
		t.Fatalf("expected active fallback to muxiaokui, got %q", fallbackResp.ID)
	}

	// Deleting muxiaokui itself succeeds uniformly and leaves the library empty.
	delMuxRec := httptest.NewRecorder()
	studioMux.ServeHTTP(delMuxRec, loopbackReq(http.MethodDelete, "/api/studio/live2d/muxiaokui", nil))
	if delMuxRec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting muxiaokui, got %d: %s", delMuxRec.Code, delMuxRec.Body.String())
	}
	var delMuxResp protocol.Live2DDeleteResponse
	if err := json.NewDecoder(delMuxRec.Body).Decode(&delMuxResp); err != nil {
		t.Fatalf("decode delete muxiaokui resp: %v", err)
	}
	if delMuxResp.ActiveModelID != "" {
		t.Fatalf("expected empty activeModelId after deleting last model, got %q", delMuxResp.ActiveModelID)
	}
}

func TestPlayerSPAHostingAndReleaseIsolation(t *testing.T) {
	root := t.TempDir()
	distDir := filepath.Join(root, "dist")
	assetsDir := filepath.Join(distDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatalf("mkdir assets: %v", err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), []byte("<!doctype html><html><body>PLAYER_APP</body></html>"), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "main.js"), []byte("console.log('ok');"), 0o644); err != nil {
		t.Fatalf("write main.js: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("TOP_SECRET"), 0o644); err != nil {
		t.Fatalf("write secret.txt: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := NewMux(RouterConfig{
		Logger:        logger,
		EnableStudio:  false,
		PlayerDistDir: distDir,
	})

	// 1. Root serves index.html with no-store & nosniff.
	rootRec := httptest.NewRecorder()
	mux.ServeHTTP(rootRec, loopbackReq(http.MethodGet, "/", nil))
	if rootRec.Code != http.StatusOK || !strings.Contains(rootRec.Body.String(), "PLAYER_APP") {
		t.Fatalf("expected 200 index.html on /, got %d %q", rootRec.Code, rootRec.Body.String())
	}
	if rootRec.Header().Get("Cache-Control") != "no-store" || rootRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected index headers: %+v", rootRec.Header())
	}

	// 2. Hashed asset serves exact content with immutable cache control.
	assetRec := httptest.NewRecorder()
	mux.ServeHTTP(assetRec, loopbackReq(http.MethodGet, "/assets/main.js", nil))
	if assetRec.Code != http.StatusOK || !strings.Contains(assetRec.Body.String(), "console.log('ok')") {
		t.Fatalf("expected 200 main.js, got %d %q", assetRec.Code, assetRec.Body.String())
	}
	if !strings.Contains(assetRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("expected immutable cache-control for /assets/, got %q", assetRec.Header().Get("Cache-Control"))
	}

	// 3. Path traversal must never leak sibling secret.txt (falls back cleanly to index.html or 404).
	travRec := httptest.NewRecorder()
	mux.ServeHTTP(travRec, loopbackReq(http.MethodGet, "/../secret.txt", nil))
	if strings.Contains(travRec.Body.String(), "TOP_SECRET") {
		t.Fatalf("path traversal leaked secret.txt!")
	}

	// 4. Unmatched /api/* and /api/studio/* must remain 404 (never fall back to index.html).
	for _, p := range []string{"/api/studio/does-not-exist", "/api/does-not-exist", "/ws/unknown"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, loopbackReq(http.MethodGet, p, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %s even with SPA hosting, got %d %q", p, rec.Code, rec.Body.String())
		}
	}

	// 5. Non-GET/HEAD on SPA root returns 405; cross-site top-level document navigation to / is allowed while cross-site API remains 403.
	postRec := httptest.NewRecorder()
	mux.ServeHTTP(postRec, loopbackReq(http.MethodPost, "/", nil))
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST /, got %d", postRec.Code)
	}
	navReq := loopbackReq(http.MethodGet, "/", nil)
	navReq.Header.Set("Sec-Fetch-Site", "cross-site")
	navReq.Header.Set("Sec-Fetch-Mode", "navigate")
	navRec := httptest.NewRecorder()
	mux.ServeHTTP(navRec, navReq)
	if navRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for cross-site top-level navigation to /, got %d %q", navRec.Code, navRec.Body.String())
	}
	apiCrossReq := loopbackReq(http.MethodGet, "/api/health", nil)
	apiCrossReq.Header.Set("Sec-Fetch-Site", "cross-site")
	apiCrossReq.Header.Set("Sec-Fetch-Mode", "navigate")
	apiCrossRec := httptest.NewRecorder()
	mux.ServeHTTP(apiCrossRec, apiCrossReq)
	if apiCrossRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site /api/health, got %d", apiCrossRec.Code)
	}
}

func TestStudioSPAHostingAndRelease404Isolation(t *testing.T) {
	root := t.TempDir()
	playerDist := filepath.Join(root, "player-dist")
	studioDist := filepath.Join(root, "studio-dist")
	for _, sub := range []string{
		filepath.Join(playerDist, "assets"),
		filepath.Join(studioDist, "assets"),
		filepath.Join(studioDist, "vendor"),
	} {
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", sub, err)
		}
	}
	if err := os.WriteFile(filepath.Join(playerDist, "index.html"), []byte("<!doctype html><html><body>PLAYER_APP</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(studioDist, "index.html"), []byte("<!doctype html><html><body>STUDIO_APP</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(studioDist, "assets", "studio.js"), []byte("console.log('studio');"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(studioDist, "vendor", "live2dcubismcore.min.js"), []byte("/*cubism*/"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("TOP_SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	// 1. Studio enabled: /studio redirects to /studio/, serves Studio HTML, hashed assets, vendor script, and deep routes.
	studioMux := NewMux(RouterConfig{
		Logger:        logger,
		EnableStudio:  true,
		PlayerDistDir: playerDist,
		StudioDistDir: studioDist,
	})

	redirRec := httptest.NewRecorder()
	studioMux.ServeHTTP(redirRec, loopbackReq(http.MethodGet, "/studio?tab=live2d", nil))
	if redirRec.Code != http.StatusFound || redirRec.Header().Get("Location") != "/studio/?tab=live2d" {
		t.Fatalf("expected 302 /studio?tab=live2d -> /studio/?tab=live2d, got %d loc=%q", redirRec.Code, redirRec.Header().Get("Location"))
	}

	indexRec := httptest.NewRecorder()
	studioMux.ServeHTTP(indexRec, loopbackReq(http.MethodGet, "/studio/", nil))
	if indexRec.Code != http.StatusOK || !strings.Contains(indexRec.Body.String(), "STUDIO_APP") {
		t.Fatalf("expected 200 STUDIO_APP at /studio/, got %d %q", indexRec.Code, indexRec.Body.String())
	}
	if indexRec.Header().Get("Cache-Control") != "no-store" || indexRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected studio index headers: %+v", indexRec.Header())
	}

	assetRec := httptest.NewRecorder()
	studioMux.ServeHTTP(assetRec, loopbackReq(http.MethodGet, "/studio/assets/studio.js", nil))
	if assetRec.Code != http.StatusOK || !strings.Contains(assetRec.Body.String(), "studio") || !strings.Contains(assetRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("unexpected studio asset response: code=%d cc=%q body=%q", assetRec.Code, assetRec.Header().Get("Cache-Control"), assetRec.Body.String())
	}

	vendorRec := httptest.NewRecorder()
	studioMux.ServeHTTP(vendorRec, loopbackReq(http.MethodGet, "/studio/vendor/live2dcubismcore.min.js", nil))
	if vendorRec.Code != http.StatusOK || !strings.Contains(vendorRec.Body.String(), "cubism") {
		t.Fatalf("unexpected studio vendor script response: code=%d body=%q", vendorRec.Code, vendorRec.Body.String())
	}
	if cc := vendorRec.Header().Get("Cache-Control"); cc != "public, max-age=86400" {
		t.Fatalf("expected Cache-Control public, max-age=86400 for /vendor/, got %q", cc)
	}

	deepRec := httptest.NewRecorder()
	studioMux.ServeHTTP(deepRec, loopbackReq(http.MethodGet, "/studio/live2d", nil))
	if deepRec.Code != http.StatusOK || !strings.Contains(deepRec.Body.String(), "STUDIO_APP") {
		t.Fatalf("expected SPA fallback STUDIO_APP at /studio/live2d, got %d %q", deepRec.Code, deepRec.Body.String())
	}

	// Direct handler test (bypassing ServeMux auto-301 clean) ensures traversal is rejected fail-closed with 400.
	directStudioSPA := newMountedSPAHandler("/studio", studioDist, logger)
	for _, rawTrav := range []string{"/studio/../secret.txt", `/studio/..\secret.txt`} {
		travRec := httptest.NewRecorder()
		directStudioSPA.ServeHTTP(travRec, loopbackReq(http.MethodGet, rawTrav, nil))
		if travRec.Code != http.StatusBadRequest || strings.Contains(travRec.Body.String(), "TOP_SECRET") {
			t.Fatalf("studio traversal %q expected 400 fail-closed without secret, got %d %q", rawTrav, travRec.Code, travRec.Body.String())
		}
	}

	// Cross-site non-navigate asset fetch to /studio/assets/* must be blocked by CSRF middleware with 403.
	crossAssetReq := loopbackReq(http.MethodGet, "/studio/assets/studio.js", nil)
	crossAssetReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossAssetReq.Header.Set("Sec-Fetch-Mode", "no-cors")
	crossAssetRec := httptest.NewRecorder()
	studioMux.ServeHTTP(crossAssetRec, crossAssetReq)
	if crossAssetRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site /studio/assets/studio.js, got %d", crossAssetRec.Code)
	}

	postRec := httptest.NewRecorder()
	studioMux.ServeHTTP(postRec, loopbackReq(http.MethodPost, "/studio/", nil))
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 POST /studio/, got %d", postRec.Code)
	}

	// Player root still serves PLAYER_APP alongside Studio.
	playerRec := httptest.NewRecorder()
	studioMux.ServeHTTP(playerRec, loopbackReq(http.MethodGet, "/", nil))
	if playerRec.Code != http.StatusOK || !strings.Contains(playerRec.Body.String(), "PLAYER_APP") {
		t.Fatalf("expected 200 PLAYER_APP at /, got %d %q", playerRec.Code, playerRec.Body.String())
	}

	// 1b. EnableStudio=true with missing StudioDistDir must fail closed with 404 (never fall back to Player SPA).
	missingStudioMux := NewMux(RouterConfig{
		Logger:        logger,
		EnableStudio:  true,
		PlayerDistDir: playerDist,
		StudioDistDir: "",
	})
	for _, p := range []string{"/studio", "/studio/", "/studio/live2d"} {
		rec := httptest.NewRecorder()
		missingStudioMux.ServeHTTP(rec, loopbackReq(http.MethodGet, p, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("EnableStudio=true with empty StudioDistDir must return 404 for %s, got %d %q", p, rec.Code, rec.Body.String())
		}
	}

	// 2. Release mode (EnableStudio=false): /studio and /studio/* must strictly return 404 even when both dist dirs are set.
	releaseMux := NewMux(RouterConfig{
		Logger:        logger,
		EnableStudio:  false,
		PlayerDistDir: playerDist,
		StudioDistDir: studioDist,
	})
	for _, p := range []string{"/studio", "/studio/", "/studio/assets/studio.js", "/studio/vendor/live2dcubismcore.min.js"} {
		rec := httptest.NewRecorder()
		releaseMux.ServeHTTP(rec, loopbackReq(http.MethodGet, p, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("release mode must return 404 for %s, got %d %q", p, rec.Code, rec.Body.String())
		}
	}
	relRootRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(relRootRec, loopbackReq(http.MethodGet, "/", nil))
	if relRootRec.Code != http.StatusOK || !strings.Contains(relRootRec.Body.String(), "PLAYER_APP") {
		t.Fatalf("release mode must still serve PLAYER_APP at /, got %d", relRootRec.Code)
	}
}

func makeMultipartFileBody(t *testing.T, fieldName, filename string, content []byte, extraFields map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range extraFields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatalf("write multipart field %s: %v", k, err)
		}
	}
	part, err := w.CreateFormFile(fieldName, filename)
	if err != nil {
		t.Fatalf("create multipart form file: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write multipart file bytes: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return &buf, w.FormDataContentType()
}

func TestStudioPacksHTTPFlowAndReleaseIsolation(t *testing.T) {
	root := t.TempDir()
	packsDir := filepath.Join(root, "packs")
	seedDir := filepath.Join(packsDir, "local-seed")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatalf("mkdir seed pack: %v", err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "ref.wav"), makeTransportTestWAV(16000, 1600), 0o644); err != nil {
		t.Fatalf("write seed ref.wav: %v", err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "manifest.json"), []byte(`{"id":"local-seed","name":"Seed","version":"0.1.0","voice":{"refAudio":"ref.wav","refText":"测试参考句"}}`), 0o644); err != nil {
		t.Fatalf("write seed manifest: %v", err)
	}

	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	packLoader := pack.NewLoader(packsDir, st)
	if _, err := packLoader.SetActivePack(context.Background(), "local-seed"); err != nil {
		t.Fatalf("SetActivePack(local-seed): %v", err)
	}

	studioMux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: true,
		Packs:        packLoader,
	})
	releaseMux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: false,
		Packs:        packLoader,
	})

	// 1. Release mode strips ALL /api/studio/packs* endpoints with physical 404 while keeping public /api/pack/active.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/studio/packs"},
		{http.MethodPost, "/api/studio/packs"},
		{http.MethodPut, "/api/studio/packs/active"},
		{http.MethodPost, "/api/studio/packs/import"},
		{http.MethodPut, "/api/studio/packs/local-a"},
		{http.MethodDelete, "/api/studio/packs/local-a"},
		{http.MethodGet, "/api/studio/packs/demo/export"},
		{http.MethodGet, "/api/studio/packs/demo/media/idle"},
		{http.MethodPost, "/api/studio/packs/local-a/media/backdrop"},
		{http.MethodDelete, "/api/studio/packs/local-a/media/backdrop"},
	} {
		rec := httptest.NewRecorder()
		releaseMux.ServeHTTP(rec, loopbackReq(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("release mode expected 404 for %s %s, got %d", tc.method, tc.path, rec.Code)
		}
	}

	pubActiveRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(pubActiveRec, loopbackReq(http.MethodGet, "/api/pack/active", nil))
	if pubActiveRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for public GET /api/pack/active, got %d: %s", pubActiveRec.Code, pubActiveRec.Body.String())
	}
	var activeResp protocol.ActivePackResponse
	if err := json.NewDecoder(pubActiveRec.Body).Decode(&activeResp); err != nil {
		t.Fatalf("decode active pack: %v", err)
	}
	if activeResp.ID != "local-seed" || activeResp.HasBackdrop || !activeResp.HasRefAudio {
		t.Fatalf("unexpected seed active pack response: %+v", activeResp)
	}

	// 2. Studio flow: list -> create private pack -> upload png backdrop -> activate -> verify public backdrop + 206 Range -> export -> delete -> re-import.
	createRec := httptest.NewRecorder()
	studioMux.ServeHTTP(createRec, loopbackReq(http.MethodPost, "/api/studio/packs", bytes.NewBufferString(
		`{"id":"local-http-test","name":"HTTP 测试角色"}`,
	)))
	if createRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating pack, got %d: %s", createRec.Code, createRec.Body.String())
	}

	// Build a valid PNG in memory and upload as backdrop.
	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	img.Set(10, 10, color.RGBA{R: 255, G: 120, B: 60, A: 255})
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	upBody, upCT := makeMultipartFileBody(t, "file", "bg.png", pngBuf.Bytes(), nil)
	upReq := loopbackReq(http.MethodPost, "/api/studio/packs/local-http-test/media/backdrop", upBody)
	upReq.Header.Set("Content-Type", upCT)
	upRec := httptest.NewRecorder()
	studioMux.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusOK {
		t.Fatalf("expected 200 uploading backdrop png, got %d: %s", upRec.Code, upRec.Body.String())
	}

	// Activate local-http-test and verify releaseMux serves its backdrop with 200 & 206 Range.
	actRec := httptest.NewRecorder()
	studioMux.ServeHTTP(actRec, loopbackReq(http.MethodPut, "/api/studio/packs/active", bytes.NewBufferString(`{"packId":"local-http-test"}`)))
	if actRec.Code != http.StatusOK {
		t.Fatalf("expected 200 activating pack, got %d: %s", actRec.Code, actRec.Body.String())
	}

	bgRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(bgRec, loopbackReq(http.MethodGet, "/api/pack/active/media/backdrop", nil))
	if bgRec.Code != http.StatusOK || bgRec.Header().Get("Content-Type") != "image/png" || bgRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unexpected public backdrop response: code=%d headers=%+v", bgRec.Code, bgRec.Header())
	}
	rangeReq := loopbackReq(http.MethodGet, "/api/pack/active/media/backdrop", nil)
	rangeReq.Header.Set("Range", "bytes=0-15")
	rangeRec := httptest.NewRecorder()
	releaseMux.ServeHTTP(rangeRec, rangeReq)
	if rangeRec.Code != http.StatusPartialContent || rangeRec.Body.Len() != 16 {
		t.Fatalf("expected 206 Partial Content with 16 bytes, got %d len=%d", rangeRec.Code, rangeRec.Body.Len())
	}

	// Export zip, delete active pack (switches to the remaining seed pack), re-import via multipart.
	expRec := httptest.NewRecorder()
	studioMux.ServeHTTP(expRec, loopbackReq(http.MethodGet, "/api/studio/packs/local-http-test/export", nil))
	if expRec.Code != http.StatusOK || expRec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("expected 200 application/zip export, got %d headers=%+v", expRec.Code, expRec.Header())
	}
	zipBytes := expRec.Body.Bytes()

	delRec := httptest.NewRecorder()
	studioMux.ServeHTTP(delRec, loopbackReq(http.MethodDelete, "/api/studio/packs/local-http-test", nil))
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting pack, got %d: %s", delRec.Code, delRec.Body.String())
	}
	var delResp protocol.PackDeleteResponse
	if err := json.NewDecoder(delRec.Body).Decode(&delResp); err != nil || delResp.ActivePackID != "local-seed" {
		t.Fatalf("expected active pack to switch to remaining local-seed, got %+v err=%v", delResp, err)
	}

	impBody, impCT := makeMultipartFileBody(t, "file", "local-http-test.zip", zipBytes, map[string]string{"id": "local-reimported"})
	impReq := loopbackReq(http.MethodPost, "/api/studio/packs/import", impBody)
	impReq.Header.Set("Content-Type", impCT)
	impRec := httptest.NewRecorder()
	studioMux.ServeHTTP(impRec, impReq)
	if impRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 re-importing pack zip, got %d: %s", impRec.Code, impRec.Body.String())
	}
	var reimported protocol.CharacterPackView
	if err := json.NewDecoder(impRec.Body).Decode(&reimported); err != nil {
		t.Fatalf("decode reimported pack: %v", err)
	}
	if reimported.ID != "local-reimported" || reimported.RefAudio.Exists || !reimported.Backdrop.Exists {
		t.Fatalf("unexpected reimported pack view: %+v", reimported)
	}

	// Verify Studio list, metadata update, preview media, and media delete routes.
	listRec := httptest.NewRecorder()
	studioMux.ServeHTTP(listRec, loopbackReq(http.MethodGet, "/api/studio/packs", nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 listing studio packs, got %d: %s", listRec.Code, listRec.Body.String())
	}
	updRec := httptest.NewRecorder()
	studioMux.ServeHTTP(updRec, loopbackReq(http.MethodPut, "/api/studio/packs/local-reimported", bytes.NewBufferString(
		`{"name":"更新后名称","description":"desc","systemPrompt":"prompt","refText":"ref"}`,
	)))
	if updRec.Code != http.StatusOK || !strings.Contains(updRec.Body.String(), "更新后名称") {
		t.Fatalf("expected 200 updating pack metadata, got %d: %s", updRec.Code, updRec.Body.String())
	}
	previewRec := httptest.NewRecorder()
	studioMux.ServeHTTP(previewRec, loopbackReq(http.MethodGet, "/api/studio/packs/local-reimported/media/backdrop", nil))
	if previewRec.Code != http.StatusOK || previewRec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("expected 200 previewing studio pack backdrop, got %d", previewRec.Code)
	}
	delMediaRec := httptest.NewRecorder()
	studioMux.ServeHTTP(delMediaRec, loopbackReq(http.MethodDelete, "/api/studio/packs/local-reimported/media/backdrop", nil))
	if delMediaRec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting pack backdrop media, got %d: %s", delMediaRec.Code, delMediaRec.Body.String())
	}

	// Non-zip import rejected with 400; deleting or mutating non-private legacy demo ids (including mixed-case) returns 400.
	badImpBody, badImpCT := makeMultipartFileBody(t, "file", "notzip.txt", []byte("plain"), nil)
	badImpReq := loopbackReq(http.MethodPost, "/api/studio/packs/import", badImpBody)
	badImpReq.Header.Set("Content-Type", badImpCT)
	badImpRec := httptest.NewRecorder()
	studioMux.ServeHTTP(badImpRec, badImpReq)
	if badImpRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 importing non-zip file, got %d", badImpRec.Code)
	}

	missingDelRec := httptest.NewRecorder()
	studioMux.ServeHTTP(missingDelRec, loopbackReq(http.MethodDelete, "/api/studio/packs/demo", nil))
	if missingDelRec.Code != http.StatusNotFound || !strings.Contains(missingDelRec.Body.String(), `"PACK_NOT_FOUND"`) {
		t.Fatalf("expected 404 PACK_NOT_FOUND deleting missing demo, got %d: %s", missingDelRec.Code, missingDelRec.Body.String())
	}
	missingUpBody, missingUpCT := makeMultipartFileBody(t, "file", "bg.png", pngBuf.Bytes(), nil)
	missingUpReq := loopbackReq(http.MethodPost, "/api/studio/packs/demo/media/backdrop", missingUpBody)
	missingUpReq.Header.Set("Content-Type", missingUpCT)
	missingUpRec := httptest.NewRecorder()
	studioMux.ServeHTTP(missingUpRec, missingUpReq)
	if missingUpRec.Code != http.StatusNotFound || !strings.Contains(missingUpRec.Body.String(), `"PACK_NOT_FOUND"`) {
		t.Fatalf("expected 404 PACK_NOT_FOUND uploading media to missing demo, got %d: %s", missingUpRec.Code, missingUpRec.Body.String())
	}

	for _, badID := range []string{"Demo", "DEMO", "con", "-bad"} {
		delBadRec := httptest.NewRecorder()
		studioMux.ServeHTTP(delBadRec, loopbackReq(http.MethodDelete, "/api/studio/packs/"+badID, nil))
		if delBadRec.Code != http.StatusBadRequest || !strings.Contains(delBadRec.Body.String(), `"INVALID_PACK_ID"`) {
			t.Fatalf("expected 400 INVALID_PACK_ID deleting invalid %q, got %d: %s", badID, delBadRec.Code, delBadRec.Body.String())
		}
		upBadBody, upBadCT := makeMultipartFileBody(t, "file", "bg.png", pngBuf.Bytes(), nil)
		upBadReq := loopbackReq(http.MethodPost, "/api/studio/packs/"+badID+"/media/backdrop", upBadBody)
		upBadReq.Header.Set("Content-Type", upBadCT)
		upBadRec := httptest.NewRecorder()
		studioMux.ServeHTTP(upBadRec, upBadReq)
		if upBadRec.Code != http.StatusBadRequest || !strings.Contains(upBadRec.Body.String(), `"INVALID_PACK_ID"`) {
			t.Fatalf("expected 400 INVALID_PACK_ID uploading media to invalid %q, got %d: %s", badID, upBadRec.Code, upBadRec.Body.String())
		}
	}
}

func TestLifecycleLeaseRouteMountedOnlyInLeaseModeAndLoopbackGuarded(t *testing.T) {
	tracker := lifecycle.NewLeaseTracker(time.Minute, time.Minute, func() {})
	t.Cleanup(tracker.Stop)

	leased := httptest.NewServer(NewMux(RouterConfig{Lease: tracker}))
	t.Cleanup(leased.Close)
	plain := httptest.NewServer(NewMux(RouterConfig{}))
	t.Cleanup(plain.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, leased.URL+lifecycle.LeaseRoute, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("attach lease through middleware: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("lease status = %d, want 200", resp.StatusCode)
	}

	rebind, err := http.NewRequest(http.MethodGet, leased.URL+lifecycle.LeaseRoute, nil)
	if err != nil {
		t.Fatal(err)
	}
	rebind.Host = "evil.example"
	rebindResp, err := http.DefaultClient.Do(rebind)
	if err != nil {
		t.Fatalf("rebinding request: %v", err)
	}
	defer rebindResp.Body.Close()
	if rebindResp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-loopback Host lease status = %d, want 403", rebindResp.StatusCode)
	}

	absent, err := http.Get(plain.URL + lifecycle.LeaseRoute)
	if err != nil {
		t.Fatal(err)
	}
	defer absent.Body.Close()
	if absent.StatusCode != http.StatusNotFound {
		t.Fatalf("lease route without lease mode = %d, want 404", absent.StatusCode)
	}
}

type interruptedTTSProvider struct{}

func (interruptedTTSProvider) Synthesize(_ context.Context, _ tts.SynthesizeRequest) (tts.SynthesizeResult, error) {
	return tts.SynthesizeResult{}, sensory.ErrTTSInterrupted
}

func (interruptedTTSProvider) SynthesizeStream(_ context.Context, _ tts.SynthesizeRequest) (tts.StreamSynthesizeResult, error) {
	return tts.StreamSynthesizeResult{}, sensory.ErrTTSInterrupted
}

type countingVoiceSynth struct {
	mu            sync.Mutex
	interruptHits int
}

func (c *countingVoiceSynth) Synthesize(_ context.Context, _ string, _, _ string) (tts.SynthesizeResult, string, error) {
	return tts.SynthesizeResult{}, "local", nil
}

func (c *countingVoiceSynth) InterruptTTS(_ context.Context) bool {
	c.mu.Lock()
	c.interruptHits++
	c.mu.Unlock()
	return true
}

func TestVoiceSynthesizeInterruptedMapsHTTP499AndVoiceInterruptEndpoint(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	voiceDir := filepath.Join(root, "packs", "local-voice")
	if err := os.MkdirAll(voiceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(voiceDir, "ref.wav"), makeTransportTestWAV(16000, 1600), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(voiceDir, "manifest.json"), []byte(`{"id":"local-voice","voice":{"refAudio":"ref.wav","refText":"测试参考句"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ttsWeight := filepath.Join(root, "models", "tts", "model.safetensors")
	if err := os.MkdirAll(filepath.Dir(ttsWeight), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ttsWeight, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       filepath.Join(root, ".runtime"),
		DefaultModelsDir: filepath.Join(root, "models"),
		ModelCatalog: []modelmgr.CatalogItem{
			{ID: protocol.DefaultTTSModelID, Kind: modelmgr.KindModel, Slot: "tts", Name: "Qwen3-TTS", Version: "v1", RelPath: "tts/model.safetensors"},
		},
	}, st, logger)
	t.Cleanup(mgr.Shutdown)

	packLoader := pack.NewLoader(filepath.Join(root, "packs"), st)
	if _, err := packLoader.SetActivePack(context.Background(), "local-voice"); err != nil {
		t.Fatalf("SetActivePack(local-voice): %v", err)
	}
	sensorySvc := sensory.NewService(st, mgr, nil, logger)
	sensorySvc.SetVoiceRuntime(packLoader, nil, nil, interruptedTTSProvider{}, nil)
	if _, err := sensorySvc.UpdateConfig(context.Background(), "tts", protocol.UpdateSensoryRequest{
		Mode:       "local",
		ProviderID: protocol.DefaultTTSModelID,
	}); err != nil {
		t.Fatalf("enable local tts: %v", err)
	}

	countingSynth := &countingVoiceSynth{}
	voicePipe := engine.NewVoicePipeline(countingSynth, logger)
	t.Cleanup(voicePipe.Shutdown)

	mux := NewMux(RouterConfig{
		Logger:  logger,
		Sensory: sensorySvc,
		Voice:   voicePipe,
	})

	// 1. Both /api/voice/synthesize and /api/voice/synthesize/stream map ErrTTSInterrupted -> HTTP 499 TTS_INTERRUPTED.
	for _, ep := range []string{"/api/voice/synthesize", "/api/voice/synthesize/stream"} {
		rec := httptest.NewRecorder()
		req := loopbackReq(http.MethodPost, ep, strings.NewReader(`{"text":"被打断测试","language":"zh"}`))
		req.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(rec, req)
		if rec.Code != 499 || !strings.Contains(rec.Body.String(), `"TTS_INTERRUPTED"`) {
			t.Fatalf("%s expected 499 TTS_INTERRUPTED, got code=%d body=%q", ep, rec.Code, rec.Body.String())
		}
	}

	// 2. POST /api/voice/interrupt delegates through VoicePipeline once (no duplicate call).
	intRec := httptest.NewRecorder()
	mux.ServeHTTP(intRec, loopbackReq(http.MethodPost, "/api/voice/interrupt", nil))
	if intRec.Code != http.StatusOK {
		t.Fatalf("POST /api/voice/interrupt code=%d body=%q", intRec.Code, intRec.Body.String())
	}
	var resp protocol.VoiceInterruptResponse
	if err := json.NewDecoder(intRec.Body).Decode(&resp); err != nil || !resp.Interrupted {
		t.Fatalf("expected interrupted=true response, got %+v err=%v", resp, err)
	}
	countingSynth.mu.Lock()
	hits := countingSynth.interruptHits
	countingSynth.mu.Unlock()
	if hits != 1 {
		t.Fatalf("expected exactly 1 downstream InterruptTTS call via VoicePipeline, got %d", hits)
	}
}

func TestDiagnosticsAndStudioLogsEndpointsAndIsolation(t *testing.T) {
	root := t.TempDir()
	logsDir := filepath.Join(root, ".runtime", "logs")
	diagSvc := diaglog.NewService(logsDir)
	t.Cleanup(func() { _ = diagSvc.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	studioMux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: true,
		DiagLog:      diagSvc,
	})
	playerOnlyMux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: false,
		DiagLog:      diagSvc,
	})

	// 1. Public POST /api/diagnostics/events works in both Studio and Player-only release builds and redacts secrets.
	payload := `{"events":[{"level":"warn","category":"voice","event":"tts_stream_fallback","detail":"failed bearer sk-secret-123456","meta":{"chars":42}}]}`
	for _, tc := range []struct {
		name string
		mux  http.Handler
	}{
		{"studio-enabled", studioMux},
		{"player-only", playerOnlyMux},
	} {
		rec := httptest.NewRecorder()
		req := loopbackReq(http.MethodPost, "/api/diagnostics/events", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		tc.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s POST /api/diagnostics/events expected 200, got %d body=%q", tc.name, rec.Code, rec.Body.String())
		}
		var ack protocol.ClientDiagnosticEventsResponse
		if err := json.NewDecoder(rec.Body).Decode(&ack); err != nil || ack.Accepted != 1 {
			t.Fatalf("%s unexpected ack: %+v err=%v", tc.name, ack, err)
		}
	}

	// 2. Empty events batch -> 400 INVALID_DIAGNOSTIC_EVENTS.
	badEvRec := httptest.NewRecorder()
	badEvReq := loopbackReq(http.MethodPost, "/api/diagnostics/events", strings.NewReader(`{"events":[]}`))
	badEvReq.Header.Set("Content-Type", "application/json")
	studioMux.ServeHTTP(badEvRec, badEvReq)
	if badEvRec.Code != http.StatusBadRequest || !strings.Contains(badEvRec.Body.String(), `"INVALID_DIAGNOSTIC_EVENTS"`) {
		t.Fatalf("expected 400 INVALID_DIAGNOSTIC_EVENTS, got code=%d body=%q", badEvRec.Code, badEvRec.Body.String())
	}

	// 3. Studio GET /api/studio/logs queries persisted player events with filtering and redaction.
	logsRec := httptest.NewRecorder()
	studioMux.ServeHTTP(logsRec, loopbackReq(http.MethodGet, "/api/studio/logs?source=player&level=warn&limit=50", nil))
	if logsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/studio/logs expected 200, got %d body=%q", logsRec.Code, logsRec.Body.String())
	}
	var logsResp protocol.DiagnosticLogsResponse
	if err := json.NewDecoder(logsRec.Body).Decode(&logsResp); err != nil {
		t.Fatalf("decode studio logs: %v", err)
	}
	if len(logsResp.Entries) < 2 {
		t.Fatalf("expected >=2 persisted player events, got %d", len(logsResp.Entries))
	}
	if strings.Contains(logsRec.Body.String(), "sk-secret-123456") {
		t.Fatalf("secret leaked in GET /api/studio/logs response: %s", logsRec.Body.String())
	}

	// 4. Invalid source or limit -> 400 INVALID_LOG_QUERY.
	for _, badPath := range []string{"/api/studio/logs?source=../../etc", "/api/studio/logs?limit=abc", "/api/studio/logs?limit=-5"} {
		rec := httptest.NewRecorder()
		studioMux.ServeHTTP(rec, loopbackReq(http.MethodGet, badPath, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s expected 400, got %d body=%q", badPath, rec.Code, rec.Body.String())
		}
	}

	// 5. Studio GET /api/studio/logs/export returns sanitized text/plain attachment.
	expRec := httptest.NewRecorder()
	studioMux.ServeHTTP(expRec, loopbackReq(http.MethodGet, "/api/studio/logs/export?source=player", nil))
	if expRec.Code != http.StatusOK {
		t.Fatalf("GET /api/studio/logs/export expected 200, got %d body=%q", expRec.Code, expRec.Body.String())
	}
	if !strings.HasPrefix(expRec.Header().Get("Content-Type"), "text/plain") ||
		!strings.Contains(expRec.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("unexpected export headers: ct=%q cd=%q", expRec.Header().Get("Content-Type"), expRec.Header().Get("Content-Disposition"))
	}
	if strings.Contains(expRec.Body.String(), "sk-secret-123456") || !strings.Contains(expRec.Body.String(), "tts_stream_fallback") {
		t.Fatalf("unexpected export content: %s", expRec.Body.String())
	}

	// 6. Release isolation: EnableStudio=false strictly returns 404 for /api/studio/logs*.
	for _, studioPath := range []string{"/api/studio/logs", "/api/studio/logs/export"} {
		rec := httptest.NewRecorder()
		playerOnlyMux.ServeHTTP(rec, loopbackReq(http.MethodGet, studioPath, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("EnableStudio=false %s expected 404, got %d", studioPath, rec.Code)
		}
	}
}

type panicSTTProvider struct {
	calls atomic.Int32
}

func (p *panicSTTProvider) Transcribe(_ context.Context, _ stt.TranscribeRequest) (stt.TranscribeResult, error) {
	p.calls.Add(1)
	return stt.TranscribeResult{Text: "should-not-run"}, nil
}

type panicTurnAnalyzer struct {
	calls atomic.Int32
}

func (p *panicTurnAnalyzer) AnalyzeTurn(_ context.Context, _ voice.AnalyzeTurnPayload) (voice.AnalyzeTurnOutcome, error) {
	p.calls.Add(1)
	return voice.AnalyzeTurnOutcome{Complete: true}, nil
}

type recordingGuardTTSProvider struct {
	calls atomic.Int32
}

func (r *recordingGuardTTSProvider) Synthesize(_ context.Context, _ tts.SynthesizeRequest) (tts.SynthesizeResult, error) {
	r.calls.Add(1)
	return tts.SynthesizeResult{
		Audio:           []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x80\x3e\x00\x00\x00\x7d\x00\x00\x02\x00\x10\x00data\x00\x00\x00\x00"),
		MimeType:        "audio/wav",
		SampleRate:      16000,
		AudioDurationMS: 200,
		LatencyMS:       20,
		Device:          "rocm",
	}, nil
}

func TestVoiceLiveRoutesBlockImplicitResurrectionAndBroadcastCompanionState(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Seed local custom_voice TTS + local STT model weights so downstream calls WOULD run if unguarded.
	cvDir := filepath.Join(root, "models", "tts", "voice-v6")
	if err := os.MkdirAll(filepath.Join(cvDir, "speech_tokenizer"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"model.safetensors", "speech_tokenizer/model.safetensors"} {
		if err := os.WriteFile(filepath.Join(cvDir, filepath.FromSlash(rel)), []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cvDir, "config.json"), []byte(`{"tts_model_type":"custom_voice","talker_config":{"spk_id":{"kui":3000}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sttDir := filepath.Join(root, "models", "stt", "sensevoice")
	if err := os.MkdirAll(sttDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sttDir, "model.int8.onnx"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       filepath.Join(root, ".runtime"),
		DefaultModelsDir: filepath.Join(root, "models"),
		ModelCatalog: []modelmgr.CatalogItem{
			{ID: "local-tts-v6", Kind: modelmgr.KindModel, Slot: "tts", Name: "TTS", Version: "v6", RelPath: "tts/voice-v6/model.safetensors"},
			{ID: "sensevoice-small", Kind: modelmgr.KindModel, Slot: "stt", Name: "STT", Version: "v1", RelPath: "stt/sensevoice/model.int8.onnx"},
		},
	}, st, logger)
	t.Cleanup(mgr.Shutdown)

	sttProv := &panicSTTProvider{}
	turnProv := &panicTurnAnalyzer{}
	ttsProv := &recordingGuardTTSProvider{}
	sensorySvc := sensory.NewService(st, mgr, nil, logger)
	sensorySvc.SetVoiceRuntime(nil, sttProv, nil, ttsProv, nil)
	sensorySvc.SetTurnRuntime(filepath.Join(root, ".runtime"), turnProv)
	if _, err := sensorySvc.UpdateConfig(context.Background(), "tts", protocol.UpdateSensoryRequest{Mode: "local", ProviderID: "local-tts-v6"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sensorySvc.UpdateConfig(context.Background(), "stt", protocol.UpdateSensoryRequest{Mode: "local", ProviderID: "sensevoice-small"}); err != nil {
		t.Fatal(err)
	}

	chatSvc := engine.NewChatService(nil, st, logger)
	t.Cleanup(chatSvc.Shutdown)
	petHub := NewPetSyncHub()
	sensorySvc.SetFeatureStateProvider(func() protocol.CompanionFeatures {
		return chatSvc.GetCompanionFeatures(context.Background())
	})
	sensorySvc.SetOnStateChange(func() {
		petHub.Publish(protocol.PetSyncEvent{
			Type:        "companion_state_changed",
			TimestampMS: time.Now().UnixMilli(),
		})
	})

	mux := NewMux(RouterConfig{
		Logger:  logger,
		Sensory: sensorySvc,
		Chat:    chatSvc,
		PetSync: petHub,
	})

	const tinyWavB64 = "UklGRiQAAABXQVZFZm10IBAAAAABAAEAQB8AAEAfAAABAAgAZGF0YQAAAAA="

	// 0. Invalid empty input returns 400 BEFORE feature-disabled 409 symmetrically across all routes.
	emptyAudioRec := httptest.NewRecorder()
	emptyAudioReq := loopbackReq(http.MethodPost, "/api/voice/transcribe", strings.NewReader(`{"audioBase64":""}`))
	emptyAudioReq.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(emptyAudioRec, emptyAudioReq)
	if emptyAudioRec.Code != http.StatusBadRequest {
		t.Fatalf("empty audio transcribe expected 400 before feature guard, got %d %q", emptyAudioRec.Code, emptyAudioRec.Body.String())
	}

	// 1. Both toggles default OFF: all 4 live voice routes MUST return 409 VOICE_FEATURE_DISABLED
	// without invoking downstream providers (zero sidecar resurrection).
	for _, tc := range []struct {
		path string
		body string
	}{
		{"/api/voice/transcribe", `{"audioBase64":"` + tinyWavB64 + `","audioMime":"audio/wav"}`},
		{"/api/voice/turn-check", `{"audioBase64":"` + tinyWavB64 + `","audioMime":"audio/wav"}`},
		{"/api/voice/synthesize", `{"text":"不应拉起进程","language":"zh"}`},
		{"/api/voice/synthesize/stream", `{"text":"不应拉起流式进程","language":"zh"}`},
	} {
		rec := httptest.NewRecorder()
		req := loopbackReq(http.MethodPost, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"VOICE_FEATURE_DISABLED"`) {
			t.Fatalf("%s expected 409 VOICE_FEATURE_DISABLED when toggle off, got code=%d body=%q", tc.path, rec.Code, rec.Body.String())
		}
	}
	if sttProv.calls.Load() != 0 || turnProv.calls.Load() != 0 || ttsProv.calls.Load() != 0 {
		t.Fatalf("guarded off-state live routes must not invoke providers: stt=%d turn=%d tts=%d", sttProv.calls.Load(), turnProv.calls.Load(), ttsProv.calls.Load())
	}

	// 2. Explicit Studio/panel audition (/api/sensory/tts/test) remains allowed even when toggle is OFF.
	testRec := httptest.NewRecorder()
	testReq := loopbackReq(http.MethodPost, "/api/sensory/tts/test", strings.NewReader(`{"text":"试听测试"}`))
	testReq.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(testRec, testReq)
	if testRec.Code != http.StatusOK || ttsProv.calls.Load() != 1 {
		t.Fatalf("POST /api/sensory/tts/test should stay allowed when toggle off, got code=%d calls=%d body=%q", testRec.Code, ttsProv.calls.Load(), testRec.Body.String())
	}

	// 3. Enabling ONLY voiceSpeakEnabled allows /api/voice/synthesize while /api/voice/transcribe stays 409.
	on := true
	if _, err := chatSvc.UpdateCompanionFeatures(context.Background(), protocol.UpdateCompanionFeaturesRequest{VoiceSpeakEnabled: &on}); err != nil {
		t.Fatalf("enable voiceSpeakEnabled: %v", err)
	}
	synthRec := httptest.NewRecorder()
	synthReq := loopbackReq(http.MethodPost, "/api/voice/synthesize", strings.NewReader(`{"text":"开启后允许合成","language":"zh"}`))
	synthReq.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(synthRec, synthReq)
	if synthRec.Code != http.StatusOK || ttsProv.calls.Load() != 2 {
		t.Fatalf("expected 200 /api/voice/synthesize when voiceSpeakEnabled=true, got code=%d calls=%d body=%q", synthRec.Code, ttsProv.calls.Load(), synthRec.Body.String())
	}
	sttBlockedRec := httptest.NewRecorder()
	sttBlockedReq := loopbackReq(http.MethodPost, "/api/voice/transcribe", strings.NewReader(`{"audioBase64":"`+tinyWavB64+`","audioMime":"audio/wav"}`))
	sttBlockedReq.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(sttBlockedRec, sttBlockedReq)
	if sttBlockedRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 /api/voice/transcribe while voiceCallEnabled=false, got code=%d", sttBlockedRec.Code)
	}

	// 4. API STT mode: enabling voiceCallEnabled and calling /api/voice/turn-check degrades cleanly
	// without ever invoking the local CPU turnAnalyzer!
	if _, err := sensorySvc.UpdateConfig(context.Background(), "stt", protocol.UpdateSensoryRequest{
		Mode:     "api",
		Endpoint: "https://api.openai.com/v1/audio/transcriptions",
		Model:    "whisper-1",
	}); err != nil {
		t.Fatalf("switch stt to api: %v", err)
	}
	if _, err := chatSvc.UpdateCompanionFeatures(context.Background(), protocol.UpdateCompanionFeaturesRequest{VoiceCallEnabled: &on}); err != nil {
		t.Fatalf("enable voiceCallEnabled: %v", err)
	}
	turnAPIRec := httptest.NewRecorder()
	turnAPIReq := loopbackReq(http.MethodPost, "/api/voice/turn-check", strings.NewReader(`{"audioBase64":"`+tinyWavB64+`","audioMime":"audio/wav"}`))
	turnAPIReq.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(turnAPIRec, turnAPIReq)
	if turnAPIRec.Code != http.StatusOK || !strings.Contains(turnAPIRec.Body.String(), `"stt_not_local"`) {
		t.Fatalf("expected 200 fallback stt_not_local for API STT turn-check, got code=%d body=%q", turnAPIRec.Code, turnAPIRec.Body.String())
	}
	if turnProv.calls.Load() != 0 {
		t.Fatalf("API STT mode must NEVER invoke local CPU turnAnalyzer, got %d calls", turnProv.calls.Load())
	}

	// 5. Updating sensory config broadcasts companion_state_changed exactly once via service callback (no duplicate).
	ch, unsub := petHub.Subscribe()
	defer unsub()
	updRec := httptest.NewRecorder()
	updReq := loopbackReq(http.MethodPut, "/api/sensory/tts", strings.NewReader(`{"mode":"local","providerId":"local-tts-v6"}`))
	updReq.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(updRec, updReq)
	if updRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/sensory/tts failed: code=%d body=%q", updRec.Code, updRec.Body.String())
	}
	select {
	case ev := <-ch:
		if ev.Type != "companion_state_changed" {
			t.Fatalf("expected companion_state_changed event, got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for companion_state_changed SSE event on PUT /api/sensory/tts")
	}
	select {
	case dup := <-ch:
		t.Fatalf("expected single companion_state_changed broadcast (no duplicate from handler), got extra %+v", dup)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestStudioImportBundleStrictBoolParams(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	live2dMgr := live2d.NewManager(filepath.Join(root, "live2d"), st)
	petMgr := petassets.NewManager(filepath.Join(root, "pet-assets"))
	packLoader := pack.NewLoader(filepath.Join(root, "packs"), st)
	bundleSvc := bundle.NewService(live2dMgr, petMgr, packLoader, nil, nil, nil, st, logger)

	mux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: true,
		Live2D:       live2dMgr,
		PetAssets:    petMgr,
		Packs:        packLoader,
		Bundle:       bundleSvc,
	})

	postMultipart := func(fields map[string]string, zipBytes []byte) *httptest.ResponseRecorder {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		for k, v := range fields {
			if err := mw.WriteField(k, v); err != nil {
				t.Fatalf("WriteField(%s): %v", k, err)
			}
		}
		if len(zipBytes) > 0 {
			fw, err := mw.CreateFormFile("file", "bundle.zip")
			if err != nil {
				t.Fatalf("CreateFormFile: %v", err)
			}
			if _, err := fw.Write(zipBytes); err != nil {
				t.Fatalf("write zip bytes: %v", err)
			}
		}
		if err := mw.Close(); err != nil {
			t.Fatalf("close multipart: %v", err)
		}
		req := loopbackReq(http.MethodPost, "/api/studio/bundle/import", &body)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	buildMinimalBundleZip := func(id, name string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		bw, err := zw.Create("bundle.json")
		if err != nil {
			t.Fatalf("create bundle.json in zip: %v", err)
		}
		bundleManifest, _ := json.Marshal(protocol.BundleManifest{
			SchemaVersion: 1,
			Name:          name,
			Includes:      []string{protocol.BundleFolderVoicePack},
			VoicePack:     &protocol.BundleVoicePackMeta{ID: id, Name: name},
		})
		if _, err := bw.Write(bundleManifest); err != nil {
			t.Fatalf("write bundle.json: %v", err)
		}
		mw, err := zw.Create("voice-pack/manifest.json")
		if err != nil {
			t.Fatalf("create voice-pack/manifest.json in zip: %v", err)
		}
		raw, _ := json.Marshal(map[string]any{"id": id, "name": name, "version": "1.0.0"})
		if _, err := mw.Write(raw); err != nil {
			t.Fatalf("write voice-pack/manifest.json: %v", err)
		}
		if err := zw.Close(); err != nil {
			t.Fatalf("close zip: %v", err)
		}
		return buf.Bytes()
	}

	// Invalid overwrite/activate values (and oversized >16 bytes) must fail closed with HTTP 400 INVALID_BUNDLE_PARAM.
	for _, tc := range []struct {
		name   string
		fields map[string]string
	}{
		{"invalid_overwrite_yes", map[string]string{"overwrite": "yes"}},
		{"invalid_overwrite_t", map[string]string{"overwrite": "t"}},
		{"invalid_overwrite_oversized", map[string]string{"overwrite": "true             x"}},
		{"invalid_activate_maybe", map[string]string{"activate": "maybe"}},
		{"invalid_activate_2", map[string]string{"activate": "2"}},
		{"invalid_activate_oversized", map[string]string{"activate": strings.Repeat("1", 17)}},
	} {
		rec := postMultipart(tc.fields, nil)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"INVALID_BUNDLE_PARAM"`) {
			t.Fatalf("%s: expected 400 INVALID_BUNDLE_PARAM, got code=%d body=%s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// Valid empty strings pass bool validation cleanly.
	recEmpty := postMultipart(map[string]string{"overwrite": "", "activate": ""}, nil)
	if recEmpty.Code != http.StatusBadRequest || !strings.Contains(recEmpty.Body.String(), `"MISSING_FILE"`) {
		t.Fatalf("empty bool fields: expected MISSING_FILE, got code=%d body=%s", recEmpty.Code, recEmpty.Body.String())
	}

	// End-to-end verification that parsed overwrite/activate booleans drive real persistence & activation state.
	ctx := context.Background()
	v1Zip := buildMinimalBundleZip("local-booltest", "Pack V1")
	rec1 := postMultipart(map[string]string{"overwrite": "false", "activate": "false"}, v1Zip)
	if rec1.Code != http.StatusCreated {
		t.Fatalf("v1 import failed: code=%d body=%s", rec1.Code, rec1.Body.String())
	}
	var res1 protocol.BundleImportResult
	if err := json.NewDecoder(rec1.Body).Decode(&res1); err != nil || res1.VoicePack == nil || res1.VoicePack.ID != "local-booltest" || res1.VoicePack.Name != "Pack V1" {
		t.Fatalf("unexpected v1 import response: err=%v res=%+v", err, res1)
	}
	if gotActive := packLoader.ActivePackID(ctx); gotActive != "" {
		t.Fatalf("activate=false must keep active pack empty, got %q", gotActive)
	}

	// Second import with same ID + overwrite=0, activate=0 must NOT overwrite local-booltest and must NOT activate.
	v2Zip := buildMinimalBundleZip("local-booltest", "Pack V2")
	rec2 := postMultipart(map[string]string{"overwrite": "0", "activate": "0"}, v2Zip)
	if rec2.Code != http.StatusCreated {
		t.Fatalf("v2 non-overwrite import failed: code=%d body=%s", rec2.Code, rec2.Body.String())
	}
	var res2 protocol.BundleImportResult
	if err := json.NewDecoder(rec2.Body).Decode(&res2); err != nil || res2.VoicePack == nil || res2.VoicePack.ID == "local-booltest" {
		t.Fatalf("overwrite=0 must allocate a distinct pack ID instead of overwriting local-booltest: err=%v res=%+v", err, res2)
	}
	findPackName := func(id string) string {
		listed, lErr := packLoader.ListPacks(ctx)
		if lErr != nil {
			t.Fatalf("ListPacks: %v", lErr)
		}
		for _, item := range listed.Items {
			if item.ID == id {
				return item.Name
			}
		}
		t.Fatalf("pack %q not found in ListPacks: %+v", id, listed.Items)
		return ""
	}
	if gotName := findPackName("local-booltest"); gotName != "Pack V1" {
		t.Fatalf("overwrite=0 corrupted original local-booltest: gotName=%q", gotName)
	}
	if gotActive := packLoader.ActivePackID(ctx); gotActive != "" {
		t.Fatalf("activate=0 must keep active pack empty, got %q", gotActive)
	}

	// Third import with overwrite=TRUE, activate=1 must overwrite local-booltest in place AND activate it in SQLite.
	rec3 := postMultipart(map[string]string{"overwrite": "TRUE", "activate": "1"}, v2Zip)
	if rec3.Code != http.StatusCreated {
		t.Fatalf("v2 overwrite+activate import failed: code=%d body=%s", rec3.Code, rec3.Body.String())
	}
	var res3 protocol.BundleImportResult
	if err := json.NewDecoder(rec3.Body).Decode(&res3); err != nil || res3.VoicePack == nil || res3.VoicePack.ID != "local-booltest" || res3.VoicePack.Name != "Pack V2" {
		t.Fatalf("overwrite=TRUE must update local-booltest to Pack V2: err=%v res=%+v", err, res3)
	}
	if gotName := findPackName("local-booltest"); gotName != "Pack V2" {
		t.Fatalf("expected persisted local-booltest updated to Pack V2, gotName=%q", gotName)
	}
	if gotActive := packLoader.ActivePackID(ctx); gotActive != "local-booltest" {
		t.Fatalf("activate=1 must switch active pack to local-booltest, got %q", gotActive)
	}
}

func TestStudioUpdateLive2DLabelsHTTPAndSSE(t *testing.T) {
	root := t.TempDir()
	live2dRoot := filepath.Join(root, "live2d")
	primaryDir := filepath.Join(live2dRoot, "muxiaokui")
	if err := os.MkdirAll(primaryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(primaryDir, "hero.moc3"), []byte("MOC3test"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(primaryDir, "hero.model3.json"), []byte(`{"Version":3,"FileReferences":{"Moc":"hero.moc3","Textures":["texture_00.png"],"Expressions":[{"Name":"happy","File":"happy.exp3.json"}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(primaryDir, "texture_00.png"), []byte("\x89PNG\r\n\x1a\nhero"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(primaryDir, "happy.exp3.json"), []byte(`{"Type":"Live2D Expression","Parameters":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	otherDir := filepath.Join(live2dRoot, "local-other")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		name string
		data string
	}{
		{"other.moc3", "MOC3test"},
		{"other.model3.json", `{"Version":3,"FileReferences":{"Moc":"other.moc3","Textures":["texture_00.png"]}}`},
		{"texture_00.png", "\x89PNG\r\n\x1a\nother"},
	} {
		if err := os.WriteFile(filepath.Join(otherDir, f.name), []byte(f.data), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	l2dMgr := live2d.NewManager(live2dRoot, st)
	if _, err := l2dMgr.SetActiveModel(context.Background(), "muxiaokui"); err != nil {
		t.Fatalf("SetActiveModel(muxiaokui): %v", err)
	}
	petSync := NewPetSyncHub()
	eventsCh, unsubscribe := petSync.Subscribe()
	defer unsubscribe()

	handler := NewMux(RouterConfig{
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Live2D:       l2dMgr,
		PetSync:      petSync,
		EnableStudio: true,
	})

	// 1. PUT /api/studio/live2d/muxiaokui/labels updates builtin active model and broadcasts SSE live2d_updated.
	body := `{"expressions":{"happy":"开心"},"motionGroups":{"Idle":"待机"}}`
	req := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:8080/api/studio/live2d/muxiaokui/labels", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT labels status=%d body=%s", rec.Code, rec.Body.String())
	}
	var updated protocol.Live2DModelView
	if err := json.NewDecoder(rec.Body).Decode(&updated); err != nil {
		t.Fatalf("decode updated view: %v", err)
	}
	if updated.Labels.Expressions["happy"] != "开心" || updated.Labels.MotionGroups["Idle"] != "待机" {
		t.Fatalf("unexpected updated labels: %+v", updated.Labels)
	}
	select {
	case ev := <-eventsCh:
		if ev.Type != "live2d_updated" || ev.ModelID != "muxiaokui" {
			t.Fatalf("expected SSE live2d_updated for muxiaokui, got %+v", ev)
		}
	default:
		t.Fatalf("expected SSE live2d_updated event when updating active model labels")
	}

	// 2. Updating a non-active model persists its labels without broadcasting SSE live2d_updated.
	otherReq := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:8080/api/studio/live2d/local-other/labels", strings.NewReader(`{"expressions":{"wink":"眨眼"},"motionGroups":{}}`))
	otherReq.Header.Set("Content-Type", "application/json")
	otherRec := httptest.NewRecorder()
	handler.ServeHTTP(otherRec, otherReq)
	if otherRec.Code != http.StatusOK {
		t.Fatalf("PUT non-active labels status=%d body=%s", otherRec.Code, otherRec.Body.String())
	}
	select {
	case ev := <-eventsCh:
		t.Fatalf("expected no SSE broadcast for non-active model update, got %+v", ev)
	default:
	}

	// 3. GET /api/live2d/active returns persisted labels of the active model.
	activeRec := httptest.NewRecorder()
	handler.ServeHTTP(activeRec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/api/live2d/active", nil))
	if activeRec.Code != http.StatusOK {
		t.Fatalf("GET active status=%d body=%s", activeRec.Code, activeRec.Body.String())
	}
	var activeResp protocol.ActiveLive2DResponse
	if err := json.NewDecoder(activeRec.Body).Decode(&activeResp); err != nil {
		t.Fatalf("decode active response: %v", err)
	}
	if activeResp.Labels.Expressions["happy"] != "开心" {
		t.Fatalf("expected active labels to contain happy=开心, got %+v", activeResp.Labels)
	}

	// 4. Invalid payload (empty key) -> 400.
	badReq := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:8080/api/studio/live2d/muxiaokui/labels", strings.NewReader(`{"expressions":{"":"bad"},"motionGroups":{}}`))
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty label key, got %d body=%s", badRec.Code, badRec.Body.String())
	}

	// 5. Unknown model -> 404.
	missingReq := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:8080/api/studio/live2d/local-missing/labels", strings.NewReader(`{"expressions":{"happy":"x"},"motionGroups":{}}`))
	missingReq.Header.Set("Content-Type", "application/json")
	missingRec := httptest.NewRecorder()
	handler.ServeHTTP(missingRec, missingReq)
	if missingRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown model, got %d body=%s", missingRec.Code, missingRec.Body.String())
	}

	// 6. EnableStudio=false physically isolates PUT /api/studio/live2d/{id}/labels (404).
	playerOnly := NewMux(RouterConfig{
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Live2D:       l2dMgr,
		EnableStudio: false,
	})
	isoReq := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:8080/api/studio/live2d/muxiaokui/labels", strings.NewReader(body))
	isoReq.Header.Set("Content-Type", "application/json")
	isoRec := httptest.NewRecorder()
	playerOnly.ServeHTTP(isoRec, isoReq)
	if isoRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when EnableStudio=false, got %d body=%s", isoRec.Code, isoRec.Body.String())
	}
}

func TestStudioLocalModelImportEndpoint(t *testing.T) {
	mux := setupTestMux(t, true)
	srcRoot := t.TempDir()
	srcDir := filepath.Join(srcRoot, "Qwen3-TTS-Base-Import")
	files := map[string]string{
		"config.json":                               `{"tts_model_type":"base"}`,
		"model.safetensors":                         "weights",
		"speech_tokenizer/model.safetensors":        "tok",
		"speech_tokenizer/config.json":              `{}`,
		"speech_tokenizer/preprocessor_config.json": `{}`,
		"tokenizer_config.json":                     `{}`,
		"vocab.json":                                `{}`,
		"merges.txt":                                "a b\n",
		"generation_config.json":                    `{}`,
		"preprocessor_config.json":                  `{}`,
	}
	for rel, content := range files {
		full := filepath.Join(srcDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	body, err := json.Marshal(protocol.LocalModelImportRequest{SourceDir: srcDir})
	if err != nil {
		t.Fatalf("marshal import request: %v", err)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, loopbackReq(http.MethodPost, "/api/studio/models/import", bytes.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 importing local model, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp protocol.LocalModelImportResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode import response: %v", err)
	}
	if resp.Model.ID != "local-tts-Qwen3-TTS-Base-Import" || resp.Model.ModelType != "base" || resp.Model.Status != "ready" || !resp.Model.ReadOnly {
		t.Fatalf("unexpected import response model: %+v", resp.Model)
	}

	// User-fixable validation problems map to 400 INVALID_MODEL_IMPORT.
	for _, sourceDir := range []string{"", filepath.Join(srcRoot, "does-not-exist")} {
		badBody, marshalErr := json.Marshal(protocol.LocalModelImportRequest{SourceDir: sourceDir})
		if marshalErr != nil {
			t.Fatalf("marshal bad request: %v", marshalErr)
		}
		badRec := httptest.NewRecorder()
		mux.ServeHTTP(badRec, loopbackReq(http.MethodPost, "/api/studio/models/import", bytes.NewReader(badBody)))
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for sourceDir %q, got %d: %s", sourceDir, badRec.Code, badRec.Body.String())
		}
		var errResp protocol.ErrorResponse
		if err := json.NewDecoder(badRec.Body).Decode(&errResp); err != nil {
			t.Fatalf("decode error response: %v", err)
		}
		if errResp.Error.Code != "INVALID_MODEL_IMPORT" {
			t.Fatalf("expected INVALID_MODEL_IMPORT, got %+v", errResp)
		}
	}

	// Studio disabled release mode must not expose the import route.
	prodMux := setupTestMux(t, false)
	prodRec := httptest.NewRecorder()
	prodMux.ServeHTTP(prodRec, loopbackReq(http.MethodPost, "/api/studio/models/import", bytes.NewReader(body)))
	if prodRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when studio is disabled, got %d", prodRec.Code)
	}
}
