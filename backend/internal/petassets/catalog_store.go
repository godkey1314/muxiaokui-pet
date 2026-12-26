package petassets

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

// catalogStore encapsulates the mtime/size-guarded catalog snapshot cache (cacheMu)
// and atomic catalog.json persistence independently of Manager's broader lifecycle state.
type catalogStore struct {
	cacheMu  sync.RWMutex
	cached   bool
	modTime  time.Time
	size     int64
	snapshot catalogFile
}

func (s *catalogStore) load(rootDir string) (catalogFile, error) {
	empty := catalogFile{
		Version:    2,
		Items:      []itemRecord{},
		Animations: []animationRecord{},
	}
	rootInfo, err := os.Lstat(rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return empty, nil
		}
		return empty, fmt.Errorf("stat pet assets root: %w", err)
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return empty, fmt.Errorf("%w: 素材根目录无效", ErrInvalidFilePath)
	}

	catPath := filepath.Join(rootDir, catalogFileName)
	info, err := os.Lstat(catPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return empty, nil
		}
		return empty, fmt.Errorf("stat pet assets catalog: %w", err)
	}
	if info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Size() > maxCatalogBytes {
		return empty, fmt.Errorf("%w: 素材目录索引文件无效", ErrInvalidFilePath)
	}

	s.cacheMu.RLock()
	if s.cached && info.ModTime().Equal(s.modTime) && info.Size() == s.size {
		snap := cloneCatalog(s.snapshot)
		s.cacheMu.RUnlock()
		return snap, nil
	}
	s.cacheMu.RUnlock()

	realRoot, err := filepath.EvalSymlinks(rootDir)
	if err != nil {
		return empty, fmt.Errorf("resolve pet assets root: %w", err)
	}
	realCat, err := filepath.EvalSymlinks(catPath)
	if err != nil || !isSubpath(realRoot, realCat) {
		return empty, fmt.Errorf("%w: 素材索引路径越界", ErrInvalidFilePath)
	}
	raw, err := os.ReadFile(realCat)
	if err != nil {
		return empty, fmt.Errorf("read pet assets catalog: %w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		s.setCache(info.ModTime(), info.Size(), empty)
		return empty, nil
	}
	var cat catalogFile
	if err := json.Unmarshal(raw, &cat); err != nil {
		return empty, fmt.Errorf("parse pet assets catalog: %w", err)
	}
	if cat.Version < 2 {
		cat.Version = 2
	}
	if cat.Items == nil {
		cat.Items = []itemRecord{}
	}
	if cat.Animations == nil {
		cat.Animations = []animationRecord{}
	}
	s.setCache(info.ModTime(), info.Size(), cat)
	return cat, nil
}

func (s *catalogStore) setCache(modTime time.Time, size int64, cat catalogFile) {
	s.cacheMu.Lock()
	s.cached = true
	s.modTime = modTime
	s.size = size
	s.snapshot = cloneCatalog(cat)
	s.cacheMu.Unlock()
}

func (s *catalogStore) invalidate() {
	s.cacheMu.Lock()
	s.cached = false
	s.modTime = time.Time{}
	s.size = 0
	s.snapshot = catalogFile{}
	s.cacheMu.Unlock()
}

func (s *catalogStore) writeAtomic(rootDir string, cat catalogFile) error {
	if cat.Version < 2 {
		cat.Version = 2
	}
	if cat.Items == nil {
		cat.Items = []itemRecord{}
	}
	if cat.Animations == nil {
		cat.Animations = []animationRecord{}
	}
	raw, err := json.MarshalIndent(cat, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal pet assets catalog: %w", err)
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return fmt.Errorf("ensure pet assets root dir: %w", err)
	}
	tmpPath := filepath.Join(rootDir, ".catalog."+randomHex(4)+".tmp")
	if err := os.WriteFile(tmpPath, raw, 0o644); err != nil {
		return fmt.Errorf("write temp pet assets catalog: %w", err)
	}
	dstPath := filepath.Join(rootDir, catalogFileName)
	if err := fsutil.RenameWithRetry(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace pet assets catalog: %w", err)
	}
	s.invalidate()
	return nil
}

func (m *Manager) loadCatalogLocked() (catalogFile, error) {
	return m.catalog.load(m.rootDir)
}

func (m *Manager) invalidateCatalogCache() {
	m.catalog.invalidate()
}

func (m *Manager) writeCatalogAtomicLocked(cat catalogFile) error {
	if m.retired.Load() {
		return fmt.Errorf("%w: 角色作用域已删除", ErrAssetNotFound)
	}
	return m.catalog.writeAtomic(m.rootDir, cat)
}

func cloneCatalog(src catalogFile) catalogFile {
	out := catalogFile{
		Version:        src.Version,
		ItemCategories: append([]protocol.PetItemCategorySpec(nil), src.ItemCategories...),
		Items:          make([]itemRecord, len(src.Items)),
		Animations:     make([]animationRecord, len(src.Animations)),
	}
	for i, item := range src.Items {
		cp := item
		if item.Equippable != nil {
			eq := *item.Equippable
			cp.Equippable = &eq
		}
		if item.Frames != nil {
			cp.Frames = make([]assetFrameRecord, len(item.Frames))
			copy(cp.Frames, item.Frames)
		}
		out.Items[i] = cp
	}
	for i, anim := range src.Animations {
		cp := anim
		if anim.Frames != nil {
			cp.Frames = make([]assetFrameRecord, len(anim.Frames))
			copy(cp.Frames, anim.Frames)
		}
		out.Animations[i] = cp
	}
	return out
}
