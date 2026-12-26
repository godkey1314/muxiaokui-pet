package live2d

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

// readOnlySettingReader wraps a real SQLite *store.Store while exposing only SettingReader
// so tests can exercise read-only degradation without faking storage semantics.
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

func seedFakeModelDir(t *testing.T, rootDir, id string) (string, string, string) {
	t.Helper()
	modelDir := filepath.Join(rootDir, id)
	if err := os.MkdirAll(modelDir, 0o755); err != nil {
		t.Fatalf("mkdir model dir: %v", err)
	}
	entryAbs := filepath.Join(modelDir, id+".model3.json")
	mocAbs := filepath.Join(modelDir, id+".moc3")
	if err := os.WriteFile(entryAbs, []byte(`{"Version":3}`), 0o644); err != nil {
		t.Fatalf("write entry file: %v", err)
	}
	if err := os.WriteFile(mocAbs, []byte("MOC3demo"), 0o644); err != nil {
		t.Fatalf("write moc3 file: %v", err)
	}
	return modelDir, entryAbs, mocAbs
}

func makeDetailedEntry(t *testing.T, modelDir, entryAbs, mocAbs, vTag string) inspectedCacheEntry {
	t.Helper()
	dirInfo, err := os.Lstat(modelDir)
	if err != nil {
		t.Fatalf("lstat model dir: %v", err)
	}
	entryInfo, err := os.Stat(entryAbs)
	if err != nil {
		t.Fatalf("stat entry: %v", err)
	}
	mocInfo, err := os.Stat(mocAbs)
	if err != nil {
		t.Fatalf("stat moc: %v", err)
	}
	return inspectedCacheEntry{
		dirModTime:   dirInfo.ModTime(),
		entryAbs:     entryAbs,
		entryModTime: entryInfo.ModTime(),
		entrySize:    entryInfo.Size(),
		mocAbs:       mocAbs,
		mocModTime:   mocInfo.ModTime(),
		mocSize:      mocInfo.Size(),
		cachedAt:     time.Now(),
		model: inspectedModel{
			entryRel:      filepath.Base(entryAbs),
			expressions:   []string{"smile", "shy"},
			motionGroups:  []string{"Idle"},
			lipSyncParams: []string{"ParamMouthOpenY"},
			fileCount:     2,
			totalBytes:    entryInfo.Size() + mocInfo.Size(),
			versionTag:    vTag,
		},
	}
}

func TestModelInspectCacheCoalesceDeepCopyTTLAndErrorEviction(t *testing.T) {
	root := t.TempDir()
	modelDir, entryAbs, mocAbs := seedFakeModelDir(t, root, "local-alpha")

	var calls atomic.Int32
	var shouldFail atomic.Bool
	var sharedInput inspectedCacheEntry
	var inputMu sync.Mutex
	started := make(chan struct{})
	release := make(chan struct{})
	boom := errors.New("corrupt moc3")

	var cache *modelInspectCache
	cache = newModelInspectCache(50*time.Millisecond, func(dir string) (inspectedCacheEntry, error) {
		n := calls.Add(1)
		if n == 1 {
			close(started)
			<-release
		}
		if shouldFail.Load() {
			// Concurrent unrelated invalidation must not prevent error eviction for local-alpha.
			cache.Invalidate("other-model")
			return inspectedCacheEntry{}, boom
		}
		ent := makeDetailedEntry(t, dir, entryAbs, mocAbs, "v1")
		if n == 1 {
			// Verify zero cachedAt is normalized to time.Now() on store.
			ent.cachedAt = time.Time{}
		}
		inputMu.Lock()
		sharedInput = ent
		inputMu.Unlock()
		return ent, nil
	})

	const workers = 6
	results := make([]inspectedModel, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = cache.GetOrInspect("LOCAL-ALPHA", modelDir)
		}(i)
	}
	<-started
	close(release)
	wg.Wait()

	if calls.Load() != 1 {
		t.Fatalf("expected concurrent cache misses to coalesce into 1 inspect call, got %d", calls.Load())
	}
	for i := 0; i < workers; i++ {
		if errs[i] != nil || results[i].versionTag != "v1" {
			t.Fatalf("worker %d unexpected result: err=%v model=%+v", i, errs[i], results[i])
		}
	}

	// Mutating both caller-retained input slices AND returned slices must not corrupt cached entry.
	inputMu.Lock()
	sharedInput.model.expressions[0] = "corrupted-in"
	sharedInput.model.motionGroups[0] = "corrupted-in"
	sharedInput.model.lipSyncParams[0] = "corrupted-in"
	inputMu.Unlock()

	results[0].expressions[0] = "corrupted-out"
	results[0].motionGroups[0] = "corrupted-out"
	results[0].lipSyncParams[0] = "corrupted-out"

	again, err := cache.GetOrInspect("local-alpha", modelDir)
	if err != nil {
		t.Fatalf("cached GetOrInspect failed: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected cache hit without re-inspect, calls=%d", calls.Load())
	}
	if again.expressions[0] != "smile" || again.motionGroups[0] != "Idle" || again.lipSyncParams[0] != "ParamMouthOpenY" {
		t.Fatalf("deep-copy isolation broken: %+v", again)
	}

	// TTL expiry forces re-inspection.
	time.Sleep(70 * time.Millisecond)
	if _, err := cache.GetOrInspect("local-alpha", modelDir); err != nil {
		t.Fatalf("post-TTL GetOrInspect failed: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected re-inspect after TTL expiry, calls=%d", calls.Load())
	}

	// Real error eviction check on a separate long-TTL cache (immune to slow-host TTL drift):
	// seed cache, bump moc3 mtime to force a miss without manual Invalidate, fail inspect while
	// another model invalidates, then restore original mtime and prove the stale entry was evicted.
	var evictCalls atomic.Int32
	var evictFail atomic.Bool
	var evictCache *modelInspectCache
	evictCache = newModelInspectCache(time.Minute, func(dir string) (inspectedCacheEntry, error) {
		evictCalls.Add(1)
		if evictFail.Load() {
			evictCache.Invalidate("other-model")
			return inspectedCacheEntry{}, boom
		}
		return makeDetailedEntry(t, dir, entryAbs, mocAbs, "v1"), nil
	})
	if _, err := evictCache.GetOrInspect("local-alpha", modelDir); err != nil {
		t.Fatalf("seed long-TTL cache failed: %v", err)
	}
	origMocInfo, err := os.Stat(mocAbs)
	if err != nil {
		t.Fatalf("stat moc3 before bump: %v", err)
	}
	origMod := origMocInfo.ModTime()
	bumpedMod := origMod.Add(2 * time.Second)
	if err := os.Chtimes(mocAbs, bumpedMod, bumpedMod); err != nil {
		t.Fatalf("bump moc3 mtime: %v", err)
	}
	evictFail.Store(true)
	if _, err := evictCache.GetOrInspect("local-alpha", modelDir); !errors.Is(err, boom) {
		t.Fatalf("expected inspect error %v, got %v", boom, err)
	}
	evictFail.Store(false)
	if err := os.Chtimes(mocAbs, origMod, origMod); err != nil {
		t.Fatalf("restore moc3 mtime: %v", err)
	}
	callsBeforeRetry := evictCalls.Load()
	if _, err := evictCache.GetOrInspect("local-alpha", modelDir); err != nil {
		t.Fatalf("post-eviction GetOrInspect failed: %v", err)
	}
	if evictCalls.Load() != callsBeforeRetry+1 {
		t.Fatalf("error branch failed to evict stale entry: calls before=%d after=%d", callsBeforeRetry, evictCalls.Load())
	}
}

func TestModelInspectCacheGenerationBlocksStaleWriteback(t *testing.T) {
	root := t.TempDir()
	modelDir, entryAbs, mocAbs := seedFakeModelDir(t, root, "local-race")

	entered := make(chan struct{})
	resume := make(chan struct{})
	var phase atomic.Int32
	var freshCalls atomic.Int32

	cache := newModelInspectCache(time.Minute, func(dir string) (inspectedCacheEntry, error) {
		if phase.Load() == 0 {
			close(entered)
			<-resume
			return makeDetailedEntry(t, dir, entryAbs, mocAbs, "stale-v1"), nil
		}
		freshCalls.Add(1)
		return makeDetailedEntry(t, dir, entryAbs, mocAbs, "fresh-v2"), nil
	})

	var staleErr error
	var staleModel inspectedModel
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		staleModel, staleErr = cache.GetOrInspect("local-race", modelDir)
	}()

	<-entered
	// Concurrent invalidation advances generation while the slow scan is still in flight.
	cache.Invalidate("local-race")
	phase.Store(1)
	close(resume)
	wg.Wait()

	if staleErr != nil || staleModel.versionTag != "stale-v1" {
		t.Fatalf("in-flight scan should still return its own result, got err=%v model=%+v", staleErr, staleModel)
	}

	// Next read must miss and execute fresh inspection rather than seeing stale-v1 cached.
	fresh, err := cache.GetOrInspect("local-race", modelDir)
	if err != nil {
		t.Fatalf("fresh GetOrInspect failed: %v", err)
	}
	if freshCalls.Load() != 1 || fresh.versionTag != "fresh-v2" {
		t.Fatalf("stale writeback poisoned cache: freshCalls=%d versionTag=%q", freshCalls.Load(), fresh.versionTag)
	}
}

func TestModelInspectCacheConcurrentAccessRace(t *testing.T) {
	root := t.TempDir()
	modelDir, entryAbs, mocAbs := seedFakeModelDir(t, root, "local-concurrent")
	cache := newModelInspectCache(time.Second, func(dir string) (inspectedCacheEntry, error) {
		return makeDetailedEntry(t, dir, entryAbs, mocAbs, "v1"), nil
	})

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 80; j++ {
				if (id+j)%3 == 0 {
					cache.Invalidate("local-concurrent")
					continue
				}
				got, err := cache.GetOrInspect("local-concurrent", modelDir)
				if err != nil {
					t.Errorf("GetOrInspect failed: %v", err)
					return
				}
				if got.expressions[0] != "smile" {
					t.Errorf("deep-copy isolation broken under race: %q", got.expressions[0])
				}
				got.expressions[0] = "local-edit"
			}
		}(i)
	}
	wg.Wait()
}

func TestPrefsStoreRoundtripAndReadOnlyGuards(t *testing.T) {
	ctx := context.Background()
	roBackend := openTestSQLiteStore(t)
	if err := roBackend.SetSetting(ctx, settingActiveLive2DID, "local-custom"); err != nil {
		t.Fatalf("seed active model id: %v", err)
	}
	ro := newPrefsStore(readOnlySettingReader{reader: roBackend})
	if got := ro.ActiveModelID(ctx); got != "local-custom" {
		t.Fatalf("expected active ID local-custom, got %q", got)
	}
	if err := ro.SetActiveModelID(ctx, "muxiaokui"); !errors.Is(err, ErrSettingsReadOnly) {
		t.Fatalf("expected ErrSettingsReadOnly on SetActiveModelID, got %v", err)
	}
	if err := ro.TrySetActiveModelID(ctx, "muxiaokui"); err != nil {
		t.Fatalf("TrySetActiveModelID on read-only backend must be a no-op, got %v", err)
	}
	if _, err := ro.SaveDisplayPref(ctx, "muxiaokui", protocol.Live2DDisplayConfig{Scale: 1.2}); !errors.Is(err, ErrSettingsReadOnly) {
		t.Fatalf("expected ErrSettingsReadOnly on SaveDisplayPref, got %v", err)
	}

	backend := openTestSQLiteStore(t)
	store := newPrefsStore(backend)
	if got := store.ActiveModelID(ctx); got != DefaultModelID {
		t.Fatalf("expected default active ID %q, got %q", DefaultModelID, got)
	}
	// Invalid persisted ID falls back to DefaultModelID.
	if err := backend.SetSetting(ctx, settingActiveLive2DID, "../escape"); err != nil {
		t.Fatalf("seed invalid active ID: %v", err)
	}
	if got := store.ActiveModelID(ctx); got != DefaultModelID {
		t.Fatalf("invalid active ID must fall back to default, got %q", got)
	}
	if err := store.SetActiveModelID(ctx, "local-ok"); err != nil {
		t.Fatalf("SetActiveModelID failed: %v", err)
	}
	if got := store.ActiveModelID(ctx); got != "local-ok" {
		t.Fatalf("expected active ID local-ok, got %q", got)
	}

	// Display prefs roundtrip & cleanup.
	saved, err := store.SaveDisplayPref(ctx, "local-ok", protocol.Live2DDisplayConfig{Scale: 1.5, OffsetX: 0.25, OffsetY: -0.1})
	if err != nil {
		t.Fatalf("SaveDisplayPref failed: %v", err)
	}
	if saved["local-ok"].Scale != 1.5 {
		t.Fatalf("unexpected saved display pref: %+v", saved)
	}
	store.DeleteDisplayPrefBestEffort(ctx, "local-ok")
	if prefs := store.ReadDisplayPrefs(ctx); len(prefs) != 0 {
		t.Fatalf("expected display pref to be deleted, got %+v", prefs)
	}

	// Labels roundtrip, empty deletion, and corrupt JSON strict error.
	labels := protocol.Live2DModelLabels{
		Expressions:  map[string]string{"smile": "微笑"},
		MotionGroups: map[string]string{"Idle": "待机"},
	}
	all, err := store.SaveModelLabels(ctx, "local-ok", labels)
	if err != nil || all["local-ok"].Expressions["smile"] != "微笑" {
		t.Fatalf("SaveModelLabels failed: err=%v all=%+v", err, all)
	}
	all, err = store.SaveModelLabels(ctx, "local-ok", emptyModelLabels())
	if err != nil || len(all) != 0 {
		t.Fatalf("saving empty labels must delete key, err=%v all=%+v", err, all)
	}
	if err := backend.SetSetting(ctx, settingLabelsPrefsKey, "{not-valid-json"); err != nil {
		t.Fatalf("seed corrupt labels json: %v", err)
	}
	if _, err := store.ReadLabelsPrefsStrict(ctx); err == nil {
		t.Fatal("expected ReadLabelsPrefsStrict to fail on corrupt JSON")
	}
	if got := store.ReadLabelsPrefs(ctx); len(got) != 0 {
		t.Fatalf("expected best-effort ReadLabelsPrefs to return empty map on corrupt JSON, got %+v", got)
	}
}
