package minigame

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

func (m *Manager) buildCurrentViewLocked(ctx context.Context, g loadedGame, scopeModelID string) (protocol.MinigameView, error) {
	enabledMap, err := m.store.ReadEnabledMap(ctx)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	recordsMap, err := m.store.ReadRecordsMap(ctx)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	bindingsMap, err := m.store.ReadBindingsMap(ctx, scopeModelID)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	enabled := true
	if flag, exists := enabledMap[g.id]; exists {
		enabled = flag
	}
	return m.buildGameViewWithStateLocked(ctx, g, enabled, scopeModelID, bindingsMap[g.id], recordsMap[g.id])
}

func (m *Manager) buildGameViewLocked(
	g loadedGame,
	enabled bool,
	scopeModelID string,
	storedBindings storedGameBindings,
	record protocol.MinigameRecordView,
) (protocol.MinigameView, error) {
	meta, err := m.readOverrideMetaLocked(g.id)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	overrideVTag := computeOverrideVersionTag(g.versionTag, meta)

	assetViews := make([]protocol.MinigameAssetSlotView, 0, len(g.manifest.Assets))
	for _, slot := range g.manifest.Assets {
		defURL := buildStaticAssetURL(g.id, g.versionTag, slot.Default)
		effURL := defURL
		overridden := false
		activeFile := filepath.Join(g.dir, filepath.FromSlash(slot.Default))

		if ovFile := strings.TrimSpace(meta.AssetFiles[slot.Key]); ovFile != "" {
			candidateDir := filepath.Join(m.rootDir, overridesDirName, g.id, overrideAssetsDirName)
			if resolved, err := resolveContainedFile(candidateDir, filepath.Base(ovFile)); err == nil {
				overridden = true
				activeFile = resolved
				effURL = buildOverrideAssetURL(g.id, slot.Key, overrideVTag)
			}
		}

		mimeType, width, height, sizeBytes := probeImageFileMeta(activeFile)
		assetViews = append(assetViews, protocol.MinigameAssetSlotView{
			Key:             slot.Key,
			Label:           slot.Label,
			DefaultPath:     slot.Default,
			DefaultURL:      defURL,
			EffectiveURL:    effURL,
			Overridden:      overridden,
			RecommendedSize: slot.RecommendedSize,
			Description:     slot.Description,
			MimeType:        mimeType,
			Width:           width,
			Height:          height,
			SizeBytes:       sizeBytes,
		})
	}

	textViews := make([]protocol.MinigameTextSlotView, 0, len(g.manifest.Texts))
	for _, slot := range g.manifest.Texts {
		val := slot.Default
		overridden := false
		if ovText, ok := meta.Texts[slot.Key]; ok && strings.TrimSpace(ovText) != "" && ovText != slot.Default {
			val = ovText
			overridden = true
		}
		textViews = append(textViews, protocol.MinigameTextSlotView{
			Key:        slot.Key,
			Label:      slot.Label,
			Default:    slot.Default,
			Value:      val,
			Overridden: overridden,
			MaxRunes:   slot.MaxRunes,
		})
	}

	coverURL := ""
	coverOverridden := false
	if ovCover := strings.TrimSpace(meta.CoverFile); ovCover != "" {
		baseName := filepath.Base(ovCover)
		overrideDir := filepath.Join(m.rootDir, overridesDirName, g.id)
		if isAllowedManifestImageExt(baseName) {
			if _, cErr := resolveContainedFile(overrideDir, baseName); cErr == nil {
				if _, ok := isAllowedStaticFile(baseName); ok {
					coverOverridden = true
					coverURL = buildOverrideCoverURL(g.id, overrideVTag)
				}
			}
		}
	}
	if !coverOverridden && g.manifest.Cover != "" {
		coverURL = buildStaticAssetURL(g.id, g.versionTag, g.manifest.Cover)
	}

	controls := g.manifest.Controls
	if controls == nil {
		controls = []string{}
	}
	events := g.manifest.Events
	if events == nil {
		events = []protocol.MinigameEventSpec{}
	}

	return protocol.MinigameView{
		ID:              g.id,
		Name:            g.manifest.Name,
		Version:         g.manifest.Version,
		Description:     g.manifest.Description,
		Author:          g.manifest.Author,
		Builtin:         g.builtin,
		Enabled:         enabled,
		Entry:           g.manifest.Entry,
		EntryURL:        buildStaticAssetURL(g.id, g.versionTag, g.manifest.Entry),
		CoverURL:        coverURL,
		CoverOverridden: coverOverridden,
		VersionTag:      g.versionTag,
		Controls:        controls,
		Frame:           g.manifest.Frame,
		Events:          events,
		Overrides: protocol.MinigameOverridesView{
			VersionTag: overrideVTag,
			Assets:     assetViews,
			Texts:      textViews,
		},
		Bindings:   normalizeBindingsForGame(g.id, scopeModelID, g.manifest, storedBindings),
		Record:     record,
		FileCount:  g.fileCount,
		TotalBytes: g.totalBytes,
	}, nil
}

func (m *Manager) scanGamesLocked() []loadedGame {
	entries, err := os.ReadDir(m.rootDir)
	if err != nil {
		return nil
	}
	games := make([]loadedGame, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || strings.HasPrefix(name, ".") || strings.EqualFold(name, "sdk") {
			continue
		}
		if !isValidGameID(name) {
			continue
		}
		g, loadErr := m.loadGameLocked(name)
		if loadErr != nil {
			continue
		}
		games = append(games, g)
	}
	sort.Slice(games, func(i, j int) bool {
		if games[i].builtin != games[j].builtin {
			return games[i].builtin
		}
		return games[i].id < games[j].id
	})
	return games
}

func (m *Manager) resolveGameDirLocked(gameID string) (string, error) {
	evalRoot, err := filepath.EvalSymlinks(m.rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: 小游戏 %q 不存在", ErrGameNotFound, gameID)
		}
		return "", fmt.Errorf("resolve minigames root: %w", err)
	}
	candidate := filepath.Join(evalRoot, gameID)
	info, err := os.Lstat(candidate)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: 小游戏 %q 不存在", ErrGameNotFound, gameID)
		}
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return "", fmt.Errorf("%w: 小游戏目录无效", ErrGameNotFound)
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(evalRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("%w: 小游戏目录越界", ErrInvalidFilePath)
	}
	return resolved, nil
}

func (m *Manager) loadGameLocked(gameID string) (loadedGame, error) {
	dir, err := m.resolveGameDirLocked(gameID)
	if err != nil {
		return loadedGame{}, err
	}
	dirInfo, dirErr := os.Stat(dir)
	manifestPath, err := resolveContainedFile(dir, ManifestFileName)
	if err != nil {
		return loadedGame{}, fmt.Errorf("%w: 缺少 game.json", ErrGameNotFound)
	}
	manifestInfo, manErr := os.Stat(manifestPath)
	var cacheGen uint64
	if dirErr == nil && manErr == nil {
		var ok bool
		var cached loadedGame
		cached, ok, cacheGen = m.catalogCache.Get(gameID, dirInfo.ModTime(), manifestInfo.ModTime(), manifestInfo.Size())
		if ok {
			return cached, nil
		}
	}

	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return loadedGame{}, fmt.Errorf("%w: 读取 game.json 失败", ErrInvalidManifest)
	}

	manifest, _, err := ParseAndValidateManifest(raw, func(rel string) bool {
		_, rErr := resolveContainedFile(dir, rel)
		return rErr == nil
	})
	if err != nil {
		return loadedGame{}, err
	}

	var fileCount int
	var totalBytes int64
	h := sha256.New()
	_, _ = h.Write(raw)

	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return nil
		}
		rel, relErr := filepath.Rel(dir, p)
		if relErr != nil {
			return nil
		}
		fileCount++
		totalBytes += info.Size()
		_, _ = fmt.Fprintf(h, "%s:%d:%d;", filepath.ToSlash(rel), info.Size(), info.ModTime().UnixNano())
		return nil
	})

	versionTag := hex.EncodeToString(h.Sum(nil))[:16]
	loaded := loadedGame{
		id:         gameID,
		dir:        dir,
		builtin:    !strings.HasPrefix(gameID, PrivateGamePrefix),
		manifest:   manifest,
		fileCount:  fileCount,
		totalBytes: totalBytes,
		versionTag: versionTag,
	}
	if dirErr == nil && manErr == nil {
		m.catalogCache.Put(cacheGen, gameID, dirInfo.ModTime(), manifestInfo.ModTime(), manifestInfo.Size(), loaded)
	}
	return loaded, nil
}

func resolveContainedFile(baseDir, relPath string) (string, error) {
	cleanRel, ok := normalizeRelativePath(relPath)
	if !ok {
		return "", fmt.Errorf("%w: 非法文件路径", ErrInvalidFilePath)
	}
	evalBase, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		return "", fmt.Errorf("%w: 目标目录不存在", ErrGameNotFound)
	}
	candidate := filepath.Join(evalBase, filepath.FromSlash(cleanRel))
	info, err := os.Lstat(candidate)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: 文件不存在", ErrGameNotFound)
		}
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return "", fmt.Errorf("%w: 目标不是普通文件", ErrInvalidFilePath)
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(evalBase, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("%w: 文件路径越界", ErrInvalidFilePath)
	}
	return resolved, nil
}

func writeFileAtomic(dstPath string, data []byte, perm os.FileMode) error {
	return fsutil.WriteFileAtomic(dstPath, data, perm)
}

func buildStaticAssetURL(gameID, vTag, relPath string) string {
	segs := strings.Split(relPath, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return fmt.Sprintf("/minigames/%s/%s/%s", url.PathEscape(gameID), url.PathEscape(vTag), strings.Join(segs, "/"))
}

func buildOverrideAssetURL(gameID, slotKey, overrideVTag string) string {
	return fmt.Sprintf("/minigames/%s/overrides/%s?v=%s", url.PathEscape(gameID), url.PathEscape(slotKey), url.QueryEscape(overrideVTag))
}

func buildOverrideCoverURL(gameID, overrideVTag string) string {
	return fmt.Sprintf("/minigames/%s/cover?v=%s", url.PathEscape(gameID), url.QueryEscape(overrideVTag))
}

func computeOverrideVersionTag(gameVTag string, meta overrideMetaFile) string {
	h := sha256.New()
	_, _ = h.Write([]byte(gameVTag))
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(meta.UpdatedAt))
	if meta.CoverFile != "" {
		_, _ = fmt.Fprintf(h, "|c:%s", meta.CoverFile)
	}
	keys := make([]string, 0, len(meta.AssetFiles))
	for k := range meta.AssetFiles {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		_, _ = fmt.Fprintf(h, "|a:%s=%s", k, meta.AssetFiles[k])
	}
	tKeys := make([]string, 0, len(meta.Texts))
	for k := range meta.Texts {
		tKeys = append(tKeys, k)
	}
	sort.Strings(tKeys)
	for _, k := range tKeys {
		_, _ = fmt.Fprintf(h, "|t:%s=%s", k, meta.Texts[k])
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
