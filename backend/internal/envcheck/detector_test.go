package envcheck

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muxiaokui-companion/internal/protocol"
)

type recordedCall struct {
	name string
	args []string
	env  []string
}

type stubRunner struct {
	mu       sync.Mutex
	calls    []recordedCall
	outputs  map[string][]byte
	errors   map[string]error
	fallback []byte
	err      error
}

func (s *stubRunner) RunWithEnv(_ context.Context, env []string, name string, args ...string) ([]byte, error) {
	s.mu.Lock()
	s.calls = append(s.calls, recordedCall{name: name, args: append([]string(nil), args...), env: append([]string(nil), env...)})
	s.mu.Unlock()
	if err, ok := s.errors[name]; ok {
		return nil, err
	}
	if out, ok := s.outputs[name]; ok {
		return out, s.err
	}
	return s.fallback, s.err
}

func TestParseWindowsHardwareFiltersVirtualAndSupportsNumericAndBinaryVRAM(t *testing.T) {
	var le16GB [8]byte
	binary.LittleEndian.PutUint64(le16GB[:], 16*1024*1024*1024)

	// Numeric qwMemorySize + PCI PNPDeviceID + APU Vega iGPU discrimination
	sampleNum := `{
		"cpuName": "AMD Ryzen 7 5800X3D 8-Core Processor",
		"ramBytes": 68622852096,
		"gpus": [
			{"Name": "Parsec Virtual Display Adapter", "AdapterRAM": 0, "DriverVersion": "0.45.0.0", "PNPDeviceID": "ROOT\\DISPLAY\\0000"},
			{"Name": "GameViewer Display", "AdapterRAM": 0, "DriverVersion": "15.6.5", "PNPDeviceID": "SWD\\DRIVERENUM\\GV0"},
			{"Name": "AMD Radeon(TM) Vega 8 Graphics", "AdapterRAM": 536870912, "DriverVersion": "31.0.0", "PNPDeviceID": "PCI\\VEN_1002&DEV_15D8"},
			{"Name": "AMD Radeon RX 9070 XT", "AdapterRAM": 4293918720, "DriverVersion": "32.0.32029.2010", "PNPDeviceID": "PCI\\VEN_1002&DEV_7550"}
		],
		"regGpuMemory": [
			{"DriverDesc": "AMD Radeon RX 9070 XT", "HardwareInformation.qwMemorySize": 17179869184}
		]
	}`

	var report protocol.EnvReport
	parseWindowsHardwareJSON([]byte(sampleNum), &report)

	if report.CPUName != "AMD Ryzen 7 5800X3D 8-Core Processor" {
		t.Fatalf("unexpected CPUName: %q", report.CPUName)
	}
	if report.RAMGB < 63.0 || report.RAMGB > 64.5 {
		t.Fatalf("unexpected RAMGB: %v", report.RAMGB)
	}
	if len(report.GPUs) != 2 {
		t.Fatalf("expected only 2 PCI GPUs (non-PCI virtual adapters filtered), got %d: %+v", len(report.GPUs), report.GPUs)
	}
	if report.GPUs[0].IsDiscrete {
		t.Fatalf("expected AMD Vega 8 APU iGPU to be IsDiscrete=false, got %+v", report.GPUs[0])
	}
	gpu := report.GPUs[1]
	if gpu.Vendor != "amd" || !gpu.IsDiscrete || gpu.VRAMGB != 16.0 {
		t.Fatalf("expected AMD discrete 16GB GPU, got %+v", gpu)
	}
	primary := selectPrimaryGPU(report.GPUs)
	if primary == nil || primary.Name != "AMD Radeon RX 9070 XT" {
		t.Fatalf("expected RX 9070 XT selected as primary over Vega 8, got %+v", primary)
	}

	// REG_BINARY byte-array qwMemorySize
	if got := parseRegistryMemoryBytes([]byte(`[0,0,0,0,4,0,0,0]`)); got != float64(binary.LittleEndian.Uint64(le16GB[:])) {
		t.Fatalf("expected 16GB from REG_BINARY little-endian bytes, got %v", got)
	}

	// Invalid JSON must record warning instead of failing silently
	var badReport protocol.EnvReport
	parseWindowsHardwareJSON([]byte("{not-json"), &badReport)
	if len(badReport.Warnings) == 0 {
		t.Fatalf("expected warning on invalid hardware JSON")
	}
}

func TestIsolatedRuntimeInjectsDSHHomeVerifiesExecAndPropagatesCancel(t *testing.T) {
	emptyRuntime := t.TempDir()
	dshHome := filepath.Join(t.TempDir(), ".dsh-home")
	modelsDir := t.TempDir()

	// Cancelled context must return error rather than degraded report.
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	detCancel := NewDetector(emptyRuntime, dshHome, &stubRunner{fallback: []byte(`{}`)}, WithNativeHardwareProbe(nil))
	if _, err := detCancel.Detect(cancelledCtx, modelsDir, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	runner := &stubRunner{fallback: []byte(`{}`)}
	det := NewDetector(emptyRuntime, dshHome, runner, WithNativeHardwareProbe(nil))
	report, err := det.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if len(report.Runtimes) != 9 {
		t.Fatalf("expected 9 runtime probes, got %d", len(report.Runtimes))
	}
	for _, rt := range report.Runtimes {
		if !rt.Isolated || rt.Ready {
			t.Fatalf("expected isolated=true ready=false in empty dir for %s, got %+v", rt.ID, rt)
		}
	}

	// Place isolated binaries: node & dsh succeed; uv exists on disk but fails version execution -> must NOT be ready!
	nodeBin := filepath.Join(emptyRuntime, "node", "node.exe")
	dshBin := filepath.Join(emptyRuntime, "dsh", "node_modules", ".bin", "dsh.cmd")
	uvBin := filepath.Join(emptyRuntime, "uv", "uv.exe")
	for _, p := range []string{nodeBin, dshBin, uvBin} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatalf("write stub %s: %v", p, err)
		}
	}

	// Seed companion profile + 5 pinned plugins under dshHome so DSH runtime probe passes full readiness.
	profileDir := filepath.Join(dshHome, "profiles", protocol.DSHCompanionProfileName)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatalf("mkdir profile dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(`{"name":"dsh-profile-companion"}`), 0o644); err != nil {
		t.Fatalf("write profile package.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "cordis.patch.yml"), []byte("- id: modules\n  disabled: true\n"), 0o644); err != nil {
		t.Fatalf("write profile cordis.patch.yml: %v", err)
	}
	for _, spec := range protocol.DefaultDSHPlugins() {
		pkgPath := filepath.Join(profileDir, "node_modules", filepath.FromSlash(spec.Package), "package.json")
		if err := os.MkdirAll(filepath.Dir(pkgPath), 0o755); err != nil {
			t.Fatalf("mkdir plugin %s: %v", spec.Package, err)
		}
		if err := os.WriteFile(pkgPath, []byte(`{"name":"`+spec.Package+`"}`), 0o644); err != nil {
			t.Fatalf("write plugin %s: %v", spec.Package, err)
		}
	}

	runner2 := &stubRunner{
		outputs: map[string][]byte{
			nodeBin: []byte("v24.24.0\n"),
			dshBin:  []byte("0.3.0-rc.3\n"),
		},
		errors: map[string]error{
			uvBin: errors.New("corrupted binary"),
		},
		fallback: []byte(`{}`),
	}
	// Also verify broken uv binary is marked corrupted=true while host APPDATA/LOCALAPPDATA never leak.
	t.Setenv("APPDATA", filepath.Join(t.TempDir(), "host-appdata-sentinel"))
	t.Setenv("LOCALAPPDATA", filepath.Join(t.TempDir(), "host-localappdata-sentinel"))

	det2 := NewDetector(emptyRuntime, dshHome, runner2, WithNativeHardwareProbe(nil))
	report2, err := det2.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("detect 2: %v", err)
	}

	seen := map[string]string{}
	uvCorrupted := false
	for _, rt := range report2.Runtimes {
		if rt.Ready {
			seen[rt.ID] = rt.Version
		}
		if rt.ID == protocol.RuntimeIDUV && rt.Corrupted {
			uvCorrupted = true
		}
	}
	if seen[protocol.RuntimeIDNode] != "v24.24.0" || seen[protocol.RuntimeIDDSH] != "0.3.0-rc.3" || len(seen) != 2 || !uvCorrupted {
		t.Fatalf("expected only working node & dsh ready and uv corrupted=true, got seen=%+v uvCorrupted=%v", seen, uvCorrupted)
	}

	// Verify dsh version probe received isolated PATH, DSH_HOME, and PYTHONNOUSERSITE=1.
	foundDSHCall := false
	for _, c := range runner2.calls {
		if c.name == dshBin {
			foundDSHCall = true
			envMap := map[string]string{}
			for _, kv := range c.env {
				if k, v, ok := strings.Cut(kv, "="); ok {
					envMap[k] = v
				}
			}
			if !strings.Contains(envMap["PATH"], filepath.Join(emptyRuntime, "node")) {
				t.Fatalf("expected isolated PATH to contain runtime/node, got %q", envMap["PATH"])
			}
			if envMap["DSH_HOME"] != dshHome {
				t.Fatalf("expected isolated DSH_HOME=%q, got %q", dshHome, envMap["DSH_HOME"])
			}
			if envMap["PYTHONNOUSERSITE"] != "1" {
				t.Fatalf("expected PYTHONNOUSERSITE=1, got %q", envMap["PYTHONNOUSERSITE"])
			}
			if runtime.GOOS == "windows" {
				if envMap["APPDATA"] != filepath.Join(emptyRuntime, "appdata") || envMap["LOCALAPPDATA"] != filepath.Join(emptyRuntime, "localappdata") {
					t.Fatalf("expected isolated APPDATA/LOCALAPPDATA under runtimeDir, got APPDATA=%q LOCALAPPDATA=%q", envMap["APPDATA"], envMap["LOCALAPPDATA"])
				}
			}
		}
	}
	if !foundDSHCall {
		t.Fatalf("expected runner to invoke exact isolated dsh path %q", dshBin)
	}
}

func TestNodeBelowMinVersionAndMissingCompanionPluginsNotReady(t *testing.T) {
	rtDir := t.TempDir()
	dshHome := filepath.Join(t.TempDir(), ".dsh-home")
	modelsDir := t.TempDir()

	nodeBin := filepath.Join(rtDir, "node", "node.exe")
	dshBin := filepath.Join(rtDir, "dsh", "node_modules", ".bin", "dsh.cmd")
	for _, p := range []string{nodeBin, dshBin} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	runner := &stubRunner{
		outputs: map[string][]byte{
			nodeBin: []byte("v22.18.0\n"),
			dshBin:  []byte("0.3.0-rc.3\n"),
		},
		fallback: []byte(`{}`),
	}
	det := NewDetector(rtDir, dshHome, runner, WithNativeHardwareProbe(nil))
	report, err := det.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	for _, rt := range report.Runtimes {
		if rt.ID == protocol.RuntimeIDNode {
			if rt.Ready || rt.Version != "v22.18.0" {
				t.Fatalf("expected old Node v22.18.0 to be Ready=false with version preserved, got %+v", rt)
			}
		}
		if rt.ID == protocol.RuntimeIDDSH && rt.Ready {
			t.Fatalf("expected DSH without companion profile/plugins to be Ready=false, got %+v", rt)
		}
	}
	joinedWarn := strings.Join(report.Warnings, "\n")
	if !strings.Contains(joinedWarn, "v24.22.3") {
		t.Fatalf("expected node upgrade warning mentioning v24.22.3, got %v", report.Warnings)
	}
	if !strings.Contains(joinedWarn, "companion") {
		t.Fatalf("expected companion profile missing warning, got %v", report.Warnings)
	}
}

func TestLiveHardwareSmokeAndNonExistentModelsDirDiskFree(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only live hardware smoke")
	}
	nonExistentModelsDir := filepath.Join(t.TempDir(), "nested", "not-created-yet", "models")
	det := NewDetector(t.TempDir(), filepath.Join(t.TempDir(), ".dsh-home"), nil)
	report, err := det.Detect(context.Background(), nonExistentModelsDir, true)
	if err != nil {
		t.Fatalf("live detect failed: %v", err)
	}
	if report.CPUCores <= 0 || report.CPUName == "" || report.RAMGB <= 0 {
		t.Fatalf("expected valid CPU and RAM info, got %+v", report)
	}
	if report.ModelsDiskFree == nil || *report.ModelsDiskFree <= 0 {
		t.Fatalf("expected positive disk free GB for non-existent nested models dir, got %v", report.ModelsDiskFree)
	}
}

func TestBuildLLMRecommendationTiers(t *testing.T) {
	cases := []struct {
		name       string
		gpu        *protocol.GPUInfo
		wantMode   string
		wantSubstr string
	}{
		{"no gpu -> api", nil, "api", "云端 API"},
		{"integrated gpu -> api", &protocol.GPUInfo{Name: "Intel UHD", IsDiscrete: false, VRAMGB: 2}, "api", "云端 API"},
		{"8GB discrete -> 4B", &protocol.GPUInfo{Name: "RTX 4060", IsDiscrete: true, VRAMGB: 8}, "local", "Qwen3.5-4B"},
		{"16GB discrete -> 9B", &protocol.GPUInfo{Name: "RX 9070 XT", IsDiscrete: true, VRAMGB: 15.9}, "local", "Qwen3.5-9B"},
		{"24GB discrete -> Qwen4 35B", &protocol.GPUInfo{Name: "RTX 4090", IsDiscrete: true, VRAMGB: 24}, "local", "Qwen4-35B"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := buildLLMRecommendation(tc.gpu)
			if rec.Slot != "llm" || rec.Mode != tc.wantMode || !strings.Contains(rec.Engine, tc.wantSubstr) {
				t.Fatalf("got %+v, want mode=%s engine containing %q", rec, tc.wantMode, tc.wantSubstr)
			}
		})
	}
}

func TestExecRunnerStderrFallbackAndStdoutPreference(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows cmd helper test")
	}
	runner := execRunner{}
	ctx := context.Background()

	// Empty stdout + non-empty stderr (mirrors `llama-server.exe --version`): must return stderr cleanly.
	out, err := runner.RunWithEnv(ctx, nil, "cmd.exe", "/C", "echo version: 1.2.0-dev (build 13432) 1>&2")
	if err != nil {
		t.Fatalf("stderr-only command failed: %v", err)
	}
	if !strings.Contains(string(out), "build 13432") {
		t.Fatalf("expected stderr fallback output, got %q", string(out))
	}

	// Non-empty stdout + warning on stderr: must prefer stdout only and not pollute with stderr.
	out2, err := runner.RunWithEnv(ctx, nil, "cmd.exe", "/C", "echo v24.24.0 & echo WARN noisy 1>&2")
	if err != nil {
		t.Fatalf("stdout+stderr command failed: %v", err)
	}
	if !strings.Contains(string(out2), "v24.24.0") || strings.Contains(string(out2), "WARN noisy") {
		t.Fatalf("expected pure stdout without stderr pollution, got %q", string(out2))
	}
}

func TestSmartTurnStaticAssetProbeReadyAndCorrupted(t *testing.T) {
	rtDir := t.TempDir()
	dshHome := filepath.Join(t.TempDir(), ".dsh-home")
	modelsDir := t.TempDir()
	modelPath := filepath.Join(rtDir, filepath.FromSlash(protocol.SmartTurnModelRelPath))
	if err := os.MkdirAll(filepath.Dir(modelPath), 0o755); err != nil {
		t.Fatalf("mkdir smart-turn: %v", err)
	}

	// Partial/truncated file (e.g. 2 MiB != SmartTurnModelSizeBytes) must be reported corrupted and not ready.
	if err := os.WriteFile(modelPath, make([]byte, 2<<20), 0o644); err != nil {
		t.Fatalf("write truncated smart-turn: %v", err)
	}
	det := NewDetector(rtDir, dshHome, &stubRunner{fallback: []byte(`{}`)}, WithNativeHardwareProbe(nil))
	rep1, err := det.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("detect truncated smart-turn: %v", err)
	}
	var st1 *protocol.RuntimeComponent
	for i := range rep1.Runtimes {
		if rep1.Runtimes[i].ID == protocol.RuntimeIDSmartTurn {
			st1 = &rep1.Runtimes[i]
		}
	}
	if st1 == nil || st1.Ready || !st1.Corrupted {
		t.Fatalf("expected truncated smart-turn to be Ready=false Corrupted=true, got %+v", st1)
	}

	// File matching exact SmartTurnModelSizeBytes must be reported ready without spawning any external process.
	if err := os.WriteFile(modelPath, make([]byte, protocol.SmartTurnModelSizeBytes), 0o644); err != nil {
		t.Fatalf("write exact-size smart-turn: %v", err)
	}
	rep2, err := det.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("detect valid smart-turn: %v", err)
	}
	var st2 *protocol.RuntimeComponent
	for i := range rep2.Runtimes {
		if rep2.Runtimes[i].ID == protocol.RuntimeIDSmartTurn {
			st2 = &rep2.Runtimes[i]
		}
	}
	if st2 == nil || !st2.Ready || st2.Corrupted || st2.Version != "v3.2-cpu" {
		t.Fatalf("expected exact-size smart-turn to be Ready=true Corrupted=false v3.2-cpu, got %+v", st2)
	}
}

type parallelTrackingRunner struct {
	active atomic.Int32
	peak   atomic.Int32
	delay  time.Duration
}

func (r *parallelTrackingRunner) RunWithEnv(ctx context.Context, _ []string, name string, _ ...string) ([]byte, error) {
	cur := r.active.Add(1)
	for {
		prev := r.peak.Load()
		if cur <= prev || r.peak.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer r.active.Add(-1)

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(r.delay):
	}
	if strings.Contains(strings.ToLower(name), "powershell") {
		return []byte(`{"cpuName":"Test CPU","ramBytes":34359738368,"gpus":[],"regGpuMemory":[]}`), nil
	}
	return []byte("v24.24.0\n"), nil
}

func TestDetectRunsWindowsHardwareAndRuntimesInParallel(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows parallel CIM + runtime test")
	}
	rtDir := t.TempDir()
	dshHome := filepath.Join(t.TempDir(), ".dsh-home")
	modelsDir := t.TempDir()

	nodeBin := filepath.Join(rtDir, "node", "node.exe")
	if err := os.MkdirAll(filepath.Dir(nodeBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nodeBin, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}

	runner := &parallelTrackingRunner{delay: 150 * time.Millisecond}
	det := NewDetector(rtDir, dshHome, runner, WithNativeHardwareProbe(nil))
	rep, err := det.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("Detect failed: %v", err)
	}
	if rep.CPUName != "Test CPU" {
		t.Fatalf("expected hardware probe result populated, got %+v", rep.CPUName)
	}
	if peak := runner.peak.Load(); peak < 2 {
		t.Fatalf("expected hardware CIM and runtime probes to execute concurrently (peak >= 2), got peak=%d", peak)
	}
}

type cancelTrackingRunner struct {
	started  atomic.Int32
	canceled atomic.Int32
}

func (r *cancelTrackingRunner) RunWithEnv(ctx context.Context, _ []string, _ string, _ ...string) ([]byte, error) {
	r.started.Add(1)
	select {
	case <-ctx.Done():
		r.canceled.Add(1)
		return nil, ctx.Err()
	case <-time.After(2 * time.Second):
		return []byte("slow"), nil
	}
}

func TestDetectPropagatesCancellationAcrossParallelProbes(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows parallel cancellation propagation test")
	}
	rtDir := t.TempDir()
	dshHome := filepath.Join(t.TempDir(), ".dsh-home")
	modelsDir := t.TempDir()

	nodeBin := filepath.Join(rtDir, "node", "node.exe")
	if err := os.MkdirAll(filepath.Dir(nodeBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nodeBin, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}

	runner := &cancelTrackingRunner{}
	det := NewDetector(rtDir, dshHome, runner, WithNativeHardwareProbe(nil))

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	_, err := det.Detect(ctx, modelsDir, true)
	elapsed := time.Since(t0)
	if err == nil {
		t.Fatalf("expected cancellation error from Detect")
	}
	if elapsed > 800*time.Millisecond {
		t.Fatalf("Detect did not cancel parallel probes promptly: elapsed=%v", elapsed)
	}
	if runner.started.Load() < 2 || runner.canceled.Load() < 2 {
		t.Fatalf("expected both parallel probe branches to observe cancellation, started=%d canceled=%d", runner.started.Load(), runner.canceled.Load())
	}
}

func TestAmpersandPathDSHProbeUsesPortableNodeEntryScript(t *testing.T) {
	ampRoot := filepath.Join(t.TempDir(), "0205_AI_&_Modeling")
	rtDir := filepath.Join(ampRoot, ".runtime")
	dshHome := filepath.Join(ampRoot, ".dsh-home")
	modelsDir := filepath.Join(ampRoot, "models")

	nodeBin := filepath.Join(rtDir, "node", "node.exe")
	dshCmd := filepath.Join(rtDir, "dsh", "node_modules", ".bin", "dsh.cmd")
	dshEntry := filepath.Join(rtDir, "dsh", "node_modules", "@deepseek-ai", "dsh", "lib", "bin.js")
	dshPkg := filepath.Join(rtDir, "dsh", "node_modules", "@deepseek-ai", "dsh", "package.json")
	for p, body := range map[string]string{
		nodeBin:  "stub-node",
		dshCmd:   "stub-cmd",
		dshEntry: "stub-js",
		dshPkg:   `{"name":"@deepseek-ai/dsh","bin":{"dsh":"lib/bin.js"}}`,
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	profileDir := filepath.Join(dshHome, "profiles", protocol.DSHCompanionProfileName)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(`{"name":"dsh-profile-companion"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "cordis.patch.yml"), []byte("- id: modules\n  disabled: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, spec := range protocol.DefaultDSHPlugins() {
		pkgPath := filepath.Join(profileDir, "node_modules", filepath.FromSlash(spec.Package), "package.json")
		if err := os.MkdirAll(filepath.Dir(pkgPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pkgPath, []byte(`{"name":"`+spec.Package+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var sawNodeDSHEntry atomic.Bool
	var sawCmdWrapper atomic.Bool
	// Use a dedicated runner wrapper to distinguish node -v vs node <entryScript> --version.
	customRunner := &ampersandProbeRunner{
		nodeBin:         nodeBin,
		dshEntry:        dshEntry,
		dshCmd:          dshCmd,
		sawNodeDSHEntry: &sawNodeDSHEntry,
		sawCmdWrapper:   &sawCmdWrapper,
	}

	det := NewDetector(rtDir, dshHome, customRunner, WithNativeHardwareProbe(nil))
	rep, err := det.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("Detect under '&' path failed: %v", err)
	}
	var dshRT *protocol.RuntimeComponent
	for i := range rep.Runtimes {
		if rep.Runtimes[i].ID == protocol.RuntimeIDDSH {
			dshRT = &rep.Runtimes[i]
		}
	}
	if dshRT == nil || !dshRT.Ready || dshRT.Version != "0.3.0-rc.3" {
		t.Fatalf("expected DSH ready via portable node JS entry under '&' path, got %+v", dshRT)
	}
	if !sawNodeDSHEntry.Load() || sawCmdWrapper.Load() {
		t.Fatalf("expected portable node + entryScript invoked without dsh.cmd, sawNodeDSHEntry=%v sawCmdWrapper=%v", sawNodeDSHEntry.Load(), sawCmdWrapper.Load())
	}
}

type ampersandProbeRunner struct {
	nodeBin         string
	dshEntry        string
	dshCmd          string
	sawNodeDSHEntry *atomic.Bool
	sawCmdWrapper   *atomic.Bool
}

func (r *ampersandProbeRunner) RunWithEnv(_ context.Context, _ []string, name string, args ...string) ([]byte, error) {
	if name == r.dshCmd {
		r.sawCmdWrapper.Store(true)
		return nil, errors.New("cmd.exe failed on & path")
	}
	if name == r.nodeBin {
		if len(args) == 1 && args[0] == "-v" {
			return []byte("v24.24.0\n"), nil
		}
		if len(args) == 2 && args[0] == r.dshEntry && args[1] == "--version" {
			r.sawNodeDSHEntry.Store(true)
			return []byte("0.3.0-rc.3\n"), nil
		}
	}
	return []byte(`{}`), nil
}

func TestNativeWindowsHardwareProbeFastAndValid(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only native hardware probe test")
	}
	det := NewDetector(t.TempDir(), filepath.Join(t.TempDir(), ".dsh-home"), nil)
	report, err := det.Detect(context.Background(), t.TempDir(), true)
	if err != nil {
		t.Fatalf("native Detect failed: %v", err)
	}
	if report.CPUName == "" || report.RAMGB <= 0 {
		t.Fatalf("expected valid CPUName and RAMGB from native probe, got cpu=%q ram=%.1f", report.CPUName, report.RAMGB)
	}
	t.Logf("DXGI native hardware probe: cpu=%q ram=%.1fGB gpus=%+v", report.CPUName, report.RAMGB, report.GPUs)
	seenGPU := make(map[string]bool, len(report.GPUs))
	for _, g := range report.GPUs {
		if strings.TrimSpace(g.Name) == "" {
			t.Fatalf("native GPU entry has empty Name: %+v", g)
		}
		lowerName := strings.ToLower(strings.TrimSpace(g.Name))
		if seenGPU[lowerName] {
			t.Fatalf("duplicate DXGI GPU adapter (likely uncollapsed IDD proxy): %+v", report.GPUs)
		}
		seenGPU[lowerName] = true
		if g.VRAMGB < 0 {
			t.Fatalf("native GPU entry has negative VRAMGB: %+v", g)
		}
		if isVirtualDisplayAdapter(g.Name, "") {
			t.Fatalf("native DXGI probe must filter software/virtual adapter: %+v", g)
		}
		if g.IsDiscrete && (g.Vendor == "" || g.Vendor == "none") {
			t.Fatalf("discrete GPU missing valid vendor: %+v", g)
		}
	}
}

func TestNativeHardwareProbeFallbackAndIntegratedOnlyNoCIM(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only hardware probe fallback test")
	}
	rtDir := t.TempDir()
	dshHome := filepath.Join(t.TempDir(), ".dsh-home")
	modelsDir := t.TempDir()

	// 1. Integrated-only host succeeding natively must NOT fall back to PowerShell CIM.
	runnerNoCIM := &stubRunner{
		fallback: []byte(`{"cpuName":"CIM Fallback CPU","ramBytes":17179869184,"gpus":[],"regGpuMemory":[]}`),
	}
	detIntegrated := NewDetector(rtDir, dshHome, runnerNoCIM, WithNativeHardwareProbe(func() (hwSnapshot, bool) {
		return hwSnapshot{
			cpuName: "Intel Core i5-12400",
			ramGB:   16.0,
			gpus: []protocol.GPUInfo{
				{Name: "Intel(R) UHD Graphics 730", Vendor: "intel", VRAMGB: 0.1, IsDiscrete: false},
			},
			at: time.Now(),
		}, true
	}))
	repIntegrated, err := detIntegrated.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("integrated-only Detect failed: %v", err)
	}
	if repIntegrated.CPUName != "Intel Core i5-12400" || len(repIntegrated.GPUs) != 1 || repIntegrated.GPUs[0].IsDiscrete {
		t.Fatalf("unexpected integrated-only report: %+v", repIntegrated)
	}
	runnerNoCIM.mu.Lock()
	cimCalls := len(runnerNoCIM.calls)
	runnerNoCIM.mu.Unlock()
	if cimCalls != 0 {
		t.Fatalf("expected zero PowerShell CIM calls when native probe succeeds on integrated-only host, got %d", cimCalls)
	}

	// 2. Native probe failure (ok=false) falls back cleanly to PowerShell CIM runner.
	runnerFallback := &stubRunner{
		fallback: []byte(`{"cpuName":"CIM Fallback CPU","ramBytes":34359738368,"gpus":[],"regGpuMemory":[]}`),
	}
	detFallback := NewDetector(rtDir, dshHome, runnerFallback, WithNativeHardwareProbe(func() (hwSnapshot, bool) {
		return hwSnapshot{}, false
	}))
	repFallback, err := detFallback.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("fallback Detect failed: %v", err)
	}
	if repFallback.CPUName != "CIM Fallback CPU" || repFallback.RAMGB != 32.0 {
		t.Fatalf("expected CIM fallback result, got cpu=%q ram=%.1f", repFallback.CPUName, repFallback.RAMGB)
	}
}

func BenchmarkNativeWindowsHardwareProbe(b *testing.B) {
	if runtime.GOOS != "windows" {
		b.Skip("windows-only benchmark")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := probeNativeHardware(); !ok {
			b.Fatal("probeNativeHardware failed")
		}
	}
}

func TestIsolatedRuntimeProbeCacheHitAndInvalidation(t *testing.T) {
	rtDir := t.TempDir()
	dshHome := filepath.Join(t.TempDir(), ".dsh-home")
	modelsDir := t.TempDir()

	nodeBin := filepath.Join(rtDir, "node", "node.exe")
	if err := os.MkdirAll(filepath.Dir(nodeBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nodeBin, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}

	runner := &stubRunner{
		outputs: map[string][]byte{
			nodeBin: []byte("v24.24.0\n"),
		},
		fallback: []byte(`{"cpuName":"Cache CPU","ramBytes":34359738368,"gpus":[],"regGpuMemory":[]}`),
	}
	det := NewDetector(rtDir, dshHome, runner, WithNativeHardwareProbe(nil))

	countNodeCalls := func() int {
		runner.mu.Lock()
		defer runner.mu.Unlock()
		n := 0
		for _, c := range runner.calls {
			if c.name == nodeBin {
				n++
			}
		}
		return n
	}

	// 1. Cold call probes node binary once and caches runtimes.
	rep1, err := det.Detect(context.Background(), modelsDir, false)
	if err != nil {
		t.Fatalf("first Detect failed: %v", err)
	}
	if got := countNodeCalls(); got != 1 {
		t.Fatalf("expected 1 node probe on cold Detect, got %d", got)
	}
	if len(rep1.Runtimes) != 9 {
		t.Fatalf("expected 9 runtime entries, got %d", len(rep1.Runtimes))
	}

	// 2. Second call within TTL must hit runtime cache without invoking runner again.
	rep2, err := det.Detect(context.Background(), modelsDir, false)
	if err != nil {
		t.Fatalf("cached Detect failed: %v", err)
	}
	if got := countNodeCalls(); got != 1 {
		t.Fatalf("expected runtime cache hit (still 1 node probe), got %d", got)
	}
	if len(rep2.Runtimes) != 9 {
		t.Fatalf("expected 9 cached runtime entries, got %d", len(rep2.Runtimes))
	}

	// 3. InvalidateRuntimeCache() must force re-probe on the next non-forced Detect.
	det.InvalidateRuntimeCache()
	if _, err := det.Detect(context.Background(), modelsDir, false); err != nil {
		t.Fatalf("Detect after InvalidateRuntimeCache failed: %v", err)
	}
	if got := countNodeCalls(); got != 2 {
		t.Fatalf("expected node probe re-executed after InvalidateRuntimeCache (2 total), got %d", got)
	}

	// 4. forceRefresh=true must bypass both hardware and runtime caches.
	if _, err := det.Detect(context.Background(), modelsDir, true); err != nil {
		t.Fatalf("Detect(forceRefresh=true) failed: %v", err)
	}
	if got := countNodeCalls(); got != 3 {
		t.Fatalf("expected node probe re-executed on forceRefresh=true (3 total), got %d", got)
	}
}

func TestProbeIsolatedVoiceEnvUnderAppSubdir(t *testing.T) {
	base := t.TempDir()
	rtDir := filepath.Join(base, ".runtime")
	dshHome := filepath.Join(base, ".dsh-home")
	modelsDir := filepath.Join(base, "models")
	sidecarDir := filepath.Join(base, "app", "sidecars", "voice")
	venvSttPy := filepath.Join(sidecarDir, ".venv-stt", "Scripts", "python.exe")
	venvTtsPy := filepath.Join(sidecarDir, ".venv-tts", "Scripts", "python.exe")
	for _, py := range []string{venvSttPy, venvTtsPy} {
		if err := os.MkdirAll(filepath.Dir(py), 0o755); err != nil {
			t.Fatalf("mkdir venv: %v", err)
		}
		if err := os.WriteFile(py, []byte("stub"), 0o755); err != nil {
			t.Fatalf("write venv python: %v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(sidecarDir, "server.py"), []byte("# stub\n"), 0o644); err != nil {
		t.Fatalf("write server.py: %v", err)
	}

	okRunner := &stubRunner{
		outputs: map[string][]byte{
			venvSttPy: []byte("stt ready\n"),
			venvTtsPy: []byte("torch 2.9.1+cu126 (cuda)\n"),
		},
		fallback: []byte(`{}`),
	}
	det := NewDetector(rtDir, dshHome, okRunner, WithNativeHardwareProbe(nil))
	rep, err := det.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("detect ok voice env: %v", err)
	}
	var sttFound, ttsFound *protocol.RuntimeComponent
	for i := range rep.Runtimes {
		switch rep.Runtimes[i].ID {
		case protocol.RuntimeIDVoiceSttEnv:
			sttFound = &rep.Runtimes[i]
		case protocol.RuntimeIDVoiceTtsEnv:
			ttsFound = &rep.Runtimes[i]
		}
	}
	if sttFound == nil || !sttFound.Ready || !sttFound.Isolated || sttFound.SizeHintMB != voiceSttEnvSizeHintMB {
		t.Fatalf("expected ready lightweight STT env runtime, got %+v", sttFound)
	}
	if ttsFound == nil || !ttsFound.Ready || !ttsFound.Isolated || !strings.Contains(ttsFound.Version, "2.9.1+cu126") || ttsFound.SizeHintMB <= 0 {
		t.Fatalf("expected ready TTS env runtime from app/sidecars/voice, got %+v", ttsFound)
	}

	// Failing TTS import probe must mark only the TTS env corrupted; STT env stays ready.
	failRunner := &stubRunner{
		outputs:  map[string][]byte{venvSttPy: []byte("stt ready\n")},
		errors:   map[string]error{venvTtsPy: errors.New("ModuleNotFoundError: No module named 'torch'")},
		fallback: []byte(`{}`),
	}
	detFail := NewDetector(rtDir, dshHome, failRunner, WithNativeHardwareProbe(nil))
	repFail, err := detFail.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("detect broken voice env: %v", err)
	}
	var brokenTts, okStt *protocol.RuntimeComponent
	for i := range repFail.Runtimes {
		switch repFail.Runtimes[i].ID {
		case protocol.RuntimeIDVoiceTtsEnv:
			brokenTts = &repFail.Runtimes[i]
		case protocol.RuntimeIDVoiceSttEnv:
			okStt = &repFail.Runtimes[i]
		}
	}
	if brokenTts == nil || brokenTts.Ready || !brokenTts.Corrupted {
		t.Fatalf("expected broken TTS env ready=false corrupted=true, got %+v", brokenTts)
	}
	if okStt == nil || !okStt.Ready {
		t.Fatalf("expected STT env unaffected by broken TTS env, got %+v", okStt)
	}

	// Explicit WithBaseDir must locate app/sidecars/voice even when runtimeDir is relocated elsewhere.
	relocatedRT := filepath.Join(t.TempDir(), "custom-runtime")
	detReloc := NewDetector(relocatedRT, dshHome, okRunner, WithBaseDir(base), WithNativeHardwareProbe(nil))
	repReloc, err := detReloc.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("detect relocated runtimeDir: %v", err)
	}
	var relocTts *protocol.RuntimeComponent
	for i := range repReloc.Runtimes {
		if repReloc.Runtimes[i].ID == protocol.RuntimeIDVoiceTtsEnv {
			relocTts = &repReloc.Runtimes[i]
			break
		}
	}
	if relocTts == nil || !relocTts.Ready {
		t.Fatalf("expected WithBaseDir to resolve app/sidecars/voice despite custom RUNTIME_DIR, got %+v", relocTts)
	}
}

func TestProbeIsolatedVoiceEnvPrefersRuntimeVoiceVenvs(t *testing.T) {
	base := t.TempDir()
	rtDir := filepath.Join(base, ".runtime")
	dshHome := filepath.Join(base, ".dsh-home")
	modelsDir := filepath.Join(base, "models")
	sidecarDir := filepath.Join(base, "app", "sidecars", "voice")
	if err := os.MkdirAll(sidecarDir, 0o755); err != nil {
		t.Fatalf("mkdir sidecarDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sidecarDir, "server.py"), []byte("# stub\n"), 0o644); err != nil {
		t.Fatalf("write server.py: %v", err)
	}

	// Seed both legacy app/sidecars/voice venvs and isolated .runtime/voice-venvs venvs.
	legacySttPy := filepath.Join(sidecarDir, ".venv-stt", "Scripts", "python.exe")
	isolatedSttPy := filepath.Join(rtDir, "voice-venvs", ".venv-stt", "Scripts", "python.exe")
	isolatedTtsPy := filepath.Join(rtDir, "voice-venvs", ".venv-tts", "Scripts", "python.exe")
	for _, py := range []string{legacySttPy, isolatedSttPy, isolatedTtsPy} {
		if err := os.MkdirAll(filepath.Dir(py), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", py, err)
		}
		if err := os.WriteFile(py, []byte("stub"), 0o755); err != nil {
			t.Fatalf("write %s: %v", py, err)
		}
	}

	runner := &stubRunner{
		outputs: map[string][]byte{
			isolatedSttPy: []byte("stt ready\n"),
			isolatedTtsPy: []byte("torch 2.9.1+cpu (cpu)\n"),
		},
		errors: map[string]error{
			legacySttPy: errors.New("legacy venv must not take priority over isolated .runtime/voice-venvs"),
		},
		fallback: []byte(`{}`),
	}
	det := NewDetector(rtDir, dshHome, runner, WithBaseDir(base), WithNativeHardwareProbe(nil))
	rep, err := det.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("detect isolated voice-venvs: %v", err)
	}
	var sttComp, ttsComp *protocol.RuntimeComponent
	for i := range rep.Runtimes {
		switch rep.Runtimes[i].ID {
		case protocol.RuntimeIDVoiceSttEnv:
			sttComp = &rep.Runtimes[i]
		case protocol.RuntimeIDVoiceTtsEnv:
			ttsComp = &rep.Runtimes[i]
		}
	}
	if sttComp == nil || !sttComp.Ready || sttComp.Path != isolatedSttPy {
		t.Fatalf("expected STT runtime to pick isolated path %q, got %+v", isolatedSttPy, sttComp)
	}
	if ttsComp == nil || !ttsComp.Ready || ttsComp.Path != isolatedTtsPy {
		t.Fatalf("expected TTS runtime to pick isolated path %q, got %+v", isolatedTtsPy, ttsComp)
	}

	// Missing server.py must keep both voice env runtimes unready with explicit warning even when isolated venvs exist.
	if err := os.Remove(filepath.Join(sidecarDir, "server.py")); err != nil {
		t.Fatalf("remove server.py: %v", err)
	}
	repMissing, err := det.Detect(context.Background(), modelsDir, true)
	if err != nil {
		t.Fatalf("detect missing server.py: %v", err)
	}
	for _, comp := range repMissing.Runtimes {
		if (comp.ID == protocol.RuntimeIDVoiceSttEnv || comp.ID == protocol.RuntimeIDVoiceTtsEnv) && comp.Ready {
			t.Fatalf("voice env %s must not report Ready=true when server.py is missing: %+v", comp.ID, comp)
		}
	}
	foundWarning := false
	for _, w := range repMissing.Warnings {
		if strings.Contains(w, "server.py") {
			foundWarning = true
			break
		}
	}
	if !foundWarning {
		t.Fatalf("expected missing server.py warning when isolated venv exists without script, got %v", repMissing.Warnings)
	}
}
