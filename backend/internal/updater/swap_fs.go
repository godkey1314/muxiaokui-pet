package updater

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

type swapOp struct {
	installedPath string
	restorePath   string
	backupPath    string
	existed       bool
}

// verifyStagedPayloadSafety re-verifies the staged payload directory right before swapping:
// rejects any symlink on disk, ensures every file remains inside the strict program allowlist,
// and confirms every declared component payload exists.
func verifyStagedPayloadSafety(plan *ApplyPlanSpec) error {
	rootInfo, err := os.Lstat(plan.StagedPayloadDir)
	if err != nil {
		return fmt.Errorf("%w: 暂存载荷目录不可访问", ErrApplyFailed)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return fmt.Errorf("%w: 暂存载荷目录非法", ErrApplyFailed)
	}

	absPayload, err := filepath.Abs(plan.StagedPayloadDir)
	if err != nil {
		return fmt.Errorf("%w: 解析载荷目录失败", ErrApplyFailed)
	}

	walkErr := filepath.WalkDir(absPayload, func(curPath string, _ fs.DirEntry, inErr error) error {
		if inErr != nil {
			return inErr
		}
		info, lstatErr := os.Lstat(curPath)
		if lstatErr != nil {
			return lstatErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: 暂存载荷包含符号链接，已拒绝替换", ErrApplyFailed)
		}
		if curPath == absPayload {
			return nil
		}
		rel, relErr := filepath.Rel(absPayload, curPath)
		if relErr != nil {
			return fmt.Errorf("%w: 计算载荷相对路径失败", ErrApplyFailed)
		}
		relSlash := filepath.ToSlash(rel)
		if info.IsDir() {
			if !isAllowedDirEntry(relSlash, protocol.UpdatePackageKindFull) {
				return fmt.Errorf("%w: 暂存载荷包含白名单之外的目录 %q", ErrApplyFailed, relSlash)
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: 暂存载荷包含非常规文件 %q", ErrApplyFailed, relSlash)
		}
		if _, _, ok := AllowedEntryForKind(relSlash, protocol.UpdatePackageKindFull); !ok {
			return fmt.Errorf("%w: 暂存载荷包含白名单之外的文件 %q", ErrApplyFailed, relSlash)
		}
		return nil
	})
	if walkErr != nil {
		if errors.Is(walkErr, ErrApplyFailed) {
			return walkErr
		}
		return fmt.Errorf("%w: 校验暂存载荷失败: %v", ErrApplyFailed, walkErr)
	}

	for _, comp := range plan.Components {
		rel := targetRelPath(comp)
		staged := filepath.Join(absPayload, rel)
		info, lstatErr := os.Lstat(staged)
		if lstatErr != nil || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: 缺少待替换组件载荷 %s", ErrApplyFailed, comp)
		}
	}
	return nil
}

func executeSwaps(plan *ApplyPlanSpec) ([]swapOp, error) {
	var swapped []swapOp
	for _, comp := range plan.Components {
		if comp == TargetVoiceSidecar {
			ops, err := swapVoiceSidecarPreservingVenvs(plan)
			swapped = append(swapped, ops...)
			if err != nil {
				return swapped, err
			}
			continue
		}
		rel := targetRelPath(comp)
		staged := filepath.Join(plan.StagedPayloadDir, rel)
		if _, err := os.Lstat(staged); err != nil {
			return swapped, fmt.Errorf("staged target %s missing: %w", comp, err)
		}
		live := filepath.Join(plan.BaseDir, rel)
		backup := filepath.Join(plan.BackupDir, "program", rel)
		op, hasOp, err := swapSinglePath(staged, live, backup)
		if hasOp {
			swapped = append(swapped, op)
		}
		if err != nil {
			return swapped, fmt.Errorf("swap %s: %w", comp, err)
		}
	}
	return swapped, nil
}

// swapVoiceSidecarPreservingVenvs replaces app/sidecars/voice script entries while strictly preserving
// any legacy .venv/.venv-* directories or __pycache__ that might still reside inside that directory.
// Recording backed-up old entries first and newly installed entries second guarantees reverse rollback
// cleanly handles Windows case-only renames (e.g. Foo.py -> foo.py).
func swapVoiceSidecarPreservingVenvs(plan *ApplyPlanSpec) ([]swapOp, error) {
	rel := targetRelPath(TargetVoiceSidecar)
	stagedDir := filepath.Join(plan.StagedPayloadDir, rel)
	liveDir := filepath.Join(plan.BaseDir, rel)
	backupDir := filepath.Join(plan.BackupDir, "program", rel)

	if err := os.MkdirAll(liveDir, 0o755); err != nil {
		return nil, fmt.Errorf("ensure live voice sidecar dir: %w", err)
	}
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return nil, fmt.Errorf("ensure backup voice sidecar dir: %w", err)
	}

	var ops []swapOp
	liveEntries, err := os.ReadDir(liveDir)
	if err != nil {
		return nil, fmt.Errorf("read live voice sidecar dir: %w", err)
	}
	stagedEntries, err := os.ReadDir(stagedDir)
	if err != nil {
		return nil, fmt.Errorf("read staged voice sidecar dir: %w", err)
	}

	for _, ent := range liveEntries {
		name := ent.Name()
		if isProtectedVoiceSidecarSegment([]string{name}) {
			continue
		}
		livePath := filepath.Join(liveDir, name)
		backupPath := filepath.Join(backupDir, name)
		if err := fsutil.RenameWithRetry(livePath, backupPath); err != nil {
			return ops, fmt.Errorf("backup voice sidecar entry %s: %w", name, err)
		}
		ops = append(ops, swapOp{
			restorePath: livePath,
			backupPath:  backupPath,
			existed:     true,
		})
	}

	for _, ent := range stagedEntries {
		name := ent.Name()
		if isProtectedVoiceSidecarSegment([]string{name}) {
			continue
		}
		stagedPath := filepath.Join(stagedDir, name)
		livePath := filepath.Join(liveDir, name)
		if err := fsutil.RenameWithRetry(stagedPath, livePath); err != nil {
			return ops, fmt.Errorf("install voice sidecar entry %s: %w", name, err)
		}
		ops = append(ops, swapOp{
			installedPath: livePath,
			existed:       false,
		})
	}
	return ops, nil
}

func swapSinglePath(staged, live, backup string) (swapOp, bool, error) {
	existed := false
	if _, err := os.Lstat(live); err == nil {
		existed = true
		if mkErr := os.MkdirAll(filepath.Dir(backup), 0o755); mkErr != nil {
			return swapOp{}, false, mkErr
		}
		if mvErr := fsutil.RenameWithRetry(live, backup); mvErr != nil {
			return swapOp{}, false, fmt.Errorf("backup existing %s: %w", filepath.Base(live), mvErr)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return swapOp{}, false, err
	}

	if err := os.MkdirAll(filepath.Dir(live), 0o755); err != nil {
		if existed {
			if rbErr := fsutil.RenameWithRetry(backup, live); rbErr != nil {
				return swapOp{restorePath: live, backupPath: backup, existed: true}, true, err
			}
		}
		return swapOp{}, false, err
	}
	if err := fsutil.RenameWithRetry(staged, live); err != nil {
		if existed {
			if rbErr := fsutil.RenameWithRetry(backup, live); rbErr != nil {
				return swapOp{restorePath: live, backupPath: backup, existed: true}, true, fmt.Errorf("move staged %s into place: %w", filepath.Base(live), err)
			}
		}
		return swapOp{}, false, fmt.Errorf("move staged %s into place: %w", filepath.Base(live), err)
	}
	return swapOp{
		installedPath: live,
		restorePath:   live,
		backupPath:    backup,
		existed:       existed,
	}, true, nil
}

// rollbackSwaps reverses executed swaps in strict reverse order. On Windows, moving failed new
// binaries aside via RenameWithRetry succeeds far more reliably than direct RemoveAll when an
// antivirus scanner or exiting child briefly holds a handle.
func rollbackSwaps(ops []swapOp, failedNewDir string) error {
	var errs []string
	var movedAside int
	for i := len(ops) - 1; i >= 0; i-- {
		op := ops[i]
		if op.installedPath != "" {
			if _, statErr := os.Lstat(op.installedPath); statErr == nil {
				cleared := false
				if failedNewDir != "" && os.MkdirAll(failedNewDir, 0o755) == nil {
					movedAside++
					aside := filepath.Join(failedNewDir, fmt.Sprintf("%02d-%s", movedAside, filepath.Base(op.installedPath)))
					if mvErr := fsutil.RenameWithRetry(op.installedPath, aside); mvErr == nil {
						cleared = true
					}
				}
				if !cleared {
					if rmErr := os.RemoveAll(op.installedPath); rmErr != nil {
						errs = append(errs, fmt.Sprintf("clear new %s: %v", filepath.Base(op.installedPath), rmErr))
						continue
					}
				}
			}
		}
		if op.existed && op.backupPath != "" && op.restorePath != "" {
			if err := os.MkdirAll(filepath.Dir(op.restorePath), 0o755); err != nil {
				errs = append(errs, fmt.Sprintf("mkdir restore %s: %v", filepath.Base(op.restorePath), err))
				continue
			}
			if err := fsutil.RenameWithRetry(op.backupPath, op.restorePath); err != nil {
				errs = append(errs, fmt.Sprintf("restore %s: %v", filepath.Base(op.restorePath), err))
			}
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	if failedNewDir != "" {
		_ = os.RemoveAll(failedNewDir)
	}
	return nil
}

func restoreDatabaseBackup(backupPath, liveDBPath string) error {
	if _, err := os.Stat(backupPath); err != nil {
		return fmt.Errorf("db backup missing: %w", err)
	}
	_ = os.Remove(liveDBPath + "-wal")
	_ = os.Remove(liveDBPath + "-shm")
	if err := copyFileAtomic(backupPath, liveDBPath, 0o600); err != nil {
		return fmt.Errorf("restore db backup: %w", err)
	}
	return nil
}

func copyFileAtomic(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".copy-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := fsutil.RenameWithRetry(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func pruneOldBackups(backupRoot string, keep int) {
	entries, err := os.ReadDir(backupRoot)
	if err != nil || len(entries) <= keep {
		return
	}
	type dirItem struct {
		path    string
		modTime time.Time
	}
	var dirs []dirItem
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		full := filepath.Join(backupRoot, e.Name())
		if fsutil.IsDirPreserved(full) {
			continue
		}
		info, infoErr := e.Info()
		if infoErr != nil {
			continue
		}
		dirs = append(dirs, dirItem{path: full, modTime: info.ModTime()})
	}
	slices.SortFunc(dirs, func(a, b dirItem) int {
		if a.modTime.After(b.modTime) {
			return -1
		}
		if a.modTime.Before(b.modTime) {
			return 1
		}
		return strings.Compare(b.path, a.path)
	})
	for i := keep; i < len(dirs); i++ {
		_ = os.RemoveAll(dirs[i].path)
	}
}

func resolveRequestedRelaunchBins(baseDir, mode string) []string {
	var candidates []string
	switch mode {
	case "player":
		candidates = []string{petLauncherFilename, "muxiaokui-desktop.exe"}
	case "studio":
		candidates = []string{studioLauncherFilename, "muxiaokui-studio.exe"}
	case "both":
		candidates = []string{petLauncherFilename, studioLauncherFilename, "muxiaokui-desktop.exe", "muxiaokui-studio.exe"}
	default:
		return nil
	}
	var out []string
	for _, name := range candidates {
		p := filepath.Join(baseDir, name)
		if regularFileExists(p) {
			out = append(out, p)
			if mode == "player" || mode == "studio" {
				break
			}
		}
	}
	return out
}
