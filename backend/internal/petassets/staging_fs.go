package petassets

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"muxiaokui-companion/internal/fsutil"
)

var petAssetsStaleStagingPrefixes = []string{"item-", "anim-", "delete-", "bundle-assets-", "discard-"}

func (m *Manager) ensureRootStructureLocked(subDir string) error {
	if err := os.MkdirAll(m.rootDir, 0o755); err != nil {
		return fmt.Errorf("create pet assets root dir: %w", err)
	}
	if info, err := os.Lstat(m.rootDir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: 素材根目录无效", ErrInvalidFilePath)
	}
	subPath := filepath.Join(m.rootDir, subDir)
	if err := os.MkdirAll(subPath, 0o755); err != nil {
		return fmt.Errorf("create pet assets %s dir: %w", subDir, err)
	}
	if info, err := os.Lstat(subPath); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: 素材子目录无效", ErrInvalidFilePath)
	}
	realRoot, err := filepath.EvalSymlinks(m.rootDir)
	if err != nil {
		return fmt.Errorf("resolve pet assets root: %w", err)
	}
	realSub, err := filepath.EvalSymlinks(subPath)
	if err != nil || !isSubpath(realRoot, realSub) {
		return fmt.Errorf("%w: 素材子目录越界", ErrInvalidFilePath)
	}
	return nil
}

func (m *Manager) createStagingDirLocked(prefix string) (string, error) {
	if err := os.MkdirAll(m.rootDir, 0o755); err != nil {
		return "", fmt.Errorf("ensure pet assets root: %w", err)
	}
	if rootInfo, err := os.Lstat(m.rootDir); err != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: 素材根目录无效", ErrInvalidFilePath)
	}
	stageRoot := filepath.Join(m.rootDir, ".staging")
	if info, err := os.Lstat(stageRoot); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: 暂存目录不允许为符号链接或非常规目录", ErrInvalidFilePath)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("stat pet assets staging root: %w", err)
	} else if mkErr := os.MkdirAll(stageRoot, 0o755); mkErr != nil {
		return "", fmt.Errorf("ensure pet assets staging root: %w", mkErr)
	}
	if info, err := os.Lstat(stageRoot); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: 暂存目录校验失败", ErrInvalidFilePath)
	}
	realRoot, err := filepath.EvalSymlinks(m.rootDir)
	if err != nil {
		return "", fmt.Errorf("resolve pet assets root: %w", err)
	}
	realStageRoot, err := filepath.EvalSymlinks(stageRoot)
	if err != nil || !isSubpath(realRoot, realStageRoot) {
		return "", fmt.Errorf("%w: 暂存目录越界", ErrInvalidFilePath)
	}
	fsutil.PruneStaleStagingDirs(realStageRoot, fsutil.StaleStagingAge, petAssetsStaleStagingPrefixes)
	return os.MkdirTemp(realStageRoot, prefix)
}

// restoreOrPreserveDir attempts to restore a staged backup directory back to origDir.
// Only when restore succeeds is stageDir removed; on failure the backup is preserved under
// .staging/preserved-* (or stageDir is pinned with sentinel) and the rollback error is returned.
func restoreOrPreserveDir(trashDir, origDir, stageDir, label string) error {
	if rbErr := fsutil.RenameWithRetry(trashDir, origDir); rbErr != nil {
		stageRoot := filepath.Dir(stageDir)
		if _, movedOut := fsutil.PreserveBackupDir(stageRoot, trashDir, label, false); movedOut {
			_ = os.RemoveAll(stageDir)
		} else {
			fsutil.PreserveStageDir(stageDir, false)
		}
		return rbErr
	}
	_ = os.RemoveAll(stageDir)
	return nil
}

func (m *Manager) stageDeleteAssetDirLocked(categoryDir, assetID string) (origDir, trashAssetDir, stageDir string, moved bool, err error) {
	catPath := filepath.Join(m.rootDir, categoryDir)
	assetDir, joinErr := safeJoin(catPath, assetID)
	if joinErr != nil {
		return "", "", "", false, fmt.Errorf("%w: 素材目录无效", ErrInvalidAssetID)
	}
	info, statErr := os.Lstat(assetDir)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return assetDir, "", "", false, nil
		}
		return "", "", "", false, fmt.Errorf("stat asset dir: %w", statErr)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", "", "", false, fmt.Errorf("%w: 素材目录包含非法符号链接", ErrInvalidFilePath)
	}
	realRoot, evalErr := filepath.EvalSymlinks(m.rootDir)
	if evalErr != nil {
		return "", "", "", false, fmt.Errorf("resolve pet assets root: %w", evalErr)
	}
	realAssetDir, evalErr := filepath.EvalSymlinks(assetDir)
	if evalErr != nil || !isSubpath(realRoot, realAssetDir) {
		return "", "", "", false, fmt.Errorf("%w: 素材目录越界", ErrInvalidFilePath)
	}
	stageDir, stageErr := m.createStagingDirLocked("delete-")
	if stageErr != nil {
		return "", "", "", false, stageErr
	}
	trashAssetDir = filepath.Join(stageDir, assetID)
	if renameErr := fsutil.RenameWithRetry(realAssetDir, trashAssetDir); renameErr != nil {
		_ = os.RemoveAll(stageDir)
		return "", "", "", false, fmt.Errorf("%w: 素材文件正被占用，请稍后重试", ErrAssetBusy)
	}
	return realAssetDir, trashAssetDir, stageDir, true, nil
}

func writeStagedFrames(stagedDir string, validated []validatedFrame) ([]assetFrameRecord, error) {
	if err := os.MkdirAll(stagedDir, 0o755); err != nil {
		return nil, fmt.Errorf("create staged asset dir: %w", err)
	}
	frameRecords := make([]assetFrameRecord, 0, len(validated))
	for _, vf := range validated {
		dst := filepath.Join(stagedDir, vf.filename)
		if err := os.WriteFile(dst, vf.data, 0o644); err != nil {
			return nil, fmt.Errorf("write staged asset frame %s: %w", vf.filename, err)
		}
		frameRecords = append(frameRecords, assetFrameRecord{
			Filename:  vf.filename,
			MimeType:  vf.mimeType,
			Width:     vf.width,
			Height:    vf.height,
			SizeBytes: int64(len(vf.data)),
		})
	}
	return frameRecords, nil
}

func (m *Manager) replaceAssetFramesLocked(categoryDir, assetID, stagePrefix string, validated []validatedFrame) (records []assetFrameRecord, trashStageDir string, rollback func() error, err error) {
	newStageDir, err := m.createStagingDirLocked(stagePrefix)
	if err != nil {
		return nil, "", nil, err
	}
	stagedNewDir := filepath.Join(newStageDir, assetID)
	records, err = writeStagedFrames(stagedNewDir, validated)
	if err != nil {
		_ = os.RemoveAll(newStageDir)
		return nil, "", nil, err
	}

	origDir, trashAssetDir, oldStageDir, movedOld, delErr := m.stageDeleteAssetDirLocked(categoryDir, assetID)
	if delErr != nil {
		_ = os.RemoveAll(newStageDir)
		return nil, "", nil, delErr
	}

	targetDir, joinErr := safeJoin(filepath.Join(m.rootDir, categoryDir), assetID)
	if joinErr != nil {
		_ = os.RemoveAll(newStageDir)
		if movedOld {
			if rbErr := restoreOrPreserveDir(trashAssetDir, origDir, oldStageDir, "replace-"+assetID); rbErr != nil {
				return nil, "", nil, fmt.Errorf("%w: %w (rollback failed: %v; backup preserved)", ErrInvalidAssetID, joinErr, rbErr)
			}
		}
		return nil, "", nil, fmt.Errorf("%w: %w", ErrInvalidAssetID, joinErr)
	}
	if renameErr := fsutil.RenameWithRetry(stagedNewDir, targetDir); renameErr != nil {
		_ = os.RemoveAll(newStageDir)
		if movedOld {
			if rbErr := restoreOrPreserveDir(trashAssetDir, origDir, oldStageDir, "replace-"+assetID); rbErr != nil {
				return nil, "", nil, fmt.Errorf("%w: 替换素材目录失败且回滚失败（%v），旧素材备份已保留", ErrAssetBusy, rbErr)
			}
		}
		return nil, "", nil, fmt.Errorf("%w: 替换素材目录失败", ErrAssetBusy)
	}
	_ = os.RemoveAll(newStageDir)

	rollback = func() error {
		var cleanupErr error
		if rmErr := os.RemoveAll(targetDir); rmErr != nil {
			if _, statErr := os.Lstat(targetDir); statErr == nil {
				discardDir := oldStageDir
				if discardDir == "" {
					discardDir = filepath.Join(m.rootDir, ".staging")
					_ = os.MkdirAll(discardDir, 0o755)
				}
				if mvErr := fsutil.RenameWithRetry(targetDir, filepath.Join(discardDir, "discard-"+randomHex(4))); mvErr != nil {
					cleanupErr = fmt.Errorf("remove uncommitted %s dir: %w (move aside: %v)", assetID, rmErr, mvErr)
				}
			}
		}
		if movedOld {
			if rbErr := restoreOrPreserveDir(trashAssetDir, origDir, oldStageDir, "replace-"+assetID); rbErr != nil {
				return errors.Join(cleanupErr, rbErr)
			}
		}
		return cleanupErr
	}
	return records, oldStageDir, rollback, nil
}
