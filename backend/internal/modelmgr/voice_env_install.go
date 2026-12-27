package modelmgr

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/runtimebin"
	"muxiaokui-companion/internal/sysproxy"
	"muxiaokui-companion/internal/voiceplan"
)

const defaultVoiceEnvProgressInterval = 1500 * time.Millisecond

const (
	voiceEnvBaseRequirementsFile = "requirements-base.txt"
	voiceSttRequirementsFile     = "requirements-stt.txt"
	voiceTtsRequirementsFile     = "requirements-tts.txt"
	voiceSttVenvDirName          = runtimebin.VoiceSttVenvName
	voiceTtsVenvDirName          = runtimebin.VoiceTtsVenvName
	voiceSttEnvProbeScript       = "import sherpa_onnx, onnxruntime, fastapi, uvicorn, soundfile, scipy; print('sherpa-onnx ready')"
	voiceTtsEnvProbeScript       = "import torch, torchaudio, faster_qwen3_tts, fastapi, uvicorn, soundfile; b='rocm' if getattr(torch.version,'hip',None) else ('cuda' if torch.cuda.is_available() else 'cpu'); print(f'torch {torch.__version__} ({b})')"
	voiceEnvProbeTimeout         = 25 * time.Second
	voiceEnvHandshakeTimeout     = 10 * time.Second
	voiceSttEstimateMB           = 280
	voiceSttProgressTargetMB     = 300
	voiceVenvRemoveAttempts      = 5
	voiceVenvRemoveBackoff       = 300 * time.Millisecond
)

// voiceEnvProfile describes one role-specific local voice virtual environment. STT runs on CPU
// only and stays lightweight; TTS needs hardware-matched PyTorch wheels from voiceplan.
type voiceEnvProfile struct {
	venvName         string
	roleLabel        string
	requirements     []string
	withTorch        bool
	plan             voiceplan.Plan
	probeScript      string
	estimateMB       int64
	progressTargetMB int64
}

func voiceSttProfile() voiceEnvProfile {
	return voiceEnvProfile{
		venvName:         voiceSttVenvDirName,
		roleLabel:        "本地语音识别环境（CPU 轻量版）",
		requirements:     []string{voiceSttRequirementsFile},
		probeScript:      voiceSttEnvProbeScript,
		estimateMB:       voiceSttEstimateMB,
		progressTargetMB: voiceSttProgressTargetMB,
	}
}

func voiceTtsProfile(primary *protocol.GPUInfo) voiceEnvProfile {
	plan := voiceplan.Select(primary)
	return voiceEnvProfile{
		venvName:         voiceTtsVenvDirName,
		roleLabel:        fmt.Sprintf("%s 本地语音合成环境", plan.Label),
		requirements:     []string{voiceTtsRequirementsFile},
		withTorch:        true,
		plan:             plan,
		probeScript:      voiceTtsEnvProbeScript,
		estimateMB:       plan.EstimateInstallMB,
		progressTargetMB: plan.ProgressTargetMB,
	}
}

// installRuntimeVoiceSttEnv installs the lightweight CPU speech-recognition environment.
func (m *Manager) installRuntimeVoiceSttEnv(ctx context.Context, st *bootstrapState, idx int, useMirror bool) error {
	rtDir, isoEnv := m.bootstrapRuntimeEnv()
	sidecarDir := runtimebin.ResolveVoiceSidecarDir(m.baseDir)
	if sidecarDir == "" {
		m.markBootstrapStep(st, idx, "skipped", 100, "当前目录未包含本地语音脚本，跳过", "")
		return nil
	}
	return m.installVoiceEnv(ctx, st, idx, rtDir, sidecarDir, isoEnv, useMirror, voiceSttProfile())
}

// installRuntimeVoiceTtsEnv installs the GPU-accelerated text-to-speech environment.
func (m *Manager) installRuntimeVoiceTtsEnv(ctx context.Context, st *bootstrapState, idx int, useMirror bool) error {
	rtDir, isoEnv := m.bootstrapRuntimeEnv()
	sidecarDir := runtimebin.ResolveVoiceSidecarDir(m.baseDir)
	if sidecarDir == "" {
		m.markBootstrapStep(st, idx, "skipped", 100, "当前目录未包含本地语音脚本，跳过", "")
		return nil
	}
	var primary *protocol.GPUInfo
	if m.detectPrimaryGPU != nil {
		primary = m.detectPrimaryGPU(ctx)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.installVoiceEnv(ctx, st, idx, rtDir, sidecarDir, isoEnv, useMirror, voiceTtsProfile(primary))
}

func (m *Manager) installVoiceEnv(
	ctx context.Context,
	st *bootstrapState,
	idx int,
	rtDir, sidecarDir string,
	isoEnv []string,
	useMirror bool,
	prof voiceEnvProfile,
) error {
	uvBin := findFirstExistingFile(uvBinCandidates(rtDir))
	if uvBin == "" {
		return errors.New("未找到便携 uv，无法创建本地语音环境")
	}
	runtimebin.PrunePortablePythonJunctions(rtDir)
	pyBin := findFirstExistingFile(pythonBinCandidates(rtDir))
	if pyBin == "" {
		return errors.New("未找到便携 Python 3.12，无法创建本地语音环境")
	}
	runtimebin.HealVoiceVenvPyvenvCfg(rtDir, m.baseDir, prof.venvName, pyBin)
	uvFixedEnv := withEnvVar(isoEnv, "UV_PYTHON_DOWNLOADS", "never")
	reqFiles := append([]string{voiceEnvBaseRequirementsFile}, prof.requirements...)
	for _, name := range reqFiles {
		reqFile := filepath.Join(sidecarDir, name)
		if info, err := os.Stat(reqFile); err != nil || info.IsDir() {
			return fmt.Errorf("缺少本地语音依赖清单 sidecars/voice/%s", name)
		}
	}

	// Check isolated .runtime/voice-venvs/ first, then fall back to healthy legacy sidecar venvs
	// so existing installations never re-download multi-GB PyTorch wheels on upgrade.
	existingPy, _ := runtimebin.FindVoiceVenvPython(rtDir, m.baseDir, prof.venvName)
	if existingPy != "" {
		ver, ok, err := m.probeRuntimeVersionWithTimeout(ctx, voiceEnvProbeTimeout, isoEnv, sidecarDir, existingPy, "-c", prof.probeScript)
		if err != nil {
			return err
		}
		if ok {
			m.markBootstrapStep(st, idx, "skipped", 100, fmt.Sprintf("已检测到%s %s，跳过", prof.roleLabel, ver), "")
			return nil
		}
	}

	if m.beforeVoiceEnvRepair != nil {
		m.beforeVoiceEnvRepair()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// All new installs and repairs land strictly under .runtime/voice-venvs/<venv> so app/ stays pure code.
	venvDir := runtimebin.VoiceVenvTargetDir(rtDir, prof.venvName)
	venvPy := findFirstExistingFile(runtimebin.VoiceVenvPythonInDir(venvDir))
	reuseVenv := false
	if venvPy != "" {
		_, ok, err := m.probeRuntimeVersionWithTimeout(ctx, voiceEnvHandshakeTimeout, isoEnv, sidecarDir, venvPy, "-c", "print('ok')")
		if err != nil {
			return err
		}
		reuseVenv = ok
	}
	if !reuseVenv {
		m.markBootstrapStep(st, idx, "running", 8, fmt.Sprintf("正在准备%s...", prof.roleLabel), "")
		if err := removeVoiceVenvWithRetry(venvDir); err != nil {
			return fmt.Errorf("清理旧语音虚拟环境失败: %w", err)
		}
		if err := os.MkdirAll(filepath.Dir(venvDir), 0o755); err != nil {
			return fmt.Errorf("创建语音虚拟环境根目录失败: %w", err)
		}
		venvOut, venvErr := m.runner.RunWithEnv(ctx, uvFixedEnv, sidecarDir, uvBin, "venv", "--python", pyBin, venvDir)
		if venvErr != nil && ctx.Err() == nil && isUntrustedMountPointError(venvErr, venvOut) {
			runtimebin.PrunePortablePythonJunctions(rtDir)
			if refreshedPy := findFirstExistingFile(pythonBinCandidates(rtDir)); refreshedPy != "" {
				pyBin = refreshedPy
			}
			_ = removeVoiceVenvWithRetry(venvDir)
			_ = os.MkdirAll(filepath.Dir(venvDir), 0o755)
			copyEnv := withEnvVar(uvFixedEnv, "UV_LINK_MODE", "copy")
			venvOut, venvErr = m.runner.RunWithEnv(ctx, copyEnv, sidecarDir, uvBin, "venv", "--python", pyBin, venvDir)
			if venvErr != nil && ctx.Err() == nil && isUntrustedMountPointError(venvErr, venvOut) {
				_ = removeVoiceVenvWithRetry(venvDir)
				_ = os.MkdirAll(filepath.Dir(venvDir), 0o755)
				venvOut, venvErr = m.runner.RunWithEnv(ctx, uvFixedEnv, sidecarDir, pyBin, "-m", "venv", "--without-pip", venvDir)
			}
		}
		if venvErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("创建语音虚拟环境失败: %w (%s)", venvErr, summarizeCmdOutput(venvOut))
		}
		venvPy = findFirstExistingFile(runtimebin.VoiceVenvPythonInDir(venvDir))
		if venvPy == "" {
			return fmt.Errorf("语音虚拟环境已创建，但未找到 %s Python 可执行文件", prof.venvName)
		}
	}

	cacheDir := filepath.Join(rtDir, "uv-cache")
	// uv-cache is shared by every runtime component; only count bytes added after this install
	// starts so pre-existing cache (e.g. a ~9 GB TTS cache) never inflates a lightweight STT install.
	cacheBaseline := dirsSizeBytes([]string{cacheDir})
	targetBytes := prof.progressTargetMB * 1024 * 1024
	interval := m.voiceEnvProgressInterval
	if interval <= 0 {
		interval = defaultVoiceEnvProgressInterval
	}
	stopProgress := make(chan struct{})
	progressDone := make(chan struct{})
	go monitorVoiceEnvProgress(ctx, prof, venvDir, cacheDir, cacheBaseline, targetBytes, interval, stopProgress, progressDone, func(pct int, detail string) {
		m.markBootstrapStep(st, idx, "running", pct, detail, "")
	})

	attempts := voiceInstallAttempts(prof, useMirror)
	var lastOut []byte
	var lastErr error
	for attemptIdx, src := range attempts {
		if ctx.Err() != nil {
			break
		}
		m.markBootstrapStep(st, idx, "running", 15, src.label, "")
		attemptEnv := uvFixedEnv
		if src.useProxy {
			probeHost := prof.plan.ProxyProbeHost
			if probeHost == "" {
				probeHost = "pypi.org"
			}
			attemptEnv = sysproxy.WithFallbackEnv(attemptEnv, probeHost, m.lookupSystemProxy)
		}
		args := []string{
			"pip", "install",
			"--python", venvPy,
			"--index-url", src.pypiIndex,
			"--index-strategy", "unsafe-best-match",
		}
		if prof.withTorch {
			args = append(args,
				"--extra-index-url", src.torchIndex,
				prof.plan.TorchSpec,
				prof.plan.TorchaudioSpec,
			)
		}
		for _, name := range reqFiles {
			args = append(args, "-r", filepath.Join(sidecarDir, name))
		}
		out, err := m.runner.RunWithEnv(ctx, attemptEnv, sidecarDir, uvBin, args...)
		if err != nil && ctx.Err() == nil && isUntrustedMountPointError(err, out) {
			runtimebin.PrunePortablePythonJunctions(rtDir)
			m.logger.Warn("voice env pip install hit untrusted mount point (os error 448), retrying with copy link mode", "role", prof.venvName)
			copyEnv := withEnvVar(attemptEnv, "UV_LINK_MODE", "copy")
			copyArgs := append(append([]string{}, args[:2]...), append([]string{"--link-mode", "copy"}, args[2:]...)...)
			out, err = m.runner.RunWithEnv(ctx, copyEnv, sidecarDir, uvBin, copyArgs...)
		}
		if err == nil {
			lastOut = out
			lastErr = nil
			break
		}
		if ctx.Err() != nil {
			break
		}
		lastOut = out
		lastErr = err
		if attemptIdx < len(attempts)-1 {
			m.logger.Warn("voice env install failed, retrying fallback source", "role", prof.venvName, "error", summarizeCmdOutput(out))
		}
	}
	close(stopProgress)
	<-progressDone
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if lastErr != nil {
		return fmt.Errorf("安装%s失败: %w (%s)", prof.roleLabel, lastErr, summarizeCmdOutput(lastOut))
	}

	m.markBootstrapStep(st, idx, "running", 96, fmt.Sprintf("正在校验%s...", prof.roleLabel), "")
	ver, ok, err := m.probeRuntimeVersionWithTimeout(ctx, voiceEnvProbeTimeout, isoEnv, sidecarDir, venvPy, "-c", prof.probeScript)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%s安装完成但校验失败", prof.roleLabel)
	}
	// Once the isolated venv is verified, always clean any stale legacy venv left under sidecars/voice/
	// (including debris left after an interrupted resume or a venv missing Scripts/python.exe).
	legacyDir := filepath.Join(sidecarDir, prof.venvName)
	if filepath.Clean(legacyDir) != filepath.Clean(venvDir) {
		if rmErr := removeVoiceVenvWithRetry(legacyDir); rmErr != nil {
			m.logger.Warn("failed to clean legacy voice venv after isolated install", "legacyDir", legacyDir, "error", rmErr)
		}
	}
	m.markBootstrapStep(st, idx, "done", 100, fmt.Sprintf("%s就绪 (%s)", prof.roleLabel, ver), "")
	return nil
}

type voiceInstallSource struct {
	torchIndex string
	pypiIndex  string
	useProxy   bool
	label      string
}

func voiceInstallAttempts(prof voiceEnvProfile, useMirror bool) []voiceInstallSource {
	var attempts []voiceInstallSource
	engineLabel := prof.roleLabel
	if useMirror {
		src := voiceInstallSource{
			pypiIndex: uvPyPIMirrorTsinghua,
			label:     fmt.Sprintf("正在通过国内加速源安装%s（首次约需数分钟，可中断后续传）...", engineLabel),
		}
		if prof.withTorch {
			src.torchIndex = prof.plan.MirrorIndexURL
			src.useProxy = prof.plan.MirrorIndexURL == prof.plan.OfficialIndexURL
			if prof.plan.MirrorIndexURL == prof.plan.OfficialIndexURL {
				src.label = fmt.Sprintf("正在通过官方源安装%s（首次约需数分钟，可中断后续传）...", engineLabel)
			}
		}
		attempts = append(attempts, src)
	}
	official := voiceInstallSource{
		torchIndex: prof.plan.OfficialIndexURL,
		pypiIndex:  uvPyPIOfficial,
		useProxy:   true,
		label:      fmt.Sprintf("正在通过官方源安装%s...", engineLabel),
	}
	if !prof.withTorch {
		official.torchIndex = ""
	}
	if len(attempts) == 0 || attempts[len(attempts)-1].torchIndex != official.torchIndex || attempts[len(attempts)-1].pypiIndex != official.pypiIndex {
		attempts = append(attempts, official)
	}
	return attempts
}

// monitorVoiceEnvProgress reports approximate install progress by sampling the role venv and the
// growth of the shared uv cache since install start against the hardware-specific target size.
// Absorbed bytes stay on disk, so an interrupted install resumes from the recorded size instead of
// restarting from zero.
func monitorVoiceEnvProgress(
	ctx context.Context,
	prof voiceEnvProfile,
	venvDir, cacheDir string,
	cacheBaseline, targetBytes int64,
	interval time.Duration,
	stop <-chan struct{},
	done chan<- struct{},
	onUpdate func(pct int, detail string),
) {
	defer close(done)
	if interval <= 0 {
		interval = defaultVoiceEnvProgressInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		venvBytes := dirsSizeBytes([]string{venvDir})
		cacheGrowth := dirsSizeBytes([]string{cacheDir}) - cacheBaseline
		if cacheGrowth < 0 {
			cacheGrowth = 0
		}
		pct, detail := voiceEnvProgressSnapshot(prof, venvBytes, cacheGrowth, targetBytes)
		if onUpdate != nil {
			onUpdate(pct, detail)
		}
	}
}

// voiceEnvProgressSnapshot computes the percent and user-facing detail for one progress sample.
func voiceEnvProgressSnapshot(prof voiceEnvProfile, venvBytes, cacheGrowthBytes, targetBytes int64) (int, string) {
	pct := 15
	if targetBytes > 0 {
		written := max(int64(0), venvBytes) + max(int64(0), cacheGrowthBytes)
		pct += int(min(int64(80), written*80/targetBytes))
	}
	detail := fmt.Sprintf("%s（已写入 %s", prof.roleLabel, formatBytesSize(max(int64(0), venvBytes)))
	if cacheGrowthBytes > 0 {
		detail += fmt.Sprintf("，另下载缓存 %s", formatBytesSize(cacheGrowthBytes))
	}
	detail += fmt.Sprintf(" / 预计约 %s，可中断后续传）", formatMBytes(prof.estimateMB))
	return pct, detail
}

func removeVoiceVenvWithRetry(venvDir string) error {
	if _, err := os.Stat(venvDir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var lastErr error
	for attempt := 0; attempt < voiceVenvRemoveAttempts; attempt++ {
		if err := os.RemoveAll(venvDir); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if attempt < voiceVenvRemoveAttempts-1 {
			time.Sleep(voiceVenvRemoveBackoff * time.Duration(attempt+1))
		}
	}
	return lastErr
}

func dirsSizeBytes(dirs []string) int64 {
	var total int64
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d == nil || d.IsDir() {
				return nil
			}
			if info, infoErr := d.Info(); infoErr == nil {
				total += info.Size()
			}
			return nil
		})
	}
	return total
}

func formatBytesSize(bytes int64) string {
	mb := float64(bytes) / (1024 * 1024)
	if mb >= 1024 {
		return fmt.Sprintf("%.1f GB", mb/1024)
	}
	return fmt.Sprintf("%.0f MB", mb)
}

func formatMBytes(mb int64) string {
	if mb >= 1000 {
		return fmt.Sprintf("%.1f GB", float64(mb)/1000)
	}
	return fmt.Sprintf("%d MB", mb)
}
