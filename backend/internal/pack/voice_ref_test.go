package pack

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

func makeVoiceRefTestWAV(amplitude int16, durationMs int) []byte {
	sampleRate := 16000
	numSamples := sampleRate * durationMs / 1000
	dataLen := numSamples * 2
	buf := make([]byte, 44+dataLen)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataLen))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataLen))
	for i := 0; i < numSamples; i++ {
		val := amplitude
		if (i/20)%2 == 1 {
			val = -amplitude
		}
		binary.LittleEndian.PutUint16(buf[44+i*2:46+i*2], uint16(val))
	}
	return buf
}

func writeVoiceRefTempFile(t *testing.T, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write temp %s: %v", name, err)
	}
	return path
}

func openVoiceRefTestLoader(t *testing.T) (*Loader, *store.Store, string) {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	packsDir := filepath.Join(root, "packs")
	return NewLoader(packsDir, st), st, packsDir
}

func TestSaveVoiceReferenceAudioStoresTestVoiceWithoutTouchingActivePack(t *testing.T) {
	ctx := context.Background()
	loader, _, packsDir := openVoiceRefTestLoader(t)
	if _, err := loader.CreatePack(ctx, protocol.CreatePackRequest{ID: "local-muxiaokui", Name: "沐小葵"}); err != nil {
		t.Fatalf("CreatePack: %v", err)
	}
	defSrc := writeVoiceRefTempFile(t, "default.wav", makeVoiceRefTestWAV(2000, 900))
	if _, err := loader.UploadMedia(ctx, "local-muxiaokui", "refAudio", "default.wav", "默认参考", defSrc); err != nil {
		t.Fatalf("UploadMedia default ref: %v", err)
	}
	packDir := filepath.Join(packsDir, "local-muxiaokui")
	manifestBefore, err := os.ReadFile(filepath.Join(packDir, "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest before: %v", err)
	}
	refBefore, err := os.ReadFile(filepath.Join(packDir, "ref.wav"))
	if err != nil {
		t.Fatalf("read ref before: %v", err)
	}

	src := writeVoiceRefTempFile(t, "voice.wav", makeVoiceRefTestWAV(2400, 800))
	view, err := loader.SaveVoiceReferenceAudio(ctx, "voice.wav", "你好，今天天气不错", src)
	if err != nil {
		t.Fatalf("SaveVoiceReferenceAudio: %v", err)
	}
	if view.ID != "local-muxiaokui" || !view.Active || !view.RefAudio.Exists {
		t.Fatalf("unexpected active pack view after test voice save: %+v", view)
	}
	manifestAfter, err := os.ReadFile(filepath.Join(packDir, "manifest.json"))
	if err != nil || !bytes.Equal(manifestBefore, manifestAfter) {
		t.Fatalf("active pack manifest must stay untouched, err=%v", err)
	}
	refAfter, err := os.ReadFile(filepath.Join(packDir, "ref.wav"))
	if err != nil || !bytes.Equal(refBefore, refAfter) {
		t.Fatalf("active pack ref.wav must stay untouched, err=%v", err)
	}
	entries, err := os.ReadDir(packsDir)
	if err != nil {
		t.Fatalf("read packs dir: %v", err)
	}
	var packNames []string
	for _, ent := range entries {
		if !strings.HasPrefix(ent.Name(), ".") {
			packNames = append(packNames, ent.Name())
		}
	}
	if len(packNames) != 1 || packNames[0] != "local-muxiaokui" {
		t.Fatalf("test voice save must not create any additional pack, entries=%v", packNames)
	}
	if !strings.HasPrefix(loader.testVoiceDir, packsDir+string(os.PathSeparator)) || !strings.HasPrefix(filepath.Base(loader.testVoiceDir), testVoiceDirPrefix) {
		t.Fatalf("test voice dir must live inside packsDir dot temp dir, got %q", loader.testVoiceDir)
	}
	ref, err := loader.ResolveActiveVoice(ctx)
	if err != nil {
		t.Fatalf("ResolveActiveVoice after test voice save: %v", err)
	}
	if ref.PackID != "local-muxiaokui" || ref.RefText != "你好，今天天气不错" || strings.HasPrefix(ref.RefAudioPath, packDir) {
		t.Fatalf("expected test voice to take precedence over pack ref, got %+v", ref)
	}
	if info, err := os.Stat(ref.RefAudioPath); err != nil || info.IsDir() || info.Size() <= 44 {
		t.Fatalf("expected saved test ref.wav on disk, info=%v err=%v", info, err)
	}
	activeView, err := loader.GetActivePackView(ctx)
	if err != nil || activeView.ID != "local-muxiaokui" || !activeView.HasRefAudio || !activeView.HasTestVoice {
		t.Fatalf("unexpected active pack view: %+v err=%v", activeView, err)
	}

	secondSrc := writeVoiceRefTempFile(t, "second.wav", makeVoiceRefTestWAV(3000, 1200))
	if _, err := loader.SaveVoiceReferenceAudio(ctx, "second.wav", "   ", secondSrc); err != nil {
		t.Fatalf("second SaveVoiceReferenceAudio: %v", err)
	}
	ref2, err := loader.ResolveActiveVoice(ctx)
	if err != nil {
		t.Fatalf("ResolveActiveVoice after second save: %v", err)
	}
	if ref2.RefText != "" || ref2.RefAudioPath != ref.RefAudioPath {
		t.Fatalf("expected replaced test voice with cleared refText, got %+v", ref2)
	}
	if info, err := os.Stat(ref2.RefAudioPath); err != nil || info.Size() != int64(44+16000*2*1200/1000) {
		t.Fatalf("expected replaced test voice ~1.2s, info=%v err=%v", info, err)
	}

	loader.ClearTestVoice()
	if loader.testVoiceDir != "" {
		t.Fatalf("ClearTestVoice must reset test voice dir, got %q", loader.testVoiceDir)
	}
	if _, err := os.Stat(ref2.RefAudioPath); !os.IsNotExist(err) {
		t.Fatalf("ClearTestVoice must remove test voice files, stat err=%v", err)
	}
	ref3, err := loader.ResolveActiveVoice(ctx)
	if err != nil {
		t.Fatalf("ResolveActiveVoice after ClearTestVoice: %v", err)
	}
	wantRefPath := filepath.Join(packDir, "ref.wav")
	if resolved, evalErr := filepath.EvalSymlinks(wantRefPath); evalErr == nil {
		wantRefPath = resolved
	}
	if ref3.RefAudioPath != wantRefPath || ref3.RefText != "默认参考" {
		t.Fatalf("expected fallback to pack ref after clear, got %+v (want %q)", ref3, wantRefPath)
	}
	clearedView, err := loader.GetActivePackView(ctx)
	if err != nil || clearedView.HasTestVoice || !clearedView.HasRefAudio {
		t.Fatalf("unexpected active pack view after clear: %+v err=%v", clearedView, err)
	}
}

func TestSaveVoiceReferenceAudioWorksWithReadOnlyActivePack(t *testing.T) {
	ctx := context.Background()
	loader, st, packsDir := openVoiceRefTestLoader(t)
	demoDir := filepath.Join(packsDir, "demo")
	if err := os.MkdirAll(demoDir, 0o755); err != nil {
		t.Fatalf("mkdir demo pack: %v", err)
	}
	demoManifest := []byte(`{"id":"demo","name":"内置演示","version":"1.0.0"}`)
	if err := os.WriteFile(filepath.Join(demoDir, "manifest.json"), demoManifest, 0o644); err != nil {
		t.Fatalf("write demo manifest: %v", err)
	}
	if err := st.SetSetting(ctx, settingActivePackID, "demo"); err != nil {
		t.Fatalf("seed active pack: %v", err)
	}
	src := writeVoiceRefTempFile(t, "voice.wav", makeVoiceRefTestWAV(2400, 800))
	view, err := loader.SaveVoiceReferenceAudio(ctx, "voice.wav", "测试声音", src)
	if err != nil {
		t.Fatalf("SaveVoiceReferenceAudio over read-only active pack: %v", err)
	}
	if view.ID != "demo" || !view.Active {
		t.Fatalf("expected read-only active pack view returned untouched, got %+v", view)
	}
	if got := loader.ActivePackID(ctx); got != "demo" {
		t.Fatalf("active pack must stay on demo, got %q", got)
	}
	manifestAfter, err := os.ReadFile(filepath.Join(demoDir, "manifest.json"))
	if err != nil || !bytes.Equal(demoManifest, manifestAfter) {
		t.Fatalf("read-only demo pack manifest must stay untouched, err=%v", err)
	}
	entries, err := os.ReadDir(packsDir)
	if err != nil {
		t.Fatalf("read packs dir: %v", err)
	}
	for _, ent := range entries {
		if !strings.HasPrefix(ent.Name(), ".") && ent.Name() != "demo" {
			t.Fatalf("must not create additional pack dirs, entries=%v", entries)
		}
	}
	ref, err := loader.ResolveActiveVoice(ctx)
	if err != nil || ref.PackID != "demo" || ref.RefText != "测试声音" {
		t.Fatalf("expected test voice resolved over demo pack, ref=%+v err=%v", ref, err)
	}
	activeView, err := loader.GetActivePackView(ctx)
	if err != nil || !activeView.HasRefAudio {
		t.Fatalf("active pack view must report test voice as ref audio, view=%+v err=%v", activeView, err)
	}
}

func TestSaveVoiceReferenceAudioRejectsInvalidAudioWithoutSaving(t *testing.T) {
	ctx := context.Background()
	loader, _, packsDir := openVoiceRefTestLoader(t)
	cases := []struct {
		name     string
		file     string
		refText  string
		content  []byte
		wantText string
	}{
		{name: "fake magic", file: "fake.wav", content: []byte("this is not an audio file at all"), wantText: "音频"},
		{name: "silent wav", file: "silent.wav", content: makeVoiceRefTestWAV(0, 800), wantText: "静音"},
		{name: "too short wav", file: "short.wav", content: makeVoiceRefTestWAV(2400, 200), wantText: "0.5~60"},
		{name: "unsupported ext", file: "voice.txt", content: makeVoiceRefTestWAV(2400, 800), wantText: "扩展名"},
		{name: "refText too long", file: "voice.wav", refText: strings.Repeat("字", maxRefTextRunes+1), content: makeVoiceRefTestWAV(2400, 800), wantText: "参考文字"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := writeVoiceRefTempFile(t, tc.file, tc.content)
			_, err := loader.SaveVoiceReferenceAudio(ctx, tc.file, tc.refText, src)
			if !errors.Is(err, ErrInvalidMedia) {
				t.Fatalf("expected ErrInvalidMedia, got %v", err)
			}
			if !strings.Contains(err.Error(), tc.wantText) {
				t.Fatalf("expected error mentioning %q, got %v", tc.wantText, err)
			}
			if got := loader.ActivePackID(ctx); got != "" {
				t.Fatalf("invalid audio must not activate a pack, got %q", got)
			}
			if loader.testVoiceDir != "" {
				t.Fatalf("invalid audio must not create test voice dir, got %q", loader.testVoiceDir)
			}
			if entries, readErr := os.ReadDir(packsDir); readErr == nil && len(entries) != 0 {
				t.Fatalf("invalid audio must not touch packs dir, entries=%v", entries)
			}
		})
	}
}

func TestSaveVoiceReferenceAudioRejectsOversizedAndOverlongStandardWAV(t *testing.T) {
	ctx := context.Background()
	loader, _, _ := openVoiceRefTestLoader(t)

	oversized := filepath.Join(t.TempDir(), "large.wav")
	f, err := os.Create(oversized)
	if err != nil {
		t.Fatalf("create oversized wav: %v", err)
	}
	if err := f.Truncate(MaxRefAudioBytes + 1); err != nil {
		_ = f.Close()
		t.Fatalf("truncate oversized wav: %v", err)
	}
	_ = f.Close()
	if _, err := loader.SaveVoiceReferenceAudio(ctx, "large.wav", "", oversized); !errors.Is(err, ErrMediaTooLarge) {
		t.Fatalf("expected ErrMediaTooLarge for >16MB wav, got %v", err)
	}

	overlong := writeVoiceRefTempFile(t, "long.wav", makeVoiceRefTestWAV(2400, 61000))
	if _, err := loader.SaveVoiceReferenceAudio(ctx, "long.wav", "", overlong); !errors.Is(err, ErrInvalidMedia) || !strings.Contains(err.Error(), "0.5~60") {
		t.Fatalf("expected ErrInvalidMedia duration message for >60s wav, got %v", err)
	}
	if got := loader.ActivePackID(ctx); got != "" {
		t.Fatalf("invalid wav must not activate a pack, got %q", got)
	}
	if loader.testVoiceDir != "" {
		t.Fatalf("invalid wav must not create test voice dir, got %q", loader.testVoiceDir)
	}
}

func TestUploadMediaPreservesLegacyRefTextBehaviorForStudio(t *testing.T) {
	ctx := context.Background()
	loader, _, _ := openVoiceRefTestLoader(t)
	if _, err := loader.CreatePack(ctx, protocol.CreatePackRequest{
		ID:      "local-studio-pack",
		Name:    "Studio 角色",
		RefText: "旧参考文字",
	}); err != nil {
		t.Fatalf("CreatePack: %v", err)
	}
	src := writeVoiceRefTempFile(t, "voice.wav", makeVoiceRefTestWAV(2400, 800))
	view, err := loader.UploadMedia(ctx, "local-studio-pack", "refAudio", "voice.wav", "", src)
	if err != nil {
		t.Fatalf("UploadMedia refAudio: %v", err)
	}
	if !view.RefAudio.Exists || view.RefText != "旧参考文字" {
		t.Fatalf("UploadMedia with empty override must preserve legacy refText, got %+v", view)
	}
}
