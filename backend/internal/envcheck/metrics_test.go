package envcheck

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muxiaokui-companion/internal/protocol"
)

func TestBuildVRAMProcessBreakdown(t *testing.T) {
	const mb uint64 = 1024 * 1024

	// 1. Empty / zero-value / invalid PIDs must yield zero total and nil process list.
	if total, list := buildVRAMProcessBreakdown(nil, nil, nil, nil); total != 0 || list != nil {
		t.Fatalf("expected (0, nil) for nil map, got (%v, %+v)", total, list)
	}
	zeroInput := map[int]uint64{
		0:   512 * mb,
		-10: 512 * mb,
		100: 0,
	}
	if total, list := buildVRAMProcessBreakdown(zeroInput, map[int]moduleAttribution{100: {id: "core", label: "桌宠主服务"}}, nil, nil); total != 0 || list != nil {
		t.Fatalf("expected (0, nil) for zero/invalid entries, got (%v, %+v)", total, list)
	}

	// 2. Attribution precedence, thresholds, sanitization, companion total, tie-breaking, and Top 8 cap.
	processBytes := map[int]uint64{
		// Companion module process: takes precedence over windowLookup.
		101: 5200 * mb,
		// Companion UI window process via windowLookup.
		102: 128 * mb,
		// Companion process below 1.0 MB display threshold (0.6 MB): excluded from Top 8, still counted in AppTotalVRAMMB.
		103: 6 * mb / 10,
		// Companion process exactly at 1.0 MB display threshold: included in both.
		104: 1 * mb,
		// External process below 8.0 MB display threshold (7.9 MB): excluded from list and AppTotalVRAMMB.
		201: 79 * mb / 10,
		// External process exactly at 8.0 MB threshold: included in list, not AppTotalVRAMMB.
		202: 8 * mb,
		// External processes with identical VRAMMB to test stable PID ascending tie-breaker.
		305: 500 * mb,
		301: 500 * mb,
		// Additional external processes to exceed Top 8 (total qualifying = 11 > 8).
		401: 1200 * mb,
		402: 900 * mb,
		403: 600 * mb,
		404: 300 * mb,
		405: 250 * mb,
		406: 150 * mb,
	}
	pidModule := map[int]moduleAttribution{
		101: {id: "voice", label: "语音引擎"},
		103: {id: "core", label: "桌宠主服务"},
		104: {id: "brain", label: "对话大脑"},
	}
	names := map[int]string{
		101: `C:\Users\Alice\Private\python.exe`, // must strip sensitive path
		102: "msedgewebview2.exe",
		104: "/opt/local/bin/node",
		202: "   ", // must fall back to pid-202
		301: "chrome.exe",
		305: "dwm.exe",
		401: "game.exe",
		402: "blender.exe",
		403: "obs64.exe",
		404: "discord.exe",
		405: "code.exe",
		406: ".", // must fall back to pid-406
	}
	windowLookup := func(pid int) (string, bool) {
		if pid == 101 || pid == 102 {
			return "桌宠窗口", true
		}
		return "", false
	}

	appTotal, top := buildVRAMProcessBreakdown(
		processBytes,
		pidModule,
		func(pid int) string { return names[pid] },
		windowLookup,
	)

	// Companion total = 5200 + 128 + 0.6 + 1.0 = 5329.6 MB (PID 103 & 104 included even though PID 103/104 are outside Top 8).
	if appTotal != 5329.6 {
		t.Fatalf("expected appTotalVRAMMB=5329.6, got %v", appTotal)
	}
	if len(top) != 8 {
		t.Fatalf("expected Top 8 processes, got %d: %+v", len(top), top)
	}

	// Expected Top 8 order: 101(5200), 401(1200), 402(900), 403(600), 301(500), 305(500), 404(300), 405(250).
	wantPIDs := []int{101, 401, 402, 403, 301, 305, 404, 405}
	for i, wantPID := range wantPIDs {
		if top[i].PID != wantPID {
			t.Fatalf("rank %d: expected PID %d, got %+v", i, wantPID, top[i])
		}
	}
	// Verify module attribution takes precedence over windowLookup and strips paths.
	if top[0].ModuleID != "voice" || top[0].ModuleLabel != "语音引擎" || !top[0].IsCompanion || top[0].Name != "python.exe" {
		t.Fatalf("unexpected top[0] attribution/name: %+v", top[0])
	}
	// Verify external process fields.
	if top[1].IsCompanion || top[1].ModuleID != "" || top[1].ModuleLabel != "" {
		t.Fatalf("expected external process to have empty module fields, got %+v", top[1])
	}

	// 3. Verify UI window attribution and name fallbacks on a smaller set where all items fit inside Top 8.
	smallBytes := map[int]uint64{
		102: 128 * mb,
		104: 1 * mb,
		201: 79 * mb / 10,
		202: 8 * mb,
		406: 150 * mb,
	}
	smallTotal, smallList := buildVRAMProcessBreakdown(
		smallBytes,
		pidModule,
		func(pid int) string { return names[pid] },
		windowLookup,
	)
	if smallTotal != 129.0 {
		t.Fatalf("expected smallTotal=129.0, got %v", smallTotal)
	}
	if len(smallList) != 4 {
		t.Fatalf("expected 4 processes (201 filtered out), got %d: %+v", len(smallList), smallList)
	}
	if smallList[0].PID != 406 || smallList[0].Name != "pid-406" {
		t.Fatalf("expected '.' name to fall back to pid-406, got %+v", smallList[0])
	}
	if smallList[1].PID != 102 || smallList[1].ModuleID != "ui" || smallList[1].ModuleLabel != "桌宠窗口" || !smallList[1].IsCompanion {
		t.Fatalf("expected UI window attribution for PID 102, got %+v", smallList[1])
	}
	if smallList[2].PID != 202 || smallList[2].Name != "pid-202" || smallList[2].IsCompanion {
		t.Fatalf("expected blank name fallback for PID 202, got %+v", smallList[2])
	}
	if smallList[3].PID != 104 || smallList[3].Name != "node" || smallList[3].ModuleID != "brain" || !smallList[3].IsCompanion {
		t.Fatalf("expected POSIX path basename for PID 104, got %+v", smallList[3])
	}
}

func TestMetricsCollectorCollect(t *testing.T) {
	det := NewDetector(t.TempDir(), t.TempDir(), nil)
	collector := NewMetricsCollector(
		det,
		func(context.Context) string { return t.TempDir() },
		[]ModuleProbe{
			{
				ID:          "brain",
				Label:       "对话大脑",
				IncludeTree: true,
				Snapshot:    func() (int, string) { return 0, "stopped" },
			},
			{
				ID:          "voice",
				Label:       "语音引擎",
				IncludeTree: true,
				Snapshot:    func() (int, string) { return 0, "warming" },
			},
		},
	)
	defer collector.Close()

	snap := collector.Collect(context.Background())
	if snap.TimestampMS <= 0 {
		t.Fatalf("expected positive timestamp, got %d", snap.TimestampMS)
	}
	if snap.CPUPercent < 0 || snap.CPUPercent > 100 {
		t.Fatalf("cpuPercent out of range: %v", snap.CPUPercent)
	}
	if len(snap.Modules) != 3 {
		t.Fatalf("expected 3 modules (core + 2 probes), got %d", len(snap.Modules))
	}
	if snap.Modules[0].ID != "core" || snap.Modules[0].State != "running" {
		t.Fatalf("unexpected core module: %+v", snap.Modules[0])
	}
	if snap.Modules[0].MemoryMB <= 0 {
		t.Fatalf("expected core process memory > 0 MB, got %v", snap.Modules[0].MemoryMB)
	}
	if snap.Modules[1].State != "standby" || snap.Modules[1].MemoryMB != 0 {
		t.Fatalf("expected stopped probe to be standby with 0 MB, got %+v", snap.Modules[1])
	}
	if snap.Modules[2].State != "starting" {
		t.Fatalf("expected warming probe to map to starting, got %+v", snap.Modules[2])
	}
	if runtime.GOOS == "windows" {
		if snap.RAMTotalGB <= 0 || snap.RAMUsedGB <= 0 || snap.RAMPercent <= 0 || snap.RAMPercent > 100 {
			t.Fatalf("expected valid native Windows RAM metrics, got used=%v total=%v pct=%v", snap.RAMUsedGB, snap.RAMTotalGB, snap.RAMPercent)
		}
		if snap.DiskFreeGB == nil || *snap.DiskFreeGB <= 0 {
			t.Fatalf("expected valid DiskFreeGB on Windows, got %v", snap.DiskFreeGB)
		}
	}
	if snap.AppTotalMB < snap.Modules[0].MemoryMB {
		t.Fatalf("expected appTotalMb (%v) >= core memory (%v)", snap.AppTotalMB, snap.Modules[0].MemoryMB)
	}
	if snap.AppTotalVRAMMB < 0 {
		t.Fatalf("expected non-negative appTotalVramMb, got %v", snap.AppTotalVRAMMB)
	}
	for _, mod := range snap.Modules {
		if mod.VRAMMB < 0 {
			t.Fatalf("expected non-negative module VRAMMB for %s, got %v", mod.ID, mod.VRAMMB)
		}
	}
	if runtime.GOOS == "windows" && snap.VRAMAvailable {
		t.Logf("Windows live GPU VRAM: gpu=%q used=%.2f/%.1fGB appTotalVram=%.1fMB processes=%+v",
			snap.GPUName, snap.VRAMUsedGB, snap.VRAMTotalGB, snap.AppTotalVRAMMB, snap.VRAMProcesses)
		if len(snap.VRAMProcesses) > vramProcessTopLimit {
			t.Fatalf("expected at most %d VRAM processes, got %d", vramProcessTopLimit, len(snap.VRAMProcesses))
		}
		for i, proc := range snap.VRAMProcesses {
			if proc.PID <= 0 {
				t.Fatalf("vramProcesses[%d] invalid PID: %+v", i, proc)
			}
			if proc.Name == "" || strings.ContainsAny(proc.Name, `\/`) {
				t.Fatalf("vramProcesses[%d] invalid sanitized Name: %+v", i, proc)
			}
			if proc.VRAMMB <= 0 {
				t.Fatalf("vramProcesses[%d] expected positive VRAMMB: %+v", i, proc)
			}
			if proc.IsCompanion && (proc.ModuleID == "" || proc.ModuleLabel == "") {
				t.Fatalf("vramProcesses[%d] companion process missing module metadata: %+v", i, proc)
			}
			if !proc.IsCompanion && (proc.ModuleID != "" || proc.ModuleLabel != "") {
				t.Fatalf("vramProcesses[%d] external process must not carry module metadata: %+v", i, proc)
			}
			if i > 0 {
				prev := snap.VRAMProcesses[i-1]
				if proc.VRAMMB > prev.VRAMMB || (proc.VRAMMB == prev.VRAMMB && proc.PID <= prev.PID) {
					t.Fatalf("vramProcesses not sorted descending by VRAMMB (then PID asc) at %d: prev=%+v cur=%+v", i, prev, proc)
				}
			}
		}
	}
	// Ensure passing self PID in a probe does not double-count self memory or VRAM.
	dupCollector := NewMetricsCollector(det, nil, []ModuleProbe{
		{
			ID:       "dup",
			Label:    "重复检测",
			Snapshot: func() (int, string) { return os.Getpid(), "ready" },
		},
	})
	defer dupCollector.Close()
	dupSnap := dupCollector.Collect(context.Background())
	if dupSnap.Modules[1].MemoryMB != 0 || dupSnap.Modules[1].VRAMMB != 0 {
		t.Fatalf("expected self PID probe to be ignored for memory/VRAM, got %+v", dupSnap.Modules[1])
	}

	// End-to-end Windows live verification: attribute an active GPU PID to a probe and verify
	// module VRAM, companion attribution, AppTotalVRAMMB, and cross-probe deduplication.
	if runtime.GOOS == "windows" && snap.VRAMAvailable && len(snap.VRAMProcesses) > 0 {
		samplePID := snap.VRAMProcesses[0].PID
		attrCollector := NewMetricsCollector(det, nil, []ModuleProbe{
			{
				ID:          "voice",
				Label:       "语音引擎",
				IncludeTree: false,
				Snapshot:    func() (int, string) { return samplePID, "running" },
			},
			{
				ID:          "voice_dup",
				Label:       "重复归属检测",
				IncludeTree: false,
				Snapshot:    func() (int, string) { return samplePID, "running" },
			},
		})
		defer attrCollector.Close()
		attrSnap := attrCollector.Collect(context.Background())
		if attrSnap.Modules[2].MemoryMB != 0 || attrSnap.Modules[2].VRAMMB != 0 {
			t.Fatalf("expected duplicate probe PID %d to be deduplicated, got %+v", samplePID, attrSnap.Modules[2])
		}
		for _, proc := range attrSnap.VRAMProcesses {
			if proc.PID != samplePID {
				continue
			}
			if !proc.IsCompanion || proc.ModuleID != "voice" || proc.ModuleLabel != "语音引擎" {
				t.Fatalf("expected live GPU PID %d to be attributed to voice, got %+v", samplePID, proc)
			}
			if attrSnap.Modules[1].VRAMMB <= 0 {
				t.Fatalf("expected attributed module VRAMMB > 0 for PID %d, got %+v", samplePID, attrSnap.Modules[1])
			}
			if attrSnap.AppTotalVRAMMB < attrSnap.Modules[1].VRAMMB {
				t.Fatalf("expected appTotalVramMb (%v) >= voice VRAMMB (%v)", attrSnap.AppTotalVRAMMB, attrSnap.Modules[1].VRAMMB)
			}
		}
	}
}

func TestDetectorCachedPrimaryGPUInfoMatchesDiscreteLUID(t *testing.T) {
	const (
		igpuLUID = "luid_0x00000000_0x00001111_"
		dgpuLUID = "luid_0x00000000_0x0000fbc0_"
	)
	det := NewDetector(
		t.TempDir(),
		t.TempDir(),
		nil,
		WithNativeHardwareProbe(func() (hwSnapshot, bool) {
			return hwSnapshot{
				cpuName: "Test CPU",
				ramGB:   32,
				gpus: []protocol.GPUInfo{
					{Name: "Intel UHD Graphics", Vendor: "intel", VRAMGB: 4.0, IsDiscrete: false},
					{Name: "AMD Radeon RX 9070 XT", Vendor: "amd", VRAMGB: 15.8, IsDiscrete: true},
				},
				gpuLUIDs: []string{igpuLUID, dgpuLUID},
				at:       time.Now(),
			}, true
		}),
	)

	primary, luid := det.cachedPrimaryGPUInfo()
	if primary == nil || primary.Name != "AMD Radeon RX 9070 XT" || luid != dgpuLUID {
		t.Fatalf("expected discrete GPU with LUID %q, got primary=%+v luid=%q", dgpuLUID, primary, luid)
	}
	// Mutating returned pointer must not affect subsequent cached calls.
	primary.Name = "mutated"
	again := det.CachedPrimaryGPU()
	if again == nil || again.Name != "AMD Radeon RX 9070 XT" {
		t.Fatalf("expected cached primary GPU to remain isolated, got %+v", again)
	}

	// Verify cloneHWSnapshot deep-copies gpuLUIDs.
	orig := hwSnapshot{
		gpus:     []protocol.GPUInfo{{Name: "GPU A"}},
		gpuLUIDs: []string{dgpuLUID},
	}
	cloned := cloneHWSnapshot(&orig)
	cloned.gpuLUIDs[0] = "tampered"
	if orig.gpuLUIDs[0] != dgpuLUID {
		t.Fatalf("expected cloneHWSnapshot to deep-copy gpuLUIDs, orig mutated to %q", orig.gpuLUIDs[0])
	}
}

func TestMetricsCollectorThrottleCacheAndDeepCopyIsolation(t *testing.T) {
	det := NewDetector(
		t.TempDir(),
		t.TempDir(),
		nil,
		WithNativeHardwareProbe(func() (hwSnapshot, bool) {
			return hwSnapshot{
				cpuName:  "Test CPU",
				ramGB:    32,
				gpus:     []protocol.GPUInfo{{Name: "Test GPU", Vendor: "amd", VRAMGB: 16, IsDiscrete: true}},
				gpuLUIDs: []string{"luid_0x00000000_0x0000fbc0_"},
				at:       time.Now(),
			}, true
		}),
	)

	var clockMu sync.Mutex
	curTime := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	setNow := func(next time.Time) {
		clockMu.Lock()
		curTime = next
		clockMu.Unlock()
	}

	var probeCalls atomic.Int32
	collector := NewMetricsCollector(
		det,
		func(context.Context) string { return t.TempDir() },
		[]ModuleProbe{
			{
				ID:          "voice",
				Label:       "语音引擎",
				IncludeTree: false,
				Snapshot: func() (int, string) {
					probeCalls.Add(1)
					return 0, "standby"
				},
			},
		},
		WithClock(getNow),
	)
	defer collector.Close()

	// 1. Cold collect at T0 samples once.
	snap1 := collector.Collect(context.Background())
	if probeCalls.Load() != 1 {
		t.Fatalf("expected 1 probe call on cold collect, got %d", probeCalls.Load())
	}
	if snap1.TimestampMS != curTime.UnixMilli() {
		t.Fatalf("expected timestamp %d, got %d", curTime.UnixMilli(), snap1.TimestampMS)
	}

	// Mutate returned snapshot slices & pointer to verify caller cannot corrupt internal cache.
	origModLabel := snap1.Modules[0].Label
	snap1.Modules[0].Label = "CORRUPTED"
	snap1.Modules[0].MemoryMB = 999999
	var origDisk float64
	if snap1.DiskFreeGB != nil {
		origDisk = *snap1.DiskFreeGB
		*snap1.DiskFreeGB = -1
	}
	var origProcName string
	if len(snap1.VRAMProcesses) > 0 {
		origProcName = snap1.VRAMProcesses[0].Name
		snap1.VRAMProcesses[0].Name = "CORRUPTED"
	}

	// 2. Within 1.2s TTL (T0 + 500ms): cache hit, zero resampling, uncorrupted deep copy.
	setNow(curTime.Add(500 * time.Millisecond))
	snap2 := collector.Collect(context.Background())
	if probeCalls.Load() != 1 {
		t.Fatalf("expected cache hit within 1.2s TTL (probeCalls=1), got %d", probeCalls.Load())
	}
	if snap2.TimestampMS != snap1.TimestampMS {
		t.Fatalf("expected cached timestamp %d, got %d", snap1.TimestampMS, snap2.TimestampMS)
	}
	if snap2.Modules[0].Label != origModLabel {
		t.Fatalf("expected cached Modules deep copy isolation, got %q want %q", snap2.Modules[0].Label, origModLabel)
	}
	if snap1.DiskFreeGB != nil && (snap2.DiskFreeGB == nil || *snap2.DiskFreeGB != origDisk) {
		t.Fatalf("expected cached DiskFreeGB deep copy isolation, got %v want %v", snap2.DiskFreeGB, origDisk)
	}
	if origProcName != "" && (len(snap2.VRAMProcesses) == 0 || snap2.VRAMProcesses[0].Name != origProcName) {
		t.Fatalf("expected cached VRAMProcesses deep copy isolation, got %+v", snap2.VRAMProcesses)
	}

	// Verify cloneMetricsSnapshot isolates VRAMProcesses even on platforms without live GPU entries.
	diskVal := 42.5
	sample := protocol.SystemMetricsSnapshot{
		DiskFreeGB:    &diskVal,
		Modules:       []protocol.ModuleMetricView{{ID: "core", MemoryMB: 50}},
		VRAMProcesses: []protocol.GPUProcessMetricView{{PID: 100, Name: "python.exe", VRAMMB: 5200}},
	}
	cloned := cloneMetricsSnapshot(sample)
	*cloned.DiskFreeGB = 0
	cloned.Modules[0].MemoryMB = 0
	cloned.VRAMProcesses[0].VRAMMB = 0
	if *sample.DiskFreeGB != 42.5 || sample.Modules[0].MemoryMB != 50 || sample.VRAMProcesses[0].VRAMMB != 5200 {
		t.Fatalf("cloneMetricsSnapshot leaked mutations back to source: %+v", sample)
	}

	// 3. Exactly at TTL boundary (T0 + 1200ms): concurrent callers coalesce into exactly 1 refresh.
	tRefresh := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC).Add(metricsCacheTTL)
	setNow(tRefresh)
	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	results := make([]protocol.SystemMetricsSnapshot, workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			results[idx] = collector.Collect(context.Background())
		}(i)
	}
	wg.Wait()
	if probeCalls.Load() != 2 {
		t.Fatalf("expected concurrent callers at TTL expiry to coalesce into 1 refresh (total=2), got %d", probeCalls.Load())
	}
	for i, res := range results {
		if res.TimestampMS != tRefresh.UnixMilli() {
			t.Fatalf("worker %d expected refreshed timestamp %d, got %d", i, tRefresh.UnixMilli(), res.TimestampMS)
		}
	}

	// 4. Backward clock jump invalidates cache cleanly instead of sticking forever.
	setNow(tRefresh.Add(-100 * time.Millisecond))
	_ = collector.Collect(context.Background())
	if probeCalls.Load() != 3 {
		t.Fatalf("expected backward clock jump to bypass stale cache (total=3), got %d", probeCalls.Load())
	}
}

func TestMetricsHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_METRICS_HELPER_PROCESS") != "1" {
		return
	}
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func startMetricsSleeper(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestMetricsHelperProcess$")
	cmd.Env = append(os.Environ(), "GO_WANT_METRICS_HELPER_PROCESS=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start metrics helper: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})
	return cmd.Process.Pid
}

func TestMetricsCollectorMultiProcessAggregation(t *testing.T) {
	// 1. Verify state precedence: stopping > starting > running > error > standby.
	if got := mergeModuleMetricStates("standby", "error"); got != "error" {
		t.Fatalf("standby+error = %q, want error", got)
	}
	if got := mergeModuleMetricStates("error", "running"); got != "running" {
		t.Fatalf("error+running = %q, want running", got)
	}
	if got := mergeModuleMetricStates("running", "starting"); got != "starting" {
		t.Fatalf("running+starting = %q, want starting", got)
	}
	if got := mergeModuleMetricStates("starting", "stopping"); got != "stopping" {
		t.Fatalf("starting+stopping = %q, want stopping", got)
	}
	if got := mergeModuleMetricStates("stopping", "running"); got != "stopping" {
		t.Fatalf("stopping+running = %q, want stopping", got)
	}

	// 2. Spawn 2 real non-self child processes to exercise actual multi-PID aggregation & deduplication.
	pid1 := startMetricsSleeper(t)
	pid2 := startMetricsSleeper(t)

	det := NewDetector(t.TempDir(), t.TempDir(), nil)
	singleCollector := NewMetricsCollector(det, nil, []ModuleProbe{
		{
			ID:          "voice",
			Label:       "语音引擎",
			IncludeTree: false,
			SnapshotMulti: func() []ProcessSnapshotEntry {
				return []ProcessSnapshotEntry{{PID: pid1, State: "ready"}}
			},
		},
	})
	defer singleCollector.Close()
	singleSnap := singleCollector.Collect(context.Background())

	multiCollector := NewMetricsCollector(det, nil, []ModuleProbe{
		{
			ID:          "voice",
			Label:       "语音引擎",
			IncludeTree: false,
			SnapshotMulti: func() []ProcessSnapshotEntry {
				return []ProcessSnapshotEntry{
					{PID: pid1, State: "stopping"},
					{PID: pid2, State: "ready"},
					{PID: pid1, State: "ready"}, // duplicate PID must NOT be double-counted
				}
			},
		},
		{
			ID:          "voice_standby",
			Label:       "待机验证",
			IncludeTree: false,
			SnapshotMulti: func() []ProcessSnapshotEntry {
				return []ProcessSnapshotEntry{
					{PID: 0, State: "stopped"},
					{PID: 0, State: "stopped"},
				}
			},
		},
	})
	defer multiCollector.Close()

	multiSnap := multiCollector.Collect(context.Background())
	if len(multiSnap.Modules) != 3 {
		t.Fatalf("expected 3 modules, got %d: %+v", len(multiSnap.Modules), multiSnap.Modules)
	}
	if multiSnap.Modules[1].ID != "voice" || multiSnap.Modules[1].State != "stopping" {
		t.Fatalf("expected voice SnapshotMulti stopping+ready -> stopping, got %+v", multiSnap.Modules[1])
	}
	if multiSnap.Modules[2].ID != "voice_standby" || multiSnap.Modules[2].State != "standby" {
		t.Fatalf("expected stopped+stopped -> standby, got %+v", multiSnap.Modules[2])
	}
	if runtime.GOOS == "windows" {
		if singleSnap.Modules[1].MemoryMB <= 0 {
			t.Fatalf("expected positive real working set memory for pid1=%d, got %+v", pid1, singleSnap.Modules[1])
		}
		if multiSnap.Modules[1].MemoryMB <= singleSnap.Modules[1].MemoryMB {
			t.Fatalf("expected aggregated [pid1,pid2] memory (%v MB) > single [pid1] memory (%v MB)",
				multiSnap.Modules[1].MemoryMB, singleSnap.Modules[1].MemoryMB)
		}
		// Compare against exact non-duplicated [pid1, pid2] sum to verify duplicate pid1 was NOT double-counted.
		dedupCollector := NewMetricsCollector(det, nil, []ModuleProbe{
			{
				ID:          "voice",
				Label:       "语音引擎",
				IncludeTree: false,
				SnapshotMulti: func() []ProcessSnapshotEntry {
					return []ProcessSnapshotEntry{
						{PID: pid1, State: "ready"},
						{PID: pid2, State: "ready"},
					}
				},
			},
		})
		defer dedupCollector.Close()
		dedupSnap := dedupCollector.Collect(context.Background())
		diff := multiSnap.Modules[1].MemoryMB - dedupSnap.Modules[1].MemoryMB
		if diff < -5 || diff > 5 {
			t.Fatalf("duplicate PID inflated aggregated memory: withDup=%v MB vs noDup=%v MB (single=%v MB)",
				multiSnap.Modules[1].MemoryMB, dedupSnap.Modules[1].MemoryMB, singleSnap.Modules[1].MemoryMB)
		}
	}
}
