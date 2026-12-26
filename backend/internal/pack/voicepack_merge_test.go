package pack

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"muxiaokui-companion/internal/protocol"
)

func makePackTestWAV(amplitude int16) []byte {
	sampleRate := 24000
	numSamples := 2400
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
		if i%20 >= 10 {
			val = -amplitude
		}
		binary.LittleEndian.PutUint16(buf[44+i*2:46+i*2], uint16(val))
	}
	return buf
}

func seedPackDir(t *testing.T, packsDir, id, name string) {
	t.Helper()
	dir := filepath.Join(packsDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"` + id + `","name":"` + name + `","version":"0.1.0","description":"测试语音包","voice":{"refAudio":"ref.wav","refText":"你好呀，我是测试音色"}}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ref.wav"), makePackTestWAV(2400), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeSourceVoicePack(t *testing.T, root string, scripts voicePackScriptsFile, audio map[string][]byte) {
	t.Helper()
	vpDir := filepath.Join(root, voicePackDirName)
	audioDir := filepath.Join(vpDir, voicePackAudioDirName)
	if err := os.MkdirAll(audioDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "manifest.json"), []byte(`{"id":"local-vp","name":"测试语音包"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(scripts, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vpDir, voicePackScriptsFilename), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	for name, data := range audio {
		if err := os.WriteFile(filepath.Join(audioDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMergeVoicePackFromDirIncremental(t *testing.T) {
	ctx := context.Background()
	packsDir := t.TempDir()
	loader := NewLoader(packsDir, nil)
	seedPackDir(t, packsDir, "local-vp", "测试语音包")

	if _, err := loader.SaveVoicePackScripts(ctx, "local-vp", protocol.UpdateVoicePackRequest{
		Groups: []protocol.VoicePackGroup{{ID: "g_base", Label: "基础"}},
		Slots: []protocol.VoicePackSlotInput{{
			Slot:     "slot_a",
			Label:    "场景A",
			GroupIDs: []string{"g_base"},
			Lines: []protocol.VoicePackLineInput{
				{ID: "a_old", Text: "旧台词", BubbleText: "旧泡", SpeakerSlot: "speaker"},
				{ID: "a_keep", Text: "保留台词"},
			},
		}},
	}); err != nil {
		t.Fatalf("seed scripts: %v", err)
	}
	if _, err := loader.SaveVoicePackLineAudio(ctx, "local-vp", "a_keep", makePackTestWAV(3000), "keep.wav"); err != nil {
		t.Fatalf("seed line audio: %v", err)
	}

	srcRoot := t.TempDir()
	srcScripts := voicePackScriptsFile{
		Version:    1,
		VersionTag: "source-tag-ignored",
		UpdatedAt:  "2020-01-01T00:00:00Z",
		Groups: []voicePackGroupRecord{
			{ID: "g_base", Label: "基础"},
			{ID: "g_new", Label: "新分组"},
		},
		Slots: []voicePackSlotRecord{
			{
				Slot:     "slot_a",
				Label:    "场景A改名",
				GroupIDs: []string{"g_base", "g_new"},
				Lines: []voicePackLineRecord{
					{ID: "a_old", Text: "新台词", BubbleText: "新泡", SpeakerSlot: "speaker"},
					{ID: "a_keep", Text: "保留台词", AudioFilename: "keep.wav"},
					{ID: "a_new", Text: "新增台词", AudioFilename: "new.wav"},
				},
			},
			{
				Slot:  "slot_b",
				Label: "场景B",
				Lines: []voicePackLineRecord{{ID: "b_new", Text: "未选中台词", AudioFilename: "b.wav"}},
			},
			{
				Slot:  "slot_c",
				Label: "场景C",
				Lines: []voicePackLineRecord{{ID: "c_new", Text: "自动建槽台词", AudioFilename: "c.wav"}},
			},
		},
	}
	writeSourceVoicePack(t, srcRoot, srcScripts, map[string][]byte{
		"keep.wav": makePackTestWAV(3000),
		"new.wav":  makePackTestWAV(4000),
		"b.wav":    makePackTestWAV(5000),
		"c.wav":    makePackTestWAV(6000),
	})

	summary, err := loader.MergeVoicePackFromDir(ctx, "local-vp", srcRoot, protocol.BundleSelection{
		VoiceGroups: []string{"g_new"},
		VoiceSlots:  []string{"slot_a"},
		VoiceLines:  []string{"slot_a/a_new", "slot_c/c_new", "slot_a/a_missing"},
	})
	if err != nil {
		t.Fatalf("MergeVoicePackFromDir: %v", err)
	}
	if !reflect.DeepEqual(summary.VoiceGroups, []string{"g_new"}) {
		t.Fatalf("unexpected applied groups: %v", summary.VoiceGroups)
	}
	if !reflect.DeepEqual(summary.VoiceSlots, []string{"slot_a", "slot_c"}) {
		t.Fatalf("unexpected applied slots: %v", summary.VoiceSlots)
	}
	if !reflect.DeepEqual(summary.VoiceLines, []string{"slot_a/a_new", "slot_c/c_new"}) {
		t.Fatalf("unexpected applied lines: %v", summary.VoiceLines)
	}

	view, err := loader.GetVoicePack(ctx, "local-vp", false)
	if err != nil {
		t.Fatalf("GetVoicePack: %v", err)
	}
	groupLabels := map[string]string{}
	for _, g := range view.Groups {
		groupLabels[g.ID] = g.Label
	}
	if groupLabels["g_base"] != "基础" || groupLabels["g_new"] != "新分组" {
		t.Fatalf("groups not merged as expected: %+v", view.Groups)
	}
	slotByName := map[string]protocol.VoicePackSlotView{}
	for _, sl := range view.Slots {
		slotByName[sl.Slot] = sl
	}
	if _, exists := slotByName["slot_b"]; exists {
		t.Fatalf("unselected new slot_b must not be created")
	}
	slotA, ok := slotByName["slot_a"]
	if !ok {
		t.Fatalf("slot_a missing after merge")
	}
	if slotA.Label != "场景A改名" || len(slotA.GroupIDs) != 2 {
		t.Fatalf("slot_a meta should be updated, got label=%q groups=%v", slotA.Label, slotA.GroupIDs)
	}
	lineByID := map[string]protocol.VoicePackLineView{}
	for _, ln := range slotA.Lines {
		lineByID[ln.ID] = ln
	}
	if lineByID["a_old"].Text != "旧台词" || lineByID["a_old"].BubbleText != "旧泡" {
		t.Fatalf("unselected a_old must stay unchanged, got %+v", lineByID["a_old"])
	}
	if lineByID["a_new"].Text != "新增台词" || !lineByID["a_new"].AudioReady {
		t.Fatalf("selected a_new should be added with audio, got %+v", lineByID["a_new"])
	}
	if !lineByID["a_keep"].AudioReady {
		t.Fatalf("a_keep audio must be updated from source, got %+v", lineByID["a_keep"])
	}
	slotC, ok := slotByName["slot_c"]
	if !ok || slotC.Label != "场景C" || len(slotC.Lines) != 1 || slotC.Lines[0].ID != "c_new" || !slotC.Lines[0].AudioReady {
		t.Fatalf("slot_c should be auto-created with selected line, got %+v", slotC)
	}

	// Audio files use fresh versioned filenames and old revisions are cleaned up.
	audioDir := filepath.Join(packsDir, "local-vp", voicePackDirName, voicePackAudioDirName)
	audioEntries, err := os.ReadDir(audioDir)
	if err != nil {
		t.Fatalf("read audio dir: %v", err)
	}
	names := make([]string, 0, len(audioEntries))
	for _, e := range audioEntries {
		names = append(names, e.Name())
	}
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, "a_keep.") || !strings.Contains(joined, "a_new.") || !strings.Contains(joined, "c_new.") {
		t.Fatalf("expected versioned audio files for a_keep/a_new/c_new, got %v", names)
	}
	if strings.Contains(joined, "b_new.") {
		t.Fatalf("unselected b_new audio must not be written, got %v", names)
	}

	// Second merge: changed text + new audio for a_keep replaces the audio revision and text.
	srcRoot2 := t.TempDir()
	writeSourceVoicePack(t, srcRoot2, voicePackScriptsFile{
		Version: 1,
		Slots: []voicePackSlotRecord{{
			Slot:  "slot_a",
			Label: "场景A改名",
			Lines: []voicePackLineRecord{{ID: "a_keep", Text: "保留台词改", AudioFilename: "keep2.wav"}},
		}},
	}, map[string][]byte{"keep2.wav": makePackTestWAV(3500)})
	if _, err := loader.MergeVoicePackFromDir(ctx, "local-vp", srcRoot2, protocol.BundleSelection{VoiceLines: []string{"slot_a/a_keep"}}); err != nil {
		t.Fatalf("second merge: %v", err)
	}
	view2, err := loader.GetVoicePack(ctx, "local-vp", false)
	if err != nil {
		t.Fatalf("GetVoicePack after second merge: %v", err)
	}
	var keepLine protocol.VoicePackLineView
	for _, sl := range view2.Slots {
		if sl.Slot == "slot_a" {
			for _, ln := range sl.Lines {
				if ln.ID == "a_keep" {
					keepLine = ln
				}
			}
		}
	}
	if keepLine.Text != "保留台词改" || !keepLine.AudioReady {
		t.Fatalf("a_keep should be updated with new text+audio, got %+v", keepLine)
	}
	audioEntries2, _ := os.ReadDir(audioDir)
	keepCount := 0
	for _, e := range audioEntries2 {
		if strings.HasPrefix(e.Name(), "a_keep.") {
			keepCount++
		}
	}
	if keepCount != 1 {
		t.Fatalf("expected exactly 1 audio revision for a_keep after replacement, got %d", keepCount)
	}

	// Empty selection is a no-op.
	before, _ := os.ReadFile(filepath.Join(packsDir, "local-vp", voicePackDirName, voicePackScriptsFilename))
	emptySum, err := loader.MergeVoicePackFromDir(ctx, "local-vp", srcRoot2, protocol.BundleSelection{})
	if err != nil || len(emptySum.VoiceGroups)+len(emptySum.VoiceSlots)+len(emptySum.VoiceLines) != 0 {
		t.Fatalf("empty selection should be no-op: sum=%+v err=%v", emptySum, err)
	}
	after, _ := os.ReadFile(filepath.Join(packsDir, "local-vp", voicePackDirName, voicePackScriptsFilename))
	if string(before) != string(after) {
		t.Fatalf("empty selection must not rewrite scripts.json")
	}
}

func TestVoicePackSnapshotEqualityAndErrors(t *testing.T) {
	ctx := context.Background()
	packsDir := t.TempDir()
	loader := NewLoader(packsDir, nil)
	seedPackDir(t, packsDir, "local-vp", "测试语音包")
	if _, err := loader.SaveVoicePackScripts(ctx, "local-vp", protocol.UpdateVoicePackRequest{
		Groups: []protocol.VoicePackGroup{{ID: "g1", Label: "分组一"}},
		Slots:  []protocol.VoicePackSlotInput{{Slot: "s1", Label: "槽一", GroupIDs: []string{"g1"}, Lines: []protocol.VoicePackLineInput{{ID: "l1", Text: "你好"}, {ID: "l2", Text: "再见"}}}},
	}); err != nil {
		t.Fatalf("seed scripts: %v", err)
	}
	if _, err := loader.SaveVoicePackLineAudio(ctx, "local-vp", "l1", makePackTestWAV(2500), "l1.wav"); err != nil {
		t.Fatalf("seed audio: %v", err)
	}
	localSnap, err := loader.VoicePackSnapshotForPack(ctx, "local-vp")
	if err != nil {
		t.Fatalf("VoicePackSnapshotForPack: %v", err)
	}

	// A sister copy with different machine-local timestamps/version tags must snap to the same content.
	packRoot := filepath.Join(packsDir, "local-vp")
	rawScripts, err := os.ReadFile(filepath.Join(packRoot, voicePackDirName, voicePackScriptsFilename))
	if err != nil {
		t.Fatal(err)
	}
	var scripts voicePackScriptsFile
	if err := json.Unmarshal(rawScripts, &scripts); err != nil {
		t.Fatal(err)
	}
	origAudioFilename := scripts.Slots[0].Lines[0].AudioFilename
	audioBytes, err := os.ReadFile(filepath.Join(packRoot, voicePackDirName, voicePackAudioDirName, origAudioFilename))
	if err != nil {
		t.Fatalf("read seeded audio: %v", err)
	}
	scripts.VersionTag = "other-machine-tag"
	scripts.UpdatedAt = "1999-01-01T00:00:00Z"
	for i := range scripts.Slots {
		for j := range scripts.Slots[i].Lines {
			scripts.Slots[i].Lines[j].VersionTag = "other-machine-line-tag"
			scripts.Slots[i].Lines[j].UpdatedAt = "1999-01-01T00:00:00Z"
		}
	}
	srcRoot := t.TempDir()
	writeSourceVoicePack(t, srcRoot, scripts, map[string][]byte{scripts.Slots[0].Lines[0].AudioFilename: audioBytes})
	srcSnap, err := ReadVoicePackSnapshotFromDir(srcRoot)
	if err != nil {
		t.Fatalf("ReadVoicePackSnapshotFromDir: %v", err)
	}
	if !reflect.DeepEqual(localSnap, srcSnap) {
		t.Fatalf("snapshots with identical content must be equal:\nlocal=%+v\nsrc=%+v", localSnap, srcSnap)
	}

	// Changing audio bytes changes the line content hash.
	writeSourceVoicePack(t, srcRoot, scripts, map[string][]byte{scripts.Slots[0].Lines[0].AudioFilename: makePackTestWAV(1500)})
	changedSnap, err := ReadVoicePackSnapshotFromDir(srcRoot)
	if err != nil {
		t.Fatalf("re-read snapshot: %v", err)
	}
	if reflect.DeepEqual(localSnap, changedSnap) {
		t.Fatalf("snapshot must differ when audio bytes change")
	}

	// Invalid audio magic fails closed both on snapshot and on merge.
	writeSourceVoicePack(t, srcRoot, scripts, map[string][]byte{scripts.Slots[0].Lines[0].AudioFilename: []byte("not-a-wav")})
	if _, err := ReadVoicePackSnapshotFromDir(srcRoot); !errors.Is(err, ErrInvalidVoicePack) {
		t.Fatalf("expected ErrInvalidVoicePack on invalid audio, got %v", err)
	}
	if _, err := loader.MergeVoicePackFromDir(ctx, "local-vp", srcRoot, protocol.BundleSelection{VoiceLines: []string{"s1/l1"}}); !errors.Is(err, ErrInvalidVoicePack) {
		t.Fatalf("expected ErrInvalidVoicePack on merge with invalid audio, got %v", err)
	}

	// Merging fails cleanly for missing valid packs and rejects invalid pack IDs.
	if _, err := loader.MergeVoicePackFromDir(ctx, "demo", srcRoot, protocol.BundleSelection{VoiceLines: []string{"s1/l1"}}); !errors.Is(err, ErrPackNotFound) {
		t.Fatalf("expected ErrPackNotFound for missing valid pack, got %v", err)
	}
	for _, badID := range []string{"Demo", "con", "-bad"} {
		if _, err := loader.MergeVoicePackFromDir(ctx, badID, srcRoot, protocol.BundleSelection{VoiceLines: []string{"s1/l1"}}); !errors.Is(err, ErrInvalidPackID) {
			t.Fatalf("expected ErrInvalidPackID for %q, got %v", badID, err)
		}
	}
}
