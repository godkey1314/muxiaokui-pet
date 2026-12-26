package minigame

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func zipEntryNames(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	out := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		rc, oErr := f.Open()
		if oErr != nil {
			t.Fatalf("open zip entry %s: %v", f.Name, oErr)
		}
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(rc)
		_ = rc.Close()
		out[f.Name] = buf.Bytes()
	}
	return out
}

func TestExportGameZipInspectAndFingerprint(t *testing.T) {
	ctx := context.Background()
	mgr, gamesDir := setupTestManager(t)

	tplZip, err := BuildTemplateZip()
	if err != nil {
		t.Fatalf("BuildTemplateZip: %v", err)
	}
	if _, err := mgr.ImportZip(ctx, bytes.NewReader(tplZip), int64(len(tplZip)), "local-demo-game", "local-kui", false); err != nil {
		t.Fatalf("ImportZip: %v", err)
	}

	// Fingerprint is content-based: touching mtime must not change it, editing bytes must.
	gameDir := filepath.Join(gamesDir, "local-demo-game")
	fp1, err := FingerprintGameDir(gameDir)
	if err != nil || fp1 == "" {
		t.Fatalf("FingerprintGameDir: fp=%q err=%v", fp1, err)
	}
	manifest, localFP, exists, err := mgr.DescribeLocalGame(ctx, "local-demo-game")
	if err != nil || !exists || manifest.ID != "local-demo-game" || localFP != fp1 {
		t.Fatalf("DescribeLocalGame mismatch: manifest=%+v fp=%q exists=%v err=%v", manifest, localFP, exists, err)
	}
	later := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(filepath.Join(gameDir, "index.html"), later, later); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	fpAfterTouch, err := FingerprintGameDir(gameDir)
	if err != nil || fpAfterTouch != fp1 {
		t.Fatalf("fingerprint must ignore mtime: before=%q after=%q err=%v", fp1, fpAfterTouch, err)
	}

	// InspectGameDir validates the extracted package dir and yields the same fingerprint.
	inspected, inspectFP, err := InspectGameDir(gameDir)
	if err != nil || inspected.ID != "local-demo-game" || inspectFP != fp1 {
		t.Fatalf("InspectGameDir mismatch: %+v fp=%q err=%v", inspected, inspectFP, err)
	}
	if _, _, err := InspectGameDir(t.TempDir()); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("expected ErrInvalidManifest for dir without game.json, got %v", err)
	}
	if err := ValidateGameDirFiles(gameDir); err != nil {
		t.Fatalf("ValidateGameDirFiles on valid template: %v", err)
	}
	badFile := filepath.Join(gameDir, "evil.svg")
	if err := os.WriteFile(badFile, []byte("<svg/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateGameDirFiles(gameDir); !errors.Is(err, ErrInvalidArchive) {
		t.Fatalf("expected ErrInvalidArchive for disallowed svg file, got %v", err)
	}
	if err := os.Remove(badFile); err != nil {
		t.Fatal(err)
	}
	tooManyDir := t.TempDir()
	for i := 0; i <= MaxImportZipFiles; i++ {
		if err := os.WriteFile(filepath.Join(tooManyDir, fmt.Sprintf("f_%04d.js", i)), []byte("1"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := ValidateGameDirFiles(tooManyDir); !errors.Is(err, ErrArchiveTooLarge) {
		t.Fatalf("expected ErrArchiveTooLarge when dir exceeds MaxImportZipFiles, got %v", err)
	}
	if _, _, exists, err := mgr.DescribeLocalGame(ctx, "local-missing-game"); err != nil || exists {
		t.Fatalf("expected missing game to report exists=false, got exists=%v err=%v", exists, err)
	}

	// Standalone export: game.json sits at zip root, .overrides is excluded.
	if _, err := mgr.SetTextOverrides(ctx, "local-demo-game", "local-kui", map[string]string{"title": "秘密标题"}); err != nil {
		t.Fatalf("SetTextOverrides: %v", err)
	}
	exported, err := mgr.ExportGameZip(ctx, "local-demo-game")
	if err != nil {
		t.Fatalf("ExportGameZip: %v", err)
	}
	entries := zipEntryNames(t, exported)
	if _, ok := entries["game.json"]; !ok {
		t.Fatalf("exported zip missing root game.json: %v", entries)
	}
	for name := range entries {
		if len(name) >= 10 && name[:10] == ".overrides" {
			t.Fatalf("exported zip must not contain .overrides entries: %s", name)
		}
		if len(name) >= 5 && name[:5] == "sdk/" {
			t.Fatalf("unexpected sdk dir in export: %s", name)
		}
	}
	expectedFiles, err := listGameFiles(gameDir)
	if err != nil || len(entries) != len(expectedFiles) {
		t.Fatalf("export entries %d != dir files %d (err=%v)", len(entries), len(expectedFiles), err)
	}

	// Layer writer prefixes every entry for bundle minigames/<id>/ placement.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if err := mgr.WriteGameToZipLayer(ctx, "local-demo-game", zw, "minigames/local-demo-game"); err != nil {
		t.Fatalf("WriteGameToZipLayer: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zw: %v", err)
	}
	prefixed := zipEntryNames(t, buf.Bytes())
	prefixedJSON, ok := prefixed["minigames/local-demo-game/game.json"]
	if !ok {
		t.Fatalf("expected prefixed game.json, got %v", prefixed)
	}

	// Changing a file byte changes the fingerprint and InspectGameDir sees updated manifest.
	updated := bytes.Replace(prefixedJSON, []byte("我的小游戏模板"), []byte("改写后的名字"), 1)
	if err := os.WriteFile(filepath.Join(gameDir, "game.json"), updated, 0o644); err != nil {
		t.Fatalf("write modified game.json: %v", err)
	}
	fp2, err := FingerprintGameDir(gameDir)
	if err != nil || fp2 == fp1 {
		t.Fatalf("expected fingerprint change after edit: fp1=%q fp2=%q err=%v", fp1, fp2, err)
	}
	if m2, _, err := InspectGameDir(gameDir); err != nil || m2.Name == manifest.Name {
		t.Fatalf("expected InspectGameDir to observe updated name, got %q err=%v", m2.Name, err)
	}

	// Missing or malformed ids are rejected for export (no built-in prefix restriction).
	if _, err := mgr.ExportGameZip(ctx, "protocol_demo"); !errors.Is(err, ErrGameNotFound) {
		t.Fatalf("expected ErrGameNotFound exporting non-existent valid id, got %v", err)
	}
	if _, err := mgr.ExportGameZip(ctx, "Bad ID!"); !errors.Is(err, ErrInvalidGameID) {
		t.Fatalf("expected ErrInvalidGameID for malformed id, got %v", err)
	}
}

func TestMergeCharacterBindingsJSONIncremental(t *testing.T) {
	ctx := context.Background()
	mgr, _ := setupTestManager(t)

	base := []byte(`{
		"local-demo-game": {
			"globalThrottleMs": 5000,
			"bindings": [
				{"eventKey": "round_start", "enabled": true, "mode": "rule", "ruleId": "rule_a"},
				{"eventKey": "catch_fish", "enabled": true, "mode": "custom", "custom": {"bubbleText": "旧气泡", "durationMs": 2000}}
			]
		}
	}`)
	if err := mgr.ImportCharacterBindingsJSON(ctx, "local-kui", base); err != nil {
		t.Fatalf("seed bindings: %v", err)
	}

	update := []byte(`{
		"local-demo-game": {
			"globalThrottleMs": 1234,
			"bindings": [
				{"eventKey": "round_start", "enabled": false, "mode": "rule", "ruleId": "rule_b"},
				{"eventKey": "lucky_combo", "enabled": true, "mode": "custom", "custom": {"voiceSlot": "slot_x", "durationMs": 1200}}
			]
		},
		"local-other": {
			"globalThrottleMs": 2222,
			"bindings": [
				{"eventKey": "e1", "enabled": true, "mode": "custom", "custom": {"bubbleText": "hi"}}
			]
		}
	}`)

	applied, err := mgr.MergeCharacterBindingsJSON(ctx, "local-kui", update, []string{"local-demo-game/round_start", "local-other/e1"})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if len(applied) != 2 || applied[0] != "local-demo-game/round_start" || applied[1] != "local-other/e1" {
		t.Fatalf("unexpected applied keys: %v", applied)
	}

	raw, has, err := mgr.ExportCharacterBindingsJSON(ctx, "local-kui")
	if err != nil || !has {
		t.Fatalf("export bindings: has=%v err=%v", has, err)
	}
	snap := map[string]struct {
		GlobalThrottleMS *int `json:"globalThrottleMs"`
		Bindings         []struct {
			EventKey string `json:"eventKey"`
			Enabled  bool   `json:"enabled"`
			RuleID   string `json:"ruleId"`
			Custom   *struct {
				BubbleText string `json:"bubbleText"`
				VoiceSlot  string `json:"voiceSlot"`
			} `json:"custom"`
		} `json:"bindings"`
	}{}
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatalf("decode exported bindings: %v raw=%s", err, raw)
	}
	demo := snap["local-demo-game"]
	if demo.GlobalThrottleMS == nil || *demo.GlobalThrottleMS != 5000 {
		t.Fatalf("existing game must keep local globalThrottleMs 5000, got %+v", demo.GlobalThrottleMS)
	}
	if len(demo.Bindings) != 2 {
		t.Fatalf("expected 2 bindings for local-demo-game (catch_fish preserved, lucky_combo not selected), got %+v", demo.Bindings)
	}
	if demo.Bindings[0].EventKey != "round_start" || demo.Bindings[0].RuleID != "rule_b" || demo.Bindings[0].Enabled {
		t.Fatalf("round_start should be updated to rule_b disabled, got %+v", demo.Bindings[0])
	}
	if demo.Bindings[1].EventKey != "catch_fish" || demo.Bindings[1].Custom == nil || demo.Bindings[1].Custom.BubbleText != "旧气泡" {
		t.Fatalf("unselected catch_fish must be preserved, got %+v", demo.Bindings[1])
	}
	other := snap["local-other"]
	if other.GlobalThrottleMS == nil || *other.GlobalThrottleMS != 2222 || len(other.Bindings) != 1 || other.Bindings[0].EventKey != "e1" {
		t.Fatalf("new game group should adopt incoming throttle and binding, got %+v", other)
	}

	// Selecting the remaining binding merges it without dropping existing ones.
	applied2, err := mgr.MergeCharacterBindingsJSON(ctx, "local-kui", update, []string{"local-demo-game/lucky_combo"})
	if err != nil || len(applied2) != 1 || applied2[0] != "local-demo-game/lucky_combo" {
		t.Fatalf("second merge: applied=%v err=%v", applied2, err)
	}
	raw2, _, _ := mgr.ExportCharacterBindingsJSON(ctx, "local-kui")
	snap2 := map[string]struct {
		Bindings []struct {
			EventKey string `json:"eventKey"`
			Custom   *struct {
				VoiceSlot string `json:"voiceSlot"`
			} `json:"custom"`
		} `json:"bindings"`
	}{}
	if err := json.Unmarshal(raw2, &snap2); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(snap2["local-demo-game"].Bindings) != 3 {
		t.Fatalf("expected 3 bindings after second merge, got %+v", snap2["local-demo-game"].Bindings)
	}

	// Unknown selection keys are ignored without touching storage.
	applied3, err := mgr.MergeCharacterBindingsJSON(ctx, "local-kui", update, []string{"local-none/x"})
	if err != nil || len(applied3) != 0 {
		t.Fatalf("unknown selection should apply nothing: applied=%v err=%v", applied3, err)
	}
}
