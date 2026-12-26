package envcheck

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muxiaokui-companion/internal/protocol"
)

func TestHardwareCacheCoalescingTTLDeepCopyDegradedAndForceRefresh(t *testing.T) {
	cache := newHardwareCache(40 * time.Millisecond)

	// 1. Concurrent cold callers coalesce behind probeMu into exactly 1 probe.
	probeStarted := make(chan struct{})
	releaseProbe := make(chan struct{})
	var probeCalls atomic.Int32
	sourceGPUs := []protocol.GPUInfo{{Name: "RX 9070 XT", Vendor: "amd", VRAMGB: 16, IsDiscrete: true}}
	sourceLUIDs := []string{"luid_0x00000000_0x0000fbc0_"}
	sourceWarnings := []string{"initial warning"}

	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	results := make([]hwSnapshot, workers)
	errs := make([]error, workers)
	for i := range workers {
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = cache.GetOrProbe(context.Background(), false, func(ctx context.Context) (hwSnapshot, bool, error) {
				if probeCalls.Add(1) == 1 {
					close(probeStarted)
					<-releaseProbe
				}
				return hwSnapshot{
					cpuName:  "Ryzen 7 5800X3D",
					ramGB:    64,
					gpus:     sourceGPUs,
					gpuLUIDs: sourceLUIDs,
					warnings: sourceWarnings,
					at:       time.Now(),
				}, true, nil
			})
		}(i)
	}

	<-probeStarted
	close(releaseProbe)
	wg.Wait()

	if got := probeCalls.Load(); got != 1 {
		t.Fatalf("expected concurrent GetOrProbe calls to coalesce into 1 probe, got %d", got)
	}
	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("worker %d unexpected error: %v", i, errs[i])
		}
		if results[i].cpuName != "Ryzen 7 5800X3D" || len(results[i].gpus) != 1 || results[i].gpus[0].Name != "RX 9070 XT" {
			t.Fatalf("worker %d unexpected snapshot: %+v", i, results[i])
		}
	}

	// 2. Deep copy isolation: mutating source slices and returned slices cannot corrupt cache.
	sourceGPUs[0].Name = "SOURCE_MUTATED"
	sourceLUIDs[0] = "SOURCE_MUTATED"
	sourceWarnings[0] = "SOURCE_MUTATED"
	results[0].gpus[0].Name = "CALLER_MUTATED"
	results[0].gpuLUIDs[0] = "CALLER_MUTATED"
	results[0].warnings[0] = "CALLER_MUTATED"

	hit, err := cache.GetOrProbe(context.Background(), false, func(context.Context) (hwSnapshot, bool, error) {
		probeCalls.Add(1)
		return hwSnapshot{cpuName: "should-not-run"}, true, nil
	})
	if err != nil {
		t.Fatalf("cached GetOrProbe failed: %v", err)
	}
	if probeCalls.Load() != 1 {
		t.Fatalf("expected TTL cache hit without re-probing, got probeCalls=%d", probeCalls.Load())
	}
	if hit.gpus[0].Name != "RX 9070 XT" || hit.gpuLUIDs[0] != "luid_0x00000000_0x0000fbc0_" || hit.warnings[0] != "initial warning" {
		t.Fatalf("hardwareCache failed deep copy isolation: %+v", hit)
	}

	// 3. forceRefresh=true returning cacheable=false (degraded fallback) must NOT pollute cache.
	degraded, err := cache.GetOrProbe(context.Background(), true, func(context.Context) (hwSnapshot, bool, error) {
		probeCalls.Add(1)
		return hwSnapshot{
			warnings: []string{"CIM 降级基础信息"},
			at:       time.Now(),
		}, false, nil
	})
	if err != nil {
		t.Fatalf("degraded GetOrProbe failed: %v", err)
	}
	if probeCalls.Load() != 2 || len(degraded.warnings) != 1 || degraded.warnings[0] != "CIM 降级基础信息" {
		t.Fatalf("unexpected degraded snapshot: calls=%d snap=%+v", probeCalls.Load(), degraded)
	}
	// Existing cached snapshot must remain intact (not replaced by degraded fallback).
	stillHealthy, err := cache.GetOrProbe(context.Background(), false, func(context.Context) (hwSnapshot, bool, error) {
		probeCalls.Add(1)
		return hwSnapshot{cpuName: "unexpected"}, true, nil
	})
	if err != nil || probeCalls.Load() != 2 || stillHealthy.cpuName != "Ryzen 7 5800X3D" {
		t.Fatalf("degraded snapshot polluted existing cache: calls=%d snap=%+v err=%v", probeCalls.Load(), stillHealthy, err)
	}

	// 4. forceRefresh=true with cacheable=true refreshes cached entry immediately.
	refreshed, err := cache.GetOrProbe(context.Background(), true, func(context.Context) (hwSnapshot, bool, error) {
		probeCalls.Add(1)
		return hwSnapshot{
			cpuName: "Ryzen 9 9950X",
			ramGB:   128,
			gpus:    []protocol.GPUInfo{{Name: "RTX 5090", Vendor: "nvidia", VRAMGB: 32, IsDiscrete: true}},
			at:      time.Now(),
		}, true, nil
	})
	if err != nil || probeCalls.Load() != 3 || refreshed.cpuName != "Ryzen 9 9950X" {
		t.Fatalf("forceRefresh failed: calls=%d snap=%+v err=%v", probeCalls.Load(), refreshed, err)
	}

	// 5. Waiting past TTL expires cache and triggers fresh probe.
	time.Sleep(55 * time.Millisecond)
	afterExpiry, err := cache.GetOrProbe(context.Background(), false, func(context.Context) (hwSnapshot, bool, error) {
		probeCalls.Add(1)
		return hwSnapshot{cpuName: "Post-TTL CPU", ramGB: 32}, true, nil
	})
	if err != nil || probeCalls.Load() != 4 || afterExpiry.cpuName != "Post-TTL CPU" {
		t.Fatalf("expected re-probe after TTL expiry: calls=%d snap=%+v err=%v", probeCalls.Load(), afterExpiry, err)
	}

	// 6. Empty cache receiving cacheable=false must remain empty so next call probes again.
	emptyCache := newHardwareCache(time.Minute)
	var emptyCalls atomic.Int32
	deg1, err := emptyCache.GetOrProbe(context.Background(), false, func(context.Context) (hwSnapshot, bool, error) {
		emptyCalls.Add(1)
		return hwSnapshot{warnings: []string{"degraded"}}, false, nil
	})
	if err != nil || emptyCalls.Load() != 1 || len(deg1.warnings) != 1 {
		t.Fatalf("first degraded call unexpected: calls=%d snap=%+v err=%v", emptyCalls.Load(), deg1, err)
	}
	ok2, err := emptyCache.GetOrProbe(context.Background(), false, func(context.Context) (hwSnapshot, bool, error) {
		emptyCalls.Add(1)
		return hwSnapshot{cpuName: "Recovered CPU", ramGB: 16}, true, nil
	})
	if err != nil || emptyCalls.Load() != 2 || ok2.cpuName != "Recovered CPU" {
		t.Fatalf("expected non-cacheable result not to block recovery probe: calls=%d snap=%+v err=%v", emptyCalls.Load(), ok2, err)
	}

	// 7. Canceled context and probe errors propagate without caching.
	errCache := newHardwareCache(time.Minute)
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := errCache.GetOrProbe(cancelCtx, false, func(context.Context) (hwSnapshot, bool, error) {
		t.Fatal("probeFn must not execute when ctx is already canceled")
		return hwSnapshot{}, false, nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	wantErr := errors.New("probe boom")
	if _, err := errCache.GetOrProbe(context.Background(), false, func(context.Context) (hwSnapshot, bool, error) {
		return hwSnapshot{}, true, wantErr
	}); !errors.Is(err, wantErr) {
		t.Fatalf("expected probe error %v, got %v", wantErr, err)
	}
}

func TestHardwareCacheCachedOrNativePopulateAndDeepCopy(t *testing.T) {
	var nilCache *hardwareCache
	if _, ok := nilCache.CachedOrNative(func() (hwSnapshot, bool) { return hwSnapshot{cpuName: "x"}, true }); ok {
		t.Fatal("nil hardwareCache.CachedOrNative must return false")
	}

	cache := newHardwareCache(time.Minute)
	if _, ok := cache.CachedOrNative(nil); ok {
		t.Fatal("empty cache with nil nativeFn must return false")
	}
	if _, ok := cache.CachedOrNative(func() (hwSnapshot, bool) { return hwSnapshot{}, false }); ok {
		t.Fatal("empty cache with failing nativeFn must return false")
	}

	var nativeCalls atomic.Int32
	srcGPUs := []protocol.GPUInfo{{Name: "RX 9070 XT", Vendor: "amd", VRAMGB: 16, IsDiscrete: true}}
	srcLUIDs := []string{"luid_0x00000000_0x0000fbc0_"}
	nativeFn := func() (hwSnapshot, bool) {
		nativeCalls.Add(1)
		return hwSnapshot{
			cpuName:  "Native CPU",
			ramGB:    32,
			gpus:     srcGPUs,
			gpuLUIDs: srcLUIDs,
		}, true
	}

	first, ok := cache.CachedOrNative(nativeFn)
	if !ok || nativeCalls.Load() != 1 || first.cpuName != "Native CPU" || len(first.gpus) != 1 || first.gpuLUIDs[0] != "luid_0x00000000_0x0000fbc0_" {
		t.Fatalf("first CachedOrNative unexpected: ok=%v calls=%d snap=%+v", ok, nativeCalls.Load(), first)
	}

	// Mutate both source and first returned copy.
	srcGPUs[0].Name = "SRC_TAMPERED"
	srcLUIDs[0] = "SRC_TAMPERED"
	first.gpus[0].Name = "RET_TAMPERED"
	first.gpuLUIDs[0] = "RET_TAMPERED"

	// Subsequent concurrent reads must hit cache without calling nativeFn again and return isolated copies.
	const readers = 8
	var wg sync.WaitGroup
	wg.Add(readers)
	for range readers {
		go func() {
			defer wg.Done()
			got, hit := cache.CachedOrNative(nativeFn)
			if !hit || got.gpus[0].Name != "RX 9070 XT" || got.gpuLUIDs[0] != "luid_0x00000000_0x0000fbc0_" {
				t.Errorf("subsequent CachedOrNative corrupted or missed: hit=%v snap=%+v", hit, got)
			}
			got.gpus[0].Name = "CONCURRENT_TAMPER"
		}()
	}
	wg.Wait()
	if nativeCalls.Load() != 1 {
		t.Fatalf("expected CachedOrNative to invoke nativeFn once, got %d", nativeCalls.Load())
	}
}

func TestRuntimeCacheCoalescingInvalidateWriteBackGuardDeepCopyAndTTL(t *testing.T) {
	var nilCache *runtimeCache
	nilCache.Invalidate() // must not panic

	// 1. Concurrent cold calls coalesce into 1 probe.
	cache := newRuntimeCache(40 * time.Millisecond)
	probeStarted := make(chan struct{})
	releaseProbe := make(chan struct{})
	var probeCalls atomic.Int32
	srcRuntimes := []protocol.RuntimeComponent{{ID: protocol.RuntimeIDNode, Version: "v24.24.0", Ready: true}}
	srcWarnings := []string{"warn-1"}

	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			rts, warns, err := cache.GetOrProbe(context.Background(), false, func(ctx context.Context) ([]protocol.RuntimeComponent, []string, error) {
				if probeCalls.Add(1) == 1 {
					close(probeStarted)
					<-releaseProbe
				}
				return srcRuntimes, srcWarnings, nil
			})
			if err != nil || len(rts) != 1 || rts[0].Version != "v24.24.0" || len(warns) != 1 {
				t.Errorf("unexpected coalesced result: rts=%+v warns=%+v err=%v", rts, warns, err)
			}
			// Mutate returned slices under -race to prove each caller gets an independent copy.
			rts[0].Version = "MUTATED_BY_CALLER"
			warns[0] = "MUTATED_BY_CALLER"
		}()
	}
	<-probeStarted
	close(releaseProbe)
	wg.Wait()
	if probeCalls.Load() != 1 {
		t.Fatalf("expected coalesced runtime probe count 1, got %d", probeCalls.Load())
	}

	// 2. Deep copy isolation against both source mutation and caller mutation.
	srcRuntimes[0].Version = "MUTATED_SOURCE"
	srcWarnings[0] = "MUTATED_SOURCE"
	hitRts, hitWarns, err := cache.GetOrProbe(context.Background(), false, func(context.Context) ([]protocol.RuntimeComponent, []string, error) {
		probeCalls.Add(1)
		return nil, nil, nil
	})
	if err != nil || probeCalls.Load() != 1 || hitRts[0].Version != "v24.24.0" || hitWarns[0] != "warn-1" {
		t.Fatalf("runtimeCache deep copy isolation broken: calls=%d rts=%+v warns=%+v err=%v", probeCalls.Load(), hitRts, hitWarns, err)
	}

	// 3. TTL expiry forces re-probe.
	time.Sleep(55 * time.Millisecond)
	expRts, _, err := cache.GetOrProbe(context.Background(), false, func(context.Context) ([]protocol.RuntimeComponent, []string, error) {
		probeCalls.Add(1)
		return []protocol.RuntimeComponent{{ID: protocol.RuntimeIDNode, Version: "v24.25.0", Ready: true}}, nil, nil
	})
	if err != nil || probeCalls.Load() != 2 || expRts[0].Version != "v24.25.0" {
		t.Fatalf("expected re-probe after TTL expiry: calls=%d rts=%+v err=%v", probeCalls.Load(), expRts, err)
	}

	// 4. Concurrent Invalidate while a probe is blocked must NOT deadlock and must block stale write-back.
	invCache := newRuntimeCache(time.Minute)
	inFlightEntered := make(chan struct{})
	inFlightRelease := make(chan struct{})
	inFlightDone := make(chan struct{})
	var staleResult []protocol.RuntimeComponent
	var staleErr error

	go func() {
		defer close(inFlightDone)
		staleResult, _, staleErr = invCache.GetOrProbe(context.Background(), false, func(context.Context) ([]protocol.RuntimeComponent, []string, error) {
			close(inFlightEntered)
			<-inFlightRelease
			return []protocol.RuntimeComponent{{ID: protocol.RuntimeIDDSH, Version: "stale-v1", Ready: false}}, nil, nil
		})
	}()

	<-inFlightEntered

	// Invalidate must complete immediately without waiting for probeMu.
	invalidated := make(chan struct{})
	go func() {
		invCache.Invalidate()
		close(invalidated)
	}()
	select {
	case <-invalidated:
	case <-time.After(2 * time.Second):
		t.Fatal("Invalidate deadlocked while GetOrProbe held probeMu")
	}

	close(inFlightRelease)
	<-inFlightDone
	if staleErr != nil || len(staleResult) != 1 || staleResult[0].Version != "stale-v1" {
		t.Fatalf("in-flight caller expected its own probe result stale-v1, got rts=%+v err=%v", staleResult, staleErr)
	}

	// Next non-forced GetOrProbe must NOT see stale-v1 cached; it must re-probe fresh-v2 and cache it.
	var freshCalls atomic.Int32
	fresh1, _, err := invCache.GetOrProbe(context.Background(), false, func(context.Context) ([]protocol.RuntimeComponent, []string, error) {
		freshCalls.Add(1)
		return []protocol.RuntimeComponent{{ID: protocol.RuntimeIDDSH, Version: "fresh-v2", Ready: true}}, nil, nil
	})
	if err != nil || freshCalls.Load() != 1 || len(fresh1) != 1 || fresh1[0].Version != "fresh-v2" {
		t.Fatalf("expected fresh-v2 re-probe after concurrent Invalidate, calls=%d rts=%+v err=%v", freshCalls.Load(), fresh1, err)
	}
	fresh2, _, err := invCache.GetOrProbe(context.Background(), false, func(context.Context) ([]protocol.RuntimeComponent, []string, error) {
		freshCalls.Add(1)
		return []protocol.RuntimeComponent{{ID: protocol.RuntimeIDDSH, Version: "unexpected-v3"}}, nil, nil
	})
	if err != nil || freshCalls.Load() != 1 || len(fresh2) != 1 || fresh2[0].Version != "fresh-v2" {
		t.Fatalf("expected fresh-v2 cached on subsequent call, calls=%d rts=%+v err=%v", freshCalls.Load(), fresh2, err)
	}

	// 5. Concurrent stress test mixing GetOrProbe, forceRefresh, and Invalidate under -race.
	stressCache := newRuntimeCache(5 * time.Millisecond)
	var stressWG sync.WaitGroup
	for g := range 6 {
		stressWG.Add(1)
		go func(worker int) {
			defer stressWG.Done()
			for i := range 40 {
				if worker == 0 && i%4 == 0 {
					stressCache.Invalidate()
					continue
				}
				rts, warns, sErr := stressCache.GetOrProbe(context.Background(), i%7 == 0, func(context.Context) ([]protocol.RuntimeComponent, []string, error) {
					return []protocol.RuntimeComponent{{ID: protocol.RuntimeIDUV, Version: "0.9.0", Ready: true}}, []string{"w"}, nil
				})
				if sErr != nil || len(rts) != 1 || len(warns) != 1 {
					t.Errorf("stress worker %d iter %d failed: rts=%+v warns=%+v err=%v", worker, i, rts, warns, sErr)
					return
				}
				rts[0].Version = "scratch"
				warns[0] = "scratch"
			}
		}(g)
	}
	stressWG.Wait()
}

func TestMetricsCollectorWithClockOption(t *testing.T) {
	det := NewDetector(
		t.TempDir(),
		t.TempDir(),
		nil,
		WithNativeHardwareProbe(func() (hwSnapshot, bool) {
			return hwSnapshot{
				cpuName:  "Option Test CPU",
				ramGB:    32,
				gpus:     []protocol.GPUInfo{{Name: "Option Test GPU", Vendor: "amd", VRAMGB: 16, IsDiscrete: true}},
				gpuLUIDs: []string{"luid_0x00000000_0x0000fbc0_"},
				at:       time.Now(),
			}, true
		}),
	)

	// 1. WithClock(nil) and nil MetricsOption safely fall back to time.Now.
	before := time.Now().Add(-2 * time.Second).UnixMilli()
	defaultCollector := NewMetricsCollector(det, nil, nil, nil, WithClock(nil))
	defer defaultCollector.Close()
	defaultSnap := defaultCollector.Collect(context.Background())
	after := time.Now().Add(2 * time.Second).UnixMilli()
	if defaultSnap.TimestampMS < before || defaultSnap.TimestampMS > after {
		t.Fatalf("expected WithClock(nil) to fall back to time.Now (%d..%d), got %d", before, after, defaultSnap.TimestampMS)
	}

	// 2. Custom clock via WithClock controls snapshot timestamp, cache hit, and exact TTL expiry.
	var clockMu sync.Mutex
	cur := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return cur
	}
	setNow := func(next time.Time) {
		clockMu.Lock()
		cur = next
		clockMu.Unlock()
	}

	var calls atomic.Int32
	customCollector := NewMetricsCollector(
		det,
		nil,
		[]ModuleProbe{
			{
				ID:    "voice",
				Label: "语音引擎",
				Snapshot: func() (int, string) {
					calls.Add(1)
					return 0, "standby"
				},
			},
		},
		WithClock(getNow),
	)
	defer customCollector.Close()

	s1 := customCollector.Collect(context.Background())
	if calls.Load() != 1 || s1.TimestampMS != cur.UnixMilli() {
		t.Fatalf("cold collect unexpected: calls=%d ts=%d want=%d", calls.Load(), s1.TimestampMS, cur.UnixMilli())
	}

	setNow(cur.Add(metricsCacheTTL - time.Millisecond))
	s2 := customCollector.Collect(context.Background())
	if calls.Load() != 1 || s2.TimestampMS != s1.TimestampMS {
		t.Fatalf("expected cache hit 1ms before TTL expiry: calls=%d ts=%d want=%d", calls.Load(), s2.TimestampMS, s1.TimestampMS)
	}

	tExpire := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC).Add(metricsCacheTTL)
	setNow(tExpire)
	s3 := customCollector.Collect(context.Background())
	if calls.Load() != 2 || s3.TimestampMS != tExpire.UnixMilli() {
		t.Fatalf("expected refresh at exact TTL expiry: calls=%d ts=%d want=%d", calls.Load(), s3.TimestampMS, tExpire.UnixMilli())
	}
}
