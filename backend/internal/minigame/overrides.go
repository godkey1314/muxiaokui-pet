package minigame

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

type overrideMetaFile struct {
	CoverFile  string            `json:"coverFile,omitempty"`
	AssetFiles map[string]string `json:"assetFiles,omitempty"`
	Texts      map[string]string `json:"texts,omitempty"`
	UpdatedAt  string            `json:"updatedAt,omitempty"`
}

// SetCoverOverride validates an uploaded cover icon image and stores it under minigames/.overrides/<game_id>/.
// Works for both user-imported and built-in read-only games without mutating the source package directory.
func (m *Manager) SetCoverOverride(ctx context.Context, gameID, modelID string, data []byte) (protocol.MinigameView, error) {
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return protocol.MinigameView{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	if len(data) == 0 {
		return protocol.MinigameView{}, fmt.Errorf("%w: 上传图标内容为空", ErrInvalidOverride)
	}
	if len(data) > MaxOverrideAssetBytes {
		return protocol.MinigameView{}, fmt.Errorf("%w: 自定义图标超出 8MB 上限", ErrOverrideTooLarge)
	}

	ext, _, width, height, imgErr := inspectOverrideImageBytes(data)
	if imgErr != nil {
		return protocol.MinigameView{}, imgErr
	}
	if width <= 0 || height <= 0 || width > MaxImageDimension || height > MaxImageDimension {
		return protocol.MinigameView{}, fmt.Errorf("%w: 图标分辨率须在 1×1 至 %d×%d 之间", ErrInvalidOverride, MaxImageDimension, MaxImageDimension)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	g, err := m.loadGameLocked(id)
	if err != nil {
		return protocol.MinigameView{}, err
	}

	overrideDir := filepath.Join(m.rootDir, overridesDirName, g.id)
	if err := os.MkdirAll(overrideDir, 0o755); err != nil {
		return protocol.MinigameView{}, fmt.Errorf("create minigame override dir: %w", err)
	}

	meta, err := m.readOverrideMetaLocked(g.id)
	if err != nil {
		return protocol.MinigameView{}, err
	}

	filename := "cover" + ext
	dstPath := filepath.Join(overrideDir, filename)
	if err := writeFileAtomic(dstPath, data, 0o644); err != nil {
		return protocol.MinigameView{}, fmt.Errorf("write cover override: %w", err)
	}

	if prevFile := strings.TrimSpace(meta.CoverFile); prevFile != "" && filepath.Base(prevFile) != filename {
		_ = os.Remove(filepath.Join(overrideDir, filepath.Base(prevFile)))
	}
	meta.CoverFile = filename
	meta.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := m.writeOverrideMetaLocked(g.id, meta); err != nil {
		return protocol.MinigameView{}, err
	}

	return m.buildCurrentViewLocked(ctx, g, scopeModelID)
}

// DeleteCoverOverride removes any custom cover override and restores the manifest default cover (if declared).
func (m *Manager) DeleteCoverOverride(ctx context.Context, gameID, modelID string) (protocol.MinigameView, error) {
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return protocol.MinigameView{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return protocol.MinigameView{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	g, err := m.loadGameLocked(id)
	if err != nil {
		return protocol.MinigameView{}, err
	}

	meta, err := m.readOverrideMetaLocked(g.id)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	if prevFile := strings.TrimSpace(meta.CoverFile); prevFile != "" {
		_ = os.Remove(filepath.Join(m.rootDir, overridesDirName, g.id, filepath.Base(prevFile)))
		meta.CoverFile = ""
		meta.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if err := m.writeOverrideMetaLocked(g.id, meta); err != nil {
			return protocol.MinigameView{}, err
		}
	}

	return m.buildCurrentViewLocked(ctx, g, scopeModelID)
}

// SetAssetOverride validates an uploaded image and stores it in minigames/.overrides/<game_id>/assets/.
func (m *Manager) SetAssetOverride(ctx context.Context, gameID, slotKey, modelID string, data []byte) (protocol.MinigameView, error) {
	id := strings.TrimSpace(gameID)
	key := strings.TrimSpace(slotKey)
	if !isValidGameID(id) {
		return protocol.MinigameView{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	if !isValidSlotKey(key) {
		return protocol.MinigameView{}, fmt.Errorf("%w: 非法的素材槽位标识", ErrSlotNotFound)
	}
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	if len(data) == 0 {
		return protocol.MinigameView{}, fmt.Errorf("%w: 上传图片内容为空", ErrInvalidOverride)
	}
	if len(data) > MaxOverrideAssetBytes {
		return protocol.MinigameView{}, fmt.Errorf("%w: 替换图片超出 8MB 上限", ErrOverrideTooLarge)
	}

	ext, _, width, height, imgErr := inspectOverrideImageBytes(data)
	if imgErr != nil {
		return protocol.MinigameView{}, imgErr
	}
	if width <= 0 || height <= 0 || width > MaxImageDimension || height > MaxImageDimension {
		return protocol.MinigameView{}, fmt.Errorf("%w: 图片分辨率须在 1×1 至 %d×%d 之间", ErrInvalidOverride, MaxImageDimension, MaxImageDimension)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	g, err := m.loadGameLocked(id)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	if !hasAssetSlot(g.manifest, key) {
		return protocol.MinigameView{}, fmt.Errorf("%w: 游戏 %q 未声明素材槽位 %q", ErrSlotNotFound, g.id, key)
	}

	overrideDir := filepath.Join(m.rootDir, overridesDirName, g.id)
	assetsDir := filepath.Join(overrideDir, overrideAssetsDirName)
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return protocol.MinigameView{}, fmt.Errorf("create override assets dir: %w", err)
	}

	meta, err := m.readOverrideMetaLocked(g.id)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	if meta.AssetFiles == nil {
		meta.AssetFiles = make(map[string]string)
	}

	filename := key + ext
	dstPath := filepath.Join(assetsDir, filename)
	if err := writeFileAtomic(dstPath, data, 0o644); err != nil {
		return protocol.MinigameView{}, fmt.Errorf("write override asset: %w", err)
	}

	// Remove previous override file if extension changed (e.g. .png -> .webp).
	if prevFile, hadPrev := meta.AssetFiles[key]; hadPrev && prevFile != "" && prevFile != filename {
		_ = os.Remove(filepath.Join(assetsDir, filepath.Base(prevFile)))
	}
	meta.AssetFiles[key] = filename
	meta.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := m.writeOverrideMetaLocked(g.id, meta); err != nil {
		return protocol.MinigameView{}, err
	}

	return m.buildCurrentViewLocked(ctx, g, scopeModelID)
}

// DeleteAssetOverride restores an L2 asset slot back to its default file inside the game package.
func (m *Manager) DeleteAssetOverride(ctx context.Context, gameID, slotKey, modelID string) (protocol.MinigameView, error) {
	id := strings.TrimSpace(gameID)
	key := strings.TrimSpace(slotKey)
	if !isValidGameID(id) {
		return protocol.MinigameView{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	if !isValidSlotKey(key) {
		return protocol.MinigameView{}, fmt.Errorf("%w: 非法的素材槽位标识", ErrSlotNotFound)
	}
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return protocol.MinigameView{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	g, err := m.loadGameLocked(id)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	if !hasAssetSlot(g.manifest, key) {
		return protocol.MinigameView{}, fmt.Errorf("%w: 游戏 %q 未声明素材槽位 %q", ErrSlotNotFound, g.id, key)
	}

	meta, err := m.readOverrideMetaLocked(g.id)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	if prevFile, ok := meta.AssetFiles[key]; ok && prevFile != "" {
		_ = os.Remove(filepath.Join(m.rootDir, overridesDirName, g.id, overrideAssetsDirName, filepath.Base(prevFile)))
		delete(meta.AssetFiles, key)
		meta.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		if err := m.writeOverrideMetaLocked(g.id, meta); err != nil {
			return protocol.MinigameView{}, err
		}
	}

	return m.buildCurrentViewLocked(ctx, g, scopeModelID)
}

// SetTextOverrides validates and saves L2 text overrides for a minigame.
func (m *Manager) SetTextOverrides(ctx context.Context, gameID, modelID string, texts map[string]string) (protocol.MinigameView, error) {
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return protocol.MinigameView{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return protocol.MinigameView{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	g, err := m.loadGameLocked(id)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	slotMap := make(map[string]protocol.MinigameTextSlotSpec, len(g.manifest.Texts))
	for _, t := range g.manifest.Texts {
		slotMap[t.Key] = t
	}

	nextTexts := make(map[string]string)
	for rawKey, rawVal := range texts {
		key := strings.TrimSpace(rawKey)
		spec, ok := slotMap[key]
		if !ok {
			return protocol.MinigameView{}, fmt.Errorf("%w: 游戏 %q 未声明文案槽位 %q", ErrSlotNotFound, g.id, key)
		}
		val := strings.TrimSpace(rawVal)
		limit := spec.MaxRunes
		if limit <= 0 {
			limit = defaultTextRunes
		}
		if utf8.RuneCountInString(val) > limit {
			return protocol.MinigameView{}, fmt.Errorf("%w: 文案槽位 %q 超出 %d 字上限", ErrInvalidParam, spec.Label, limit)
		}
		if val == "" || val == spec.Default {
			continue
		}
		nextTexts[key] = val
	}

	meta, err := m.readOverrideMetaLocked(g.id)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	meta.Texts = nextTexts
	meta.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := m.writeOverrideMetaLocked(g.id, meta); err != nil {
		return protocol.MinigameView{}, err
	}

	return m.buildCurrentViewLocked(ctx, g, scopeModelID)
}

// ResetTextOverrides restores all L2 text slots for a minigame back to their manifest defaults.
func (m *Manager) ResetTextOverrides(ctx context.Context, gameID, modelID string) (protocol.MinigameView, error) {
	return m.SetTextOverrides(ctx, gameID, modelID, map[string]string{})
}

// ResolveCoverOverride resolves the active cover icon for a minigame (preferring user override,
// falling back to manifest default cover when present).
func (m *Manager) ResolveCoverOverride(gameID string) (ResolvedFile, error) {
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return ResolvedFile{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	g, err := m.loadGameLocked(id)
	if err != nil {
		return ResolvedFile{}, err
	}

	meta, err := m.readOverrideMetaLocked(g.id)
	if err != nil {
		return ResolvedFile{}, err
	}
	overrideVTag := computeOverrideVersionTag(g.versionTag, meta)
	if filename := strings.TrimSpace(meta.CoverFile); filename != "" {
		baseName := filepath.Base(filename)
		overrideDir := filepath.Join(m.rootDir, overridesDirName, g.id)
		if isAllowedManifestImageExt(baseName) {
			if resolved, rErr := resolveContainedFile(overrideDir, baseName); rErr == nil {
				if mimeType, ok := isAllowedStaticFile(baseName); ok {
					return ResolvedFile{
						GameID:     g.id,
						Path:       resolved,
						MimeType:   mimeType,
						VersionTag: overrideVTag,
					}, nil
				}
			}
		}
	}

	if strings.TrimSpace(g.manifest.Cover) != "" {
		resolvedDefault, rErr := resolveContainedFile(g.dir, g.manifest.Cover)
		if rErr != nil {
			return ResolvedFile{}, rErr
		}
		mimeType, _ := isAllowedStaticFile(g.manifest.Cover)
		return ResolvedFile{
			GameID:     g.id,
			Path:       resolvedDefault,
			MimeType:   mimeType,
			VersionTag: overrideVTag,
		}, nil
	}

	return ResolvedFile{}, fmt.Errorf("%w: 该小游戏未设置封面图标", ErrGameNotFound)
}

// ResolveOverrideAsset resolves an L2 asset slot (preferring user override, falling back to package default).
func (m *Manager) ResolveOverrideAsset(gameID, slotKey string) (ResolvedFile, error) {
	id := strings.TrimSpace(gameID)
	key := strings.TrimSpace(slotKey)
	if !isValidGameID(id) {
		return ResolvedFile{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	if !isValidSlotKey(key) {
		return ResolvedFile{}, fmt.Errorf("%w: 非法的素材槽位标识", ErrSlotNotFound)
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	g, err := m.loadGameLocked(id)
	if err != nil {
		return ResolvedFile{}, err
	}
	var spec *protocol.MinigameAssetSlotSpec
	for i := range g.manifest.Assets {
		if g.manifest.Assets[i].Key == key {
			spec = &g.manifest.Assets[i]
			break
		}
	}
	if spec == nil {
		return ResolvedFile{}, fmt.Errorf("%w: 未声明的素材槽位 %q", ErrSlotNotFound, key)
	}

	meta, err := m.readOverrideMetaLocked(g.id)
	if err != nil {
		return ResolvedFile{}, err
	}
	overrideVTag := computeOverrideVersionTag(g.versionTag, meta)
	if filename := strings.TrimSpace(meta.AssetFiles[key]); filename != "" {
		assetsDir := filepath.Join(m.rootDir, overridesDirName, g.id, overrideAssetsDirName)
		if resolved, rErr := resolveContainedFile(assetsDir, filepath.Base(filename)); rErr == nil {
			if mimeType, ok := isAllowedStaticFile(filename); ok {
				return ResolvedFile{
					GameID:     g.id,
					Path:       resolved,
					MimeType:   mimeType,
					VersionTag: overrideVTag,
				}, nil
			}
		}
	}

	resolvedDefault, err := resolveContainedFile(g.dir, spec.Default)
	if err != nil {
		return ResolvedFile{}, err
	}
	mimeType, _ := isAllowedStaticFile(spec.Default)
	return ResolvedFile{
		GameID:     g.id,
		Path:       resolvedDefault,
		MimeType:   mimeType,
		VersionTag: overrideVTag,
	}, nil
}

func (m *Manager) readOverrideMetaLocked(gameID string) (overrideMetaFile, error) {
	meta := overrideMetaFile{
		AssetFiles: make(map[string]string),
		Texts:      make(map[string]string),
	}
	metaPath := filepath.Join(m.rootDir, overridesDirName, gameID, overridesMetaFileName)
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return meta, nil
		}
		return overrideMetaFile{}, fmt.Errorf("read minigame overrides for %s: %w", gameID, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return meta, nil
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return overrideMetaFile{}, fmt.Errorf("decode minigame overrides for %s: %w", gameID, err)
	}
	if meta.AssetFiles == nil {
		meta.AssetFiles = make(map[string]string)
	}
	if meta.Texts == nil {
		meta.Texts = make(map[string]string)
	}
	return meta, nil
}

func (m *Manager) writeOverrideMetaLocked(gameID string, meta overrideMetaFile) error {
	dir := filepath.Join(m.rootDir, overridesDirName, gameID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create minigame override dir: %w", err)
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal override meta: %w", err)
	}
	raw = append(raw, '\n')
	return writeFileAtomic(filepath.Join(dir, overridesMetaFileName), raw, 0o644)
}

func hasAssetSlot(manifest protocol.MinigameManifest, key string) bool {
	for _, s := range manifest.Assets {
		if s.Key == key {
			return true
		}
	}
	return false
}
