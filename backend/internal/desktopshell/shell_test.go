//go:build windows

package desktopshell

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"muxiaokui-companion/internal/lifecycle"
)

func TestBuildWebView2BrowserArgsEnablesAEC3AndAutoplay(t *testing.T) {
	args := strings.Join(buildWebView2BrowserArgs(), " ")
	for _, want := range []string{
		"--autoplay-policy=no-user-gesture-required",
		"ChromeWideEchoCancellation",
		"WebRtcAllowInputVolumeAdjustment",
		"--disable-features=HardwareMediaKeyHandling",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("expected WebView2 browser args to contain %q, got %q", want, args)
		}
	}
}

func TestIsLoopbackNavigationURIAndStudioBridgePolicy(t *testing.T) {
	allowed := []string{
		"http://127.0.0.1:18080/",
		"http://127.0.0.1:54321/studio/",
		"http://localhost:5174/",
		"http://[::1]:18080/",
		"blob:http://127.0.0.1:18080/550e8400-e29b-41d4-a716-446655440000",
		"about:blank",
	}
	for _, u := range allowed {
		if !isLoopbackNavigationURI(u) {
			t.Fatalf("expected loopback URI allowed: %q", u)
		}
	}

	blocked := []string{
		"",
		"   ",
		"https://example.com/",
		"http://192.168.1.10:18080/",
		"file:///C:/Windows/System32/cmd.exe",
		"http://user:pass@127.0.0.1:18080/",
		"javascript:alert(1)",
		"blob:https://example.com/abc",
	}
	for _, u := range blocked {
		if isLoopbackNavigationURI(u) {
			t.Fatalf("expected non-loopback/empty/unsafe URI blocked: %q", u)
		}
	}

	// isLoopbackHTTPURL must reject about:blank, blob:, and empty strings (used by ExternalURL & readyURL).
	for _, bad := range []string{"", "about:blank", "blob:http://127.0.0.1:18080/x", "file://localhost/c:/a"} {
		if isLoopbackHTTPURL(bad) {
			t.Fatalf("expected isLoopbackHTTPURL(%q) == false", bad)
		}
	}
	if !isLoopbackHTTPURL("http://127.0.0.1:51234/studio/") {
		t.Fatalf("expected valid loopback HTTP URL accepted")
	}

	const expectedStudio = "http://127.0.0.1:51234/studio/"
	if !isAllowedStudioBridgeMessage(ModeStudio, expectedStudio, "http://127.0.0.1:51234/studio/", "open-player") {
		t.Fatalf("expected same-origin loopback studio open-player message allowed")
	}
	for _, tc := range []struct {
		name string
		mode LaunchMode
		src  string
		msg  string
	}{
		{"empty source fail-closed", ModeStudio, "", "open-player"},
		{"about:blank rejected", ModeStudio, "about:blank", "open-player"},
		{"blob source rejected", ModeStudio, "blob:http://127.0.0.1:51234/uuid", "open-player"},
		{"different loopback port rejected", ModeStudio, "http://127.0.0.1:9999/studio/", "open-player"},
		{"player root path rejected", ModeStudio, "http://127.0.0.1:51234/", "open-player"},
		{"remote host rejected", ModeStudio, "https://evil.example/studio/", "open-player"},
		{"ModePlayer rejected", ModePlayer, "http://127.0.0.1:51234/studio/", "open-player"},
		{"unknown command rejected", ModeStudio, "http://127.0.0.1:51234/studio/", "exec-shell"},
	} {
		if isAllowedStudioBridgeMessage(tc.mode, expectedStudio, tc.src, tc.msg) {
			t.Fatalf("case %s: expected bridge message rejected", tc.name)
		}
	}
}

func TestModeSpecsIsolateProfilesAndStudioFlags(t *testing.T) {
	playerSpec := specForMode(ModePlayer)
	studioSpec := specForMode(ModeStudio)

	if !playerSpec.TransparentPet || !playerSpec.AllowPetBridge || playerSpec.BgA != 0 {
		t.Fatalf("ModePlayer must configure transparent pet mode with alpha=0 and pet bridge: %+v", playerSpec)
	}
	if studioSpec.TransparentPet || studioSpec.AllowPetBridge || studioSpec.BgA != 255 {
		t.Fatalf("ModeStudio must stay opaque standard window without pet bridge: %+v", studioSpec)
	}
	exStyleIdx := gwlExStyle
	if int32(exStyleIdx) != -20 {
		t.Fatalf("gwlExStyle must equal Win32 GWL_EXSTYLE (-20), got %d", int32(exStyleIdx))
	}
	if !playerSpec.AllowMicrophone {
		t.Fatalf("ModePlayer must allow microphone for duplex voice calls")
	}
	if studioSpec.AllowMicrophone {
		t.Fatalf("ModeStudio must deny microphone by least privilege")
	}
	if playerSpec.ProfileSubdir == studioSpec.ProfileSubdir {
		t.Fatalf("Player and Studio must use distinct WebView2 profile dirs so side-by-side launch never locks: %q", playerSpec.ProfileSubdir)
	}
	if playerSpec.WindowClass == studioSpec.WindowClass {
		t.Fatalf("Player and Studio must use distinct Win32 window classes")
	}
	if studioSpec.StartPath != "/studio/" || playerSpec.StartPath != "/" {
		t.Fatalf("unexpected start paths: player=%q studio=%q", playerSpec.StartPath, studioSpec.StartPath)
	}
	if playerSpec.WindowTitle != "AI 桌宠" || strings.Contains(playerSpec.WindowTitle, "沐小葵") {
		t.Fatalf("ModePlayer WindowTitle must remain character-agnostic, got %q", playerSpec.WindowTitle)
	}
	if studioSpec.WindowTitle != "AI 桌宠 Studio · 管理控制台" || strings.Contains(studioSpec.WindowTitle, "沐小葵") {
		t.Fatalf("ModeStudio WindowTitle must remain character-agnostic, got %q", studioSpec.WindowTitle)
	}
}

func TestBuildInitScriptAllowsSameOriginBlobDownloadAndChecksProtocol(t *testing.T) {
	for _, mode := range []LaunchMode{ModePlayer, ModeStudio} {
		script := buildInitScript(specForMode(mode))
		for _, want := range []string{
			`u.protocol === "blob:"`,
			`u.origin === window.location.origin`,
			`el.hasAttribute("download")`,
			`u.protocol === "http:" || u.protocol === "https:"`,
		} {
			if !strings.Contains(script, want) {
				t.Fatalf("mode %s init script missing %q", mode, want)
			}
		}
	}
	playerScript := buildInitScript(specForMode(ModePlayer))
	if strings.Contains(strings.ToLower(playerScript), "studio") || strings.Contains(playerScript, "open-player") {
		t.Fatalf("ModePlayer init script must maintain strict zero studio residue: %s", playerScript)
	}
	if !strings.Contains(playerScript, `mode: "pet"`) || !strings.Contains(playerScript, `transparent: true`) {
		t.Fatalf("ModePlayer init script missing pet metadata: %s", playerScript)
	}
}

func TestProbeEndpointChecksContentTypeAndRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/studio":
			http.Redirect(w, r, "/studio/", http.StatusFound)
		case "/missing.js":
			// Simulate SPA fallback returning 200 HTML for a missing vendor script.
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!doctype html>"))
		case "/ok.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte("/*ok*/"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	if _, err := probeEndpoint(context.Background(), client, srv.URL+"/missing.js", http.StatusOK, "javascript"); err == nil {
		t.Fatalf("expected probeEndpoint to reject 200 text/html fallback for missing .js asset")
	}
	if _, err := probeEndpoint(context.Background(), client, srv.URL+"/ok.js", http.StatusOK, "javascript"); err != nil {
		t.Fatalf("expected valid .js asset to pass probeEndpoint, got %v", err)
	}
	loc, err := probeEndpoint(context.Background(), client, srv.URL+"/studio", http.StatusFound, "")
	if err != nil || loc != "/studio/" {
		t.Fatalf("expected 302 redirect to /studio/, got loc=%q err=%v", loc, err)
	}
}

func TestBuildBackendEnvDerivesStudioFromLayoutAndEnablesLeaseMode(t *testing.T) {
	root := t.TempDir()
	playerDist := filepath.Join(root, "player-dist")
	studioDist := filepath.Join(root, "studio-dist")
	for _, d := range []string{playerDist, studioDist} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "index.html"), []byte("<!doctype html>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	inherited := []string{
		"PATH=C:\\Windows\\System32",
		"enable_studio=true",
		"STUDIO_DIST_DIR=C:\\evil\\studio",
		"SERVER_ADDR=0.0.0.0:9999",
	}

	playerEnv := buildBackendEnv(inherited, desktopConfig{
		Spec:          specForMode(ModePlayer),
		BaseDir:       root,
		PlayerDistDir: playerDist,
		StudioDistDir: studioDist,
	})
	envMap := func(kvs []string) map[string]string {
		m := map[string]string{}
		for _, kv := range kvs {
			if k, v, ok := strings.Cut(kv, "="); ok {
				m[strings.ToUpper(k)] = v
			}
		}
		return m
	}
	pm := envMap(playerEnv)
	if pm["ENABLE_STUDIO"] != "false" {
		t.Fatalf("layout without Studio must override inherited enable_studio=true with false, got %q", pm["ENABLE_STUDIO"])
	}
	if _, leaked := pm["STUDIO_DIST_DIR"]; leaked {
		t.Fatalf("layout without Studio must strip inherited STUDIO_DIST_DIR, got %q", pm["STUDIO_DIST_DIR"])
	}
	if pm["SERVER_ADDR"] != "127.0.0.1:0" || pm["LIVE2D_DIR"] != filepath.Join(root, "live2d") {
		t.Fatalf("unexpected server env: %+v", pm)
	}
	if pm[lifecycle.EnvLeaseMode] != "1" {
		t.Fatalf("shared backend must run in lease mode, got %q", pm[lifecycle.EnvLeaseMode])
	}
	if _, present := pm[lifecycle.EnvLeaseGrace]; present {
		t.Fatal("lease grace override must not be injected unless requested")
	}

	studioEnv := buildBackendEnv(inherited, desktopConfig{
		Spec:          specForMode(ModePlayer),
		BaseDir:       root,
		PlayerDistDir: playerDist,
		StudioDistDir: studioDist,
		EnableStudio:  true,
		LeaseGrace:    300 * time.Millisecond,
	})
	sm := envMap(studioEnv)
	if sm["ENABLE_STUDIO"] != "true" {
		t.Fatalf("layout with Studio build must set ENABLE_STUDIO=true even when the Player exe starts the backend, got %q", sm["ENABLE_STUDIO"])
	}
	if sm["STUDIO_DIST_DIR"] != studioDist {
		t.Fatalf("expected STUDIO_DIST_DIR=%q, got %q", studioDist, sm["STUDIO_DIST_DIR"])
	}
	if sm["PLAYER_DIST_DIR"] != playerDist {
		t.Fatalf("expected PLAYER_DIST_DIR=%q, got %q", playerDist, sm["PLAYER_DIST_DIR"])
	}
	if sm[lifecycle.EnvLeaseGrace] != "300ms" {
		t.Fatalf("expected lease grace 300ms, got %q", sm[lifecycle.EnvLeaseGrace])
	}
}

func TestPathResolvers(t *testing.T) {
	root := t.TempDir()
	distDir := filepath.Join(root, "dist")
	if err := os.MkdirAll(filepath.Join(root, "live2d"), 0o755); err != nil {
		t.Fatalf("mkdir live2d: %v", err)
	}
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	exePath := filepath.Join(distDir, "muxiaokui-studio.exe")
	if got := resolveBaseDir(exePath, ""); got != root {
		t.Fatalf("expected parent project root %q from dist exe, got %q", root, got)
	}

	srvBin := filepath.Join(distDir, "muxiaokui-server.exe")
	desktopBin := filepath.Join(distDir, "muxiaokui-desktop.exe")
	for _, p := range []string{srvBin, desktopBin} {
		if err := os.WriteFile(p, []byte("exe"), 0o755); err != nil {
			t.Fatalf("write stub exe: %v", err)
		}
	}
	if got := resolveServerBinary(exePath, root, ""); got != srvBin {
		t.Fatalf("expected sibling server bin %q, got %q", srvBin, got)
	}
	if got := resolveDesktopBinary(exePath, root); got != desktopBin {
		t.Fatalf("expected sibling desktop bin %q, got %q", desktopBin, got)
	}

	playerDist := filepath.Join(root, "frontend", "apps", "player", "dist")
	studioDist := filepath.Join(root, "frontend", "apps", "studio", "dist")
	for _, d := range []string{playerDist, studioDist} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "index.html"), []byte("<!doctype html>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := resolvePlayerDistDir(exePath, root, ""); got != playerDist {
		t.Fatalf("expected player dist %q, got %q", playerDist, got)
	}
	if got := resolveStudioDistDir(exePath, root, ""); got != studioDist {
		t.Fatalf("expected studio dist %q, got %q", studioDist, got)
	}

	// Standalone portable folder (outside dist/) resolves sibling studio-dist & baseDir == exeDir.
	portableDir := filepath.Join(t.TempDir(), "studio-app")
	portableStudioDist := filepath.Join(portableDir, "studio-dist")
	if err := os.MkdirAll(portableStudioDist, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(portableStudioDist, "index.html"), []byte("<!doctype html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	portableExe := filepath.Join(portableDir, "muxiaokui-studio.exe")
	if got := resolveBaseDir(portableExe, ""); got != portableDir {
		t.Fatalf("expected portable baseDir %q, got %q", portableDir, got)
	}
	if got := resolveStudioDistDir(portableExe, portableDir, ""); got != portableStudioDist {
		t.Fatalf("expected portable studio dist %q, got %q", portableStudioDist, got)
	}

	// Public release layout: root has 沐小葵桌宠.exe & 沐小葵桌宠后台.exe, internals live under app/.
	releaseDir := filepath.Join(t.TempDir(), "release-bundle")
	appDir := filepath.Join(releaseDir, "app")
	for _, d := range []string{
		filepath.Join(appDir, "player-dist"),
		filepath.Join(appDir, "studio-dist"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "index.html"), []byte("<!doctype html>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	appServer := filepath.Join(appDir, "muxiaokui-server.exe")
	cnPetExe := filepath.Join(releaseDir, "沐小葵桌宠.exe")
	cnStudioExe := filepath.Join(releaseDir, "沐小葵桌宠后台.exe")
	for _, p := range []string{appServer, cnPetExe, cnStudioExe} {
		if err := os.WriteFile(p, []byte("exe"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := resolveServerBinary(cnStudioExe, releaseDir, ""); got != appServer {
		t.Fatalf("expected app/muxiaokui-server.exe %q, got %q", appServer, got)
	}
	if got := resolveDesktopBinary(cnStudioExe, releaseDir); got != cnPetExe {
		t.Fatalf("expected Chinese pet launcher %q, got %q", cnPetExe, got)
	}
	if got := resolvePlayerDistDir(cnPetExe, releaseDir, ""); got != filepath.Join(appDir, "player-dist") {
		t.Fatalf("expected app/player-dist, got %q", got)
	}
	if got := resolveStudioDistDir(cnStudioExe, releaseDir, ""); got != filepath.Join(appDir, "studio-dist") {
		t.Fatalf("expected app/studio-dist, got %q", got)
	}
}

func TestComputeWindowRectClampsToSmallScreen(t *testing.T) {
	x, y, w, h := computeWindowRect(1366, 768, 1440, 900)
	if w > 1366-80 || h > 768-80 || x < 0 || y < 0 {
		t.Fatalf("expected clamped centered rect on 1366x768, got x=%d y=%d w=%d h=%d", x, y, w, h)
	}
}

func TestComputePetAnchorRectAndGazeAndHitRects(t *testing.T) {
	// 100% DPI on 1920x1040 work area (above 40px taskbar).
	x, y, w, h := computePetAnchorRect(0, 0, 1920, 1040, 460, 620, 1.0)
	if w != 460 || h != 620 || x != 1920-460-20 || y != 1040-620 {
		t.Fatalf("unexpected 100%% DPI pet anchor rect: x=%d y=%d w=%d h=%d", x, y, w, h)
	}
	// 150% DPI scales logical size cleanly and still fits work area.
	x150, y150, w150, h150 := computePetAnchorRect(0, 0, 2560, 1380, 460, 620, 1.5)
	if w150 != 690 || h150 != 930 || x150 != 2560-690-30 || y150 != 1380-930 {
		t.Fatalf("unexpected 150%% DPI pet anchor rect: x=%d y=%d w=%d h=%d", x150, y150, w150, h150)
	}
	// 300% DPI on 4K display must scale properly rather than falling back to 1.0x.
	x300, y300, w300, h300 := computePetAnchorRect(0, 0, 3840, 2100, 460, 620, 3.0)
	if w300 != 1380 || h300 != 1860 || x300 != 3840-1380-60 || y300 != 2100-1860 {
		t.Fatalf("unexpected 300%% DPI pet anchor rect: x=%d y=%d w=%d h=%d", x300, y300, w300, h300)
	}
	// Negative-origin left secondary monitor work area preserves negative anchor cleanly.
	xNeg, yNeg, wNeg, hNeg := computePetAnchorRect(-1920, 0, 0, 1040, 460, 620, 1.0)
	if wNeg != 460 || hNeg != 620 || xNeg != -460-20 || yNeg != 1040-620 {
		t.Fatalf("unexpected negative-origin monitor pet anchor: x=%d y=%d w=%d h=%d", xNeg, yNeg, wNeg, hNeg)
	}
	// Small work area clamps cleanly without negative coordinates.
	xs, ys, ws, hs := computePetAnchorRect(0, 0, 800, 580, 460, 620, 1.0)
	if xs < 0 || ys < 0 || ws > 800-24 || hs > 580-24 {
		t.Fatalf("expected small work area clamp, got x=%d y=%d w=%d h=%d", xs, ys, ws, hs)
	}

	// Hit-rect DPI mapping: CSS rect [100..300, 180..580] at 150% DPI -> physical [150..450, 270..870].
	rects := []hitRect{{X: 100, Y: 180, W: 200, H: 400}}
	if !pointInHitRects(300, 450, 1.5, rects, 460, 620) {
		t.Fatalf("expected physical point inside 150%% scaled CSS rect to hit")
	}
	if pointInHitRects(30, 30, 1.5, rects, 460, 620) {
		t.Fatalf("expected empty top-left corner to miss hit rects (click-through)")
	}
	// Empty rects fallback protects lower-center body while keeping top-left transparent.
	if !pointInHitRects(230, 420, 1.0, nil, 460, 620) {
		t.Fatalf("expected empty-rects fallback to capture center body")
	}
	if pointInHitRects(10, 10, 1.0, nil, 460, 620) {
		t.Fatalf("expected empty-rects fallback to keep outer corner click-through")
	}

	// Normalized cross-screen gaze clamps into [-1, 1].
	winRc := winRect{Left: 1400, Top: 400, Right: 1860, Bottom: 1020}
	nx, ny, ok := computeNormalizedGaze(0, 0, winRc)
	if !ok || nx < -1 || nx >= 0 || ny < -1 || ny >= 0 {
		t.Fatalf("expected negative clamped gaze for top-left cursor, got nx=%v ny=%v ok=%v", nx, ny, ok)
	}
	nx2, ny2, ok2 := computeNormalizedGaze(5000, 5000, winRc)
	if !ok2 || nx2 != 1 || ny2 != 1 {
		t.Fatalf("expected far-bottom-right cursor clamped to (1,1), got nx=%v ny=%v ok=%v", nx2, ny2, ok2)
	}
	if _, _, okBad := computeNormalizedGaze(10, 10, winRect{Left: 10, Right: 10, Top: 0, Bottom: 100}); okBad {
		t.Fatalf("expected zero-width rect gaze invalid")
	}
}

func TestParsePetBridgeMessageEnforcesOriginModeAndPayloadSchema(t *testing.T) {
	const expectedBase = "http://127.0.0.1:51234/"
	const validSrc = "http://127.0.0.1:51234/"

	msg, ok := parsePetBridgeMessage(ModePlayer, expectedBase, validSrc, `{"type":"pet-hit-rects","rects":[{"x":10,"y":20,"w":100,"h":200},{"x":0,"y":0,"w":0,"h":10}]}`)
	if !ok || msg.Type != "pet-hit-rects" || len(msg.Rects) != 1 || msg.Rects[0].W != 100 || msg.LockExpand {
		t.Fatalf("expected valid pet-hit-rects with zero-width rect filtered out and lockExpand=false, got ok=%v msg=%+v", ok, msg)
	}
	msgLockExpand, ok := parsePetBridgeMessage(ModePlayer, expectedBase, validSrc, `{"type":"pet-hit-rects","rects":[{"x":0,"y":0,"w":460,"h":620}],"lockExpand":true}`)
	if !ok || msgLockExpand.Type != "pet-hit-rects" || len(msgLockExpand.Rects) != 1 || !msgLockExpand.LockExpand {
		t.Fatalf("expected valid pet-hit-rects with lockExpand=true, got ok=%v msg=%+v", ok, msgLockExpand)
	}
	msgTop, ok := parsePetBridgeMessage(ModePlayer, expectedBase, validSrc, `{"type":"pet-set-topmost","value":false}`)
	if !ok || msgTop.Value == nil || *msgTop.Value != false {
		t.Fatalf("expected valid pet-set-topmost false, got ok=%v msg=%+v", ok, msgTop)
	}
	msgEdgeBoth, ok := parsePetBridgeMessage(ModePlayer, expectedBase, validSrc, `{"type":"pet-set-edge-habits","edgeSnap":true,"edgePeek":false}`)
	if !ok || msgEdgeBoth.EdgeSnap == nil || !*msgEdgeBoth.EdgeSnap || msgEdgeBoth.EdgePeek == nil || *msgEdgeBoth.EdgePeek {
		t.Fatalf("expected valid pet-set-edge-habits with both flags, got ok=%v msg=%+v", ok, msgEdgeBoth)
	}
	msgEdgeSnapOnly, ok := parsePetBridgeMessage(ModePlayer, expectedBase, validSrc, `{"type":"pet-set-edge-habits","edgeSnap":false}`)
	if !ok || msgEdgeSnapOnly.EdgeSnap == nil || *msgEdgeSnapOnly.EdgeSnap || msgEdgeSnapOnly.EdgePeek != nil {
		t.Fatalf("expected valid pet-set-edge-habits with edgeSnap only, got ok=%v msg=%+v", ok, msgEdgeSnapOnly)
	}
	msgEdgePeekOnly, ok := parsePetBridgeMessage(ModePlayer, expectedBase, validSrc, `{"type":"pet-set-edge-habits","edgePeek":true}`)
	if !ok || msgEdgePeekOnly.EdgePeek == nil || !*msgEdgePeekOnly.EdgePeek || msgEdgePeekOnly.EdgeSnap != nil {
		t.Fatalf("expected valid pet-set-edge-habits with edgePeek only, got ok=%v msg=%+v", ok, msgEdgePeekOnly)
	}
	panelViewSrc := validSrc + "?view=panel"
	msgPanelOpen, ok := parsePetBridgeMessage(ModePlayer, expectedBase, panelViewSrc, `{"type":"pet-panel-open","panel":"hub","width":544,"height":364,"anchorY":120,"preferSide":"left","focus":true,"seq":7}`)
	if !ok || msgPanelOpen.PanelKind != PanelKindHub || msgPanelOpen.StageWidth == nil || *msgPanelOpen.StageWidth != 544 || msgPanelOpen.StageHeight == nil || *msgPanelOpen.StageHeight != 364 || msgPanelOpen.ExpandSeq == nil || *msgPanelOpen.ExpandSeq != 7 {
		t.Fatalf("expected valid pet-panel-open, got ok=%v msg=%+v", ok, msgPanelOpen)
	}
	msgPanelResize, ok := parsePetBridgeMessage(ModePlayer, expectedBase, panelViewSrc, `{"type":"pet-panel-resize","width":240,"height":340,"seq":8}`)
	if !ok || msgPanelResize.StageWidth == nil || *msgPanelResize.StageWidth != 240 || msgPanelResize.StageHeight == nil || *msgPanelResize.StageHeight != 340 {
		t.Fatalf("expected valid pet-panel-resize, got ok=%v msg=%+v", ok, msgPanelResize)
	}
	msgPanelClose, ok := parsePetBridgeMessage(ModePlayer, expectedBase, validSrc, `{"type":"pet-panel-close","seq":8}`)
	if !ok || msgPanelClose.ExpandSeq == nil || *msgPanelClose.ExpandSeq != 8 {
		t.Fatalf("expected valid pet-panel-close, got ok=%v msg=%+v", ok, msgPanelClose)
	}
	for _, validStage := range []string{
		`{"type":"pet-set-stage-size","width":460,"height":620}`,
		`{"type":"pet-set-stage-size","width":562,"height":708}`,
		`{"type":"pet-set-stage-size","width":760,"height":880}`,
	} {
		msgStageSize, ok := parsePetBridgeMessage(ModePlayer, expectedBase, validSrc, validStage)
		if !ok || msgStageSize.StageWidth == nil || msgStageSize.StageHeight == nil {
			t.Fatalf("expected valid %s accepted, got ok=%v msg=%+v", validStage, ok, msgStageSize)
		}
	}
	for _, simple := range []string{`{"type":"pet-drag-start"}`, `{"type":"pet-quit"}`, `{"type":"pet-open-logs"}`} {
		if _, ok := parsePetBridgeMessage(ModePlayer, expectedBase, validSrc, simple); !ok {
			t.Fatalf("expected valid pet command %s allowed", simple)
		}
	}
	behMsg, ok := parsePetBridgeMessage(
		ModePlayer,
		expectedBase,
		validSrc,
		`{"type":"pet-set-shell-behaviors","fullscreenFadeEnabled":true,"clickThroughLocked":true}`,
	)
	if !ok ||
		behMsg.FullscreenFadeEnabled == nil || !*behMsg.FullscreenFadeEnabled ||
		behMsg.ClickThroughLocked == nil || !*behMsg.ClickThroughLocked {
		t.Fatalf("expected valid pet-set-shell-behaviors parsed cleanly, got ok=%v msg=%+v", ok, behMsg)
	}
	partialBeh, ok := parsePetBridgeMessage(ModePlayer, expectedBase, validSrc, `{"type":"pet-set-shell-behaviors","clickThroughLocked":false}`)
	if !ok || partialBeh.ClickThroughLocked == nil || *partialBeh.ClickThroughLocked || partialBeh.FullscreenFadeEnabled != nil {
		t.Fatalf("expected partial single-field pet-set-shell-behaviors accepted, got ok=%v msg=%+v", ok, partialBeh)
	}
	glideMoveMsg, ok := parsePetBridgeMessage(ModePlayer, expectedBase, validSrc, `{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_1","mode":"horizontal","motionStyle":"glide"}`)
	if !ok || glideMoveMsg.MoveMotionStyle != MoveMotionStyleGlide {
		t.Fatalf("expected move motionStyle=glide accepted, got ok=%v msg=%+v", ok, glideMoveMsg)
	}
	hopMoveMsg, ok := parsePetBridgeMessage(ModePlayer, expectedBase, validSrc, `{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_2","mode":"horizontal","motionStyle":"hop"}`)
	if !ok || hopMoveMsg.MoveMotionStyle != MoveMotionStyleHop {
		t.Fatalf("expected move motionStyle=hop accepted, got ok=%v msg=%+v", ok, hopMoveMsg)
	}
	// Filtered-empty rects list is valid and falls back safely to center-body capture.
	emptyAfterFilter, ok := parsePetBridgeMessage(ModePlayer, expectedBase, validSrc, `{"type":"pet-hit-rects","rects":[{"x":0,"y":0,"w":-5,"h":10}]}`)
	if !ok || len(emptyAfterFilter.Rects) != 0 {
		t.Fatalf("expected filtered-empty rects accepted with empty slice, got ok=%v msg=%+v", ok, emptyAfterFilter)
	}

	// Build oversized rects payload (> maxPetHitRects).
	manyRects := `{"type":"pet-hit-rects","rects":[` + strings.Repeat(`{"x":1,"y":1,"w":2,"h":2},`, maxPetHitRects) + `{"x":1,"y":1,"w":2,"h":2}]}`
	for _, tc := range []struct {
		name string
		mode LaunchMode
		src  string
		raw  string
	}{
		{"studio mode rejected", ModeStudio, validSrc, `{"type":"pet-quit"}`},
		{"studio launch bridge rejected in player", ModePlayer, validSrc, `{"type":"pet-open-studio"}`},
		{"empty source rejected", ModePlayer, "", `{"type":"pet-quit"}`},
		{"wrong loopback port rejected", ModePlayer, "http://127.0.0.1:9999/", `{"type":"pet-quit"}`},
		{"remote host rejected", ModePlayer, "https://evil.example/", `{"type":"pet-quit"}`},
		{"invalid json rejected", ModePlayer, validSrc, `not-json`},
		{"unknown command rejected", ModePlayer, validSrc, `{"type":"exec-cmd"}`},
		{"topmost missing bool value rejected", ModePlayer, validSrc, `{"type":"pet-set-topmost"}`},
		{"edge habits missing both flags rejected", ModePlayer, validSrc, `{"type":"pet-set-edge-habits"}`},
		{"edge habits non-bool edgeSnap rejected", ModePlayer, validSrc, `{"type":"pet-set-edge-habits","edgeSnap":"yes"}`},
		{"edge habits non-bool edgePeek rejected", ModePlayer, validSrc, `{"type":"pet-set-edge-habits","edgePeek":1}`},
		{"edge habits studio mode rejected", ModeStudio, validSrc, `{"type":"pet-set-edge-habits","edgeSnap":true}`},
		{"shell behaviors empty payload rejected", ModePlayer, validSrc, `{"type":"pet-set-shell-behaviors"}`},
		{"shell behaviors removed roamEnabled only rejected", ModePlayer, validSrc, `{"type":"pet-set-shell-behaviors","roamEnabled":true}`},
		{"shell behaviors removed windowPerchEnabled only rejected", ModePlayer, validSrc, `{"type":"pet-set-shell-behaviors","windowPerchEnabled":true}`},
		{"shell behaviors removed roamStyle only rejected", ModePlayer, validSrc, `{"type":"pet-set-shell-behaviors","roamStyle":"walk"}`},
		{"move mode invalid motionStyle rejected", ModePlayer, validSrc, `{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_bad","mode":"horizontal","motionStyle":"fly"}`},
		{"shell behaviors non-bool field rejected", ModePlayer, validSrc, `{"type":"pet-set-shell-behaviors","fullscreenFadeEnabled":"yes"}`},
		{"shell behaviors studio mode rejected", ModeStudio, validSrc, `{"type":"pet-set-shell-behaviors","fullscreenFadeEnabled":true}`},
		{"shell behaviors remote host rejected", ModePlayer, "https://evil.example/", `{"type":"pet-set-shell-behaviors","fullscreenFadeEnabled":true}`},
		{"hit rects non-bool lockExpand rejected", ModePlayer, validSrc, `{"type":"pet-hit-rects","rects":[],"lockExpand":"yes"}`},
		{"legacy pet-set-panel-expand rejected", ModePlayer, validSrc, `{"type":"pet-set-panel-expand","extraWidth":292}`},
		{"panel open studio path source rejected", ModePlayer, validSrc + "studio/", `{"type":"pet-panel-open","panel":"menu","width":240,"height":300}`},
		{"panel open unknown panel kind rejected", ModePlayer, validSrc, `{"type":"pet-panel-open","panel":"devtools","width":240,"height":300}`},
		{"panel open missing dimensions rejected", ModePlayer, validSrc, `{"type":"pet-panel-open","panel":"menu","width":240}`},
		{"panel open undersized width rejected", ModePlayer, validSrc, `{"type":"pet-panel-open","panel":"menu","width":120,"height":300}`},
		{"panel open oversized width rejected", ModePlayer, validSrc, `{"type":"pet-panel-open","panel":"hub","width":800,"height":364}`},
		{"panel open oversized height rejected", ModePlayer, validSrc, `{"type":"pet-panel-open","panel":"hub","width":544,"height":900}`},
		{"panel open invalid direction rejected", ModePlayer, validSrc, `{"type":"pet-panel-open","panel":"minigame","direction":"diagonal","width":360,"height":400}`},
		{"panel open invalid preferSide rejected", ModePlayer, validSrc, `{"type":"pet-panel-open","panel":"menu","preferSide":"center","width":240,"height":300}`},
		{"panel open negative seq rejected", ModePlayer, validSrc, `{"type":"pet-panel-open","panel":"menu","width":240,"height":300,"seq":-1}`},
		{"panel resize undersized height rejected", ModePlayer, validSrc, `{"type":"pet-panel-resize","width":240,"height":40}`},
		{"panel close negative seq rejected", ModePlayer, validSrc, `{"type":"pet-panel-close","seq":-2}`},
		{"panel open studio mode rejected", ModeStudio, validSrc, `{"type":"pet-panel-open","panel":"hub","width":544,"height":364}`},
		{"stage size missing dimensions rejected", ModePlayer, validSrc, `{"type":"pet-set-stage-size","width":500}`},
		{"stage size width 459 rejected", ModePlayer, validSrc, `{"type":"pet-set-stage-size","width":459,"height":620}`},
		{"stage size width 761 rejected", ModePlayer, validSrc, `{"type":"pet-set-stage-size","width":761,"height":620}`},
		{"stage size height 619 rejected", ModePlayer, validSrc, `{"type":"pet-set-stage-size","width":460,"height":619}`},
		{"stage size height 881 rejected", ModePlayer, validSrc, `{"type":"pet-set-stage-size","width":460,"height":881}`},
		{"stage size non-integer width rejected", ModePlayer, validSrc, `{"type":"pet-set-stage-size","width":562.5,"height":708}`},
		{"stage size studio mode rejected", ModeStudio, validSrc, `{"type":"pet-set-stage-size","width":562,"height":708}`},
		{"stage size remote host rejected", ModePlayer, "https://evil.example/", `{"type":"pet-set-stage-size","width":562,"height":708}`},
		{"open logs studio mode rejected", ModeStudio, validSrc, `{"type":"pet-open-logs"}`},
		{"open logs empty source rejected", ModePlayer, "", `{"type":"pet-open-logs"}`},
		{"open logs wrong loopback port rejected", ModePlayer, "http://127.0.0.1:9999/", `{"type":"pet-open-logs"}`},
		{"open logs remote host rejected", ModePlayer, "https://evil.example/", `{"type":"pet-open-logs"}`},
		{"too many hit rects rejected", ModePlayer, validSrc, manyRects},
	} {
		if _, ok := parsePetBridgeMessage(tc.mode, expectedBase, tc.src, tc.raw); ok {
			t.Fatalf("case %s: expected pet bridge message rejected", tc.name)
		}
	}

	root := t.TempDir()
	logsDir, err := resolveLogsDirectory(root)
	if err != nil {
		t.Fatalf("resolveLogsDirectory failed: %v", err)
	}
	wantDir := filepath.Join(root, ".runtime", "logs")
	if logsDir != wantDir {
		t.Fatalf("expected logsDir=%q, got %q", wantDir, logsDir)
	}
	if _, err := resolveLogsDirectory("   "); err == nil {
		t.Fatalf("expected empty baseDir rejected by resolveLogsDirectory")
	}

	// openLogsDirectory must return immediately without creating dirs or launching explorer when ctx is canceled.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	canceledRoot := t.TempDir()
	openLogsDirectory(canceledCtx, canceledRoot, nil)
	if _, err := os.Stat(filepath.Join(canceledRoot, ".runtime", "logs")); !os.IsNotExist(err) {
		t.Fatalf("expected canceled openLogsDirectory not to create logs dir, stat err=%v", err)
	}
}

func TestEvaluateDpiSyncTick(t *testing.T) {
	// Cold initialization captures scale without emitting a redundant sync.
	scale, ticks, sync := evaluateDpiSyncTick(1.0, 0, 0, false)
	if scale != 1.0 || ticks != 0 || sync {
		t.Fatalf("cold init: got scale=%v ticks=%d sync=%v", scale, ticks, sync)
	}

	// While dragging across monitors, pending settle ticks must NOT count down before mouse release.
	scale, ticks, sync = evaluateDpiSyncTick(1.0, 1.0, 15, true)
	if scale != 1.0 || ticks != 15 || sync {
		t.Fatalf("dragging steady scale must preserve pending ticks: got scale=%v ticks=%d sync=%v", scale, ticks, sync)
	}

	// Live RasterizationScale change immediately triggers sync and arms 15 settle ticks, even mid-drag.
	scale, ticks, sync = evaluateDpiSyncTick(1.5, 1.0, 15, true)
	if scale != 1.5 || ticks != 15 || !sync {
		t.Fatalf("scale change mid-drag must sync immediately: got scale=%v ticks=%d sync=%v", scale, ticks, sync)
	}

	// After release, settle ticks count down and trigger on 10, 4, and 0.
	curTicks := 15
	syncPoints := []int{}
	for step := 0; step < 15; step++ {
		scale, curTicks, sync = evaluateDpiSyncTick(1.5, scale, curTicks, false)
		if sync {
			syncPoints = append(syncPoints, curTicks)
		}
	}
	if curTicks != 0 || len(syncPoints) != 3 || syncPoints[0] != 10 || syncPoints[1] != 4 || syncPoints[2] != 0 {
		t.Fatalf("unexpected post-drag settle sync points: curTicks=%d syncPoints=%v", curTicks, syncPoints)
	}

	// Idle OS display scale change (>300ms later when ticks == 0) still triggers sync immediately.
	scale, ticks, sync = evaluateDpiSyncTick(1.0, 1.5, 0, false)
	if scale != 1.0 || ticks != 15 || !sync {
		t.Fatalf("idle scale change must trigger sync and re-arm ticks: got scale=%v ticks=%d sync=%v", scale, ticks, sync)
	}
}

func TestShouldReconcileDragFinishStageSize(t *testing.T) {
	work1080 := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1032}

	// Steady 100% 460x620 matching desired stage size -> no reconcile needed.
	if shouldReconcileDragFinishStageSize(460, 620, work1080, 460, 620, 460, 620, 1.0) {
		t.Fatal("steady matching 460x620@1.0 must not trigger reconcile")
	}

	// Mismatched physical dimensions (e.g. 460x620 stranded on a 150% monitor expecting 690x930) -> must reconcile!
	work150 := winRect{Left: -2160, Top: -312, Right: 0, Bottom: 3456}
	if !shouldReconcileDragFinishStageSize(460, 620, work150, 460, 620, 460, 620, 1.5) {
		t.Fatal("460x620 physical size on 150% monitor must trigger self-healing reconcile")
	}

	// Previously clamped logical height dragged onto roomy monitor -> must reconcile to restore desired height.
	if !shouldReconcileDragFinishStageSize(460, 560, work1080, 460, 560, 460, 620, 1.0) {
		t.Fatal("clamped logical height on roomy monitor must trigger restore reconcile")
	}

	// Oversized window overflowing destination work area -> must reconcile.
	smallWork := winRect{Left: 0, Top: 0, Right: 1366, Bottom: 728}
	if !shouldReconcileDragFinishStageSize(676, 840, smallWork, 676, 840, 676, 840, 1.0) {
		t.Fatal("window taller than work area must trigger reconcile")
	}

	// Already clamped exactly to destination work height (within <=2px rounding tolerance) -> steady, no loop.
	if shouldReconcileDragFinishStageSize(676, 728, smallWork, 676, 728, 676, 728, 1.0) {
		t.Fatal("already clamped steady size matching work height must not loop reconcile")
	}
}

func TestParsePetChaseModeAndSafeCursorImagePath(t *testing.T) {
	const expected = "http://127.0.0.1:51234/"

	// Valid enable payload passes parsing.
	msg, ok := parsePetBridgeMessage(ModePlayer, expected, expected, `{"type":"pet-set-chase-mode","enabled":true,"sessionId":"toy_kite_chase","speed":360,"catchRadius":72,"cursorImage":"items/toy_kite/001.png"}`)
	if !ok || msg.Type != "pet-set-chase-mode" || msg.ChaseEnabled == nil || !*msg.ChaseEnabled || msg.SessionID != "toy_kite_chase" || msg.CursorImage != "items/toy_kite/001.png" {
		t.Fatalf("expected valid chase mode message parsed, got ok=%v msg=%+v", ok, msg)
	}
	if msg.ChaseSpeed == nil || *msg.ChaseSpeed != 360 || msg.CatchRadius == nil || *msg.CatchRadius != 72 {
		t.Fatalf("unexpected speed/radius: %+v", msg)
	}

	// Missing enabled or out-of-range speed/radius rejected fail-closed.
	for _, raw := range []string{
		`{"type":"pet-set-chase-mode","sessionId":"toy_kite"}`,
		`{"type":"pet-set-chase-mode","enabled":true,"speed":9999}`,
		`{"type":"pet-set-chase-mode","enabled":true,"catchRadius":5}`,
		`{"type":"pet-set-chase-mode","enabled":true,"cursorImage":"` + strings.Repeat("a", 300) + `"}`,
	} {
		if _, ok := parsePetBridgeMessage(ModePlayer, expected, expected, raw); ok {
			t.Fatalf("expected malformed chase mode rejected: %s", raw)
		}
	}

	// resolveSafeToyCursorImagePath confines image reads strictly inside <baseDir>/pet-assets/.
	baseDir := t.TempDir()
	kiteDir := filepath.Join(baseDir, "pet-assets", "items", "toy_kite")
	if err := os.MkdirAll(kiteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	validFile := filepath.Join(kiteDir, "001.png")
	if err := os.WriteFile(validFile, []byte("fake-png-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(baseDir, "secret.png")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	badExtFile := filepath.Join(kiteDir, "evil.exe")
	if err := os.WriteFile(badExtFile, []byte("mz"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, ok := resolveSafeToyCursorImagePath(baseDir, "items/toy_kite/001.png")
	if !ok || !strings.HasSuffix(strings.ToLower(got), strings.ToLower(filepath.Join("pet-assets", "items", "toy_kite", "001.png"))) {
		t.Fatalf("expected valid pet-assets png resolved, got ok=%v path=%q", ok, got)
	}
	for _, badRel := range []string{
		"",
		"../secret.png",
		"items/toy_kite/../../secret.png",
		"items/toy_kite/evil.exe",
		"C:/Windows/win.ini",
		"items/toy_kite/nonexistent.png",
	} {
		if p, ok := resolveSafeToyCursorImagePath(baseDir, badRel); ok {
			t.Fatalf("expected unsafe path %q rejected, got %q", badRel, p)
		}
	}
}

func TestParsePetMoveModeBridgeMessage(t *testing.T) {
	const expected = "http://127.0.0.1:51234/"

	// Valid horizontal enable payload passes parsing.
	msg, ok := parsePetBridgeMessage(ModePlayer, expected, expected, `{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_1","mode":"horizontal","direction":"left","speed":140,"durationMs":4200,"minDistance":120,"maxDistance":420}`)
	if !ok || msg.Type != "pet-set-move-mode" || msg.ChaseEnabled == nil || !*msg.ChaseEnabled || msg.MoveID != "mv_1" || msg.MoveMode != MoveModeHorizontal || msg.ExpandDirection != MoveDirectionLeft {
		t.Fatalf("expected valid horizontal move message parsed, got ok=%v msg=%+v", ok, msg)
	}
	if msg.ChaseSpeed == nil || *msg.ChaseSpeed != 140 || msg.MoveDurationMS == nil || *msg.MoveDurationMS != 4200 {
		t.Fatalf("unexpected speed/duration: %+v", msg)
	}
	if msg.MinDistance == nil || *msg.MinDistance != 120 || msg.MaxDistance == nil || *msg.MaxDistance != 420 {
		t.Fatalf("unexpected min/max distance: %+v", msg)
	}

	// Valid disable payload (with and without moveId) passes parsing.
	for _, raw := range []string{
		`{"type":"pet-set-move-mode","enabled":false}`,
		`{"type":"pet-set-move-mode","enabled":false,"moveId":"mv_1"}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_2","mode":"plane_2d"}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_3","mode":"plane_2d","direction":"random"}`,
	} {
		if _, ok := parsePetBridgeMessage(ModePlayer, expected, expected, raw); !ok {
			t.Fatalf("expected valid move message accepted: %s", raw)
		}
	}

	// Malformed / out-of-range payloads must be rejected fail-closed.
	for _, raw := range []string{
		`{"type":"pet-set-move-mode","moveId":"mv_1"}`,
		`{"type":"pet-set-move-mode","enabled":true,"mode":"horizontal"}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"","mode":"horizontal"}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"   ","mode":"horizontal"}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"` + strings.Repeat("m", 97) + `"}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_bad","mode":"teleport"}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_bad","mode":"horizontal","direction":"up"}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_bad","mode":"plane_2d","direction":"left"}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_bad","speed":10}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_bad","speed":999}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_bad","durationMs":500}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_bad","durationMs":60000}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_bad","minDistance":20}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_bad","maxDistance":3000}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_bad","minDistance":500,"maxDistance":200}`,
	} {
		if _, ok := parsePetBridgeMessage(ModePlayer, expected, expected, raw); ok {
			t.Fatalf("expected malformed move message rejected: %s", raw)
		}
	}
}
