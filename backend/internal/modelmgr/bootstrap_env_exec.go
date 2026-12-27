package modelmgr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"muxiaokui-companion/internal/redact"
	"muxiaokui-companion/internal/runtimebin"
	"muxiaokui-companion/internal/sysproxy"
)

func (m *Manager) bootstrapIsolatedDSH(ctx context.Context, st *bootstrapState, idx int, rtDir string, isoEnv []string, useMirror, repairExisting bool) error {
	nodeBin := findFirstExistingFile(nodeBinCandidates(rtDir))
	if nodeBin == "" {
		return errors.New("未找到便携 Node.js，无法安装隔离 DSH")
	}
	npmCLI := findFirstExistingFile(npmCLICandidates(rtDir))
	if npmCLI == "" {
		return errors.New("便携 Node.js 缺少内置 npm-cli.js")
	}
	dshDir := filepath.Join(rtDir, "dsh")
	// Stop any running isolated DSH process before removing or reinstalling ./.runtime/dsh.
	if m.beforeDSHRepair != nil {
		m.beforeDSHRepair()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if repairExisting {
		if err := os.RemoveAll(dshDir); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("清理旧版隔离 DSH 目录失败: %w", err)
		}
	}
	if err := os.MkdirAll(dshDir, 0o755); err != nil {
		return fmt.Errorf("创建隔离 DSH 目录失败: %w", err)
	}

	registries := []string{""}
	if useMirror {
		registries = []string{npmMirrorRegistry, ""}
	}

	var lastOut []byte
	var lastErr error
	for attempt, reg := range registries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		detail := "正在向 ./.runtime/dsh 安装隔离版 DSH..."
		if reg != "" {
			detail = "正在通过国内镜像安装隔离版 DSH..."
		} else if attempt > 0 {
			detail = "镜像异常，正在回落官方源安装 DSH..."
		}
		m.markBootstrapStep(st, idx, "running", 25+attempt*25, detail, "")

		args := []string{
			npmCLI,
			"install",
			"--prefix", dshDir,
			"--no-audit",
			"--no-fund",
			"--prefer-offline",
			"--progress=false",
			"--loglevel=error",
		}
		attemptEnv := isoEnv
		if reg != "" {
			args = append(args, "--registry="+reg)
			attemptEnv = withEnvVar(isoEnv, "npm_config_registry", reg)
		} else {
			attemptEnv = sysproxy.WithFallbackEnv(attemptEnv, "registry.npmjs.org", m.lookupSystemProxy)
		}
		args = append(args, pinnedDSHPackage)

		out, err := m.runner.RunWithEnv(ctx, attemptEnv, dshDir, nodeBin, args...)
		if err == nil {
			lastOut = out
			lastErr = nil
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		lastOut = out
		lastErr = err
		if attempt < len(registries)-1 {
			m.logger.Warn("dsh mirror install failed, retrying fallback registry", "error", summarizeCmdOutput(out))
			_ = os.RemoveAll(dshDir)
			_ = os.MkdirAll(dshDir, 0o755)
		}
	}
	if lastErr != nil {
		return fmt.Errorf("隔离安装 DSH 失败: %w (%s)", lastErr, summarizeCmdOutput(lastOut))
	}
	if runtimebin.FindDSHEntryScript(rtDir) == "" && runtimebin.FindDSHBin(rtDir) == "" {
		return errors.New("DSH 安装命令已结束，但未找到 ./.runtime/dsh 可执行入口")
	}
	m.markBootstrapStep(st, idx, "running", 60, "DSH 核心包安装完成", "")
	return nil
}

func (m *Manager) bootstrapIsolatedPython(ctx context.Context, st *bootstrapState, idx int, rtDir string, isoEnv []string, useMirror, repairExisting bool) error {
	uvBin := findFirstExistingFile(uvBinCandidates(rtDir))
	if uvBin == "" {
		return errors.New("未找到便携 uv，无法安装隔离 Python 3.12")
	}
	pyDir := filepath.Join(rtDir, "python")
	if repairExisting {
		_ = os.RemoveAll(pyDir)
	}
	if err := os.MkdirAll(pyDir, 0o755); err != nil {
		return fmt.Errorf("创建便携 Python 目录失败: %w", err)
	}
	runtimebin.PrunePortablePythonJunctions(rtDir)

	mirrors := []string{""}
	if useMirror {
		mirrors = []string{uvPythonMirrorNPMMirror, uvPythonMirrorNJU, ""}
	}

	var lastOut []byte
	var lastErr error
	for attempt, mirrorURL := range mirrors {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		detail := "正在通过便携 uv 下载并安装 Python 3.12..."
		if mirrorURL != "" && attempt == 0 {
			detail = "正在通过国内镜像下载并安装 Python 3.12..."
		} else if attempt > 0 {
			detail = "正在切换备用源下载并安装 Python 3.12..."
		}
		m.markBootstrapStep(st, idx, "running", 25+attempt*20, detail, "")

		attemptEnv := isoEnv
		if mirrorURL != "" {
			attemptEnv = withEnvVar(attemptEnv, "UV_PYTHON_INSTALL_MIRROR", mirrorURL)
			attemptEnv = withEnvVar(attemptEnv, "UV_INDEX_URL", uvPyPIMirrorTsinghua)
		} else {
			attemptEnv = sysproxy.WithFallbackEnv(attemptEnv, "github.com", m.lookupSystemProxy)
		}

		out, err := m.runner.RunWithEnv(
			ctx,
			attemptEnv,
			rtDir,
			uvBin,
			"python",
			"install",
			pinnedPythonVersion,
			"--install-dir", pyDir,
		)
		runtimebin.PrunePortablePythonJunctions(rtDir)
		if err != nil && ctx.Err() == nil && isUntrustedMountPointError(err, out) {
			if salvagedPy := findFirstExistingFile(pythonBinCandidates(rtDir)); salvagedPy != "" {
				ver, ok, probeErr := m.probeRuntimeVersion(ctx, attemptEnv, rtDir, salvagedPy, "-c", "import sys; assert sys.version_info[:2] >= (3, 12); print(sys.version.split()[0])")
				if probeErr == nil && ok {
					m.logger.Info("salvaged physical portable python after uv junction error 448", "python", salvagedPy, "version", ver)
					err = nil
				}
			}
		}
		if err == nil {
			lastOut = out
			lastErr = nil
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		lastOut = out
		lastErr = err
		if attempt < len(mirrors)-1 {
			m.logger.Warn("uv python mirror install failed, trying next source", "error", summarizeCmdOutput(out))
			_ = os.RemoveAll(pyDir)
			_ = os.MkdirAll(pyDir, 0o755)
		}
	}
	if lastErr != nil {
		return fmt.Errorf("隔离安装 Python 3.12 失败: %w (%s)", lastErr, summarizeCmdOutput(lastOut))
	}
	if findFirstExistingFile(pythonBinCandidates(rtDir)) == "" {
		return errors.New("uv python install 已结束，但未在 ./.runtime/python 检测到可执行文件")
	}
	m.markBootstrapStep(st, idx, "done", 100, "Python 3.12 隔离安装完成", "")
	return nil
}

func buildIsolatedBootstrapEnv(absRuntime, absDshHome string) []string {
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

	env := make([]string, 0, 14)
	for _, kv := range os.Environ() {
		upper := strings.ToUpper(kv)
		if strings.HasPrefix(upper, "SYSTEMROOT=") ||
			strings.HasPrefix(upper, "COMSPEC=") ||
			strings.HasPrefix(upper, "TEMP=") ||
			strings.HasPrefix(upper, "TMP=") ||
			strings.HasPrefix(upper, "HTTP_PROXY=") ||
			strings.HasPrefix(upper, "HTTPS_PROXY=") ||
			strings.HasPrefix(upper, "NO_PROXY=") {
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
		"UV_PYTHON_INSTALL_DIR="+filepath.Join(absRuntime, "python"),
		"UV_CACHE_DIR="+filepath.Join(absRuntime, "uv-cache"),
		"npm_config_cache="+filepath.Join(absRuntime, "npm-cache"),
		"npm_config_prefix="+filepath.Join(absRuntime, "dsh"),
		"XDG_CACHE_HOME="+filepath.Join(absRuntime, "xdg-cache"),
		"XDG_DATA_HOME="+filepath.Join(absRuntime, "xdg-data"),
	)
	if runtime.GOOS == "windows" {
		// Provide project-isolated APPDATA/LOCALAPPDATA so native npm postinstall tools (e.g. koffi/cnoke)
		// resolve a writable cache dir without ever touching host user AppData.
		env = append(env,
			"USERPROFILE="+absDshHome,
			"APPDATA="+filepath.Join(absRuntime, "appdata"),
			"LOCALAPPDATA="+filepath.Join(absRuntime, "localappdata"),
			"PATHEXT=.COM;.EXE;.BAT;.CMD",
		)
	}
	return env
}

func withEnvVar(base []string, key, value string) []string {
	prefix := strings.ToUpper(key) + "="
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if strings.HasPrefix(strings.ToUpper(kv), prefix) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, key+"="+value)
}

func nodeBinCandidates(rtDir string) []string {
	return []string{
		filepath.Join(rtDir, "node", "node.exe"),
		filepath.Join(rtDir, "node", "bin", "node"),
	}
}

func npmCLICandidates(rtDir string) []string {
	return []string{
		filepath.Join(rtDir, "node", "node_modules", "npm", "bin", "npm-cli.js"),
		filepath.Join(rtDir, "node", "lib", "node_modules", "npm", "bin", "npm-cli.js"),
	}
}

func uvBinCandidates(rtDir string) []string {
	return []string{
		filepath.Join(rtDir, "uv", "uv.exe"),
		filepath.Join(rtDir, "uv", "uv"),
	}
}

func pythonBinCandidates(rtDir string) []string {
	return runtimebin.PortablePythonCandidates(rtDir)
}

func isUntrustedMountPointError(err error, out []byte) bool {
	combined := strings.ToLower(string(out))
	if err != nil {
		combined += "\n" + strings.ToLower(err.Error())
	}
	return strings.Contains(combined, "os error 448") ||
		strings.Contains(combined, "error 448") ||
		strings.Contains(combined, "untrusted mount point") ||
		strings.Contains(combined, "不受信任的装入点")
}

func ffmpegBinCandidates(rtDir string) []string {
	return []string{
		filepath.Join(rtDir, "bin", "ffmpeg.exe"),
		filepath.Join(rtDir, "bin", "ffmpeg"),
	}
}

func llamaBinCandidates(rtDir string) []string {
	return []string{
		filepath.Join(rtDir, "llama", "llama-server.exe"),
		filepath.Join(rtDir, "llama", "llama-server"),
	}
}

func findFirstExistingFile(candidates []string) string {
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func fileMatchesSHA256(path, expectedHex string) bool {
	want := strings.ToLower(strings.TrimSpace(expectedHex))
	if want == "" {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) == want
}

func sanitizeErrorString(s string) string {
	return redact.Text(s)
}

func summarizeCmdOutput(out []byte) string {
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" {
		return "no output"
	}
	lines := strings.Split(trimmed, "\n")
	chosen := ""
	fallback := ""
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if fallback == "" {
			fallback = line
		}
		lower := strings.ToLower(line)
		if lower == "npm error" ||
			lower == "npm err!" ||
			strings.Contains(lower, "a complete log of this run can be found in:") ||
			strings.HasPrefix(lower, "npm notice") ||
			strings.HasPrefix(lower, "npm warn cleanup") {
			continue
		}
		chosen = line
		break
	}
	if chosen == "" {
		chosen = fallback
	}
	if chosen == "" {
		return "no output"
	}
	sanitized := sanitizeErrorString(chosen)
	runes := []rune(sanitized)
	if len(runes) > maxCmdSummaryRunes {
		return string(runes[:maxCmdSummaryRunes]) + "..."
	}
	return sanitized
}
