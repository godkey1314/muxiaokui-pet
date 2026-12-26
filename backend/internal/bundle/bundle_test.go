package bundle

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/minigame"
	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/petassets"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

type stubPersonaStore struct {
	mu             sync.Mutex
	dshInstalled   bool
	dshReady       bool
	active         string
	cards          []protocol.DSHPersonaCardView
	applied        map[string]string
	staged         map[string]string
	stagedActivate map[string]bool
	applyErr       error
}

func (s *stubPersonaStore) ListPersonas(_ context.Context) protocol.DSHPersonaListResponse {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]protocol.DSHPersonaCardView, len(s.cards))
	copy(out, s.cards)
	return protocol.DSHPersonaListResponse{
		DSHInstalled: s.dshInstalled,
		DSHReady:     s.dshReady,
		Active:       s.active,
		Cards:        out,
	}
}

func (s *stubPersonaStore) ApplyOrStagePersona(_ context.Context, name, content string, activate bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.applyErr != nil {
		return false, s.applyErr
	}
	if s.applied == nil {
		s.applied = make(map[string]string)
	}
	if s.staged == nil {
		s.staged = make(map[string]string)
	}
	if s.stagedActivate == nil {
		s.stagedActivate = make(map[string]bool)
	}
	if s.dshInstalled && s.dshReady {
		s.applied[name] = content
		if activate {
			s.active = name
		}
		return false, nil
	}
	s.staged[name] = content
	s.stagedActivate[name] = activate
	return true, nil
}

func makeBundleTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	img.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 100, B: 80, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeBundleTestWAV() []byte {
	sampleRate := 24000
	numSamples := 24000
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
		val := int16(2400)
		if (i/16)%2 == 1 {
			val = -2400
		}
		binary.LittleEndian.PutUint16(buf[44+i*2:46+i*2], uint16(val))
	}
	return buf
}

func seedMinimalLive2DModel(t *testing.T, rootDir, id, name string) {
	t.Helper()
	dir := filepath.Join(rootDir, id)
	if err := os.MkdirAll(filepath.Join(dir, "textures"), 0o755); err != nil {
		t.Fatalf("mkdir live2d: %v", err)
	}
	model3 := `{"Version":3,"FileReferences":{"Moc":"char.moc3","Textures":["textures/tex0.png"]}}`
	if err := os.WriteFile(filepath.Join(dir, "char.model3.json"), []byte(model3), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "char.moc3"), []byte("MOC3stub-binary-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "textures", "tex0.png"), makeBundleTestPNG(t), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := `{"id":"` + id + `","name":"` + name + `","description":"测试角色模型","entryFile":"char.model3.json"}`
	if err := os.WriteFile(filepath.Join(dir, "live2d-meta.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedMinimalPack(t *testing.T, packsDir, id, name string) {
	t.Helper()
	dir := filepath.Join(packsDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"` + id + `","name":"` + name + `","version":"0.1.0","description":"测试语音包","voice":{"refAudio":"ref.wav","refText":"你好呀，我是测试音色"}}`
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ref.wav"), makeBundleTestWAV(), 0o644); err != nil {
		t.Fatal(err)
	}
}

type testBundleEnv struct {
	root      string
	store     *store.Store
	live2d    *live2d.Manager
	petAssets *petassets.Manager
	packs     *pack.Loader
	minigames *minigame.Manager
	personas  *stubPersonaStore
	svc       *Service
}

func newTestBundleEnv(t *testing.T, dshInstalled, dshReady bool) *testBundleEnv {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	l2d := live2d.NewManager(filepath.Join(root, "live2d"), st)
	pa := petassets.NewManager(filepath.Join(root, "pet-assets"))
	pa.SetSettingsStore(st)
	pk := pack.NewLoader(filepath.Join(root, "packs"), st)
	mg := minigame.NewManager(filepath.Join(root, "minigames"), st)
	ps := &stubPersonaStore{
		dshInstalled: dshInstalled,
		dshReady:     dshReady,
	}
	svc := NewService(l2d, pa, pk, mg, ps, nil, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return &testBundleEnv{
		root:      root,
		store:     st,
		live2d:    l2d,
		petAssets: pa,
		packs:     pk,
		minigames: mg,
		personas:  ps,
		svc:       svc,
	}
}

func TestExportAndImportThreeFolderBundleEndToEnd(t *testing.T) {
	ctx := context.Background()
	src := newTestBundleEnv(t, true, true)

	// Seed source creator environment with custom Live2D, display scale 0.35, isolated items/rules, voice pack, and DSH persona.
	seedMinimalLive2DModel(t, filepath.Join(src.root, "live2d"), "local-kui", "沐小葵创作版")
	if err := src.live2d.SetDisplayPref(ctx, "local-kui", protocol.Live2DDisplayConfig{Scale: 0.35, OffsetX: 0.1, OffsetY: -0.05}); err != nil {
		t.Fatalf("SetDisplayPref: %v", err)
	}
	kuiAssets, err := src.petAssets.ForCharacter("local-kui")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := kuiAssets.SaveItemCategories(ctx, protocol.UpdatePetItemCategoriesRequest{
		Categories: []protocol.PetItemCategorySpec{
			{ID: "weapon", Label: "兵器", Icon: "⚔️"},
		},
	}); err != nil {
		t.Fatalf("SaveItemCategories: %v", err)
	}
	if _, err := kuiAssets.CreateItem(ctx, petassets.CreateItemInput{
		ID:       "bamboo_leaf",
		Name:     "竹叶发饰",
		Category: "weapon",
		Frames:   []petassets.UploadedFrame{{OrigFilename: "leaf.png", Data: makeBundleTestPNG(t)}},
	}); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	baseFPS := 6.0
	maxFPS := 18.0
	tapBoost := 2.5
	zeroDecay := 0.0
	if _, err := kuiAssets.SaveRules(ctx, protocol.UpdatePetRulesRequest{
		StateVars: []protocol.PetStateVarSpec{{Key: "mood_pts", Label: "好感", Type: "number", DefaultValue: 3}},
		Rules: []protocol.PetInteractionRule{
			{
				ID:            "poke_leaf",
				Name:          "戳头掉竹叶",
				Enabled:       true,
				CooldownMS:    1000,
				Weight:        10,
				Triggers:      []protocol.PetRuleTrigger{{Type: "poke"}},
				ConditionMode: "any",
				Conditions:    []protocol.PetRuleCondition{{VarKey: "mood_pts", Op: "gte", Value: 1}},
				Steps:         []protocol.PetRuleStep{{Kind: "perform", DurationMS: 1200, PerformanceID: "perf_poke", BubbleText: "竹叶晃了一下"}},
				AfterEffects:  []protocol.PetRuleEffect{{Type: "set_var", VarKey: "mood_pts", Value: 5}},
			},
			{
				ID:         "bamboo_dance",
				Name:       "竹叶舞",
				Enabled:    true,
				CooldownMS: 1000,
				Weight:     100,
				Triggers: []protocol.PetRuleTrigger{
					{Type: "item_drop", ItemID: "bamboo_leaf", Zone: "any"},
					{Type: "item_tease", ItemID: "bamboo_leaf", Zone: "any"},
				},
				Steps: []protocol.PetRuleStep{
					{
						Kind:          "interactive",
						PerformanceID: "pose_bamboo_spin",
						BubbleText:    "竹叶加速旋转",
						Interactive: &protocol.PetInteractiveStepConfig{
							Mode:        "tap_accelerate",
							ExitMode:    "all",
							BaseFPS:     &baseFPS,
							MaxFPS:      &maxFPS,
							TapBoost:    &tapBoost,
							DecayPerSec: &zeroDecay,
							ExitConditions: []protocol.PetInteractiveExitCondition{
								{Metric: "tap_count", Op: "gte", Value: 5},
								{Metric: "elapsed_sec", Op: "gte", Value: 10},
							},
						},
					},
				},
				AfterEffects: []protocol.PetRuleEffect{{Type: "reset_var", VarKey: "mood_pts"}},
				AfterSteps:   []protocol.PetRuleStep{{Kind: "perform", DurationMS: 1800, PerformanceID: "perf_finish", BubbleText: "跳完啦！"}},
			},
		},
	}); err != nil {
		t.Fatalf("SaveRules: %v", err)
	}
	if err := src.minigames.ImportCharacterBindingsJSON(ctx, "local-kui", []byte(`{
		"protocol_demo": {
			"globalThrottleMs": 3200,
			"bindings": [
				{
					"eventId": "round_start",
					"enabled": true,
					"mode": "custom",
					"cooldownMs": 0,
					"custom": { "bubbleText": "开局加油！", "performanceId": "perf_cheer", "durationMs": 2200 }
				},
				{
					"eventKey": "catch_goldfish",
					"enabled": true,
					"mode": "custom",
					"cooldownMs": 500,
					"custom": { "bubbleText": "钓到大金鱼！", "performanceId": "perf_cheer", "durationMs": 2600 }
				}
			]
		}
	}`)); err != nil {
		t.Fatalf("seed minigame bindings: %v", err)
	}
	seedMinimalPack(t, filepath.Join(src.root, "packs"), "local-kui-voice", "沐小葵语音包")
	src.personas.cards = []protocol.DSHPersonaCardView{
		{Name: "沐小葵", Content: "# 沐小葵人设\n住在大竹海的女孩", Active: true},
	}

	// 1. Export all 3 folders into one ZIP and verify exact 3-folder ZIP layout.
	zipPath := filepath.Join(t.TempDir(), "kui-full.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := src.svc.ExportBundle(ctx, protocol.BundleExportRequest{
		Live2DModelID: "local-kui",
		VoicePackID:   "local-kui-voice",
		PersonaName:   "沐小葵",
		ArchiveName:   "kui-full",
	}, f)
	_ = f.Close()
	if err != nil {
		t.Fatalf("ExportBundle all-3 failed: %v", err)
	}
	if len(manifest.Includes) != 3 {
		t.Fatalf("expected 3 folders included, got %+v", manifest.Includes)
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	var sawLive2D, sawVoice, sawPersona, sawBundleJSON, sawMinigameBindings bool
	for _, zf := range zr.File {
		switch {
		case zf.Name == "bundle.json":
			sawBundleJSON = true
		case zf.Name == "live2d/minigame-bindings.json":
			sawLive2D = true
			sawMinigameBindings = true
		case strings.HasPrefix(zf.Name, "live2d/"):
			sawLive2D = true
		case strings.HasPrefix(zf.Name, "voice-pack/"):
			sawVoice = true
		case strings.HasPrefix(zf.Name, "dsh-persona/"):
			sawPersona = true
		}
	}
	_ = zr.Close()
	if !sawBundleJSON || !sawLive2D || !sawVoice || !sawPersona || !sawMinigameBindings {
		t.Fatalf("zip missing expected 3-folder structure or minigame-bindings.json: manifest=%v live2d=%v voice=%v persona=%v mgBindings=%v", sawBundleJSON, sawLive2D, sawVoice, sawPersona, sawMinigameBindings)
	}

	// 2. Import into a fresh receiver WITHOUT DSH installed -> Live2D+assets+rules & voice pack imported, persona staged!
	dst := newTestBundleEnv(t, false, false)
	seedMinimalLive2DModel(t, filepath.Join(dst.root, "live2d"), "muxiaokui", "默认沐小葵")
	seedMinimalPack(t, filepath.Join(dst.root, "packs"), "local-default", "默认包")

	res, err := dst.svc.ImportBundle(ctx, zipPath, ImportOptions{})
	if err != nil {
		t.Fatalf("ImportBundle into receiver failed: %v", err)
	}
	if res.DetectedFormat != "bundle" || res.Live2D == nil || res.VoicePack == nil || res.PersonaName != "沐小葵" || !res.PersonaStaged {
		t.Fatalf("unexpected import result: %+v", res)
	}
	if res.Live2D.Display.Scale != 0.35 {
		t.Fatalf("expected restored scale 0.35, got %v", res.Live2D.Display.Scale)
	}
	// Verify character-isolated items & rules were restored strictly for imported character, NOT default muxiaokui.
	importedAssets, err := dst.petAssets.ForCharacter(res.Live2D.ID)
	if err != nil {
		t.Fatal(err)
	}
	items, err := importedAssets.ListItems(ctx)
	if err != nil || len(items.Items) != 1 || items.Items[0].ID != "bamboo_leaf" || items.Items[0].Category != "weapon" {
		t.Fatalf("expected bamboo_leaf(weapon) imported for %s, got err=%v items=%+v", res.Live2D.ID, err, items.Items)
	}
	hasWeaponCat := false
	for _, cat := range items.Categories {
		if cat.ID == "weapon" && cat.Label == "兵器" {
			hasWeaponCat = true
		}
	}
	if !hasWeaponCat {
		t.Fatalf("expected custom item category 'weapon' round-tripped, got %+v", items.Categories)
	}
	rules, err := importedAssets.ListRules(ctx)
	if err != nil || len(rules.Rules) != 2 || rules.Rules[0].ID != "poke_leaf" || rules.Rules[1].ID != "bamboo_dance" {
		t.Fatalf("expected poke_leaf & bamboo_dance rules imported for %s, got err=%v rules=%+v", res.Live2D.ID, err, rules.Rules)
	}
	if rules.Rules[0].ConditionMode != "any" || len(rules.Rules[0].AfterEffects) != 1 || rules.Rules[0].Steps[0].PerformanceID != "perf_poke" {
		t.Fatalf("expected poke_leaf conditionMode=any, performanceId & afterEffects round-tripped, got %+v", rules.Rules[0])
	}
	danceRule := rules.Rules[1]
	if len(danceRule.Triggers) != 2 || len(danceRule.Steps) != 1 || danceRule.Steps[0].PerformanceID != "pose_bamboo_spin" || danceRule.Steps[0].Interactive == nil ||
		danceRule.Steps[0].Interactive.BaseFPS == nil || *danceRule.Steps[0].Interactive.BaseFPS != 6 ||
		danceRule.Steps[0].Interactive.MaxFPS == nil || *danceRule.Steps[0].Interactive.MaxFPS != 18 ||
		danceRule.Steps[0].Interactive.TapBoost == nil || *danceRule.Steps[0].Interactive.TapBoost != 2.5 ||
		danceRule.Steps[0].Interactive.DecayPerSec == nil || *danceRule.Steps[0].Interactive.DecayPerSec != 0 ||
		danceRule.Steps[0].Interactive.ExitMode != "all" || len(danceRule.Steps[0].Interactive.ExitConditions) != 2 ||
		len(danceRule.AfterSteps) != 1 || danceRule.AfterSteps[0].PerformanceID != "perf_finish" {
		t.Fatalf("expected 4-stage interactive rule round-tripped losslessly, got rule=%+v", danceRule)
	}
	defaultItems, _ := dst.petAssets.ListItems(ctx)
	if len(defaultItems.Items) != 0 {
		t.Fatalf("default muxiaokui items must remain isolated and empty, got %+v", defaultItems.Items)
	}
	// Verify character-isolated minigame companion bindings were restored for imported character only
	// and normalized legacy eventId -> eventKey alongside custom eventKey.
	restoredBindings, hasBindings, bErr := dst.minigames.ExportCharacterBindingsJSON(ctx, res.Live2D.ID)
	if bErr != nil || !hasBindings || strings.Contains(string(restoredBindings), `"eventId"`) {
		t.Fatalf("expected canonical minigame-bindings.json restored for %s, got has=%v err=%v raw=%s", res.Live2D.ID, hasBindings, bErr, string(restoredBindings))
	}
	var parsedBindings map[string]protocol.MinigameBindingsConfig
	if err := json.Unmarshal(restoredBindings, &parsedBindings); err != nil {
		t.Fatalf("unmarshal restored minigame-bindings.json: %v", err)
	}
	demoCfg, ok := parsedBindings["protocol_demo"]
	if !ok || len(demoCfg.Bindings) != 2 ||
		demoCfg.Bindings[0].EventKey != "round_start" || demoCfg.Bindings[0].Custom == nil || demoCfg.Bindings[0].Custom.BubbleText != "开局加油！" || demoCfg.Bindings[0].Custom.PerformanceID != "perf_cheer" ||
		demoCfg.Bindings[1].EventKey != "catch_goldfish" || demoCfg.Bindings[1].Custom == nil || demoCfg.Bindings[1].Custom.BubbleText != "钓到大金鱼！" || demoCfg.Bindings[1].Custom.PerformanceID != "perf_cheer" {
		t.Fatalf("unexpected restored minigame bindings: %+v", demoCfg)
	}
	if _, defaultHasBindings, _ := dst.minigames.ExportCharacterBindingsJSON(ctx, "muxiaokui"); defaultHasBindings {
		t.Fatalf("default muxiaokui minigame bindings must remain isolated and empty")
	}
	if dst.personas.staged["沐小葵"] == "" {
		t.Fatalf("expected persona staged when DSH is not installed")
	}

	// 3. Re-importing the exact same bundle without OverwriteExisting must auto-rename model ID instead of failing.
	res2, err := dst.svc.ImportBundle(ctx, zipPath, ImportOptions{})
	if err != nil {
		t.Fatalf("second ImportBundle without overwrite should auto-allocate new ID, got err=%v", err)
	}
	if res2.Live2D == nil || res2.Live2D.ID == res.Live2D.ID {
		t.Fatalf("expected distinct allocated Live2D ID on re-import, got first=%q second=%+v", res.Live2D.ID, res2.Live2D)
	}
}

func TestSingleModuleExportRejectsMissingDSHAndImportsStandaloneVoicePack(t *testing.T) {
	ctx := context.Background()
	noDSH := newTestBundleEnv(t, false, false)
	seedMinimalPack(t, filepath.Join(noDSH.root, "packs"), "local-solo-vp", "单独语音包")

	// Exporting persona when DSH is not installed must return ErrDSHNotInstalled.
	var discard bytes.Buffer
	_, err := noDSH.svc.ExportBundle(ctx, protocol.BundleExportRequest{PersonaName: "沐小葵"}, &discard)
	if !errors.Is(err, ErrDSHNotInstalled) {
		t.Fatalf("expected ErrDSHNotInstalled when DSH absent, got %v", err)
	}

	// Exporting standalone voice pack produces 3-folder format with only voice-pack/ and imports cleanly.
	vpZip := filepath.Join(t.TempDir(), "solo-vp.zip")
	f, err := os.Create(vpZip)
	if err != nil {
		t.Fatal(err)
	}
	mf, err := noDSH.svc.ExportBundle(ctx, protocol.BundleExportRequest{VoicePackID: "local-solo-vp"}, f)
	_ = f.Close()
	if err != nil {
		t.Fatalf("export solo voice pack: %v", err)
	}
	if len(mf.Includes) != 1 || mf.Includes[0] != protocol.BundleFolderVoicePack {
		t.Fatalf("expected only voice-pack included, got %+v", mf.Includes)
	}

	dst := newTestBundleEnv(t, false, false)
	res, err := dst.svc.ImportBundle(ctx, vpZip, ImportOptions{})
	if err != nil {
		t.Fatalf("import solo voice pack: %v", err)
	}
	if res.DetectedFormat != "bundle" || res.VoicePack == nil || res.Live2D != nil {
		t.Fatalf("unexpected solo voice pack import result: %+v", res)
	}
}

func TestFactorySeedAppliesOnceOnEmptyDBAndProtectsExistingDB(t *testing.T) {
	ctx := context.Background()
	creator := newTestBundleEnv(t, false, false)
	seedMinimalLive2DModel(t, filepath.Join(creator.root, "live2d"), "muxiaokui", "沐小葵")
	if err := creator.live2d.SetDisplayPref(ctx, "muxiaokui", protocol.Live2DDisplayConfig{Scale: 0.35, OffsetX: 0, OffsetY: 0}); err != nil {
		t.Fatal(err)
	}
	seedMinimalPack(t, filepath.Join(creator.root, "packs"), "local-muxiaokui", "沐小葵音色")
	if _, err := creator.packs.SetActivePack(ctx, "local-muxiaokui"); err != nil {
		t.Fatal(err)
	}

	creator.personas.cards = []protocol.DSHPersonaCardView{
		{Name: "沐小葵", Content: "# 默认沐小葵人设", Active: true},
	}

	seedZip := filepath.Join(t.TempDir(), "defaults", "default-bundle.zip")
	mf, err := creator.svc.ExportFactorySeed(ctx, seedZip)
	if err != nil {
		t.Fatalf("ExportFactorySeed: %v", err)
	}
	if len(mf.Includes) != 3 {
		t.Fatalf("expected factory seed to include all 3 folders, got %+v", mf.Includes)
	}

	// 1. Fresh empty DB applies seed once.
	fresh := newTestBundleEnv(t, false, false)
	applied, err := fresh.svc.EnsureFactorySeedApplied(ctx, seedZip)
	if err != nil || !applied {
		t.Fatalf("expected fresh empty DB to apply factory seed, applied=%v err=%v", applied, err)
	}
	view, err := fresh.live2d.GetActiveModelView(ctx)
	if err != nil || view.ID != "muxiaokui" || view.Display.Scale != 0.35 {
		t.Fatalf("expected fresh DB active live2d muxiaokui@0.35, got view=%+v err=%v", view, err)
	}
	if gotPack := fresh.packs.ActivePackID(ctx); gotPack != "local-muxiaokui" {
		t.Fatalf("expected fresh DB active pack local-muxiaokui, got %q", gotPack)
	}

	// 2. Re-running on same DB must be idempotent no-op.
	applied2, err := fresh.svc.EnsureFactorySeedApplied(ctx, seedZip)
	if err != nil || applied2 {
		t.Fatalf("expected second EnsureFactorySeedApplied to be no-op, applied=%v err=%v", applied2, err)
	}

	// 3. Pre-configured developer DB (has active_pack_id) must NEVER be overwritten by seed.
	existing := newTestBundleEnv(t, false, false)
	if err := existing.store.SetSetting(ctx, "active_pack_id", "local-dev-custom"); err != nil {
		t.Fatal(err)
	}
	applied3, err := existing.svc.EnsureFactorySeedApplied(ctx, seedZip)
	if err != nil || applied3 {
		t.Fatalf("expected existing DB to skip factory seed, applied=%v err=%v", applied3, err)
	}
	if gotPack, _, _ := existing.store.GetSetting(ctx, "active_pack_id"); gotPack != "local-dev-custom" {
		t.Fatalf("existing DB active_pack_id was overwritten: %q", gotPack)
	}

	// 4. DB with only per-character scoped rules (no active_live2d_id/active_pack_id) must ALSO skip factory seed.
	scopedOnly := newTestBundleEnv(t, false, false)
	if err := scopedOnly.store.SetSetting(ctx, "pet_interaction_rules_json:custom-char", `{"rules":[]}`); err != nil {
		t.Fatal(err)
	}
	if applied4, err := scopedOnly.svc.EnsureFactorySeedApplied(ctx, seedZip); err != nil || applied4 {
		t.Fatalf("expected scoped-rules-only DB to skip factory seed, applied=%v err=%v", applied4, err)
	}
}

func TestImportBundleRejectsZipSlipAndSymlinks(t *testing.T) {
	ctx := context.Background()
	env := newTestBundleEnv(t, false, false)

	// Adversarial case 1: Zip-Slip traversal entry.
	slipZip := filepath.Join(t.TempDir(), "slip.zip")
	f, err := os.Create(slipZip)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("live2d/../../evil.txt")
	_, _ = w.Write([]byte("pwned"))
	_ = zw.Close()
	_ = f.Close()

	if _, err := env.svc.ImportBundle(ctx, slipZip, ImportOptions{}); !errors.Is(err, ErrInvalidBundle) {
		t.Fatalf("expected ErrInvalidBundle for zip-slip archive, got %v", err)
	}

	// Adversarial case 2: Symlink entry.
	symZip := filepath.Join(t.TempDir(), "sym.zip")
	f2, err := os.Create(symZip)
	if err != nil {
		t.Fatal(err)
	}
	zw2 := zip.NewWriter(f2)
	hdr := &zip.FileHeader{Name: "dsh-persona/persona.json", Method: zip.Deflate}
	hdr.SetMode(os.ModeSymlink | 0o777)
	sw, _ := zw2.CreateHeader(hdr)
	_, _ = sw.Write([]byte("/etc/passwd"))
	_ = zw2.Close()
	_ = f2.Close()

	if _, err := env.svc.ImportBundle(ctx, symZip, ImportOptions{}); !errors.Is(err, ErrInvalidBundle) {
		t.Fatalf("expected ErrInvalidBundle for symlink archive, got %v", err)
	}

	// Adversarial case 3: Case-colliding directories (Live2D/ vs live2d/).
	dirCollZip := filepath.Join(t.TempDir(), "dir-coll.zip")
	f3, err := os.Create(dirCollZip)
	if err != nil {
		t.Fatal(err)
	}
	zw3 := zip.NewWriter(f3)
	w1, _ := zw3.Create("live2d/a.txt")
	_, _ = w1.Write([]byte("a"))
	w2, _ := zw3.Create("Live2D/b.txt")
	_, _ = w2.Write([]byte("b"))
	_ = zw3.Close()
	_ = f3.Close()

	if _, err := env.svc.ImportBundle(ctx, dirCollZip, ImportOptions{}); !errors.Is(err, ErrInvalidBundle) {
		t.Fatalf("expected ErrInvalidBundle for case-colliding directories, got %v", err)
	}
}

func TestImportBundleOverwriteExistingVoicePackAndRollbackOnFailure(t *testing.T) {
	ctx := context.Background()
	src := newTestBundleEnv(t, true, true)
	seedMinimalLive2DModel(t, filepath.Join(src.root, "live2d"), "local-rb", "回滚测试角色")
	seedMinimalPack(t, filepath.Join(src.root, "packs"), "local-muxiaokui", "新版语音包")

	// 1. OverwriteExisting=true must cleanly overwrite an existing private voice pack rather than 409.
	vpZip := filepath.Join(t.TempDir(), "overwrite-vp.zip")
	f, err := os.Create(vpZip)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.svc.ExportBundle(ctx, protocol.BundleExportRequest{VoicePackID: "local-muxiaokui"}, f); err != nil {
		t.Fatalf("export vp: %v", err)
	}
	_ = f.Close()

	dst := newTestBundleEnv(t, false, false)
	seedMinimalPack(t, filepath.Join(dst.root, "packs"), "local-muxiaokui", "旧版语音包")
	res, err := dst.svc.ImportBundle(ctx, vpZip, ImportOptions{OverwriteExisting: true, Activate: true})
	if err != nil {
		t.Fatalf("expected OverwriteExisting=true to replace existing local-muxiaokui cleanly, got err=%v", err)
	}
	if res.VoicePack == nil || res.VoicePack.ID != "local-muxiaokui" || res.VoicePack.Name != "新版语音包" {
		t.Fatalf("expected overwritten voice pack with new name, got %+v", res.VoicePack)
	}

	// 2. Bundle with valid live2d/ + corrupted voice-pack/ must roll back the newly created Live2D model!
	badBundleZip := filepath.Join(t.TempDir(), "bad-voice-rollback.zip")
	bf, err := os.Create(badBundleZip)
	if err != nil {
		t.Fatal(err)
	}
	// First export valid live2d/ only into a temp zip, then append a broken voice-pack/manifest.json.
	l2dOnlyZip := filepath.Join(t.TempDir(), "l2d-only.zip")
	lf, _ := os.Create(l2dOnlyZip)
	if _, err := src.svc.ExportBundle(ctx, protocol.BundleExportRequest{Live2DModelID: "local-rb"}, lf); err != nil {
		t.Fatal(err)
	}
	_ = lf.Close()
	zr, err := zip.OpenReader(l2dOnlyZip)
	if err != nil {
		t.Fatal(err)
	}
	bzw := zip.NewWriter(bf)
	for _, zf := range zr.File {
		if err := copySingleZipEntry(bzw, zf, zf.Name); err != nil {
			t.Fatal(err)
		}
	}
	_ = zr.Close()
	bw, _ := bzw.Create("voice-pack/manifest.json")
	_, _ = bw.Write([]byte("{corrupted json"))
	_ = bzw.Close()
	_ = bf.Close()

	if _, err := dst.svc.ImportBundle(ctx, badBundleZip, ImportOptions{}); err == nil {
		t.Fatal("expected broken voice-pack bundle import to fail")
	}
	if _, gErr := dst.live2d.GetModelView(ctx, "local-rb"); gErr == nil {
		t.Fatal("expected newly created Live2D model local-rb to be rolled back when subsequent voice-pack import failed")
	}

	// 3. Corrupted live2d/minigame-bindings.json must fail-closed and roll back newly created Live2D model & bindings.
	badBindingsZip := filepath.Join(t.TempDir(), "bad-mg-bindings.zip")
	mgF, err := os.Create(badBindingsZip)
	if err != nil {
		t.Fatal(err)
	}
	zr2, err := zip.OpenReader(l2dOnlyZip)
	if err != nil {
		t.Fatal(err)
	}
	mgZW := zip.NewWriter(mgF)
	for _, zf := range zr2.File {
		if err := copySingleZipEntry(mgZW, zf, zf.Name); err != nil {
			t.Fatal(err)
		}
	}
	_ = zr2.Close()
	badW, _ := mgZW.Create("live2d/minigame-bindings.json")
	_, _ = badW.Write([]byte("{corrupted-minigame-bindings"))
	_ = mgZW.Close()
	_ = mgF.Close()

	if _, err := dst.svc.ImportBundle(ctx, badBindingsZip, ImportOptions{}); !errors.Is(err, ErrInvalidBundle) {
		t.Fatalf("expected ErrInvalidBundle for corrupted live2d/minigame-bindings.json, got %v", err)
	}
	if _, gErr := dst.live2d.GetModelView(ctx, "local-rb"); gErr == nil {
		t.Fatal("expected newly created Live2D model local-rb not to exist after pre-validation rejection")
	}
	if _, hasLeaked, _ := dst.minigames.ExportCharacterBindingsJSON(ctx, "local-rb"); hasLeaked {
		t.Fatal("expected zero leaked minigame bindings after rejection")
	}

	// 4. OverwriteExisting=true with corrupted live2d/minigame-bindings.json must reject BEFORE touching existing character.
	seedMinimalLive2DModel(t, filepath.Join(dst.root, "live2d"), "local-rb", "原有完好角色")
	if _, err := dst.svc.ImportBundle(ctx, badBindingsZip, ImportOptions{RequestedLive2DID: "local-rb", OverwriteExisting: true}); !errors.Is(err, ErrInvalidBundle) {
		t.Fatalf("expected ErrInvalidBundle for overwrite with corrupted bindings, got %v", err)
	}
	existingModel, gErr := dst.live2d.GetModelView(ctx, "local-rb")
	if gErr != nil || existingModel.Name != "原有完好角色" {
		t.Fatalf("existing model must remain untouched when pre-validation rejects corrupted bindings: model=%+v err=%v", existingModel, gErr)
	}
}

func TestBundleExportImportLive2DLabelsRoundtripAndLegacyCompat(t *testing.T) {
	ctx := context.Background()
	src := newTestBundleEnv(t, false, false)
	dst := newTestBundleEnv(t, false, false)

	seedMinimalLive2DModel(t, filepath.Join(src.root, "live2d"), "local-labeled", "带标签角色")
	if _, err := src.live2d.UpdateModelLabels(ctx, "local-labeled", protocol.UpdateLive2DLabelsRequest{
		Expressions:  map[string]string{"happy": "开心微笑", "shy": "害羞"},
		MotionGroups: map[string]string{"Idle": "待机呼吸"},
	}); err != nil {
		t.Fatalf("UpdateModelLabels: %v", err)
	}

	// 1. Export bundle ZIP and verify live2d/labels.json is written.
	zipPath := filepath.Join(t.TempDir(), "labeled.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.svc.ExportBundle(ctx, protocol.BundleExportRequest{
		Live2DModelID: "local-labeled",
	}, f); err != nil {
		_ = f.Close()
		t.Fatalf("ExportBundle: %v", err)
	}
	_ = f.Close()

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	hasLabelsFile := false
	for _, zf := range zr.File {
		if zf.Name == "live2d/labels.json" {
			hasLabelsFile = true
			break
		}
	}
	_ = zr.Close()
	if !hasLabelsFile {
		t.Fatalf("expected live2d/labels.json inside exported bundle ZIP")
	}

	// 2. Import into dst and verify labels roundtrip intact.
	res, err := dst.svc.ImportBundle(ctx, zipPath, ImportOptions{RequestedLive2DID: "local-dst-labeled"})
	if err != nil {
		t.Fatalf("ImportBundle: %v", err)
	}
	if res.Live2D == nil || res.Live2D.Labels.Expressions["happy"] != "开心微笑" || res.Live2D.Labels.MotionGroups["Idle"] != "待机呼吸" {
		t.Fatalf("expected imported Live2D labels to roundtrip, got %+v", res.Live2D)
	}

	// 3. Legacy bundle without live2d/labels.json imports cleanly with empty non-nil labels.
	legacyZip := filepath.Join(t.TempDir(), "legacy-no-labels.zip")
	lf, err := os.Create(legacyZip)
	if err != nil {
		t.Fatal(err)
	}
	zr2, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	lzw := zip.NewWriter(lf)
	for _, zf := range zr2.File {
		if zf.Name == "live2d/labels.json" {
			continue
		}
		if err := copySingleZipEntry(lzw, zf, zf.Name); err != nil {
			t.Fatal(err)
		}
	}
	_ = zr2.Close()
	_ = lzw.Close()
	_ = lf.Close()

	legacyRes, err := dst.svc.ImportBundle(ctx, legacyZip, ImportOptions{RequestedLive2DID: "local-dst-legacy"})
	if err != nil {
		t.Fatalf("ImportBundle(legacy): %v", err)
	}
	if legacyRes.Live2D == nil || legacyRes.Live2D.Labels.Expressions == nil || len(legacyRes.Live2D.Labels.Expressions) != 0 {
		t.Fatalf("expected empty non-nil labels for legacy bundle, got %+v", legacyRes.Live2D)
	}

	// 4. Corrupt live2d/labels.json records a warning without failing model import.
	corruptZip := filepath.Join(t.TempDir(), "corrupt-labels.zip")
	cf, err := os.Create(corruptZip)
	if err != nil {
		t.Fatal(err)
	}
	zr3, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	czw := zip.NewWriter(cf)
	for _, zf := range zr3.File {
		if zf.Name == "live2d/labels.json" {
			if err := writeZipBytes(czw, "live2d/labels.json", []byte("{not-valid-json")); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := copySingleZipEntry(czw, zf, zf.Name); err != nil {
			t.Fatal(err)
		}
	}
	_ = zr3.Close()
	_ = czw.Close()
	_ = cf.Close()

	corruptRes, err := dst.svc.ImportBundle(ctx, corruptZip, ImportOptions{RequestedLive2DID: "local-dst-corrupt-labels"})
	if err != nil {
		t.Fatalf("ImportBundle(corrupt labels): %v", err)
	}
	if corruptRes.Live2D == nil || len(corruptRes.Warnings) == 0 {
		t.Fatalf("expected model import with warning for corrupt live2d/labels.json, got res=%+v", corruptRes)
	}
}

func TestBundleExportImportLive2DPerformanceZeroFrameRoundtrip(t *testing.T) {
	ctx := context.Background()
	src := newTestBundleEnv(t, false, false)
	dst := newTestBundleEnv(t, false, false)

	seedMinimalLive2DModel(t, filepath.Join(src.root, "live2d"), "local-perf", "演出角色")
	scopedSrc, err := src.petAssets.ForCharacter("local-perf")
	if err != nil {
		t.Fatalf("ForCharacter(src): %v", err)
	}
	if _, err := scopedSrc.CreateAnimation(ctx, petassets.CreateAnimationInput{
		ID:   "perf_loop_dance",
		Name: "循环跳舞演出",
		Kind: petassets.AnimationKindLive2DPerformance,
		Live2D: &protocol.PetLive2DPerformanceSpec{
			Expression:  "happy",
			MotionGroup: "Dance",
			MotionLoop:  true,
		},
		StageEffect:    "bounce",
		PropOverlayIDs: []string{"prop_sparkle"},
	}); err != nil {
		t.Fatalf("CreateAnimation(live2d_performance): %v", err)
	}
	mirrorFalse := false
	if _, err := scopedSrc.CreateAnimation(ctx, petassets.CreateAnimationInput{
		ID:           "pose_no_mirror",
		Name:         "正向滑行",
		Kind:         petassets.AnimationKindPoseOverride,
		StageEffect:  "head_wobble",
		MirrorOnMove: &mirrorFalse,
		Frames:       []petassets.UploadedFrame{{OrigFilename: "glide.png", Data: makeBundleTestPNG(t)}},
	}); err != nil {
		t.Fatalf("CreateAnimation(pose_override): %v", err)
	}

	zipPath := filepath.Join(t.TempDir(), "perf-roundtrip.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.svc.ExportBundle(ctx, protocol.BundleExportRequest{
		Live2DModelID: "local-perf",
	}, f); err != nil {
		_ = f.Close()
		t.Fatalf("ExportBundle: %v", err)
	}
	_ = f.Close()

	if _, err := dst.svc.ImportBundle(ctx, zipPath, ImportOptions{RequestedLive2DID: "local-dst-perf"}); err != nil {
		t.Fatalf("ImportBundle: %v", err)
	}

	scopedDst, err := dst.petAssets.ForCharacter("local-dst-perf")
	if err != nil {
		t.Fatalf("ForCharacter(dst): %v", err)
	}
	list, err := scopedDst.ListAnimations(ctx)
	if err != nil {
		t.Fatalf("ListAnimations(dst): %v", err)
	}
	byID := map[string]protocol.PetAnimationView{}
	for _, a := range list.Items {
		byID[a.ID] = a
	}

	perf, ok := byID["perf_loop_dance"]
	if !ok {
		t.Fatalf("expected 0-frame live2d_performance perf_loop_dance preserved after bundle roundtrip, got %+v", list.Items)
	}
	if perf.Kind != petassets.AnimationKindLive2DPerformance || perf.FrameCount != 0 ||
		perf.Live2D == nil || perf.Live2D.Expression != "happy" || perf.Live2D.MotionGroup != "Dance" || !perf.Live2D.MotionLoop ||
		perf.StageEffect != "bounce" || len(perf.PropOverlayIDs) != 1 || perf.PropOverlayIDs[0] != "prop_sparkle" {
		t.Fatalf("live2d_performance roundtrip mismatch: %+v", perf)
	}

	pose, ok := byID["pose_no_mirror"]
	if !ok {
		t.Fatalf("expected pose_no_mirror preserved after bundle roundtrip")
	}
	if pose.MirrorOnMove == nil || *pose.MirrorOnMove || pose.StageEffect != "head_wobble" || pose.FrameCount != 1 {
		t.Fatalf("pose_override roundtrip mismatch: %+v", pose)
	}
}

func TestImportBundleRollsBackNewVoicePackWhenPersonaFails(t *testing.T) {
	ctx := context.Background()
	src := newTestBundleEnv(t, true, true)
	seedMinimalLive2DModel(t, filepath.Join(src.root, "live2d"), "local-rb-char", "回滚测试角色")
	seedMinimalPack(t, filepath.Join(src.root, "packs"), "local-rb-voice", "回滚测试语音包")
	src.personas.cards = []protocol.DSHPersonaCardView{
		{Name: "回滚测试人设", Content: "# 回滚测试人设", Active: true},
	}
	exportZip := func(t *testing.T, req protocol.BundleExportRequest) string {
		t.Helper()
		zipPath := filepath.Join(t.TempDir(), req.ArchiveName+".zip")
		f, err := os.Create(zipPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := src.svc.ExportBundle(ctx, req, f); err != nil {
			_ = f.Close()
			t.Fatalf("ExportBundle(%s): %v", req.ArchiveName, err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		return zipPath
	}
	packIDs := func(t *testing.T, env *testBundleEnv) map[string]protocol.CharacterPackView {
		t.Helper()
		list, err := env.packs.ListPacks(ctx)
		if err != nil {
			t.Fatalf("ListPacks: %v", err)
		}
		out := make(map[string]protocol.CharacterPackView, len(list.Items))
		for _, item := range list.Items {
			out[item.ID] = item
		}
		return out
	}
	fullZip := exportZip(t, protocol.BundleExportRequest{
		Live2DModelID: "local-rb-char",
		VoicePackID:   "local-rb-voice",
		PersonaName:   "回滚测试人设",
		ArchiveName:   "rb-full",
	})

	// 1. 三目录包在 dsh-persona 阶段失败：本次新建的 Live2D 与新建 voice-pack 都必须回滚清理。
	dst := newTestBundleEnv(t, true, true)
	seedMinimalLive2DModel(t, filepath.Join(dst.root, "live2d"), "muxiaokui", "默认沐小葵")
	seedMinimalPack(t, filepath.Join(dst.root, "packs"), "local-default", "默认包")
	dst.personas.applyErr = errors.New("persona apply failed")
	if _, err := dst.svc.ImportBundle(ctx, fullZip, ImportOptions{}); err == nil || !strings.Contains(err.Error(), "persona apply failed") {
		t.Fatalf("expected persona failure to be returned, got %v", err)
	}
	if _, gErr := dst.live2d.GetModelView(ctx, "local-rb-char"); gErr == nil {
		t.Fatal("expected newly created Live2D model to be rolled back after persona failure")
	}
	if _, statErr := os.Stat(filepath.Join(dst.root, "live2d", "local-rb-char")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected Live2D model dir removed, stat err=%v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(dst.packs.PacksDir(), "local-rb-voice")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected newly imported voice-pack dir rolled back after persona failure, stat err=%v", statErr)
	}
	if packs := packIDs(t, dst); len(packs) != 1 {
		t.Fatalf("expected only seeded default pack after rollback, got %+v", packs)
	}

	// 2. 覆盖既有语音包后 dsh-persona 失败：只回滚新建 Live2D，预存语音包不得被误删。
	dstOverwrite := newTestBundleEnv(t, true, true)
	seedMinimalPack(t, filepath.Join(dstOverwrite.root, "packs"), "local-rb-voice", "旧版语音包")
	dstOverwrite.personas.applyErr = errors.New("persona apply failed")
	if _, err := dstOverwrite.svc.ImportBundle(ctx, fullZip, ImportOptions{OverwriteExisting: true}); err == nil || !strings.Contains(err.Error(), "persona apply failed") {
		t.Fatalf("expected persona failure on overwrite import, got %v", err)
	}
	if _, gErr := dstOverwrite.live2d.GetModelView(ctx, "local-rb-char"); gErr == nil {
		t.Fatal("expected newly created Live2D model rolled back on overwrite import failure")
	}
	if _, statErr := os.Stat(filepath.Join(dstOverwrite.packs.PacksDir(), "local-rb-voice")); statErr != nil {
		t.Fatalf("pre-existing voice pack must survive rollback when it was overwritten, stat err=%v", statErr)
	}
	if overwritten, ok := packIDs(t, dstOverwrite)["local-rb-voice"]; !ok || overwritten.Name != "回滚测试语音包" {
		t.Fatalf("expected overwritten existing voice pack to remain intact, got %+v (exists=%v)", overwritten, ok)
	}

	// 3. 仅 voice-pack + dsh-persona（无 live2d）：persona 失败仍须回滚新建语音包。
	vpPersonaZip := exportZip(t, protocol.BundleExportRequest{
		VoicePackID: "local-rb-voice",
		PersonaName: "回滚测试人设",
		ArchiveName: "rb-vp-persona",
	})
	dstNoLive := newTestBundleEnv(t, true, true)
	dstNoLive.personas.applyErr = errors.New("persona apply failed")
	if _, err := dstNoLive.svc.ImportBundle(ctx, vpPersonaZip, ImportOptions{}); err == nil || !strings.Contains(err.Error(), "persona apply failed") {
		t.Fatalf("expected persona failure for voice-pack-only bundle, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dstNoLive.packs.PacksDir(), "local-rb-voice")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected new voice pack rolled back even when bundle has no Live2D module, stat err=%v", statErr)
	}
	if packs := packIDs(t, dstNoLive); len(packs) != 0 {
		t.Fatalf("expected zero packs after voice-pack-only rollback, got %+v", packs)
	}

	// 4. 同名语音包已存在且未允许覆盖：bundle 自动分配新 ID 导入，失败时只删新包并保留原有包。
	dstConflict := newTestBundleEnv(t, true, true)
	seedMinimalPack(t, filepath.Join(dstConflict.root, "packs"), "local-rb-voice", "旧版语音包")
	dstConflict.personas.applyErr = errors.New("persona apply failed")
	if _, err := dstConflict.svc.ImportBundle(ctx, fullZip, ImportOptions{}); err == nil || !strings.Contains(err.Error(), "persona apply failed") {
		t.Fatalf("expected persona failure on auto-renamed voice-pack import, got %v", err)
	}
	if packs := packIDs(t, dstConflict); len(packs) != 1 || packs["local-rb-voice"].Name != "旧版语音包" {
		t.Fatalf("expected only pre-existing voice pack after auto-rename rollback, got %+v", packs)
	}
	if _, statErr := os.Stat(filepath.Join(dstConflict.packs.PacksDir(), "local-rb-voice-2")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected auto-allocated local-rb-voice-2 dir removed, stat err=%v", statErr)
	}

	// 5. 显式 RequestedPackID 指向已有语音包且未允许覆盖：回退分配新 ID 后失败，也必须清理新包、保留原包。
	if _, err := dstConflict.svc.ImportBundle(ctx, fullZip, ImportOptions{RequestedPackID: "local-rb-voice"}); err == nil || !strings.Contains(err.Error(), "persona apply failed") {
		t.Fatalf("expected persona failure on conflicting RequestedPackID import, got %v", err)
	}
	if packs := packIDs(t, dstConflict); len(packs) != 1 || packs["local-rb-voice"].Name != "旧版语音包" {
		t.Fatalf("expected pre-existing voice pack untouched after conflicting RequestedPackID rollback, got %+v", packs)
	}
}
