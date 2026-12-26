package live2d

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

// ImportModelZip validates and extracts a Cubism 4 Live2D .zip archive into live2d/<id>/
// (auto-allocating local-<slug> when requestedID is empty).
func (m *Manager) ImportModelZip(ctx context.Context, zipPath, requestedID, displayName, description string) (protocol.Live2DModelView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.Live2DModelView{}, err
	}
	if reqID := strings.TrimSpace(requestedID); reqID != "" {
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

	zipInfo, err := os.Stat(zipPath)
	if err != nil || zipInfo.IsDir() || zipInfo.Size() <= 0 {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: 压缩包文件不存在或为空", ErrInvalidArchive)
	}
	if zipInfo.Size() > MaxImportZipBytes {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: Live2D 压缩包超出 %dMB 上限", ErrArchiveTooLarge, MaxImportZipBytes/(1024*1024))
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: 无法打开 .zip 压缩包", ErrInvalidArchive)
	}
	defer zr.Close()

	if len(zr.File) > maxImportRawZipEntries {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: 压缩包总条目数超出 %d 上限", ErrInvalidArchive, maxImportRawZipEntries)
	}

	type zipPlan struct {
		file    *zip.File
		normRel string
	}
	var plans []zipPlan
	seenLower := map[string]struct{}{}
	seenDirCase := map[string]string{}
	for _, zf := range zr.File {
		mode := zf.Mode()
		if mode&os.ModeSymlink != 0 {
			return protocol.Live2DModelView{}, fmt.Errorf("%w: 压缩包不允许包含符号链接 %q", ErrInvalidArchive, zf.Name)
		}
		if zf.FileInfo().IsDir() || strings.HasSuffix(zf.Name, "/") {
			continue
		}
		if mode != 0 && !mode.IsRegular() {
			return protocol.Live2DModelView{}, fmt.Errorf("%w: 压缩包包含非常规文件条目 %q", ErrInvalidArchive, zf.Name)
		}
		normRel, ok := normalizeZipRelPath(zf.Name)
		if !ok {
			return protocol.Live2DModelView{}, fmt.Errorf("%w: 压缩包包含非法路径 %q", ErrInvalidArchive, zf.Name)
		}
		if isIgnoredArchiveEntry(normRel) {
			continue
		}
		if len(plans) >= maxImportZipFiles {
			return protocol.Live2DModelView{}, fmt.Errorf("%w: 压缩包文件数超出 %d 上限", ErrInvalidArchive, maxImportZipFiles)
		}
		lower := strings.ToLower(normRel)
		if _, dup := seenLower[lower]; dup {
			return protocol.Live2DModelView{}, fmt.Errorf("%w: 压缩包包含大小写冲突文件 %q", ErrInvalidArchive, normRel)
		}
		if prevDir, conflict := seenDirCase[lower]; conflict {
			return protocol.Live2DModelView{}, fmt.Errorf("%w: 压缩包文件与目录重名冲突 %q / %q", ErrInvalidArchive, normRel, prevDir)
		}
		seenLower[lower] = struct{}{}
		if slash := strings.IndexByte(normRel, '/'); slash > 0 {
			parts := strings.Split(normRel, "/")
			dirPrefix := ""
			for _, seg := range parts[:len(parts)-1] {
				if dirPrefix == "" {
					dirPrefix = seg
				} else {
					dirPrefix += "/" + seg
				}
				lowDir := strings.ToLower(dirPrefix)
				if _, conflict := seenLower[lowDir]; conflict {
					return protocol.Live2DModelView{}, fmt.Errorf("%w: 压缩包目录与文件重名冲突 %q", ErrInvalidArchive, dirPrefix)
				}
				if prev, exists := seenDirCase[lowDir]; exists && prev != dirPrefix {
					return protocol.Live2DModelView{}, fmt.Errorf("%w: 压缩包包含大小写冲突目录 %q 与 %q", ErrInvalidArchive, prev, dirPrefix)
				}
				seenDirCase[lowDir] = dirPrefix
			}
		}
		plans = append(plans, zipPlan{file: zf, normRel: normRel})
	}
	if len(plans) == 0 {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: 压缩包内没有有效文件", ErrInvalidArchive)
	}

	// Strip common single top-level wrapper folder when all files share it (e.g., MyModel/MyModel.model3.json).
	commonTop := findCommonSingleRootDir(func(i int) string { return plans[i].normRel }, len(plans))
	if commonTop != "" {
		prefix := commonTop + "/"
		for i := range plans {
			plans[i].normRel = strings.TrimPrefix(plans[i].normRel, prefix)
		}
	}

	// Validate allowed extensions and total declared size before extracting.
	for _, p := range plans {
		if !isAllowedLive2DImportFile(p.normRel) {
			return protocol.Live2DModelView{}, fmt.Errorf("%w: 不允许的文件类型 %q（仅允许 Live2D 模型、贴图、配置与音频资产）", ErrInvalidArchive, p.normRel)
		}
	}

	stageDir, err := m.CreateStagingDir("import-")
	if err != nil {
		return protocol.Live2DModelView{}, err
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	modelStageDir := filepath.Join(stageDir, "model")
	if err := os.MkdirAll(modelStageDir, 0o755); err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("create staged live2d model dir: %w", err)
	}

	var totalExtracted int64
	for _, p := range plans {
		if err := ctx.Err(); err != nil {
			return protocol.Live2DModelView{}, err
		}
		dstPath, joinErr := safeJoin(modelStageDir, p.normRel)
		if joinErr != nil {
			return protocol.Live2DModelView{}, fmt.Errorf("%w: 路径越界 %q", ErrInvalidArchive, p.normRel)
		}
		if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
			return protocol.Live2DModelView{}, fmt.Errorf("create subdir for live2d import: %w", err)
		}
		remaining := MaxImportUnpackedBytes - totalExtracted
		if remaining <= 0 {
			return protocol.Live2DModelView{}, fmt.Errorf("%w: 压缩包解压总体积超出 200MB 上限", ErrArchiveTooLarge)
		}
		fileLimit := int64(maxImportSingleFile)
		if remaining < fileLimit {
			fileLimit = remaining
		}
		written, extErr := extractZipFileBounded(p.file, dstPath, fileLimit)
		if extErr != nil {
			return protocol.Live2DModelView{}, extErr
		}
		totalExtracted += written
	}

	// Inspect and validate .model3.json + referenced .moc3 and textures inside the staged directory.
	inspected, err := inspectModelDir(stageDir, modelStageDir)
	if err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
	}

	inferredName := strings.TrimSpace(displayName)
	if inferredName == "" {
		inferredName = inferNameFromEntry(inspected.entryRel, commonTop)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if err := os.MkdirAll(m.rootDir, 0o755); err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("ensure live2d root dir: %w", err)
	}
	prevPersisted := m.ActiveModelID(ctx)
	prevEffective := m.resolveEffectiveActiveIDLocked(ctx)
	targetID, err := m.resolveImportTargetIDLocked(requestedID, inferredName, inspected.entryRel)
	if err != nil {
		return protocol.Live2DModelView{}, err
	}

	meta := modelMeta{
		ID:          targetID,
		Name:        inferredName,
		Description: strings.TrimSpace(description),
		EntryFile:   inspected.entryRel,
	}
	if err := writeModelMetaAtomic(modelStageDir, meta); err != nil {
		return protocol.Live2DModelView{}, err
	}

	targetDir, err := safeJoin(m.rootDir, targetID)
	if err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: %w", ErrInvalidModelID, err)
	}
	if _, statErr := os.Lstat(targetDir); statErr == nil {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: %s", ErrModelAlreadyExists, targetID)
	}
	if err := fsutil.RenameWithRetry(modelStageDir, targetDir); err != nil {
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

// ExportModelToZip streams all validated files of modelID into zw under zipPrefix (e.g. "live2d/model").
func (m *Manager) ExportModelToZip(ctx context.Context, modelID string, zw *zip.Writer, zipPrefix string) (protocol.Live2DModelView, error) {
	id := strings.TrimSpace(modelID)
	if err := m.ValidateModelID(id); err != nil {
		return protocol.Live2DModelView{}, err
	}
	m.mu.RLock()
	modelDir, err := m.resolveValidModelDirLocked(id)
	if err != nil {
		m.mu.RUnlock()
		return protocol.Live2DModelView{}, err
	}
	prefs := m.prefs.ReadDisplayPrefs(ctx)
	activeID := m.resolveEffectiveActiveIDLocked(ctx)
	view, err := m.loadModelViewLocked(id, activeID, prefs, m.prefs.ReadLabelsPrefs(ctx))
	m.mu.RUnlock()
	if err != nil {
		return protocol.Live2DModelView{}, err
	}

	realRoot, err := filepath.EvalSymlinks(modelDir)
	if err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("resolve model dir: %w", err)
	}
	cleanPrefix := strings.Trim(strings.ReplaceAll(strings.TrimSpace(zipPrefix), "\\", "/"), "/")

	type fileToPack struct {
		zipName  string
		realPath string
	}
	var files []fileToPack
	walkErr := filepath.WalkDir(modelDir, func(p string, d os.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && p != modelDir {
				return filepath.SkipDir
			}
			return nil
		}
		rel, rErr := filepath.Rel(modelDir, p)
		if rErr != nil {
			return rErr
		}
		normRel := filepath.ToSlash(rel)
		if isIgnoredArchiveEntry(normRel) || !isAllowedLive2DImportFile(normRel) {
			return nil
		}
		realFile, evalErr := filepath.EvalSymlinks(p)
		if evalErr != nil || !isSubpath(realRoot, realFile) {
			return nil
		}
		entryName := normRel
		if cleanPrefix != "" {
			entryName = cleanPrefix + "/" + normRel
		}
		files = append(files, fileToPack{zipName: entryName, realPath: realFile})
		return nil
	})
	if walkErr != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("scan live2d model for export: %w", walkErr)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].zipName < files[j].zipName })
	for _, fp := range files {
		if err := ctx.Err(); err != nil {
			return protocol.Live2DModelView{}, err
		}
		f, oErr := os.Open(fp.realPath)
		if oErr != nil {
			return protocol.Live2DModelView{}, oErr
		}
		info, sErr := f.Stat()
		if sErr != nil || info.IsDir() {
			_ = f.Close()
			continue
		}
		hdr, hErr := zip.FileInfoHeader(info)
		if hErr != nil {
			_ = f.Close()
			return protocol.Live2DModelView{}, hErr
		}
		hdr.Name = fp.zipName
		hdr.Method = zip.Deflate
		dst, cErr := zw.CreateHeader(hdr)
		if cErr != nil {
			_ = f.Close()
			return protocol.Live2DModelView{}, cErr
		}
		_, cpErr := io.Copy(dst, f)
		_ = f.Close()
		if cpErr != nil {
			return protocol.Live2DModelView{}, cpErr
		}
	}
	metaRaw, mErr := json.MarshalIndent(modelMeta{
		ID:          view.ID,
		Name:        view.Name,
		Description: view.Description,
		EntryFile:   view.EntryFile,
	}, "", "  ")
	if mErr != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("marshal live2d meta for export: %w", mErr)
	}
	metaZipName := metaFileName
	if cleanPrefix != "" {
		metaZipName = cleanPrefix + "/" + metaFileName
	}
	metaDst, cErr := zw.CreateHeader(&zip.FileHeader{
		Name:   metaZipName,
		Method: zip.Deflate,
	})
	if cErr != nil {
		return protocol.Live2DModelView{}, cErr
	}
	if _, wErr := metaDst.Write(append(metaRaw, '\n')); wErr != nil {
		return protocol.Live2DModelView{}, wErr
	}
	return view, nil
}

func extractZipFileBounded(zf *zip.File, dstPath string, limit int64) (int64, error) {
	rc, err := zf.Open()
	if err != nil {
		return 0, fmt.Errorf("%w: 打开压缩条目 %q 失败", ErrInvalidArchive, zf.Name)
	}
	defer rc.Close()

	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, fmt.Errorf("create unpacked live2d file: %w", err)
	}
	n, copyErr := io.Copy(out, io.LimitReader(rc, limit+1))
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("%w: 解压条目 %q 失败", ErrInvalidArchive, zf.Name)
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return 0, closeErr
	}
	if n > limit {
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("%w: 条目 %q 解压体积超出限制", ErrArchiveTooLarge, zf.Name)
	}
	return n, nil
}
