package live2d

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

// ImportModelFromDir validates and installs a pre-extracted Live2D model directory.
// When overwriteExisting is true and targetID already exists, the existing model directory is atomically replaced.
func (m *Manager) ImportModelFromDir(
	ctx context.Context,
	srcDir, requestedID, displayName, description string,
	overwriteExisting bool,
) (protocol.Live2DModelView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.Live2DModelView{}, err
	}
	reqID := strings.TrimSpace(requestedID)
	if reqID != "" {
		if err := m.ValidateModelID(reqID); err != nil {
			return protocol.Live2DModelView{}, err
		}
	}
	if utf8.RuneCountInString(strings.TrimSpace(displayName)) > maxNameRunes {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: 模型名称不能超过 %d 字符", ErrInvalidArchive, maxNameRunes)
	}
	if utf8.RuneCountInString(strings.TrimSpace(description)) > maxDescriptionRunes {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: 模型简介不能超过 %d 字符", ErrInvalidArchive, maxDescriptionRunes)
	}

	stageDir, err := m.CreateStagingDir("bundle-import-")
	if err != nil {
		return protocol.Live2DModelView{}, err
	}
	preserveStage := false
	defer func() {
		if preserveStage {
			fsutil.PreserveStageDir(stageDir, false)
			return
		}
		_ = os.RemoveAll(stageDir)
	}()

	modelStageDir := filepath.Join(stageDir, "model")
	if err := os.MkdirAll(modelStageDir, 0o755); err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("create staged live2d model dir: %w", err)
	}

	var totalBytes int64
	var fileCount int
	srcReal, err := filepath.EvalSymlinks(srcDir)
	if err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: 模型来源目录无效", ErrInvalidArchive)
	}
	copyErr := filepath.WalkDir(srcDir, func(p string, d os.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: 模型目录不允许包含符号链接", ErrInvalidArchive)
		}
		if d.IsDir() {
			return nil
		}
		rel, rErr := filepath.Rel(srcDir, p)
		if rErr != nil {
			return rErr
		}
		normRel, ok := normalizeZipRelPath(filepath.ToSlash(rel))
		if !ok || isIgnoredArchiveEntry(normRel) {
			return nil
		}
		if strings.EqualFold(normRel, metaFileName) {
			return nil
		}
		if !isAllowedLive2DImportFile(normRel) {
			return fmt.Errorf("%w: 不允许的模型文件 %q", ErrInvalidArchive, normRel)
		}
		realP, evalErr := filepath.EvalSymlinks(p)
		if evalErr != nil || !isSubpath(srcReal, realP) {
			return fmt.Errorf("%w: 模型文件路径越界", ErrInvalidArchive)
		}
		fileCount++
		if fileCount > maxImportZipFiles {
			return fmt.Errorf("%w: 模型文件数超出 %d 上限", ErrInvalidArchive, maxImportZipFiles)
		}
		info, sErr := os.Stat(realP)
		if sErr != nil || info.IsDir() {
			return fmt.Errorf("%w: 模型文件不可读 %q", ErrInvalidArchive, normRel)
		}
		if info.Size() > maxImportSingleFile || totalBytes+info.Size() > MaxImportUnpackedBytes {
			return fmt.Errorf("%w: 模型总体积超出上限", ErrArchiveTooLarge)
		}
		totalBytes += info.Size()
		dstPath, jErr := safeJoin(modelStageDir, normRel)
		if jErr != nil {
			return fmt.Errorf("%w: 路径越界 %q", ErrInvalidArchive, normRel)
		}
		if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
			return err
		}
		return copyFileStreaming(realP, dstPath)
	})
	if copyErr != nil {
		return protocol.Live2DModelView{}, copyErr
	}
	if fileCount == 0 {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: 模型目录为空", ErrInvalidArchive)
	}

	inspected, err := inspectModelDir(stageDir, modelStageDir)
	if err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
	}
	existingMeta := readModelMeta(srcDir, reqID, inspected.entryRel)
	inferredName := strings.TrimSpace(displayName)
	if inferredName == "" {
		inferredName = strings.TrimSpace(existingMeta.Name)
	}
	if inferredName == "" {
		inferredName = inferNameFromEntry(inspected.entryRel, "")
	}
	finalDesc := strings.TrimSpace(description)
	if finalDesc == "" {
		finalDesc = strings.TrimSpace(existingMeta.Description)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.MkdirAll(m.rootDir, 0o755); err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("ensure live2d root dir: %w", err)
	}
	prevPersisted := m.ActiveModelID(ctx)
	prevEffective := m.resolveEffectiveActiveIDLocked(ctx)

	var targetID string
	if reqID != "" {
		targetDirCheck, jErr := safeJoin(m.rootDir, reqID)
		if jErr != nil {
			return protocol.Live2DModelView{}, fmt.Errorf("%w: %w", ErrInvalidModelID, jErr)
		}
		if _, statErr := os.Lstat(targetDirCheck); statErr == nil {
			if !overwriteExisting {
				targetID, err = m.resolveImportTargetIDLocked("", inferredName, inspected.entryRel)
				if err != nil {
					return protocol.Live2DModelView{}, err
				}
			} else {
				targetID = reqID
			}
		} else {
			targetID = reqID
		}
	} else {
		targetID, err = m.resolveImportTargetIDLocked("", inferredName, inspected.entryRel)
		if err != nil {
			return protocol.Live2DModelView{}, err
		}
	}

	meta := modelMeta{
		ID:          targetID,
		Name:        inferredName,
		Description: finalDesc,
		EntryFile:   inspected.entryRel,
	}
	if err := writeModelMetaAtomic(modelStageDir, meta); err != nil {
		return protocol.Live2DModelView{}, err
	}

	targetDir, err := safeJoin(m.rootDir, targetID)
	if err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: %w", ErrInvalidModelID, err)
	}
	backupDir := ""
	if _, statErr := os.Lstat(targetDir); statErr == nil {
		if !overwriteExisting {
			return protocol.Live2DModelView{}, fmt.Errorf("%w: %s", ErrModelAlreadyExists, targetID)
		}
		backupDir = filepath.Join(stageDir, "backup-"+targetID)
		if err := fsutil.RenameWithRetry(targetDir, backupDir); err != nil {
			return protocol.Live2DModelView{}, fmt.Errorf("backup existing live2d model: %w", err)
		}
	}
	if err := fsutil.RenameWithRetry(modelStageDir, targetDir); err != nil {
		if backupDir != "" {
			// Roll back original model directory on swap failure; never let defer RemoveAll wipe backup.
			if rbErr := fsutil.RenameWithRetry(backupDir, targetDir); rbErr != nil {
				stageRoot := filepath.Dir(stageDir)
				if _, movedOut := fsutil.PreserveBackupDir(stageRoot, backupDir, "backup-"+targetID, false); !movedOut {
					preserveStage = true
				}
				return protocol.Live2DModelView{}, fmt.Errorf("commit imported live2d model (%w) and rollback failed (%v); backup preserved", err, rbErr)
			}
		}
		return protocol.Live2DModelView{}, fmt.Errorf("commit imported live2d model: %w", err)
	}
	m.inspectCache.Invalidate(targetID)
	if prevEffective != "" && !strings.EqualFold(prevEffective, targetID) && !strings.EqualFold(prevPersisted, prevEffective) {
		_ = m.prefs.TrySetActiveModelID(ctx, prevEffective)
	}

	prefs := m.prefs.ReadDisplayPrefs(ctx)
	activeID := m.resolveEffectiveActiveIDLocked(ctx)
	return m.loadModelViewLocked(targetID, activeID, prefs, m.prefs.ReadLabelsPrefs(ctx))
}

func (m *Manager) resolveImportTargetIDLocked(requestedID, name, entryRel string) (string, error) {
	if reqID := strings.TrimSpace(requestedID); reqID != "" {
		targetDir, err := safeJoin(m.rootDir, reqID)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrInvalidModelID, err)
		}
		if _, statErr := os.Lstat(targetDir); statErr == nil {
			return "", fmt.Errorf("%w: 模型标识 %s 已存在，请换一个 ID", ErrModelAlreadyExists, reqID)
		}
		return reqID, nil
	}
	slug := slugifyForID(name)
	if slug == "" {
		slug = slugifyForID(inferNameFromEntry(entryRel, ""))
	}
	if slug == "" {
		slug = "model"
	}
	base := privateModelPrefix + slug
	if len(base) > 54 {
		base = strings.TrimRight(base[:54], "-_")
	}
	if _, err := os.Lstat(filepath.Join(m.rootDir, base)); os.IsNotExist(err) {
		return base, nil
	}
	for i := 0; i < 8; i++ {
		cand := fmt.Sprintf("%s-%s", base, randomHex(3))
		if _, err := os.Lstat(filepath.Join(m.rootDir, cand)); os.IsNotExist(err) {
			return cand, nil
		}
	}
	return fmt.Sprintf("%s-%d", privateModelPrefix+"model", time.Now().Unix()%100000), nil
}

func copyFileStreaming(srcPath, dstPath string) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, cpErr := io.Copy(out, in)
	closeErr := out.Close()
	if cpErr != nil {
		_ = os.Remove(dstPath)
		return cpErr
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return closeErr
	}
	return nil
}
