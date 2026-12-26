package pack

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

type mapSettings map[string]string

func (m mapSettings) GetSetting(_ context.Context, key string) (string, bool, error) {
	v, ok := m[key]
	return v, ok, nil
}

func TestLoaderResolveActiveVoiceAndPathSafety(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	// Normal private pack.
	packDir := filepath.Join(root, "local-test")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("mkdir local-test: %v", err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "ref.wav"), []byte("RIFFtest"), 0o644); err != nil {
		t.Fatalf("write ref.wav: %v", err)
	}
	manifest := `{"id":"local-test","name":"Test","voice":{"refAudio":"ref.wav","refText":"测试参考句"}}`
	if err := os.WriteFile(filepath.Join(packDir, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	loader := NewLoader(root, mapSettings{"active_pack_id": "local-test"})
	ref, err := loader.ResolveActiveVoice(ctx)
	if err != nil {
		t.Fatalf("resolve active voice: %v", err)
	}
	if ref.PackID != "local-test" || ref.RefText != "测试参考句" || filepath.Base(ref.RefAudioPath) != "ref.wav" {
		t.Fatalf("unexpected voice ref: %+v", ref)
	}

	// Empty packs dir has no active pack at all.
	emptyLoader := NewLoader(t.TempDir(), nil)
	if got := emptyLoader.ActivePackID(ctx); got != "" {
		t.Fatalf("expected empty active pack id for empty dir, got %q", got)
	}
	if _, err := emptyLoader.ResolveActiveVoice(ctx); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("expected ErrPackNotFound with no active pack, got %v", err)
	}

	// Path traversal in voice.refAudio must be rejected.
	evilDir := filepath.Join(root, "evil")
	if err := os.MkdirAll(evilDir, 0o755); err != nil {
		t.Fatalf("mkdir evil: %v", err)
	}
	evilManifest := `{"id":"evil","voice":{"refAudio":"../local-test/ref.wav","refText":"x"}}`
	if err := os.WriteFile(filepath.Join(evilDir, "manifest.json"), []byte(evilManifest), 0o644); err != nil {
		t.Fatalf("write evil manifest: %v", err)
	}
	evilLoader := NewLoader(root, mapSettings{"active_pack_id": "evil"})
	if _, err := evilLoader.ResolveActiveVoice(ctx); !errors.Is(err, ErrRefAudioMissing) {
		t.Fatalf("expected ErrRefAudioMissing on path traversal, got %v", err)
	}

	// Traversal in active_pack_id is ignored instead of falling back to any built-in pack.
	badIDLoader := NewLoader(root, mapSettings{"active_pack_id": "../outside"})
	if got := badIDLoader.ActivePackID(ctx); got != "" {
		t.Fatalf("expected empty active pack id for invalid setting, got %q", got)
	}
}

func TestRepositoryShipsNoBuiltinDemoAssets(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")
	for _, rel := range []string{filepath.Join("packs", "demo"), filepath.Join("minigames", "protocol_demo")} {
		if _, err := os.Stat(filepath.Join(repoRoot, rel)); !os.IsNotExist(err) {
			t.Fatalf("repository must not ship built-in demo asset %s (stat err=%v)", rel, err)
		}
	}
}

func TestDeleteActivePackSwitchesToRemainingPack(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	loader := NewLoader(filepath.Join(root, "packs"), st)

	first, err := loader.CreatePack(ctx, protocol.CreatePackRequest{ID: "local-first", Name: "First"})
	if err != nil || !first.Active {
		t.Fatalf("expected first pack auto-activated, got %+v err=%v", first, err)
	}
	second, err := loader.CreatePack(ctx, protocol.CreatePackRequest{ID: "local-second", Name: "Second"})
	if err != nil || second.Active {
		t.Fatalf("expected second pack not to steal active flag, got %+v err=%v", second, err)
	}
	if _, err := loader.SetActivePack(ctx, "local-second"); err != nil {
		t.Fatalf("SetActivePack(local-second): %v", err)
	}
	// An invalid directory name must never be chosen as the replacement active pack ("_invalid" sorts before "local-first").
	invalidDir := filepath.Join(root, "packs", "_invalid")
	if err := os.MkdirAll(invalidDir, 0o755); err != nil {
		t.Fatalf("mkdir invalid dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(invalidDir, "manifest.json"), []byte(`{"id":"_invalid","name":"Invalid","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatalf("write invalid dir manifest: %v", err)
	}
	delRes, err := loader.DeletePack(ctx, "local-second")
	if err != nil || delRes.ActivePackID != "local-first" {
		t.Fatalf("expected delete active pack to switch to local-first, got %+v err=%v", delRes, err)
	}
	if got := loader.ActivePackID(ctx); got != "local-first" {
		t.Fatalf("expected active pack local-first after delete, got %q", got)
	}
	if err := os.RemoveAll(invalidDir); err != nil {
		t.Fatalf("remove invalid dir: %v", err)
	}
	listed, err := loader.ListPacks(ctx)
	if err != nil || listed.ActivePackID != "local-first" || len(listed.Items) != 1 || listed.Items[0].ID != "local-first" || !listed.Items[0].Active {
		t.Fatalf("unexpected ListPacks after delete: %+v err=%v", listed, err)
	}
}

func TestEmptyPacksDirListsEmptyAndActiveEndpointsFailNotFound(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	loader := NewLoader(filepath.Join(root, "packs"), nil)
	listed, err := loader.ListPacks(ctx)
	if err != nil || listed.ActivePackID != "" || len(listed.Items) != 0 {
		t.Fatalf("expected empty pack list with no active pack, got %+v err=%v", listed, err)
	}
	if _, err := loader.GetActivePackView(ctx); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("expected ErrPackNotFound from GetActivePackView with no packs, got %v", err)
	}
	if _, err := loader.GetActiveVoicePack(ctx); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("expected ErrPackNotFound from GetActiveVoicePack with no packs, got %v", err)
	}
}

func repoPortableFFmpeg(t *testing.T) string {
	t.Helper()
	binName := "ffmpeg"
	if runtime.GOOS == "windows" {
		binName = "ffmpeg.exe"
	}
	candidate, err := filepath.Abs(filepath.Join("..", "..", "..", ".runtime", "bin", binName))
	if err != nil {
		t.Fatalf("resolve portable ffmpeg path: %v", err)
	}
	if _, statErr := os.Stat(candidate); statErr != nil {
		t.Skipf("portable ffmpeg not present at %s: %v", candidate, statErr)
	}
	return candidate
}

func writeTestPNG(t *testing.T, dst string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 180, A: 255})
		}
	}
	f, err := os.Create(dst)
	if err != nil {
		t.Fatalf("create png: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
}

func assertNoStagingLeftovers(t *testing.T, packsDir string) {
	t.Helper()
	entries, err := os.ReadDir(packsDir)
	if err != nil {
		t.Fatalf("read packsDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".staging-") {
			t.Fatalf("staging leftover found: %s", e.Name())
		}
	}
}

func TestCreatorPackLifecycleFFmpegNormalizationAndZipRoundTrip(t *testing.T) {
	ffmpegBin := repoPortableFFmpeg(t)
	ctx := context.Background()
	root := t.TempDir()
	packsDir := filepath.Join(root, "packs")

	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	loader := NewLoader(packsDir, st)
	loader.SetFFmpegPath(ffmpegBin)

	// 1. Invalid pack IDs are rejected uniformly, missing valid IDs return ErrPackNotFound, and non-local-* IDs work uniformly.
	for _, badID := range []string{"Demo", "DEMO", "con", "-bad"} {
		if _, err := loader.CreatePack(ctx, protocol.CreatePackRequest{ID: badID, Name: "bad"}); !errors.Is(err, ErrInvalidPackID) {
			t.Fatalf("expected ErrInvalidPackID creating %q, got %v", badID, err)
		}
		if _, err := loader.UpdatePack(ctx, badID, protocol.UpdatePackRequest{Name: "bad"}); !errors.Is(err, ErrInvalidPackID) {
			t.Fatalf("expected ErrInvalidPackID updating %q, got %v", badID, err)
		}
		if _, err := loader.DeletePack(ctx, badID); !errors.Is(err, ErrInvalidPackID) {
			t.Fatalf("expected ErrInvalidPackID deleting %q, got %v", badID, err)
		}
		if _, err := loader.DeleteMedia(ctx, badID, "backdrop"); !errors.Is(err, ErrInvalidPackID) {
			t.Fatalf("expected ErrInvalidPackID deleting media on %q, got %v", badID, err)
		}
	}
	if _, err := loader.UpdatePack(ctx, "demo", protocol.UpdatePackRequest{Name: "missing"}); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("expected ErrPackNotFound updating missing valid pack, got %v", err)
	}
	if _, err := loader.DeletePack(ctx, "demo"); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("expected ErrPackNotFound deleting missing valid pack, got %v", err)
	}
	if _, err := loader.DeleteMedia(ctx, "demo", "backdrop"); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("expected ErrPackNotFound deleting media on missing valid pack, got %v", err)
	}
	publicPack, err := loader.CreatePack(ctx, protocol.CreatePackRequest{ID: "public-pack", Name: "Public"})
	if err != nil || publicPack.ID != "public-pack" || !publicPack.Active {
		t.Fatalf("expected non-local pack create to succeed uniformly, got %+v err=%v", publicPack, err)
	}
	if _, err := loader.DeletePack(ctx, "public-pack"); err != nil {
		t.Fatalf("expected non-local pack delete to succeed uniformly, got %v", err)
	}

	// 2. Create a blank private pack (no cloned demo assets) and update metadata.
	created, err := loader.CreatePack(ctx, protocol.CreatePackRequest{
		ID:          "local-xiaokui-test",
		Name:        "小葵测试包",
		Description: "创作者私有测试角色包",
	})
	if err != nil {
		t.Fatalf("create private pack: %v", err)
	}
	if !created.Active || created.RefAudio.Exists {
		t.Fatalf("expected first blank pack to be auto-activated without reference audio: %+v", created)
	}
	updated, err := loader.UpdatePack(ctx, "local-xiaokui-test", protocol.UpdatePackRequest{
		Name:         "沐小葵 · 夜雨竹林",
		Description:  "已自定义人设与背景",
		SystemPrompt: "你是沐小葵。",
		RefText:      "今晚月色不错，我陪你聊聊。",
	})
	if err != nil || updated.Name != "沐小葵 · 夜雨竹林" || updated.RefText != "今晚月色不错，我陪你聊聊。" {
		t.Fatalf("update pack failed: %v %+v", err, updated)
	}

	// 3. Generate real non-standard audio (44.1kHz stereo mp3 & m4a) and verify ffmpeg normalization to 16kHz mono pcm_s16le.
	srcMediaDir := t.TempDir()
	mp3Path := filepath.Join(srcMediaDir, "sample.mp3")
	if out, err := exec.Command(ffmpegBin, "-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2.0:sample_rate=44100",
		"-ac", "2", "-c:a", "libmp3lame", "-b:a", "128k", mp3Path).CombinedOutput(); err != nil {
		t.Fatalf("generate test mp3: %v (%s)", err, string(out))
	}
	afterAudio, err := loader.UploadMedia(ctx, "local-xiaokui-test", "refAudio", "sample.mp3", "新的参考句", mp3Path)
	if err != nil {
		t.Fatalf("upload mp3 refAudio failed: %v", err)
	}
	if !afterAudio.RefAudio.Exists || afterAudio.RefAudio.SampleRate != 16000 || afterAudio.RefAudio.Channels != 1 || afterAudio.RefAudio.DurationSec < 1.5 || afterAudio.RefText != "新的参考句" {
		t.Fatalf("unexpected normalized refAudio view: %+v", afterAudio.RefAudio)
	}

	// Silent audio must be rejected.
	silentPath := filepath.Join(srcMediaDir, "silent.wav")
	if out, err := exec.Command(ffmpegBin, "-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "anullsrc=r=16000:cl=mono", "-t", "1.5", "-c:a", "pcm_s16le", silentPath).CombinedOutput(); err != nil {
		t.Fatalf("generate silent wav: %v (%s)", err, string(out))
	}
	if _, err := loader.UploadMedia(ctx, "local-xiaokui-test", "refAudio", "silent.wav", "", silentPath); !errors.Is(err, ErrInvalidMedia) {
		t.Fatalf("expected ErrInvalidMedia for silent wav, got %v", err)
	}

	// 4. Upload PNG backdrop and verify dimensions.
	bgPNG := filepath.Join(srcMediaDir, "scene.png")
	writeTestPNG(t, bgPNG, 320, 180)
	afterBg, err := loader.UploadMedia(ctx, "local-xiaokui-test", "backdrop", "scene.png", "", bgPNG)
	if err != nil {
		t.Fatalf("upload png backdrop failed: %v", err)
	}
	if !afterBg.Backdrop.Exists || afterBg.Backdrop.Kind != "image" || afterBg.Backdrop.Width != 320 || afterBg.Backdrop.Height != 180 {
		t.Fatalf("unexpected backdrop image view: %+v", afterBg.Backdrop)
	}

	// 5. Activate private pack and verify SQLite persistence & active resolvers.
	activated, err := loader.SetActivePack(ctx, "local-xiaokui-test")
	if err != nil || !activated.Active {
		t.Fatalf("set active pack failed: %v %+v", err, activated)
	}
	activeView, err := loader.GetActivePackView(ctx)
	if err != nil || activeView.ID != "local-xiaokui-test" || !activeView.HasBackdrop || activeView.BackdropKind != "image" || !activeView.HasRefAudio {
		t.Fatalf("unexpected active pack view: %v %+v", err, activeView)
	}
	voiceRef, err := loader.ResolveActiveVoice(ctx)
	if err != nil || voiceRef.PackID != "local-xiaokui-test" || voiceRef.RefText != "新的参考句" {
		t.Fatalf("unexpected active voice ref: %v %+v", err, voiceRef)
	}

	// 6. Export zip, delete the only active private pack (active becomes empty), then re-import and verify fidelity.
	exportZipPath := filepath.Join(srcMediaDir, "exported.zip")
	zf, err := os.Create(exportZipPath)
	if err != nil {
		t.Fatalf("create export zip file: %v", err)
	}
	if err := loader.ExportPackZip(ctx, "local-xiaokui-test", zf); err != nil {
		_ = zf.Close()
		t.Fatalf("export pack zip failed: %v", err)
	}
	_ = zf.Close()

	delRes, err := loader.DeletePack(ctx, "local-xiaokui-test")
	if err != nil || delRes.ActivePackID != "" {
		t.Fatalf("delete last active pack failed or did not clear active pack: %v %+v", err, delRes)
	}
	if loader.ActivePackID(ctx) != "" {
		t.Fatalf("expected empty active pack after deleting the last pack")
	}

	imported, err := loader.ImportPackZip(ctx, exportZipPath, "local-restored")
	if err != nil {
		t.Fatalf("import exported zip failed: %v", err)
	}
	if imported.ID != "local-restored" || imported.Name != "沐小葵 · 夜雨竹林" || !imported.Backdrop.Exists || imported.Backdrop.Width != 320 || !imported.RefAudio.Exists || imported.RefAudio.SampleRate != 16000 {
		t.Fatalf("imported pack mismatch (including re-probed image/audio metadata): %+v", imported)
	}

	// Verify DeleteMedia clears backdrop cleanly.
	afterDelBg, err := loader.DeleteMedia(ctx, "local-restored", "backdrop")
	if err != nil || afterDelBg.Backdrop.Exists {
		t.Fatalf("expected backdrop removed via DeleteMedia, got %v %+v", err, afterDelBg.Backdrop)
	}

	// Conflict on explicit existing ID; any valid ID (including non-local-* IDs like "demo") is accepted; malformed/reserved IDs rejected.
	if _, err := loader.ImportPackZip(ctx, exportZipPath, "local-restored"); !errors.Is(err, ErrPackAlreadyExists) {
		t.Fatalf("expected ErrPackAlreadyExists on duplicate explicit ID, got %v", err)
	}
	if _, err := loader.ImportPackZip(ctx, exportZipPath, "con"); !errors.Is(err, ErrInvalidPackID) {
		t.Fatalf("expected ErrInvalidPackID importing with Windows reserved id, got %v", err)
	}
	if _, err := loader.ImportPackZip(ctx, exportZipPath, "-bad"); !errors.Is(err, ErrInvalidPackID) {
		t.Fatalf("expected ErrInvalidPackID importing with leading dash, got %v", err)
	}
	demoImported, err := loader.ImportPackZip(ctx, exportZipPath, "demo")
	if err != nil || demoImported.ID != "demo" {
		t.Fatalf("expected non-local-* id demo import to succeed uniformly, got %v %+v", err, demoImported)
	}
	if _, err := loader.DeletePack(ctx, "demo"); err != nil {
		t.Fatalf("expected DeletePack(demo) to succeed uniformly, got %v", err)
	}
	autoImported, err := loader.ImportPackZip(ctx, exportZipPath, "")
	if err != nil || autoImported.ID == "" {
		t.Fatalf("auto-named import failed: %v %+v", err, autoImported)
	}
	assertNoStagingLeftovers(t, packsDir)
}

func makeRawZip(t *testing.T, entries []struct {
	name string
	data []byte
	mode os.FileMode
}) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			hdr.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("create zip header %s: %v", e.name, err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatalf("write zip entry %s: %v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	p := filepath.Join(t.TempDir(), "evil.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write zip file: %v", err)
	}
	return p
}

func TestImportPackZipSecurityDefensesAndMagicValidation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	packsDir := filepath.Join(root, "packs")
	if err := os.MkdirAll(packsDir, 0o755); err != nil {
		t.Fatalf("mkdir packs: %v", err)
	}
	loader := NewLoader(packsDir, nil)

	validManifest := []byte(`{"id":"local-x","name":"X","media":{"emotions":{}},"voice":{}}`)

	cases := []struct {
		name    string
		entries []struct {
			name string
			data []byte
			mode os.FileMode
		}
		wantErr error
	}{
		{
			name: "zip-slip parent traversal",
			entries: []struct {
				name string
				data []byte
				mode os.FileMode
			}{
				{name: "manifest.json", data: validManifest},
				{name: "../evil.png", data: []byte("pwn")},
			},
			wantErr: ErrUnsafeArchive,
		},
		{
			name: "zip-slip backslash traversal",
			entries: []struct {
				name string
				data []byte
				mode os.FileMode
			}{
				{name: "manifest.json", data: validManifest},
				{name: `sub\..\..\evil.png`, data: []byte("pwn")},
			},
			wantErr: ErrUnsafeArchive,
		},
		{
			name: "windows drive letter path",
			entries: []struct {
				name string
				data []byte
				mode os.FileMode
			}{
				{name: `C:\evil.png`, data: []byte("pwn")},
			},
			wantErr: ErrUnsafeArchive,
		},
		{
			name: "symlink entry blocked",
			entries: []struct {
				name string
				data []byte
				mode os.FileMode
			}{
				{name: "manifest.json", data: validManifest},
				{name: "idle.mp4", data: []byte("/etc/passwd"), mode: os.ModeSymlink | 0o777},
			},
			wantErr: ErrUnsafeArchive,
		},
		{
			name: "disallowed executable extension",
			entries: []struct {
				name string
				data []byte
				mode os.FileMode
			}{
				{name: "manifest.json", data: validManifest},
				{name: "payload.exe", data: []byte("MZ...")},
			},
			wantErr: ErrUnsafeArchive,
		},
		{
			name: "case-insensitive collision",
			entries: []struct {
				name string
				data []byte
				mode os.FileMode
			}{
				{name: "manifest.json", data: validManifest},
				{name: "Manifest.JSON", data: validManifest},
			},
			wantErr: ErrUnsafeArchive,
		},
		{
			name: "oversized manifest zip-bomb style limit",
			entries: []struct {
				name string
				data []byte
				mode os.FileMode
			}{
				{name: "manifest.json", data: bytes.Repeat([]byte("A"), maxManifestBytes+1024)},
			},
			wantErr: ErrMediaTooLarge,
		},
		{
			name: "forged png magic inside zip",
			entries: []struct {
				name string
				data []byte
				mode os.FileMode
			}{
				{name: "manifest.json", data: []byte(`{"id":"local-badimg","name":"Bad","media":{"backdrop":"bg.png","emotions":{}},"voice":{}}`)},
				{name: "bg.png", data: []byte("not-actually-a-png-file")},
			},
			wantErr: ErrUnsafeArchive,
		},
		{
			name: "unreferenced orphan file rejected",
			entries: []struct {
				name string
				data []byte
				mode os.FileMode
			}{
				{name: "manifest.json", data: validManifest},
				{name: "smuggled.png", data: []byte("not-referenced-in-manifest")},
			},
			wantErr: ErrUnsafeArchive,
		},
		{
			name: "windows reserved device name blocked",
			entries: []struct {
				name string
				data []byte
				mode os.FileMode
			}{
				{name: "manifest.json", data: validManifest},
				{name: "CON.png", data: []byte("device")},
			},
			wantErr: ErrUnsafeArchive,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			zp := makeRawZip(t, tc.entries)
			if _, err := loader.ImportPackZip(ctx, zp, ""); !errors.Is(err, tc.wantErr) {
				t.Fatalf("%s: expected %v, got %v", tc.name, tc.wantErr, err)
			}
		})
	}

	// Single top-level wrapper folder with Manifest.JSON casing should import cleanly.
	wrappedZip := makeRawZip(t, []struct {
		name string
		data []byte
		mode os.FileMode
	}{
		{name: "wrapper_dir/Manifest.JSON", data: []byte(`{"id":"wrapped","name":"Wrapped Pack","media":{"emotions":{}},"voice":{}}`)},
	})
	wrappedView, err := loader.ImportPackZip(ctx, wrappedZip, "local-wrapped")
	if err != nil || wrappedView.ID != "local-wrapped" || wrappedView.Name != "Wrapped Pack" {
		t.Fatalf("expected wrapped single-folder zip import to succeed, got %v %+v", err, wrappedView)
	}

	// Truncated WebP RIFF payload must be rejected.
	truncWebp := filepath.Join(t.TempDir(), "trunc.webp")
	webpHdr := make([]byte, 32)
	copy(webpHdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(webpHdr[4:8], 500) // declares 508 bytes but file is only 32 bytes
	copy(webpHdr[8:12], "WEBP")
	copy(webpHdr[12:16], "VP8L")
	webpHdr[20] = 0x2F
	if err := os.WriteFile(truncWebp, webpHdr, 0o644); err != nil {
		t.Fatalf("write trunc webp: %v", err)
	}
	if _, _, err := validateImageFile(truncWebp, ".webp"); !errors.Is(err, ErrInvalidMedia) {
		t.Fatalf("expected ErrInvalidMedia for truncated webp, got %v", err)
	}

	// headTailBuffer retains both stream header and final time= line past 32KB.
	ht := newHeadTailBuffer(64, 64)
	_, _ = ht.Write([]byte("Output #0\nStream #0:0: Video: h264, 640x360\n"))
	_, _ = ht.Write(bytes.Repeat([]byte("frame=100 time=00:00:04.00\n"), 200))
	_, _ = ht.Write([]byte("frame=999 time=00:00:42.50 bitrate=500kbits/s\n"))
	parsedMeta := parseFFmpegVideoMeta(ht.String())
	if parsedMeta.Width != 640 || parsedMeta.Height != 360 || parsedMeta.DurationSec != 42.5 {
		t.Fatalf("expected headTailBuffer to preserve 640x360 & 42.5s, got %+v", parsedMeta)
	}

	// Upload forged media file directly -> rejected before ffmpeg.
	if _, err := loader.CreatePack(ctx, protocol.CreatePackRequest{ID: "local-magic", Name: "Magic"}); err != nil {
		t.Fatalf("create local-magic: %v", err)
	}
	fakeFile := filepath.Join(t.TempDir(), "fake.mp3")
	if err := os.WriteFile(fakeFile, []byte("<html>not audio</html>"), 0o644); err != nil {
		t.Fatalf("write fake file: %v", err)
	}
	if _, err := loader.UploadMedia(ctx, "local-magic", "refAudio", "fake.mp3", "", fakeFile); !errors.Is(err, ErrInvalidMedia) {
		t.Fatalf("expected ErrInvalidMedia for forged mp3 magic, got %v", err)
	}
	if _, err := loader.UploadMedia(ctx, "local-magic", "backdrop", "fake.png", "", fakeFile); !errors.Is(err, ErrInvalidMedia) {
		t.Fatalf("expected ErrInvalidMedia for forged png magic, got %v", err)
	}
	if _, err := loader.UploadMedia(ctx, "local-magic", "idle", "fake.txt", "", fakeFile); !errors.Is(err, ErrInvalidSlot) {
		t.Fatalf("expected ErrInvalidSlot for deprecated idle slot, got %v", err)
	}
	assertNoStagingLeftovers(t, packsDir)
}

type blockingPackSettings struct {
	data             map[string]string
	failOnFallbackTo string
	blockPackDir     string
}

func (s *blockingPackSettings) GetSetting(_ context.Context, key string) (string, bool, error) {
	v, ok := s.data[key]
	return v, ok, nil
}

func (s *blockingPackSettings) SetSetting(_ context.Context, key, value string) error {
	if key == settingActivePackID && value == s.failOnFallbackTo {
		if err := os.MkdirAll(s.blockPackDir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(s.blockPackDir, "blocker.txt"), []byte("busy"), 0o644); err != nil {
			return err
		}
		return errors.New("simulated sqlite write failure")
	}
	s.data[key] = value
	return nil
}

func TestDeletePackRollbackFailurePreservesHiddenBackupAndPruning(t *testing.T) {
	ctx := context.Background()
	packsDir := filepath.Join(t.TempDir(), "packs")
	if err := os.MkdirAll(filepath.Join(packsDir, "local-keep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packsDir, "local-keep", "manifest.json"), []byte(`{"id":"local-keep","name":"Keep","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	targetPackDir := filepath.Join(packsDir, "local-del-fail")
	settings := &blockingPackSettings{
		data:             map[string]string{},
		failOnFallbackTo: "local-keep",
		blockPackDir:     targetPackDir,
	}
	loader := NewLoader(packsDir, settings)

	if _, err := loader.CreatePack(ctx, protocol.CreatePackRequest{ID: "local-del-fail", Name: "Rollback Hero"}); err != nil {
		t.Fatalf("CreatePack: %v", err)
	}
	if _, err := loader.SetActivePack(ctx, "local-del-fail"); err != nil {
		t.Fatalf("SetActivePack: %v", err)
	}

	// Public DeletePack triggers SetSetting failure + blocked rollback -> must preserve hidden backup with sentinel.
	if _, err := loader.DeletePack(ctx, "local-del-fail"); err == nil || !strings.Contains(err.Error(), "backup preserved") {
		t.Fatalf("expected rollback failure mentioning backup preserved, got %v", err)
	}

	entries, err := os.ReadDir(packsDir)
	if err != nil {
		t.Fatalf("readdir packsDir: %v", err)
	}
	var preservedDir string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".preserved-delete-local-del-fail-") {
			preservedDir = filepath.Join(packsDir, e.Name())
			break
		}
	}
	if preservedDir == "" {
		t.Fatalf("expected hidden .preserved-delete-local-del-fail-* backup, got %v", entries)
	}
	if !fsutil.IsDirPreserved(preservedDir) {
		t.Fatalf("expected preserve sentinel file inside %s", preservedDir)
	}
	if _, err := os.Stat(filepath.Join(preservedDir, "manifest.json")); err != nil {
		t.Fatalf("preserved hidden pack backup missing manifest.json: %v", err)
	}

	// Public ListPacks must not expose hidden .preserved-* backup as a character pack.
	listed, err := loader.ListPacks(ctx)
	if err != nil {
		t.Fatalf("ListPacks: %v", err)
	}
	for _, p := range listed.Items {
		if strings.HasPrefix(p.ID, ".") || strings.Contains(p.ID, "preserved") {
			t.Fatalf("ListPacks leaked hidden preserved backup as pack: %+v", p)
		}
	}

	// Aging stale .staging-* dirs: unmarked gets pruned by CreateStagingDir, while .preserved-* and sentinel survive.
	staleStaging := filepath.Join(packsDir, ".staging-import-stale")
	stuckStaging := filepath.Join(packsDir, ".staging-delete-stuck")
	for _, d := range []string{staleStaging, stuckStaging} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "marker.txt"), []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := fsutil.MarkDirPreserved(stuckStaging); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	for _, d := range []string{staleStaging, stuckStaging, preservedDir} {
		if err := os.Chtimes(d, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}

	freshStage, err := loader.CreateStagingDir("import-")
	if err != nil {
		t.Fatalf("CreateStagingDir: %v", err)
	}
	defer os.RemoveAll(freshStage)

	if _, err := os.Stat(staleStaging); !os.IsNotExist(err) {
		t.Fatalf("expected unmarked aged .staging-import-stale pruned, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(preservedDir, "manifest.json")); err != nil {
		t.Fatalf("aged .preserved-* backup must survive pruning: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stuckStaging, "marker.txt")); err != nil {
		t.Fatalf("aged sentinel-protected .staging-* backup must survive pruning: %v", err)
	}
}

func TestStaleActivePackSettingIgnoredAndFirstCreateActivates(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SetSetting(ctx, settingActivePackID, "demo"); err != nil {
		t.Fatalf("seed stale active_pack_id: %v", err)
	}
	loader := NewLoader(filepath.Join(root, "packs"), st)
	if got := loader.ActivePackID(ctx); got != "" {
		t.Fatalf("expected stale active_pack_id for missing pack to be ignored, got %q", got)
	}
	if _, err := loader.GetActivePackView(ctx); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("expected ErrPackNotFound for stale active_pack_id, got %v", err)
	}
	created, err := loader.CreatePack(ctx, protocol.CreatePackRequest{ID: "local-first", Name: "First"})
	if err != nil || !created.Active {
		t.Fatalf("expected first pack created over stale active setting to auto-activate, got %+v err=%v", created, err)
	}
	if got := loader.ActivePackID(ctx); got != "local-first" {
		t.Fatalf("expected active_pack_id persisted as local-first, got %q", got)
	}
	active, err := loader.GetActivePackView(ctx)
	if err != nil || active.ID != "local-first" {
		t.Fatalf("expected active pack view local-first, got %+v err=%v", active, err)
	}
}
