package dsh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/sysproxy"
)

const (
	npmMirrorRegistry   = "https://registry.npmmirror.com"
	profileCmdWaitDelay = 5 * time.Second
)

// retiredDSHPluginPackages lists former companion plugin packages pruned from package.json.
var retiredDSHPluginPackages = []string{
	"dsh-feiyu-mood",
	"@kanadego/dsh-heartbeat",
	"@kenz1117/dsh-engram",
}

// CommandRunner abstracts subprocess execution so profile initialization can be tested without network I/O.
type CommandRunner interface {
	RunWithEnv(ctx context.Context, env []string, dir, name string, args ...string) ([]byte, error)
}

type execCommandRunner struct{}

func (execCommandRunner) RunWithEnv(ctx context.Context, env []string, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.WaitDelay = profileCmdWaitDelay
	return cmd.CombinedOutput()
}

// ProfileManager initializes and validates the isolated Headless `companion` DSH profile
// and its 5 pinned community plugins with zero compatibility exemptions.
type ProfileManager struct {
	runtimeDir        string
	dshHome           string
	workDir           string
	runner            CommandRunner
	enableWebUI       bool
	lookupSystemProxy sysproxy.LookupFunc
}

func NewProfileManager(runtimeDir, dshHome, workDir string, runner CommandRunner, enableWebUI bool) *ProfileManager {
	if runner == nil {
		runner = execCommandRunner{}
	}
	absRuntime, err := filepath.Abs(runtimeDir)
	if err != nil {
		absRuntime = filepath.Clean(runtimeDir)
	}
	absHome, err := filepath.Abs(dshHome)
	if err != nil {
		absHome = filepath.Clean(dshHome)
	}
	absWork := strings.TrimSpace(workDir)
	if absWork == "" {
		absWork = filepath.Join(absHome, "workspace")
	} else if resolved, wErr := filepath.Abs(absWork); wErr == nil {
		absWork = resolved
	}
	return &ProfileManager{
		runtimeDir:        absRuntime,
		dshHome:           absHome,
		workDir:           absWork,
		runner:            runner,
		enableWebUI:       enableWebUI,
		lookupSystemProxy: sysproxy.Read,
	}
}

// SetSystemProxyLookup overrides OS system proxy lookup for deterministic injection (nil restores default sysproxy.Read).
func (p *ProfileManager) SetSystemProxyLookup(fn sysproxy.LookupFunc) {
	if fn == nil {
		p.lookupSystemProxy = sysproxy.Read
		return
	}
	p.lookupSystemProxy = fn
}

func (p *ProfileManager) ProfileDir() string {
	return filepath.Join(p.dshHome, "profiles", protocol.DSHCompanionProfileName)
}

func (p *ProfileManager) WorkDir() string {
	return p.workDir
}

func (p *ProfileManager) DSHHome() string {
	return p.dshHome
}

func (p *ProfileManager) RuntimeDir() string {
	return p.runtimeDir
}

// PluginStatuses checks on-disk installation state of all 5 pinned plugins.
func (p *ProfileManager) PluginStatuses() []protocol.DSHPluginStatusView {
	profileDir := p.ProfileDir()
	specs := protocol.DefaultDSHPlugins()
	out := make([]protocol.DSHPluginStatusView, 0, len(specs))
	for _, spec := range specs {
		pkgFile := filepath.Join(profileDir, "node_modules", filepath.FromSlash(spec.Package), "package.json")
		info, err := os.Stat(pkgFile)
		out = append(out, protocol.DSHPluginStatusView{
			ID:          spec.ID,
			Package:     spec.Package,
			Version:     spec.Version,
			Role:        spec.Role,
			Description: spec.Description,
			Installed:   err == nil && !info.IsDir(),
			Standby:     spec.Standby,
		})
	}
	return out
}

// InspectReady scans the companion profile and all 5 pinned plugins once, returning
// both the plugin inventory and whether the profile is ready with zero compatibility exemptions.
func (p *ProfileManager) InspectReady() ([]protocol.DSHPluginStatusView, bool) {
	plugins := p.PluginStatuses()
	profileDir := p.ProfileDir()
	if info, err := os.Stat(filepath.Join(profileDir, "package.json")); err != nil || info.IsDir() {
		return plugins, false
	}
	if info, err := os.Stat(filepath.Join(profileDir, "cordis.patch.yml")); err != nil || info.IsDir() {
		return plugins, false
	}
	if _, err := os.Stat(filepath.Join(profileDir, "compatibility.json")); err == nil {
		return plugins, false
	}
	for _, st := range plugins {
		if !st.Installed {
			return plugins, false
		}
	}
	return plugins, true
}

// IsReady reports whether the companion profile package.json, cordis.patch.yml,
// all 5 pinned plugins exist, and no compatibility.json exemption exists.
func (p *ProfileManager) IsReady() bool {
	_, ready := p.InspectReady()
	return ready
}

// EnsureInitialized idempotently creates the Headless `companion` profile, installs all 5 pinned
// plugins (npmmirror first, fallback official), writes the stripped cordis.patch.yml without any
// compatibility.json exemptions, and seeds default plugin config files non-destructively.
func (p *ProfileManager) EnsureInitialized(ctx context.Context, useMirror bool, report func(percent int, detail string)) error {
	notify := func(pct int, detail string) {
		if report != nil {
			report(pct, detail)
		}
	}

	profileDir := p.ProfileDir()
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		return fmt.Errorf("create companion profile dir: %w", err)
	}
	if err := os.MkdirAll(p.workDir, 0o755); err != nil {
		return fmt.Errorf("create companion workspace dir: %w", err)
	}
	// Guarantee zero version exemptions.
	_ = os.Remove(filepath.Join(profileDir, "compatibility.json"))

	notify(10, "正在初始化 companion Profile 清单...")
	if err := p.ensureProfilePackageJSON(profileDir); err != nil {
		return err
	}

	missingSpecs := p.missingPluginSpecs()
	if len(missingSpecs) > 0 {
		if err := p.installPlugins(ctx, profileDir, missingSpecs, useMirror, notify); err != nil {
			return err
		}
	} else {
		notify(70, "2 个核心插件已就绪，正在核对配置...")
	}

	// Re-ensure dsh.profile.bundles preserves exact deterministic order after npm install.
	if err := p.ensureProfilePackageJSON(profileDir); err != nil {
		return err
	}

	notify(82, "正在生成 Headless 裁剪配置 cordis.patch.yml...")
	if err := p.writeCompanionCordisPatch(profileDir); err != nil {
		return err
	}

	notify(92, "正在初始化跨会话记忆默认配置...")
	if err := p.seedDefaultPluginConfigs(); err != nil {
		return err
	}

	if !p.IsReady() {
		return errors.New("companion profile initialization completed but verification failed")
	}
	notify(100, "DSH 伴侣 Profile 与 2 个核心插件已就绪")
	return nil
}

func (p *ProfileManager) missingPluginSpecs() []protocol.DSHPluginSpec {
	profileDir := p.ProfileDir()
	var missing []protocol.DSHPluginSpec
	for _, spec := range protocol.DefaultDSHPlugins() {
		pkgFile := filepath.Join(profileDir, "node_modules", filepath.FromSlash(spec.Package), "package.json")
		if info, err := os.Stat(pkgFile); err != nil || info.IsDir() {
			missing = append(missing, spec)
		}
	}
	return missing
}

func (p *ProfileManager) installPlugins(
	ctx context.Context,
	profileDir string,
	specs []protocol.DSHPluginSpec,
	useMirror bool,
	notify func(percent int, detail string),
) error {
	nodeBin := FindPortableNodeBin(p.runtimeDir)
	if nodeBin == "" {
		return errors.New("未找到便携 Node.js，无法安装 DSH 插件")
	}
	npmCLI := FindPortableNpmCLI(p.runtimeDir)
	if npmCLI == "" {
		return errors.New("便携 Node.js 缺少内置 npm-cli.js")
	}

	pkgArgs := make([]string, 0, len(specs))
	for _, s := range specs {
		pkgArgs = append(pkgArgs, s.Package+"@"+s.Version)
	}

	registries := []string{""}
	if useMirror {
		registries = []string{npmMirrorRegistry, ""}
	}

	isoEnv := BuildIsolatedDSHEnv(p.runtimeDir, p.dshHome)
	var lastOut []byte
	var lastErr error
	for attempt, reg := range registries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		detail := fmt.Sprintf("正在安装 %d 个 DSH 核心插件...", len(pkgArgs))
		if reg != "" {
			detail = fmt.Sprintf("正在通过国内镜像安装 %d 个 DSH 核心插件...", len(pkgArgs))
		} else if attempt > 0 {
			detail = "镜像异常，正在回落官方源安装 DSH 核心插件..."
		}
		notify(25+attempt*25, detail)

		args := []string{
			npmCLI,
			"install",
			"--prefix", profileDir,
			"--no-audit",
			"--no-fund",
			"--prefer-offline",
			"--progress=false",
			"--loglevel=error",
			"--save",
		}
		attemptEnv := isoEnv
		if reg != "" {
			args = append(args, "--registry="+reg)
			attemptEnv = withEnvVar(isoEnv, "npm_config_registry", reg)
		} else {
			attemptEnv = sysproxy.WithFallbackEnv(attemptEnv, "registry.npmjs.org", p.lookupSystemProxy)
		}
		args = append(args, pkgArgs...)

		out, err := p.runner.RunWithEnv(ctx, attemptEnv, profileDir, nodeBin, args...)
		if err == nil {
			lastErr = nil
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		lastOut = out
		lastErr = err
	}
	if lastErr != nil {
		return fmt.Errorf("安装 DSH 核心插件失败: %w (%s)", lastErr, summarizeOutput(lastOut))
	}
	return nil
}

func (p *ProfileManager) ensureProfilePackageJSON(profileDir string) error {
	pkgPath := filepath.Join(profileDir, "package.json")
	doc := make(map[string]any)
	if raw, err := os.ReadFile(pkgPath); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &doc)
	}

	doc["name"] = "dsh-profile-companion"
	doc["private"] = true
	if _, ok := doc["version"]; !ok {
		doc["version"] = "0.1.0"
	}

	if deps, ok := doc["dependencies"].(map[string]any); ok && deps != nil {
		for _, retired := range retiredDSHPluginPackages {
			delete(deps, retired)
		}
		doc["dependencies"] = deps
	}

	bundles := []string{
		"@deepseek-ai/dsh-base",
		"@deepseek-ai/dsh-web-app",
	}
	for _, spec := range protocol.DefaultDSHPlugins() {
		bundles = append(bundles, spec.Package)
	}

	dshSection, ok := doc["dsh"].(map[string]any)
	if !ok || dshSection == nil {
		dshSection = make(map[string]any)
	}
	profileSection, ok := dshSection["profile"].(map[string]any)
	if !ok || profileSection == nil {
		profileSection = make(map[string]any)
	}
	profileSection["bundles"] = bundles
	dshSection["profile"] = profileSection
	doc["dsh"] = dshSection

	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal companion package.json: %w", err)
	}
	encoded = append(encoded, '\n')
	return writeFileAtomic(pkgPath, encoded, 0o644)
}

func (p *ProfileManager) writeCompanionCordisPatch(profileDir string) error {
	desired := buildCompanionCordisPatchYAML(p.enableWebUI)
	patchPath := filepath.Join(profileDir, "cordis.patch.yml")
	existingBytes, readErr := os.ReadFile(patchPath)
	merged := desired
	if readErr == nil {
		merged = mergeCordisPatchYAML(desired, string(existingBytes))
		if strings.ReplaceAll(string(existingBytes), "\r\n", "\n") == merged {
			return nil
		}
	}
	return writeFileAtomic(patchPath, []byte(merged), 0o644)
}

// SyncCordisPatch idempotently refreshes managed entries in cordis.patch.yml when the generated overlay evolves
// (including toggling browser UI rows across Headless/Studio modes) while preserving all user/runtime entries
// persisted by DSH (such as `soul-md`, `llm-pi-ai` custom providers, and default model selection).
func (p *ProfileManager) SyncCordisPatch() error {
	profileDir := p.ProfileDir()
	if info, err := os.Stat(filepath.Join(profileDir, "package.json")); err != nil || info.IsDir() {
		return nil
	}
	return p.writeCompanionCordisPatch(profileDir)
}

// SyncManagedProfile refreshes the companion profile's package bundles, cordis.patch.yml overlay,
// and fish-memory workspace configuration before launching DSH.
func (p *ProfileManager) SyncManagedProfile() error {
	profileDir := p.ProfileDir()
	if info, err := os.Stat(filepath.Join(profileDir, "package.json")); err != nil || info.IsDir() {
		return nil
	}
	if err := p.ensureProfilePackageJSON(profileDir); err != nil {
		return err
	}
	if err := p.writeCompanionCordisPatch(profileDir); err != nil {
		return err
	}
	return p.seedDefaultPluginConfigs()
}
