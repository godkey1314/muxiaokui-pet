package petassets

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"muxiaokui-companion/internal/protocol"
)

func copyTreeForTest(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(p string, info os.FileInfo, wErr error) error {
		if wErr != nil {
			return wErr
		}
		rel, rErr := filepath.Rel(src, p)
		if rErr != nil {
			return rErr
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, oErr := os.Open(p)
		if oErr != nil {
			return oErr
		}
		defer in.Close()
		out, cErr := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if cErr != nil {
			return cErr
		}
		_, cpErr := io.Copy(out, in)
		clErr := out.Close()
		if cpErr != nil {
			return cpErr
		}
		return clErr
	})
	if err != nil {
		t.Fatalf("copyTreeForTest: %v", err)
	}
}

func TestAssetSnapshotMatchesSourceDirAndDetectsChanges(t *testing.T) {
	ctx := context.Background()
	settings := &memPetSettings{data: map[string]string{}}
	rootMgr := NewManager(t.TempDir())
	rootMgr.SetSettingsStore(settings)
	charMgr, err := rootMgr.ForCharacter("local-kui")
	if err != nil {
		t.Fatalf("ForCharacter: %v", err)
	}
	pngData := makeTestPNG(t, 24, 24)
	if _, err := charMgr.SaveItemCategories(ctx, protocol.UpdatePetItemCategoriesRequest{
		Categories: []protocol.PetItemCategorySpec{{ID: "weapon", Label: "兵器", Icon: "⚔️"}},
	}); err != nil {
		t.Fatalf("SaveItemCategories: %v", err)
	}
	if _, err := charMgr.CreateItem(ctx, CreateItemInput{
		ID: "bamboo_leaf", Name: "竹叶发饰", Category: "weapon",
		Frames: []UploadedFrame{{OrigFilename: "a.png", Data: pngData}, {OrigFilename: "b.png", Data: pngData}},
	}); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if _, err := charMgr.CreateAnimation(ctx, CreateAnimationInput{
		ID: "wave", Name: "招手", Kind: "pose_override",
		Frames: []UploadedFrame{{OrigFilename: "w.png", Data: pngData}},
	}); err != nil {
		t.Fatalf("CreateAnimation: %v", err)
	}
	rulesReq := protocol.UpdatePetRulesRequest{
		StateVars: []protocol.PetStateVarSpec{{Key: "mood_pts", Label: "好感", Type: "number", DefaultValue: 3}},
		Rules: []protocol.PetInteractionRule{{
			ID: "poke_leaf", Name: "戳头掉竹叶", Enabled: true, CooldownMS: 1000, Weight: 10,
			Triggers: []protocol.PetRuleTrigger{{Type: "poke"}},
			Steps:    []protocol.PetRuleStep{{DurationMS: 1000, BubbleText: "竹叶晃了一下"}},
		}},
	}
	if _, err := charMgr.SaveRules(ctx, rulesReq); err != nil {
		t.Fatalf("SaveRules: %v", err)
	}
	localSnap, err := charMgr.AssetSnapshot(ctx)
	if err != nil {
		t.Fatalf("AssetSnapshot: %v", err)
	}
	if len(localSnap.Items) != 1 || len(localSnap.Animations) != 1 || len(localSnap.Categories) != 1 || len(localSnap.Rules) != 1 || len(localSnap.StateVars) != 1 {
		t.Fatalf("unexpected local snapshot sizes: %+v", localSnap)
	}

	// A bundle-shaped copy of the same character content (catalog + frames + rules.json) must hash identically.
	copyRoot := filepath.Join(t.TempDir(), "pet-assets")
	copyTreeForTest(t, charMgr.RootDir(), copyRoot)
	rulesRaw, err := json.Marshal(rulesReq)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(copyRoot, "rules.json"), rulesRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	srcSnap, err := SnapshotFromBundleDir(copyRoot)
	if err != nil {
		t.Fatalf("SnapshotFromBundleDir: %v", err)
	}
	if !reflect.DeepEqual(localSnap, srcSnap) {
		t.Fatalf("identical content must yield identical snapshots:\nlocal=%+v\nsrc=%+v", localSnap, srcSnap)
	}

	// Editing one frame byte flips only that item's hash.
	frameDir := filepath.Join(copyRoot, itemsDirName, "bamboo_leaf")
	entries, err := os.ReadDir(frameDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("read item frame dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(frameDir, entries[0].Name()), makeTestPNG(t, 32, 24), 0o644); err != nil {
		t.Fatal(err)
	}
	changedSnap, err := SnapshotFromBundleDir(copyRoot)
	if err != nil {
		t.Fatalf("SnapshotFromBundleDir after frame edit: %v", err)
	}
	if changedSnap.Items[0].Hash == localSnap.Items[0].Hash {
		t.Fatalf("item hash must change when frame bytes change")
	}
	if changedSnap.Animations[0].Hash != localSnap.Animations[0].Hash || changedSnap.Rules[0].Hash != localSnap.Rules[0].Hash {
		t.Fatalf("untouched animation/rule hashes must stay stable")
	}
}

func TestMergeCharacterAssetsFromDirIncremental(t *testing.T) {
	ctx := context.Background()
	settings := &memPetSettings{data: map[string]string{}}
	rootMgr := NewManager(t.TempDir())
	rootMgr.SetSettingsStore(settings)
	charMgr, err := rootMgr.ForCharacter("local-kui")
	if err != nil {
		t.Fatalf("ForCharacter: %v", err)
	}
	pngOld := makeTestPNG(t, 24, 24)
	pngNew := makeTestPNG(t, 32, 24)

	// Local state: category weapon, item_keep + item_local, anim_old, rules rule_keep + rule_local.
	if _, err := charMgr.SaveItemCategories(ctx, protocol.UpdatePetItemCategoriesRequest{
		Categories: []protocol.PetItemCategorySpec{{ID: "weapon", Label: "兵器", Icon: "⚔️"}},
	}); err != nil {
		t.Fatalf("SaveItemCategories: %v", err)
	}
	if _, err := charMgr.CreateItem(ctx, CreateItemInput{ID: "item_keep", Name: "旧名字", Category: "weapon", Frames: []UploadedFrame{{OrigFilename: "k.png", Data: pngOld}}}); err != nil {
		t.Fatalf("CreateItem item_keep: %v", err)
	}
	if _, err := charMgr.CreateItem(ctx, CreateItemInput{ID: "item_local", Name: "本机独有", Category: "food", Frames: []UploadedFrame{{OrigFilename: "l.png", Data: pngOld}}}); err != nil {
		t.Fatalf("CreateItem item_local: %v", err)
	}
	if _, err := charMgr.CreateAnimation(ctx, CreateAnimationInput{ID: "anim_old", Name: "旧演出", Kind: "pose_override", Frames: []UploadedFrame{{OrigFilename: "a.png", Data: pngOld}}}); err != nil {
		t.Fatalf("CreateAnimation anim_old: %v", err)
	}
	if _, err := charMgr.SaveRules(ctx, protocol.UpdatePetRulesRequest{
		StateVars: []protocol.PetStateVarSpec{{Key: "mood_pts", Label: "好感", Type: "number", DefaultValue: 3}},
		Rules: []protocol.PetInteractionRule{
			{ID: "rule_keep", Name: "保留规则", Enabled: true, CooldownMS: 1000, Weight: 10, Triggers: []protocol.PetRuleTrigger{{Type: "poke"}}, Steps: []protocol.PetRuleStep{{DurationMS: 1000, BubbleText: "旧"}}},
			{ID: "rule_local", Name: "本机规则", Enabled: true, CooldownMS: 1000, Weight: 20, Triggers: []protocol.PetRuleTrigger{{Type: "poke"}}, Steps: []protocol.PetRuleStep{{DurationMS: 1000, BubbleText: "本机"}}},
		},
	}); err != nil {
		t.Fatalf("SaveRules: %v", err)
	}

	// Source bundle directory built by a separate manager + rules.json.
	srcRoot := filepath.Join(t.TempDir(), "pet-assets")
	srcMgr := NewManager(srcRoot)
	if _, err := srcMgr.SaveItemCategories(ctx, protocol.UpdatePetItemCategoriesRequest{
		Categories: []protocol.PetItemCategorySpec{
			{ID: "weapon", Label: "兵器", Icon: "⚔️"},
			{ID: "tool", Label: "工具", Icon: "🔧"},
		},
	}); err != nil {
		t.Fatalf("src SaveItemCategories: %v", err)
	}
	if _, err := srcMgr.CreateItem(ctx, CreateItemInput{ID: "item_keep", Name: "新名字", Category: "weapon", Frames: []UploadedFrame{{OrigFilename: "k.png", Data: pngNew}}}); err != nil {
		t.Fatalf("src CreateItem item_keep: %v", err)
	}
	if _, err := srcMgr.CreateItem(ctx, CreateItemInput{ID: "item_new", Name: "源新增物品", Category: "tool", Frames: []UploadedFrame{{OrigFilename: "n.png", Data: pngNew}}}); err != nil {
		t.Fatalf("src CreateItem item_new: %v", err)
	}
	if _, err := srcMgr.CreateAnimation(ctx, CreateAnimationInput{ID: "anim_new", Name: "新演出", Kind: "pose_override", Frames: []UploadedFrame{{OrigFilename: "an.png", Data: pngNew}}}); err != nil {
		t.Fatalf("src CreateAnimation anim_new: %v", err)
	}
	srcRules := protocol.UpdatePetRulesRequest{
		StateVars: []protocol.PetStateVarSpec{
			{Key: "mood_pts", Label: "好感", Type: "number", DefaultValue: 9},
			{Key: "var_new", Label: "新变量", Type: "number", DefaultValue: 1},
		},
		Rules: []protocol.PetInteractionRule{
			{ID: "rule_keep", Name: "保留规则改", Enabled: true, CooldownMS: 1000, Weight: 99, Triggers: []protocol.PetRuleTrigger{{Type: "poke"}}, Steps: []protocol.PetRuleStep{{DurationMS: 1000, BubbleText: "新"}}},
			{ID: "rule_new", Name: "新规则", Enabled: true, CooldownMS: 1000, Weight: 15, Triggers: []protocol.PetRuleTrigger{{Type: "poke"}}, Steps: []protocol.PetRuleStep{{DurationMS: 1000, BubbleText: "源"}}},
		},
	}
	srcRulesRaw, err := json.Marshal(srcRules)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "rules.json"), srcRulesRaw, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Apply only item_keep + rule_new + var_new.
	sum1, err := charMgr.MergeCharacterAssetsFromDir(ctx, srcRoot, protocol.BundleSelection{
		Items:     []string{"item_keep"},
		Rules:     []string{"rule_new"},
		StateVars: []string{"var_new"},
	}, false)
	if err != nil {
		t.Fatalf("MergeCharacterAssetsFromDir #1: %v", err)
	}
	if !reflect.DeepEqual(sum1.Items, []string{"item_keep"}) {
		t.Fatalf("sum1.Items = %v", sum1.Items)
	}
	if len(sum1.Animations) != 0 || len(sum1.Rules) != 1 || sum1.Rules[0] != "rule_new" || len(sum1.StateVars) != 1 || sum1.StateVars[0] != "var_new" {
		t.Fatalf("unexpected sum1: %+v", sum1)
	}
	items1, err := charMgr.ListItems(ctx)
	if err != nil {
		t.Fatal(err)
	}
	itemNames := map[string]string{}
	for _, it := range items1.Items {
		itemNames[it.ID] = it.Name
	}
	if itemNames["item_keep"] != "新名字" || itemNames["item_local"] != "本机独有" {
		t.Fatalf("items after merge #1: %v", itemNames)
	}
	if _, exists := itemNames["item_new"]; exists {
		t.Fatalf("unselected item_new must not be added")
	}
	// Frame bytes of item_keep must equal the source png.
	var keepFrameName string
	for _, it := range items1.Items {
		if it.ID == "item_keep" && len(it.Frames) > 0 {
			keepFrameName = it.Frames[0].Filename
		}
	}
	viewKeep, err := charMgr.ResolveItemFrame("item_keep", keepFrameName)
	if err != nil {
		t.Fatalf("ResolveItemFrame: %v", err)
	}
	gotFrame, err := os.ReadFile(viewKeep.Path)
	if err != nil || string(gotFrame) != string(pngNew) {
		t.Fatalf("item_keep frame bytes should match source (err=%v)", err)
	}
	anims1, err := charMgr.ListAnimations(ctx)
	if err != nil || len(anims1.Items) != 1 || anims1.Items[0].ID != "anim_old" {
		t.Fatalf("animations after merge #1 should only contain anim_old, got %+v err=%v", anims1.Items, err)
	}
	rules1, err := charMgr.ListRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ruleByID := map[string]protocol.PetInteractionRule{}
	for _, r := range rules1.Rules {
		ruleByID[r.ID] = r
	}
	if len(ruleByID) != 3 || ruleByID["rule_keep"].Weight != 10 || ruleByID["rule_local"].Weight != 20 || ruleByID["rule_new"].Weight != 15 {
		t.Fatalf("rules after merge #1 unexpected: %+v", rules1.Rules)
	}
	varByKey := map[string]float64{}
	for _, v := range rules1.StateVars {
		if f, ok := v.DefaultValue.(float64); ok {
			varByKey[v.Key] = f
		}
	}
	if len(rules1.StateVars) != 2 || varByKey["mood_pts"] != 3 || varByKey["var_new"] != 1 {
		t.Fatalf("state vars after merge #1 unexpected: %+v", rules1.StateVars)
	}
	cats1, err := charMgr.ListItems(ctx)
	if err != nil {
		t.Fatal(err)
	}
	catIDs := map[string]bool{}
	for _, c := range cats1.Categories {
		catIDs[c.ID] = true
	}
	if !catIDs["weapon"] || catIDs["tool"] {
		t.Fatalf("categories after merge #1 unexpected: %+v", cats1.Categories)
	}

	// 2. Apply remaining selected entries: item_new (auto-adds tool category), anim_new, rule_keep, mood_pts.
	sum2, err := charMgr.MergeCharacterAssetsFromDir(ctx, srcRoot, protocol.BundleSelection{
		Items:      []string{"item_new"},
		Animations: []string{"anim_new"},
		Rules:      []string{"rule_keep"},
		StateVars:  []string{"mood_pts"},
	}, false)
	if err != nil {
		t.Fatalf("MergeCharacterAssetsFromDir #2: %v", err)
	}
	if !reflect.DeepEqual(sum2.Items, []string{"item_new"}) || !reflect.DeepEqual(sum2.Animations, []string{"anim_new"}) {
		t.Fatalf("unexpected sum2: %+v", sum2)
	}
	if !reflect.DeepEqual(sum2.ItemCategories, []string{"tool"}) {
		t.Fatalf("expected item-referenced category tool auto-added, got %v", sum2.ItemCategories)
	}
	items2, _ := charMgr.ListItems(ctx)
	gotCats := map[string]bool{}
	for _, c := range items2.Categories {
		gotCats[c.ID] = true
	}
	if len(items2.Items) != 3 || !gotCats["tool"] {
		t.Fatalf("after merge #2 expected 3 items and tool category, got items=%d cats=%v", len(items2.Items), gotCats)
	}
	anims2, _ := charMgr.ListAnimations(ctx)
	if len(anims2.Items) != 2 {
		t.Fatalf("expected 2 animations after merge #2, got %+v", anims2.Items)
	}
	rules2, _ := charMgr.ListRules(ctx)
	r2ByID := map[string]protocol.PetInteractionRule{}
	for _, r := range rules2.Rules {
		r2ByID[r.ID] = r
	}
	if r2ByID["rule_keep"].Weight != 99 || r2ByID["rule_new"].Weight != 15 || len(r2ByID) != 3 {
		t.Fatalf("rules after merge #2 unexpected: %+v", rules2.Rules)
	}
	for _, v := range rules2.StateVars {
		if v.Key == "mood_pts" {
			if f, ok := v.DefaultValue.(float64); !ok || f != 9 {
				t.Fatalf("expected mood_pts default 9 after merge #2, got %+v", v.DefaultValue)
			}
		}
	}
}
