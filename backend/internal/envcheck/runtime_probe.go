package envcheck

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/runtimebin"
)

func (d *Detector) getIsolatedRuntimes(ctx context.Context, absRuntime, absDshHome string, forceRefresh bool) ([]protocol.RuntimeComponent, []string, error) {
	return d.rt.GetOrProbe(ctx, forceRefresh, func(probeCtx context.Context) ([]protocol.RuntimeComponent, []string, error) {
		return d.probeIsolatedRuntimes(probeCtx, absRuntime, absDshHome)
	})
}

func (d *Detector) probeIsolatedRuntimes(ctx context.Context, absRuntime, absDshHome string) ([]protocol.RuntimeComponent, []string, error) {
	voiceBaseDir := d.baseDir
	if voiceBaseDir == "" {
		voiceBaseDir = filepath.Dir(absRuntime)
	}
	if absBase, err := filepath.Abs(voiceBaseDir); err == nil {
		voiceBaseDir = absBase
	}
	voiceSttCands, voiceSttSidecarPresent := findVoiceSidecarVenvCandidates(absRuntime, voiceBaseDir, voiceSttVenvName)
	voiceTtsCands, voiceTtsSidecarPresent := findVoiceSidecarVenvCandidates(absRuntime, voiceBaseDir, voiceTtsVenvName)

	specs := []struct {
		id           string
		name         string
		candidates   []string
		versionArgs  []string
		requiredFor  string
		staticAsset  bool
		assetVersion string
		minAssetSize int64
		sizeHintMB   int64
		probeTimeout time.Duration
	}{
		{
			id:          protocol.RuntimeIDNode,
			name:        "Node.js（便携隔离版）",
			candidates:  []string{filepath.Join(absRuntime, "node", "node.exe"), filepath.Join(absRuntime, "node", "bin", "node")},
			versionArgs: []string{"-v"},
			requiredFor: "DSH 大脑运行时",
		},
		{
			id:          protocol.RuntimeIDDSH,
			name:        "DSH（项目隔离版）",
			candidates:  []string{filepath.Join(absRuntime, "dsh", "node_modules", ".bin", "dsh.cmd"), filepath.Join(absRuntime, "dsh", "node_modules", ".bin", "dsh")},
			versionArgs: []string{"--version"},
			requiredFor: "大脑对话与记忆",
		},
		{
			id:          protocol.RuntimeIDUV,
			name:        "uv（便携包管理器）",
			candidates:  []string{filepath.Join(absRuntime, "uv", "uv.exe"), filepath.Join(absRuntime, "uv", "uv")},
			versionArgs: []string{"--version"},
			requiredFor: "隔离管理本地 Python Sidecar",
		},
		{
			id:          protocol.RuntimeIDPython,
			name:        "Python 3.12（便携隔离版）",
			candidates:  findPortablePythonCandidates(absRuntime),
			versionArgs: []string{"--version"},
			requiredFor: "本地 TTS / 口型推理",
		},
		{
			id:          protocol.RuntimeIDFFmpeg,
			name:        "FFmpeg（便携版）",
			candidates:  []string{filepath.Join(absRuntime, "bin", "ffmpeg.exe"), filepath.Join(absRuntime, "bin", "ffmpeg")},
			versionArgs: []string{"-version"},
			requiredFor: "音频与参考视频预处理",
		},
		{
			id:          protocol.RuntimeIDLlama,
			name:        "llama.cpp（跨卡便携版）",
			candidates:  []string{filepath.Join(absRuntime, "llama", "llama-server.exe"), filepath.Join(absRuntime, "llama", "llama-server")},
			versionArgs: []string{"--version"},
			requiredFor: "本地 Qwen 大模型推理（Vulkan 跨 A/N 卡）",
		},
		{
			id:           protocol.RuntimeIDSmartTurn,
			name:         "Smart Turn v3.2（内置语义轮次）",
			candidates:   []string{filepath.Join(absRuntime, filepath.FromSlash(protocol.SmartTurnModelRelPath))},
			requiredFor:  "桌面端连续开麦语义停顿判断（纯 CPU · 0 显存）",
			staticAsset:  true,
			assetVersion: "v3.2-cpu",
			minAssetSize: protocol.SmartTurnModelSizeBytes,
		},
		{
			id:           protocol.RuntimeIDVoiceSttEnv,
			name:         "本地语音识别环境（CPU 轻量版）",
			candidates:   voiceSttCands,
			versionArgs:  []string{"-c", voiceSttEnvProbeScript},
			requiredFor:  "本机语音识别与语音通话（不依赖显卡）",
			sizeHintMB:   voiceSttEnvSizeHintMB,
			probeTimeout: 25 * time.Second,
		},
		{
			id:           protocol.RuntimeIDVoiceTtsEnv,
			name:         "本地语音合成环境（GPU 加速版）",
			candidates:   voiceTtsCands,
			versionArgs:  []string{"-c", voiceTtsEnvProbeScript},
			requiredFor:  "本机语音播报与配音合成（GPU 加速）",
			probeTimeout: 25 * time.Second,
		},
	}

	isolatedEnv := buildIsolatedEnv(absRuntime, absDshHome)
	portableNodeBin := runtimebin.FindPortableNodeBin(absRuntime)
	out := make([]protocol.RuntimeComponent, len(specs))
	probeWarnings := make([]string, len(specs))
	var wg sync.WaitGroup
	for idx, sp := range specs {
		comp := protocol.RuntimeComponent{
			ID:          sp.id,
			Name:        sp.name,
			Isolated:    true,
			RequiredFor: sp.requiredFor,
			SizeHintMB:  sp.sizeHintMB,
		}
		var foundPath string
		probeBin := ""
		probeArgs := sp.versionArgs
		if sp.id == protocol.RuntimeIDDSH {
			// Prefer invoking @deepseek-ai/dsh JS entry via portable node.exe directly so Windows paths
			// containing cmd.exe metacharacters (such as '&') never break npm-generated dsh.cmd wrappers.
			if entryScript := runtimebin.FindDSHEntryScript(absRuntime); entryScript != "" && portableNodeBin != "" {
				foundPath = entryScript
				probeBin = portableNodeBin
				probeArgs = append([]string{entryScript}, sp.versionArgs...)
			}
		}
		if foundPath == "" {
			for _, cand := range sp.candidates {
				if info, err := os.Stat(cand); err == nil && !info.IsDir() {
					foundPath = cand
					probeBin = cand
					break
				}
			}
		}
		if (sp.id == protocol.RuntimeIDVoiceSttEnv && !voiceSttSidecarPresent) ||
			(sp.id == protocol.RuntimeIDVoiceTtsEnv && !voiceTtsSidecarPresent) {
			if foundPath != "" {
				comp.Path = foundPath
			} else if len(sp.candidates) > 0 {
				comp.Path = sp.candidates[0]
			}
			probeWarnings[idx] = voiceEnvWarnings(false)[0]
			out[idx] = comp
			continue
		}
		if foundPath == "" {
			if len(sp.candidates) > 0 {
				comp.Path = sp.candidates[0]
			}
			out[idx] = comp
			continue
		}

		comp.Path = foundPath
		if sp.staticAsset {
			if info, statErr := os.Stat(foundPath); statErr == nil && !info.IsDir() && info.Size() == sp.minAssetSize {
				comp.Version = sp.assetVersion
				comp.Ready = true
			} else {
				comp.Corrupted = true
				probeWarnings[idx] = "内置组件 " + sp.name + " 文件不完整，请执行一键补齐自动修复"
			}
			out[idx] = comp
			continue
		}
		out[idx] = comp

		wg.Add(1)
		go func(i int, compID, compName, bin string, args []string, timeout time.Duration) {
			defer wg.Done()
			version, ok := d.readBinaryVersion(ctx, isolatedEnv, bin, args, timeout)
			if !ok {
				if ctx.Err() == nil {
					out[i].Corrupted = true
					probeWarnings[i] = "便携组件 " + compName + " 文件存在但执行校验失败（可能损坏或缺少依赖）"
				}
				return
			}
			out[i].Version = version
			if compID == protocol.RuntimeIDNode && !protocol.MeetsMinNodeVersion(version) {
				out[i].Ready = false
				probeWarnings[i] = protocol.FormatNodeVersionHint(version)
				return
			}
			if compID == protocol.RuntimeIDDSH {
				missing := missingCompanionProfileArtifacts(absDshHome)
				if len(missing) > 0 {
					out[i].Ready = false
					probeWarnings[i] = "DSH 伴侣环境尚未初始化完成（缺少 " + strings.Join(missing, "、") + "），请点击一键补齐自动装齐 2 个核心插件"
					return
				}
			}
			out[i].Ready = true
		}(idx, sp.id, sp.name, probeBin, probeArgs, sp.probeTimeout)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	var warnings []string
	for _, w := range probeWarnings {
		if w != "" {
			warnings = append(warnings, w)
		}
	}
	return out, warnings, nil
}

// buildIsolatedEnv strips host global PATH and user home variables so portable tools
// only resolve binaries from ./.runtime and never touch host ~/.dsh or user Python site-packages.
func buildIsolatedEnv(absRuntime, absDshHome string) []string {
	pathParts := []string{
		filepath.Join(absRuntime, "node"),
		filepath.Join(absRuntime, "node", "bin"),
		filepath.Join(absRuntime, "uv"),
		filepath.Join(absRuntime, "bin"),
	}
	if runtime.GOOS == "windows" {
		sysRoot := os.Getenv("SystemRoot")
		if sysRoot == "" {
			sysRoot = `C:\Windows`
		}
		pathParts = append(pathParts, filepath.Join(sysRoot, "System32"))
	} else {
		pathParts = append(pathParts, "/usr/bin", "/bin")
	}

	env := make([]string, 0, 12)
	for _, kv := range os.Environ() {
		upper := strings.ToUpper(kv)
		if strings.HasPrefix(upper, "SYSTEMROOT=") ||
			strings.HasPrefix(upper, "COMSPEC=") ||
			strings.HasPrefix(upper, "TEMP=") ||
			strings.HasPrefix(upper, "TMP=") {
			env = append(env, kv)
		}
	}
	env = append(env,
		"PATH="+strings.Join(pathParts, string(os.PathListSeparator)),
		"DSH_HOME="+absDshHome,
		"HOME="+absDshHome,
		"PYTHONNOUSERSITE=1",
		"PYTHONUTF8=1",
		"PYTHONPYCACHEPREFIX="+filepath.Join(absRuntime, "pycache"),
		"HF_HUB_OFFLINE=1",
		"TRANSFORMERS_OFFLINE=1",
		"HF_HOME="+filepath.Join(absRuntime, "hf-cache"),
		"TORCH_HOME="+filepath.Join(absRuntime, "torch-cache"),
		"XDG_CACHE_HOME="+filepath.Join(absRuntime, "xdg-cache"),
		"UV_PYTHON_INSTALL_DIR="+filepath.Join(absRuntime, "python"),
		"UV_CACHE_DIR="+filepath.Join(absRuntime, "uv-cache"),
	)
	if runtime.GOOS == "windows" {
		env = append(env,
			"USERPROFILE="+absDshHome,
			"APPDATA="+filepath.Join(absRuntime, "appdata"),
			"LOCALAPPDATA="+filepath.Join(absRuntime, "localappdata"),
			"PATHEXT=.COM;.EXE;.BAT;.CMD",
		)
	}
	return env
}

func missingCompanionProfileArtifacts(absDshHome string) []string {
	profileDir := filepath.Join(absDshHome, "profiles", protocol.DSHCompanionProfileName)
	var missing []string
	if info, err := os.Stat(filepath.Join(profileDir, "package.json")); err != nil || info.IsDir() {
		missing = append(missing, "companion profile")
		return missing
	}
	if info, err := os.Stat(filepath.Join(profileDir, "cordis.patch.yml")); err != nil || info.IsDir() {
		missing = append(missing, "cordis.patch.yml")
	}
	if _, err := os.Stat(filepath.Join(profileDir, "compatibility.json")); err == nil {
		missing = append(missing, "清理非合规 compatibility.json")
	}
	for _, spec := range protocol.DefaultDSHPlugins() {
		pkgPath := filepath.Join(profileDir, "node_modules", filepath.FromSlash(spec.Package), "package.json")
		if info, err := os.Stat(pkgPath); err != nil || info.IsDir() {
			missing = append(missing, spec.Package)
		}
	}
	return missing
}

func findPortablePythonCandidates(absRuntime string) []string {
	cands := []string{
		filepath.Join(absRuntime, "python", "python.exe"),
		filepath.Join(absRuntime, "python", "bin", "python3"),
	}
	if matches, err := filepath.Glob(filepath.Join(absRuntime, "python", "*", "python.exe")); err == nil {
		cands = append(cands, matches...)
	}
	if matches, err := filepath.Glob(filepath.Join(absRuntime, "python", "*", "bin", "python3")); err == nil {
		cands = append(cands, matches...)
	}
	return cands
}

func (d *Detector) readBinaryVersion(ctx context.Context, isolatedEnv []string, binPath string, args []string, timeout time.Duration) (string, bool) {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	vCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := d.runner.RunWithEnv(vCtx, isolatedEnv, binPath, args...)
	if err != nil {
		return "", false
	}
	for _, rawLine := range strings.Split(string(out), "\n") {
		line := strings.TrimSpace(rawLine)
		if line != "" {
			return line, true
		}
	}
	return "", true
}
