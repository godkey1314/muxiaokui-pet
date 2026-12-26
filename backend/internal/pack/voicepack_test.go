package pack

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

func makeTestWAVBytes(sampleRate, numSamples int) []byte {
	channels := 1
	bitsPerSample := 16
	byteRate := sampleRate * channels * (bitsPerSample / 8)
	blockAlign := channels * (bitsPerSample / 8)
	dataSize := numSamples * blockAlign

	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&buf, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(byteRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(blockAlign))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(bitsPerSample))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataSize))
	for i := 0; i < numSamples; i++ {
		val := int16(1200)
		if i%2 == 1 {
			val = -1200
		}
		_ = binary.Write(&buf, binary.LittleEndian, val)
	}
	return buf.Bytes()
}

func makeValidMP3Bytes() []byte {
	// ID3v2.3 header (size=0) + valid MPEG-1 Layer III frame header (0xFF 0xFB 0x90 0x00) + payload.
	buf := make([]byte, 0, 64)
	buf = append(buf, 'I', 'D', '3', 0x03, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00)
	buf = append(buf, 0xFF, 0xFB, 0x90, 0x00)
	buf = append(buf, make([]byte, 48)...)
	return buf
}

func makeValidOGGBytes() []byte {
	// RFC 3533 Ogg page header (27 bytes) + 1 segment (length 16) + 16 payload bytes.
	buf := make([]byte, 27+1+16)
	copy(buf[0:4], "OggS")
	buf[4] = 0x00 // stream_structure_version = 0
	buf[5] = 0x02 // BOS flag
	buf[26] = 1   // page_segments = 1
	buf[27] = 16  // segment length = 16
	return buf
}

func setupVoicePackTestLoader(t *testing.T) (*Loader, string) {
	t.Helper()
	root := t.TempDir()
	packsDir := filepath.Join(root, "packs")

	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	loader := NewLoader(packsDir, st)
	if _, err := loader.CreatePack(context.Background(), protocol.CreatePackRequest{
		ID:   "local-voice-unit",
		Name: "私有语音包测试",
	}); err != nil {
		t.Fatalf("create private pack: %v", err)
	}
	return loader, packsDir
}

func TestVoicePackEmptyStateAndLegacyIDsRejected(t *testing.T) {
	ctx := context.Background()
	loader, _ := setupVoicePackTestLoader(t)

	emptyVP, err := loader.GetVoicePack(ctx, "local-voice-unit", false)
	if err != nil {
		t.Fatalf("GetVoicePack(local-voice-unit) failed: %v", err)
	}
	if emptyVP.ReadOnly || emptyVP.Slots == nil || len(emptyVP.Slots) != 0 {
		t.Fatalf("expected writable empty voice pack for new private pack, got %+v", emptyVP)
	}
	raw, _ := json.Marshal(emptyVP)
	if !bytes.Contains(raw, []byte(`"slots":[]`)) {
		t.Fatalf("unexpected voice pack json: %s", string(raw))
	}

	// Missing valid pack IDs return ErrPackNotFound; invalid pack IDs return ErrInvalidPackID.
	if _, err := loader.GetVoicePack(ctx, "demo", false); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("expected ErrPackNotFound for missing valid demo pack, got %v", err)
	}
	if _, err := loader.SaveVoicePackScripts(ctx, "demo", protocol.UpdateVoicePackRequest{}); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("expected ErrPackNotFound saving scripts on missing demo pack, got %v", err)
	}
	if _, err := loader.SaveVoicePackLineAudio(ctx, "demo", "line-1", makeTestWAVBytes(24000, 12000), "a.wav"); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("expected ErrPackNotFound saving audio on missing demo pack, got %v", err)
	}
	if _, err := loader.DeleteVoicePackLineAudio(ctx, "demo", "line-1"); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("expected ErrPackNotFound deleting audio on missing demo pack, got %v", err)
	}
	for _, badID := range []string{"Demo", "DEMO", "con", "-bad"} {
		if _, err := loader.SaveVoicePackScripts(ctx, badID, protocol.UpdateVoicePackRequest{}); !errors.Is(err, ErrInvalidPackID) {
			t.Fatalf("expected ErrInvalidPackID saving scripts on %q, got %v", badID, err)
		}
		if _, err := loader.SaveVoicePackLineAudio(ctx, badID, "line-1", makeTestWAVBytes(24000, 12000), "a.wav"); !errors.Is(err, ErrInvalidPackID) {
			t.Fatalf("expected ErrInvalidPackID saving audio on %q, got %v", badID, err)
		}
		if _, err := loader.DeleteVoicePackLineAudio(ctx, badID, "line-1"); !errors.Is(err, ErrInvalidPackID) {
			t.Fatalf("expected ErrInvalidPackID deleting audio on %q, got %v", badID, err)
		}
	}
	// Non-local-* packs are equally writable once created.
	if _, err := loader.CreatePack(ctx, protocol.CreatePackRequest{ID: "demo", Name: "Demo"}); err != nil {
		t.Fatalf("CreatePack(demo): %v", err)
	}
	demoVP, err := loader.GetVoicePack(ctx, "demo", false)
	if err != nil || demoVP.ReadOnly {
		t.Fatalf("expected writable voice pack for demo, got %+v err=%v", demoVP, err)
	}
	if _, err := loader.SaveVoicePackScripts(ctx, "demo", protocol.UpdateVoicePackRequest{}); err != nil {
		t.Fatalf("expected SaveVoicePackScripts on demo to succeed, got %v", err)
	}
}

func TestVoicePackCRUDMetadataPreservationOrphanCleanupAndActiveSwitch(t *testing.T) {
	ctx := context.Background()
	loader, packsDir := setupVoicePackTestLoader(t)
	packID := "local-voice-unit"

	saved, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{
			{
				Slot:  "greeting",
				Label: "问候",
				Lines: []protocol.VoicePackLineInput{
					{ID: "greet_01", Text: "早安，今天风很轻。", BubbleText: "早安！", SpeakerSlot: "voice_calm"},
					{ID: "greet_02", Text: "来一起干活吧。", BubbleText: "开工啦", SpeakerSlot: "voice_lively"},
				},
			},
			{
				Slot:  "custom_snack_time",
				Label: "投喂反应",
				Lines: []protocol.VoicePackLineInput{
					{ID: "", Text: "哇，这个点心真好吃！", BubbleText: "真好吃！", SpeakerSlot: "voice_lively"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveVoicePackScripts failed: %v", err)
	}
	if saved.ReadOnly || len(saved.Slots) != 2 || len(saved.Slots[0].Lines) != 2 || saved.Slots[1].Lines[0].ID == "" {
		t.Fatalf("unexpected saved voice pack: %+v", saved)
	}

	// Upload MP3 first, then overwrite with WAV and verify versioned filename & old MP3 cleanup.
	mp3Bytes := makeValidMP3Bytes()
	afterMP3, err := loader.SaveVoicePackLineAudio(ctx, packID, "greet_01", mp3Bytes, "line.mp3")
	if err != nil {
		t.Fatalf("SaveVoicePackLineAudio(mp3) failed: %v", err)
	}
	mp3Filename := afterMP3.Slots[0].Lines[0].AudioFilename
	if !afterMP3.Slots[0].Lines[0].AudioReady || afterMP3.Slots[0].Lines[0].AudioMime != "audio/mpeg" || !strings.HasPrefix(mp3Filename, "greet_01.") {
		t.Fatalf("unexpected mp3 line view: %+v", afterMP3.Slots[0].Lines[0])
	}

	wavBytes := makeTestWAVBytes(24000, 12000) // exact 0.50s
	afterWAV, err := loader.SaveVoicePackLineAudio(ctx, packID, "greet_01", wavBytes, "line.wav")
	if err != nil {
		t.Fatalf("SaveVoicePackLineAudio(wav) failed: %v", err)
	}
	ln1 := afterWAV.Slots[0].Lines[0]
	if !ln1.AudioReady || ln1.AudioMime != "audio/wav" || ln1.SampleRate != 24000 || ln1.DurationSec != 0.5 {
		t.Fatalf("unexpected wav metadata: %+v", ln1)
	}
	if !strings.HasPrefix(ln1.AudioFilename, "greet_01.") || !strings.HasSuffix(ln1.AudioFilename, ".wav") {
		t.Fatalf("expected versioned wav filename, got %q", ln1.AudioFilename)
	}
	if !strings.HasPrefix(ln1.AudioURL, "/api/studio/packs/local-voice-unit/voice-pack/audio/greet_01?v=") {
		t.Fatalf("unexpected studio audioUrl: %q", ln1.AudioURL)
	}
	if _, statErr := os.Stat(filepath.Join(packsDir, packID, voicePackDirName, voicePackAudioDirName, mp3Filename)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected old mp3 %s to be cleaned up, statErr=%v", mp3Filename, statErr)
	}

	// Upload OGG to greet_02 so we can verify orphan cleanup when greet_02 is removed.
	oggBytes := makeValidOGGBytes()
	afterOGG, err := loader.SaveVoicePackLineAudio(ctx, packID, "greet_02", oggBytes, "second.ogg")
	if err != nil {
		t.Fatalf("SaveVoicePackLineAudio(ogg) failed: %v", err)
	}
	oggFilename := afterOGG.Slots[0].Lines[1].AudioFilename

	// Update scripts: keep greet_01 text & speaker unchanged (only change bubbleText/label), remove greet_02.
	afterEdit, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{
			{
				Slot:  "greeting",
				Label: "问候改名",
				Lines: []protocol.VoicePackLineInput{
					{ID: "greet_01", Text: "早安，今天风很轻。", BubbleText: "更新气泡", SpeakerSlot: "voice_calm"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveVoicePackScripts edit failed: %v", err)
	}
	if !afterEdit.Slots[0].Lines[0].AudioReady || afterEdit.Slots[0].Lines[0].SampleRate != 24000 {
		t.Fatalf("expected greet_01 audio metadata to be preserved when only bubbleText/label changed: %+v", afterEdit.Slots[0].Lines[0])
	}
	if _, statErr := os.Stat(filepath.Join(packsDir, packID, voicePackDirName, voicePackAudioDirName, oggFilename)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected orphan audio %s to be deleted, statErr=%v", oggFilename, statErr)
	}

	// Activate pack and verify public URL includes packId (?p=...) & ResolveActiveVoicePackAudio returns VersionTag.
	if _, err := loader.SetActivePack(ctx, packID); err != nil {
		t.Fatalf("SetActivePack failed: %v", err)
	}
	activeVP, err := loader.GetActiveVoicePack(ctx)
	if err != nil {
		t.Fatalf("GetActiveVoicePack failed: %v", err)
	}
	expectedPubPrefix := "/api/pack/active/voice-pack/audio/greet_01?p=local-voice-unit&v="
	if activeVP.PackID != packID || !strings.HasPrefix(activeVP.Slots[0].Lines[0].AudioURL, expectedPubPrefix) {
		t.Fatalf("unexpected active public voice pack view: %+v", activeVP)
	}
	resolved, err := loader.ResolveActiveVoicePackAudio(ctx, "greet_01")
	if err != nil {
		t.Fatalf("ResolveActiveVoicePackAudio failed: %v", err)
	}
	if resolved.VersionTag != activeVP.Slots[0].Lines[0].VersionTag || resolved.VersionTag == "" {
		t.Fatalf("expected matching VersionTag, got resolved=%+v view=%+v", resolved, activeVP.Slots[0].Lines[0])
	}
	gotAudio, err := os.ReadFile(resolved.Path)
	if err != nil || !bytes.Equal(gotAudio, wavBytes) {
		t.Fatalf("resolved active audio bytes mismatch")
	}

	// Editing spoken Text or SpeakerSlot must invalidate cached audio and remove the stale audio file.
	prevWavFile := afterEdit.Slots[0].Lines[0].AudioFilename
	afterTextChange, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{
			{
				Slot:  "greeting",
				Label: "问候改名",
				Lines: []protocol.VoicePackLineInput{
					{ID: "greet_01", Text: "晚安，今天辛苦啦。", BubbleText: "更新气泡", SpeakerSlot: "voice_calm"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveVoicePackScripts text change failed: %v", err)
	}
	if afterTextChange.Slots[0].Lines[0].AudioReady || afterTextChange.Slots[0].Lines[0].AudioURL != "" {
		t.Fatalf("expected audio invalidated after spoken text change: %+v", afterTextChange.Slots[0].Lines[0])
	}
	if _, statErr := os.Stat(filepath.Join(packsDir, packID, voicePackDirName, voicePackAudioDirName, prevWavFile)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected stale audio %s removed after text change, statErr=%v", prevWavFile, statErr)
	}

	// Re-upload WAV, then change SpeakerSlot -> must also invalidate audio.
	reUploaded, err := loader.SaveVoicePackLineAudio(ctx, packID, "greet_01", wavBytes, "reup.wav")
	if err != nil || !reUploaded.Slots[0].Lines[0].AudioReady {
		t.Fatalf("re-upload wav failed: err=%v view=%+v", err, reUploaded)
	}
	afterSpeakerChange, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{
			{
				Slot:  "greeting",
				Label: "问候改名",
				Lines: []protocol.VoicePackLineInput{
					{ID: "greet_01", Text: "晚安，今天辛苦啦。", BubbleText: "更新气泡", SpeakerSlot: "voice_lively"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveVoicePackScripts speaker change failed: %v", err)
	}
	if afterSpeakerChange.Slots[0].Lines[0].AudioReady {
		t.Fatalf("expected audio invalidated after speakerSlot change: %+v", afterSpeakerChange.Slots[0].Lines[0])
	}

	// Re-upload once more and test explicit DeleteVoicePackLineAudio.
	if _, err := loader.SaveVoicePackLineAudio(ctx, packID, "greet_01", wavBytes, "reup2.wav"); err != nil {
		t.Fatalf("re-upload 2 failed: %v", err)
	}
	afterDel, err := loader.DeleteVoicePackLineAudio(ctx, packID, "greet_01")
	if err != nil {
		t.Fatalf("DeleteVoicePackLineAudio failed: %v", err)
	}
	if afterDel.Slots[0].Lines[0].AudioReady || afterDel.Slots[0].Lines[0].AudioURL != "" {
		t.Fatalf("expected audio cleared after delete: %+v", afterDel.Slots[0].Lines[0])
	}
	if _, err := loader.ResolveVoicePackAudio(ctx, packID, "greet_01"); !errors.Is(err, ErrVoiceAudioMissing) {
		t.Fatalf("expected ErrVoiceAudioMissing after delete, got %v", err)
	}
}

func TestVoicePackExportImportRoundTrip(t *testing.T) {
	ctx := context.Background()
	loader, _ := setupVoicePackTestLoader(t)
	srcPackID := "local-voice-unit"

	// Populate source pack with scripts and audio, then export to zip and import into a new pack.
	if _, err := loader.SaveVoicePackScripts(ctx, srcPackID, protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{
			{
				Slot:  "poke",
				Label: "戳一戳",
				Lines: []protocol.VoicePackLineInput{
					{ID: "poke_01", Text: "别戳啦", BubbleText: "唔！", SpeakerSlot: "voice_lively"},
				},
			},
		},
	}); err != nil {
		t.Fatalf("SaveVoicePackScripts: %v", err)
	}
	wavBytes := makeTestWAVBytes(24000, 12000)
	if _, err := loader.SaveVoicePackLineAudio(ctx, srcPackID, "poke_01", wavBytes, "poke.wav"); err != nil {
		t.Fatalf("SaveVoicePackLineAudio: %v", err)
	}

	zipPath := filepath.Join(t.TempDir(), "export.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create export zip: %v", err)
	}
	if err := loader.ExportPackZip(ctx, srcPackID, zf); err != nil {
		_ = zf.Close()
		t.Fatalf("ExportPackZip failed: %v", err)
	}
	_ = zf.Close()

	if _, err := loader.ImportPackZip(ctx, zipPath, "local-imported-vp"); err != nil {
		t.Fatalf("ImportPackZip with voice-pack failed: %v", err)
	}
	importedVP, err := loader.GetVoicePack(ctx, "local-imported-vp", false)
	if err != nil {
		t.Fatalf("GetVoicePack on imported pack failed: %v", err)
	}
	if len(importedVP.Slots) != 1 || len(importedVP.Slots[0].Lines) != 1 || !importedVP.Slots[0].Lines[0].AudioReady || importedVP.Slots[0].Lines[0].SampleRate != 24000 {
		t.Fatalf("expected voice-pack preserved across export/import, got %+v", importedVP)
	}

}

func TestVoicePackSecurityMagicTraversalAndSymlinkRejection(t *testing.T) {
	ctx := context.Background()
	loader, packsDir := setupVoicePackTestLoader(t)
	packID := "local-voice-unit"

	if _, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{
			{
				Slot:  "idle",
				Label: "待机",
				Lines: []protocol.VoicePackLineInput{
					{ID: "idle_01", Text: "测试台词"},
				},
			},
		},
	}); err != nil {
		t.Fatalf("seed script failed: %v", err)
	}

	// Forged audio magic, weakened headers, and extension mismatches must fail closed.
	if _, err := loader.SaveVoicePackLineAudio(ctx, packID, "idle_01", []byte("plain text not audio"), "fake.wav"); !errors.Is(err, ErrInvalidMedia) {
		t.Fatalf("expected ErrInvalidMedia for forged wav, got %v", err)
	}
	if _, err := loader.SaveVoicePackLineAudio(ctx, packID, "idle_01", []byte("RIFF\x10\x00\x00\x00WAVEbad"), "broken.wav"); !errors.Is(err, ErrInvalidMedia) {
		t.Fatalf("expected ErrInvalidMedia for truncated wav, got %v", err)
	}
	// Fake ID3 header with only zeros (no valid MPEG frame) must be rejected.
	fakeID3 := append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), make([]byte, 32)...)
	if _, err := loader.SaveVoicePackLineAudio(ctx, packID, "idle_01", fakeID3, "fake.mp3"); !errors.Is(err, ErrInvalidMedia) {
		t.Fatalf("expected ErrInvalidMedia for fake ID3 without MPEG frame, got %v", err)
	}
	// Truncated OGG header (<27 bytes) or invalid version byte must be rejected.
	if _, err := loader.SaveVoicePackLineAudio(ctx, packID, "idle_01", []byte("OggS\x00short"), "short.ogg"); !errors.Is(err, ErrInvalidMedia) {
		t.Fatalf("expected ErrInvalidMedia for short ogg, got %v", err)
	}
	badVerOGG := makeValidOGGBytes()
	badVerOGG[4] = 0x01
	if _, err := loader.SaveVoicePackLineAudio(ctx, packID, "idle_01", badVerOGG, "badver.ogg"); !errors.Is(err, ErrInvalidMedia) {
		t.Fatalf("expected ErrInvalidMedia for ogg with non-zero version, got %v", err)
	}
	mp3Bytes := makeValidMP3Bytes()
	if _, err := loader.SaveVoicePackLineAudio(ctx, packID, "idle_01", mp3Bytes, "wrong_ext.wav"); !errors.Is(err, ErrInvalidMedia) {
		t.Fatalf("expected ErrInvalidMedia for mp3 masquerading as wav, got %v", err)
	}

	// Duplicate global lineID across different slots must be rejected.
	if _, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{
			{Slot: "slot_a", Label: "A", Lines: []protocol.VoicePackLineInput{{ID: "dup_id", Text: "1"}}},
			{Slot: "slot_b", Label: "B", Lines: []protocol.VoicePackLineInput{{ID: "dup_id", Text: "2"}}},
		},
	}); !errors.Is(err, ErrInvalidVoicePack) {
		t.Fatalf("expected ErrInvalidVoicePack for duplicate lineID, got %v", err)
	}

	// Path traversal in lineID must be rejected.
	if _, err := loader.ResolveVoicePackAudio(ctx, packID, "../manifest"); !errors.Is(err, ErrInvalidVoicePack) {
		t.Fatalf("expected ErrInvalidVoicePack for traversal lineID, got %v", err)
	}

	// Tampered scripts.json pointing audioFilename outside audio dir must be rejected.
	tampered := voicePackScriptsFile{
		Version:    1,
		VersionTag: "v1",
		Slots: []voicePackSlotRecord{
			{
				Slot:  "idle",
				Label: "待机",
				Lines: []voicePackLineRecord{
					{ID: "idle_01", Text: "x", AudioFilename: "../../manifest.json"},
				},
			},
		},
	}
	if err := writeVoicePackScriptsAtomic(filepath.Join(packsDir, packID, voicePackDirName), tampered); err != nil {
		t.Fatalf("write tampered scripts: %v", err)
	}
	if _, err := loader.ResolveVoicePackAudio(ctx, packID, "idle_01"); !errors.Is(err, ErrVoiceAudioMissing) {
		t.Fatalf("expected tampered traversal audioFilename to fail closed, got %v", err)
	}

	t.Run("symlink_escape", func(t *testing.T) {
		outsideWav := filepath.Join(t.TempDir(), "secret.wav")
		if err := os.WriteFile(outsideWav, makeTestWAVBytes(16000, 8000), 0o644); err != nil {
			t.Fatalf("write outside wav: %v", err)
		}
		audioDir := filepath.Join(packsDir, packID, voicePackDirName, voicePackAudioDirName)
		if err := os.MkdirAll(audioDir, 0o755); err != nil {
			t.Fatalf("mkdir audioDir: %v", err)
		}
		linkPath := filepath.Join(audioDir, "idle_01.wav")
		if symErr := os.Symlink(outsideWav, linkPath); symErr != nil {
			t.Skipf("symlink creation unavailable in this environment: %v", symErr)
		}
		tampered.Slots[0].Lines[0].AudioFilename = "idle_01.wav"
		if err := writeVoicePackScriptsAtomic(filepath.Join(packsDir, packID, voicePackDirName), tampered); err != nil {
			t.Fatalf("write symlink scripts: %v", err)
		}
		if _, err := loader.ResolveVoicePackAudio(ctx, packID, "idle_01"); !errors.Is(err, ErrVoiceAudioMissing) {
			t.Fatalf("expected symlink audio escape to fail closed, got %v", err)
		}
	})
}

func TestVoicePackGroupsCRUDPreserveAudioAndZipRoundTrip(t *testing.T) {
	ctx := context.Background()
	loader, _ := setupVoicePackTestLoader(t)
	packID := "local-voice-unit"

	// 1. Create groups including an empty group + a slot attached to multiple groups + an ungrouped slot.
	saved, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Groups: []protocol.VoicePackGroup{
			{ID: "daily", Label: "日常互动"},
			{ID: "minigame", Label: "小游戏陪玩"},
			{ID: "empty_future", Label: "预留空分组"},
		},
		Slots: []protocol.VoicePackSlotInput{
			{
				Slot:     "happy",
				Label:    "开心高兴",
				GroupIDs: []string{"daily", "minigame", "daily"}, // duplicate should dedupe
				Lines: []protocol.VoicePackLineInput{
					{ID: "happy_01", Text: "好厉害呀，继续加油！", BubbleText: "好厉害呀！", SpeakerSlot: "voice_lively"},
				},
			},
			{
				Slot:  "solo",
				Label: "未归类台词",
				Lines: []protocol.VoicePackLineInput{
					{ID: "solo_01", Text: "今天天气真不错。", BubbleText: "天气真好", SpeakerSlot: "voice_calm"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveVoicePackScripts with groups failed: %v", err)
	}
	if len(saved.Groups) != 3 || saved.Groups[2].ID != "empty_future" {
		t.Fatalf("expected 3 groups including empty group, got %+v", saved.Groups)
	}
	if len(saved.Slots[0].GroupIDs) != 2 || saved.Slots[0].GroupIDs[0] != "daily" || saved.Slots[0].GroupIDs[1] != "minigame" {
		t.Fatalf("expected deduplicated multi-group membership, got %+v", saved.Slots[0].GroupIDs)
	}
	if len(saved.Slots[1].GroupIDs) != 0 {
		t.Fatalf("expected ungrouped slot to have empty groupIds, got %+v", saved.Slots[1].GroupIDs)
	}

	// 2. Upload audio, then rename group & change slot group membership -> audio must stay intact.
	wavBytes := makeTestWAVBytes(24000, 12000)
	if _, err := loader.SaveVoicePackLineAudio(ctx, packID, "happy_01", wavBytes, "happy.wav"); err != nil {
		t.Fatalf("SaveVoicePackLineAudio failed: %v", err)
	}
	afterRegroup, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Groups: []protocol.VoicePackGroup{
			{ID: "daily", Label: "日常互动·改名"},
			{ID: "minigame", Label: "雷霆小游戏"},
		},
		Slots: []protocol.VoicePackSlotInput{
			{
				Slot:     "happy",
				Label:    "开心高兴",
				GroupIDs: []string{"minigame"},
				Lines: []protocol.VoicePackLineInput{
					{ID: "happy_01", Text: "好厉害呀，继续加油！", BubbleText: "好厉害呀！", SpeakerSlot: "voice_lively"},
				},
			},
			{
				Slot:  "solo",
				Label: "未归类台词",
				Lines: []protocol.VoicePackLineInput{
					{ID: "solo_01", Text: "今天天气真不错。", BubbleText: "天气真好", SpeakerSlot: "voice_calm"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveVoicePackScripts regroup failed: %v", err)
	}
	if !afterRegroup.Slots[0].Lines[0].AudioReady || afterRegroup.Slots[0].Lines[0].SampleRate != 24000 {
		t.Fatalf("expected audio preserved after changing groups, got %+v", afterRegroup.Slots[0].Lines[0])
	}
	if afterRegroup.Groups[1].Label != "雷霆小游戏" || len(afterRegroup.Slots[0].GroupIDs) != 1 || afterRegroup.Slots[0].GroupIDs[0] != "minigame" {
		t.Fatalf("unexpected regrouped view: %+v", afterRegroup)
	}

	// 3. Export pack ZIP & re-import into a new pack ID -> groups & groupIds must round-trip cleanly.
	zipPath := filepath.Join(t.TempDir(), "voice-groups-export.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create export zip: %v", err)
	}
	if err := loader.ExportPackZip(ctx, packID, zf); err != nil {
		_ = zf.Close()
		t.Fatalf("ExportPackZip failed: %v", err)
	}
	_ = zf.Close()
	importedPack, err := loader.ImportPackZip(ctx, zipPath, "local-voice-reimport")
	if err != nil {
		t.Fatalf("ImportPackZip failed: %v", err)
	}
	importedVP, err := loader.GetVoicePack(ctx, importedPack.ID, false)
	if err != nil {
		t.Fatalf("GetVoicePack(reimport) failed: %v", err)
	}
	if len(importedVP.Groups) != 2 || importedVP.Groups[0].Label != "日常互动·改名" || importedVP.Groups[1].ID != "minigame" {
		t.Fatalf("expected exported/imported groups preserved, got %+v", importedVP.Groups)
	}
	if len(importedVP.Slots[0].GroupIDs) != 1 || importedVP.Slots[0].GroupIDs[0] != "minigame" || !importedVP.Slots[0].Lines[0].AudioReady {
		t.Fatalf("expected slot groupIds & audio preserved on import, got %+v", importedVP.Slots[0])
	}

	// 4. Validation boundaries: reserved ID, dangling group reference, empty/overlong label, >8 groups per slot.
	if _, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Groups: []protocol.VoicePackGroup{{ID: "all", Label: "非法保留名"}},
		Slots:  nil,
	}); !errors.Is(err, ErrInvalidVoicePack) {
		t.Fatalf("expected ErrInvalidVoicePack for reserved group id 'all', got %v", err)
	}
	if _, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Groups: []protocol.VoicePackGroup{{ID: "daily", Label: "日常"}},
		Slots: []protocol.VoicePackSlotInput{
			{
				Slot:     "happy",
				Label:    "开心",
				GroupIDs: []string{"nonexistent"},
				Lines:    []protocol.VoicePackLineInput{{ID: "h1", Text: "你好"}},
			},
		},
	}); !errors.Is(err, ErrInvalidVoicePack) {
		t.Fatalf("expected ErrInvalidVoicePack for dangling groupId, got %v", err)
	}
	if _, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Groups: []protocol.VoicePackGroup{{ID: "daily", Label: strings.Repeat("长", maxVoicePackGroupLabelRunes+1)}},
		Slots:  nil,
	}); !errors.Is(err, ErrInvalidVoicePack) {
		t.Fatalf("expected ErrInvalidVoicePack for overlong group label, got %v", err)
	}
	nineGroups := make([]protocol.VoicePackGroup, 9)
	nineIDs := make([]string, 9)
	for i := 0; i < 9; i++ {
		gid := "grp_" + string(rune('a'+i))
		nineGroups[i] = protocol.VoicePackGroup{ID: gid, Label: "分组" + string(rune('A'+i))}
		nineIDs[i] = gid
	}
	if _, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Groups: nineGroups,
		Slots: []protocol.VoicePackSlotInput{
			{
				Slot:     "happy",
				Label:    "开心",
				GroupIDs: nineIDs,
				Lines:    []protocol.VoicePackLineInput{{ID: "h1", Text: "你好"}},
			},
		},
	}); !errors.Is(err, ErrInvalidVoicePack) {
		t.Fatalf("expected ErrInvalidVoicePack when slot exceeds 8 groups, got %v", err)
	}

	// 5. Additional boundaries: Windows reserved device names, duplicate group IDs (case-insensitive), >32 groups.
	for _, badID := range []string{"con", "nul", "com1", "lpt9", "ungrouped"} {
		if _, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
			Groups: []protocol.VoicePackGroup{{ID: badID, Label: "非法"}},
		}); !errors.Is(err, ErrInvalidVoicePack) {
			t.Fatalf("expected ErrInvalidVoicePack for forbidden group id %q, got %v", badID, err)
		}
	}
	if _, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Groups: []protocol.VoicePackGroup{
			{ID: "daily", Label: "一"},
			{ID: "daily", Label: "二"},
		},
	}); !errors.Is(err, ErrInvalidVoicePack) {
		t.Fatalf("expected ErrInvalidVoicePack for duplicate group id, got %v", err)
	}
	tooManyGroups := make([]protocol.VoicePackGroup, maxVoicePackGroups+1)
	for i := range tooManyGroups {
		tooManyGroups[i] = protocol.VoicePackGroup{ID: fmt.Sprintf("grp_%02d", i), Label: fmt.Sprintf("组%d", i)}
	}
	if _, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Groups: tooManyGroups,
	}); !errors.Is(err, ErrInvalidVoicePack) {
		t.Fatalf("expected ErrInvalidVoicePack for >32 groups, got %v", err)
	}

	// 6. Explicit empty groups [] must persist as non-nil empty slice (not collapse to legacy nil) and survive ZIP round-trip.
	cleared, err := loader.SaveVoicePackScripts(ctx, packID, protocol.UpdateVoicePackRequest{
		Groups: []protocol.VoicePackGroup{},
		Slots: []protocol.VoicePackSlotInput{
			{
				Slot:  "poke",
				Label: "戳一戳",
				Lines: []protocol.VoicePackLineInput{{ID: "poke_01", Text: "别戳啦"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveVoicePackScripts explicit empty groups failed: %v", err)
	}
	if cleared.Groups == nil || len(cleared.Groups) != 0 {
		t.Fatalf("expected non-nil empty groups slice after explicit clear, got %#v", cleared.Groups)
	}
	reloadedCleared, err := loader.GetVoicePack(ctx, packID, false)
	if err != nil {
		t.Fatalf("GetVoicePack after explicit clear failed: %v", err)
	}
	if reloadedCleared.Groups == nil || len(reloadedCleared.Groups) != 0 {
		t.Fatalf("expected reloaded cleared groups to stay non-nil empty slice, got %#v", reloadedCleared.Groups)
	}
	emptyZipPath := filepath.Join(t.TempDir(), "voice-groups-empty.zip")
	ezf, err := os.Create(emptyZipPath)
	if err != nil {
		t.Fatalf("create empty-groups export zip: %v", err)
	}
	if err := loader.ExportPackZip(ctx, packID, ezf); err != nil {
		_ = ezf.Close()
		t.Fatalf("ExportPackZip(empty groups) failed: %v", err)
	}
	_ = ezf.Close()
	reimportedEmpty, err := loader.ImportPackZip(ctx, emptyZipPath, "local-voice-empty-reimport")
	if err != nil {
		t.Fatalf("ImportPackZip(empty groups) failed: %v", err)
	}
	reimportedEmptyVP, err := loader.GetVoicePack(ctx, reimportedEmpty.ID, false)
	if err != nil {
		t.Fatalf("GetVoicePack(empty reimport) failed: %v", err)
	}
	if reimportedEmptyVP.Groups == nil || len(reimportedEmptyVP.Groups) != 0 {
		t.Fatalf("expected empty groups [] to survive zip round-trip, got %#v", reimportedEmptyVP.Groups)
	}

	// 7. Malformed ZIP with dangling/invalid group reference must be rejected fail-closed with ErrUnsafeArchive.
	badZipPath := filepath.Join(t.TempDir(), "voice-groups-bad.zip")
	bzf, err := os.Create(badZipPath)
	if err != nil {
		t.Fatalf("create bad zip: %v", err)
	}
	zw := zip.NewWriter(bzf)
	manifestRaw, err := os.ReadFile(filepath.Join(loader.packsDir, packID, "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	mw, _ := zw.Create("manifest.json")
	_, _ = mw.Write(manifestRaw)
	sw, _ := zw.Create("voice-pack/scripts.json")
	_, _ = sw.Write([]byte(`{"version":1,"versionTag":"bad","groups":[{"id":"con","label":"非法"}],"slots":[]}`))
	_ = zw.Close()
	_ = bzf.Close()
	if _, err := loader.ImportPackZip(ctx, badZipPath, "local-voice-bad-import"); !errors.Is(err, ErrUnsafeArchive) {
		t.Fatalf("expected ErrUnsafeArchive for zip with invalid group id 'con', got %v", err)
	}
}
