package envcheck

import (
	"bytes"
	"context"
	"math"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
)

const (
	hardwareCacheTTL = 10 * time.Minute
	runtimeCacheTTL  = 60 * time.Second
)

type CommandRunner interface {
	RunWithEnv(ctx context.Context, env []string, name string, args ...string) ([]byte, error)
}

type execRunner struct{}

func (execRunner) RunWithEnv(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if env != nil {
		cmd.Env = env
	}
	// Prevent timed-out Windows probe subprocesses with lingering child handles from blocking Detect().
	cmd.WaitDelay = 3 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		return stdout.Bytes(), err
	}
	if len(bytes.TrimSpace(stdout.Bytes())) > 0 {
		return stdout.Bytes(), nil
	}
	// Portable tools like llama-server print --version banners to stderr when stdout is empty.
	return stderr.Bytes(), nil
}

type Detector struct {
	baseDir       string
	runtimeDir    string
	dshHome       string
	runner        CommandRunner
	nativeHWProbe func() (hwSnapshot, bool)

	hw *hardwareCache
	rt *runtimeCache
}

// Option customizes Detector construction via explicit dependency injection.
type Option func(*Detector)

// WithBaseDir explicitly configures the project/release root directory used to locate sidecars/voice
// even when RUNTIME_DIR is overridden to a custom path.
func WithBaseDir(baseDir string) Option {
	return func(d *Detector) {
		if trimmed := strings.TrimSpace(baseDir); trimmed != "" {
			d.baseDir = filepath.Clean(trimmed)
		}
	}
}

// WithNativeHardwareProbe overrides the native OS hardware probe (pass nil to disable native
// probing and exercise the PowerShell CIM fallback path).
func WithNativeHardwareProbe(fn func() (hwSnapshot, bool)) Option {
	return func(d *Detector) {
		d.nativeHWProbe = fn
	}
}

func NewDetector(runtimeDir, dshHome string, runner CommandRunner, opts ...Option) *Detector {
	if runner == nil {
		runner = execRunner{}
	}
	cleanRuntime := filepath.Clean(runtimeDir)
	cleanDshHome := strings.TrimSpace(dshHome)
	if cleanDshHome == "" {
		cleanDshHome = filepath.Join(filepath.Dir(cleanRuntime), ".dsh-home")
	}
	d := &Detector{
		runtimeDir:    cleanRuntime,
		dshHome:       filepath.Clean(cleanDshHome),
		runner:        runner,
		nativeHWProbe: probeNativeHardware,
		hw:            newHardwareCache(hardwareCacheTTL),
		rt:            newRuntimeCache(runtimeCacheTTL),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(d)
		}
	}
	return d
}

// PrimaryGPU returns the detected primary GPU (or nil if none/non-Windows), reusing the hardware cache.
func (d *Detector) PrimaryGPU(ctx context.Context) *protocol.GPUInfo {
	if runtime.GOOS != "windows" {
		return nil
	}
	snap, err := d.getWindowsHardware(ctx, false)
	if err != nil {
		return nil
	}
	return selectPrimaryGPU(snap.gpus)
}

// InvalidateRuntimeCache clears the cached isolated runtime probe result so the next Detect
// immediately re-verifies portable runtime binaries on disk.
func (d *Detector) InvalidateRuntimeCache() {
	d.rt.Invalidate()
}

func (d *Detector) Detect(ctx context.Context, modelsDir string, forceRefresh bool) (protocol.EnvReport, error) {
	if err := ctx.Err(); err != nil {
		return protocol.EnvReport{}, err
	}

	absRuntime, rtErr := filepath.Abs(d.runtimeDir)
	if rtErr != nil {
		absRuntime = d.runtimeDir
	}
	absDshHome, dhErr := filepath.Abs(d.dshHome)
	if dhErr != nil {
		absDshHome = d.dshHome
	}
	absModels, mdErr := filepath.Abs(modelsDir)
	if mdErr != nil {
		absModels = modelsDir
	}

	report := protocol.EnvReport{
		OS:             runtime.GOOS,
		Arch:           runtime.GOARCH,
		CPUCores:       runtime.NumCPU(),
		RuntimeDir:     absRuntime,
		ModelsDir:      absModels,
		ModelsDiskFree: DiskFreeGB(absModels),
		GPUs:           []protocol.GPUInfo{},
		Warnings:       []string{},
	}

	// Run Windows hardware CIM detection and isolated portable runtime probes in parallel
	// because they are completely independent and serial execution doubles startup latency.
	subCtx, subCancel := context.WithCancel(ctx)
	defer subCancel()

	var (
		wg         sync.WaitGroup
		snap       hwSnapshot
		hwErr      error
		runtimes   []protocol.RuntimeComponent
		rtWarnings []string
		probeErr   error
	)

	if runtime.GOOS == "windows" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap, hwErr = d.getWindowsHardware(subCtx, forceRefresh)
			if hwErr != nil {
				subCancel()
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		runtimes, rtWarnings, probeErr = d.getIsolatedRuntimes(subCtx, absRuntime, absDshHome, forceRefresh)
		if probeErr != nil {
			subCancel()
		}
	}()

	wg.Wait()
	if err := ctx.Err(); err != nil {
		return protocol.EnvReport{}, err
	}
	if hwErr != nil {
		return protocol.EnvReport{}, hwErr
	}
	if probeErr != nil {
		return protocol.EnvReport{}, probeErr
	}

	if runtime.GOOS == "windows" {
		report.CPUName = snap.cpuName
		report.RAMGB = snap.ramGB
		report.GPUs = append(report.GPUs, snap.gpus...)
		report.Warnings = append(report.Warnings, snap.warnings...)
	}

	report.PrimaryGPU = selectPrimaryGPU(report.GPUs)
	applyVoiceEnvSizeHints(runtimes, report.PrimaryGPU)
	report.Runtimes = runtimes
	report.Warnings = append(report.Warnings, rtWarnings...)
	report.Recommendations = buildRecommendations(report.PrimaryGPU)

	missingCount := 0
	for _, rt := range report.Runtimes {
		if !rt.Ready {
			missingCount++
		}
	}
	if missingCount > 0 {
		report.Warnings = append(report.Warnings, "部分项目内 ./.runtime 便携组件尚未安装（系统不会回落使用宿主全局环境）")
	}
	if report.ModelsDiskFree != nil && *report.ModelsDiskFree < 15 {
		report.Warnings = append(report.Warnings, "当前模型目录剩余空间不足 15 GB，建议切换至空间充足的磁盘目录")
	}

	return report, nil
}

func buildRecommendations(primary *protocol.GPUInfo) []protocol.SlotRecommendation {
	recs := []protocol.SlotRecommendation{
		buildLLMRecommendation(primary),
		{
			Slot:   "stt",
			Mode:   "local",
			Engine: "sensevoice-small-int8 (CPU)",
			Reason: "sherpa-onnx 纯 CPU 推理全硬件通用，延迟低于 200ms 且不占显存",
		},
	}

	if primary == nil || !primary.IsDiscrete {
		recs = append(recs, protocol.SlotRecommendation{
			Slot:   "tts",
			Mode:   "api",
			Engine: "第三方 TTS API",
			Reason: "未检测到独立显卡，推荐走云端 TTS API 保证流畅度",
		})
		return recs
	}

	switch primary.Vendor {
	case "amd":
		recs = append(recs, protocol.SlotRecommendation{
			Slot:   "tts",
			Mode:   "local",
			Engine: "Qwen3-TTS (Windows ROCm / ONNX)",
			Reason: "检测到 AMD 独显，推荐优先使用 Windows 原生 ROCm 或 ONNX 加速本地 TTS",
		})
	case "nvidia":
		recs = append(recs, protocol.SlotRecommendation{
			Slot:   "tts",
			Mode:   "local",
			Engine: "Qwen3-TTS (CUDA)",
			Reason: "检测到 NVIDIA 独显，可流畅运行本地语音克隆",
		})
	default:
		recs = append(recs, protocol.SlotRecommendation{
			Slot:   "tts",
			Mode:   "api",
			Engine: "第三方 TTS API",
			Reason: "当前显卡架构建议优先使用第三方 TTS API 或 ONNX CPU",
		})
	}
	return recs
}

func buildLLMRecommendation(primary *protocol.GPUInfo) protocol.SlotRecommendation {
	if primary == nil || !primary.IsDiscrete {
		return protocol.SlotRecommendation{
			Slot:   "llm",
			Mode:   "api",
			Engine: "云端 API 或 Qwen3.5-4B (CPU)",
			Reason: "未检测到独立显卡，推荐云端 API，或下载轻量 Qwen3.5-4B 体验纯本地对话",
		}
	}
	switch {
	case primary.VRAMGB >= 22:
		return protocol.SlotRecommendation{
			Slot:   "llm",
			Mode:   "local",
			Engine: "Qwen4-35B-A3B / Qwen3.5-9B (Vulkan)",
			Reason: "检测到 22 GB 以上大显存，可流畅本地运行 Qwen3.5-9B 或尝鲜最新 Qwen4-35B-A3B",
		}
	case primary.VRAMGB >= 12:
		return protocol.SlotRecommendation{
			Slot:   "llm",
			Mode:   "local",
			Engine: "Qwen3.5-9B (Q4_K_M · 16K 默认窗口 · Vulkan)",
			Reason: "检测到 12–16 GB 独显，推荐主力甜点档 Qwen3.5-9B（默认 16K 窗口），与本地 Qwen3-TTS 稳态同驻不溢出",
		}
	default:
		return protocol.SlotRecommendation{
			Slot:   "llm",
			Mode:   "local",
			Engine: "Qwen3.5-4B (Q4_K_M · 16K 默认窗口 · Vulkan)",
			Reason: "检测到入门级独显，推荐轻量流畅档 Qwen3.5-4B，为本地语音克隆留出充裕显存",
		}
	}
}

func roundOneDecimal(v float64) float64 {
	return math.Round(v*10) / 10
}

// CachedPrimaryGPU returns the cached primary GPU if hardware has been probed, or performs
// the fast native hardware probe once without spawning PowerShell.
func (d *Detector) CachedPrimaryGPU() *protocol.GPUInfo {
	primary, _ := d.cachedPrimaryGPUInfo()
	return primary
}

func (d *Detector) cachedPrimaryGPUInfo() (*protocol.GPUInfo, string) {
	if d == nil {
		return nil, ""
	}
	snap, ok := d.hw.CachedOrNative(d.nativeHWProbe)
	if !ok {
		return nil, ""
	}
	return primaryGPUWithLUID(snap.gpus, snap.gpuLUIDs)
}

func primaryGPUWithLUID(gpus []protocol.GPUInfo, luids []string) (*protocol.GPUInfo, string) {
	idx := selectPrimaryGPUIndex(gpus)
	if idx < 0 {
		return nil, ""
	}
	chosen := gpus[idx]
	var luid string
	if idx < len(luids) {
		luid = luids[idx]
	}
	return &chosen, luid
}
