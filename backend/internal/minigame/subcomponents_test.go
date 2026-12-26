package minigame

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

// readOnlySettingReader wraps a real SQLite *store.Store while exposing only SettingReader
// so tests exercise read-only degradation without fabricating storage behavior.
type readOnlySettingReader struct {
	reader SettingReader
}

func (r readOnlySettingReader) GetSetting(ctx context.Context, key string) (string, bool, error) {
	return r.reader.GetSetting(ctx, key)
}

func openTestSQLiteStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func sampleLoadedGame(id, vTag string) loadedGame {
	return loadedGame{
		id:         id,
		dir:        "/tmp/" + id,
		builtin:    false,
		fileCount:  3,
		totalBytes: 1024,
		versionTag: vTag,
		manifest: protocol.MinigameManifest{
			ProtocolVersion: 1,
			ID:              id,
			Name:            "Demo Game",
			Version:         "1.0.0",
			Entry:           "index.html",
			Controls:        []string{"keyboard", "mouse"},
			Frame:           protocol.MinigameFrameSpec{Orientation: "portrait", BaseWidth: 360, BaseHeight: 640},
			Events:          []protocol.MinigameEventSpec{{Key: "score", Label: "得分", Priority: 1}},
			Assets:          []protocol.MinigameAssetSlotSpec{{Key: "hero", Label: "主角", Default: "hero.png"}},
			Texts:           []protocol.MinigameTextSlotSpec{{Key: "title", Label: "标题", Default: "钓鱼"}},
		},
	}
}

func TestGameCatalogCacheDeepCopyTTLAndGenerationGuard(t *testing.T) {
	cache := newGameCatalogCache(40 * time.Millisecond)
	dirMod := time.Date(2026, 12, 26, 1, 0, 0, 0, time.UTC)
	manMod := dirMod.Add(time.Second)

	_, ok, gen0 := cache.Get("local-demo", dirMod, manMod, 128)
	if ok {
		t.Fatal("empty cache must miss")
	}

	input := sampleLoadedGame("local-demo", "v1")
	cache.Put(gen0, "local-demo", dirMod, manMod, 128, input)

	// Mutating caller input slices after Put must not leak into cache.
	input.manifest.Controls[0] = "corrupted-in"
	input.manifest.Events[0].Key = "corrupted-in"
	input.manifest.Assets[0].Key = "corrupted-in"
	input.manifest.Texts[0].Key = "corrupted-in"

	got1, ok, _ := cache.Get("local-demo", dirMod, manMod, 128)
	if !ok || got1.manifest.Controls[0] != "keyboard" || got1.manifest.Events[0].Key != "score" ||
		got1.manifest.Assets[0].Key != "hero" || got1.manifest.Texts[0].Key != "title" {
		t.Fatalf("input mutation leaked into cache: ok=%v game=%+v", ok, got1)
	}

	// Mutating returned slices must not leak back into cache.
	got1.manifest.Controls[0] = "corrupted-out"
	got1.manifest.Events[0].Key = "corrupted-out"
	got1.manifest.Assets[0].Key = "corrupted-out"
	got1.manifest.Texts[0].Key = "corrupted-out"

	got2, ok, _ := cache.Get("local-demo", dirMod, manMod, 128)
	if !ok || got2.manifest.Controls[0] != "keyboard" || got2.manifest.Events[0].Key != "score" ||
		got2.manifest.Assets[0].Key != "hero" || got2.manifest.Texts[0].Key != "title" {
		t.Fatalf("output mutation leaked into cache: ok=%v game=%+v", ok, got2)
	}

	// Dir modtime, manifest modtime, or size change must miss.
	if _, ok, _ := cache.Get("local-demo", dirMod.Add(time.Second), manMod, 128); ok {
		t.Fatal("expected miss when dirMod changes")
	}
	if _, ok, _ := cache.Get("local-demo", dirMod, manMod.Add(time.Second), 128); ok {
		t.Fatal("expected miss when manifestMod changes")
	}
	if _, ok, _ := cache.Get("local-demo", dirMod, manMod, 129); ok {
		t.Fatal("expected miss when manifestSize changes")
	}

	// Generation guard: stale scan captured before Invalidate must be discarded even with identical timestamps.
	_, _, staleGen := cache.Get("local-stale", dirMod, manMod, 128)
	cache.Invalidate("local-stale")
	cache.Put(staleGen, "local-stale", dirMod, manMod, 128, sampleLoadedGame("local-stale", "stale-v1"))
	if _, ok, _ := cache.Get("local-stale", dirMod, manMod, 128); ok {
		t.Fatal("stale Put after Invalidate must be discarded")
	}

	// TTL expiry invalidates entry.
	time.Sleep(60 * time.Millisecond)
	if _, ok, _ := cache.Get("local-demo", dirMod, manMod, 128); ok {
		t.Fatal("expected miss after TTL elapsed")
	}
}

func TestGameCatalogCacheConcurrentAccessRace(t *testing.T) {
	cache := newGameCatalogCache(time.Second)
	dirMod := time.Now()
	manMod := dirMod
	seed := sampleLoadedGame("local-race", "v1")

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				switch (id + j) % 3 {
				case 0:
					_, _, gen := cache.Get("local-race", dirMod, manMod, 64)
					cache.Put(gen, "local-race", dirMod, manMod, 64, seed)
				case 1:
					if g, ok, _ := cache.Get("local-race", dirMod, manMod, 64); ok {
						if g.manifest.Controls[0] != "keyboard" {
							t.Errorf("deep-copy isolation broken under race: %q", g.manifest.Controls[0])
						}
						g.manifest.Controls[0] = "local-mutation"
					}
				default:
					cache.Invalidate("local-race")
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestSettingsStoreRoundtripFailClosedAndDeletedGameCleanup(t *testing.T) {
	ctx := context.Background()

	// Read-only view over a real SQLite store fails closed on writes and treats ClearCharacterBindings as a no-op.
	roBackend := openTestSQLiteStore(t)
	ro := newSettingsStore(readOnlySettingReader{reader: roBackend})
	if _, err := ro.RequireWriter(); !errors.Is(err, ErrSettingsReadOnly) {
		t.Fatalf("expected ErrSettingsReadOnly, got %v", err)
	}
	if err := ro.WriteEnabledMap(ctx, map[string]bool{"g1": true}); !errors.Is(err, ErrSettingsReadOnly) {
		t.Fatalf("expected WriteEnabledMap ErrSettingsReadOnly, got %v", err)
	}
	if err := ro.ClearCharacterBindings(ctx, "muxiaokui"); err != nil {
		t.Fatalf("ClearCharacterBindings on read-only backend should be no-op, got %v", err)
	}

	backend := openTestSQLiteStore(t)
	st := newSettingsStore(backend)

	// JSON null must fail closed for all four setting maps.
	for _, key := range []string{settingEnabledMapKey, settingRecordsKey, settingStateMapKey, settingBindingsPrefix + "muxiaokui"} {
		if err := backend.SetSetting(ctx, key, "null"); err != nil {
			t.Fatalf("seed null for %s: %v", key, err)
		}
	}
	if _, err := st.ReadEnabledMap(ctx); err == nil {
		t.Fatal("expected ReadEnabledMap to reject JSON null")
	}
	if _, err := st.ReadRecordsMap(ctx); err == nil {
		t.Fatal("expected ReadRecordsMap to reject JSON null")
	}
	if _, err := st.ReadStateMap(ctx); err == nil {
		t.Fatal("expected ReadStateMap to reject JSON null")
	}
	if _, err := st.ReadBindingsMap(ctx, "muxiaokui"); err == nil {
		t.Fatal("expected ReadBindingsMap to reject JSON null")
	}

	// Write valid data for two games across enabled, records, state, and two character binding scopes.
	if err := st.WriteEnabledMap(ctx, map[string]bool{"local-del": false, "local-keep": true}); err != nil {
		t.Fatalf("WriteEnabledMap: %v", err)
	}
	if err := st.WriteRecordsMap(ctx, map[string]protocol.MinigameRecordView{
		"local-del":  {BestScore: 100, PlayCount: 2},
		"local-keep": {BestScore: 200, PlayCount: 4},
	}); err != nil {
		t.Fatalf("WriteRecordsMap: %v", err)
	}
	if err := st.WriteStateMap(ctx, map[string]map[string]json.RawMessage{
		"local-del":  {"k": json.RawMessage(`1`)},
		"local-keep": {"k": json.RawMessage(`2`)},
	}); err != nil {
		t.Fatalf("WriteStateMap: %v", err)
	}
	for _, charID := range []string{"muxiaokui", "local-char2"} {
		if err := st.WriteBindingsMap(ctx, charID, map[string]storedGameBindings{
			"local-del":  {Bindings: []protocol.MinigameEventBinding{{EventKey: "win", Enabled: true, Mode: "custom"}}},
			"local-keep": {Bindings: []protocol.MinigameEventBinding{{EventKey: "win", Enabled: true, Mode: "custom"}}},
		}); err != nil {
			t.Fatalf("WriteBindingsMap(%s): %v", charID, err)
		}
	}

	// Prove real SQLite rejects canceledCtx directly, then verify CleanupDeletedGameBestEffort
	// decouples via context.WithoutCancel and cleans all four real SQLite tables/prefix keys.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := backend.GetSetting(canceledCtx, settingEnabledMapKey); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected real SQLite GetSetting to fail with context.Canceled, got %v", err)
	}
	st.CleanupDeletedGameBestEffort(canceledCtx, "local-del")

	enabled, err := st.ReadEnabledMap(ctx)
	if err != nil || len(enabled) != 1 || !enabled["local-keep"] {
		t.Fatalf("unexpected enabled map after cleanup: err=%v map=%+v", err, enabled)
	}
	records, err := st.ReadRecordsMap(ctx)
	if err != nil || len(records) != 1 || records["local-keep"].BestScore != 200 {
		t.Fatalf("unexpected records map after cleanup: err=%v map=%+v", err, records)
	}
	states, err := st.ReadStateMap(ctx)
	if err != nil || len(states) != 1 || string(states["local-keep"]["k"]) != "2" {
		t.Fatalf("unexpected state map after cleanup: err=%v map=%+v", err, states)
	}
	for _, charID := range []string{"muxiaokui", "local-char2"} {
		bindings, err := st.ReadBindingsMap(ctx, charID)
		if err != nil || len(bindings) != 1 {
			t.Fatalf("expected %s bindings to retain only local-keep, err=%v bindings=%+v", charID, err, bindings)
		}
		if _, exists := bindings["local-del"]; exists {
			t.Fatalf("expected local-del removed from %s bindings", charID)
		}
	}
}
