package modelmgr

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muxiaokui-companion/internal/protocol"
)

func TestLocalTTSCacheHitMissDeepCopyAndTTL(t *testing.T) {
	cache := newLocalTTSCache(40 * time.Millisecond)
	dirKey := `d:\models`
	mod1 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	mod2 := mod1.Add(time.Second)

	gen := cache.Generation()
	if items, ok := cache.Get(dirKey, true, mod1); ok || items != nil {
		t.Fatalf("empty cache must miss, got ok=%v items=%+v", ok, items)
	}

	// SetMissing caches absence of tts directory for the same dirKey.
	cache.SetMissing(gen, dirKey)
	if items, ok := cache.Get(dirKey, false, time.Time{}); !ok || items != nil {
		t.Fatalf("expected missing entry hit with nil items, got ok=%v items=%+v", ok, items)
	}
	if _, ok := cache.Get(dirKey, true, mod1); ok {
		t.Fatal("expected miss when ttsExists changes from false to true")
	}
	if _, ok := cache.Get(`d:\other`, false, time.Time{}); ok {
		t.Fatal("expected miss for different dirKey")
	}

	// SetReady deep-copies input and Get deep-copies output.
	input := []protocol.ModelView{
		{
			ID:        "local-tts-demo",
			Slot:      "tts",
			ModelType: localTTSModelTypeCustomVoice,
			Speakers:  []string{"alpha", "beta"},
		},
	}
	gen = cache.Generation()
	cache.SetReady(gen, dirKey, mod1, input)
	input[0].Name = "mutated-input"
	input[0].Speakers[0] = "corrupted-input"

	got1, ok := cache.Get(dirKey, true, mod1)
	if !ok || len(got1) != 1 {
		t.Fatalf("expected cache hit with 1 item, got ok=%v items=%+v", ok, got1)
	}
	if got1[0].Name != "" || got1[0].Speakers[0] != "alpha" {
		t.Fatalf("input mutation leaked into cache: %+v", got1[0])
	}

	got1[0].Name = "mutated-output"
	got1[0].Speakers[1] = "corrupted-output"

	got2, ok := cache.Get(dirKey, true, mod1)
	if !ok || len(got2) != 1 || got2[0].Name != "" || got2[0].Speakers[1] != "beta" {
		t.Fatalf("output mutation leaked into cache: ok=%v items=%+v", ok, got2)
	}

	// Non-nil empty Speakers slice is normalized to nil on clone so backing arrays are not aliased.
	emptySpeakersInput := []protocol.ModelView{{ID: "local-tts-empty", Speakers: make([]string, 0, 2)}}
	cache.SetReady(cache.Generation(), dirKey, mod1, emptySpeakersInput)
	gotEmpty, ok := cache.Get(dirKey, true, mod1)
	if !ok || len(gotEmpty) != 1 || gotEmpty[0].Speakers != nil {
		t.Fatalf("expected non-nil empty Speakers slice to clone as nil, got ok=%v items=%+v", ok, gotEmpty)
	}

	// ModTime mismatch must miss.
	if _, ok := cache.Get(dirKey, true, mod2); ok {
		t.Fatal("expected miss when tts directory ModTime changes")
	}

	// Invalidate clears cache immediately.
	cache.Invalidate()
	if _, ok := cache.Get(dirKey, true, mod1); ok {
		t.Fatal("expected miss after Invalidate")
	}

	// TTL expiration invalidates entry automatically.
	cache.SetReady(cache.Generation(), dirKey, mod1, got2)
	time.Sleep(60 * time.Millisecond)
	if _, ok := cache.Get(dirKey, true, mod1); ok {
		t.Fatal("expected miss after TTL elapsed")
	}

	// Non-positive TTL falls back to default positive TTL.
	fallbackCache := newLocalTTSCache(0)
	fallbackCache.SetReady(fallbackCache.Generation(), dirKey, mod1, got2)
	if _, ok := fallbackCache.Get(dirKey, true, mod1); !ok {
		t.Fatal("expected fallback TTL cache to hit immediately")
	}
}

func TestLocalTTSCacheGenerationBlocksStaleWriteback(t *testing.T) {
	cache := newLocalTTSCache(time.Minute)
	dirKey := `d:\models`
	sameQuantumMod := time.Date(2026, 12, 26, 2, 0, 0, 0, time.UTC)

	// Reader captures generation before lstat; concurrent mutator invalidates within the same mtime quantum.
	staleGen := cache.Generation()
	if _, ok := cache.Get(dirKey, true, sameQuantumMod); ok {
		t.Fatal("empty cache must miss")
	}
	cache.Invalidate()

	// Stale SetReady and SetMissing carrying staleGen must both be silently discarded.
	cache.SetReady(staleGen, dirKey, sameQuantumMod, []protocol.ModelView{{ID: "stale-voice"}})
	if got, hit := cache.Get(dirKey, true, sameQuantumMod); hit || got != nil {
		t.Fatalf("stale SetReady poisoned cache after Invalidate: hit=%v items=%+v", hit, got)
	}
	cache.SetMissing(staleGen, dirKey)
	if got, hit := cache.Get(dirKey, false, time.Time{}); hit || got != nil {
		t.Fatalf("stale SetMissing poisoned cache after Invalidate: hit=%v items=%+v", hit, got)
	}

	// Simulate first-import race: reader A captures pre-lstat gen0 while tts dir is missing;
	// importer creates dir + calls Invalidate (gen1) and reader B populates SetReady(gen1);
	// reader A's delayed SetMissing(gen0) must not overwrite reader B's fresh ready cache.
	preImportGen := cache.Generation()
	cache.Invalidate()
	freshGen := cache.Generation()
	cache.SetReady(freshGen, dirKey, sameQuantumMod, []protocol.ModelView{{ID: "fresh-voice"}})
	cache.SetMissing(preImportGen, dirKey)
	if got, hit := cache.Get(dirKey, true, sameQuantumMod); !hit || len(got) != 1 || got[0].ID != "fresh-voice" {
		t.Fatalf("stale SetMissing overwrote fresh ready cache: hit=%v items=%+v", hit, got)
	}
}

func TestLocalTTSCacheConcurrentAccessRace(t *testing.T) {
	cache := newLocalTTSCache(time.Second)
	dirKey := `d:\models`
	mod := time.Now()
	seed := []protocol.ModelView{{ID: "local-tts-race", Speakers: []string{"s1", "s2"}}}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				switch (id + j) % 4 {
				case 0:
					gen := cache.Generation()
					cache.SetReady(gen, dirKey, mod, seed)
				case 1:
					if items, ok := cache.Get(dirKey, true, mod); ok && len(items) > 0 {
						if items[0].Speakers[0] != "s1" {
							t.Errorf("deep-copy isolation broken: got %q want %q", items[0].Speakers[0], "s1")
						}
						items[0].Speakers[0] = "local-edit"
					}
				case 2:
					gen := cache.Generation()
					cache.SetMissing(gen, dirKey)
				default:
					cache.Invalidate()
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestDownloadRegistryConcurrencyLimitAndDuplicateGuard(t *testing.T) {
	reg := newDownloadRegistry(2)
	var wg sync.WaitGroup

	// Duplicate same-key concurrent starts: exactly 1 succeeds, others get ErrAlreadyDownloading.
	const sameKeyWorkers = 8
	dupKey := taskKey{kind: KindModel, id: "llm-a"}
	var started atomic.Int32
	var dupErrors atomic.Int32
	var tasksMu sync.Mutex
	var dupTasks []*activeTask

	var startWG sync.WaitGroup
	gate := make(chan struct{})
	for i := 0; i < sameKeyWorkers; i++ {
		startWG.Add(1)
		go func() {
			defer startWG.Done()
			<-gate
			task, _, cancel, err := reg.TryStart(dupKey, context.Background(), &wg)
			if err == nil {
				started.Add(1)
				tasksMu.Lock()
				dupTasks = append(dupTasks, task)
				tasksMu.Unlock()
				_ = cancel
				return
			}
			if errors.Is(err, ErrAlreadyDownloading) {
				dupErrors.Add(1)
			}
		}()
	}
	close(gate)
	startWG.Wait()

	if started.Load() != 1 || dupErrors.Load() != sameKeyWorkers-1 {
		t.Fatalf("expected 1 start and %d ErrAlreadyDownloading, got started=%d dupErr=%d",
			sameKeyWorkers-1, started.Load(), dupErrors.Load())
	}

	// Same ID under KindRuntime is isolated from KindModel and occupies the 2nd concurrent slot.
	rtKey := taskKey{kind: KindRuntime, id: "llm-a"}
	rtTask, _, rtCancel, err := reg.TryStart(rtKey, context.Background(), &wg)
	if err != nil {
		t.Fatalf("expected KindRuntime task with same ID to occupy 2nd slot, got %v", err)
	}
	if !reg.HasActiveKind(KindModel) || !reg.HasActiveKind(KindRuntime) {
		t.Fatal("expected both KindModel and KindRuntime to report active downloads")
	}

	// Concurrent starts for distinct keys once limit=2 is reached must all return ErrTooManyDownloads.
	var limitErrors atomic.Int32
	for i := 0; i < 6; i++ {
		startWG.Add(1)
		go func(idx int) {
			defer startWG.Done()
			key := taskKey{kind: KindModel, id: "extra-" + string(rune('a'+idx))}
			if _, _, _, err := reg.TryStart(key, context.Background(), &wg); errors.Is(err, ErrTooManyDownloads) {
				limitErrors.Add(1)
			}
		}(i)
	}
	startWG.Wait()
	if limitErrors.Load() != 6 {
		t.Fatalf("expected all 6 overflow starts to fail with ErrTooManyDownloads, got %d", limitErrors.Load())
	}

	// Clean up active tasks and verify WaitGroup drops to 0 cleanly.
	reg.Finish(dupKey, dupTasks[0], nil, false)
	dupTasks[0].cancel()
	wg.Done()
	reg.Finish(rtKey, rtTask, nil, false)
	rtCancel()
	wg.Done()
	wg.Wait()

	if reg.HasActiveKind(KindModel) || reg.HasActiveKind(KindRuntime) {
		t.Fatal("expected no active downloads after Finish")
	}
}

func TestDownloadRegistryDeleteReservationAndClearTaskIfSame(t *testing.T) {
	reg := newDownloadRegistry(2)
	key := taskKey{kind: KindModel, id: "stt-demo"}

	task1, ctx1, cancel1, err := reg.TryStart(key, context.Background(), nil)
	if err != nil {
		t.Fatalf("TryStart task1: %v", err)
	}
	defer cancel1()

	if !reg.ShouldPersist(key, task1) {
		t.Fatal("expected ShouldPersist=true before delete")
	}

	existing, err := reg.BeginDelete(key)
	if err != nil {
		t.Fatalf("BeginDelete: %v", err)
	}
	if existing != task1 {
		t.Fatalf("expected BeginDelete to return active task1, got %p want %p", existing, task1)
	}
	if ctx1.Err() == nil {
		t.Fatal("expected BeginDelete to cancel active task context")
	}
	if reg.ShouldPersist(key, task1) {
		t.Fatal("expected ShouldPersist=false while deleting")
	}

	// Duplicate BeginDelete and concurrent TryStart must be rejected with ErrModelDeleting.
	if _, err := reg.BeginDelete(key); !errors.Is(err, ErrModelDeleting) {
		t.Fatalf("expected duplicate BeginDelete ErrModelDeleting, got %v", err)
	}
	if _, _, _, err := reg.TryStart(key, context.Background(), nil); !errors.Is(err, ErrModelDeleting) {
		t.Fatalf("expected TryStart during delete ErrModelDeleting, got %v", err)
	}

	reg.Finish(key, task1, context.Canceled, true)
	reg.EndDelete(key)

	// Start a new task2 under the same key, then verify ClearTaskIfSame(old) does not delete task2.
	task2, _, cancel2, err := reg.TryStart(key, context.Background(), nil)
	if err != nil {
		t.Fatalf("TryStart task2 after EndDelete: %v", err)
	}
	defer cancel2()

	if reg.ShouldPersist(key, task1) {
		t.Fatal("stale task1 must not pass ShouldPersist once task2 is registered")
	}
	if !reg.ShouldPersist(key, task2) {
		t.Fatal("current task2 must pass ShouldPersist")
	}

	reg.ClearTaskIfSame(key, task1)
	if p := reg.SnapshotProgress(key, time.Now()); !p.Active {
		t.Fatalf("ClearTaskIfSame with stale task must not remove task2, got %+v", p)
	}

	reg.ClearTaskIfSame(key, task2)
	if p := reg.SnapshotProgress(key, time.Now()); p.Active || p.Phase != "" {
		t.Fatalf("ClearTaskIfSame with matching task must remove task2, got %+v", p)
	}
}

func TestDownloadRegistryLifecycleSnapshotsAndCancel(t *testing.T) {
	reg := newDownloadRegistry(2)
	modelKey := taskKey{kind: KindModel, id: "tts-1"}
	rtKey := taskKey{kind: KindRuntime, id: "runtime-ffmpeg"}
	delKey := taskKey{kind: KindModel, id: "tts-deleting"}

	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	modelTask, modelCtx, modelCancel, err := reg.TryStart(modelKey, context.Background(), nil)
	if err != nil {
		t.Fatalf("TryStart model: %v", err)
	}
	defer modelCancel()

	rtTask, _, rtCancel, err := reg.TryStart(rtKey, context.Background(), nil)
	if err != nil {
		t.Fatalf("TryStart runtime: %v", err)
	}
	defer rtCancel()

	if _, err := reg.BeginDelete(delKey); err != nil {
		t.Fatalf("BeginDelete delKey: %v", err)
	}
	defer reg.EndDelete(delKey)

	if reg.ActiveDoneChan(rtKey) == nil {
		t.Fatal("expected non-nil ActiveDoneChan for active runtime task")
	}

	// UpdateProgress + fresh speed vs stale >3s speed reset.
	reg.UpdateProgress(modelKey, modelTask, 50, 100, 50, 4096, now)
	pFresh := reg.SnapshotProgress(modelKey, now.Add(2*time.Second))
	if pFresh.Phase != "downloading" || pFresh.Percent != 50 || pFresh.BytesPerSec != 4096 {
		t.Fatalf("unexpected fresh progress snapshot: %+v", pFresh)
	}
	pStale := reg.SnapshotProgress(modelKey, now.Add(4*time.Second))
	if pStale.BytesPerSec != 0 {
		t.Fatalf("expected stale speed to decay to 0 after >3s, got %+v", pStale)
	}

	// UpdatePhase sets verifying phase and zeros BytesPerSec.
	reg.UpdatePhase(modelKey, modelTask, "verifying", 75, now.Add(time.Second))
	pVerify := reg.SnapshotProgress(modelKey, now.Add(time.Second))
	if pVerify.Phase != "verifying" || pVerify.VerifyPercent != 75 || pVerify.BytesPerSec != 0 {
		t.Fatalf("unexpected verifying snapshot: %+v", pVerify)
	}

	// SnapshotKindState isolates by kind and returns deleting IDs atomically.
	progressMap, deletingIDs := reg.SnapshotKindState(KindModel, now.Add(time.Second))
	if _, hasRT := progressMap[rtKey.id]; hasRT {
		t.Fatal("KindModel snapshot must not include KindRuntime task")
	}
	if progressMap[modelKey.id].Phase != "verifying" {
		t.Fatalf("expected model task in SnapshotKindState, got %+v", progressMap)
	}
	if !deletingIDs[delKey.id] || len(deletingIDs) != 1 {
		t.Fatalf("expected deletingIDs={%q:true}, got %+v", delKey.id, deletingIDs)
	}

	// SetExtracting sets runtime extracting phase with zero speed.
	reg.SetExtracting(rtKey, rtTask)
	pExtract := reg.SnapshotProgress(rtKey, now)
	if pExtract.Phase != "extracting" || pExtract.BytesPerSec != 0 {
		t.Fatalf("unexpected extracting snapshot: %+v", pExtract)
	}

	// Cancel cancels active task and returns true; Finish makes ActiveDoneChan nil and Cancel false.
	if !reg.Cancel(modelKey) {
		t.Fatal("expected Cancel on active task to return true")
	}
	if modelCtx.Err() == nil {
		t.Fatal("expected modelCtx to be cancelled after Cancel")
	}
	reg.Finish(modelKey, modelTask, context.Canceled, true)
	pCancelled := reg.SnapshotProgress(modelKey, now)
	if pCancelled.Active || pCancelled.Error != "" || pCancelled.Phase != "" {
		t.Fatalf("unexpected cancelled final snapshot: %+v", pCancelled)
	}
	if reg.Cancel(modelKey) {
		t.Fatal("expected Cancel on finished task to return false")
	}
	if reg.ActiveDoneChan(modelKey) != nil {
		t.Fatal("expected ActiveDoneChan to return nil after Finish")
	}

	// Non-cancelled error maps through friendlyDownloadError; success sets 100%.
	reg.Finish(rtKey, rtTask, ErrChecksumMismatch, false)
	pErr := reg.SnapshotProgress(rtKey, now)
	if pErr.Active || pErr.Error == "" || pErr.VerifyPercent != 0 {
		t.Fatalf("unexpected error final snapshot: %+v", pErr)
	}

	okKey := taskKey{kind: KindRuntime, id: "runtime-ok"}
	okTask, _, okCancel, err := reg.TryStart(okKey, context.Background(), nil)
	if err != nil {
		t.Fatalf("TryStart okKey: %v", err)
	}
	defer okCancel()
	reg.Finish(okKey, okTask, nil, false)
	pDone := reg.SnapshotProgress(okKey, now)
	if pDone.Active || pDone.Percent != 100 || pDone.VerifyPercent != 100 || pDone.Error != "" {
		t.Fatalf("unexpected completed final snapshot: %+v", pDone)
	}
}

func TestDownloadRegistryMarkShuttingDownAndWaitGroupRace(t *testing.T) {
	reg := newDownloadRegistry(4)
	var wg sync.WaitGroup

	// Concurrent TryStart racing MarkShuttingDown must never trigger WaitGroup Add/Wait race.
	var workers sync.WaitGroup
	for i := 0; i < 12; i++ {
		workers.Add(1)
		go func(idx int) {
			defer workers.Done()
			key := taskKey{kind: KindModel, id: "race-" + string(rune('a'+idx))}
			task, _, cancel, err := reg.TryStart(key, context.Background(), &wg)
			if err != nil {
				return
			}
			time.Sleep(2 * time.Millisecond)
			reg.Finish(key, task, nil, false)
			cancel()
			wg.Done()
		}(i)
	}

	time.Sleep(time.Millisecond)
	reg.MarkShuttingDown()
	wg.Wait()
	workers.Wait()

	if _, _, _, err := reg.TryStart(taskKey{kind: KindModel, id: "after-shutdown"}, context.Background(), &wg); !errors.Is(err, ErrShuttingDown) {
		t.Fatalf("expected ErrShuttingDown after MarkShuttingDown, got %v", err)
	}
}

func TestConfigVoiceEnvProgressIntervalInjectionAndFallback(t *testing.T) {
	cases := []struct {
		name               string
		interval           time.Duration
		expectFastProgress bool
	}{
		{name: "positive_interval", interval: 10 * time.Millisecond, expectFastProgress: true},
		{name: "zero_fallback", interval: 0, expectFastProgress: false},
		{name: "negative_fallback", interval: -5 * time.Millisecond, expectFastProgress: false},
	}

	sttIdx := runtimeStepIndex(protocol.RuntimeIDVoiceSttEnv)
	if sttIdx < 0 {
		t.Fatal("missing runtime step index for voice stt env")
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			seedReadyRuntimeStubs(t, filepath.Join(root, ".runtime"))
			writeVoiceRequirementsStub(t, filepath.Join(root, "sidecars", "voice"))

			var progressSeen atomic.Bool
			var mgr *Manager
			runner := stubVersionRunner(func(_ context.Context, _ string, args []string) ([]byte, error) {
				switch {
				case len(args) > 0 && args[0] == "venv":
					if err := fakeCreateVenv(t, args[len(args)-1]); err != nil {
						return nil, err
					}
					return []byte("created venv"), nil
				case len(args) > 0 && args[0] == "pip":
					if tc.expectFastProgress {
						deadline := time.Now().Add(2 * time.Second)
						for time.Now().Before(deadline) {
							status := mgr.BootstrapStatus()
							if sttIdx < len(status.Steps) && strings.Contains(status.Steps[sttIdx].Detail, "可中断后续传") {
								progressSeen.Store(true)
								break
							}
							time.Sleep(5 * time.Millisecond)
						}
					} else {
						// Hold briefly to verify ticker startup does not panic and does not fire prematurely.
						time.Sleep(25 * time.Millisecond)
					}
					return []byte("installed stt"), nil
				case len(args) >= 2 && args[0] == "-c" && strings.Contains(args[1], "sherpa_onnx"):
					return []byte("sherpa-onnx ready\n"), nil
				}
				return []byte("ok"), nil
			})

			mgr = newScopedManager(t, root, runner, func(cfg *Config) {
				cfg.VoiceEnvProgressInterval = tc.interval
			})

			if err := mgr.StartRuntimeBootstrapWithScope(true, protocol.BootstrapScopeVoiceStt); err != nil {
				t.Fatalf("StartRuntimeBootstrapWithScope failed: %v", err)
			}
			res := waitBootstrapDone(t, mgr)
			if res.Error != "" || res.Cancelled {
				t.Fatalf("expected clean bootstrap completion for interval=%v, got %+v", tc.interval, res)
			}
			if sttIdx >= len(res.Steps) || res.Steps[sttIdx].Status != "done" {
				t.Fatalf("expected voice-stt step done for interval=%v, got %+v", tc.interval, res.Steps)
			}
			if tc.expectFastProgress && !progressSeen.Load() {
				t.Fatalf("expected fast progress updates to be observed with interval=%v", tc.interval)
			}
		})
	}
}
