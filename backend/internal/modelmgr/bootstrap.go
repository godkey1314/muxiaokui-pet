package modelmgr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/runtimebin"
)

const (
	pinnedDSHPackage        = "@deepseek-ai/dsh@0.3.0-rc.3"
	pinnedPythonVersion     = "3.12"
	npmMirrorRegistry       = "https://registry.npmmirror.com"
	uvPythonMirrorNPMMirror = "https://registry.npmmirror.com/-/binary/python-build-standalone"
	uvPythonMirrorNJU       = "https://mirrors.nju.edu.cn/github-release/astral-sh/python-build-standalone"
	uvPyPIMirrorTsinghua    = "https://pypi.tuna.tsinghua.edu.cn/simple"
	uvPyPIOfficial          = "https://pypi.org/simple"
	bootstrapCmdWaitDelay   = 5 * time.Second
	bootstrapMaxOutputBytes = 16 * 1024
	bootstrapProbeTimeout   = 4 * time.Second
	maxCmdSummaryRunes      = 180
)

// ErrInvalidBootstrapScope indicates an unsupported runtime bootstrap scope value.
var ErrInvalidBootstrapScope = errors.New("invalid bootstrap scope")

// CommandRunner abstracts subprocess execution for isolated DSH/Python bootstrap steps so tests
// can verify exact arguments and stripped environment variables without network installs.
type CommandRunner interface {
	RunWithEnv(ctx context.Context, env []string, dir, name string, args ...string) ([]byte, error)
}

type cappedTailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func newCappedTailBuffer(maxBytes int) *cappedTailBuffer {
	return &cappedTailBuffer{max: maxBytes}
}

func (b *cappedTailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if n == 0 {
		return 0, nil
	}
	if n >= b.max {
		b.buf = append(b.buf[:0], p[n-b.max:]...)
		return n, nil
	}
	if len(b.buf)+n > b.max {
		drop := len(b.buf) + n - b.max
		copy(b.buf, b.buf[drop:])
		b.buf = b.buf[:len(b.buf)-drop]
	}
	b.buf = append(b.buf, p...)
	return n, nil
}

func (b *cappedTailBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]byte, len(b.buf))
	copy(out, b.buf)
	return out
}

type execCommandRunner struct{}

func (execCommandRunner) RunWithEnv(ctx context.Context, env []string, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	// Prevent Windows grandchild processes holding inherited stdio pipes from hanging cancel/shutdown forever.
	cmd.WaitDelay = bootstrapCmdWaitDelay
	buf := newCappedTailBuffer(bootstrapMaxOutputBytes)
	cmd.Stdout = buf
	cmd.Stderr = buf
	err := cmd.Run()
	return buf.Bytes(), err
}

// installRuntimeComponent dispatches one runtime component install step by component ID.
func (m *Manager) installRuntimeComponent(ctx context.Context, st *bootstrapState, idx int, id string, useMirror bool) error {
	switch id {
	case protocol.RuntimeIDNode:
		return m.installRuntimeNode(ctx, st, idx, useMirror)
	case protocol.RuntimeIDDSH:
		return m.installRuntimeDSH(ctx, st, idx, useMirror)
	case protocol.RuntimeIDUV:
		return m.installRuntimeUV(ctx, st, idx, useMirror)
	case protocol.RuntimeIDPython:
		return m.installRuntimePython(ctx, st, idx, useMirror)
	case protocol.RuntimeIDFFmpeg:
		return m.installRuntimeFFmpeg(ctx, st, idx, useMirror)
	case protocol.RuntimeIDLlama:
		return m.installRuntimeLlama(ctx, st, idx, useMirror)
	case protocol.RuntimeIDSmartTurn:
		return m.installRuntimeSmartTurn(ctx, st, idx, useMirror)
	case protocol.RuntimeIDVoiceSttEnv:
		return m.installRuntimeVoiceSttEnv(ctx, st, idx, useMirror)
	case protocol.RuntimeIDVoiceTtsEnv:
		return m.installRuntimeVoiceTtsEnv(ctx, st, idx, useMirror)
	default:
		return fmt.Errorf("%w: %s", ErrUnknownItem, id)
	}
}

func (m *Manager) bootstrapRuntimeEnv() (string, []string) {
	rtDir := m.RuntimeDir()
	dshHome := m.DSHHome()
	_ = os.MkdirAll(filepath.Join(rtDir, "appdata"), 0o755)
	_ = os.MkdirAll(filepath.Join(rtDir, "localappdata"), 0o755)
	_ = os.MkdirAll(dshHome, 0o755)
	return rtDir, buildIsolatedBootstrapEnv(rtDir, dshHome)
}

func (m *Manager) installRuntimeNode(ctx context.Context, st *bootstrapState, idx int, useMirror bool) error {
	rtDir, isoEnv := m.bootstrapRuntimeEnv()
	if nodeBin := findFirstExistingFile(nodeBinCandidates(rtDir)); nodeBin != "" && findFirstExistingFile(npmCLICandidates(rtDir)) != "" {
		ver, ok, err := m.probeRuntimeVersion(ctx, isoEnv, rtDir, nodeBin, "-v")
		if err != nil {
			return err
		}
		if ok && protocol.MeetsMinNodeVersion(ver) {
			m.markBootstrapStep(st, idx, "skipped", 100, "已检测到便携 Node.js "+ver+"，跳过", "")
			return nil
		}
		if ok {
			m.markBootstrapStep(st, idx, "running", 2, fmt.Sprintf("检测到旧版便携 Node.js（%s < %s），正在自动升级至 v24.24.0...", ver, protocol.MinPortableNodeText), "")
			if m.beforeNodeUpgrade != nil {
				m.beforeNodeUpgrade()
			}
		}
	}
	return m.bootstrapZipCatalogItem(ctx, st, idx, protocol.RuntimeIDNode, rtDir, useMirror)
}

func (m *Manager) installRuntimeDSH(ctx context.Context, st *bootstrapState, idx int, useMirror bool) error {
	rtDir, isoEnv := m.bootstrapRuntimeEnv()
	nodeBin := runtimebin.FindPortableNodeBin(rtDir)
	dshEntry := runtimebin.FindDSHEntryScript(rtDir)
	dshBin := runtimebin.FindDSHBin(rtDir)
	dshPresent := dshEntry != "" || dshBin != ""
	dshBinReady := false
	if nodeBin != "" && dshEntry != "" {
		// Invoke JS entry directly with portable node.exe to bypass Windows cmd.exe '&' parsing bugs in dsh.cmd.
		ok, err := m.probeRuntimeReady(ctx, isoEnv, rtDir, nodeBin, dshEntry, "--version")
		if err != nil {
			return err
		}
		dshBinReady = ok
	} else if dshBin != "" {
		ok, err := m.probeRuntimeReady(ctx, isoEnv, rtDir, dshBin, "--version")
		if err != nil {
			return err
		}
		dshBinReady = ok
	}
	profileReady := m.checkDSHProfileReady == nil || m.checkDSHProfileReady()
	if dshBinReady && profileReady {
		if m.afterDSHBootstrap != nil {
			if err := m.afterDSHBootstrap(ctx, useMirror, func(pct int, detail string) {
				m.markBootstrapStep(st, idx, "running", pct, detail, "")
			}); err != nil {
				return err
			}
		}
		m.markBootstrapStep(st, idx, "skipped", 100, "已检测到隔离 DSH 与伴侣插件栈，跳过", "")
		return nil
	}
	if !dshBinReady {
		if err := m.bootstrapIsolatedDSH(ctx, st, idx, rtDir, isoEnv, useMirror, dshPresent); err != nil {
			return err
		}
	}
	if m.afterDSHBootstrap != nil {
		m.markBootstrapStep(st, idx, "running", 65, "正在初始化伴侣配置并预装 2 个核心插件...", "")
		if err := m.afterDSHBootstrap(ctx, useMirror, func(pct int, detail string) {
			scaled := 65 + (pct*35)/100
			if scaled > 99 {
				scaled = 99
			}
			m.markBootstrapStep(st, idx, "running", scaled, detail, "")
		}); err != nil {
			return err
		}
	}
	m.markBootstrapStep(st, idx, "done", 100, "DSH 与 2 个核心插件就绪", "")
	return nil
}

func (m *Manager) installRuntimeUV(ctx context.Context, st *bootstrapState, idx int, useMirror bool) error {
	rtDir, isoEnv := m.bootstrapRuntimeEnv()
	if uvBin := findFirstExistingFile(uvBinCandidates(rtDir)); uvBin != "" {
		ok, err := m.probeRuntimeReady(ctx, isoEnv, rtDir, uvBin, "--version")
		if err != nil {
			return err
		}
		if ok {
			m.markBootstrapStep(st, idx, "skipped", 100, "已检测到便携 uv，跳过", "")
			return nil
		}
	}
	return m.bootstrapZipCatalogItem(ctx, st, idx, protocol.RuntimeIDUV, rtDir, useMirror)
}

func (m *Manager) installRuntimePython(ctx context.Context, st *bootstrapState, idx int, useMirror bool) error {
	rtDir, isoEnv := m.bootstrapRuntimeEnv()
	runtimebin.PrunePortablePythonJunctions(rtDir)
	pyBin := findFirstExistingFile(pythonBinCandidates(rtDir))
	if pyBin != "" {
		ok, err := m.probeRuntimeReady(ctx, isoEnv, rtDir, pyBin, "--version")
		if err != nil {
			return err
		}
		if ok {
			m.markBootstrapStep(st, idx, "skipped", 100, "已检测到便携 Python 3.12，跳过", "")
			return nil
		}
	}
	return m.bootstrapIsolatedPython(ctx, st, idx, rtDir, isoEnv, useMirror, pyBin != "")
}

func (m *Manager) installRuntimeFFmpeg(ctx context.Context, st *bootstrapState, idx int, useMirror bool) error {
	rtDir, isoEnv := m.bootstrapRuntimeEnv()
	if ffmpegBin := findFirstExistingFile(ffmpegBinCandidates(rtDir)); ffmpegBin != "" {
		ok, err := m.probeRuntimeReady(ctx, isoEnv, rtDir, ffmpegBin, "-version")
		if err != nil {
			return err
		}
		if ok {
			m.markBootstrapStep(st, idx, "skipped", 100, "已检测到便携 FFmpeg，跳过", "")
			return nil
		}
	}
	return m.bootstrapZipCatalogItem(ctx, st, idx, protocol.RuntimeIDFFmpeg, rtDir, useMirror)
}

func (m *Manager) installRuntimeLlama(ctx context.Context, st *bootstrapState, idx int, useMirror bool) error {
	rtDir, isoEnv := m.bootstrapRuntimeEnv()
	if llamaBin := findFirstExistingFile(llamaBinCandidates(rtDir)); llamaBin != "" {
		ok, err := m.probeRuntimeReady(ctx, isoEnv, rtDir, llamaBin, "--version")
		if err != nil {
			return err
		}
		if ok {
			m.markBootstrapStep(st, idx, "skipped", 100, "已检测到便携 llama.cpp，跳过", "")
			return nil
		}
	}
	return m.bootstrapZipCatalogItem(ctx, st, idx, protocol.RuntimeIDLlama, rtDir, useMirror)
}

func (m *Manager) installRuntimeSmartTurn(ctx context.Context, st *bootstrapState, idx int, useMirror bool) error {
	rtDir, _ := m.bootstrapRuntimeEnv()
	modelPath := filepath.Join(rtDir, filepath.FromSlash(protocol.SmartTurnModelRelPath))
	if item, ok := m.findCatalogItem(KindRuntime, protocol.RuntimeIDSmartTurn); ok {
		if item.SHA256 != "" && fileMatchesSHA256(modelPath, item.SHA256) {
			m.markBootstrapStep(st, idx, "skipped", 100, "已检测到内置 Smart Turn v3.2 语义轮次组件，跳过", "")
			return nil
		}
		if item.SHA256 == "" {
			if info, statErr := os.Stat(modelPath); statErr == nil && !info.IsDir() && info.Size() > 0 {
				m.markBootstrapStep(st, idx, "skipped", 100, "已检测到内置 Smart Turn v3.2 语义轮次组件，跳过", "")
				return nil
			}
		}
	} else if info, statErr := os.Stat(modelPath); statErr == nil && !info.IsDir() && info.Size() == protocol.SmartTurnModelSizeBytes {
		m.markBootstrapStep(st, idx, "skipped", 100, "已检测到内置 Smart Turn v3.2 语义轮次组件，跳过", "")
		return nil
	}
	return m.bootstrapZipCatalogItem(ctx, st, idx, protocol.RuntimeIDSmartTurn, rtDir, useMirror)
}

func (m *Manager) bootstrapZipCatalogItem(
	ctx context.Context,
	st *bootstrapState,
	idx int,
	id string,
	rtDir string,
	useMirror bool,
) error {
	item, ok := m.findCatalogItem(KindRuntime, id)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownItem, id)
	}
	destPath, err := safeJoin(rtDir, item.RelPath)
	if err != nil {
		return fmt.Errorf("resolve runtime archive path: %w", err)
	}

	m.markBootstrapStep(st, idx, "running", 0, "正在下载压缩包...", "")
	if _, err := downloadWithMirrorFallback(ctx, m.client, item, useMirror, destPath, func(downloaded, total int64) {
		pct := 0
		if total > 0 {
			pct = int((downloaded * 90) / total)
			if pct > 90 {
				pct = 90
			}
		}
		m.markBootstrapStep(st, idx, "running", pct, "正在下载并校验 SHA256...", "")
	}, m.logger); err != nil {
		return err
	}

	if item.ExtractSubdir != "" || strings.HasSuffix(strings.ToLower(destPath), ".gz") {
		m.markBootstrapStep(st, idx, "running", 95, "正在原子解压至 ./.runtime...", "")
		if err := extractRuntimeArchiveSafe(ctx, destPath, rtDir, item); err != nil {
			return err
		}
		_ = os.Remove(destPath)
	}

	m.markBootstrapStep(st, idx, "done", 100, "安装并校验完成", "")
	return nil
}

func (m *Manager) probeRuntimeReady(ctx context.Context, isoEnv []string, rtDir, binPath string, versionArgs ...string) (bool, error) {
	_, ok, err := m.probeRuntimeVersion(ctx, isoEnv, rtDir, binPath, versionArgs...)
	return ok, err
}

func (m *Manager) probeRuntimeVersion(ctx context.Context, isoEnv []string, rtDir, binPath string, versionArgs ...string) (string, bool, error) {
	return m.probeRuntimeVersionWithTimeout(ctx, bootstrapProbeTimeout, isoEnv, rtDir, binPath, versionArgs...)
}

func (m *Manager) probeRuntimeVersionWithTimeout(ctx context.Context, timeout time.Duration, isoEnv []string, workDir, binPath string, versionArgs ...string) (string, bool, error) {
	if binPath == "" {
		return "", false, nil
	}
	if timeout <= 0 {
		timeout = bootstrapProbeTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := m.runner.RunWithEnv(probeCtx, isoEnv, workDir, binPath, versionArgs...)
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	if err != nil {
		return "", false, nil
	}
	firstLine := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
	return strings.TrimSpace(firstLine), true, nil
}
