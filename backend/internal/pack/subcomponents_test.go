package pack

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestVoiceSynthGateMutualExclusionAndIdempotentRelease(t *testing.T) {
	gate := newVoiceSynthGate()

	releaseA, err := gate.Acquire("local-Alpha")
	if err != nil {
		t.Fatalf("first Acquire(local-Alpha) failed: %v", err)
	}

	// Same pack ID with different casing/whitespace must be rejected with ErrVoicePackSynthBusy.
	for _, variant := range []string{"local-alpha", "LOCAL-ALPHA", "  Local-Alpha  "} {
		if _, busyErr := gate.Acquire(variant); !errors.Is(busyErr, ErrVoicePackSynthBusy) {
			t.Fatalf("Acquire(%q) while local-Alpha active: got err=%v, want ErrVoicePackSynthBusy", variant, busyErr)
		}
	}

	// Different pack IDs must proceed in parallel without blocking each other.
	releaseB, err := gate.Acquire("local-beta")
	if err != nil {
		t.Fatalf("Acquire(local-beta) while local-Alpha active failed: %v", err)
	}
	defer releaseB()

	// Release first task, then allow a second task for the same pack to enter.
	releaseA()

	releaseA2, err := gate.Acquire("local-alpha")
	if err != nil {
		t.Fatalf("second Acquire(local-alpha) after release failed: %v", err)
	}

	// Re-invoking the stale first release must be a no-op and must not evict the second task.
	releaseA()
	releaseA()

	if _, busyErr := gate.Acquire("LOCAL-alpha"); !errors.Is(busyErr, ErrVoicePackSynthBusy) {
		t.Fatalf("Acquire after stale release1() re-call: got err=%v, want ErrVoicePackSynthBusy", busyErr)
	}

	releaseA2()
	releaseA3, err := gate.Acquire("local-alpha")
	if err != nil {
		t.Fatalf("third Acquire(local-alpha) after releaseA2 failed: %v", err)
	}
	releaseA3()
}

func TestVoiceSynthGateConcurrentStress(t *testing.T) {
	gate := newVoiceSynthGate()
	packVariants := [][]string{
		{"local-one", "LOCAL-ONE", " local-One "},
		{"local-two", "LOCAL-TWO", "Local-Two"},
		{"local-three", "local-THREE"},
	}

	activePerPack := make([]atomic.Int32, len(packVariants))
	maxObserved := make([]atomic.Int32, len(packVariants))
	var succeeded atomic.Int64
	var busyCount atomic.Int64

	var wg sync.WaitGroup
	const workersPerPack = 12
	const iterations = 100

	for pIdx, variants := range packVariants {
		for w := 0; w < workersPerPack; w++ {
			wg.Add(1)
			go func(idx int, names []string, workerID int) {
				defer wg.Done()
				for i := 0; i < iterations; i++ {
					name := names[(workerID+i)%len(names)]
					release, err := gate.Acquire(name)
					if err != nil {
						if !errors.Is(err, ErrVoicePackSynthBusy) {
							t.Errorf("unexpected error from Acquire(%q): %v", name, err)
							return
						}
						busyCount.Add(1)
						runtime.Gosched()
						continue
					}
					cur := activePerPack[idx].Add(1)
					for {
						prev := maxObserved[idx].Load()
						if cur <= prev || maxObserved[idx].CompareAndSwap(prev, cur) {
							break
						}
					}
					runtime.Gosched()
					activePerPack[idx].Add(-1)
					// Call release twice to verify idempotency under heavy contention.
					release()
					release()
					succeeded.Add(1)
				}
			}(pIdx, variants, w)
		}
	}
	wg.Wait()

	if succeeded.Load() == 0 {
		t.Fatal("expected non-zero successful acquisitions")
	}
	for idx := range packVariants {
		if got := maxObserved[idx].Load(); got != 1 {
			t.Fatalf("pack %d max concurrent holders = %d, want 1", idx, got)
		}
		if got := activePerPack[idx].Load(); got != 0 {
			t.Fatalf("pack %d leaked active count = %d", idx, got)
		}
		// Ensure all slots are cleanly reusable after stress completes.
		rel, err := gate.Acquire(packVariants[idx][0])
		if err != nil {
			t.Fatalf("pack %d still locked after stress: %v", idx, err)
		}
		rel()
	}
	_ = busyCount.Load()
}

func TestMediaTranscoderSlotLimitAndIdempotentRelease(t *testing.T) {
	tr := newMediaTranscoder(2)

	// Already-canceled context must fail immediately even when slots are available.
	canceledCtx, cancelAlready := context.WithCancel(context.Background())
	cancelAlready()
	if _, err := tr.acquireSlot(canceledCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("acquireSlot(canceledCtx): got %v, want context.Canceled", err)
	}

	rel1, err := tr.acquireSlot(context.Background())
	if err != nil {
		t.Fatalf("acquireSlot #1 failed: %v", err)
	}
	rel2, err := tr.acquireSlot(context.Background())
	if err != nil {
		t.Fatalf("acquireSlot #2 failed: %v", err)
	}

	// Third waiter must block while 2/2 slots are occupied and exit with context.Canceled on cancel.
	waitCtx, cancelWait := context.WithCancel(context.Background())
	waitErrCh := make(chan error, 1)
	go func() {
		rel, err := tr.acquireSlot(waitCtx)
		if err == nil {
			rel()
		}
		waitErrCh <- err
	}()

	select {
	case err := <-waitErrCh:
		t.Fatalf("third acquireSlot should have blocked while slots full, returned early: %v", err)
	case <-time.After(40 * time.Millisecond):
	}
	cancelWait()
	select {
	case err := <-waitErrCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("third acquireSlot after cancel: got %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for canceled acquireSlot to return")
	}

	// Release slot #1 twice: sync.Once must ensure only ONE slot is freed, not two.
	rel1()
	rel1()

	rel3, err := tr.acquireSlot(context.Background())
	if err != nil {
		t.Fatalf("acquireSlot #3 after releasing #1 failed: %v", err)
	}

	// Both slots (#2 and #3) are now occupied again; a 4th caller must still block until canceled.
	waitCtx4, cancelWait4 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelWait4()
	if _, err := tr.acquireSlot(waitCtx4); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("4th acquireSlot should block (proving double rel1 did not free 2 slots): got %v", err)
	}

	// Releasing slot #2 must wake up a waiting caller.
	waiterDone := make(chan func(), 1)
	go func() {
		rel, err := tr.acquireSlot(context.Background())
		if err != nil {
			t.Errorf("queued acquireSlot failed: %v", err)
			return
		}
		waiterDone <- rel
	}()
	rel2()
	select {
	case rel4 := <-waiterDone:
		rel4()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for queued acquireSlot after rel2()")
	}
	rel3()
}

func TestMediaTranscoderResolvePriorityErrorsAndConcurrency(t *testing.T) {
	tr := newMediaTranscoder(maxConcurrentTranscode)

	// Neither configured -> ErrFFmpegUnavailable.
	if _, err := tr.ResolveFFmpegBinary(); !errors.Is(err, ErrFFmpegUnavailable) {
		t.Fatalf("ResolveFFmpegBinary with empty config: got %v, want ErrFFmpegUnavailable", err)
	}

	runtimeDir := t.TempDir()
	tr.SetRuntimeDir(runtimeDir)
	if _, err := tr.ResolveFFmpegBinary(); !errors.Is(err, ErrFFmpegUnavailable) {
		t.Fatalf("ResolveFFmpegBinary missing bin/ffmpeg: got %v, want ErrFFmpegUnavailable", err)
	}

	binName := "ffmpeg"
	if runtime.GOOS == "windows" {
		binName = "ffmpeg.exe"
	}
	runtimeBinPath := filepath.Join(runtimeDir, "bin", binName)
	if err := os.MkdirAll(filepath.Dir(runtimeBinPath), 0o755); err != nil {
		t.Fatalf("mkdir bin dir: %v", err)
	}
	if err := os.WriteFile(runtimeBinPath, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write stub runtime ffmpeg: %v", err)
	}

	got, err := tr.ResolveFFmpegBinary()
	if err != nil {
		t.Fatalf("ResolveFFmpegBinary from runtimeDir failed: %v", err)
	}
	if !strings.EqualFold(filepath.Clean(got), filepath.Clean(runtimeBinPath)) {
		t.Fatalf("ResolveFFmpegBinary = %q, want %q", got, runtimeBinPath)
	}

	// Explicit ffmpegPath takes precedence over runtimeDir.
	customBin := filepath.Join(t.TempDir(), binName)
	if err := os.WriteFile(customBin, []byte("custom"), 0o755); err != nil {
		t.Fatalf("write custom ffmpeg: %v", err)
	}
	tr.SetFFmpegPath(customBin)
	got, err = tr.ResolveFFmpegBinary()
	if err != nil {
		t.Fatalf("ResolveFFmpegBinary with explicit ffmpegPath failed: %v", err)
	}
	if !strings.EqualFold(filepath.Clean(got), filepath.Clean(customBin)) {
		t.Fatalf("ResolveFFmpegBinary explicit = %q, want %q", got, customBin)
	}

	// Invalid explicit ffmpegPath must fail with ErrFFmpegUnavailable rather than falling back silently.
	tr.SetFFmpegPath(filepath.Join(t.TempDir(), "missing-"+binName))
	if _, err := tr.ResolveFFmpegBinary(); !errors.Is(err, ErrFFmpegUnavailable) {
		t.Fatalf("ResolveFFmpegBinary invalid explicit path: got %v, want ErrFFmpegUnavailable", err)
	}

	// Explicit directory path must also fail with ErrFFmpegUnavailable.
	tr.SetFFmpegPath(t.TempDir())
	if _, err := tr.ResolveFFmpegBinary(); !errors.Is(err, ErrFFmpegUnavailable) {
		t.Fatalf("ResolveFFmpegBinary directory path: got %v, want ErrFFmpegUnavailable", err)
	}

	// Clearing explicit ffmpegPath restores runtimeDir lookup.
	tr.SetFFmpegPath("   ")
	got, err = tr.ResolveFFmpegBinary()
	if err != nil {
		t.Fatalf("ResolveFFmpegBinary after clearing explicit path failed: %v", err)
	}
	if !strings.EqualFold(filepath.Clean(got), filepath.Clean(runtimeBinPath)) {
		t.Fatalf("ResolveFFmpegBinary fallback = %q, want %q", got, runtimeBinPath)
	}

	// Concurrent SetRuntimeDir / SetFFmpegPath / ResolveFFmpegBinary must remain race-free.
	missingBin := filepath.Join(t.TempDir(), "absent-"+binName)
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 80; i++ {
				switch (id + i) % 4 {
				case 0:
					tr.SetRuntimeDir(runtimeDir)
				case 1:
					tr.SetRuntimeDir("")
				case 2:
					tr.SetFFmpegPath(customBin)
				case 3:
					if i%2 == 0 {
						tr.SetFFmpegPath("")
					} else {
						tr.SetFFmpegPath(missingBin)
					}
				}
			}
		}(g)
	}
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 120; i++ {
				resolved, rErr := tr.ResolveFFmpegBinary()
				if rErr != nil {
					if !errors.Is(rErr, ErrFFmpegUnavailable) {
						t.Errorf("unexpected ResolveFFmpegBinary error: %v", rErr)
						return
					}
					continue
				}
				if !strings.EqualFold(filepath.Clean(resolved), filepath.Clean(customBin)) &&
					!strings.EqualFold(filepath.Clean(resolved), filepath.Clean(runtimeBinPath)) {
					t.Errorf("unexpected resolved path %q", resolved)
					return
				}
			}
		}()
	}
	wg.Wait()
}
