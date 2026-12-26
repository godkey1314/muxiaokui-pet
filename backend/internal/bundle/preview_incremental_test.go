package bundle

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
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/minigame"
	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/petassets"
	"muxiaokui-companion/internal/protocol"
)

func makeBundleTestPNGColor(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

// normalizeTestLive2DMeta rewrites live2d-meta.json in the exact indented format used by
// live2d.writeModelMetaAtomic so content fingerprints stay comparable across import/export.
func normalizeTestLive2DMeta(t *testing.T, modelDir, id, name string) {
	t.Helper()
	meta := struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		EntryFile   string `json:"entryFile"`
	}{ID: id, Name: name, Description: "测试角色模型", EntryFile: "char.model3.json"}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modelDir, "live2d-meta.json"), append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedRichBundleSource(t *testing.T) *testBundleEnv {
	t.Helper()
	ctx := context.Background()
	src := newTestBundleEnv(t, true, true)
	modelDir := filepath.Join(src.root, "live2d", "local-kui")
	seedMinimalLive2DModel(t, filepath.Join(src.root, "live2d"), "local-kui", "沐小葵创作版")
	normalizeTestLive2DMeta(t, modelDir, "local-kui", "沐小葵创作版")
	if err := src.live2d.SetDisplayPref(ctx, "local-kui", protocol.Live2DDisplayConfig{Scale: 0.35}); err != nil {
		t.Fatalf("SetDisplayPref: %v", err)
	}
	kui, err := src.petAssets.ForCharacter("local-kui")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := kui.SaveItemCategories(ctx, protocol.UpdatePetItemCategoriesRequest{
		Categories: []protocol.PetItemCategorySpec{{ID: "weapon", Label: "兵器", Icon: "⚔️"}},
	}); err != nil {
		t.Fatalf("SaveItemCategories: %v", err)
	}
	if _, err := kui.CreateItem(ctx, petassets.CreateItemInput{
		ID: "bamboo_leaf", Name: "竹叶发饰", Category: "weapon",
		Frames: []petassets.UploadedFrame{{OrigFilename: "leaf.png", Data: makeBundleTestPNG(t)}},
	}); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if _, err := kui.CreateAnimation(ctx, petassets.CreateAnimationInput{
		ID: "pose_bamboo", Name: "竹叶旋转", Kind: "pose_override",
		Frames: []petassets.UploadedFrame{{OrigFilename: "pose.png", Data: makeBundleTestPNG(t)}},
	}); err != nil {
		t.Fatalf("CreateAnimation: %v", err)
	}
	if _, err := kui.SaveRules(ctx, protocol.UpdatePetRulesRequest{
		StateVars: []protocol.PetStateVarSpec{{Key: "mood_pts", Label: "好感", Type: "number", DefaultValue: 3}},
		Rules: []protocol.PetInteractionRule{{
			ID: "poke_leaf", Name: "戳头掉竹叶", Enabled: true, CooldownMS: 1000, Weight: 10,
			Triggers: []protocol.PetRuleTrigger{{Type: "poke"}},
			Steps:    []protocol.PetRuleStep{{DurationMS: 1000, PerformanceID: "pose_bamboo", BubbleText: "竹叶晃了一下"}},
		}},
	}); err != nil {
		t.Fatalf("SaveRules: %v", err)
	}
	seedMinimalPack(t, filepath.Join(src.root, "packs"), "local-kui-voice", "沐小葵语音包")
	if _, err := src.packs.SaveVoicePackScripts(ctx, "local-kui-voice", protocol.UpdateVoicePackRequest{
		Groups: []protocol.VoicePackGroup{{ID: "g_daily", Label: "日常"}},
		Slots: []protocol.VoicePackSlotInput{{
			Slot: "greet", Label: "打招呼", GroupIDs: []string{"g_daily"},
			Lines: []protocol.VoicePackLineInput{{ID: "greet_01", Text: "你好呀", BubbleText: "你好"}},
		}},
	}); err != nil {
		t.Fatalf("SaveVoicePackScripts: %v", err)
	}
	if _, err := src.packs.SaveVoicePackLineAudio(ctx, "local-kui-voice", "greet_01", makeBundleTestWAV(), "greet.wav"); err != nil {
		t.Fatalf("SaveVoicePackLineAudio: %v", err)
	}
	tplZip, err := minigame.BuildTemplateZip()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.minigames.ImportZip(ctx, bytes.NewReader(tplZip), int64(len(tplZip)), "local-demo-game", "local-kui", false); err != nil {
		t.Fatalf("ImportZip minigame: %v", err)
	}
	if err := src.minigames.ImportCharacterBindingsJSON(ctx, "local-kui", []byte(`{
		"local-demo-game": {
			"globalThrottleMs": 4000,
			"bindings": [
				{"eventKey": "round_start", "enabled": true, "mode": "rule", "ruleId": "poke_leaf"},
				{"eventKey": "catch_fish", "enabled": true, "mode": "custom", "custom": {"bubbleText": "钓到大鱼啦", "performanceId": "pose_bamboo", "voiceSlot": "greet", "durationMs": 2400}}
			]
		}
	}`)); err != nil {
		t.Fatalf("ImportCharacterBindingsJSON: %v", err)
	}
	return src
}

func exportBundleZipFile(t *testing.T, svc *Service, req protocol.BundleExportRequest) (string, protocol.BundleManifest) {
	t.Helper()
	zipPath := filepath.Join(t.TempDir(), "export-"+req.ArchiveName+".zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := svc.ExportBundle(context.Background(), req, f)
	closeErr := f.Close()
	if err != nil {
		t.Fatalf("ExportBundle: %v", err)
	}
	if closeErr != nil {
		t.Fatalf("close export file: %v", closeErr)
	}
	return zipPath, manifest
}

func TestPreviewAndIncrementalImportRoundTrip(t *testing.T) {
	ctx := context.Background()
	src := seedRichBundleSource(t)

	zip1, manifest1 := exportBundleZipFile(t, src.svc, protocol.BundleExportRequest{
		Live2DModelID: "local-kui",
		VoicePackID:   "local-kui-voice",
		MinigameIDs:   []string{"local-demo-game"},
		ArchiveName:   "share-v1",
	})
	if !containsString(manifest1.Includes, protocol.BundleFolderMinigames) {
		t.Fatalf("manifest includes missing minigames folder: %v", manifest1.Includes)
	}
	if len(manifest1.Minigames) != 1 || manifest1.Minigames[0].ID != "local-demo-game" || manifest1.Minigames[0].Version != "1.0.0" {
		t.Fatalf("unexpected manifest minigames: %+v", manifest1.Minigames)
	}

	dst := newTestBundleEnv(t, true, true)
	// 1. Fresh receiver preview: every module is new (Exists=false) and lists no per-entry diff.
	pv1, err := dst.svc.PreviewBundle(ctx, zip1)
	if err != nil {
		t.Fatalf("PreviewBundle #1: %v", err)
	}
	if pv1.DetectedFormat != "bundle" || pv1.Manifest == nil {
		t.Fatalf("unexpected preview header: %+v", pv1)
	}
	if pv1.Live2D == nil || pv1.Live2D.Exists || pv1.Live2D.ID != "local-kui" || len(pv1.Live2D.Items)+len(pv1.Live2D.Rules)+len(pv1.Live2D.Bindings) != 0 {
		t.Fatalf("fresh receiver should report new live2d without entry lists: %+v", pv1.Live2D)
	}
	if pv1.VoicePack == nil || pv1.VoicePack.Exists || pv1.VoicePack.ID != "local-kui-voice" {
		t.Fatalf("fresh receiver should report new voice pack: %+v", pv1.VoicePack)
	}
	if len(pv1.Minigames) != 1 || pv1.Minigames[0].ID != "local-demo-game" || pv1.Minigames[0].Exists || !pv1.Minigames[0].Changed || pv1.Minigames[0].EventCount != 6 {
		t.Fatalf("unexpected fresh minigame preview: %+v", pv1.Minigames)
	}

	// 2. First incremental import with nil selection (= apply all new/changed) on a fresh env creates everything whole.
	res1, err := dst.svc.ImportBundleIncremental(ctx, zip1, IncrementalImportOptions{})
	if err != nil {
		t.Fatalf("ImportBundleIncremental #1: %v", err)
	}
	if res1.Live2D == nil || res1.Live2D.ID != "local-kui" || res1.VoicePack == nil || res1.VoicePack.ID != "local-kui-voice" {
		t.Fatalf("unexpected fresh incremental result: %+v", res1)
	}
	if !containsString(res1.Includes, protocol.BundleFolderMinigames) {
		t.Fatalf("expected minigames in includes, got %v", res1.Includes)
	}
	dstGame, fpDst, exists, err := dst.minigames.DescribeLocalGame(ctx, "local-demo-game")
	if err != nil || !exists || dstGame.ID != "local-demo-game" {
		t.Fatalf("minigame not imported into fresh env: exists=%v err=%v", exists, err)
	}

	// 3. Re-preview identical archive against the imported receiver: nothing new or changed.
	pv2, err := dst.svc.PreviewBundle(ctx, zip1)
	if err != nil {
		t.Fatalf("PreviewBundle #2: %v", err)
	}
	if !pv2.Live2D.Exists || pv2.Live2D.ModelChanged || len(pv2.Live2D.Items)+len(pv2.Live2D.Animations)+len(pv2.Live2D.Rules)+len(pv2.Live2D.StateVars)+len(pv2.Live2D.ItemCategories)+len(pv2.Live2D.Bindings) != 0 {
		t.Fatalf("identical bundle must produce empty live2d diff, got %+v", pv2.Live2D)
	}
	if !pv2.VoicePack.Exists || len(pv2.VoicePack.Groups)+len(pv2.VoicePack.Slots)+len(pv2.VoicePack.Lines) != 0 {
		t.Fatalf("identical bundle must produce empty voice pack diff, got %+v", pv2.VoicePack)
	}
	if len(pv2.Minigames) != 1 || !pv2.Minigames[0].Exists || pv2.Minigames[0].Changed {
		t.Fatalf("identical bundle must report unchanged minigame, got %+v", pv2.Minigames)
	}

	// Add local-only data on the receiver that must survive all incremental updates ("deletions ignored").
	dstKui, err := dst.petAssets.ForCharacter("local-kui")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dstKui.CreateItem(ctx, petassets.CreateItemInput{
		ID: "local_only_item", Name: "本机独有物品", Category: "food",
		Frames: []petassets.UploadedFrame{{OrigFilename: "lo.png", Data: makeBundleTestPNGColor(t, 10, 200, 30)}},
	}); err != nil {
		t.Fatalf("create local-only item: %v", err)
	}
	curRules, err := dstKui.ListRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	curRules.Rules = append(curRules.Rules, protocol.PetInteractionRule{
		ID: "local_only_rule", Name: "本机独有规则", Enabled: true, CooldownMS: 1000, Weight: 30,
		Triggers: []protocol.PetRuleTrigger{{Type: "poke"}},
		Steps:    []protocol.PetRuleStep{{DurationMS: 1000, BubbleText: "本机"}},
	})
	if _, err := dstKui.SaveRules(ctx, protocol.UpdatePetRulesRequest{StateVars: curRules.StateVars, Rules: curRules.Rules}); err != nil {
		t.Fatalf("save local-only rule: %v", err)
	}
	if _, err := dst.minigames.SetTextOverrides(ctx, "local-demo-game", "local-kui", map[string]string{"title": "本机换肤标题"}); err != nil {
		t.Fatalf("set minigame text override: %v", err)
	}

	// 4. Mutate source data: item frames, new animation, new rule, voice lines/group/slot, bindings, model file, minigame file.
	srcKui, _ := src.petAssets.ForCharacter("local-kui")
	if _, err := srcKui.ReplaceItemFrames(ctx, "bamboo_leaf", []petassets.UploadedFrame{{OrigFilename: "leaf2.png", Data: makeBundleTestPNGColor(t, 220, 40, 40)}}); err != nil {
		t.Fatalf("ReplaceItemFrames: %v", err)
	}
	if _, err := srcKui.CreateAnimation(ctx, petassets.CreateAnimationInput{
		ID: "new_pose", Name: "新演出", Kind: "pose_override",
		Frames: []petassets.UploadedFrame{{OrigFilename: "np.png", Data: makeBundleTestPNGColor(t, 40, 40, 220)}},
	}); err != nil {
		t.Fatalf("CreateAnimation new_pose: %v", err)
	}
	srcRules, _ := srcKui.ListRules(ctx)
	srcRules.Rules = append(srcRules.Rules, protocol.PetInteractionRule{
		ID: "new_rule", Name: "新规则", Enabled: true, CooldownMS: 1000, Weight: 40,
		Triggers: []protocol.PetRuleTrigger{{Type: "poke"}},
		Steps:    []protocol.PetRuleStep{{DurationMS: 1000, PerformanceID: "new_pose", BubbleText: "新"}},
	})
	if _, err := srcKui.SaveRules(ctx, protocol.UpdatePetRulesRequest{StateVars: srcRules.StateVars, Rules: srcRules.Rules}); err != nil {
		t.Fatalf("SaveRules add new_rule: %v", err)
	}
	if _, err := src.packs.SaveVoicePackScripts(ctx, "local-kui-voice", protocol.UpdateVoicePackRequest{
		Groups: []protocol.VoicePackGroup{{ID: "g_daily", Label: "日常"}, {ID: "g_new", Label: "战斗"}},
		Slots: []protocol.VoicePackSlotInput{
			{Slot: "greet", Label: "打招呼", GroupIDs: []string{"g_daily"}, Lines: []protocol.VoicePackLineInput{
				{ID: "greet_01", Text: "你好呀", BubbleText: "你好"},
				{ID: "greet_02", Text: "早上好", BubbleText: "早"},
			}},
			{Slot: "battle", Label: "战斗场景", GroupIDs: []string{"g_new"}, Lines: []protocol.VoicePackLineInput{
				{ID: "battle_01", Text: "上吧", BubbleText: "冲"},
			}},
		},
	}); err != nil {
		t.Fatalf("SaveVoicePackScripts v2: %v", err)
	}
	if _, err := src.packs.SaveVoicePackLineAudio(ctx, "local-kui-voice", "greet_02", makeBundleTestWAV(), "hi.wav"); err != nil {
		t.Fatal(err)
	}
	if _, err := src.packs.SaveVoicePackLineAudio(ctx, "local-kui-voice", "battle_01", makeBundleTestWAV(), "go.wav"); err != nil {
		t.Fatal(err)
	}
	if err := src.minigames.ImportCharacterBindingsJSON(ctx, "local-kui", []byte(`{
		"local-demo-game": {
			"globalThrottleMs": 4000,
			"bindings": [
				{"eventKey": "round_start", "enabled": true, "mode": "custom", "custom": {"bubbleText": "开局啦！", "performanceId": "pose_bamboo", "voiceSlot": "greet", "durationMs": 1800}},
				{"eventKey": "catch_fish", "enabled": true, "mode": "custom", "custom": {"bubbleText": "钓到大鱼啦", "performanceId": "pose_bamboo", "voiceSlot": "greet", "durationMs": 2400}},
				{"eventKey": "lucky_combo", "enabled": true, "mode": "rule", "ruleId": "ghost_rule"}
			]
		}
	}`)); err != nil {
		t.Fatalf("update bindings v2: %v", err)
	}
	if err := os.WriteFile(filepath.Join(src.root, "live2d", "local-kui", "model-note.txt"), []byte("v2 model note"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src.root, "minigames", "local-demo-game", "readme.txt"), []byte("v2 minigame readme"), 0o644); err != nil {
		t.Fatal(err)
	}

	zip2, _ := exportBundleZipFile(t, src.svc, protocol.BundleExportRequest{
		Live2DModelID: "local-kui",
		VoicePackID:   "local-kui-voice",
		MinigameIDs:   []string{"local-demo-game"},
		ArchiveName:   "share-v2",
	})

	// 5. Preview v2: only new/changed entries are listed, with missing reference detection.
	pv3, err := dst.svc.PreviewBundle(ctx, zip2)
	if err != nil {
		t.Fatalf("PreviewBundle v2: %v", err)
	}
	lp := pv3.Live2D
	if !lp.Exists || !lp.ModelChanged {
		t.Fatalf("expected modelChanged=true, got %+v", lp)
	}
	if !reflect.DeepEqual(entryIDs(lp.Items), []string{"bamboo_leaf"}) || lp.Items[0].Status != protocol.BundlePreviewStatusChanged {
		t.Fatalf("expected only bamboo_leaf changed, got %+v", lp.Items)
	}
	if !reflect.DeepEqual(entryIDs(lp.Animations), []string{"new_pose"}) || lp.Animations[0].Status != protocol.BundlePreviewStatusNew {
		t.Fatalf("expected new_pose new, got %+v", lp.Animations)
	}
	if !reflect.DeepEqual(entryIDs(lp.Rules), []string{"new_rule"}) {
		t.Fatalf("expected only new_rule listed, got %+v", lp.Rules)
	}
	if len(lp.StateVars) != 0 || len(lp.ItemCategories) != 0 {
		t.Fatalf("expected no state var/category diff, got %+v %+v", lp.StateVars, lp.ItemCategories)
	}
	if len(lp.Bindings) != 2 {
		t.Fatalf("expected 2 binding diffs, got %+v", lp.Bindings)
	}
	for _, b := range lp.Bindings {
		switch b.EventKey {
		case "round_start":
			if b.Status != protocol.BundlePreviewStatusChanged || len(b.MissingRefs) != 0 || b.Mode != "custom" {
				t.Fatalf("unexpected round_start binding preview: %+v", b)
			}
		case "lucky_combo":
			if b.Status != protocol.BundlePreviewStatusNew || len(b.MissingRefs) != 1 || !strings.Contains(b.MissingRefs[0], "ghost_rule") {
				t.Fatalf("expected lucky_combo missing rule ghost_rule, got %+v", b)
			}
		default:
			t.Fatalf("unexpected binding in preview: %+v", b)
		}
	}
	vp := pv3.VoicePack
	if !vp.Exists {
		t.Fatalf("expected voice pack exists")
	}
	if !reflect.DeepEqual(entryIDs(vp.Groups), []string{"g_new"}) {
		t.Fatalf("expected only g_new group diff, got %+v", vp.Groups)
	}
	if len(vp.Slots) != 1 || vp.Slots[0].Slot != "battle" || vp.Slots[0].Status != protocol.BundlePreviewStatusNew {
		t.Fatalf("expected battle slot new, got %+v", vp.Slots)
	}
	if len(vp.Lines) != 2 {
		t.Fatalf("expected 2 voice line diffs (greet_02, battle_01), got %+v", vp.Lines)
	}
	for _, ln := range vp.Lines {
		if ln.Status != protocol.BundlePreviewStatusNew {
			t.Fatalf("expected new line, got %+v", ln)
		}
	}
	if len(pv3.Minigames) != 1 || !pv3.Minigames[0].Exists || !pv3.Minigames[0].Changed {
		t.Fatalf("expected minigame changed, got %+v", pv3.Minigames)
	}

	// 6. Partial incremental apply A: only item + one voice line.
	resA, err := dst.svc.ImportBundleIncremental(ctx, zip2, IncrementalImportOptions{
		Selection: &protocol.BundleSelection{Items: []string{"bamboo_leaf"}, VoiceLines: []string{"greet/greet_02"}},
	})
	if err != nil {
		t.Fatalf("incremental A: %v", err)
	}
	if resA.Applied == nil || !reflect.DeepEqual(resA.Applied.Items, []string{"bamboo_leaf"}) || !reflect.DeepEqual(resA.Applied.VoiceLines, []string{"greet/greet_02"}) {
		t.Fatalf("unexpected applied A: %+v", resA.Applied)
	}
	if resA.Applied.ModelUpdated || len(resA.Applied.Rules) != 0 || len(resA.Applied.Animations) != 0 || len(resA.Applied.Bindings) != 0 || len(resA.Applied.Minigames) != 0 || len(resA.Applied.VoiceGroups) != 0 || len(resA.Applied.VoiceSlots) != 0 {
		t.Fatalf("partial apply must only touch selected modules: %+v", resA.Applied)
	}
	itemsA, _ := dstKui.ListItems(ctx)
	for _, it := range itemsA.Items {
		if it.ID == "bamboo_leaf" {
			viewFrame, rErr := dstKui.ResolveItemFrame("bamboo_leaf", it.Frames[0].Filename)
			if rErr != nil {
				t.Fatal(rErr)
			}
			raw, _ := os.ReadFile(viewFrame.Path)
			if !bytes.Equal(raw, makeBundleTestPNGColor(t, 220, 40, 40)) {
				t.Fatalf("bamboo_leaf frame should be updated to v2 bytes")
			}
		}
		if it.ID == "new_pose" || it.ID == "local_only_item" {
			// local_only_item must remain; new_pose is animation not item
			if it.ID == "new_pose" {
				t.Fatalf("new_pose should not exist as item")
			}
		}
	}
	animsA, _ := dstKui.ListAnimations(ctx)
	if len(animsA.Items) != 1 || animsA.Items[0].ID != "pose_bamboo" {
		t.Fatalf("new_pose must not be applied in phase A: %+v", animsA.Items)
	}
	rulesA, _ := dstKui.ListRules(ctx)
	ruleIDsA := map[string]bool{}
	for _, r := range rulesA.Rules {
		ruleIDsA[r.ID] = true
	}
	if !ruleIDsA["poke_leaf"] || !ruleIDsA["local_only_rule"] || ruleIDsA["new_rule"] {
		t.Fatalf("rules after A unexpected: %v", ruleIDsA)
	}
	vpA, _ := dst.packs.GetVoicePack(ctx, "local-kui-voice", false)
	if len(vpA.Groups) != 1 || vpA.Groups[0].ID != "g_daily" {
		t.Fatalf("voice groups after A unexpected: %+v", vpA.Groups)
	}
	if len(vpA.Slots) != 1 || vpA.Slots[0].Slot != "greet" || len(vpA.Slots[0].Lines) != 2 {
		t.Fatalf("voice slots after A unexpected: %+v", vpA.Slots)
	}
	if vpA.Slots[0].Lines[1].ID != "greet_02" || !vpA.Slots[0].Lines[1].AudioReady {
		t.Fatalf("greet_02 should be appended with audio, got %+v", vpA.Slots[0].Lines)
	}
	dstBindingsA, _, _ := dst.minigames.ExportCharacterBindingsJSON(ctx, "local-kui")
	if strings.Contains(string(dstBindingsA), "lucky_combo") || strings.Contains(string(dstBindingsA), "开局啦") {
		t.Fatalf("bindings must stay untouched in phase A: %s", dstBindingsA)
	}
	if _, fpNow, _, _ := dst.minigames.DescribeLocalGame(ctx, "local-demo-game"); fpNow != fpDst {
		t.Fatalf("minigame must not change in phase A")
	}
	if _, statErr := os.Stat(filepath.Join(dst.root, "live2d", "local-kui", "model-note.txt")); statErr == nil {
		t.Fatalf("model files must not change in phase A")
	}

	// 7. Incremental apply B: model + animation + rule + voice group/slot/line + bindings + minigame.
	resB, err := dst.svc.ImportBundleIncremental(ctx, zip2, IncrementalImportOptions{
		Selection: &protocol.BundleSelection{
			Model:       true,
			Animations:  []string{"new_pose"},
			Rules:       []string{"new_rule"},
			VoiceGroups: []string{"g_new"},
			VoiceSlots:  []string{"battle"},
			VoiceLines:  []string{"battle/battle_01"},
			Minigames:   []string{"local-demo-game"},
			Bindings:    []string{"local-demo-game/round_start", "local-demo-game/lucky_combo"},
		},
	})
	if err != nil {
		t.Fatalf("incremental B: %v", err)
	}
	apB := resB.Applied
	if apB == nil || !apB.ModelUpdated || !reflect.DeepEqual(apB.Animations, []string{"new_pose"}) || !reflect.DeepEqual(apB.Rules, []string{"new_rule"}) ||
		!reflect.DeepEqual(apB.VoiceGroups, []string{"g_new"}) || !reflect.DeepEqual(apB.VoiceSlots, []string{"battle"}) ||
		!reflect.DeepEqual(apB.VoiceLines, []string{"battle/battle_01"}) || !reflect.DeepEqual(apB.Minigames, []string{"local-demo-game"}) ||
		!reflect.DeepEqual(apB.Bindings, []string{"local-demo-game/round_start"}) || !reflect.DeepEqual(apB.SkippedBindings, []string{"local-demo-game/lucky_combo"}) {
		t.Fatalf("unexpected applied B: %+v", apB)
	}
	if len(resB.Warnings) == 0 || !strings.Contains(strings.Join(resB.Warnings, "|"), "绑定") {
		t.Fatalf("expected skipped binding warning, got %v", resB.Warnings)
	}
	if _, statErr := os.Stat(filepath.Join(dst.root, "live2d", "local-kui", "model-note.txt")); statErr != nil {
		t.Fatalf("model file update not applied: %v", statErr)
	}
	animsB, _ := dstKui.ListAnimations(ctx)
	if len(animsB.Items) != 2 {
		t.Fatalf("expected 2 animations after B, got %+v", animsB.Items)
	}
	rulesB, _ := dstKui.ListRules(ctx)
	ruleIDsB := map[string]bool{}
	for _, r := range rulesB.Rules {
		ruleIDsB[r.ID] = true
	}
	if !ruleIDsB["new_rule"] || !ruleIDsB["local_only_rule"] || !ruleIDsB["poke_leaf"] {
		t.Fatalf("rules after B unexpected: %v", ruleIDsB)
	}
	vpB, _ := dst.packs.GetVoicePack(ctx, "local-kui-voice", false)
	if len(vpB.Groups) != 2 {
		t.Fatalf("voice groups after B unexpected: %+v", vpB.Groups)
	}
	slotBySlug := map[string]protocol.VoicePackSlotView{}
	for _, sl := range vpB.Slots {
		slotBySlug[sl.Slot] = sl
	}
	if battle, ok := slotBySlug["battle"]; !ok || battle.Label != "战斗场景" || len(battle.Lines) != 1 || battle.Lines[0].ID != "battle_01" || !battle.Lines[0].AudioReady {
		t.Fatalf("battle slot after B unexpected: %+v", slotBySlug["battle"])
	}
	if len(slotBySlug["greet"].Lines) != 2 {
		t.Fatalf("greet slot lines must stay at 2, got %+v", slotBySlug["greet"].Lines)
	}
	bindingsRaw, _, _ := dst.minigames.ExportCharacterBindingsJSON(ctx, "local-kui")
	var parsedBindings struct {
		Bindings []protocol.MinigameEventBinding `json:"bindings"`
	}
	var mapBindings map[string]json.RawMessage
	_ = json.Unmarshal(bindingsRaw, &mapBindings)
	if err := json.Unmarshal(mapBindings["local-demo-game"], &parsedBindings); err != nil {
		t.Fatalf("decode bindings after B: %v raw=%s", err, bindingsRaw)
	}
	if len(parsedBindings.Bindings) != 2 {
		t.Fatalf("expected 2 bindings after B (round_start updated, catch_fish kept, lucky_combo skipped), got %s", bindingsRaw)
	}
	for _, b := range parsedBindings.Bindings {
		if b.EventKey == "round_start" && (b.Mode != "custom" || b.Custom == nil || b.Custom.BubbleText != "开局啦！") {
			t.Fatalf("round_start should be updated to custom bubble 开局啦！, got %+v", b)
		}
		if b.EventKey == "lucky_combo" {
			t.Fatalf("lucky_combo with missing rule must be skipped")
		}
	}
	srcGameFP, err := minigame.FingerprintGameDir(filepath.Join(src.root, "minigames", "local-demo-game"))
	if err != nil {
		t.Fatal(err)
	}
	if _, dstFP, _, _ := dst.minigames.DescribeLocalGame(ctx, "local-demo-game"); dstFP != srcGameFP {
		t.Fatalf("minigame dir should be overwritten to v2 content: dst=%s src=%s", dstFP, srcGameFP)
	}
	overridden, err := dst.minigames.GetGame(ctx, "local-demo-game", "local-kui")
	if err != nil {
		t.Fatalf("GetGame after overwrite: %v", err)
	}
	if overrideTextValue(overridden.Overrides, "title") != "本机换肤标题" {
		t.Fatalf("minigame text override must survive overwrite: %+v", overridden.Overrides.Texts)
	}

	// 8. Final preview against v2 archive: everything applied, nothing left.
	pv4, err := dst.svc.PreviewBundle(ctx, zip2)
	if err != nil {
		t.Fatalf("PreviewBundle after full apply: %v", err)
	}
	if pv4.Live2D.ModelChanged || len(pv4.Live2D.Items)+len(pv4.Live2D.Animations)+len(pv4.Live2D.Rules) != 0 {
		t.Fatalf("expected empty asset diff after full apply, got %+v", pv4.Live2D)
	}
	// lucky_combo was intentionally skipped (missing rule ghost_rule) and therefore still shows as pending.
	if len(pv4.Live2D.Bindings) != 1 || pv4.Live2D.Bindings[0].EventKey != "lucky_combo" || len(pv4.Live2D.Bindings[0].MissingRefs) != 1 {
		t.Fatalf("expected only the skipped lucky_combo binding to remain, got %+v", pv4.Live2D.Bindings)
	}
	if len(pv4.VoicePack.Groups)+len(pv4.VoicePack.Slots)+len(pv4.VoicePack.Lines) != 0 {
		t.Fatalf("expected empty voice pack diff after full apply, got %+v", pv4.VoicePack)
	}
	if pv4.Minigames[0].Changed {
		t.Fatalf("expected minigame unchanged after overwrite")
	}

	// 9. Default selection (nil) picks up a new source-only rule automatically and keeps local-only data.
	srcRules2, _ := srcKui.ListRules(ctx)
	srcRules2.Rules = append(srcRules2.Rules, protocol.PetInteractionRule{
		ID: "auto_rule", Name: "自动规则", Enabled: true, CooldownMS: 1000, Weight: 50,
		Triggers: []protocol.PetRuleTrigger{{Type: "poke"}},
		Steps:    []protocol.PetRuleStep{{DurationMS: 1000, BubbleText: "自动"}},
	})
	if _, err := srcKui.SaveRules(ctx, protocol.UpdatePetRulesRequest{StateVars: srcRules2.StateVars, Rules: srcRules2.Rules}); err != nil {
		t.Fatal(err)
	}
	zip3, _ := exportBundleZipFile(t, src.svc, protocol.BundleExportRequest{Live2DModelID: "local-kui", ArchiveName: "share-v3"})
	resC, err := dst.svc.ImportBundleIncremental(ctx, zip3, IncrementalImportOptions{})
	if err != nil {
		t.Fatalf("incremental default-selection: %v", err)
	}
	if resC.Applied == nil || !reflect.DeepEqual(resC.Applied.Rules, []string{"auto_rule"}) {
		t.Fatalf("expected default selection to apply auto_rule, got %+v", resC.Applied)
	}
	rulesC, _ := dstKui.ListRules(ctx)
	foundAuto, foundLocal := false, false
	for _, r := range rulesC.Rules {
		if r.ID == "auto_rule" {
			foundAuto = true
		}
		if r.ID == "local_only_rule" {
			foundLocal = true
		}
	}
	if !foundAuto || !foundLocal {
		t.Fatalf("expected auto_rule added and local_only_rule preserved: auto=%v local=%v", foundAuto, foundLocal)
	}

	// 10. Explicitly empty selection is rejected.
	_, err = dst.svc.ImportBundleIncremental(ctx, zip3, IncrementalImportOptions{Selection: &protocol.BundleSelection{}})
	if !errors.Is(err, ErrInvalidBundle) {
		t.Fatalf("expected ErrInvalidBundle for empty explicit selection, got %v", err)
	}
}

func entryIDs(entries []protocol.BundlePreviewEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.ID)
	}
	return out
}

func containsString(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

func overrideTextValue(view protocol.MinigameOverridesView, key string) string {
	for _, t := range view.Texts {
		if t.Key == key {
			return t.Value
		}
	}
	return ""
}

func TestImportBundleWithMinigamesOverwriteAndConflict(t *testing.T) {
	ctx := context.Background()
	src := newTestBundleEnv(t, true, true)
	seedMinimalLive2DModel(t, filepath.Join(src.root, "live2d"), "local-kui", "沐小葵创作版")
	normalizeTestLive2DMeta(t, filepath.Join(src.root, "live2d", "local-kui"), "local-kui", "沐小葵创作版")
	tplZip, err := minigame.BuildTemplateZip()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.minigames.ImportZip(ctx, bytes.NewReader(tplZip), int64(len(tplZip)), "local-demo-game", "local-kui", false); err != nil {
		t.Fatalf("ImportZip: %v", err)
	}
	zipPath, manifest := exportBundleZipFile(t, src.svc, protocol.BundleExportRequest{
		Live2DModelID: "local-kui",
		MinigameIDs:   []string{"local-demo-game", "local-demo-game"},
		ArchiveName:   "with-game",
	})
	if len(manifest.Minigames) != 1 || manifest.Minigames[0].Name != "我的小游戏模板" {
		t.Fatalf("duplicate ids should be deduped in manifest: %+v", manifest.Minigames)
	}

	dst := newTestBundleEnv(t, true, false)
	res, err := dst.svc.ImportBundle(ctx, zipPath, ImportOptions{})
	if err != nil {
		t.Fatalf("ImportBundle with minigames: %v", err)
	}
	if !containsString(res.Includes, protocol.BundleFolderMinigames) {
		t.Fatalf("expected minigames include, got %v", res.Includes)
	}
	if _, _, exists, _ := dst.minigames.DescribeLocalGame(ctx, "local-demo-game"); !exists {
		t.Fatalf("minigame should be imported")
	}
	if _, err := dst.minigames.SetTextOverrides(ctx, "local-demo-game", "local-kui", map[string]string{"title": "保留换肤"}); err != nil {
		t.Fatal(err)
	}

	// Same archive without overwrite: pre-validation rejects the conflicting minigame before any module is committed.
	if _, err := dst.svc.ImportBundle(ctx, zipPath, ImportOptions{}); !errors.Is(err, ErrInvalidBundle) || !strings.Contains(err.Error(), "local-demo-game") {
		t.Fatalf("expected minigame conflict ErrInvalidBundle, got %v", err)
	}
	models, err := dst.live2d.ListModels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(models.Items) != 1 {
		t.Fatalf("conflict must abort before creating a renamed model, got %d models", len(models.Items))
	}

	// OverwriteExisting=true replaces both model and minigame directory while preserving .overrides.
	res2, err := dst.svc.ImportBundle(ctx, zipPath, ImportOptions{OverwriteExisting: true})
	if err != nil {
		t.Fatalf("ImportBundle overwrite: %v", err)
	}
	if res2.Live2D == nil || res2.Live2D.ID != "local-kui" {
		t.Fatalf("unexpected overwrite result: %+v", res2.Live2D)
	}
	gameView, err := dst.minigames.GetGame(ctx, "local-demo-game", "local-kui")
	if err != nil {
		t.Fatal(err)
	}
	if overrideTextValue(gameView.Overrides, "title") != "保留换肤" {
		t.Fatalf("minigame override must survive bundle overwrite: %+v", gameView.Overrides.Texts)
	}

	// Export rejects built-in / missing minigame ids before writing any archive.
	if _, err := dst.svc.ExportBundle(ctx, protocol.BundleExportRequest{MinigameIDs: []string{"protocol_demo"}}, &bytes.Buffer{}); !errors.Is(err, ErrInvalidBundle) {
		t.Fatalf("expected ErrInvalidBundle exporting builtin minigame, got %v", err)
	}
	if _, err := dst.svc.ExportBundle(ctx, protocol.BundleExportRequest{MinigameIDs: []string{"local-missing-game"}}, &bytes.Buffer{}); !errors.Is(err, ErrInvalidBundle) {
		t.Fatalf("expected ErrInvalidBundle exporting missing minigame, got %v", err)
	}
}

func TestLegacyPackPreviewAndIncrementalMerge(t *testing.T) {
	ctx := context.Background()
	src := newTestBundleEnv(t, false, false)
	seedMinimalPack(t, filepath.Join(src.root, "packs"), "local-kui-voice", "沐小葵语音包")
	if _, err := src.packs.SaveVoicePackScripts(ctx, "local-kui-voice", protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{{Slot: "greet", Label: "打招呼", Lines: []protocol.VoicePackLineInput{{ID: "greet_01", Text: "你好呀"}}}},
	}); err != nil {
		t.Fatal(err)
	}
	exportLegacy := func(name string) string {
		p := filepath.Join(t.TempDir(), name+".zip")
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := src.packs.ExportPackZip(ctx, "local-kui-voice", f); err != nil {
			_ = f.Close()
			t.Fatalf("ExportPackZip: %v", err)
		}
		_ = f.Close()
		return p
	}
	legacyZip1 := exportLegacy("legacy-v1")

	dst := newTestBundleEnv(t, false, false)
	seedMinimalPack(t, filepath.Join(dst.root, "packs"), "local-kui-voice", "沐小葵语音包")
	if _, err := dst.packs.SaveVoicePackScripts(ctx, "local-kui-voice", protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{{Slot: "greet", Label: "打招呼", Lines: []protocol.VoicePackLineInput{{ID: "greet_01", Text: "你好呀"}, {ID: "greet_local", Text: "本机台词"}}}},
	}); err != nil {
		t.Fatal(err)
	}

	pv1, err := dst.svc.PreviewBundle(ctx, legacyZip1)
	if err != nil {
		t.Fatalf("PreviewBundle legacy: %v", err)
	}
	if pv1.DetectedFormat != "legacy-pack" || pv1.VoicePack == nil || !pv1.VoicePack.Exists || pv1.VoicePack.ID != "local-kui-voice" {
		t.Fatalf("unexpected legacy preview: %+v", pv1)
	}
	if len(pv1.VoicePack.Groups)+len(pv1.VoicePack.Slots)+len(pv1.VoicePack.Lines) != 0 {
		t.Fatalf("identical legacy pack must show no diff, got %+v", pv1.VoicePack)
	}

	// Mutate source voice pack then re-export legacy zip.
	if _, err := src.packs.SaveVoicePackScripts(ctx, "local-kui-voice", protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{{Slot: "greet", Label: "打招呼", Lines: []protocol.VoicePackLineInput{
			{ID: "greet_01", Text: "你好呀"},
			{ID: "greet_02", Text: "早上好"},
		}}},
	}); err != nil {
		t.Fatal(err)
	}
	legacyZip2 := exportLegacy("legacy-v2")
	pv2, err := dst.svc.PreviewBundle(ctx, legacyZip2)
	if err != nil {
		t.Fatalf("PreviewBundle legacy v2: %v", err)
	}
	if len(pv2.VoicePack.Lines) != 1 || pv2.VoicePack.Lines[0].LineID != "greet_02" || pv2.VoicePack.Lines[0].SlotID != "greet" || pv2.VoicePack.Lines[0].Status != protocol.BundlePreviewStatusNew {
		t.Fatalf("expected new greet_02 line in legacy preview, got %+v", pv2.VoicePack.Lines)
	}

	res, err := dst.svc.ImportBundleIncremental(ctx, legacyZip2, IncrementalImportOptions{
		Selection: &protocol.BundleSelection{VoiceLines: []string{"greet/greet_02"}},
	})
	if err != nil {
		t.Fatalf("legacy incremental: %v", err)
	}
	if res.DetectedFormat != "legacy-pack" || res.Applied == nil || !reflect.DeepEqual(res.Applied.VoiceLines, []string{"greet/greet_02"}) {
		t.Fatalf("unexpected legacy incremental result: %+v", res)
	}
	view, err := dst.packs.GetVoicePack(ctx, "local-kui-voice", false)
	if err != nil {
		t.Fatal(err)
	}
	lineIDs := map[string]string{}
	for _, sl := range view.Slots {
		for _, ln := range sl.Lines {
			lineIDs[ln.ID] = ln.Text
		}
	}
	if lineIDs["greet_02"] != "早上好" || lineIDs["greet_local"] != "本机台词" || len(lineIDs) != 3 {
		t.Fatalf("legacy merge should add greet_02 and preserve local lines, got %v", lineIDs)
	}

	// Overwrite mode on a legacy zip must replace the same-id pack rather than creating a "-2" copy.
	ov, err := dst.svc.ImportBundle(ctx, legacyZip2, ImportOptions{OverwriteExisting: true})
	if err != nil {
		t.Fatalf("legacy overwrite: %v", err)
	}
	if ov.VoicePack == nil || ov.VoicePack.ID != "local-kui-voice" {
		t.Fatalf("expected legacy overwrite to keep pack id, got %+v", ov.VoicePack)
	}
	ovView, err := dst.packs.GetVoicePack(ctx, "local-kui-voice", false)
	if err != nil {
		t.Fatal(err)
	}
	ovLines := map[string]bool{}
	for _, sl := range ovView.Slots {
		for _, ln := range sl.Lines {
			ovLines[ln.ID] = true
		}
	}
	if !ovLines["greet_01"] || !ovLines["greet_02"] || ovLines["greet_local"] || len(ovLines) != 2 {
		t.Fatalf("expected whole-pack overwrite without local-only line, got %v", ovLines)
	}
	packsList, err := dst.packs.ListPacks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range packsList.Items {
		if p.ID == "local-kui-voice-2" {
			t.Fatalf("legacy overwrite must not create duplicate pack: %+v", packsList.Items)
		}
	}

	// Legacy zip imported into an environment without the pack falls back to a normal new-pack import.
	fresh := newTestBundleEnv(t, false, false)
	resFresh, err := fresh.svc.ImportBundleIncremental(ctx, legacyZip2, IncrementalImportOptions{})
	if err != nil {
		t.Fatalf("legacy incremental on fresh env: %v", err)
	}
	if resFresh.DetectedFormat != "legacy-pack" || resFresh.VoicePack == nil || !strings.HasPrefix(resFresh.VoicePack.ID, pack.PrivatePackPrefix) {
		t.Fatalf("expected new pack import on fresh env, got %+v", resFresh)
	}
}

func TestPreviewBuiltinModelAndIncrementalReject(t *testing.T) {
	ctx := context.Background()
	src := newTestBundleEnv(t, false, false)
	seedMinimalLive2DModel(t, filepath.Join(src.root, "live2d"), live2d.DefaultModelID, "默认沐小葵")
	zipPath, _ := exportBundleZipFile(t, src.svc, protocol.BundleExportRequest{Live2DModelID: live2d.DefaultModelID, ArchiveName: "builtin"})

	dst := newTestBundleEnv(t, false, false)
	seedMinimalLive2DModel(t, filepath.Join(dst.root, "live2d"), live2d.DefaultModelID, "默认沐小葵")
	pv, err := dst.svc.PreviewBundle(ctx, zipPath)
	if err != nil {
		t.Fatalf("PreviewBundle builtin: %v", err)
	}
	if pv.Live2D == nil || !pv.Live2D.Exists || !pv.Live2D.Builtin {
		t.Fatalf("expected builtin target flagged in preview, got %+v", pv.Live2D)
	}
	if len(pv.Live2D.Items)+len(pv.Live2D.Rules)+len(pv.Live2D.Bindings) != 0 || pv.Live2D.ModelChanged {
		t.Fatalf("builtin preview must not expose incremental diffs, got %+v", pv.Live2D)
	}
	if _, err := dst.svc.ImportBundleIncremental(ctx, zipPath, IncrementalImportOptions{}); !errors.Is(err, ErrInvalidBundle) || !strings.Contains(err.Error(), "内置模型") {
		t.Fatalf("expected incremental import against builtin model rejected, got %v", err)
	}
	res, err := dst.svc.ImportBundle(ctx, zipPath, ImportOptions{OverwriteExisting: true})
	if err != nil {
		t.Fatalf("overwrite builtin bundle should import as new private model: %v", err)
	}
	if res.Live2D == nil || res.Live2D.Builtin || !strings.HasPrefix(res.Live2D.ID, live2d.PrivateModelPrefix) {
		t.Fatalf("expected overwrite to create a new private model copy, got %+v", res.Live2D)
	}
}

func rewriteBundleZipDropVoicePackMeta(t *testing.T, srcZip, dstZip string) {
	t.Helper()
	zr, err := zip.OpenReader(srcZip)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out, err := os.Create(dstZip)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(out)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rc, oErr := f.Open()
		if oErr != nil {
			t.Fatal(oErr)
		}
		data, rErr := io.ReadAll(rc)
		_ = rc.Close()
		if rErr != nil {
			t.Fatal(rErr)
		}
		if f.Name == manifestFileName {
			var m protocol.BundleManifest
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			m.VoicePack = nil
			raw, err := json.Marshal(&m)
			if err != nil {
				t.Fatal(err)
			}
			data = append(raw, '\n')
		}
		if err := writeZipBytes(zw, f.Name, data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestIncrementalVoicePackUsesSourceManifestIDWhenBundleMetaMissing(t *testing.T) {
	ctx := context.Background()
	src := newTestBundleEnv(t, false, false)
	seedMinimalPack(t, filepath.Join(src.root, "packs"), "local-kui-voice", "源语音包")
	if _, err := src.packs.SaveVoicePackScripts(ctx, "local-kui-voice", protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{{Slot: "greet", Label: "打招呼", Lines: []protocol.VoicePackLineInput{
			{ID: "greet_01", Text: "你好呀"}, {ID: "greet_02", Text: "早上好"},
		}}},
	}); err != nil {
		t.Fatal(err)
	}
	zip1, _ := exportBundleZipFile(t, src.svc, protocol.BundleExportRequest{VoicePackID: "local-kui-voice", ArchiveName: "vp-meta"})
	stripped := filepath.Join(t.TempDir(), "vp-no-meta.zip")
	rewriteBundleZipDropVoicePackMeta(t, zip1, stripped)

	dst := newTestBundleEnv(t, false, false)
	seedMinimalPack(t, filepath.Join(dst.root, "packs"), "local-kui-voice", "本机语音包")
	if _, err := dst.packs.SaveVoicePackScripts(ctx, "local-kui-voice", protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{{Slot: "greet", Label: "打招呼", Lines: []protocol.VoicePackLineInput{
			{ID: "greet_01", Text: "你好呀"}, {ID: "greet_local", Text: "本机台词"},
		}}},
	}); err != nil {
		t.Fatal(err)
	}
	pv, err := dst.svc.PreviewBundle(ctx, stripped)
	if err != nil || pv.VoicePack == nil || !pv.VoicePack.Exists || pv.VoicePack.ID != "local-kui-voice" {
		t.Fatalf("expected preview to resolve source pack id, got %+v err=%v", pv.VoicePack, err)
	}
	res, err := dst.svc.ImportBundleIncremental(ctx, stripped, IncrementalImportOptions{})
	if err != nil {
		t.Fatalf("incremental import: %v", err)
	}
	if res.VoicePack == nil || res.VoicePack.ID != "local-kui-voice" || res.Applied == nil || !reflect.DeepEqual(res.Applied.VoiceLines, []string{"greet/greet_02"}) {
		t.Fatalf("expected merge into existing local-kui-voice, got %+v", res)
	}
	view, err := dst.packs.GetVoicePack(ctx, "local-kui-voice", false)
	if err != nil {
		t.Fatal(err)
	}
	lines := map[string]string{}
	for _, sl := range view.Slots {
		for _, ln := range sl.Lines {
			lines[ln.ID] = ln.Text
		}
	}
	if lines["greet_02"] != "早上好" || lines["greet_local"] != "本机台词" {
		t.Fatalf("expected greet_02 merged and local line kept, got %v", lines)
	}
	list, err := dst.packs.ListPacks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, p := range list.Items {
		if strings.HasPrefix(p.ID, "local-kui-voice") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected no duplicate voice pack created, got %d packs", count)
	}
}

func TestBundleExportsAndImportsLargeMinigameAboveLegacyEntryCap(t *testing.T) {
	ctx := context.Background()
	src := newTestBundleEnv(t, false, false)

	makeGameZip := func(id string, totalFiles int) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		manifest := fmt.Sprintf(`{
			"protocolVersion": 1,
			"id": %q,
			"name": "大包测试",
			"version": "1.0.0",
			"entry": "index.html",
			"controls": ["方向键"],
			"frame": { "orientation": "portrait", "baseWidth": 360, "baseHeight": 560 },
			"events": []
		}`, id)
		write := func(name, body string) {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatalf("create %s: %v", name, err)
			}
			if _, err := io.WriteString(w, body); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
		}
		write("game.json", manifest)
		write("index.html", "<!doctype html><html><body>ok</body></html>")
		for i := 0; i < totalFiles-2; i++ {
			write(fmt.Sprintf("js/f_%04d.js", i), "1;\n")
		}
		if err := zw.Close(); err != nil {
			t.Fatalf("close zip: %v", err)
		}
		return buf.Bytes()
	}

	// 3 private games × 800 files = 2,400+ zip entries (> legacy 2048 bundle cap).
	gameIDs := []string{"local-large-a", "local-large-b", "local-large-c"}
	for _, gid := range gameIDs {
		raw := makeGameZip(gid, 800)
		if _, err := src.minigames.ImportZip(ctx, bytes.NewReader(raw), int64(len(raw)), "", "muxiaokui", false); err != nil {
			t.Fatalf("seed %s: %v", gid, err)
		}
	}

	var bundleBuf bytes.Buffer
	if _, err := src.svc.ExportBundle(ctx, protocol.BundleExportRequest{MinigameIDs: gameIDs}, &bundleBuf); err != nil {
		t.Fatalf("ExportBundle(large minigames): %v", err)
	}
	bundlePath := filepath.Join(t.TempDir(), "large-games.zip")
	if err := os.WriteFile(bundlePath, bundleBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write bundle zip: %v", err)
	}

	dst := newTestBundleEnv(t, false, false)
	pv, err := dst.svc.PreviewBundle(ctx, bundlePath)
	if err != nil {
		t.Fatalf("PreviewBundle(large minigames > 2048 entries): %v", err)
	}
	if len(pv.Minigames) != 3 {
		t.Fatalf("expected 3 previewed minigames, got %d", len(pv.Minigames))
	}
	res, err := dst.svc.ImportBundleIncremental(ctx, bundlePath, IncrementalImportOptions{})
	if err != nil {
		t.Fatalf("ImportBundleIncremental(large minigames): %v", err)
	}
	if !containsString(res.Includes, protocol.BundleFolderMinigames) {
		t.Fatalf("expected minigames in includes, got %v", res.Includes)
	}
	for _, gid := range gameIDs {
		got, _, exists, dErr := dst.minigames.DescribeLocalGame(ctx, gid)
		if dErr != nil || !exists || got.ID != gid {
			t.Fatalf("expected imported %s on receiver: exists=%v err=%v", gid, exists, dErr)
		}
	}
}
