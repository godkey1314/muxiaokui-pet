package envcheck

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
)

const metricsCacheTTL = 1200 * time.Millisecond

// ProcessSnapshotEntry represents one live managed subprocess belonging to a ModuleProbe.
type ProcessSnapshotEntry struct {
	PID   int
	State string
}

// ModuleProbe describes one managed companion sub-module whose live process memory and
// running state should be surfaced in Studio's runtime monitor.
type ModuleProbe struct {
	ID            string
	Label         string
	IncludeTree   bool
	Snapshot      func() (pid int, state string)
	SnapshotMulti func() []ProcessSnapshotEntry
}

// MetricsCollector samples live host CPU, physical RAM, dedicated GPU VRAM, and companion
// module memory usage using native OS APIs without spawning external shell commands.
type MetricsCollector struct {
	detector    *Detector
	modelsDirFn func(context.Context) string
	probes      []ModuleProbe
	nowFn       func() time.Time

	collectMu sync.Mutex

	mu            sync.Mutex
	hasPrevCPU    bool
	prevIdle      uint64
	prevKernel    uint64
	prevUser      uint64
	lastCPUPct    float64
	platformState *platformMetricsState
	hasCached     bool
	cachedAt      time.Time
	cachedSnap    protocol.SystemMetricsSnapshot
}

// MetricsOption customizes MetricsCollector construction via explicit dependency injection.
type MetricsOption func(*MetricsCollector)

// WithClock overrides the clock used for snapshot timestamps and cache TTL checks.
func WithClock(fn func() time.Time) MetricsOption {
	return func(c *MetricsCollector) {
		if fn != nil {
			c.nowFn = fn
		}
	}
}

func NewMetricsCollector(detector *Detector, modelsDirFn func(context.Context) string, probes []ModuleProbe, opts ...MetricsOption) *MetricsCollector {
	copied := append([]ModuleProbe(nil), probes...)
	c := &MetricsCollector{
		detector:      detector,
		modelsDirFn:   modelsDirFn,
		probes:        copied,
		nowFn:         time.Now,
		platformState: newPlatformMetricsState(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	// Prime the initial CPU sample so the first client poll already has a real delta.
	if idle, kernel, user, ok := readSystemCPUTimes(); ok {
		c.hasPrevCPU = true
		c.prevIdle = idle
		c.prevKernel = kernel
		c.prevUser = user
	}
	return c
}

func (c *MetricsCollector) now() time.Time {
	if c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

func (c *MetricsCollector) loadCachedSnapshot(now time.Time) (protocol.SystemMetricsSnapshot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hasCached {
		return protocol.SystemMetricsSnapshot{}, false
	}
	elapsed := now.Sub(c.cachedAt)
	if elapsed < 0 || elapsed >= metricsCacheTTL {
		return protocol.SystemMetricsSnapshot{}, false
	}
	return cloneMetricsSnapshot(c.cachedSnap), true
}

// Close releases any native performance query handles owned by the collector.
func (c *MetricsCollector) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.platformState != nil {
		c.platformState.close()
		c.platformState = nil
	}
}

func (c *MetricsCollector) Collect(ctx context.Context) protocol.SystemMetricsSnapshot {
	if cached, ok := c.loadCachedSnapshot(c.now()); ok {
		return cached
	}

	// Coalesce concurrent polls so overlapping callers do not corrupt the GetSystemTimes CPU delta window.
	c.collectMu.Lock()
	defer c.collectMu.Unlock()

	if cached, ok := c.loadCachedSnapshot(c.now()); ok {
		return cached
	}

	// Resolve primary GPU and its DXGI LUID before acquiring c.mu.
	var primaryGPU *protocol.GPUInfo
	var primaryLUID string
	if c.detector != nil {
		primaryGPU, primaryLUID = c.detector.cachedPrimaryGPUInfo()
	}

	snap := protocol.SystemMetricsSnapshot{
		TimestampMS: c.now().UnixMilli(),
		Modules:     make([]protocol.ModuleMetricView, 0, len(c.probes)+1),
	}

	// 1. Live host RAM (native GlobalMemoryStatusEx on Windows).
	if usedGB, totalGB, pct, ok := readLiveRAMStats(); ok {
		snap.RAMUsedGB = roundTwoDecimals(usedGB)
		snap.RAMTotalGB = roundOneDecimal(totalGB)
		snap.RAMPercent = roundOneDecimal(clampPercent(pct))
	}

	// 2. Live host CPU utilization via monotonic tick delta.
	c.mu.Lock()
	if idle, kernel, user, ok := readSystemCPUTimes(); ok {
		if c.hasPrevCPU && kernel >= c.prevKernel && user >= c.prevUser && idle >= c.prevIdle {
			dIdle := idle - c.prevIdle
			dTotal := (kernel - c.prevKernel) + (user - c.prevUser)
			if dTotal > 0 {
				busy := float64(0)
				if dTotal > dIdle {
					busy = float64(dTotal-dIdle) / float64(dTotal) * 100
				}
				c.lastCPUPct = roundOneDecimal(clampPercent(busy))
			}
		}
		c.hasPrevCPU = true
		c.prevIdle = idle
		c.prevKernel = kernel
		c.prevUser = user
		snap.CPUPercent = c.lastCPUPct
	}

	// 3. Dedicated GPU VRAM live usage & per-process Local Usage (native PDH on Windows,
	// scoped to primary GPU LUID when known, graceful fallback when unavailable).
	var vramUsedBytes uint64
	var vramOK bool
	var processLocalBytes map[int]uint64
	if c.platformState != nil {
		vramUsedBytes, vramOK, processLocalBytes = c.platformState.readGPUVRAMStats(primaryLUID)
	}
	c.mu.Unlock()

	if primaryGPU != nil {
		snap.GPUName = primaryGPU.Name
		snap.VRAMTotalGB = roundOneDecimal(primaryGPU.VRAMGB)
	}
	if vramOK && snap.VRAMTotalGB > 0 {
		usedGB := float64(vramUsedBytes) / (1024 * 1024 * 1024)
		if usedGB < 0 {
			usedGB = 0
		}
		if usedGB > snap.VRAMTotalGB {
			usedGB = snap.VRAMTotalGB
		}
		snap.VRAMUsedGB = roundTwoDecimals(usedGB)
		snap.VRAMPercent = roundOneDecimal(clampPercent((usedGB / snap.VRAMTotalGB) * 100))
		snap.VRAMAvailable = true
	}

	// 4. Models disk free space (cheap GetDiskFreeSpaceExW call).
	if c.modelsDirFn != nil {
		if dir := strings.TrimSpace(c.modelsDirFn(ctx)); dir != "" {
			snap.DiskFreeGB = DiskFreeGB(dir)
		}
	}

	// 5. Companion service & managed child module WorkingSet / VRAM breakdown (zero double counting).
	procSnap := captureProcessTreeSnapshot()
	selfPID := os.Getpid()
	pidModule := make(map[int]moduleAttribution, 16)
	if selfPID > 0 {
		pidModule[selfPID] = moduleAttribution{id: "core", label: "桌宠主服务"}
	}

	selfMB := roundOneDecimal(procSnap.singleProcessMemoryMB(selfPID))
	selfVRAMMB := roundOneDecimal(bytesToMB(processLocalBytes[selfPID]))
	snap.Modules = append(snap.Modules, protocol.ModuleMetricView{
		ID:       "core",
		Label:    "桌宠主服务",
		State:    "running",
		MemoryMB: selfMB,
		VRAMMB:   selfVRAMMB,
	})
	totalAppMB := selfMB

	for _, probe := range c.probes {
		var entries []ProcessSnapshotEntry
		if probe.SnapshotMulti != nil {
			entries = probe.SnapshotMulti()
		} else if probe.Snapshot != nil {
			pid, rawState := probe.Snapshot()
			entries = []ProcessSnapshotEntry{{PID: pid, State: rawState}}
		} else {
			continue
		}

		state := "standby"
		var memMB float64
		var vramBytes uint64
		for _, entry := range entries {
			entryState := normalizeModuleState(entry.State, entry.PID)
			state = mergeModuleMetricStates(state, entryState)
			if entry.PID > 0 && entry.PID != selfPID {
				var pids []int
				if probe.IncludeTree {
					pids = procSnap.treePIDs(entry.PID)
				} else {
					pids = []int{entry.PID}
				}
				for _, p := range pids {
					if p <= 0 {
						continue
					}
					if _, claimed := pidModule[p]; claimed {
						continue
					}
					pidModule[p] = moduleAttribution{id: probe.ID, label: probe.Label}
					memMB += procSnap.singleProcessMemoryMB(p)
					vramBytes += processLocalBytes[p]
				}
			}
		}
		memMB = roundOneDecimal(memMB)
		vramMB := roundOneDecimal(bytesToMB(vramBytes))
		snap.Modules = append(snap.Modules, protocol.ModuleMetricView{
			ID:       probe.ID,
			Label:    probe.Label,
			State:    state,
			MemoryMB: memMB,
			VRAMMB:   vramMB,
		})
		totalAppMB += memMB
	}
	snap.AppTotalMB = roundOneDecimal(totalAppMB)

	snap.AppTotalVRAMMB, snap.VRAMProcesses = buildVRAMProcessBreakdown(
		processLocalBytes,
		pidModule,
		procSnap.processName,
		procSnap.detectCompanionWindowLabel,
	)

	c.mu.Lock()
	c.cachedSnap = cloneMetricsSnapshot(snap)
	c.cachedAt = c.now()
	c.hasCached = true
	c.mu.Unlock()

	return snap
}

func cloneMetricsSnapshot(in protocol.SystemMetricsSnapshot) protocol.SystemMetricsSnapshot {
	out := in
	if in.DiskFreeGB != nil {
		v := *in.DiskFreeGB
		out.DiskFreeGB = &v
	}
	if in.Modules != nil {
		out.Modules = append([]protocol.ModuleMetricView(nil), in.Modules...)
	}
	if in.VRAMProcesses != nil {
		out.VRAMProcesses = append([]protocol.GPUProcessMetricView(nil), in.VRAMProcesses...)
	}
	return out
}
