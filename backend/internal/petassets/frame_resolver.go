package petassets

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

func (m *Manager) frameURLQuerySuffix() string {
	if m == nil || strings.TrimSpace(m.characterID) == "" {
		return ""
	}
	return "?modelId=" + url.QueryEscape(m.characterID)
}

func (m *Manager) buildItemView(rec itemRecord) protocol.PetItemView {
	vTag := strings.TrimSpace(rec.VersionTag)
	if vTag == "" {
		vTag = "v1"
	}
	suffix := m.frameURLQuerySuffix()
	frames := make([]protocol.PetAssetFrameView, 0, len(rec.Frames))
	for _, f := range rec.Frames {
		frames = append(frames, protocol.PetAssetFrameView{
			Filename:  f.Filename,
			URL:       fmt.Sprintf("/api/pet/items/%s/%s/%s%s", url.PathEscape(rec.ID), url.PathEscape(vTag), url.PathEscape(f.Filename), suffix),
			MimeType:  f.MimeType,
			Width:     f.Width,
			Height:    f.Height,
			SizeBytes: f.SizeBytes,
		})
	}
	category := rec.Category
	if !isValidItemCategory(category) {
		category = "toy"
	}
	preferredZone := rec.PreferredZone
	if !isValidDropZone(preferredZone) {
		preferredZone = defaultPreferredZoneForCategory(category)
	}
	fps := rec.FPS
	if fps < minFPS || fps > maxFPS {
		if len(frames) > 1 {
			fps = defaultFPS
		} else {
			fps = 1.0
		}
	}
	var equippable *protocol.PetItemEquippable
	if rec.Equippable != nil {
		slot := strings.TrimSpace(rec.Equippable.Slot)
		if !isValidEquipSlot(slot) {
			slot = "head"
		}
		eq := protocol.PetItemEquippable{
			Slot:   slot,
			Anchor: normalizeItemAnchor(rec.Equippable.Anchor),
		}
		equippable = &eq
	}
	return protocol.PetItemView{
		ID:             rec.ID,
		Name:           rec.Name,
		Description:    rec.Description,
		Builtin:        rec.Builtin,
		Enabled:        rec.Enabled,
		Category:       category,
		Draggable:      rec.Draggable,
		PreferredZone:  preferredZone,
		InventoryOrder: rec.InventoryOrder,
		Equippable:     equippable,
		FPS:            round2(fps),
		FrameCount:     len(frames),
		Frames:         frames,
		VersionTag:     vTag,
	}
}

func (m *Manager) ResolveItemFrame(id, filename string) (ResolvedFile, error) {
	cleanID := strings.TrimSpace(id)
	if err := m.ValidateAssetID(cleanID); err != nil {
		return ResolvedFile{}, err
	}
	cleanFile := strings.TrimSpace(filename)
	if !isSafeSingleFilename(cleanFile) {
		return ResolvedFile{}, fmt.Errorf("%w: 非法物品图片文件名", ErrInvalidFilePath)
	}
	mimeType, allowed := allowedFrameMime(cleanFile)
	if !allowed {
		return ResolvedFile{}, fmt.Errorf("%w: 不支持的物品图片扩展名", ErrInvalidFilePath)
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	cat, err := m.loadCatalogLocked()
	if err != nil {
		return ResolvedFile{}, err
	}
	idx := findItemIndex(cat.Items, cleanID)
	if idx < 0 {
		return ResolvedFile{}, fmt.Errorf("%w: %s", ErrAssetNotFound, cleanID)
	}
	rec := cat.Items[idx]
	matchedFrame := ""
	for _, f := range rec.Frames {
		if f.Filename == cleanFile {
			matchedFrame = f.Filename
			if f.MimeType != "" {
				mimeType = f.MimeType
			}
			break
		}
	}
	if matchedFrame == "" {
		return ResolvedFile{}, fmt.Errorf("%w: 物品图片文件不存在", ErrAssetNotFound)
	}

	resolvedPath, err := m.resolveContainedAssetFileLocked(itemsDirName, rec.ID, matchedFrame, MaxItemFrameBytes)
	if err != nil {
		return ResolvedFile{}, err
	}
	vTag := strings.TrimSpace(rec.VersionTag)
	if vTag == "" {
		vTag = "v1"
	}
	return ResolvedFile{
		AssetID:    rec.ID,
		Path:       resolvedPath,
		MimeType:   mimeType,
		VersionTag: vTag,
	}, nil
}

func (m *Manager) ResolveAnimationFrame(id, filename string) (ResolvedFile, error) {
	cleanID := strings.TrimSpace(id)
	if err := m.ValidateAssetID(cleanID); err != nil {
		return ResolvedFile{}, err
	}
	cleanFile := strings.TrimSpace(filename)
	if !isSafeSingleFilename(cleanFile) {
		return ResolvedFile{}, fmt.Errorf("%w: 非法帧文件名", ErrInvalidFilePath)
	}
	mimeType, allowed := allowedAnimationFrameMime(cleanFile)
	if !allowed {
		return ResolvedFile{}, fmt.Errorf("%w: 不支持的帧文件扩展名", ErrInvalidFilePath)
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	cat, err := m.loadCatalogLocked()
	if err != nil {
		return ResolvedFile{}, err
	}
	idx := findAnimationIndex(cat.Animations, cleanID)
	if idx < 0 {
		return ResolvedFile{}, fmt.Errorf("%w: %s", ErrAssetNotFound, cleanID)
	}
	rec := cat.Animations[idx]
	matchedFrame := ""
	for _, f := range rec.Frames {
		if f.Filename == cleanFile {
			matchedFrame = f.Filename
			if f.MimeType != "" {
				mimeType = f.MimeType
			}
			break
		}
	}
	if matchedFrame == "" {
		return ResolvedFile{}, fmt.Errorf("%w: 帧文件不存在", ErrAssetNotFound)
	}

	resolvedPath, err := m.resolveContainedAssetFileLocked(animationsDirName, rec.ID, matchedFrame, MaxAnimationFrameBytes)
	if err != nil {
		return ResolvedFile{}, err
	}
	vTag := strings.TrimSpace(rec.VersionTag)
	if vTag == "" {
		vTag = "v1"
	}
	return ResolvedFile{
		AssetID:    rec.ID,
		Path:       resolvedPath,
		MimeType:   mimeType,
		VersionTag: vTag,
	}, nil
}

func (m *Manager) resolveContainedAssetFileLocked(categoryDir, assetID, filename string, maxBytes int64) (string, error) {
	rootInfo, err := os.Lstat(m.rootDir)
	if err != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: 素材根目录不存在", ErrAssetNotFound)
	}
	catDir, err := safeJoin(m.rootDir, categoryDir)
	if err != nil {
		return "", fmt.Errorf("%w: 非法目录", ErrInvalidFilePath)
	}
	catInfo, err := os.Lstat(catDir)
	if err != nil || !catInfo.IsDir() || catInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: 素材文件不存在", ErrAssetNotFound)
	}
	assetDir, err := safeJoin(catDir, assetID)
	if err != nil {
		return "", fmt.Errorf("%w: 非法素材路径", ErrInvalidFilePath)
	}
	assetInfo, err := os.Lstat(assetDir)
	if err != nil || !assetInfo.IsDir() || assetInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: 素材目录不存在", ErrAssetNotFound)
	}
	target, err := safeJoin(assetDir, filename)
	if err != nil {
		return "", fmt.Errorf("%w: 非法文件路径", ErrInvalidFilePath)
	}
	targetInfo, err := os.Lstat(target)
	if err != nil || targetInfo.IsDir() || targetInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: 素材文件不存在", ErrAssetNotFound)
	}

	realRoot, err := filepath.EvalSymlinks(m.rootDir)
	if err != nil {
		return "", fmt.Errorf("%w: 素材根目录不可访问", ErrAssetNotFound)
	}
	realAssetDir, err := filepath.EvalSymlinks(assetDir)
	if err != nil || !isSubpath(realRoot, realAssetDir) {
		return "", fmt.Errorf("%w: 素材目录路径越界", ErrInvalidFilePath)
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil || !isSubpath(realAssetDir, realTarget) || !isSubpath(realRoot, realTarget) {
		return "", fmt.Errorf("%w: 素材文件路径越界", ErrInvalidFilePath)
	}
	statInfo, err := os.Stat(realTarget)
	if err != nil || statInfo.IsDir() || statInfo.Size() <= 0 || statInfo.Size() > maxBytes {
		return "", fmt.Errorf("%w: 素材文件无效或体积超限", ErrAssetNotFound)
	}
	return realTarget, nil
}
