package updater

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/redact"
)

// ApplyLauncher is a stateless collaborator responsible for staging local offline patch archives
// and preparing + spawning the detached `--apply-update` helper process (with SQLite backup).
type ApplyLauncher struct {
	baseDir      string
	runtimeDir   string
	dataDir      string
	stateStore   *StateStore
	backupDB     func(ctx context.Context, dstPath string) error
	startUpdater func(exePath string, args []string, workDir string) error
	logger       *slog.Logger
}

func NewApplyLauncher(
	baseDir, runtimeDir, dataDir string,
	stateStore *StateStore,
	backupDB func(ctx context.Context, dstPath string) error,
	startUpdater func(exePath string, args []string, workDir string) error,
	logger *slog.Logger,
) *ApplyLauncher {
	if startUpdater == nil {
		startUpdater = StartDetachedUpdater
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &ApplyLauncher{
		baseDir:      mustAbsClean(baseDir),
		runtimeDir:   mustAbsClean(runtimeDir),
		dataDir:      mustAbsClean(dataDir),
		stateStore:   stateStore,
		backupDB:     backupDB,
		startUpdater: startUpdater,
		logger:       logger,
	}
}

// ValidateRelaunchMode normalizes and checks the requested post-update relaunch mode.
func ValidateRelaunchMode(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	switch mode {
	case "", "auto", "player", "studio", "both":
		return mode, nil
	default:
		return "", fmt.Errorf("%w: 不支持的重启模式（仅支持 auto/player/studio/both）", ErrInvalidConfig)
	}
}

// StageLocalArchive validates and unpacks an offline .zip/.mkupdate patch into a fresh staging directory.
func (l *ApplyLauncher) StageLocalArchive(archivePath, fromVersion string) (string, *protocol.UpdateStagedInfo, *ApplyPlanSpec, error) {
	stageDir, payloadDir, err := l.stateStore.PrepareFreshStageDir("local")
	if err != nil {
		l.logger.Error("prepare local staging dir failed", "error", err)
		return "", nil, nil, fmt.Errorf("%w: 创建暂存目录失败", ErrApplyFailed)
	}

	comps, meta, err := ExtractVerifiedPackage(archivePath, protocol.UpdatePackageKindFull, payloadDir)
	if err != nil {
		_ = os.RemoveAll(stageDir)
		return "", nil, nil, err
	}

	targetVer := "local-patch"
	var voiceChanged bool
	var compHashes map[string]string
	if meta != nil {
		if meta.Version != "" {
			targetVer = meta.Version
		}
		voiceChanged = HasVoiceRequirementsChanged(l.baseDir, meta.VoiceRequirementsSHA256)
		compHashes = meta.ComponentHashes
	}

	info := &protocol.UpdateStagedInfo{
		TargetVersion:    targetVer,
		Source:           "local",
		Components:       comps,
		VoiceDepsChanged: voiceChanged,
		StagedAt:         time.Now().UTC().Format(time.RFC3339),
	}
	plan := &ApplyPlanSpec{
		SchemaVersion:    applyPlanSchemaVersion,
		FromVersion:      fromVersion,
		TargetVersion:    targetVer,
		Source:           "local",
		BaseDir:          l.baseDir,
		RuntimeDir:       l.runtimeDir,
		StagedDir:        stageDir,
		StagedPayloadDir: payloadDir,
		Components:       comps,
		ComponentHashes:  compHashes,
	}
	return stageDir, info, plan, nil
}

// StageOnlinePackages downloads, verifies, and unpacks selected release packages into a fresh staging directory.
func (l *ApplyLauncher) StageOnlinePackages(
	ctx context.Context,
	downloader *PackageDownloader,
	targetVersion, fromVersion string,
	voiceDepsChanged bool,
	pkgs []protocol.UpdatePackage,
	onProgress func(*protocol.UpdateDownloadProgress),
) (string, *protocol.UpdateStagedInfo, *ApplyPlanSpec, error) {
	dlDir := l.stateStore.DownloadDir(targetVersion)
	stageDir, payloadDir, err := l.stateStore.PrepareFreshStageDir(targetVersion)
	if err != nil {
		l.logger.Error("prepare online staging dir failed", "error", err)
		return "", nil, nil, fmt.Errorf("%w: 创建暂存目录失败", ErrDownloadFailed)
	}
	res, err := downloader.DownloadAndStage(ctx, pkgs, dlDir, payloadDir, onProgress)
	if err != nil {
		_ = os.RemoveAll(stageDir)
		l.logger.Warn("online update download failed", "version", targetVersion, "error", redact.Text(err.Error()))
		return "", nil, nil, err
	}
	info, plan := l.BuildOnlineStage(targetVersion, fromVersion, stageDir, payloadDir, voiceDepsChanged, res)
	return stageDir, info, plan, nil
}

// BuildOnlineStage constructs matching staged metadata and ApplyPlanSpec for verified online downloads.
func (l *ApplyLauncher) BuildOnlineStage(
	targetVersion, fromVersion, stageDir, payloadDir string,
	voiceDepsChanged bool,
	res DownloadStageResult,
) (*protocol.UpdateStagedInfo, *ApplyPlanSpec) {
	info := &protocol.UpdateStagedInfo{
		TargetVersion:    targetVersion,
		Source:           "online",
		Components:       res.Components,
		VoiceDepsChanged: voiceDepsChanged,
		StagedAt:         time.Now().UTC().Format(time.RFC3339),
	}
	plan := &ApplyPlanSpec{
		SchemaVersion:    applyPlanSchemaVersion,
		FromVersion:      fromVersion,
		TargetVersion:    targetVersion,
		Source:           "online",
		BaseDir:          l.baseDir,
		RuntimeDir:       l.runtimeDir,
		StagedDir:        stageDir,
		StagedPayloadDir: payloadDir,
		Components:       res.Components,
		ComponentHashes:  res.ComponentHashes,
	}
	return info, plan
}

// Launch backs up SQLite via VACUUM INTO, writes plan.json, copies a detached updater binary,
// and spawns `--apply-update`. On any error, the freshly created backup directory is cleaned up.
func (l *ApplyLauncher) Launch(ctx context.Context, plan ApplyPlanSpec, fromVersion, mode string) error {
	plan.FromVersion = fromVersion
	backupDir, err := l.stateStore.CreateBackupDir(fromVersion)
	if err != nil {
		l.logger.Error("create update backup dir failed", "error", err)
		return fmt.Errorf("%w: 创建更新备份目录失败", ErrApplyFailed)
	}
	cleanupBackup := true
	defer func() {
		if cleanupBackup {
			_ = os.RemoveAll(backupDir)
		}
	}()
	plan.BackupDir = backupDir

	liveDB := filepath.Join(l.dataDir, "app.db")
	if regularFileExists(liveDB) && l.backupDB != nil {
		dbBackup := filepath.Join(backupDir, "data", "app.db")
		if err := l.backupDB(ctx, dbBackup); err != nil {
			l.logger.Error("sqlite online backup before update failed", "error", err)
			return fmt.Errorf("%w: 更新前热备 SQLite 数据库失败", ErrApplyFailed)
		}
		plan.DBPath = liveDB
		plan.DBBackupPath = dbBackup
	}

	plan.WaitPID = os.Getpid()
	plan.RelaunchBins = resolveRequestedRelaunchBins(l.baseDir, mode)
	plan.CreatedAt = time.Now().UTC().Format(time.RFC3339)

	planPath, err := l.stateStore.WriteApplyPlan(plan)
	if err != nil {
		l.logger.Error("write apply plan failed", "error", err)
		return fmt.Errorf("%w: 写入更新计划失败", ErrApplyFailed)
	}
	selfExe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("%w: 定位当前服务端可执行文件失败", ErrApplyFailed)
	}
	updaterExe, err := l.stateStore.StageUpdaterBinary(selfExe)
	if err != nil {
		l.logger.Error("stage updater binary copy failed", "error", err)
		return fmt.Errorf("%w: 复制独立更新器程序失败", ErrApplyFailed)
	}
	if err := l.startUpdater(updaterExe, []string{"--apply-update", planPath}, l.baseDir); err != nil {
		l.logger.Error("spawn detached updater failed", "error", err)
		return err
	}

	cleanupBackup = false
	l.logger.Info("detached updater spawned, scheduling graceful server shutdown", "target", plan.TargetVersion)
	return nil
}
