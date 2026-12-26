package live2d

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

func (m *Manager) resolveEffectiveActiveIDLocked(ctx context.Context) string {
	preferred := m.ActiveModelID(ctx)
	if preferred != "" {
		if _, err := m.resolveValidModelDirLocked(preferred); err == nil {
			return preferred
		}
	}
	entries, err := os.ReadDir(m.rootDir)
	if err != nil {
		return ""
	}
	names := make([]string, 0, len(entries))
	for _, ent := range entries {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		if isValidModelID(ent.Name()) {
			names = append(names, ent.Name())
		}
	}
	sort.Strings(names)
	for _, id := range names {
		if _, err := m.resolveValidModelDirLocked(id); err == nil {
			return id
		}
	}
	return ""
}

func (m *Manager) resolveExistingModelDirLocked(id string) (string, error) {
	modelDir, err := safeJoin(m.rootDir, id)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidModelID, err)
	}
	info, statErr := os.Lstat(modelDir)
	if statErr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: %s", ErrModelNotFound, id)
	}
	realRoot, err := filepath.EvalSymlinks(m.rootDir)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrModelNotFound, id)
	}
	realDir, err := filepath.EvalSymlinks(modelDir)
	if err != nil || !isSubpath(realRoot, realDir) {
		return "", fmt.Errorf("%w: %s", ErrModelNotFound, id)
	}
	return modelDir, nil
}

func (m *Manager) resolveValidModelDirLocked(id string) (string, error) {
	modelDir, err := m.resolveExistingModelDirLocked(id)
	if err != nil {
		return "", err
	}
	if _, err := m.inspectCache.GetOrInspect(id, modelDir); err != nil {
		return "", fmt.Errorf("%w: %s", ErrModelNotFound, id)
	}
	return modelDir, nil
}

func (m *Manager) resolveFileLocked(modelID, relPath string) (ResolvedFile, error) {
	modelDir, err := m.resolveExistingModelDirLocked(modelID)
	if err != nil {
		return ResolvedFile{}, err
	}
	normRel, ok := normalizeZipRelPath(relPath)
	if !ok || strings.EqualFold(normRel, metaFileName) {
		return ResolvedFile{}, fmt.Errorf("%w: 非法资源路径", ErrInvalidFilePath)
	}
	mimeType, allowed := allowedServeMime(normRel)
	if !allowed {
		return ResolvedFile{}, fmt.Errorf("%w: 不支持的资源文件类型", ErrInvalidFilePath)
	}
	realTarget, err := resolveContainedFile(m.rootDir, modelDir, normRel)
	if err != nil {
		return ResolvedFile{}, fmt.Errorf("%w: 文件不存在或路径越界", ErrModelNotFound)
	}
	info, statErr := os.Stat(realTarget)
	if statErr != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxImportSingleFile {
		return ResolvedFile{}, fmt.Errorf("%w: 资源文件无效", ErrModelNotFound)
	}
	return ResolvedFile{
		ModelID:  modelID,
		Path:     realTarget,
		MimeType: mimeType,
	}, nil
}

func (m *Manager) scanModelsLocked(activeID string, prefs map[string]protocol.Live2DDisplayConfig, labelsPrefs map[string]protocol.Live2DModelLabels) []protocol.Live2DModelView {
	entries, err := os.ReadDir(m.rootDir)
	if err != nil {
		return []protocol.Live2DModelView{}
	}
	items := make([]protocol.Live2DModelView, 0, len(entries))
	for _, ent := range entries {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		id := ent.Name()
		if !isValidModelID(id) {
			continue
		}
		view, loadErr := m.loadModelViewLocked(id, activeID, prefs, labelsPrefs)
		if loadErr != nil {
			continue
		}
		items = append(items, view)
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].ID < items[j].ID
	})
	return items
}

func (m *Manager) loadModelViewLocked(id, activeID string, prefs map[string]protocol.Live2DDisplayConfig, labelsPrefs map[string]protocol.Live2DModelLabels) (protocol.Live2DModelView, error) {
	modelDir, err := m.resolveExistingModelDirLocked(id)
	if err != nil {
		return protocol.Live2DModelView{}, err
	}
	inspected, err := m.inspectCache.GetOrInspect(id, modelDir)
	if err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: %v", ErrModelNotFound, err)
	}
	meta := readModelMeta(modelDir, id, inspected.entryRel)
	display := defaultDisplayConfig()
	if saved, ok := prefs[id]; ok {
		display = normalizeDisplayConfig(saved)
	}
	isActive := strings.EqualFold(id, activeID)
	publicURL := ""
	if isActive {
		publicURL = buildPublicModelURL(id, inspected.entryRel, inspected.versionTag)
	}
	return protocol.Live2DModelView{
		ID:              id,
		Name:            meta.Name,
		Description:     meta.Description,
		Builtin:         false,
		Active:          isActive,
		EntryFile:       inspected.entryRel,
		ModelURL:        publicURL,
		PreviewModelURL: buildStudioModelURL(id, inspected.entryRel, inspected.versionTag),
		ExpressionCount: len(inspected.expressions),
		MotionGroupCnt:  len(inspected.motionGroups),
		Expressions:     inspected.expressions,
		MotionGroups:    inspected.motionGroups,
		LipSyncParams:   inspected.lipSyncParams,
		FileCount:       inspected.fileCount,
		TotalBytes:      inspected.totalBytes,
		VersionTag:      inspected.versionTag,
		Display:         display,
		Labels:          labelsForModel(id, labelsPrefs),
	}, nil
}

func findModelMetaPath(modelDir string) string {
	canonical := filepath.Join(modelDir, metaFileName)
	if info, err := os.Lstat(canonical); err == nil && !info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		return canonical
	}
	entries, err := os.ReadDir(modelDir)
	if err != nil {
		return ""
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.EqualFold(ent.Name(), metaFileName) {
			continue
		}
		cand := filepath.Join(modelDir, ent.Name())
		if info, sErr := os.Lstat(cand); sErr == nil && !info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			return cand
		}
	}
	return ""
}

func readModelMeta(modelDir, id, entryRel string) modelMeta {
	fallback := modelMeta{
		ID:        id,
		Name:      defaultModelDisplayName(id, entryRel),
		EntryFile: entryRel,
	}
	metaPath := findModelMetaPath(modelDir)
	if metaPath == "" {
		return fallback
	}
	info, err := os.Lstat(metaPath)
	if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Size() > maxMetaJSONBytes {
		return fallback
	}
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return fallback
	}
	var parsed modelMeta
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fallback
	}
	if strings.TrimSpace(parsed.Name) != "" {
		fallback.Name = strings.TrimSpace(parsed.Name)
	}
	if strings.TrimSpace(parsed.Description) != "" {
		fallback.Description = strings.TrimSpace(parsed.Description)
	}
	return fallback
}

func writeModelMetaAtomic(modelDir string, meta modelMeta) error {
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal live2d meta: %w", err)
	}
	raw = append(raw, '\n')
	tmpPath := filepath.Join(modelDir, ".meta."+randomHex(4)+".tmp")
	if err := os.WriteFile(tmpPath, raw, 0o644); err != nil {
		return fmt.Errorf("write temp live2d meta: %w", err)
	}
	dstPath := filepath.Join(modelDir, metaFileName)
	if err := fsutil.RenameWithRetry(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("commit live2d meta: %w", err)
	}
	return nil
}

func defaultDisplayConfig() protocol.Live2DDisplayConfig {
	return protocol.Live2DDisplayConfig{
		Scale:   defaultSc,
		OffsetX: 0,
		OffsetY: 0,
	}
}

func validateDisplayConfig(cfg protocol.Live2DDisplayConfig) error {
	if math.IsNaN(cfg.Scale) || math.IsInf(cfg.Scale, 0) || cfg.Scale < minScale || cfg.Scale > maxScale {
		return fmt.Errorf("%w: 缩放比例必须在 %.2f ~ %.2f 之间", ErrInvalidDisplayParam, minScale, maxScale)
	}
	if math.IsNaN(cfg.OffsetX) || math.IsInf(cfg.OffsetX, 0) || cfg.OffsetX < minOffset || cfg.OffsetX > maxOffset {
		return fmt.Errorf("%w: 水平偏移必须在 %.1f ~ %.1f 之间", ErrInvalidDisplayParam, minOffset, maxOffset)
	}
	if math.IsNaN(cfg.OffsetY) || math.IsInf(cfg.OffsetY, 0) || cfg.OffsetY < minOffset || cfg.OffsetY > maxOffset {
		return fmt.Errorf("%w: 垂直偏移必须在 %.1f ~ %.1f 之间", ErrInvalidDisplayParam, minOffset, maxOffset)
	}
	return nil
}

func normalizeDisplayConfig(cfg protocol.Live2DDisplayConfig) protocol.Live2DDisplayConfig {
	sc := cfg.Scale
	if math.IsNaN(sc) || math.IsInf(sc, 0) || sc <= 0 {
		sc = defaultSc
	}
	if sc < minScale {
		sc = minScale
	} else if sc > maxScale {
		sc = maxScale
	}
	ox := clampFinite(cfg.OffsetX, minOffset, maxOffset)
	oy := clampFinite(cfg.OffsetY, minOffset, maxOffset)
	return protocol.Live2DDisplayConfig{
		Scale:   math.Round(sc*100) / 100,
		OffsetX: math.Round(ox*1000) / 1000,
		OffsetY: math.Round(oy*1000) / 1000,
	}
}

func clampFinite(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func buildPublicModelURL(id, entryRel, vTag string) string {
	return fmt.Sprintf("/api/live2d/active/%s/%s/files/%s", url.PathEscape(id), url.PathEscape(vTag), encodeURLPath(entryRel))
}

func buildStudioModelURL(id, entryRel, vTag string) string {
	return fmt.Sprintf("/api/studio/live2d/%s/%s/files/%s", url.PathEscape(id), url.PathEscape(vTag), encodeURLPath(entryRel))
}

func encodeURLPath(rel string) string {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

func defaultModelDisplayName(id, entryRel string) string {
	base := path.Base(entryRel)
	if idx := strings.Index(strings.ToLower(base), ".model3.json"); idx > 0 {
		return base[:idx]
	}
	return id
}

func inferNameFromEntry(entryRel, topDir string) string {
	base := path.Base(entryRel)
	if idx := strings.Index(strings.ToLower(base), ".model3.json"); idx > 0 {
		return base[:idx]
	}
	if strings.TrimSpace(topDir) != "" {
		return strings.TrimSpace(topDir)
	}
	return "自定义 Live2D 模型"
}
