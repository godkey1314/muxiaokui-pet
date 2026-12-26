//go:build windows

package envcheck

import (
	"encoding/binary"
	"os"
	"strings"
	"testing"
	"unsafe"
)

func TestCollectProcessTreePIDsRespectsLimitWithoutDroppingQueued(t *testing.T) {
	children := make(map[int][]int)
	// Root PID 100 spawns 100 direct children (200..299); limit 64 must return root + first 63 children.
	for i := 0; i < 100; i++ {
		children[100] = append(children[100], 200+i)
	}
	pids := collectProcessTreePIDs(children, 100, 64)
	if len(pids) != 64 {
		t.Fatalf("expected exactly 64 PIDs collected, got %d", len(pids))
	}
	if pids[0] != 100 || pids[63] != 262 {
		t.Fatalf("unexpected PID boundary: first=%d last=%d", pids[0], pids[63])
	}

	// Cycle defense must terminate cleanly without duplicates.
	cyclic := map[int][]int{
		1: {2, 3},
		2: {1, 4},
		4: {2},
	}
	cPids := collectProcessTreePIDs(cyclic, 1, 64)
	if len(cPids) != 4 {
		t.Fatalf("expected 4 unique PIDs in cyclic graph, got %v", cPids)
	}
}

func TestIsPDHCounterValueValid(t *testing.T) {
	if !isPDHCounterValueValid(0) {
		t.Fatalf("expected PDH_CSTATUS_VALID_DATA (0) to be valid")
	}
	if !isPDHCounterValueValid(1) {
		t.Fatalf("expected PDH_CSTATUS_NEW_DATA (1) to be valid")
	}
	if isPDHCounterValueValid(0x800007D5) {
		t.Fatalf("expected PDH_CSTATUS_NO_DATA to be rejected")
	}
}

func TestParseGPUProcessInstancePID(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantPID int
		wantOK  bool
	}{
		{
			name:    "standard pdh instance",
			input:   "pid_35720_luid_0x00000000_0x0000fbc0_phys_0",
			wantPID: 35720,
			wantOK:  true,
		},
		{
			name:    "pid only",
			input:   "pid_42",
			wantPID: 42,
			wantOK:  true,
		},
		{
			name:    "pid trailing underscore",
			input:   "pid_9_",
			wantPID: 9,
			wantOK:  true,
		},
		{
			name:    "large positive pid",
			input:   "pid_2147483647_luid_0x0",
			wantPID: 2147483647,
			wantOK:  true,
		},
		{
			name:   "zero pid rejected",
			input:  "pid_0_luid_0x0",
			wantOK: false,
		},
		{
			name:   "zero pid standalone rejected",
			input:  "pid_0",
			wantOK: false,
		},
		{
			name:   "negative pid rejected",
			input:  "pid_-12_luid_0x0",
			wantOK: false,
		},
		{
			name:   "plus sign rejected",
			input:  "pid_+12_luid_0x0",
			wantOK: false,
		},
		{
			name:   "empty string rejected",
			input:  "",
			wantOK: false,
		},
		{
			name:   "prefix only rejected",
			input:  "pid_",
			wantOK: false,
		},
		{
			name:   "double underscore missing digits",
			input:  "pid__luid_0x0",
			wantOK: false,
		},
		{
			name:   "non-digit pid rejected",
			input:  "pid_abc_luid_0x0",
			wantOK: false,
		},
		{
			name:   "mixed alphanumeric pid rejected",
			input:  "pid_12x_luid_0x0",
			wantOK: false,
		},
		{
			name:   "space in pid rejected",
			input:  "pid_ 12_luid_0x0",
			wantOK: false,
		},
		{
			name:   "total instance rejected",
			input:  "_Total",
			wantOK: false,
		},
		{
			name:   "wrong prefix case rejected",
			input:  "PID_123_luid_0x0",
			wantOK: false,
		},
		{
			name:   "overflow pid rejected",
			input:  "pid_99999999999999999999999999_luid_0x0",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotPID, gotOK := parseGPUProcessInstancePID(tc.input)
			if gotOK != tc.wantOK || gotPID != tc.wantPID {
				t.Fatalf("parseGPUProcessInstancePID(%q) = (%d, %v), want (%d, %v)", tc.input, gotPID, gotOK, tc.wantPID, tc.wantOK)
			}
		})
	}
}

func TestProcessTreeDetectCompanionWindowLabel(t *testing.T) {
	var nilSnap *processTreeSnapshot
	if label, ok := nilSnap.detectCompanionWindowLabel(100); ok || label != "" {
		t.Fatalf("expected nil snapshot to return (\"\", false), got (%q, %v)", label, ok)
	}

	snap := &processTreeSnapshot{
		parent: map[int]int{
			// WebView2 GPU -> WebView2 main -> muxiaokui-desktop.exe
			1003: 1002,
			1002: 1001,
			// WebView2 GPU -> muxiaokui-studio.exe
			2002: 2001,
			// WebView2 GPU -> WebView2 main -> 沐小葵桌宠.exe (official Chinese release bundle)
			7003: 7002,
			7002: 7001,
			// WebView2 GPU -> WebView2 main -> 沐小葵桌宠后台.exe (official Chinese release bundle)
			8003: 8002,
			8002: 8001,
			// External browser chain
			3002: 3001,
			// Cycle: 4001 -> 4002 -> 4001
			4001: 4002,
			4002: 4001,
			// Self cycle
			4003: 4003,
		},
		names: map[int]string{
			1001: "MuXiaoKui-Desktop.EXE",
			1002: "msedgewebview2.exe",
			1003: "msedgewebview2.exe",
			2001: "muxiaokui-studio.exe",
			2002: "msedgewebview2.exe",
			7001: "  沐小葵桌宠.EXE  ",
			7002: "msedgewebview2.exe",
			7003: "msedgewebview2.exe",
			8001: " 沐小葵桌宠后台.EXE ",
			8002: "msedgewebview2.exe",
			8003: "msedgewebview2.exe",
			7010: "沐小葵桌宠.exe",
			8010: "沐小葵桌宠后台.exe",
			3001: "explorer.exe",
			3002: "chrome.exe",
			4001: "loop_a.exe",
			4002: "loop_b.exe",
			4003: "self_loop.exe",
		},
	}

	// Build a chain of 16 nodes (5000 -> 5001 -> ... -> 5015) where node 5015 is desktop (16th checked, within limit 16),
	// and a 17-node chain (6000 -> 6001 -> ... -> 6016) where node 6016 is desktop (exceeds limit 16).
	for i := 0; i < maxCompanionAncestorDepth-1; i++ {
		snap.parent[5000+i] = 5000 + i + 1
		snap.names[5000+i] = "worker.exe"
	}
	snap.names[5000+maxCompanionAncestorDepth-1] = "muxiaokui-desktop.exe"

	for i := 0; i < maxCompanionAncestorDepth; i++ {
		snap.parent[6000+i] = 6000 + i + 1
		snap.names[6000+i] = "worker.exe"
	}
	snap.names[6000+maxCompanionAncestorDepth] = "muxiaokui-desktop.exe"

	cases := []struct {
		name      string
		pid       int
		wantLabel string
		wantOK    bool
	}{
		{name: "invalid pid", pid: 0, wantOK: false},
		{name: "direct desktop match case-insensitive", pid: 1001, wantLabel: "桌宠窗口", wantOK: true},
		{name: "webview2 descendant of desktop", pid: 1003, wantLabel: "桌宠窗口", wantOK: true},
		{name: "direct studio match", pid: 2001, wantLabel: "管理端窗口", wantOK: true},
		{name: "webview2 descendant of studio", pid: 2002, wantLabel: "管理端窗口", wantOK: true},
		{name: "direct Chinese release desktop match", pid: 7010, wantLabel: "桌宠窗口", wantOK: true},
		{name: "direct Chinese release desktop match trimmed case-insensitive", pid: 7001, wantLabel: "桌宠窗口", wantOK: true},
		{name: "webview2 multi-hop descendant of Chinese release desktop", pid: 7003, wantLabel: "桌宠窗口", wantOK: true},
		{name: "direct Chinese release studio match", pid: 8010, wantLabel: "管理端窗口", wantOK: true},
		{name: "direct Chinese release studio match trimmed case-insensitive", pid: 8001, wantLabel: "管理端窗口", wantOK: true},
		{name: "webview2 multi-hop descendant of Chinese release studio", pid: 8003, wantLabel: "管理端窗口", wantOK: true},
		{name: "external chrome process", pid: 3002, wantOK: false},
		{name: "two-node cycle terminates", pid: 4001, wantOK: false},
		{name: "self cycle terminates", pid: 4003, wantOK: false},
		{name: "exact depth limit 16 matches", pid: 5000, wantLabel: "桌宠窗口", wantOK: true},
		{name: "beyond depth limit 16 stops", pid: 6000, wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotLabel, gotOK := snap.detectCompanionWindowLabel(tc.pid)
			if gotOK != tc.wantOK || gotLabel != tc.wantLabel {
				t.Fatalf("detectCompanionWindowLabel(%d) = (%q, %v), want (%q, %v)", tc.pid, gotLabel, gotOK, tc.wantLabel, tc.wantOK)
			}
		})
	}
}

func TestCaptureProcessTreeSnapshotCapturesCurrentProcess(t *testing.T) {
	snap := captureProcessTreeSnapshot()
	selfPID := os.Getpid()
	name := snap.processName(selfPID)
	if name == "" || strings.ContainsAny(name, `\/`) {
		t.Fatalf("expected valid executable name for current PID %d, got %q", selfPID, name)
	}
	pids := snap.treePIDs(selfPID)
	if len(pids) == 0 || pids[0] != selfPID {
		t.Fatalf("expected treePIDs(%d) to start with self PID, got %v", selfPID, pids)
	}
}

func TestUTF16StringInBufferBounds(t *testing.T) {
	// Encode "pid_7\x00" starting at byte offset 4 inside a 20-byte buffer.
	buf := make([]byte, 20)
	chars := []uint16{'p', 'i', 'd', '_', '7', 0}
	for i, ch := range chars {
		binary.LittleEndian.PutUint16(buf[4+i*2:], ch)
	}
	base := uintptr(unsafe.Pointer(&buf[0]))

	if got, ok := utf16StringInBuffer(base+4, buf); !ok || got != "pid_7" {
		t.Fatalf("expected (\"pid_7\", true), got (%q, %v)", got, ok)
	}
	// Null pointer, out-of-range pointer, and odd offset must be rejected safely.
	if _, ok := utf16StringInBuffer(0, buf); ok {
		t.Fatalf("expected null pointer to be rejected")
	}
	if _, ok := utf16StringInBuffer(base-2, buf); ok {
		t.Fatalf("expected underflow pointer to be rejected")
	}
	if _, ok := utf16StringInBuffer(base+uintptr(len(buf)), buf); ok {
		t.Fatalf("expected end pointer to be rejected")
	}
	if _, ok := utf16StringInBuffer(base+5, buf); ok {
		t.Fatalf("expected unaligned odd offset to be rejected")
	}

	// Buffer without null terminator must stop at buffer end without over-reading.
	unterminated := make([]byte, 4)
	binary.LittleEndian.PutUint16(unterminated[0:], 'O')
	binary.LittleEndian.PutUint16(unterminated[2:], 'K')
	if got, ok := utf16StringInBuffer(uintptr(unsafe.Pointer(&unterminated[0])), unterminated); !ok || got != "OK" {
		t.Fatalf("expected unterminated buffer to stop safely with \"OK\", got (%q, %v)", got, ok)
	}
}

func TestFormatDXGILUIDPrefix(t *testing.T) {
	if got := formatDXGILUIDPrefix(dxgiLUID{}); got != "" {
		t.Fatalf("expected empty prefix for zero LUID, got %q", got)
	}
	if got := formatDXGILUIDPrefix(dxgiLUID{HighPart: 0, LowPart: 0xfbc0}); got != "luid_0x00000000_0x0000fbc0_" {
		t.Fatalf("unexpected standard LUID prefix: %q", got)
	}
	if got := formatDXGILUIDPrefix(dxgiLUID{HighPart: -1, LowPart: 0x12ab}); got != "luid_0xffffffff_0x000012ab_" {
		t.Fatalf("unexpected negative HighPart LUID prefix: %q", got)
	}
}

func TestExtractGPULUIDPrefix(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		want   string
		wantOK bool
	}{
		{
			name:   "adapter pdh instance",
			input:  "luid_0x00000000_0x0000fbc0_phys_0",
			want:   "luid_0x00000000_0x0000fbc0_",
			wantOK: true,
		},
		{
			name:   "process pdh instance",
			input:  "pid_10852_luid_0x00000000_0x0000fbc0_phys_0",
			want:   "luid_0x00000000_0x0000fbc0_",
			wantOK: true,
		},
		{
			name:   "uppercase hex normalized to lowercase",
			input:  "pid_42_LUID_0x0000000A_0xABCD1234_phys_0",
			want:   "luid_0x0000000a_0xabcd1234_",
			wantOK: true,
		},
		{
			name:   "ends right after low part without trailing underscore",
			input:  "pid_42_luid_0x00000000_0x0000fbc0",
			want:   "luid_0x00000000_0x0000fbc0_",
			wantOK: true,
		},
		{
			name:   "zero luid rejected",
			input:  "luid_0x00000000_0x00000000_phys_0",
			wantOK: false,
		},
		{
			name:   "non-boundary prefix rejected",
			input:  "fooluid_0x00000000_0x0000fbc0_phys_0",
			wantOK: false,
		},
		{
			name:   "invalid hex digit rejected",
			input:  "luid_0x00000000_0x0000fbcg_phys_0",
			wantOK: false,
		},
		{
			name:   "overflow segment rejected",
			input:  "luid_0x000000000_0x0000fbc0_phys_0",
			wantOK: false,
		},
		{
			name:   "missing second segment rejected",
			input:  "luid_0x00000000_phys_0",
			wantOK: false,
		},
		{
			name:   "total instance rejected",
			input:  "_Total",
			wantOK: false,
		},
		{
			name:   "empty string rejected",
			input:  "",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := extractGPULUIDPrefix(tc.input)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("extractGPULUIDPrefix(%q) = (%q, %v), want (%q, %v)", tc.input, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestMultiGPULUIDAdapterAndProcessFiltering(t *testing.T) {
	const (
		mb       uint64 = 1024 * 1024
		igpuLUID        = "luid_0x00000000_0x00001111_"
		dgpuLUID        = "luid_0x00000000_0x0000fbc0_"
	)

	// Scenario 1: Integrated GPU has MORE VRAM usage (1800 MB) than primary discrete GPU (600 MB).
	// Passing discrete targetLUID must lock onto discrete GPU rather than picking the larger iGPU.
	adapterSamples := []pdhCounterSample{
		{name: igpuLUID + "phys_0", value: 1800 * mb},
		{name: dgpuLUID + "phys_0", value: 600 * mb},
	}
	gotBytes, selectedLUID, ok := selectAdapterDedicatedVRAM(adapterSamples, dgpuLUID)
	if !ok || gotBytes != 600*mb || selectedLUID != dgpuLUID {
		t.Fatalf("expected target dGPU match (600MB, %q, true), got (%d, %q, %v)", dgpuLUID, gotBytes, selectedLUID, ok)
	}

	// Process samples across both GPUs:
	// - PID 1001 runs ONLY on iGPU -> MUST be excluded from dGPU breakdown.
	// - PID 2001 runs on BOTH iGPU (300 MB) and dGPU (500 MB + 200 MB) -> ONLY dGPU 700 MB counted.
	// - PID 3001 runs ONLY on dGPU (5200 MB) -> included.
	procSamples := []pdhCounterSample{
		{name: "pid_1001_" + igpuLUID + "phys_0", value: 900 * mb},
		{name: "pid_2001_" + igpuLUID + "phys_0", value: 300 * mb},
		{name: "pid_2001_" + dgpuLUID + "phys_0", value: 500 * mb},
		{name: "pid_2001_" + dgpuLUID + "phys_1", value: 200 * mb},
		{name: "pid_3001_" + dgpuLUID + "phys_0", value: 5200 * mb},
		{name: "pid_4001_invalid_no_luid", value: 100 * mb},
	}
	procMap := aggregateProcessLocalVRAM(procSamples, selectedLUID)
	if _, leaked := procMap[1001]; leaked {
		t.Fatalf("iGPU-only PID 1001 must not leak into dGPU process map: %+v", procMap)
	}
	if _, leaked := procMap[4001]; leaked {
		t.Fatalf("process sample without matching LUID must be filtered out: %+v", procMap)
	}
	if procMap[2001] != 700*mb {
		t.Fatalf("expected PID 2001 to aggregate only dGPU instances (700MB), got %d", procMap[2001])
	}
	if procMap[3001] != 5200*mb {
		t.Fatalf("expected PID 3001 dGPU VRAM 5200MB, got %d", procMap[3001])
	}

	// Scenario 2: Empty or unmatched targetLUID falls back to the largest adapter and locks its LUID.
	fbBytes, fbLUID, fbOK := selectAdapterDedicatedVRAM(adapterSamples, "luid_0x00000000_0x00009999_")
	if !fbOK || fbBytes != 1800*mb || fbLUID != igpuLUID {
		t.Fatalf("expected fallback to largest adapter (1800MB, %q, true), got (%d, %q, %v)", igpuLUID, fbBytes, fbLUID, fbOK)
	}
	fbMap := aggregateProcessLocalVRAM(procSamples, fbLUID)
	if fbMap[1001] != 900*mb || fbMap[2001] != 300*mb {
		t.Fatalf("expected fallback LUID to keep only iGPU processes, got %+v", fbMap)
	}
	if _, leaked := fbMap[3001]; leaked {
		t.Fatalf("dGPU-only PID 3001 must not leak into fallback iGPU process map: %+v", fbMap)
	}

	// Scenario 3: Empty selectedLUID (legacy counter without LUID tags) retains all valid PIDs.
	unfiltered := aggregateProcessLocalVRAM(procSamples, "")
	if unfiltered[4001] != 100*mb || unfiltered[2001] != 1000*mb {
		t.Fatalf("expected empty selectedLUID to aggregate all valid PIDs, got %+v", unfiltered)
	}
}

func TestLiveDXGILUIDMatchesPDH(t *testing.T) {
	gpus, luids, ok := enumWindowsDXGIGPUs()
	if !ok {
		t.Skip("DXGI unavailable in this environment")
	}
	if len(gpus) != len(luids) {
		t.Fatalf("expected gpus (%d) and luids (%d) lengths to match", len(gpus), len(luids))
	}
	idx := selectPrimaryGPUIndex(gpus)
	if idx < 0 {
		return
	}
	primaryLUID := luids[idx]
	if primaryLUID != "" {
		normalized, valid := extractGPULUIDPrefix(primaryLUID)
		if !valid || normalized != primaryLUID {
			t.Fatalf("DXGI primary LUID %q failed extractGPULUIDPrefix validation", primaryLUID)
		}
	}
	state := newPlatformMetricsState()
	defer state.close()
	dedicated, vramOK, procMap := state.readGPUVRAMStats(primaryLUID)
	t.Logf("Live DXGI->PDH LUID binding: gpu=%q luid=%q vramOK=%v dedicated=%dMB procCount=%d",
		gpus[idx].Name, primaryLUID, vramOK, dedicated/(1024*1024), len(procMap))
}
