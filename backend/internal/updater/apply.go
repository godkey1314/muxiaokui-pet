package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/fsutil"
)

const (
	applyPlanSchemaVersion = 1
	waitServerExitTimeout  = 20 * time.Second
	closeDesktopTimeout    = 6 * time.Second
	healthCheckTimeout     = 45 * time.Second
	retainedBackupCount    = 2
)

var childEnvStripKeys = map[string]struct{}{
	"MUXIAOKUI_DESKTOP_URL": {},
	"MUXIAOKUI_STUDIO_URL":  {},
	"MUXIAOKUI_BASE_DIR":    {},
	"MUXIAOKUI_SERVER_BIN":  {},
	"MUXIAOKUI_STANDALONE":  {},
	"PLAYER_DIST_DIR":       {},
	"STUDIO_DIST_DIR":       {},
	"DATA_DIR":              {},
	"RUNTIME_DIR":           {},
	"DSH_HOME":              {},
	"MODELS_DIR":            {},
	"PACKS_DIR":             {},
	"LIVE2D_DIR":            {},
	"PET_ASSETS_DIR":        {},
	"MINIGAMES_DIR":         {},
	"DEFAULTS_DIR":          {},
	"ENABLE_STUDIO":         {},
	"MUXIAOKUI_LEASE_MODE":  {},
	"MUXIAOKUI_LEASE_GRACE": {},
	"SERVER_ADDR":           {},
}

// CleanChildRuntimeEnv strips inherited backend/lease/path overrides so the detached updater,
// post-update --check-runtime probe, and relaunched desktop launchers resolve cleanly from disk.
func CleanChildRuntimeEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		key := strings.ToUpper(kv[:eq])
		if _, strip := childEnvStripKeys[key]; strip {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// ApplyPlanSpec is the self-contained JSON manifest passed to `muxiaokui-server.exe --apply-update`.
type ApplyPlanSpec struct {
	SchemaVersion    int               `json:"schemaVersion"`
	FromVersion      string            `json:"fromVersion"`
	TargetVersion    string            `json:"targetVersion"`
	Source           string            `json:"source"`
	BaseDir          string            `json:"baseDir"`
	RuntimeDir       string            `json:"runtimeDir"`
	BackupDir        string            `json:"backupDir"`
	StagedDir        string            `json:"stagedDir"`
	StagedPayloadDir string            `json:"stagedPayloadDir"`
	DBPath           string            `json:"dbPath,omitempty"`
	DBBackupPath     string            `json:"dbBackupPath,omitempty"`
	Components       []string          `json:"components"`
	ComponentHashes  map[string]string `json:"componentHashes,omitempty"`
	WaitPID          int               `json:"waitPid"`
	RelaunchBins     []string          `json:"relaunchBins,omitempty"`
	CreatedAt        string            `json:"createdAt"`
}

// ApplyOptions injects OS hooks for deterministic testing of replacement and rollback paths.
type ApplyOptions struct {
	Logger        *slog.Logger
	WaitPID       func(ctx context.Context, pid int, timeout time.Duration) bool
	CloseApps     func(ctx context.Context, baseDir string, timeout time.Duration) []string
	CleanupServer func(ctx context.Context, runtimeDir, baseDir string)
	HealthCheck   func(ctx context.Context, baseDir string) error
	LaunchApp     func(exePath, workDir string) error
}

// ApplyPlan executes an atomic, rollback-capable in-place program swap defined by planPath.
func ApplyPlan(ctx context.Context, planPath string, opts ApplyOptions) error {
	absPlanPath, err := filepath.Abs(filepath.Clean(planPath))
	if err != nil {
		return fmt.Errorf("%w: 更新计划路径无效", ErrApplyFailed)
	}
	raw, err := os.ReadFile(absPlanPath)
	if err != nil {
		return fmt.Errorf("%w: 读取更新计划失败", ErrApplyFailed)
	}
	var plan ApplyPlanSpec
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&plan); err != nil {
		return fmt.Errorf("%w: 解析更新计划失败", ErrApplyFailed)
	}
	if err := validateApplyPlan(absPlanPath, &plan); err != nil {
		return err
	}
	if err := verifyStagedPayloadSafety(&plan); err != nil {
		return err
	}

	logger, closeLog := openUpdaterLogger(plan.RuntimeDir, opts.Logger)
	defer closeLog()

	waitFn := opts.WaitPID
	if waitFn == nil {
		waitFn = WaitProcessExit
	}
	closeAppsFn := opts.CloseApps
	if closeAppsFn == nil {
		closeAppsFn = CloseSiblingDesktopApps
	}
	cleanupServerFn := opts.CleanupServer
	if cleanupServerFn == nil {
		cleanupServerFn = CleanupLingeringServer
	}
	healthFn := opts.HealthCheck
	if healthFn == nil {
		healthFn = runDefaultHealthCheck
	}
	launchFn := opts.LaunchApp
	if launchFn == nil {
		launchFn = LaunchDetachedApp
	}

	logger.Info("starting in-place update apply", "from", plan.FromVersion, "target", plan.TargetVersion, "components", strings.Join(plan.Components, ","))

	if plan.WaitPID > 0 {
		if !waitFn(ctx, plan.WaitPID, waitServerExitTimeout) {
			err := fmt.Errorf("%w: 等待旧服务端进程 (pid=%d) 退出超时", ErrApplyFailed, plan.WaitPID)
			writeLastResult(plan.RuntimeDir, plan, "failed", false, "等待旧服务端进程退出超时")
			return err
		}
	}

	closedLaunchers := closeAppsFn(ctx, plan.BaseDir, closeDesktopTimeout)
	relaunchList := mergeRelaunchList(plan.BaseDir, plan.RelaunchBins, closedLaunchers)

	if err := os.MkdirAll(plan.BackupDir, 0o755); err != nil {
		logger.Error("create backup dir failed", "backupDir", plan.BackupDir, "error", err)
		writeLastResult(plan.RuntimeDir, plan, "failed", false, "创建备份目录失败，已放弃替换并尝试恢复启动")
		relaunchBestEffort(logger, launchFn, relaunchList, plan.BaseDir)
		return fmt.Errorf("%w: 创建备份目录失败", ErrApplyFailed)
	}

	failedNewDir := filepath.Join(plan.BackupDir, "failed-new")
	swapped, swapErr := executeSwaps(&plan)
	if swapErr != nil {
		logger.Error("swap failed, rolling back program files", "error", swapErr)
		rbErr := rollbackSwaps(swapped, failedNewDir)
		msg := "替换程序文件失败并已自动回滚"
		if rbErr != nil {
			_ = fsutil.MarkDirPreserved(plan.BackupDir)
			logger.Error("rollback after swap failure had errors; backup preserved", "backupDir", plan.BackupDir, "error", rbErr)
			msg = "替换程序文件失败，部分文件未能自动恢复，备份已保留在更新备份目录"
		}
		writeLastResult(plan.RuntimeDir, plan, "rolled_back", rbErr == nil, msg)
		relaunchBestEffort(logger, launchFn, relaunchList, plan.BaseDir)
		return fmt.Errorf("%w: %s", ErrApplyFailed, msg)
	}

	hcCtx, cancel := context.WithTimeout(ctx, healthCheckTimeout)
	hcErr := healthFn(hcCtx, plan.BaseDir)
	cancel()
	if hcErr != nil {
		logger.Error("post-update runtime health check failed, cleaning lingering server and rolling back", "error", hcErr)
		cleanupServerFn(ctx, plan.RuntimeDir, plan.BaseDir)
		rbErr := rollbackSwaps(swapped, failedNewDir)
		dbRbErr := error(nil)
		if plan.DBBackupPath != "" && plan.DBPath != "" {
			dbRbErr = restoreDatabaseBackup(plan.DBBackupPath, plan.DBPath)
		}
		rolledBack := rbErr == nil && dbRbErr == nil
		msg := fmt.Sprintf("新版本自检未通过，已自动回滚到 %s", plan.FromVersion)
		if !rolledBack {
			_ = fsutil.MarkDirPreserved(plan.BackupDir)
			logger.Error("rollback after health check failure had errors; backup preserved", "backupDir", plan.BackupDir, "filesErr", rbErr, "dbErr", dbRbErr)
			msg = "新版本自检失败且回滚存在异常，原版本备份已保留在更新备份目录"
		}
		writeLastResult(plan.RuntimeDir, plan, "rolled_back", rolledBack, msg)
		relaunchBestEffort(logger, launchFn, relaunchList, plan.BaseDir)
		return fmt.Errorf("%w: %s", ErrApplyFailed, msg)
	}

	if err := saveInstalledStateAfterApply(plan.RuntimeDir, plan.TargetVersion, plan.Components, plan.ComponentHashes); err != nil {
		logger.Warn("failed to update installed-state.json", "error", err)
	}
	writeLastResult(plan.RuntimeDir, plan, "succeeded", false, fmt.Sprintf("已成功更新到 %s", plan.TargetVersion))

	if plan.StagedDir != "" {
		_ = os.RemoveAll(plan.StagedDir)
	}
	if plan.Source == "online" && IsValidSemVer(plan.TargetVersion) {
		_ = os.RemoveAll(filepath.Join(plan.RuntimeDir, "updates", "downloads", sanitizePathToken(plan.TargetVersion)))
	}
	pruneOldBackups(filepath.Join(plan.RuntimeDir, "update-backup"), retainedBackupCount)

	logger.Info("in-place update applied successfully", "target", plan.TargetVersion, "relaunchCount", len(relaunchList))
	relaunchBestEffort(logger, launchFn, relaunchList, plan.BaseDir)
	return nil
}

func validateApplyPlan(absPlanPath string, p *ApplyPlanSpec) error {
	if p.SchemaVersion != applyPlanSchemaVersion {
		return fmt.Errorf("%w: 不支持的更新计划版本 %d", ErrApplyFailed, p.SchemaVersion)
	}
	for _, requiredDir := range []string{p.BaseDir, p.RuntimeDir, p.BackupDir, p.StagedDir, p.StagedPayloadDir} {
		if !isCleanAbsPath(requiredDir) {
			return fmt.Errorf("%w: 更新计划包含非法或非绝对路径", ErrApplyFailed)
		}
	}
	p.BaseDir = filepath.Clean(p.BaseDir)
	p.RuntimeDir = filepath.Clean(p.RuntimeDir)
	p.BackupDir = filepath.Clean(p.BackupDir)
	p.StagedDir = filepath.Clean(p.StagedDir)
	p.StagedPayloadDir = filepath.Clean(p.StagedPayloadDir)

	stagedRoot := filepath.Join(p.RuntimeDir, "updates", "staged")
	if !fsutil.IsSubpath(stagedRoot, p.StagedDir) {
		return fmt.Errorf("%w: 暂存目录越出更新目录边界", ErrApplyFailed)
	}
	if !fsutil.IsSubpath(p.StagedDir, absPlanPath) {
		return fmt.Errorf("%w: 更新计划文件不在对应暂存目录内", ErrApplyFailed)
	}
	expectedPayload := filepath.Join(p.StagedDir, "payload")
	if !strings.EqualFold(p.StagedPayloadDir, expectedPayload) {
		return fmt.Errorf("%w: 暂存载荷目录与暂存目录不匹配", ErrApplyFailed)
	}
	backupRoot := filepath.Join(p.RuntimeDir, "update-backup")
	if !fsutil.IsSubpath(backupRoot, p.BackupDir) {
		return fmt.Errorf("%w: 备份目录越出更新备份边界", ErrApplyFailed)
	}
	if p.DBPath != "" {
		if !isCleanAbsPath(p.DBPath) || !fsutil.IsSubpath(p.BaseDir, filepath.Clean(p.DBPath)) {
			return fmt.Errorf("%w: 数据库路径越出安装目录边界", ErrApplyFailed)
		}
		p.DBPath = filepath.Clean(p.DBPath)
	}
	if p.DBBackupPath != "" {
		if !isCleanAbsPath(p.DBBackupPath) || !fsutil.IsSubpath(p.BackupDir, filepath.Clean(p.DBBackupPath)) {
			return fmt.Errorf("%w: 数据库备份路径越出备份目录边界", ErrApplyFailed)
		}
		p.DBBackupPath = filepath.Clean(p.DBBackupPath)
	}
	if len(p.Components) == 0 {
		return fmt.Errorf("%w: 更新计划未包含任何待替换组件", ErrApplyFailed)
	}
	seenComp := make(map[string]struct{}, len(p.Components))
	for _, comp := range p.Components {
		if !isKnownTargetComponent(comp) {
			return fmt.Errorf("%w: 更新计划包含未知组件 %q", ErrApplyFailed, comp)
		}
		if _, dup := seenComp[comp]; dup {
			return fmt.Errorf("%w: 更新计划包含重复组件 %q", ErrApplyFailed, comp)
		}
		seenComp[comp] = struct{}{}
	}
	for _, bin := range p.RelaunchBins {
		if !isAllowedRelaunchBin(p.BaseDir, bin) {
			return fmt.Errorf("%w: 更新计划包含未授权的重启程序路径", ErrApplyFailed)
		}
	}
	return nil
}

func isCleanAbsPath(p string) bool {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" || !filepath.IsAbs(trimmed) {
		return false
	}
	return filepath.Clean(trimmed) == trimmed
}

func isAllowedRelaunchBin(baseDir, bin string) bool {
	if !isCleanAbsPath(bin) {
		return false
	}
	cleaned := filepath.Clean(bin)
	for _, name := range []string{petLauncherFilename, studioLauncherFilename, "muxiaokui-desktop.exe", "muxiaokui-studio.exe"} {
		if strings.EqualFold(cleaned, filepath.Join(baseDir, name)) {
			return true
		}
	}
	return false
}

func isKnownTargetComponent(comp string) bool {
	switch comp {
	case TargetPlayerDist, TargetStudioDist, TargetVoiceSidecar, TargetUsageDoc,
		TargetServerBinary, TargetPetLauncher, TargetStudioLauncher:
		return true
	default:
		return false
	}
}

func targetRelPath(comp string) string {
	switch comp {
	case TargetPlayerDist:
		return filepath.Join("app", "player-dist")
	case TargetStudioDist:
		return filepath.Join("app", "studio-dist")
	case TargetVoiceSidecar:
		return filepath.Join("app", "sidecars", "voice")
	case TargetUsageDoc:
		return usageDocFilename
	case TargetServerBinary:
		return filepath.Join("app", "muxiaokui-server.exe")
	case TargetPetLauncher:
		return petLauncherFilename
	case TargetStudioLauncher:
		return studioLauncherFilename
	default:
		return ""
	}
}

func runDefaultHealthCheck(ctx context.Context, baseDir string) error {
	cleanEnv := CleanChildRuntimeEnv(os.Environ())
	for _, name := range []string{petLauncherFilename, "muxiaokui-desktop.exe", studioLauncherFilename, "muxiaokui-studio.exe"} {
		candidate := filepath.Join(baseDir, name)
		if regularFileExists(candidate) {
			cmd := exec.CommandContext(ctx, candidate, "--check-runtime")
			cmd.Dir = baseDir
			cmd.Env = cleanEnv
			out, err := cmd.CombinedOutput()
			if err != nil {
				detail := strings.TrimSpace(string(out))
				if len(detail) > 300 {
					detail = detail[len(detail)-300:]
				}
				if detail != "" {
					return fmt.Errorf("%s --check-runtime failed: %w (%s)", name, err, detail)
				}
				return fmt.Errorf("%s --check-runtime failed: %w", name, err)
			}
			return nil
		}
	}
	// Fallback when no desktop launcher exists (e.g. headless/server-only bundle): verify server binary runs.
	for _, rel := range []string{filepath.Join("app", "muxiaokui-server.exe"), "muxiaokui-server.exe"} {
		candidate := filepath.Join(baseDir, rel)
		if regularFileExists(candidate) {
			cmd := exec.CommandContext(ctx, candidate, "--version")
			cmd.Dir = baseDir
			cmd.Env = cleanEnv
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) == "" {
				return fmt.Errorf("%s --version check failed: %v", rel, err)
			}
			return nil
		}
	}
	return nil
}

func mergeRelaunchList(baseDir string, requested, closed []string) []string {
	seen := make(map[string]struct{}, len(requested)+len(closed))
	var out []string
	add := func(p string) {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" || !isAllowedRelaunchBin(baseDir, trimmed) || !regularFileExists(trimmed) {
			return
		}
		key := strings.ToLower(filepath.Clean(trimmed))
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, filepath.Clean(trimmed))
	}
	for _, p := range requested {
		add(p)
	}
	for _, p := range closed {
		add(p)
	}
	return out
}

func relaunchBestEffort(logger *slog.Logger, launchFn func(string, string) error, bins []string, workDir string) {
	for _, exe := range bins {
		if !regularFileExists(exe) {
			continue
		}
		if err := launchFn(exe, workDir); err != nil {
			logger.Warn("failed to relaunch app after update", "exe", filepath.Base(exe), "error", err)
		}
	}
}

func openUpdaterLogger(runtimeDir string, provided *slog.Logger) (*slog.Logger, func()) {
	logDir := filepath.Join(runtimeDir, "logs")
	_ = os.MkdirAll(logDir, 0o755)
	f, err := os.OpenFile(filepath.Join(logDir, "updater.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		if provided != nil {
			return provided, func() {}
		}
		return slog.New(slog.NewTextHandler(io.Discard, nil)), func() {}
	}
	fileHandler := slog.NewTextHandler(f, &slog.HandlerOptions{Level: slog.LevelInfo})
	closeFn := func() { _ = f.Close() }
	if provided == nil {
		return slog.New(fileHandler), closeFn
	}
	return slog.New(&teeSlogHandler{handlers: []slog.Handler{provided.Handler(), fileHandler}}), closeFn
}

type teeSlogHandler struct {
	handlers []slog.Handler
}

func (h *teeSlogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, sub := range h.handlers {
		if sub.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

func (h *teeSlogHandler) Handle(ctx context.Context, rec slog.Record) error {
	var firstErr error
	for _, sub := range h.handlers {
		if sub.Enabled(ctx, rec.Level) {
			if err := sub.Handle(ctx, rec.Clone()); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func (h *teeSlogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := make([]slog.Handler, len(h.handlers))
	for i, sub := range h.handlers {
		next[i] = sub.WithAttrs(attrs)
	}
	return &teeSlogHandler{handlers: next}
}

func (h *teeSlogHandler) WithGroup(name string) slog.Handler {
	next := make([]slog.Handler, len(h.handlers))
	for i, sub := range h.handlers {
		next[i] = sub.WithGroup(name)
	}
	return &teeSlogHandler{handlers: next}
}
