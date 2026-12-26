package sensory

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

func TestTTSOpRegistryConcurrentRegisterUnregisterAndCancelOutsideLock(t *testing.T) {
	reg := newTTSOpRegistry()

	const totalOps = 32
	var (
		wg            sync.WaitGroup
		cancelledHits atomic.Int32
		reentrantHits atomic.Int32
		unregHits     atomic.Int32
	)

	for i := range totalOps {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				id := reg.Register(func() {
					unregHits.Add(1)
				})
				reg.Unregister(id)
				return
			}
			// Re-entering Register/Unregister inside the cancel callback proves CancelAll
			// invokes callbacks strictly after releasing r.mu (otherwise this would deadlock).
			reg.Register(func() {
				cancelledHits.Add(1)
				nestedID := reg.Register(func() {})
				reg.Unregister(nestedID)
				reentrantHits.Add(1)
			})
		}(i)
	}
	wg.Wait()

	done := make(chan int, 1)
	go func() {
		done <- reg.CancelAll()
	}()

	select {
	case count := <-done:
		want := totalOps / 2
		if count != want {
			t.Fatalf("CancelAll count = %d, want %d", count, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("CancelAll deadlocked while invoking cancel callbacks")
	}

	if got := cancelledHits.Load(); got != totalOps/2 {
		t.Fatalf("cancelled callback hits = %d, want %d", got, totalOps/2)
	}
	if got := reentrantHits.Load(); got != totalOps/2 {
		t.Fatalf("reentrant callback hits = %d, want %d", got, totalOps/2)
	}
	if got := unregHits.Load(); got != 0 {
		t.Fatalf("unregistered ops must not be cancelled, got %d hits", got)
	}
	if second := reg.CancelAll(); second != 0 {
		t.Fatalf("second CancelAll after drain = %d, want 0", second)
	}
}

func TestTTSOpRegistryNilAndZeroGuards(t *testing.T) {
	var nilReg *ttsOpRegistry
	if id := nilReg.Register(func() {}); id != 0 {
		t.Fatalf("nil receiver Register() = %d, want 0", id)
	}
	nilReg.Unregister(1)
	if n := nilReg.CancelAll(); n != 0 {
		t.Fatalf("nil receiver CancelAll() = %d, want 0", n)
	}

	reg := newTTSOpRegistry()
	if id := reg.Register(nil); id != 0 {
		t.Fatalf("Register(nil) = %d, want 0", id)
	}
	if n := reg.CancelAll(); n != 0 {
		t.Fatalf("CancelAll after Register(nil) = %d, want 0", n)
	}

	var called atomic.Bool
	activeID := reg.Register(func() { called.Store(true) })
	if activeID == 0 {
		t.Fatal("expected non-zero id for valid cancel func")
	}
	reg.Unregister(0)
	if n := reg.CancelAll(); n != 1 || !called.Load() {
		t.Fatalf("Unregister(0) must not affect tracked ops: cancelled=%d called=%v", n, called.Load())
	}
}

func TestWarmupStateTrackerSlotIsolationMutexAndStopRefCount(t *testing.T) {
	tr := newWarmupStateTracker()

	// Concurrent TryBeginWarmup on the same slot allows exactly one winner.
	const contenders = 12
	var (
		wg      sync.WaitGroup
		winners atomic.Int32
	)
	for range contenders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if tr.TryBeginWarmup("tts") {
				winners.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := winners.Load(); got != 1 {
		t.Fatalf("expected exactly 1 TryBeginWarmup(\"tts\") winner, got %d", got)
	}
	if !tr.IsWarmupInFlight("tts") {
		t.Fatalf("expected tts warmup in flight")
	}
	if tr.IsWarmupInFlight("stt") {
		t.Fatalf("stt warmup state must remain isolated from tts")
	}

	// STT slot can independently begin warmup, succeed, and report already warmed.
	if !tr.TryBeginWarmup("stt") {
		t.Fatalf("expected independent stt TryBeginWarmup to succeed")
	}
	tr.RecordSuccess("stt", "stt-key-1")
	tr.EndWarmup("stt")
	if !tr.IsAlreadyWarmed("stt", "stt-key-1") {
		t.Fatalf("expected stt IsAlreadyWarmed(stt-key-1) = true")
	}
	if tr.IsAlreadyWarmed("stt", "stt-key-2") || tr.IsAlreadyWarmed("stt", "") {
		t.Fatalf("unexpected IsAlreadyWarmed hit for mismatched or empty key")
	}
	if tr.IsAlreadyWarmed("tts", "stt-key-1") {
		t.Fatalf("tts must not inherit stt warmed key")
	}

	// Unknown slot falls back to tts for shared-sidecar compatibility.
	if !tr.IsWarmupInFlight("shared") {
		t.Fatalf("expected unknown slot to alias tts state")
	}
	tr.RecordSuccess("tts", "tts-key-1")
	tr.EndWarmup("tts")
	if !tr.IsAlreadyWarmed("tts", "tts-key-1") {
		t.Fatalf("expected tts IsAlreadyWarmed(tts-key-1) = true")
	}
	// Shared-mode RecordSuccess with empty key preserves existing key and clears error.
	tr.RecordSuccess("tts", "")
	if !tr.IsAlreadyWarmed("tts", "tts-key-1") {
		t.Fatalf("expected empty-key RecordSuccess not to erase tracked key")
	}

	// RecordFailure sets lastErr and clears lastKey on tts only.
	tr.RecordFailure("tts", "tts failed")
	if tr.IsAlreadyWarmed("tts", "tts-key-1") {
		t.Fatalf("expected RecordFailure to invalidate tts lastKey")
	}
	ttsInFlight, ttsStopping, ttsErr := tr.Snapshot("tts")
	if ttsInFlight || ttsStopping || ttsErr != "tts failed" {
		t.Fatalf("unexpected tts snapshot after RecordFailure: inFlight=%v stopping=%v err=%q", ttsInFlight, ttsStopping, ttsErr)
	}
	if !tr.IsAlreadyWarmed("stt", "stt-key-1") {
		t.Fatalf("tts RecordFailure must not affect stt warmed state")
	}

	// ClearIdle clears lastErr and lastKey cleanly.
	tr.ClearIdle("tts")
	_, _, ttsErr = tr.Snapshot("tts")
	if ttsErr != "" {
		t.Fatalf("expected ClearIdle to clear lastErr, got %q", ttsErr)
	}

	// BeginStop / EndStop refcounts nested stops, clears error & warmed key, and never underflows.
	tr.BeginStop("stt")
	tr.BeginStop("stt")
	if tr.IsAlreadyWarmed("stt", "stt-key-1") {
		t.Fatalf("expected BeginStop to clear stt warmed key")
	}
	_, sttStopping, _ := tr.Snapshot("stt")
	if !sttStopping {
		t.Fatalf("expected stt stopping=true after BeginStop")
	}
	tr.EndStop("stt")
	_, sttStopping, _ = tr.Snapshot("stt")
	if !sttStopping {
		t.Fatalf("expected stt stopping=true while second nested stop is active")
	}
	tr.EndStop("stt")
	tr.EndStop("stt") // extra EndStop must safely clamp at 0
	_, sttStopping, _ = tr.Snapshot("stt")
	if sttStopping {
		t.Fatalf("expected stt stopping=false after all stops ended")
	}
}

func TestSlotConfigStoreCRUDMaskingRecoveryAndNonBlockingCache(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	defer st.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cs := newSlotConfigStore(st, logger)

	// 1. Defaults on empty DB: stt and tts are local.
	list, err := cs.List(ctx)
	if err != nil {
		t.Fatalf("List empty store: %v", err)
	}
	if len(list.Items) != 2 || list.Items[0].Slot != "stt" || list.Items[0].Mode != "local" || list.Items[1].Slot != "tts" || list.Items[1].Mode != "local" {
		t.Fatalf("unexpected default list: %+v", list.Items)
	}
	if !cs.IsSlotLocalCached("stt") || !cs.IsSlotLocalCached("tts") || cs.IsSlotLocalCached("unknown") {
		t.Fatalf("unexpected initial cached local flags")
	}

	// 2. Reject invalid slot, mode, and endpoint (never leaking query credentials).
	if _, err := cs.Update(ctx, "brain", protocol.UpdateSensoryRequest{Mode: "api"}); !errors.Is(err, ErrInvalidSlot) {
		t.Fatalf("expected ErrInvalidSlot, got %v", err)
	}
	if _, err := cs.Update(ctx, "tts", protocol.UpdateSensoryRequest{Mode: "bogus"}); !errors.Is(err, ErrInvalidMode) {
		t.Fatalf("expected ErrInvalidMode, got %v", err)
	}
	if _, err := cs.Update(ctx, "tts", protocol.UpdateSensoryRequest{
		Mode:     "api",
		Endpoint: "ftp://bad.host/v1?api_key=LEAK999",
	}); !errors.Is(err, ErrInvalidEndpoint) || strings.Contains(err.Error(), "LEAK999") {
		t.Fatalf("expected sanitized ErrInvalidEndpoint, got %v", err)
	}

	// 3. Save API config with secret, preserve on empty key update, clear on ClearAPIKey.
	shortView, err := cs.Update(ctx, "stt", protocol.UpdateSensoryRequest{
		Mode:   "api",
		APIKey: "short-key",
	})
	if err != nil || !shortView.HasAPIKey || shortView.APIKeyMask != "••••" {
		t.Fatalf("expected short key fully masked, got %+v err=%v", shortView, err)
	}
	if cs.IsSlotLocalCached("stt") {
		t.Fatalf("expected stt cached mode updated to non-local after api update")
	}

	saved, err := cs.Update(ctx, "tts", protocol.UpdateSensoryRequest{
		Mode:       "api",
		ProviderID: "custom",
		Endpoint:   "https://api.example.com/v1?token=SECRET_Q",
		Model:      "tts-1",
		Voice:      "alloy",
		APIKey:     "sk-production-key-9876",
	})
	if err != nil {
		t.Fatalf("update tts api: %v", err)
	}
	if !saved.HasAPIKey || saved.APIKeyMask != "sk-••••9876" || strings.Contains(saved.Endpoint, "SECRET_Q") {
		t.Fatalf("unexpected masked/sanitized view: %+v", saved)
	}

	preserved, err := cs.Update(ctx, "tts", protocol.UpdateSensoryRequest{
		Mode:       "api",
		ProviderID: "custom",
		Endpoint:   "https://api.example.com/v1",
		Model:      "tts-2",
	})
	if err != nil || !preserved.HasAPIKey || preserved.APIKeyMask != "sk-••••9876" {
		t.Fatalf("expected API key preserved on empty APIKey update, got %+v err=%v", preserved, err)
	}
	rtCfg, err := cs.GetRuntime(ctx, "tts")
	if err != nil || rtCfg.APIKey != "sk-production-key-9876" || rtCfg.Model != "tts-2" {
		t.Fatalf("unexpected runtime config after preserve: %+v err=%v", rtCfg, err)
	}

	cleared, err := cs.Update(ctx, "tts", protocol.UpdateSensoryRequest{
		Mode:        "local",
		ProviderID:  protocol.DefaultTTSModelID,
		ClearAPIKey: true,
	})
	if err != nil || cleared.HasAPIKey || cleared.APIKeyMask != "" {
		t.Fatalf("expected API key cleared, got %+v err=%v", cleared, err)
	}
	if !cs.IsSlotLocalCached("tts") {
		t.Fatalf("expected tts cached mode restored to local")
	}

	// 4. Corrupted JSON in SQLite degrades gracefully on List/GetRuntime and recovers via Update.
	if err := st.UpsertSensoryConfig(ctx, store.SensoryRecord{
		Slot:       "stt",
		Mode:       "disabled",
		ProviderID: "custom",
		ConfigJSON: "{not-valid-json",
	}); err != nil {
		t.Fatalf("seed corrupted row: %v", err)
	}
	corruptList, err := cs.List(ctx)
	if err != nil || corruptList.Items[0].Mode != "disabled" {
		t.Fatalf("expected corrupted row listed safely, got %+v err=%v", corruptList, err)
	}
	corruptRT, err := cs.GetRuntime(ctx, "stt")
	if err != nil || corruptRT.Mode != "disabled" || corruptRT.APIKey != "" {
		t.Fatalf("expected corrupted GetRuntime degraded cleanly, got %+v err=%v", corruptRT, err)
	}
	if cs.IsSlotLocalCached("stt") {
		t.Fatalf("expected GetRuntime to refresh cached mode to disabled")
	}
	recovered, err := cs.Update(ctx, "stt", protocol.UpdateSensoryRequest{
		Mode:       "local",
		ProviderID: protocol.DefaultSTTModelID,
	})
	if err != nil || recovered.Mode != "local" {
		t.Fatalf("expected Update to recover corrupted row, got %+v err=%v", recovered, err)
	}

	// 5. Holding SQLite RMW lock mu MUST NOT block IsSlotLocalCached (pure memory leaf cacheMu).
	cs.mu.Lock()
	cacheReadDone := make(chan bool, 1)
	go func() {
		cacheReadDone <- cs.IsSlotLocalCached("tts")
	}()
	select {
	case isLocal := <-cacheReadDone:
		if !isLocal {
			cs.mu.Unlock()
			t.Fatalf("expected IsSlotLocalCached(\"tts\") == true while mu is held")
		}
	case <-time.After(500 * time.Millisecond):
		cs.mu.Unlock()
		t.Fatal("IsSlotLocalCached blocked while slotConfigStore.mu was held")
	}
	cs.mu.Unlock()

	// 6. Concurrent Update + GetRuntime + IsSlotLocalCached runs race-free and
	// converges cache with the final persisted DB mode.
	var (
		concWG     sync.WaitGroup
		readErrCnt atomic.Int32
	)
	modes := []string{"api", "disabled", "local"}
	for i := range 9 {
		mode := modes[i%len(modes)]
		concWG.Add(2)
		go func(m string) {
			defer concWG.Done()
			_, _ = cs.Update(ctx, "tts", protocol.UpdateSensoryRequest{
				Mode:       m,
				ProviderID: protocol.DefaultTTSModelID,
			})
			_ = cs.IsSlotLocalCached("tts")
		}(mode)
		go func() {
			defer concWG.Done()
			for range 3 {
				rt, rErr := cs.GetRuntime(ctx, "tts")
				if rErr != nil || !isValidMode(rt.Mode) {
					readErrCnt.Add(1)
				}
				_ = cs.IsSlotLocalCached("tts")
			}
		}()
	}
	concWG.Wait()
	if got := readErrCnt.Load(); got != 0 {
		t.Fatalf("concurrent GetRuntime observed %d errors/invalid modes", got)
	}

	// Check cached mode BEFORE calling GetRuntime so we verify concurrent Update/GetRuntime
	// cache sync against the persisted SQLite record directly.
	cachedLocal := cs.IsSlotLocalCached("tts")
	persisted, exists, err := st.GetSensoryConfig(ctx, "tts")
	if err != nil || !exists {
		t.Fatalf("read final persisted tts config: exists=%v err=%v", exists, err)
	}
	if cachedLocal != (persisted.Mode == "local") {
		t.Fatalf("cached mode diverged from persisted DB mode: cachedLocal=%v dbMode=%q", cachedLocal, persisted.Mode)
	}
}
