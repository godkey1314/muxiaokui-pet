package minigame

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

type zipEntry struct {
	file    *zip.File
	relPath string
}

var minigameStaleStagingPrefixes = []string{"import-", "backup-"}

// ImportZip validates, unpacks, and installs a user minigame package into minigames/local-<slug>/.
// When overwrite is true and targetID is an existing user-imported local-* game, the package directory
// is atomically replaced after full staging validation while preserving .overrides/<id>/ and matching bindings.
func (m *Manager) ImportZip(ctx context.Context, readerAt io.ReaderAt, size int64, overrideID, modelID string, overwrite bool) (protocol.ImportMinigameResponse, error) {
	if size <= 0 {
		return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 上传的压缩包为空", ErrInvalidArchive)
	}
	if size > MaxImportZipBytes {
		return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 压缩包体积超出 32MB 上限", ErrArchiveTooLarge)
	}
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return protocol.ImportMinigameResponse{}, err
	}

	zr, err := zip.NewReader(readerAt, size)
	if err != nil {
		return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 无法读取 ZIP 文件（请确认格式正确）", ErrInvalidArchive)
	}
	if len(zr.File) == 0 {
		return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: ZIP 压缩包内没有任何文件", ErrInvalidArchive)
	}
	if len(zr.File) > MaxImportRawZipEntries {
		return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: ZIP 压缩包条目数超出上限", ErrArchiveTooLarge)
	}

	rawEntries := make([]zipEntry, 0, len(zr.File))
	for _, f := range zr.File {
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 压缩包内禁止包含符号链接 %q", ErrInvalidArchive, f.Name)
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if !mode.IsRegular() && mode.Type() != 0 {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 压缩包内包含非普通文件 %q", ErrInvalidArchive, f.Name)
		}
		if strings.Contains(f.Name, "\\") {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 压缩包路径禁止包含反斜杠 %q", ErrInvalidArchive, f.Name)
		}
		// Skip macOS metadata clutter.
		if strings.HasPrefix(f.Name, "__MACOSX/") || path.Base(f.Name) == ".DS_Store" {
			continue
		}
		cleanRel, ok := normalizeRelativePath(f.Name)
		if !ok {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 检测到非法或越界路径 %q", ErrInvalidArchive, f.Name)
		}
		rawEntries = append(rawEntries, zipEntry{file: f, relPath: cleanRel})
	}
	if len(rawEntries) == 0 {
		return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: ZIP 压缩包中未发现有效文件", ErrInvalidArchive)
	}

	// Support single top-level wrapper folder when game.json sits one level deep.
	wrapperPrefix := detectSingleWrapperPrefix(rawEntries)
	entries := make([]zipEntry, 0, len(rawEntries))
	seenLower := make(map[string]struct{}, len(rawEntries))
	fileSet := make(map[string]struct{}, len(rawEntries))

	var totalUnpacked int64
	var manifestBytes []byte
	var pathIssues []protocol.MinigameDiagnosticIssue
	hasArchiveSecurityErr := false

	for _, e := range rawEntries {
		rel := e.relPath
		if wrapperPrefix != "" {
			rel = strings.TrimPrefix(rel, wrapperPrefix)
		}
		rel, ok := normalizeRelativePath(rel)
		if !ok {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 检测到非法路径 %q", ErrInvalidArchive, e.file.Name)
		}
		lower := strings.ToLower(rel)
		if _, dup := seenLower[lower]; dup {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 存在大小写冲突文件路径 %q", ErrInvalidArchive, rel)
		}
		seenLower[lower] = struct{}{}

		if !isValidMinigameRelPath(rel) {
			pathIssues = append(pathIssues, protocol.MinigameDiagnosticIssue{
				Level:   "error",
				Field:   "files:" + rel,
				Message: "目录与文件名仅允许小写字母 a-z、数字 0-9、点 .、短横线 -、下划线 _（禁止中文、空格、大写字母或以点开头）",
			})
			if lower != "readme.txt" && lower != "readme.md" {
				if _, allowed := isAllowedStaticFile(lower); !allowed {
					hasArchiveSecurityErr = true
					pathIssues = append(pathIssues, protocol.MinigameDiagnosticIssue{
						Level:   "error",
						Field:   "files:" + rel,
						Message: "不允许的文件类型（仅允许 .html/.js/.mjs/.css/.json/.png/.webp/.jpg/.jpeg/.gif/.wav/.mp3/.ogg/.woff2，禁止 .svg 与 .wasm）",
					})
				}
			}
			continue
		}

		// Allow lowercase readme.txt / readme.md alongside whitelisted static web assets.
		if rel != "readme.txt" && rel != "readme.md" {
			if _, allowed := isAllowedStaticFile(rel); !allowed {
				hasArchiveSecurityErr = true
				pathIssues = append(pathIssues, protocol.MinigameDiagnosticIssue{
					Level:   "error",
					Field:   "files:" + rel,
					Message: "不允许的文件类型（仅允许 .html/.js/.mjs/.css/.json/.png/.webp/.jpg/.jpeg/.gif/.wav/.mp3/.ogg/.woff2，禁止 .svg 与 .wasm）",
				})
				continue
			}
		}

		if len(entries) >= MaxImportZipFiles {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 解压文件数量超出 %d 个上限", ErrArchiveTooLarge, MaxImportZipFiles)
		}
		if e.file.UncompressedSize64 > uint64(MaxImportSingleFileBytes) {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 文件 %q 超过单文件 16MB 上限", ErrArchiveTooLarge, rel)
		}
		totalUnpacked += int64(e.file.UncompressedSize64)
		if totalUnpacked > MaxImportUnpackedBytes {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 解压总体积超过 64MB 上限", ErrArchiveTooLarge)
		}
		entries = append(entries, zipEntry{file: e.file, relPath: rel})
		fileSet[rel] = struct{}{}
	}

	if len(pathIssues) > 0 {
		base := ErrInvalidManifest
		if hasArchiveSecurityErr {
			base = ErrInvalidArchive
		}
		return protocol.ImportMinigameResponse{}, &ValidationError{Base: base, Issues: pathIssues}
	}

	if _, hasManifest := fileSet[ManifestFileName]; !hasManifest {
		issues := []protocol.MinigameDiagnosticIssue{{
			Level:   "error",
			Field:   "game.json",
			Message: "压缩包根目录缺少必需的 game.json 协议清单文件",
		}}
		return protocol.ImportMinigameResponse{}, &ValidationError{Issues: issues}
	}

	// Prepare staging dir under minigames/.staging/
	stageDir, err := m.createStagingDir("import-")
	if err != nil {
		return protocol.ImportMinigameResponse{}, err
	}
	cleanupStage := true
	defer func() {
		if cleanupStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	var actualUnpacked int64
	for _, e := range entries {
		rc, openErr := e.file.Open()
		if openErr != nil {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 读取压缩条目 %q 失败", ErrInvalidArchive, e.relPath)
		}
		limit := int64(MaxImportSingleFileBytes)
		remaining := MaxImportUnpackedBytes - actualUnpacked
		if remaining < limit {
			limit = remaining
		}
		raw, readErr := io.ReadAll(io.LimitReader(rc, limit+1))
		_ = rc.Close()
		if readErr != nil {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 解压文件 %q 失败", ErrInvalidArchive, e.relPath)
		}
		if int64(len(raw)) > limit {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 文件 %q 超出体积上限", ErrArchiveTooLarge, e.relPath)
		}
		actualUnpacked += int64(len(raw))
		if e.relPath == ManifestFileName {
			manifestBytes = raw
		}

		dstPath, joinErr := safeJoinUnder(stageDir, e.relPath)
		if joinErr != nil {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 路径越界 %q", ErrInvalidArchive, e.relPath)
		}
		if mkErr := os.MkdirAll(filepath.Dir(dstPath), 0o755); mkErr != nil {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 压缩包目录结构存在同名文件冲突 %q", ErrInvalidArchive, e.relPath)
		}
		if writeErr := os.WriteFile(dstPath, raw, 0o644); writeErr != nil {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 解压写入文件 %q 失败", ErrInvalidArchive, e.relPath)
		}
	}

	manifest, diagnostics, valErr := ParseAndValidateManifest(manifestBytes, func(rel string) bool {
		_, ok := fileSet[rel]
		return ok
	})
	if valErr != nil {
		return protocol.ImportMinigameResponse{}, valErr
	}

	// Determine private target game ID (all user imports live strictly under local-*).
	rawOverrideID := strings.TrimSpace(overrideID)
	targetID := rawOverrideID
	if targetID != "" {
		if !strings.HasPrefix(targetID, PrivateGamePrefix) {
			targetID = PrivateGamePrefix + slugifyGameID(targetID)
		}
		if !isValidPrivateGameID(targetID) {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 自定义小游戏 ID 仅支持小写字母、数字、短横线与下划线", ErrInvalidGameID)
		}
	} else {
		if isValidPrivateGameID(manifest.ID) {
			targetID = manifest.ID
		} else {
			targetID = PrivateGamePrefix + slugifyGameID(manifest.ID)
		}
	}

	// Always persist normalized game.json (canonical targetID, event `key`, and explicit priority default).
	manifest.ID = targetID
	updatedManifestBytes, mErr := json.MarshalIndent(manifest, "", "  ")
	if mErr != nil {
		return protocol.ImportMinigameResponse{}, fmt.Errorf("marshal normalized game.json: %w", mErr)
	}
	updatedManifestBytes = append(updatedManifestBytes, '\n')
	if wErr := os.WriteFile(filepath.Join(stageDir, ManifestFileName), updatedManifestBytes, 0o644); wErr != nil {
		return protocol.ImportMinigameResponse{}, fmt.Errorf("write normalized game.json: %w", wErr)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if rawOverrideID != "" && !strings.HasPrefix(rawOverrideID, PrivateGamePrefix) && isValidGameID(rawOverrideID) {
		if builtinInfo, bStatErr := os.Lstat(filepath.Join(m.rootDir, rawOverrideID)); bStatErr == nil && builtinInfo.IsDir() {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 内置小游戏 %q 受保护不可覆盖", ErrBuiltinReadOnly, rawOverrideID)
		}
	}

	targetDir := filepath.Join(m.rootDir, targetID)
	existingInfo, statErr := os.Lstat(targetDir)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return protocol.ImportMinigameResponse{}, fmt.Errorf("stat target minigame dir: %w", statErr)
	}
	if statErr == nil {
		if !overwrite {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 小游戏标识 %q 已存在，可选择覆盖更新或修改游戏 ID", ErrGameAlreadyExists, targetID)
		}
		if existingInfo.Mode()&os.ModeSymlink != 0 || !existingInfo.IsDir() {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 目标小游戏目录无效", ErrInvalidFilePath)
		}
		backupDir, bErr := m.createStagingDir("backup-")
		if bErr != nil {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("create minigame overwrite backup slot: %w", bErr)
		}
		backupTarget := filepath.Join(backupDir, "prev")
		if err := fsutil.RenameWithRetry(targetDir, backupTarget); err != nil {
			_ = os.RemoveAll(backupDir)
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 无法替换小游戏目录（可能正被占用，请稍后重试）", ErrGameBusy)
		}
		if err := fsutil.RenameWithRetry(stageDir, targetDir); err != nil {
			// Roll back original package directory on swap failure; never delete backup if rollback fails.
			if rbErr := fsutil.RenameWithRetry(backupTarget, targetDir); rbErr != nil {
				preservedDir := fsutil.PreserveStageDir(backupDir, false)
				slog.Warn("minigame overwrite commit and rollback failed; backup preserved",
					"gameId", targetID,
					"backupDir", preservedDir,
					"error", err,
					"rollbackError", rbErr,
				)
				return protocol.ImportMinigameResponse{}, fmt.Errorf("commit overwritten minigame dir (%w) and rollback failed (%w); backup preserved", err, rbErr)
			}
			slog.Warn("minigame overwrite commit failed; rolled back previous version",
				"gameId", targetID,
				"error", err,
			)
			_ = os.RemoveAll(backupDir)
			return protocol.ImportMinigameResponse{}, fmt.Errorf("%w: 无法提交新版小游戏目录，已回滚旧版本（%w）", ErrGameBusy, err)
		}
		cleanupStage = false
		_ = os.RemoveAll(backupDir)
	} else {
		if err := fsutil.RenameWithRetry(stageDir, targetDir); err != nil {
			return protocol.ImportMinigameResponse{}, fmt.Errorf("commit imported minigame dir: %w", err)
		}
		cleanupStage = false
	}
	m.catalogCache.Invalidate(targetID)

	g, err := m.loadGameLocked(targetID)
	if err != nil {
		return protocol.ImportMinigameResponse{}, err
	}
	view, err := m.buildCurrentViewLocked(ctx, g, scopeModelID)
	if err != nil {
		return protocol.ImportMinigameResponse{}, err
	}
	return protocol.ImportMinigameResponse{
		Game:        view,
		Diagnostics: diagnostics,
	}, nil
}

func (m *Manager) createStagingDir(prefix string) (string, error) {
	if err := os.MkdirAll(m.rootDir, 0o755); err != nil {
		return "", fmt.Errorf("create minigames root dir: %w", err)
	}
	stageRoot := filepath.Join(m.rootDir, stagingDirName)
	if err := os.MkdirAll(stageRoot, 0o755); err != nil {
		return "", fmt.Errorf("create minigames staging root: %w", err)
	}
	fsutil.PruneStaleStagingDirs(stageRoot, fsutil.StaleStagingAge, minigameStaleStagingPrefixes)
	return os.MkdirTemp(stageRoot, prefix)
}

func detectSingleWrapperPrefix(entries []zipEntry) string {
	for _, e := range entries {
		if e.relPath == ManifestFileName {
			return ""
		}
	}
	var commonPrefix string
	for _, e := range entries {
		idx := strings.IndexByte(e.relPath, '/')
		if idx <= 0 {
			return ""
		}
		prefix := e.relPath[:idx+1]
		if commonPrefix == "" {
			commonPrefix = prefix
		} else if commonPrefix != prefix {
			return ""
		}
	}
	if commonPrefix == "" {
		return ""
	}
	targetManifest := commonPrefix + ManifestFileName
	for _, e := range entries {
		if e.relPath == targetManifest {
			return commonPrefix
		}
	}
	return ""
}

func safeJoinUnder(baseDir, relPath string) (string, error) {
	cleanRel, ok := normalizeRelativePath(relPath)
	if !ok {
		return "", ErrInvalidFilePath
	}
	joined, err := fsutil.SafeJoin(baseDir, cleanRel)
	if err != nil {
		return "", ErrInvalidFilePath
	}
	return joined, nil
}
