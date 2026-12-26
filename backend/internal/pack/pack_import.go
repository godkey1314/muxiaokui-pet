package pack

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

// ImportPackZip securely unpacks, validates, and atomically installs a character pack .zip as a private local-* pack.
func (l *Loader) ImportPackZip(ctx context.Context, zipPath, requestedID string) (protocol.CharacterPackView, error) {
	return l.ImportPackZipWithOptions(ctx, zipPath, requestedID, false)
}

// ImportPackZipWithOptions securely unpacks, validates, and atomically installs a character pack .zip.
// When overwriteExisting is true and requestedID names an existing private local-* pack, the old directory
// is atomically swapped via a same-volume staging backup with rollback on rename failure.
func (l *Loader) ImportPackZipWithOptions(ctx context.Context, zipPath, requestedID string, overwriteExisting bool) (protocol.CharacterPackView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.CharacterPackView{}, err
	}
	if reqID := strings.TrimSpace(requestedID); reqID != "" {
		if err := l.ValidateWritablePackID(reqID); err != nil {
			return protocol.CharacterPackView{}, err
		}
	}

	zipInfo, err := os.Stat(zipPath)
	if err != nil || zipInfo.IsDir() || zipInfo.Size() <= 0 {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: 压缩包为空或无法读取", ErrUnsafeArchive)
	}
	if zipInfo.Size() > MaxImportZipBytes {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: 压缩包体积超出 256MB 上限", ErrMediaTooLarge)
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: 无效的 ZIP 文件", ErrUnsafeArchive)
	}
	defer zr.Close()

	if len(zr.File) == 0 {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: ZIP 压缩包为空", ErrUnsafeArchive)
	}
	if len(zr.File) > maxImportZipFiles {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: ZIP 文件条目数量超过上限（%d）", ErrUnsafeArchive, maxImportZipFiles)
	}

	// Pre-scan paths to block zip-slip, symlinks, non-whitelisted files, and detect optional single top-level wrapper dir.
	type normalizedZipItem struct {
		file  *zip.File
		parts []string
	}
	fileItems := make([]normalizedZipItem, 0, len(zr.File))
	for _, zf := range zr.File {
		mode := zf.Mode()
		if mode&os.ModeSymlink != 0 {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: 禁止包含符号链接条目 %q", ErrUnsafeArchive, zf.Name)
		}
		if !zf.FileInfo().IsDir() && mode != 0 && !mode.IsRegular() {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: 包含非普通文件条目 %q", ErrUnsafeArchive, zf.Name)
		}
		parts, isDir, ok := parseSafeZipPathParts(zf.Name)
		if !ok {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: 检测到非法路径或路径穿越 %q", ErrUnsafeArchive, zf.Name)
		}
		if isDir || zf.FileInfo().IsDir() {
			continue
		}
		// Ignore macOS metadata artifacts only? No — fail closed on unexpected files; only allow clean pack contents.
		fileItems = append(fileItems, normalizedZipItem{file: zf, parts: parts})
	}
	if len(fileItems) == 0 {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: ZIP 压缩包中不含有效文件", ErrUnsafeArchive)
	}

	// Detect optional single top-level wrapper folder (e.g. mypack/manifest.json).
	stripTop := false
	hasRootManifest := false
	for _, item := range fileItems {
		if len(item.parts) == 1 && strings.EqualFold(item.parts[0], "manifest.json") {
			hasRootManifest = true
			break
		}
	}
	if !hasRootManifest && len(fileItems[0].parts) >= 2 {
		commonTop := fileItems[0].parts[0]
		allShareTop := true
		for _, item := range fileItems {
			if len(item.parts) < 2 || item.parts[0] != commonTop {
				allShareTop = false
				break
			}
		}
		if allShareTop {
			stripTop = true
		}
	}

	stageDir, err := l.createStagingDir("import-")
	if err != nil {
		return protocol.CharacterPackView{}, err
	}
	preserveStage := false
	defer func() {
		if preserveStage {
			fsutil.PreserveStageDir(stageDir, true)
			return
		}
		_ = os.RemoveAll(stageDir)
	}()

	packStageDir := filepath.Join(stageDir, "pack")
	if err := os.MkdirAll(packStageDir, 0o755); err != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("create import staging dir: %w", err)
	}

	seenRelLower := map[string]struct{}{}
	var totalUnpacked int64
	hasManifest := false

	for _, item := range fileItems {
		if err := ctx.Err(); err != nil {
			return protocol.CharacterPackView{}, err
		}
		parts := item.parts
		if stripTop {
			parts = parts[1:]
		}
		if len(parts) == 0 {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: 检测到空文件路径", ErrUnsafeArchive)
		}
		rel := strings.Join(parts, "/")
		lowerRel := strings.ToLower(rel)
		if _, dup := seenRelLower[lowerRel]; dup {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: 检测到重复或大小写冲突文件 %q", ErrUnsafeArchive, rel)
		}
		seenRelLower[lowerRel] = struct{}{}

		perFileLimit, allowed := allowedImportFileLimit(rel)
		if !allowed {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: 包含不支持的文件类型 %q", ErrUnsafeArchive, rel)
		}
		if lowerRel == "manifest.json" {
			hasManifest = true
			// Canonicalize casing on disk so case-sensitive filesystems always find manifest.json.
			rel = "manifest.json"
		} else if lowerRel == voicePackDirName+"/"+voicePackScriptsFilename {
			rel = voicePackDirName + "/" + voicePackScriptsFilename
		} else if strings.HasPrefix(lowerRel, voicePackDirName+"/"+voicePackAudioDirName+"/") {
			base := rel[len(voicePackDirName+"/"+voicePackAudioDirName+"/"):]
			rel = voicePackDirName + "/" + voicePackAudioDirName + "/" + base
		}

		dstPath, joinErr := safeJoin(packStageDir, rel)
		if joinErr != nil {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: %q", ErrUnsafeArchive, rel)
		}
		if mkErr := os.MkdirAll(filepath.Dir(dstPath), 0o755); mkErr != nil {
			return protocol.CharacterPackView{}, fmt.Errorf("prepare unpack dir: %w", mkErr)
		}

		remainingTotal := MaxImportUnpackedBytes - totalUnpacked
		if remainingTotal <= 0 {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: 压缩包解压总大小超过 300MB 上限", ErrMediaTooLarge)
		}
		effectiveLimit := perFileLimit
		if remainingTotal < effectiveLimit {
			effectiveLimit = remainingTotal
		}

		written, extractErr := extractZipFileBounded(item.file, dstPath, effectiveLimit)
		if extractErr != nil {
			return protocol.CharacterPackView{}, extractErr
		}
		totalUnpacked += written
	}

	if !hasManifest {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: 压缩包缺少 manifest.json", ErrUnsafeArchive)
	}

	// Parse and strictly validate manifest + referenced media inside packStageDir (reject unreferenced orphan files).
	manifestRaw, err := os.ReadFile(filepath.Join(packStageDir, "manifest.json"))
	if err != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: 读取 manifest.json 失败", ErrUnsafeArchive)
	}
	var m Manifest
	if err := json.Unmarshal(manifestRaw, &m); err != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: manifest.json 格式无效", ErrUnsafeArchive)
	}
	m.Name = fallbackName(m.Name, m.ID)
	m.Version = fallbackVersion(m.Version)
	// Discard untrusted archive-supplied media metadata; derive real dimensions/WAV/video specs locally.
	m.Media.Meta = nil
	if err := validateManifestTextFields(m.Name, m.Description, m.SystemPrompt, m.Voice.RefText); err != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: %v", ErrUnsafeArchive, err)
	}
	douyinURL, err := normalizeDouyinURL(m.DouyinURL)
	if err != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: %v", ErrUnsafeArchive, err)
	}
	m.DouyinURL = douyinURL

	referencedLower, err := l.validateImportedManifestMedia(ctx, stageDir, packStageDir, &m)
	if err != nil {
		return protocol.CharacterPackView{}, err
	}
	if err := l.validateImportedVoicePack(stageDir, packStageDir, seenRelLower, referencedLower); err != nil {
		return protocol.CharacterPackView{}, err
	}
	for relLower := range seenRelLower {
		if relLower == "manifest.json" {
			continue
		}
		if _, ok := referencedLower[relLower]; !ok {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: 压缩包包含未在 manifest.json 中声明的多余文件 %q", ErrUnsafeArchive, relLower)
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	targetID, err := l.resolveImportTargetIDLocked(requestedID, m.ID, overwriteExisting)
	if err != nil {
		return protocol.CharacterPackView{}, err
	}
	m.ID = targetID
	if err := writeManifestAtomic(packStageDir, m); err != nil {
		return protocol.CharacterPackView{}, err
	}

	finalDir, err := safeJoin(l.packsDir, targetID)
	if err != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: %w", ErrInvalidPackID, err)
	}
	backupDir := ""
	if overwriteExisting {
		if _, statErr := os.Lstat(finalDir); statErr == nil {
			backupDir = filepath.Join(stageDir, "backup-"+targetID)
			if rErr := fsutil.RenameWithRetry(finalDir, backupDir); rErr != nil {
				return protocol.CharacterPackView{}, fmt.Errorf("%w: 无法覆盖正在使用的角色包目录", ErrPackBusy)
			}
		}
	}
	if err := fsutil.RenameWithRetry(packStageDir, finalDir); err != nil {
		if backupDir != "" {
			// Roll back original pack directory on swap failure; never let defer RemoveAll wipe backup.
			if rbErr := fsutil.RenameWithRetry(backupDir, finalDir); rbErr != nil {
				packsRoot := filepath.Dir(stageDir)
				if _, movedOut := fsutil.PreserveBackupDir(packsRoot, backupDir, "backup-"+targetID, true); !movedOut {
					preserveStage = true
				}
				return protocol.CharacterPackView{}, fmt.Errorf("commit imported pack (%w) and rollback failed (%v); backup preserved", err, rbErr)
			}
		}
		return protocol.CharacterPackView{}, fmt.Errorf("commit imported pack: %w", err)
	}
	return l.buildPackViewLocked(targetID, m, finalDir, l.activePackIDLocked(ctx)), nil
}

func extractZipFileBounded(zf *zip.File, dstPath string, limit int64) (int64, error) {
	rc, err := zf.Open()
	if err != nil {
		return 0, fmt.Errorf("%w: 打开压缩条目 %q 失败", ErrUnsafeArchive, zf.Name)
	}
	defer rc.Close()

	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, fmt.Errorf("create unpacked file: %w", err)
	}
	n, copyErr := io.Copy(out, io.LimitReader(rc, limit+1))
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("%w: 解压条目 %q 失败", ErrUnsafeArchive, zf.Name)
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return 0, closeErr
	}
	if n > limit {
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("%w: 压缩包条目 %q 解压后体积超限（疑似 zip-bomb）", ErrMediaTooLarge, zf.Name)
	}
	return n, nil
}

func (l *Loader) validateImportedManifestMedia(ctx context.Context, stageRoot, packStageDir string, m *Manifest) (map[string]struct{}, error) {
	referenced := map[string]struct{}{}
	meta := map[string]MediaMeta{}

	if relBg := strings.TrimSpace(m.Media.Backdrop); relBg != "" {
		_, kind, maxSz, ok := allowedBackdropSpec(relBg)
		if !ok {
			return nil, fmt.Errorf("%w: manifest.media.backdrop 扩展名非法 %q", ErrUnsafeArchive, relBg)
		}
		p, err := resolveContainedFile(stageRoot, packStageDir, relBg)
		if err != nil {
			return nil, fmt.Errorf("%w: manifest.media.backdrop 文件缺失或越界", ErrUnsafeArchive)
		}
		info, sErr := os.Stat(p)
		if sErr != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxSz {
			return nil, fmt.Errorf("%w: manifest.media.backdrop 文件体积无效", ErrUnsafeArchive)
		}
		if kind == "image" {
			w, h, err := validateImageFile(p, filepath.Ext(relBg))
			if err != nil {
				return nil, fmt.Errorf("%w: manifest.media.backdrop 图片校验失败", ErrUnsafeArchive)
			}
			meta["backdrop"] = MediaMeta{Width: w, Height: h}
		} else {
			if err := validateVideoMagic(p); err != nil {
				return nil, fmt.Errorf("%w: manifest.media.backdrop 视频校验失败", ErrUnsafeArchive)
			}
			if vm, ok := l.transcoder.ProbeVideoMeta(ctx, p); ok {
				meta["backdrop"] = vm
			}
		}
		cleanRel := filepath.ToSlash(filepath.Clean(filepath.FromSlash(relBg)))
		m.Media.Backdrop = cleanRel
		referenced[strings.ToLower(cleanRel)] = struct{}{}
	}
	if relAudio := strings.TrimSpace(m.Voice.RefAudio); relAudio != "" {
		if strings.ToLower(filepath.Ext(relAudio)) != ".wav" {
			return nil, fmt.Errorf("%w: manifest.voice.refAudio 必须是标准 .wav 文件", ErrUnsafeArchive)
		}
		p, err := resolveContainedFile(stageRoot, packStageDir, relAudio)
		if err != nil {
			return nil, fmt.Errorf("%w: manifest.voice.refAudio 文件缺失或越界", ErrUnsafeArchive)
		}
		wavInfo, err := inspectImportRefWAV(p)
		if err != nil {
			return nil, fmt.Errorf("%w: manifest.voice.refAudio 必须是 8~48kHz 非静音标准 16-bit PCM WAV", ErrUnsafeArchive)
		}
		cleanRel := filepath.ToSlash(filepath.Clean(filepath.FromSlash(relAudio)))
		m.Voice.RefAudio = cleanRel
		referenced[strings.ToLower(cleanRel)] = struct{}{}
		meta["refAudio"] = MediaMeta{DurationSec: wavInfo.DurationSec}
	}
	if len(meta) > 0 {
		m.Media.Meta = meta
	}
	return referenced, nil
}

func (l *Loader) resolveImportTargetIDLocked(requestedID, manifestID string, overwriteExisting bool) (string, error) {
	if reqID := strings.TrimSpace(requestedID); reqID != "" {
		targetDir, err := safeJoin(l.packsDir, reqID)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrInvalidPackID, err)
		}
		if _, statErr := os.Lstat(targetDir); statErr == nil {
			if overwriteExisting {
				return reqID, nil
			}
			return "", fmt.Errorf("%w: 角色包 %s 已存在，请换一个 ID", ErrPackAlreadyExists, reqID)
		}
		return reqID, nil
	}

	baseSlug := sanitizeSlug(strings.TrimPrefix(strings.TrimSpace(manifestID), PrivatePackPrefix))
	if baseSlug == "" {
		baseSlug = "imported"
	}
	baseID := PrivatePackPrefix + baseSlug
	if len(baseID) > 56 {
		baseID = baseID[:56]
	}
	for i := 0; i < 100; i++ {
		candidate := baseID
		if i > 0 {
			candidate = fmt.Sprintf("%s-%d", baseID, i+1)
		}
		if !isValidPrivatePackID(candidate) {
			continue
		}
		targetDir, err := safeJoin(l.packsDir, candidate)
		if err != nil {
			continue
		}
		if _, statErr := os.Lstat(targetDir); errors.Is(statErr, os.ErrNotExist) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%w: 无法分配不冲突的私有角色包 ID", ErrPackAlreadyExists)
}
