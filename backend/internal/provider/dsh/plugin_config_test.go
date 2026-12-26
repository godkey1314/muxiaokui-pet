package dsh

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"

	"muxiaokui-companion/internal/protocol"
)

func newPluginConfigTestHome(t *testing.T) (string, *ProfileManager) {
	t.Helper()
	root := t.TempDir()
	dshHome := filepath.Join(root, "dsh-home")
	if err := os.MkdirAll(dshHome, 0o755); err != nil {
		t.Fatal(err)
	}
	pm := NewProfileManager(filepath.Join(root, "runtime"), dshHome, filepath.Join(dshHome, "workspace"), nil, false)
	return dshHome, pm
}

func writeFishConfig(t *testing.T, dshHome, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dshHome, fishMemoryConfigFileName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readJSONFile(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	return out
}

func boolPtr(v bool) *bool { return &v }

func TestExportPluginConfigPortableProjection(t *testing.T) {
	ctx := context.Background()
	dshHome, pm := newPluginConfigTestHome(t)

	// Missing config file → found=false, no error.
	cfg, found, err := pm.ExportPluginConfig(ctx)
	if err != nil || found || cfg.FishMemory != nil {
		t.Fatalf("missing config: got cfg=%+v found=%v err=%v", cfg, found, err)
	}

	// Full config with machine-local keys, unknown policy key and non-numeric value.
	writeFishConfig(t, dshHome, `{
		"enabled": true,
		"全局开关": false,
		"模式": "workspace",
		"sessions": {"session-a": false},
		"switchMigrated": true,
		"userPronoun": " 她 ",
		"selfPronoun": "本小姐",
		"selfNames": {"ws_a": "沐小葵"},
		"ownerNames": {"ws_a": "主人"},
		"policy": {"threshold": 0.25, "maxItems": 8, "补上文": 1, "unknownKey": 5, "factCap": "bad"}
	}`)
	cfg, found, err = pm.ExportPluginConfig(ctx)
	if err != nil || !found || cfg.FishMemory == nil {
		t.Fatalf("export full config: cfg=%+v found=%v err=%v", cfg, found, err)
	}
	fm := cfg.FishMemory
	if fm.GlobalSwitch == nil || *fm.GlobalSwitch {
		t.Fatalf("expected 全局开关=false, got %+v", fm.GlobalSwitch)
	}
	if fm.Mode != "workspace" || fm.UserPronoun != "她" || fm.SelfPronoun != "本小姐" {
		t.Fatalf("unexpected pronouns/mode: %+v", fm)
	}
	wantPolicy := map[string]float64{"threshold": 0.25, "maxItems": 8, "补上文": 1}
	if !reflect.DeepEqual(fm.Policy, wantPolicy) {
		t.Fatalf("portable policy = %v, want %v", fm.Policy, wantPolicy)
	}

	// Effective defaults mirror the plugin when fields are absent or invalid.
	writeFishConfig(t, dshHome, `{"enabled": true, "模式": "workspace"}`)
	cfg, _, err = pm.ExportPluginConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fm = cfg.FishMemory
	if fm.GlobalSwitch == nil || !*fm.GlobalSwitch || fm.Mode != "workspace" || fm.UserPronoun != "ta" || fm.SelfPronoun != "我" || fm.Policy != nil {
		t.Fatalf("expected effective defaults, got %+v", fm)
	}

	writeFishConfig(t, dshHome, `{"全局开关": "false", "模式": "weird", "userPronoun": "  ", "selfPronoun": "一二三四五六七八九十一二三四五六七", "policy": {"threshold": "x"}}`)
	cfg, _, err = pm.ExportPluginConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fm = cfg.FishMemory
	if fm.GlobalSwitch == nil || !*fm.GlobalSwitch || fm.Mode != "session" || fm.UserPronoun != "ta" || fm.SelfPronoun != "我" || fm.Policy != nil {
		t.Fatalf("expected non-standard values to resolve like the plugin, got %+v", fm)
	}

	writeFishConfig(t, dshHome, `{not json`)
	if _, _, err := pm.ExportPluginConfig(ctx); err == nil {
		t.Fatal("expected error for malformed fish-memory-config.json")
	}
}

func TestApplyPluginConfigMergesAndPreservesLocalKeys(t *testing.T) {
	ctx := context.Background()
	dshHome, pm := newPluginConfigTestHome(t)

	writeFishConfig(t, dshHome, `{
		"enabled": true,
		"模式": "session",
		"sessions": {"session-a": false},
		"switchMigrated": true,
		"userPronoun": "他",
		"selfNames": {"ws_a": "沐小葵"},
		"policy": {"threshold": 0.3, "dailyQuota": 5}
	}`)
	storeDir := filepath.Join(dshHome, fishMemoryStoreDirName)
	if err := os.MkdirAll(filepath.Join(storeDir, "销毁前"), 0o755); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(storeDir, "ws_a.json")
	storeBefore := `{"version":2,"policy":{"threshold":0.3,"maxItems":6,"unknown":1},"memories":[{"id":"m1","text":"ta爱吃<白菜>水饺。"}],"traces":[{"at":1,"query":"q"}],"deleted":[],"purgeEpoch":""}`
	if err := os.WriteFile(storePath, []byte(storeBefore), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(storePath+".bak", []byte(`{"sentinel":"bak"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storeDir, "销毁前", "old.json"), []byte(`{"sentinel":"destroyed"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storeDir, "notes.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	patch := protocol.BundlePluginConfig{FishMemory: &protocol.BundleFishMemoryConfig{
		GlobalSwitch: boolPtr(true),
		Mode:         "workspace",
		UserPronoun:  "ta",
		SelfPronoun:  "我",
		Policy:       map[string]float64{"threshold": 0.25, "maxItems": 8, "factCap": 2},
	}}
	if err := pm.ApplyPluginConfig(ctx, patch); err != nil {
		t.Fatalf("ApplyPluginConfig: %v", err)
	}

	cfg := readJSONFile(t, filepath.Join(dshHome, fishMemoryConfigFileName))
	if cfg["全局开关"] != true || cfg["模式"] != "workspace" || cfg["userPronoun"] != "ta" || cfg["selfPronoun"] != "我" {
		t.Fatalf("expected applied fields, got %+v", cfg)
	}
	if cfg["enabled"] != true || cfg["switchMigrated"] != true {
		t.Fatalf("local flags must be preserved, got %+v", cfg)
	}
	if sessions, ok := cfg["sessions"].(map[string]any); !ok || sessions["session-a"] != false {
		t.Fatalf("sessions map must be preserved, got %+v", cfg["sessions"])
	}
	if selfNames, ok := cfg["selfNames"].(map[string]any); !ok || selfNames["ws_a"] != "沐小葵" {
		t.Fatalf("selfNames map must be preserved, got %+v", cfg["selfNames"])
	}
	policy := cfg["policy"].(map[string]any)
	if policy["threshold"] != 0.25 || policy["maxItems"] != 8.0 || policy["factCap"] != 2.0 || policy["dailyQuota"] != 5.0 {
		t.Fatalf("expected merged config policy, got %+v", policy)
	}

	store := readJSONFile(t, storePath)
	storePolicy := store["policy"].(map[string]any)
	if storePolicy["threshold"] != 0.25 || storePolicy["maxItems"] != 8.0 || storePolicy["factCap"] != 2.0 || storePolicy["unknown"] != 1.0 {
		t.Fatalf("expected merged store policy, got %+v", storePolicy)
	}
	memories := store["memories"].([]any)
	if len(memories) != 1 || memories[0].(map[string]any)["text"] != "ta爱吃<白菜>水饺。" {
		t.Fatalf("store memories must be preserved verbatim, got %+v", memories)
	}
	if len(store["traces"].([]any)) != 1 {
		t.Fatalf("store traces must be preserved, got %+v", store["traces"])
	}
	rawStore, _ := os.ReadFile(storePath)
	if !strings.Contains(string(rawStore), "ta爱吃<白菜>水饺。") {
		t.Fatalf("store text must not be HTML-escaped, got %s", rawStore)
	}
	for _, untouched := range []struct{ path, sentinel string }{
		{storePath + ".bak", `{"sentinel":"bak"}`},
		{filepath.Join(storeDir, "销毁前", "old.json"), `{"sentinel":"destroyed"}`},
		{filepath.Join(storeDir, "notes.txt"), "keep"},
	} {
		got, err := os.ReadFile(untouched.path)
		if err != nil || string(got) != untouched.sentinel {
			t.Fatalf("%s must stay untouched, got %q err=%v", untouched.path, got, err)
		}
	}

	// Partial patch without policy must not touch config policy or store policies.
	cfgBeforePolicy := readJSONFile(t, filepath.Join(dshHome, fishMemoryConfigFileName))["policy"].(map[string]any)
	storeBeforePartial, _ := os.ReadFile(storePath)
	partial := protocol.BundlePluginConfig{FishMemory: &protocol.BundleFishMemoryConfig{Mode: "session"}}
	if err := pm.ApplyPluginConfig(ctx, partial); err != nil {
		t.Fatalf("partial apply: %v", err)
	}
	cfg = readJSONFile(t, filepath.Join(dshHome, fishMemoryConfigFileName))
	if cfg["模式"] != "session" {
		t.Fatalf("expected 模式=session after partial apply, got %+v", cfg["模式"])
	}
	if cfg["全局开关"] != true || cfg["selfPronoun"] != "我" {
		t.Fatalf("absent fields must stay untouched, got %+v", cfg)
	}
	if afterPolicy := cfg["policy"].(map[string]any); !reflect.DeepEqual(afterPolicy, cfgBeforePolicy) {
		t.Fatalf("partial apply must not rewrite config policy: %+v vs %+v", afterPolicy, cfgBeforePolicy)
	}
	if storeAfterPartial, _ := os.ReadFile(storePath); string(storeAfterPartial) != string(storeBeforePartial) {
		t.Fatalf("partial apply must not rewrite store files")
	}

	// Missing config file → created with enabled=true seed marker.
	if err := os.Remove(filepath.Join(dshHome, fishMemoryConfigFileName)); err != nil {
		t.Fatal(err)
	}
	if err := pm.ApplyPluginConfig(ctx, protocol.BundlePluginConfig{FishMemory: &protocol.BundleFishMemoryConfig{
		GlobalSwitch: boolPtr(true), Mode: "workspace", UserPronoun: "ta", SelfPronoun: "我",
	}}); err != nil {
		t.Fatalf("apply onto missing config: %v", err)
	}
	created := readJSONFile(t, filepath.Join(dshHome, fishMemoryConfigFileName))
	if created["enabled"] != true || created["模式"] != "workspace" || created["全局开关"] != true {
		t.Fatalf("expected seeded new config with applied fields, got %+v", created)
	}
	if _, hasPolicy := created["policy"]; hasPolicy {
		t.Fatalf("new config must not gain policy when patch has none, got %+v", created)
	}

	// Nil payload is rejected.
	if err := pm.ApplyPluginConfig(ctx, protocol.BundlePluginConfig{}); err == nil {
		t.Fatal("expected error for empty fish-memory payload")
	}
}

func TestApplyPluginConfigAbortsOnCorruptFiles(t *testing.T) {
	ctx := context.Background()
	dshHome, pm := newPluginConfigTestHome(t)

	// Corrupt config file: error and bytes untouched.
	writeFishConfig(t, dshHome, `{broken`)
	before, _ := os.ReadFile(filepath.Join(dshHome, fishMemoryConfigFileName))
	err := pm.ApplyPluginConfig(ctx, protocol.BundlePluginConfig{FishMemory: &protocol.BundleFishMemoryConfig{Mode: "workspace"}})
	if err == nil {
		t.Fatal("expected error for corrupt fish-memory-config.json")
	}
	after, _ := os.ReadFile(filepath.Join(dshHome, fishMemoryConfigFileName))
	if string(before) != string(after) {
		t.Fatalf("corrupt config must not be rewritten: %q", after)
	}

	// Corrupt store file: policy apply aborts before rewriting config or other stores.
	writeFishConfig(t, dshHome, `{"enabled": true, "模式": "workspace"}`)
	storeDir := filepath.Join(dshHome, fishMemoryStoreDirName)
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	goodStore := `{"version":2,"policy":{"threshold":0.3},"memories":[],"traces":[],"deleted":[]}`
	if err := os.WriteFile(filepath.Join(storeDir, "a-good.json"), []byte(goodStore), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storeDir, "b-bad.json"), []byte(`{oops`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfgBefore, _ := os.ReadFile(filepath.Join(dshHome, fishMemoryConfigFileName))
	err = pm.ApplyPluginConfig(ctx, protocol.BundlePluginConfig{FishMemory: &protocol.BundleFishMemoryConfig{
		Mode:   "workspace",
		Policy: map[string]float64{"threshold": 0.2},
	}})
	if err == nil || !strings.Contains(err.Error(), "b-bad.json") {
		t.Fatalf("expected corrupt store error naming b-bad.json, got %v", err)
	}
	cfgAfter, _ := os.ReadFile(filepath.Join(dshHome, fishMemoryConfigFileName))
	if string(cfgBefore) != string(cfgAfter) {
		t.Fatalf("config must stay unchanged when store update fails: %q", cfgAfter)
	}
	goodAfter, _ := os.ReadFile(filepath.Join(storeDir, "a-good.json"))
	if string(goodAfter) != goodStore {
		t.Fatalf("no store may be rewritten when another store fails to parse: %q", goodAfter)
	}
}

func TestApplyPluginConfigStorePolicyNull(t *testing.T) {
	ctx := context.Background()
	dshHome, pm := newPluginConfigTestHome(t)
	writeFishConfig(t, dshHome, `{"enabled": true, "模式": "workspace"}`)
	storeDir := filepath.Join(dshHome, fishMemoryStoreDirName)
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(storeDir, "ws_null.json")
	if err := os.WriteFile(storePath, []byte(`{"version":2,"policy":null,"memories":[],"traces":[],"deleted":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	err := pm.ApplyPluginConfig(ctx, protocol.BundlePluginConfig{FishMemory: &protocol.BundleFishMemoryConfig{
		Policy: map[string]float64{"threshold": 0.2},
	}})
	if err != nil {
		t.Fatalf("ApplyPluginConfig with null store policy: %v", err)
	}
	store := readJSONFile(t, storePath)
	policy, ok := store["policy"].(map[string]any)
	if !ok || policy["threshold"] != 0.2 {
		t.Fatalf("expected policy initialized from null, got %+v", store["policy"])
	}
	if _, ok := store["memories"].([]any); !ok {
		t.Fatalf("store memories must be preserved, got %+v", store["memories"])
	}
}

func TestPluginConfigNullValuesBOMAndModeParity(t *testing.T) {
	ctx := context.Background()
	dshHome, pm := newPluginConfigTestHome(t)

	// JSON null mirrors the plugin: 全局开关 !== false → true; null policy value is not a number;
	// 读模式() compares the raw string to "workspace" without trimming.
	writeFishConfig(t, dshHome, `{"全局开关": null, "模式": " workspace ", "userPronoun": null, "selfPronoun": null, "policy": {"threshold": null, "maxItems": 8}}`)
	cfg, found, err := pm.ExportPluginConfig(ctx)
	if err != nil || !found || cfg.FishMemory == nil {
		t.Fatalf("export null config: cfg=%+v found=%v err=%v", cfg, found, err)
	}
	fm := cfg.FishMemory
	if fm.GlobalSwitch == nil || !*fm.GlobalSwitch || fm.Mode != "session" || fm.UserPronoun != "ta" || fm.SelfPronoun != "我" {
		t.Fatalf("null/non-standard values must resolve like the plugin, got %+v", fm)
	}
	if want := map[string]float64{"maxItems": 8}; !reflect.DeepEqual(fm.Policy, want) {
		t.Fatalf("policy = %v, want %v", fm.Policy, want)
	}

	// UTF-8 BOM config and store (e.g. Windows editors) are accepted on export and apply.
	writeFishConfig(t, dshHome, "\xEF\xBB\xBF"+`{"全局开关": false, "模式": "workspace"}`)
	cfg, found, err = pm.ExportPluginConfig(ctx)
	if err != nil || !found || cfg.FishMemory == nil || cfg.FishMemory.GlobalSwitch == nil || *cfg.FishMemory.GlobalSwitch || cfg.FishMemory.Mode != "workspace" {
		t.Fatalf("BOM export: cfg=%+v found=%v err=%v", cfg, found, err)
	}
	storeDir := filepath.Join(dshHome, fishMemoryStoreDirName)
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(storeDir, "ws_bom.json")
	storeRaw := "\xEF\xBB\xBF" + `{"version":2,"policy":{"threshold":0.3},"memories":[{"id":"m1","text":"记得我"}],"traces":[],"deleted":[]}`
	if err := os.WriteFile(storePath, []byte(storeRaw), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pm.ApplyPluginConfig(ctx, protocol.BundlePluginConfig{FishMemory: &protocol.BundleFishMemoryConfig{
		GlobalSwitch: boolPtr(true),
		Policy:       map[string]float64{"threshold": 0.25},
	}}); err != nil {
		t.Fatalf("apply onto BOM files: %v", err)
	}
	applied := readJSONFile(t, filepath.Join(dshHome, fishMemoryConfigFileName))
	if applied["全局开关"] != true || applied["模式"] != "workspace" {
		t.Fatalf("BOM config must be merged, got %+v", applied)
	}
	store := readJSONFile(t, storePath)
	if policy, ok := store["policy"].(map[string]any); !ok || policy["threshold"] != 0.25 {
		t.Fatalf("BOM store must be merged, got %+v", store["policy"])
	}

	// UTF-16LE config (PowerShell 5.1 Out-File) is accepted like the plugin's own reader.
	utf16le := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune(`{"模式": "workspace"}`)) {
		utf16le = append(utf16le, byte(u), byte(u>>8))
	}
	if err := os.WriteFile(filepath.Join(dshHome, fishMemoryConfigFileName), utf16le, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, found, err = pm.ExportPluginConfig(ctx)
	if err != nil || !found || cfg.FishMemory == nil || cfg.FishMemory.Mode != "workspace" {
		t.Fatalf("UTF-16LE export: cfg=%+v found=%v err=%v", cfg, found, err)
	}
}
