package minigame

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

func setupTestManager(t *testing.T) (*Manager, string) {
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
	return NewManager(gamesDir, st), gamesDir
}

func makePNGBytes(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func buildCustomZip(t *testing.T, files map[string][]byte, symlinks map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip file %s: %v", name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("write zip file %s: %v", name, err)
		}
	}
	for name, target := range symlinks {
		hdr := &zip.FileHeader{Name: name}
		hdr.SetMode(os.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("create symlink entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(target)); err != nil {
			t.Fatalf("write symlink target %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestBuildTemplateZipAndImportRoundTrip(t *testing.T) {
	mgr, _ := setupTestManager(t)
	ctx := context.Background()

	tplZip, err := BuildTemplateZip()
	if err != nil {
		t.Fatalf("BuildTemplateZip failed: %v", err)
	}

	imported, err := mgr.ImportZip(ctx, bytes.NewReader(tplZip), int64(len(tplZip)), "", "muxiaokui", false)
	if err != nil {
		t.Fatalf("ImportZip(template) failed: %v", err)
	}
	if imported.Game.ID != "local-my-minigame" {
		t.Fatalf("expected id local-my-minigame, got %q", imported.Game.ID)
	}
	if imported.Game.Builtin {
		t.Fatalf("imported game must not be marked builtin")
	}
	if !imported.Game.Enabled {
		t.Fatalf("imported game should default to enabled")
	}
	if imported.Game.Frame.Orientation != "portrait" || imported.Game.Frame.BaseWidth != 360 || imported.Game.Frame.BaseHeight != 560 {
		t.Fatalf("expected template frame 360x560 portrait, got %+v", imported.Game.Frame)
	}
	if len(imported.Game.Events) != 6 {
		t.Fatalf("expected 6 template custom events, got %d", len(imported.Game.Events))
	}
	if len(imported.Diagnostics) != 0 {
		t.Fatalf("expected zero diagnostics for clean custom-event template, got %+v", imported.Diagnostics)
	}
	if len(imported.Game.Overrides.Assets) != 1 || len(imported.Game.Overrides.Texts) != 2 {
		t.Fatalf("expected 1 L2 asset and 2 L2 texts, got assets=%d texts=%d", len(imported.Game.Overrides.Assets), len(imported.Game.Overrides.Texts))
	}

	// Importing same ID again with overwrite=false must return ErrGameAlreadyExists.
	if _, dupErr := mgr.ImportZip(ctx, bytes.NewReader(tplZip), int64(len(tplZip)), "", "muxiaokui", false); !errors.Is(dupErr, ErrGameAlreadyExists) {
		t.Fatalf("expected ErrGameAlreadyExists on duplicate import, got %v", dupErr)
	}

	// Importing with custom override ID succeeds using the exact valid ID without forcing a local- prefix.
	second, err := mgr.ImportZip(ctx, bytes.NewReader(tplZip), int64(len(tplZip)), "second-game", "muxiaokui", false)
	if err != nil {
		t.Fatalf("ImportZip with overrideID failed: %v", err)
	}
	if second.Game.ID != "second-game" {
		t.Fatalf("expected second-game, got %q", second.Game.ID)
	}

	// Static file resolution succeeds for index.html and rejects traversal.
	resolved, err := mgr.ResolveStaticFile("local-my-minigame", "index.html")
	if err != nil {
		t.Fatalf("ResolveStaticFile(index.html) failed: %v", err)
	}
	if !strings.HasPrefix(resolved.MimeType, "text/html") {
		t.Fatalf("expected text/html mime, got %q", resolved.MimeType)
	}
	if _, travErr := mgr.ResolveStaticFile("local-my-minigame", "../secret.txt"); !errors.Is(travErr, ErrInvalidFilePath) {
		t.Fatalf("expected ErrInvalidFilePath for traversal, got %v", travErr)
	}
}

func TestImportZipSecurityRejections(t *testing.T) {
	mgr, _ := setupTestManager(t)
	ctx := context.Background()

	validManifest := []byte(`{
		"protocolVersion": 1,
		"id": "demo-game",
		"name": "测试游戏",
		"version": "1.0.0",
		"entry": "index.html",
		"frame": { "orientation": "portrait", "baseWidth": 360, "baseHeight": 560 },
		"controls": [],
		"events": [{ "id": "game.start", "label": "开局", "priority": 1 }]
	}`)

	t.Run("zip-slip path traversal rejected", func(t *testing.T) {
		z := buildCustomZip(t, map[string][]byte{
			"game.json":      validManifest,
			"index.html":     []byte("<html></html>"),
			"../escaped.txt": []byte("evil"),
		}, nil)
		_, err := mgr.ImportZip(ctx, bytes.NewReader(z), int64(len(z)), "", "muxiaokui", false)
		if !errors.Is(err, ErrInvalidArchive) {
			t.Fatalf("expected ErrInvalidArchive for zip-slip, got %v", err)
		}
	})

	t.Run("symlink entry rejected", func(t *testing.T) {
		z := buildCustomZip(t, map[string][]byte{
			"game.json":  validManifest,
			"index.html": []byte("<html></html>"),
		}, map[string]string{
			"link.png": "/etc/passwd",
		})
		_, err := mgr.ImportZip(ctx, bytes.NewReader(z), int64(len(z)), "", "muxiaokui", false)
		if !errors.Is(err, ErrInvalidArchive) {
			t.Fatalf("expected ErrInvalidArchive for symlink, got %v", err)
		}
	})

	t.Run("disallowed executable extension rejected", func(t *testing.T) {
		z := buildCustomZip(t, map[string][]byte{
			"game.json":   validManifest,
			"index.html":  []byte("<html></html>"),
			"payload.exe": []byte("MZ"),
		}, nil)
		_, err := mgr.ImportZip(ctx, bytes.NewReader(z), int64(len(z)), "", "muxiaokui", false)
		if !errors.Is(err, ErrInvalidArchive) {
			t.Fatalf("expected ErrInvalidArchive for .exe, got %v", err)
		}
		if len(ExtractDiagnostics(err)) == 0 {
			t.Fatalf("expected structured diagnostics alongside ErrInvalidArchive for .exe")
		}
	})

	t.Run("missing entry file returns structured diagnostics", func(t *testing.T) {
		z := buildCustomZip(t, map[string][]byte{
			"game.json": validManifest,
		}, nil)
		_, err := mgr.ImportZip(ctx, bytes.NewReader(z), int64(len(z)), "", "muxiaokui", false)
		if !errors.Is(err, ErrInvalidManifest) {
			t.Fatalf("expected ErrInvalidManifest, got %v", err)
		}
		diags := ExtractDiagnostics(err)
		if len(diags) == 0 {
			t.Fatalf("expected structured diagnostics for missing entry")
		}
	})

	t.Run("single wrapper folder unwrapped cleanly", func(t *testing.T) {
		z := buildCustomZip(t, map[string][]byte{
			"wrapped/game.json":  validManifest,
			"wrapped/index.html": []byte("<html>ok</html>"),
		}, nil)
		res, err := mgr.ImportZip(ctx, bytes.NewReader(z), int64(len(z)), "wrapped-ok", "muxiaokui", false)
		if err != nil {
			t.Fatalf("expected wrapper unwrap to succeed, got %v", err)
		}
		if res.Game.ID != "wrapped-ok" {
			t.Fatalf("unexpected game id: %q", res.Game.ID)
		}
	})

	t.Run("invalid explicit overrideID rejected fail-closed", func(t *testing.T) {
		z := buildCustomZip(t, map[string][]byte{
			"game.json":  validManifest,
			"index.html": []byte("<html>ok</html>"),
		}, nil)
		// Seed a real "game" entry to verify invalid overrideIDs never silently slugify to "game" and overwrite it.
		if _, err := mgr.ImportZip(ctx, bytes.NewReader(z), int64(len(z)), "game", "muxiaokui", false); err != nil {
			t.Fatalf("seed game: %v", err)
		}
		for _, badID := range []string{"con", "../foo", "BAD!ID", "-dash", "GameUpper", "!!!"} {
			if _, err := mgr.ImportZip(ctx, bytes.NewReader(z), int64(len(z)), badID, "muxiaokui", true); !errors.Is(err, ErrInvalidGameID) {
				t.Fatalf("overrideID=%q expected ErrInvalidGameID, got %v", badID, err)
			}
		}
	})
}

func TestPerCharacterBindingsOverridesAndRecords(t *testing.T) {
	mgr, gamesDir := setupTestManager(t)
	ctx := context.Background()

	// Seed a built-in read-only game directory (no local- prefix).
	builtinDir := filepath.Join(gamesDir, "protocol_demo")
	if err := os.MkdirAll(filepath.Join(builtinDir, "assets"), 0o755); err != nil {
		t.Fatalf("mkdir builtin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(builtinDir, "assets", "mascot.png"), makePNGBytes(t, 64, 64, color.NRGBA{R: 255, G: 200, B: 80, A: 255}), 0o644); err != nil {
		t.Fatalf("write mascot: %v", err)
	}
	if err := os.WriteFile(filepath.Join(builtinDir, "index.html"), []byte("<!doctype html><html><body>demo</body></html>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	manifestRaw := []byte(`{
		"protocolVersion": 1,
		"id": "protocol_demo",
		"name": "协议联调面板",
		"version": "1.0.0",
		"entry": "index.html",
		"cover": "assets/mascot.png",
		"controls": ["点击按钮"],
		"frame": { "orientation": "portrait", "baseWidth": 360, "baseHeight": 560 },
		"events": [
			{ "id": "game.start", "label": "开局", "priority": 1 },
			{ "id": "game.danger", "label": "残血危机", "priority": 0 }
		],
		"assets": [
			{ "key": "mascot", "label": "主角图", "default": "assets/mascot.png", "recommendedSize": "64x64" }
		],
		"texts": [
			{ "key": "title", "label": "标题", "default": "默认标题", "maxRunes": 20 }
		]
	}`)
	if err := os.WriteFile(filepath.Join(builtinDir, ManifestFileName), manifestRaw, 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	// Any valid game ID (including non-local-* IDs like protocol_demo) is editable and exportable uniformly.
	if _, err := mgr.ExportGameZip(ctx, "protocol_demo"); err != nil {
		t.Fatalf("expected ExportGameZip(protocol_demo) to succeed uniformly, got %v", err)
	}

	// Per-character bindings isolation + explicit 0ms globalThrottle & cooldownMs=0 preservation.
	zeroThrottle := 0
	zeroCooldown := 0
	minScore := 500
	savedA, err := mgr.SaveBindings(ctx, "protocol_demo", "muxiaokui", protocol.UpdateMinigameBindingsRequest{
		GlobalThrottleMS: &zeroThrottle,
		Bindings: []protocol.MinigameEventBinding{
			{
				EventKey:   "game.danger",
				Enabled:    true,
				Mode:       "custom",
				CooldownMS: &zeroCooldown,
				MinScore:   &minScore,
				Custom: &protocol.MinigameCustomReaction{
					VoiceSlot:     "danger_slot",
					PerformanceID: "perf_shock",
					BubbleText:    "快躲开呀！",
					DurationMS:    2500,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveBindings(muxiaokui) failed: %v", err)
	}
	if savedA.GlobalThrottleMS != 0 {
		t.Fatalf("expected explicit 0ms globalThrottleMs to be preserved, got %d", savedA.GlobalThrottleMS)
	}
	reloadedA, err := mgr.GetBindings(ctx, "protocol_demo", "muxiaokui")
	if err != nil || len(reloadedA.Bindings) != 1 || reloadedA.Bindings[0].CooldownMS == nil || *reloadedA.Bindings[0].CooldownMS != 0 {
		t.Fatalf("expected explicit cooldownMs=0 to round-trip as non-nil 0, got %+v err=%v", reloadedA.Bindings, err)
	}

	gotB, err := mgr.GetBindings(ctx, "protocol_demo", "local-alt-char")
	if err != nil {
		t.Fatalf("GetBindings(local-alt-char) failed: %v", err)
	}
	if len(gotB.Bindings) != 0 || gotB.GlobalThrottleMS != DefaultGlobalThrottleMS {
		t.Fatalf("expected isolated empty bindings for alt character, got %+v", gotB)
	}

	// Reject undeclared event in SaveBindings.
	if _, badEvErr := mgr.SaveBindings(ctx, "protocol_demo", "muxiaokui", protocol.UpdateMinigameBindingsRequest{
		Bindings: []protocol.MinigameEventBinding{{EventKey: "game.unknown", Enabled: true, Mode: "rule", RuleID: "r1"}},
	}); !errors.Is(badEvErr, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for undeclared event, got %v", badEvErr)
	}

	// Custom reaction收口：performanceId round-trips, invalid IDs rejected, legacy visual fields rejected.
	reloadedCustom := reloadedA.Bindings[0].Custom
	if reloadedCustom == nil || reloadedCustom.PerformanceID != "perf_shock" || reloadedCustom.VoiceSlot != "danger_slot" || reloadedCustom.DurationMS != 2500 {
		t.Fatalf("expected sanitized custom reaction with performanceId to round-trip, got %+v", reloadedCustom)
	}
	for _, badID := range []string{"Bad Upper", "-lead", "_under", "con", strings.Repeat("a", 65), "标题"} {
		if _, badErr := mgr.SaveBindings(ctx, "protocol_demo", "muxiaokui", protocol.UpdateMinigameBindingsRequest{
			Bindings: []protocol.MinigameEventBinding{{
				EventKey: "game.danger", Enabled: true, Mode: "custom",
				Custom: &protocol.MinigameCustomReaction{PerformanceID: badID, DurationMS: 2000},
			}},
		}); !errors.Is(badErr, ErrInvalidParam) {
			t.Fatalf("expected ErrInvalidParam for invalid performanceId %q, got %v", badID, badErr)
		}
	}
	// Whitespace-only performanceId is treated as omitted (bubble-only reaction still allowed).
	if _, okErr := mgr.SaveBindings(ctx, "protocol_demo", "muxiaokui", protocol.UpdateMinigameBindingsRequest{
		Bindings: []protocol.MinigameEventBinding{{
			EventKey: "game.danger", Enabled: true, Mode: "custom",
			Custom: &protocol.MinigameCustomReaction{PerformanceID: "   ", BubbleText: "仅气泡", DurationMS: 2000},
		}},
	}); okErr != nil {
		t.Fatalf("expected whitespace performanceId treated as empty, got %v", okErr)
	}
	// Legacy spread visual fields are rejected fail-closed at JSON parse.
	legacyRaw := []byte(`{"local-fishing":{"globalThrottleMs":4000,"bindings":[{"eventKey":"a","enabled":true,"mode":"custom","custom":{"expression":"happy"}}]}}`)
	if legacyErr := ValidateCharacterBindingsJSON(legacyRaw); !errors.Is(legacyErr, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for legacy expression field, got %v", legacyErr)
	}
	legacyStageRaw := []byte(`{"local-fishing":{"globalThrottleMs":4000,"bindings":[{"eventKey":"a","enabled":true,"mode":"custom","custom":{"stageEffect":"shake"}}]}}`)
	if legacyErr := ValidateCharacterBindingsJSON(legacyStageRaw); !errors.Is(legacyErr, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for legacy stageEffect field, got %v", legacyErr)
	}

	// L2 asset override magic check: reject fake PNG bytes, accept valid PNG, then reset.
	if _, badImgErr := mgr.SetAssetOverride(ctx, "protocol_demo", "mascot", "muxiaokui", []byte("<svg onload=alert(1)></svg>")); !errors.Is(badImgErr, ErrInvalidOverride) {
		t.Fatalf("expected ErrInvalidOverride for svg upload, got %v", badImgErr)
	}
	validImg := makePNGBytes(t, 128, 128, color.NRGBA{R: 40, G: 180, B: 220, A: 255})
	ovView, err := mgr.SetAssetOverride(ctx, "protocol_demo", "mascot", "muxiaokui", validImg)
	if err != nil {
		t.Fatalf("SetAssetOverride failed: %v", err)
	}
	if !ovView.Overrides.Assets[0].Overridden || ovView.Overrides.Assets[0].Width != 128 {
		t.Fatalf("expected overridden 128x128 asset, got %+v", ovView.Overrides.Assets[0])
	}
	resolvedOv, err := mgr.ResolveOverrideAsset("protocol_demo", "mascot")
	if err != nil || !strings.Contains(filepath.ToSlash(resolvedOv.Path), "/.overrides/") {
		t.Fatalf("expected override path resolution, got %+v err=%v", resolvedOv, err)
	}
	resetView, err := mgr.DeleteAssetOverride(ctx, "protocol_demo", "mascot", "muxiaokui")
	if err != nil || resetView.Overrides.Assets[0].Overridden {
		t.Fatalf("expected asset override reset, got %+v err=%v", resetView.Overrides.Assets[0], err)
	}

	// L2 text override + maxRunes enforcement + reset.
	if _, tooLongErr := mgr.SetTextOverrides(ctx, "protocol_demo", "muxiaokui", map[string]string{
		"title": strings.Repeat("字", 25),
	}); !errors.Is(tooLongErr, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for over-limit text, got %v", tooLongErr)
	}
	txtView, err := mgr.SetTextOverrides(ctx, "protocol_demo", "muxiaokui", map[string]string{
		"title": "自定义测试标题",
	})
	if err != nil || !txtView.Overrides.Texts[0].Overridden || txtView.Overrides.Texts[0].Value != "自定义测试标题" {
		t.Fatalf("expected overridden text, got %+v err=%v", txtView.Overrides.Texts[0], err)
	}
	txtReset, err := mgr.ResetTextOverrides(ctx, "protocol_demo", "muxiaokui")
	if err != nil || txtReset.Overrides.Texts[0].Overridden || txtReset.Overrides.Texts[0].Value != "默认标题" {
		t.Fatalf("expected reset text, got %+v err=%v", txtReset.Overrides.Texts[0], err)
	}

	// Toggle enabled hides game from public list (includeDisabled=false) while visible in studio list.
	disable := false
	if _, err := mgr.UpdateGame(ctx, "protocol_demo", "muxiaokui", protocol.UpdateMinigameRequest{Enabled: &disable}); err != nil {
		t.Fatalf("disable game failed: %v", err)
	}
	pubList, err := mgr.ListGames(ctx, "muxiaokui", false)
	if err != nil || len(pubList.Items) != 0 {
		t.Fatalf("expected 0 enabled games in public list, got %d err=%v", len(pubList.Items), err)
	}
	studioList, err := mgr.ListGames(ctx, "muxiaokui", true)
	if err != nil || len(studioList.Items) != 1 || studioList.Items[0].Enabled {
		t.Fatalf("expected 1 disabled game in studio list, got %+v err=%v", studioList.Items, err)
	}

	// Score reporting & high-score record tracking + reset.
	r1, err := mgr.ReportScore(ctx, "protocol_demo", protocol.ReportMinigameScoreRequest{Score: 420})
	if err != nil || !r1.IsNewRecord || r1.Record.BestScore != 420 || r1.Record.PlayCount != 1 {
		t.Fatalf("unexpected first score report: %+v err=%v", r1, err)
	}
	r2, err := mgr.ReportScore(ctx, "protocol_demo", protocol.ReportMinigameScoreRequest{Score: 200})
	if err != nil || r2.IsNewRecord || r2.Record.BestScore != 420 || r2.Record.LastScore != 200 || r2.Record.PlayCount != 2 {
		t.Fatalf("unexpected second score report: %+v err=%v", r2, err)
	}
	if _, err := mgr.ResetScore(ctx, "protocol_demo"); err != nil {
		t.Fatalf("ResetScore failed: %v", err)
	}
	afterReset, err := mgr.GetGame(ctx, "protocol_demo", "muxiaokui")
	if err != nil || afterReset.Record.BestScore != 0 || afterReset.Record.PlayCount != 0 {
		t.Fatalf("expected zeroed record after reset, got %+v err=%v", afterReset.Record, err)
	}
}

func TestWebPDimensionsAndSVGRejectionAndFailClosedStore(t *testing.T) {
	// 1. VP8X 512x512 (width-1 = 0x01FF) must compute 512x512 (not 256x256 from +/| precedence bug).
	vp8x512 := make([]byte, 42)
	copy(vp8x512[0:4], "RIFF")
	copy(vp8x512[8:12], "WEBP")
	copy(vp8x512[12:16], "VP8X")
	vp8x512[16] = 10 // chunkSize = 10
	// width-1 = 511 = 0x01FF -> [0xFF, 0x01, 0x00]
	vp8x512[24], vp8x512[25], vp8x512[26] = 0xFF, 0x01, 0x00
	// height-1 = 511 = 0x01FF -> [0xFF, 0x01, 0x00]
	vp8x512[27], vp8x512[28], vp8x512[29] = 0xFF, 0x01, 0x00
	// Valid VP8L image subchunk of length 4
	copy(vp8x512[30:34], "VP8L")
	vp8x512[34] = 4
	w, h, ok := parseWebPDimensions(vp8x512)
	if !ok || w != 512 || h != 512 {
		t.Fatalf("expected VP8X 512x512, got %dx%d ok=%v", w, h, ok)
	}

	// Large (>64KB) VP8X WebP on disk must still report exact 512x512 via probeImageFileMeta (not 0x0 from 64KB header truncation).
	largeVP8X := make([]byte, 80*1024)
	copy(largeVP8X[0:34], vp8x512[0:34])
	largePayloadLen := uint32(len(largeVP8X) - 38)
	largeVP8X[34] = byte(largePayloadLen)
	largeVP8X[35] = byte(largePayloadLen >> 8)
	largeVP8X[36] = byte(largePayloadLen >> 16)
	largeVP8X[37] = byte(largePayloadLen >> 24)
	largeWebPPath := filepath.Join(t.TempDir(), "large_vp8x.webp")
	if err := os.WriteFile(largeWebPPath, largeVP8X, 0o644); err != nil {
		t.Fatalf("write large vp8x: %v", err)
	}
	if mime, pw, ph, sz := probeImageFileMeta(largeWebPPath); mime != "image/webp" || pw != 512 || ph != 512 || sz != int64(len(largeVP8X)) {
		t.Fatalf("expected large VP8X probe 512x512 image/webp, got %dx%d %q size=%d", pw, ph, mime, sz)
	}

	// Fake 30-byte VP8X with no image subchunk must be rejected.
	if _, _, ok := parseWebPDimensions(vp8x512[:30]); ok {
		t.Fatalf("expected VP8X without image subchunk to be rejected")
	}

	// Minimal 25-byte VP8L must be accepted.
	vp8l := make([]byte, 25)
	copy(vp8l[0:4], "RIFF")
	copy(vp8l[8:12], "WEBP")
	copy(vp8l[12:16], "VP8L")
	vp8l[20] = 0x2f
	// width=64 (63), height=32 (31) -> bits = 63 | (31 << 14)
	bits := uint32(63) | (uint32(31) << 14)
	vp8l[21] = byte(bits)
	vp8l[22] = byte(bits >> 8)
	vp8l[23] = byte(bits >> 16)
	vp8l[24] = byte(bits >> 24)
	if w, h, ok := parseWebPDimensions(vp8l); !ok || w != 64 || h != 32 {
		t.Fatalf("expected minimal 25-byte VP8L 64x32, got %dx%d ok=%v", w, h, ok)
	}

	// 2. SVG files must be rejected during ImportZip (defense-in-depth against stored XSS).
	mgr, _ := setupTestManager(t)
	ctx := context.Background()
	svgManifest := []byte(`{
		"protocolVersion": 1,
		"id": "svg-evil",
		"name": "Evil",
		"version": "1.0.0",
		"entry": "index.html",
		"cover": "cover.svg",
		"frame": { "orientation": "portrait", "baseWidth": 360, "baseHeight": 560 },
		"controls": [],
		"events": [{ "id": "game.start", "label": "开局", "priority": 1 }]
	}`)
	svgZip := buildCustomZip(t, map[string][]byte{
		"game.json":  svgManifest,
		"index.html": []byte("<html></html>"),
		"cover.svg":  []byte("<svg onload=alert(1)></svg>"),
	}, nil)
	if _, err := mgr.ImportZip(ctx, bytes.NewReader(svgZip), int64(len(svgZip)), "", "muxiaokui", false); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("expected ErrInvalidArchive for .svg file in zip, got %v", err)
	}

	// 3. Corrupt persisted setting must fail-closed on write instead of wiping other games.
	badStore := &corruptSettingStore{data: map[string]string{settingRecordsKey: "{broken-json"}}
	tplZip, err := BuildTemplateZip()
	if err != nil {
		t.Fatalf("BuildTemplateZip: %v", err)
	}
	failDir := t.TempDir()
	failMgr := NewManager(failDir, badStore)
	// Seed game via clean store first, then point manager at corrupt store.
	seedMgr := NewManager(failDir, nil)
	if _, err := seedMgr.ImportZip(ctx, bytes.NewReader(tplZip), int64(len(tplZip)), "", "muxiaokui", false); err != nil {
		t.Fatalf("seed import: %v", err)
	}
	if _, err := failMgr.ReportScore(ctx, "local-my-minigame", protocol.ReportMinigameScoreRequest{Score: 100}); err == nil {
		t.Fatalf("expected fail-closed error when existing records JSON is corrupted")
	}
	if badStore.writes != 0 {
		t.Fatalf("corrupt store must NOT be overwritten on read/decode failure (writes=%d)", badStore.writes)
	}

	// JSON literal "null" in persisted map must also fail-closed instead of returning a nil map / panicking on write.
	nullStore := &corruptSettingStore{data: map[string]string{settingRecordsKey: "null"}}
	nullMgr := NewManager(failDir, nullStore)
	if _, err := nullMgr.ReportScore(ctx, "local-my-minigame", protocol.ReportMinigameScoreRequest{Score: 100}); err == nil {
		t.Fatalf("expected fail-closed error when existing records JSON is literal null")
	}
	if nullStore.writes != 0 {
		t.Fatalf("null store must NOT be overwritten on decode failure (writes=%d)", nullStore.writes)
	}
}

func TestFrameBoundsAndStrictASCIINamingDiagnostics(t *testing.T) {
	mgr, _ := setupTestManager(t)
	ctx := context.Background()

	makeManifest := func(id, orient string, w, h int) []byte {
		return []byte(`{
			"protocolVersion": 1,
			"id": "` + id + `",
			"name": "画框边界测试",
			"version": "1.0.0",
			"entry": "index.html",
			"frame": { "orientation": "` + orient + `", "baseWidth": ` + strconv.Itoa(w) + `, "baseHeight": ` + strconv.Itoa(h) + ` },
			"controls": [],
			"events": [{ "id": "game.start", "label": "开局", "priority": 1 }]
		}`)
	}

	// Exact inclusive bounds for portrait and landscape must pass.
	for _, okCase := range []struct {
		id     string
		orient string
		w, h   int
	}{
		{"p-min", "portrait", PortraitMinWidth, PortraitMinHeight},
		{"p-max", "portrait", PortraitMaxWidth, PortraitMaxHeight},
		{"l-min", "landscape", LandscapeMinWidth, LandscapeMinHeight},
		{"l-max", "landscape", LandscapeMaxWidth, LandscapeMaxHeight},
	} {
		z := buildCustomZip(t, map[string][]byte{
			"game.json":  makeManifest(okCase.id, okCase.orient, okCase.w, okCase.h),
			"index.html": []byte("<!doctype html><html></html>"),
		}, nil)
		res, err := mgr.ImportZip(ctx, bytes.NewReader(z), int64(len(z)), okCase.id, "muxiaokui", false)
		if err != nil {
			t.Fatalf("case %s (%s %dx%d) should succeed, got %v", okCase.id, okCase.orient, okCase.w, okCase.h, err)
		}
		if res.Game.Frame.BaseWidth != okCase.w || res.Game.Frame.BaseHeight != okCase.h {
			t.Fatalf("case %s frame mismatch: %+v", okCase.id, res.Game.Frame)
		}
	}

	// Out-of-bounds & inverted dimensions must fail with structured manifest diagnostics.
	for _, badCase := range []struct {
		name   string
		orient string
		w, h   int
	}{
		{"portrait width too small", "portrait", PortraitMinWidth - 1, PortraitMinHeight},
		{"portrait width too large", "portrait", PortraitMaxWidth + 1, PortraitMaxHeight},
		{"portrait height too small", "portrait", PortraitMinWidth, PortraitMinHeight - 1},
		{"portrait height too large", "portrait", 360, PortraitMaxHeight + 1},
		{"portrait inverted w>h", "portrait", 420, 360},
		{"landscape width too small", "landscape", LandscapeMinWidth - 1, LandscapeMinHeight},
		{"landscape width too large", "landscape", LandscapeMaxWidth + 1, LandscapeMaxHeight},
		{"landscape height too small", "landscape", LandscapeMinWidth, LandscapeMinHeight - 1},
		{"landscape height too large", "landscape", 600, LandscapeMaxHeight + 1},
		{"landscape inverted h>w", "landscape", 360, 400},
	} {
		z := buildCustomZip(t, map[string][]byte{
			"game.json":  makeManifest("bad-frame", badCase.orient, badCase.w, badCase.h),
			"index.html": []byte("<!doctype html><html></html>"),
		}, nil)
		_, err := mgr.ImportZip(ctx, bytes.NewReader(z), int64(len(z)), "bad-frame", "muxiaokui", false)
		if !errors.Is(err, ErrInvalidManifest) {
			t.Fatalf("%s: expected ErrInvalidManifest, got %v", badCase.name, err)
		}
		if len(ExtractDiagnostics(err)) == 0 {
			t.Fatalf("%s: expected non-empty structured diagnostics", badCase.name)
		}
	}

	// Strict lowercase ASCII filename/path check rejects Chinese, uppercase, spaces, dotfiles with structured diagnostics.
	validManifest := makeManifest("naming-check", "portrait", 360, 560)
	for _, badPath := range []string{
		"assets/主角.png",
		"assets/Cover.png",
		"assets/my sprite.png",
		".hidden.json",
		"assets/.hidden.png",
	} {
		z := buildCustomZip(t, map[string][]byte{
			"game.json":  validManifest,
			"index.html": []byte("<!doctype html><html></html>"),
			badPath:      makePNGBytes(t, 8, 8, color.NRGBA{R: 10, G: 20, B: 30, A: 255}),
		}, nil)
		_, err := mgr.ImportZip(ctx, bytes.NewReader(z), int64(len(z)), "bad-name", "muxiaokui", false)
		if !errors.Is(err, ErrInvalidManifest) {
			t.Fatalf("bad path %q: expected ErrInvalidManifest diagnostic error, got %v", badPath, err)
		}
		diags := ExtractDiagnostics(err)
		if len(diags) == 0 {
			t.Fatalf("bad path %q: expected structured naming diagnostics", badPath)
		}
	}

	// Windows reserved device name is blocked immediately as an unsafe archive path.
	reservedZip := buildCustomZip(t, map[string][]byte{
		"game.json":      validManifest,
		"index.html":     []byte("<!doctype html><html></html>"),
		"assets/con.png": makePNGBytes(t, 8, 8, color.NRGBA{R: 10, G: 20, B: 30, A: 255}),
	}, nil)
	if _, err := mgr.ImportZip(ctx, bytes.NewReader(reservedZip), int64(len(reservedZip)), "bad-reserved", "muxiaokui", false); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("expected ErrInvalidArchive for Windows reserved path assets/con.png, got %v", err)
	}

	// Uppercase disallowed extension (BAD.SVG) must trigger BOTH naming and security extension diagnostics and ErrInvalidArchive.
	badUpperSVGZip := buildCustomZip(t, map[string][]byte{
		"game.json":  validManifest,
		"index.html": []byte("<!doctype html><html></html>"),
		"BAD.SVG":    []byte("<svg onload=alert(1)></svg>"),
	}, nil)
	if _, err := mgr.ImportZip(ctx, bytes.NewReader(badUpperSVGZip), int64(len(badUpperSVGZip)), "bad-upper-svg", "muxiaokui", false); !errors.Is(err, ErrInvalidArchive) || len(ExtractDiagnostics(err)) < 2 {
		t.Fatalf("expected ErrInvalidArchive + >=2 diagnostics for BAD.SVG, got err=%v diags=%v", err, ExtractDiagnostics(err))
	}

	// Single uppercase wrapper directory containing compliant lowercase inner files unwraps cleanly.
	wrappedZip := buildCustomZip(t, map[string][]byte{
		"MyGameBundle/game.json":  validManifest,
		"MyGameBundle/index.html": []byte("<!doctype html><html></html>"),
		"MyGameBundle/readme.txt": []byte("ok"),
	}, nil)
	if _, err := mgr.ImportZip(ctx, bytes.NewReader(wrappedZip), int64(len(wrappedZip)), "wrapped-readme", "muxiaokui", false); err != nil {
		t.Fatalf("expected wrapper unwrap with lowercase readme.txt to succeed, got %v", err)
	}
}

func TestCharacterBindingsExportImportAndDelete(t *testing.T) {
	mgr, _ := setupTestManager(t)
	ctx := context.Background()

	// Seed a valid game so SaveBindings works cleanly.
	tplZip, err := BuildTemplateZip()
	if err != nil {
		t.Fatalf("BuildTemplateZip: %v", err)
	}
	if _, err := mgr.ImportZip(ctx, bytes.NewReader(tplZip), int64(len(tplZip)), "bind-demo", "muxiaokui", false); err != nil {
		t.Fatalf("ImportZip: %v", err)
	}

	// Unbound character exports (nil, false, nil).
	rawEmpty, ok, err := mgr.ExportCharacterBindingsJSON(ctx, "local-kui")
	if err != nil || ok || len(rawEmpty) != 0 {
		t.Fatalf("expected empty export for unbound character, got ok=%v len=%d err=%v", ok, len(rawEmpty), err)
	}

	// Save bindings for local-kui and export.
	zeroCD := 0
	if _, err := mgr.SaveBindings(ctx, "bind-demo", "local-kui", protocol.UpdateMinigameBindingsRequest{
		Bindings: []protocol.MinigameEventBinding{{
			EventKey:   "round_start",
			Enabled:    true,
			Mode:       "custom",
			CooldownMS: &zeroCD,
			Custom:     &protocol.MinigameCustomReaction{BubbleText: "冲呀！", DurationMS: 2200},
		}},
	}); err != nil {
		t.Fatalf("SaveBindings: %v", err)
	}
	exported, ok, err := mgr.ExportCharacterBindingsJSON(ctx, "local-kui")
	if err != nil || !ok || len(exported) == 0 {
		t.Fatalf("expected non-empty exported bindings, got ok=%v err=%v", ok, err)
	}

	// Import into another character scope and verify lossless round-trip.
	if err := mgr.ImportCharacterBindingsJSON(ctx, "local-copy", exported); err != nil {
		t.Fatalf("ImportCharacterBindingsJSON failed: %v", err)
	}
	reloaded, err := mgr.GetBindings(ctx, "bind-demo", "local-copy")
	if err != nil || len(reloaded.Bindings) != 1 || reloaded.Bindings[0].Custom == nil || reloaded.Bindings[0].Custom.BubbleText != "冲呀！" {
		t.Fatalf("expected round-tripped bindings for local-copy, got %+v err=%v", reloaded, err)
	}

	// Malformed JSON / null / invalid gameId / invalid mode / overlong ruleId must fail closed.
	for _, badJSON := range []string{
		"",
		"{bad-json",
		"null",
		`{"BAD_UPPER":{"globalThrottleMs":4000,"bindings":[]}}`,
		`{"bind-demo":{"globalThrottleMs":4000,"bindings":[{"eventId":"game.start","enabled":true,"mode":"invalid"}]}}`,
		`{"bind-demo":{"globalThrottleMs":4000,"bindings":[{"eventId":"game.start","enabled":true,"mode":"rule","ruleId":"` + strings.Repeat("r", 80) + `"}]}}`,
	} {
		if err := ValidateCharacterBindingsJSON([]byte(badJSON)); !errors.Is(err, ErrInvalidParam) {
			t.Fatalf("ValidateCharacterBindingsJSON(%q) expected ErrInvalidParam, got %v", badJSON, err)
		}
		if err := mgr.ImportCharacterBindingsJSON(ctx, "local-copy", []byte(badJSON)); !errors.Is(err, ErrInvalidParam) {
			t.Fatalf("bad bindings JSON %q expected ErrInvalidParam, got %v", badJSON, err)
		}
	}

	// DeleteCharacterBindings clears persisted bindings.
	if err := mgr.DeleteCharacterBindings(ctx, "local-copy"); err != nil {
		t.Fatalf("DeleteCharacterBindings: %v", err)
	}
	if _, hasAfterDelete, err := mgr.ExportCharacterBindingsJSON(ctx, "local-copy"); err != nil || hasAfterDelete {
		t.Fatalf("expected bindings cleared after delete, got has=%v err=%v", hasAfterDelete, err)
	}
}

func TestCoverOverrideAndResetForBuiltinAndLocalGames(t *testing.T) {
	mgr, gamesDir := setupTestManager(t)
	ctx := context.Background()

	// Seed a built-in read-only game with a manifest default cover.
	builtinDir := filepath.Join(gamesDir, "protocol_demo")
	if err := os.MkdirAll(filepath.Join(builtinDir, "assets"), 0o755); err != nil {
		t.Fatalf("mkdir builtin: %v", err)
	}
	if err := os.WriteFile(filepath.Join(builtinDir, "assets", "default_cover.png"), makePNGBytes(t, 64, 64, color.NRGBA{R: 255, G: 210, B: 90, A: 255}), 0o644); err != nil {
		t.Fatalf("write default cover: %v", err)
	}
	if err := os.WriteFile(filepath.Join(builtinDir, "index.html"), []byte("<!doctype html><html><body>ok</body></html>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	manifestRaw := []byte(`{
		"protocolVersion": 1,
		"id": "protocol_demo",
		"name": "内置示例",
		"version": "1.0.0",
		"entry": "index.html",
		"cover": "assets/default_cover.png",
		"controls": [],
		"frame": { "orientation": "portrait", "baseWidth": 360, "baseHeight": 560 },
		"events": [{ "id": "game.start", "label": "开局", "priority": 1 }]
	}`)
	if err := os.WriteFile(filepath.Join(builtinDir, ManifestFileName), manifestRaw, 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	// Reject SVG, fake PNG header, and oversized (>8MB) payloads.
	if _, badErr := mgr.SetCoverOverride(ctx, "protocol_demo", "muxiaokui", []byte("<svg><script>alert(1)</script></svg>")); !errors.Is(badErr, ErrInvalidOverride) {
		t.Fatalf("expected ErrInvalidOverride for SVG cover, got %v", badErr)
	}
	fakePNG := []byte("\x89PNG\r\n\x1a\ncorrupt-payload-not-a-real-png")
	if _, badErr := mgr.SetCoverOverride(ctx, "protocol_demo", "muxiaokui", fakePNG); !errors.Is(badErr, ErrInvalidOverride) {
		t.Fatalf("expected ErrInvalidOverride for fake PNG header, got %v", badErr)
	}
	oversized := make([]byte, MaxOverrideAssetBytes+1)
	if _, bigErr := mgr.SetCoverOverride(ctx, "protocol_demo", "muxiaokui", oversized); !errors.Is(bigErr, ErrOverrideTooLarge) {
		t.Fatalf("expected ErrOverrideTooLarge for >8MB cover, got %v", bigErr)
	}

	// Built-in game supports custom PNG cover override without touching source dir.
	pngCover := makePNGBytes(t, 128, 128, color.NRGBA{R: 20, G: 160, B: 230, A: 255})
	v1, err := mgr.SetCoverOverride(ctx, "protocol_demo", "muxiaokui", pngCover)
	if err != nil {
		t.Fatalf("SetCoverOverride(builtin) failed: %v", err)
	}
	if !v1.CoverOverridden || !strings.HasPrefix(v1.CoverURL, "/minigames/protocol_demo/cover?v=") {
		t.Fatalf("expected overridden cover URL, got overridden=%v url=%q", v1.CoverOverridden, v1.CoverURL)
	}
	res1, err := mgr.ResolveCoverOverride("protocol_demo")
	if err != nil || res1.MimeType != "image/png" || !strings.Contains(filepath.ToSlash(res1.Path), "/.overrides/protocol_demo/cover.png") {
		t.Fatalf("unexpected resolved PNG cover: %+v err=%v", res1, err)
	}

	// Replacing with WebP (VP8L minimal valid 2x2) cleans up previous cover.png and advances overrideVTag.
	webpBytes := buildMinimalVP8LWebP(2, 2)
	v2, err := mgr.SetCoverOverride(ctx, "protocol_demo", "muxiaokui", webpBytes)
	if err != nil {
		t.Fatalf("SetCoverOverride(webp) failed: %v", err)
	}
	if v2.Overrides.VersionTag == v1.Overrides.VersionTag || v2.CoverURL == v1.CoverURL {
		t.Fatalf("expected cover replacement to advance override version tag: v1=%q v2=%q", v1.CoverURL, v2.CoverURL)
	}
	if _, statErr := os.Stat(filepath.Join(gamesDir, overridesDirName, "protocol_demo", "cover.png")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected old cover.png removed after extension change, got statErr=%v", statErr)
	}

	// Reset restores manifest default cover URL and clears CoverOverridden.
	vReset, err := mgr.DeleteCoverOverride(ctx, "protocol_demo", "muxiaokui")
	if err != nil {
		t.Fatalf("DeleteCoverOverride failed: %v", err)
	}
	if vReset.CoverOverridden || !strings.Contains(vReset.CoverURL, "/assets/default_cover.png") {
		t.Fatalf("expected manifest default cover restored, got overridden=%v url=%q", vReset.CoverOverridden, vReset.CoverURL)
	}

	// Imported game without manifest cover returns ErrGameNotFound before upload and after reset.
	noCoverManifest := []byte(`{
		"protocolVersion": 1,
		"id": "no-cover-game",
		"name": "无封面游戏",
		"version": "1.0.0",
		"entry": "index.html",
		"controls": [],
		"frame": { "orientation": "landscape", "baseWidth": 480, "baseHeight": 320 },
		"events": [{ "id": "game.start", "label": "开局", "priority": 1 }]
	}`)
	z := buildCustomZip(t, map[string][]byte{
		"game.json":  noCoverManifest,
		"index.html": []byte("<html></html>"),
	}, nil)
	imp, err := mgr.ImportZip(ctx, bytes.NewReader(z), int64(len(z)), "", "muxiaokui", false)
	if err != nil {
		t.Fatalf("ImportZip(no-cover) failed: %v", err)
	}
	if _, err := mgr.ResolveCoverOverride(imp.Game.ID); !errors.Is(err, ErrGameNotFound) {
		t.Fatalf("expected ErrGameNotFound when no cover exists, got %v", err)
	}
	vLocal, err := mgr.SetCoverOverride(ctx, imp.Game.ID, "muxiaokui", pngCover)
	if err != nil || !vLocal.CoverOverridden || vLocal.CoverURL == "" {
		t.Fatalf("expected local no-cover game cover override to succeed, got %+v err=%v", vLocal, err)
	}
	vLocalReset, err := mgr.DeleteCoverOverride(ctx, imp.Game.ID, "muxiaokui")
	if err != nil || vLocalReset.CoverOverridden || vLocalReset.CoverURL != "" {
		t.Fatalf("expected local no-cover game reset to clear coverUrl, got overridden=%v url=%q err=%v", vLocalReset.CoverOverridden, vLocalReset.CoverURL, err)
	}
}

func TestCustomEventsDefaultsEmptyAndOverwriteUpdate(t *testing.T) {
	mgr, gamesDir := setupTestManager(t)
	ctx := context.Background()
	coverPNG := makePNGBytes(t, 64, 64, color.NRGBA{R: 250, G: 190, B: 80, A: 255})
	customCoverPNG := makePNGBytes(t, 96, 96, color.NRGBA{R: 50, G: 150, B: 240, A: 255})

	// Seed a built-in read-only game to verify explicit overrideID cannot overwrite built-ins.
	builtinDir := filepath.Join(gamesDir, "protocol_demo")
	if err := os.MkdirAll(builtinDir, 0o755); err != nil {
		t.Fatalf("mkdir builtin dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(builtinDir, "game.json"), []byte(`{"protocolVersion":1,"id":"protocol_demo","name":"内置示例","version":"1.0.0","entry":"index.html","controls":[],"frame":{"orientation":"portrait","baseWidth":360,"baseHeight":560},"events":[]}`), 0o644); err != nil {
		t.Fatalf("seed builtin manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(builtinDir, "index.html"), []byte("<html>builtin</html>"), 0o644); err != nil {
		t.Fatalf("seed builtin html: %v", err)
	}

	// 1. Minimal custom event without priority defaults to 1 (P1), explicit priority 0 stays 0, zero warnings.
	// Also test legacy `id` fallback normalization on disk.
	v1Manifest := []byte(`{
		"protocolVersion": 1,
		"id": "local-fishing",
		"name": "悠闲钓鱼",
		"version": "1.0.0",
		"entry": "index.html",
		"cover": "assets/cover.png",
		"controls": ["点击抛竿"],
		"frame": { "orientation": "portrait", "baseWidth": 360, "baseHeight": 560 },
		"events": [
			{ "id": "catch_goldfish", "label": "钓到金鱼" },
			{ "key": "line_snap", "label": "鱼线快断了", "priority": 0 }
		],
		"assets": [
			{ "key": "bobber", "label": "浮漂", "default": "assets/cover.png" }
		],
		"texts": [
			{ "key": "title", "label": "标题", "default": "悠闲钓鱼", "maxRunes": 20 }
		]
	}`)
	v1Zip := buildCustomZip(t, map[string][]byte{
		"game.json":        v1Manifest,
		"index.html":       []byte("<!doctype html><html><body>v1</body></html>"),
		"assets/cover.png": coverPNG,
	}, nil)
	imp1, err := mgr.ImportZip(ctx, bytes.NewReader(v1Zip), int64(len(v1Zip)), "", "muxiaokui", false)
	if err != nil {
		t.Fatalf("ImportZip(v1) failed: %v", err)
	}
	if len(imp1.Diagnostics) != 0 {
		t.Fatalf("expected 0 warnings for minimal custom events, got %+v", imp1.Diagnostics)
	}
	if len(imp1.Game.Events) != 2 || imp1.Game.Events[0].Key != "catch_goldfish" || imp1.Game.Events[0].Priority != 1 {
		t.Fatalf("expected omitted priority to default to 1, got %+v", imp1.Game.Events)
	}
	if imp1.Game.Events[1].Key != "line_snap" || imp1.Game.Events[1].Priority != 0 {
		t.Fatalf("expected explicit priority 0 preserved, got %+v", imp1.Game.Events[1])
	}
	// Verify on-disk normalized game.json persisted canonical `key` + explicit `priority: 1` and survives cache invalidation.
	rawDiskV1, err := os.ReadFile(filepath.Join(gamesDir, "local-fishing", ManifestFileName))
	if err != nil {
		t.Fatalf("read persisted v1 game.json: %v", err)
	}
	if !strings.Contains(string(rawDiskV1), `"key": "catch_goldfish"`) || !strings.Contains(string(rawDiskV1), `"priority": 1`) {
		t.Fatalf("expected normalized canonical game.json on disk, got:\n%s", string(rawDiskV1))
	}
	mgr.catalogCache.Invalidate("local-fishing")
	reloadedV1, err := mgr.GetGame(ctx, "local-fishing", "muxiaokui")
	if err != nil || len(reloadedV1.Events) != 2 || reloadedV1.Events[0].Key != "catch_goldfish" || reloadedV1.Events[0].Priority != 1 {
		t.Fatalf("expected cache-cleared reload to preserve normalized events, got err=%v events=%+v", err, reloadedV1.Events)
	}

	// Set custom cover, L2 overrides, high score, disabled toggle, and bindings across two characters on v1.
	if _, err := mgr.SetCoverOverride(ctx, "local-fishing", "muxiaokui", customCoverPNG); err != nil {
		t.Fatalf("SetCoverOverride: %v", err)
	}
	if _, err := mgr.SetAssetOverride(ctx, "local-fishing", "bobber", "muxiaokui", customCoverPNG); err != nil {
		t.Fatalf("SetAssetOverride: %v", err)
	}
	if _, err := mgr.SetTextOverrides(ctx, "local-fishing", "muxiaokui", map[string]string{"title": "我的钓鱼塘"}); err != nil {
		t.Fatalf("SetTextOverrides: %v", err)
	}
	if _, err := mgr.ReportScore(ctx, "local-fishing", protocol.ReportMinigameScoreRequest{Score: 777}); err != nil {
		t.Fatalf("ReportScore: %v", err)
	}
	disabled := false
	if _, err := mgr.UpdateGame(ctx, "local-fishing", "muxiaokui", protocol.UpdateMinigameRequest{Enabled: &disabled}); err != nil {
		t.Fatalf("UpdateGame(disabled): %v", err)
	}
	if _, err := mgr.SaveBindings(ctx, "local-fishing", "muxiaokui", protocol.UpdateMinigameBindingsRequest{
		Bindings: []protocol.MinigameEventBinding{
			{EventKey: "catch_goldfish", Enabled: true, Mode: "custom", Custom: &protocol.MinigameCustomReaction{BubbleText: "钓到大金鱼啦！", DurationMS: 2200}},
			{EventKey: "line_snap", Enabled: true, Mode: "custom", Custom: &protocol.MinigameCustomReaction{BubbleText: "小心拉线！", DurationMS: 2200}},
		},
	}); err != nil {
		t.Fatalf("SaveBindings(muxiaokui): %v", err)
	}
	if _, err := mgr.SaveBindings(ctx, "local-fishing", "other-char", protocol.UpdateMinigameBindingsRequest{
		Bindings: []protocol.MinigameEventBinding{
			{EventKey: "catch_goldfish", Enabled: true, Mode: "custom", Custom: &protocol.MinigameCustomReaction{BubbleText: "另一角色欢呼！", DurationMS: 2000}},
		},
	}); err != nil {
		t.Fatalf("SaveBindings(other-char): %v", err)
	}

	// Explicit overrideID targeting an existing non-local-* game succeeds cleanly when overwrite=true,
	// and DeleteGame can remove it uniformly.
	if _, owErr := mgr.ImportZip(ctx, bytes.NewReader(v1Zip), int64(len(v1Zip)), "protocol_demo", "muxiaokui", true); owErr != nil {
		t.Fatalf("expected overwrite targeting protocol_demo to succeed uniformly, got %v", owErr)
	}
	if _, delErr := mgr.DeleteGame(ctx, "protocol_demo"); delErr != nil {
		t.Fatalf("expected DeleteGame(protocol_demo) to succeed uniformly, got %v", delErr)
	}

	// 2. Overwrite with v2 (keeps catch_goldfish, removes line_snap, adds golden_chest):
	// must fail with overwrite=false, succeed with overwrite=true while preserving cover/L2/score/enabled/cross-character bindings!
	v2Manifest := []byte(`{
		"protocolVersion": 1,
		"id": "local-fishing",
		"name": "悠闲钓鱼 v2",
		"version": "2.0.0",
		"entry": "index.html",
		"cover": "assets/cover.png",
		"controls": ["点击抛竿"],
		"frame": { "orientation": "portrait", "baseWidth": 360, "baseHeight": 560 },
		"events": [
			{ "key": "catch_goldfish", "label": "钓到金鱼" },
			{ "key": "golden_chest", "label": "捞到宝箱" }
		],
		"assets": [
			{ "key": "bobber", "label": "浮漂", "default": "assets/cover.png" }
		],
		"texts": [
			{ "key": "title", "label": "标题", "default": "悠闲钓鱼", "maxRunes": 20 }
		]
	}`)
	v2Zip := buildCustomZip(t, map[string][]byte{
		"game.json":        v2Manifest,
		"index.html":       []byte("<!doctype html><html><body>v2</body></html>"),
		"assets/cover.png": coverPNG,
	}, nil)
	if _, dupErr := mgr.ImportZip(ctx, bytes.NewReader(v2Zip), int64(len(v2Zip)), "", "muxiaokui", false); !errors.Is(dupErr, ErrGameAlreadyExists) {
		t.Fatalf("expected ErrGameAlreadyExists when overwrite=false, got %v", dupErr)
	}
	imp2, err := mgr.ImportZip(ctx, bytes.NewReader(v2Zip), int64(len(v2Zip)), "", "muxiaokui", true)
	if err != nil {
		t.Fatalf("ImportZip(v2, overwrite=true) failed: %v", err)
	}
	if imp2.Game.Version != "2.0.0" || !imp2.Game.CoverOverridden {
		t.Fatalf("expected v2 with preserved custom cover, got version=%q coverOverridden=%v", imp2.Game.Version, imp2.Game.CoverOverridden)
	}
	if imp2.Game.VersionTag == imp1.Game.VersionTag {
		t.Fatalf("expected versionTag to change after overwrite update, stayed %q", imp2.Game.VersionTag)
	}
	if imp2.Game.Enabled || imp2.Game.Record.BestScore != 777 {
		t.Fatalf("expected disabled flag & high score preserved after overwrite, got enabled=%v best=%d", imp2.Game.Enabled, imp2.Game.Record.BestScore)
	}
	if !imp2.Game.Overrides.Assets[0].Overridden || imp2.Game.Overrides.Texts[0].Value != "我的钓鱼塘" {
		t.Fatalf("expected L2 overrides preserved after overwrite update, got %+v", imp2.Game.Overrides)
	}
	if len(imp2.Game.Bindings.Bindings) != 1 || imp2.Game.Bindings.Bindings[0].EventKey != "catch_goldfish" {
		t.Fatalf("expected matching catch_goldfish binding preserved and removed line_snap filtered out, got %+v", imp2.Game.Bindings.Bindings)
	}
	otherView, err := mgr.GetGame(ctx, "local-fishing", "other-char")
	if err != nil || len(otherView.Bindings.Bindings) != 1 || otherView.Bindings.Bindings[0].Custom == nil || otherView.Bindings.Bindings[0].Custom.BubbleText != "另一角色欢呼！" {
		t.Fatalf("expected other-char bindings preserved across overwrite, got err=%v bindings=%+v", err, otherView.Bindings.Bindings)
	}

	// 3. Invalid zip with overwrite=true must reject before touching existing v2 directory.
	badV3Zip := buildCustomZip(t, map[string][]byte{
		"game.json": []byte(`{"protocolVersion":1,"id":"local-fishing","name":"坏包","version":"3.0.0","entry":"missing.html","frame":{"orientation":"portrait","baseWidth":360,"baseHeight":560},"events":[]}`),
	}, nil)
	if _, badErr := mgr.ImportZip(ctx, bytes.NewReader(badV3Zip), int64(len(badV3Zip)), "", "muxiaokui", true); !errors.Is(badErr, ErrInvalidManifest) {
		t.Fatalf("expected ErrInvalidManifest for invalid overwrite zip, got %v", badErr)
	}
	stillV2, err := mgr.GetGame(ctx, "local-fishing", "muxiaokui")
	if err != nil || stillV2.Version != "2.0.0" {
		t.Fatalf("failed overwrite must keep existing v2 untouched, got version=%q err=%v", stillV2.Version, err)
	}

	// 4. Empty events: [] is allowed with friendly warning (zero errors).
	emptyEventsZip := buildCustomZip(t, map[string][]byte{
		"game.json":        []byte(`{"protocolVersion":1,"id":"local-zen","name":"静心拼图","version":"1.0.0","entry":"index.html","cover":"assets/cover.png","controls":[],"frame":{"orientation":"portrait","baseWidth":360,"baseHeight":560},"events":[]}`),
		"index.html":       []byte("<html></html>"),
		"assets/cover.png": coverPNG,
	}, nil)
	emptyRes, err := mgr.ImportZip(ctx, bytes.NewReader(emptyEventsZip), int64(len(emptyEventsZip)), "", "muxiaokui", false)
	if err != nil {
		t.Fatalf("expected empty events:[] game to import cleanly, got %v", err)
	}
	if len(emptyRes.Game.Events) != 0 || len(emptyRes.Diagnostics) != 1 || emptyRes.Diagnostics[0].Level != "warning" {
		t.Fatalf("expected 0 events and 1 friendly warning, got events=%d diags=%+v", len(emptyRes.Game.Events), emptyRes.Diagnostics)
	}

	// 5. Adversarial manifest & binding checks: top-level null, >64 events capped diagnostics, bad eventKey/priority,
	// conflicting key/id, conflicting eventKey/eventId, unknown binding fields, and null binding element.
	if _, _, nullErr := ParseAndValidateManifest([]byte("null"), func(string) bool { return true }); !errors.Is(nullErr, ErrInvalidManifest) {
		t.Fatalf("expected ErrInvalidManifest for top-level JSON null, got %v", nullErr)
	}
	var manyEvents []map[string]any
	for i := 0; i < 90; i++ {
		manyEvents = append(manyEvents, map[string]any{"key": "", "label": ""})
	}
	oversizedManifest, _ := json.Marshal(map[string]any{
		"protocolVersion": 1,
		"id":              "local-over",
		"name":            "超限事件",
		"version":         "1.0.0",
		"entry":           "index.html",
		"frame":           map[string]any{"orientation": "portrait", "baseWidth": 360, "baseHeight": 560},
		"events":          manyEvents,
	})
	_, overIssues, overErr := ParseAndValidateManifest(oversizedManifest, func(string) bool { return true })
	if !errors.Is(overErr, ErrInvalidManifest) || len(overIssues) > maxEventsCount*2+10 {
		t.Fatalf("expected bounded diagnostics for oversized events array, got err=%v issues=%d", overErr, len(overIssues))
	}
	badKeyAndPrio := []byte(fmt.Sprintf(`{"protocolVersion":1,"id":"local-bad2","name":"非法","version":"1.0.0","entry":"index.html","frame":{"orientation":"portrait","baseWidth":360,"baseHeight":560},"events":[{"key":"Bad_Key!","label":"非法名","priority":3},{"key":"ok_key","label":"负优先级","priority":-1}]}`))
	if _, _, kpErr := ParseAndValidateManifest(badKeyAndPrio, func(string) bool { return true }); !errors.Is(kpErr, ErrInvalidManifest) {
		t.Fatalf("expected ErrInvalidManifest for bad eventKey and out-of-range priority, got %v", kpErr)
	}
	conflictManifest := []byte(`{"protocolVersion":1,"id":"local-bad","name":"冲突","version":"1.0.0","entry":"index.html","frame":{"orientation":"portrait","baseWidth":360,"baseHeight":560},"events":[{"key":"foo","id":"bar","label":"冲突事件"}]}`)
	if _, _, cErr := ParseAndValidateManifest(conflictManifest, func(string) bool { return true }); !errors.Is(cErr, ErrInvalidManifest) {
		t.Fatalf("expected ErrInvalidManifest for conflicting key and id, got %v", cErr)
	}
	if vErr := ValidateCharacterBindingsJSON([]byte(`{"local-fishing":{"globalThrottleMs":4000,"bindings":[{"eventKey":"a","eventId":"b","enabled":true,"mode":"custom"}]}}`)); !errors.Is(vErr, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for conflicting eventKey and eventId, got %v", vErr)
	}
	if vErr := ValidateCharacterBindingsJSON([]byte(`{"local-fishing":{"globalThrottleMs":4000,"bindings":[{"eventKey":"a","enabled":true,"mode":"custom","extraTypoField":1}]}}`)); !errors.Is(vErr, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for unknown field in binding JSON, got %v", vErr)
	}
	if vErr := ValidateCharacterBindingsJSON([]byte(`{"local-fishing":{"globalThrottleMs":4000,"bindings":[null]}}`)); !errors.Is(vErr, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for JSON null binding entry, got %v", vErr)
	}
}

func buildMinimalVP8LWebP(w, h int) []byte {
	// RIFF + size + WEBP + VP8L + chunkSize(5) + 0x2f + 4-byte packed (w-1)|(h-1)<<14
	bits := uint32((w-1)&0x3fff) | (uint32((h-1)&0x3fff) << 14)
	payload := []byte{0x2f, byte(bits), byte(bits >> 8), byte(bits >> 16), byte(bits >> 24)}
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	buf.Write([]byte{byte(12 + 8 + len(payload)), 0, 0, 0})
	buf.WriteString("WEBP")
	buf.WriteString("VP8L")
	buf.Write([]byte{byte(len(payload)), 0, 0, 0})
	buf.Write(payload)
	return buf.Bytes()
}

type corruptSettingStore struct {
	data   map[string]string
	writes int
}

func (s *corruptSettingStore) GetSetting(_ context.Context, key string) (string, bool, error) {
	v, ok := s.data[key]
	return v, ok, nil
}

func (s *corruptSettingStore) SetSetting(_ context.Context, key, value string) error {
	s.writes++
	s.data[key] = value
	return nil
}

func TestDeleteGameCleansPerCharacterBindingsAndWriteFileAtomic(t *testing.T) {
	ctx := context.Background()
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
	mgr := NewManager(gamesDir, st)

	tplZip, err := BuildTemplateZip()
	if err != nil {
		t.Fatalf("BuildTemplateZip: %v", err)
	}
	if _, err := mgr.ImportZip(ctx, bytes.NewReader(tplZip), int64(len(tplZip)), "local-game-a", "muxiaokui", false); err != nil {
		t.Fatalf("import local-game-a: %v", err)
	}
	if _, err := mgr.ImportZip(ctx, bytes.NewReader(tplZip), int64(len(tplZip)), "local-game-b", "muxiaokui", false); err != nil {
		t.Fatalf("import local-game-b: %v", err)
	}

	bindingReq := protocol.UpdateMinigameBindingsRequest{
		Bindings: []protocol.MinigameEventBinding{
			{
				EventKey: "round_start",
				Enabled:  true,
				Mode:     "custom",
				Custom:   &protocol.MinigameCustomReaction{BubbleText: "开局加油"},
			},
		},
	}
	for _, modelID := range []string{"muxiaokui", "local-char-2"} {
		for _, gameID := range []string{"local-game-a", "local-game-b"} {
			if _, err := mgr.SaveBindings(ctx, gameID, modelID, bindingReq); err != nil {
				t.Fatalf("SaveBindings(%s, %s): %v", gameID, modelID, err)
			}
		}
	}
	// Seed enabled/record entries for local-game-a and one corrupt character binding row to ensure resilience.
	f := false
	if _, err := mgr.UpdateGame(ctx, "local-game-a", "muxiaokui", protocol.UpdateMinigameRequest{Enabled: &f}); err != nil {
		t.Fatalf("UpdateGame: %v", err)
	}
	if _, err := mgr.ReportScore(ctx, "local-game-a", protocol.ReportMinigameScoreRequest{Score: 500}); err != nil {
		t.Fatalf("ReportScore: %v", err)
	}
	if err := st.SetSetting(ctx, settingBindingsPrefix+"local-corrupt", "{not-valid-json"); err != nil {
		t.Fatalf("seed corrupt bindings row: %v", err)
	}

	// Delete with an already-canceled caller ctx to prove post-commit SQLite cleanup is decoupled from request cancellation.
	canceledCtx, cancelNow := context.WithCancel(ctx)
	cancelNow()
	if _, err := mgr.DeleteGame(canceledCtx, "local-game-a"); err != nil {
		t.Fatalf("DeleteGame(local-game-a): %v", err)
	}

	// Both healthy characters must have local-game-a removed while keeping local-game-b intact.
	for _, modelID := range []string{"muxiaokui", "local-char-2"} {
		raw, ok, err := st.GetSetting(ctx, settingBindingsPrefix+modelID)
		if err != nil || !ok {
			t.Fatalf("read bindings row for %s: ok=%v err=%v", modelID, ok, err)
		}
		var stored map[string]storedGameBindings
		if err := json.Unmarshal([]byte(raw), &stored); err != nil {
			t.Fatalf("unmarshal cleaned bindings for %s: %v", modelID, err)
		}
		if _, leaked := stored["local-game-a"]; leaked {
			t.Fatalf("character %s still has residual binding for deleted local-game-a: %+v", modelID, stored)
		}
		if b, kept := stored["local-game-b"]; !kept || len(b.Bindings) != 1 {
			t.Fatalf("character %s lost binding for surviving local-game-b: %+v", modelID, stored)
		}
	}

	// Enabled map and score records must exist and drop local-game-a.
	rawEnabled, ok, err := st.GetSetting(ctx, settingEnabledMapKey)
	if err != nil || !ok {
		t.Fatalf("expected enabled map row present after cleanup, ok=%v err=%v", ok, err)
	}
	if strings.Contains(rawEnabled, "local-game-a") {
		t.Fatalf("enabled map still references deleted local-game-a: %s", rawEnabled)
	}
	rawRecords, ok, err := st.GetSetting(ctx, settingRecordsKey)
	if err != nil || !ok {
		t.Fatalf("expected records map row present after cleanup, ok=%v err=%v", ok, err)
	}
	if strings.Contains(rawRecords, "local-game-a") {
		t.Fatalf("records map still references deleted local-game-a: %s", rawRecords)
	}

	// writeFileAtomic overwrites cleanly without leaving .tmp-* files behind.
	targetFile := filepath.Join(t.TempDir(), "state.json")
	if err := writeFileAtomic(targetFile, []byte(`{"v":1}`), 0o644); err != nil {
		t.Fatalf("first writeFileAtomic: %v", err)
	}
	if err := writeFileAtomic(targetFile, []byte(`{"v":2}`), 0o644); err != nil {
		t.Fatalf("second writeFileAtomic: %v", err)
	}
	gotBytes, err := os.ReadFile(targetFile)
	if err != nil || string(gotBytes) != `{"v":2}` {
		t.Fatalf("unexpected writeFileAtomic content: %q err=%v", string(gotBytes), err)
	}
	entries, err := os.ReadDir(filepath.Dir(targetFile))
	if err != nil || len(entries) != 1 || entries[0].Name() != "state.json" {
		t.Fatalf("expected no leftover .tmp files, got %+v err=%v", entries, err)
	}
}

func TestImportZipFileCountLimit(t *testing.T) {
	mgr, _ := setupTestManager(t)
	ctx := context.Background()

	makeFiles := func(id string, totalFiles int) map[string][]byte {
		manifest := fmt.Sprintf(`{
			"protocolVersion": 1,
			"id": %q,
			"name": "文件数上限测试",
			"version": "1.0.0",
			"entry": "index.html",
			"controls": ["方向键"],
			"frame": { "orientation": "portrait", "baseWidth": 360, "baseHeight": 560 },
			"events": []
		}`, id)
		files := map[string][]byte{
			"game.json":  []byte(manifest),
			"index.html": []byte("<!doctype html><html><body>ok</body></html>"),
		}
		for i := 0; i < totalFiles-2; i++ {
			files[fmt.Sprintf("js/part_%04d.js", i)] = []byte("window.__ok = 1;\n")
		}
		return files
	}

	// Exact MaxImportZipFiles (1024) exceeds the legacy 256 limit and must import cleanly.
	exactZip := buildCustomZip(t, makeFiles("local-max-files", MaxImportZipFiles), nil)
	res, err := mgr.ImportZip(ctx, bytes.NewReader(exactZip), int64(len(exactZip)), "", "muxiaokui", false)
	if err != nil {
		t.Fatalf("expected %d-file minigame zip to import cleanly, got: %v", MaxImportZipFiles, err)
	}
	if res.Game.FileCount != MaxImportZipFiles {
		t.Fatalf("expected FileCount=%d, got %d", MaxImportZipFiles, res.Game.FileCount)
	}

	// Exceeding MaxImportZipFiles (1025) must be rejected with ErrArchiveTooLarge.
	overZip := buildCustomZip(t, makeFiles("local-too-many", MaxImportZipFiles+1), nil)
	if _, err := mgr.ImportZip(ctx, bytes.NewReader(overZip), int64(len(overZip)), "", "muxiaokui", false); !errors.Is(err, ErrArchiveTooLarge) {
		t.Fatalf("expected ErrArchiveTooLarge for %d files, got: %v", MaxImportZipFiles+1, err)
	}

	// Exceeding MaxImportRawZipEntries (4097 raw entries, including directories) must also fail fast.
	var rawBuf bytes.Buffer
	zw := zip.NewWriter(&rawBuf)
	for i := 0; i <= MaxImportRawZipEntries; i++ {
		if _, err := zw.Create(fmt.Sprintf("dir_%04d/", i)); err != nil {
			t.Fatalf("create raw dir entry %d: %v", i, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close raw entries zip: %v", err)
	}
	rawBytes := rawBuf.Bytes()
	if _, err := mgr.ImportZip(ctx, bytes.NewReader(rawBytes), int64(len(rawBytes)), "", "muxiaokui", false); !errors.Is(err, ErrArchiveTooLarge) {
		t.Fatalf("expected ErrArchiveTooLarge for %d raw zip entries, got: %v", MaxImportRawZipEntries+1, err)
	}
}
