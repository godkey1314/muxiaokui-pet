package pack

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

const (
	// The player-side "我的声音" upload is a test slot only: it lives in a dot-prefixed temp
	// directory under packsDir (so the voice sidecar's allowed-root check accepts it), never
	// touches character packs, and is only referenced by the current process.
	testVoiceDirPrefix = ".test-voice-"
	testVoiceMetaFile  = "meta.json"
	testVoiceAudioName = "ref.wav"
	testVoiceViewID    = "user-voice"
	testVoiceViewName  = "我的声音"
)

type testVoiceMeta struct {
	RefText string `json:"refText"`
}

// SaveVoiceReferenceAudio stores a player-supplied test reference voice in a process-scoped temp
// directory for local TTS testing. It never creates or modifies character packs, so the active
// pack's own ref.wav stays intact; ResolveActiveVoice prefers the test voice while it exists.
func (l *Loader) SaveVoiceReferenceAudio(
	ctx context.Context,
	origFilename, refTextOverride, srcTempPath string,
) (protocol.CharacterPackView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.CharacterPackView{}, err
	}
	trimmedRefText := strings.TrimSpace(refTextOverride)
	if utf8.RuneCountInString(trimmedRefText) > maxRefTextRunes {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: 参考文字不能超过 %d 字", ErrInvalidMedia, maxRefTextRunes)
	}
	srcInfo, err := os.Stat(srcTempPath)
	if err != nil || srcInfo.IsDir() || srcInfo.Size() <= 0 {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: 上传文件为空或不可读", ErrInvalidMedia)
	}

	stageDir, err := l.createStagingDir("voice-ref-")
	if err != nil {
		return protocol.CharacterPackView{}, err
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(origFilename)))
	stagedPath, _, err := l.stageRefAudioUpload(ctx, stageDir, srcTempPath, ext, srcInfo.Size())
	if err != nil {
		return protocol.CharacterPackView{}, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.testVoiceDir == "" {
		if err := os.MkdirAll(l.packsDir, 0o755); err != nil {
			return protocol.CharacterPackView{}, fmt.Errorf("create packs dir: %w", err)
		}
		pruneStaleTestVoiceDirs(l.packsDir)
		dir, mkErr := os.MkdirTemp(l.packsDir, testVoiceDirPrefix)
		if mkErr != nil {
			return protocol.CharacterPackView{}, fmt.Errorf("create test voice dir: %w", mkErr)
		}
		l.testVoiceDir = dir
	}
	wavBytes, readErr := os.ReadFile(stagedPath)
	if readErr != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("read staged test voice: %w", readErr)
	}
	audioPath := filepath.Join(l.testVoiceDir, testVoiceAudioName)
	tmpAudio := audioPath + ".tmp"
	if writeErr := os.WriteFile(tmpAudio, wavBytes, 0o600); writeErr != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("write test voice audio: %w", writeErr)
	}
	if renameErr := os.Rename(tmpAudio, audioPath); renameErr != nil {
		_ = os.Remove(tmpAudio)
		return protocol.CharacterPackView{}, fmt.Errorf("replace test voice audio: %w", renameErr)
	}
	metaRaw, err := json.Marshal(testVoiceMeta{RefText: trimmedRefText})
	if err != nil {
		return protocol.CharacterPackView{}, err
	}
	if writeErr := os.WriteFile(filepath.Join(l.testVoiceDir, testVoiceMetaFile), metaRaw, 0o600); writeErr != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("write test voice meta: %w", writeErr)
	}
	return l.activePackViewLocked(ctx), nil
}

// activePackViewLocked returns the active pack view for upload responses, falling back to a
// synthetic test-voice view when no pack is active.
func (l *Loader) activePackViewLocked(ctx context.Context) protocol.CharacterPackView {
	if packID := l.activePackIDLocked(ctx); packID != "" {
		if m, packDir, err := l.loadManifestLocked(packID); err == nil {
			return l.buildPackViewLocked(packID, m, packDir, packID)
		}
	}
	return protocol.CharacterPackView{
		ID:      testVoiceViewID,
		Name:    testVoiceViewName,
		Version: "1.0.0",
		RefAudio: protocol.PackMediaSlotView{
			Exists:   true,
			Filename: testVoiceAudioName,
			MimeType: "audio/wav",
			Kind:     "audio",
		},
	}
}

// resolveActiveVoiceLocked prefers the process-scoped test voice, then falls back to the active
// pack's own reference audio.
func (l *Loader) resolveActiveVoiceLocked(ctx context.Context) (VoiceRef, error) {
	if testRef, ok := l.resolveTestVoiceRefLocked(); ok {
		testRef.PackID = l.activePackIDLocked(ctx)
		return testRef, nil
	}
	packID, m, packDir, err := l.loadActiveManifestLocked(ctx)
	if err != nil {
		return VoiceRef{}, err
	}
	resolved, err := l.resolveRefAudioFromManifestLocked(m, packDir)
	if err != nil {
		return VoiceRef{}, err
	}
	return VoiceRef{
		PackID:       packID,
		RefAudioPath: resolved.Path,
		RefText:      strings.TrimSpace(m.Voice.RefText),
	}, nil
}

// applyVoiceRefViewLocked fills the active pack view's reference-voice flags: a live test voice
// marks HasRefAudio+HasTestVoice; otherwise the pack's own ref.wav marks HasRefAudio.
func (l *Loader) applyVoiceRefViewLocked(resp *protocol.ActivePackResponse, m Manifest, packDir string) {
	if _, ok := l.resolveTestVoiceRefLocked(); ok {
		resp.HasRefAudio = true
		resp.HasTestVoice = true
		return
	}
	if _, err := l.resolveRefAudioFromManifestLocked(m, packDir); err == nil {
		resp.HasRefAudio = true
	}
}

// ClearTestVoice drops the process-scoped test reference voice so local TTS falls back to the
// active pack's own reference audio.
func (l *Loader) ClearTestVoice() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.testVoiceDir != "" {
		_ = os.RemoveAll(l.testVoiceDir)
		l.testVoiceDir = ""
	}
}

// pruneStaleTestVoiceDirs removes test-voice dirs left behind by previous server runs.
func pruneStaleTestVoiceDirs(packsDir string) {
	entries, err := os.ReadDir(packsDir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() && strings.HasPrefix(ent.Name(), testVoiceDirPrefix) {
			_ = os.RemoveAll(filepath.Join(packsDir, ent.Name()))
		}
	}
}

// resolveTestVoiceRefLocked returns the process-scoped test reference voice when present.
func (l *Loader) resolveTestVoiceRefLocked() (VoiceRef, bool) {
	if l.testVoiceDir == "" {
		return VoiceRef{}, false
	}
	audioPath := filepath.Join(l.testVoiceDir, testVoiceAudioName)
	info, err := os.Stat(audioPath)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > MaxRefAudioBytes {
		return VoiceRef{}, false
	}
	var meta testVoiceMeta
	if raw, readErr := os.ReadFile(filepath.Join(l.testVoiceDir, testVoiceMetaFile)); readErr == nil {
		_ = json.Unmarshal(raw, &meta)
	}
	return VoiceRef{RefAudioPath: audioPath, RefText: strings.TrimSpace(meta.RefText)}, true
}
