package live2d

import (
	"errors"
	"os"
	"strings"
	"sync"
	"time"
)

// modelInspectCache caches validated Live2D directory inspections under isolated leaf locks
// (inspectMu -> cacheMu) with miss coalescing, defensive deep copies on both write and read,
// and a monotonic generation counter that discards stale pre-invalidation scans.
// It never references Manager.
type modelInspectCache struct {
	ttl       time.Duration
	inspectFn func(modelDir string) (inspectedCacheEntry, error)
	inspectMu sync.Mutex
	cacheMu   sync.RWMutex
	gen       uint64
	entries   map[string]inspectedCacheEntry
}

func newModelInspectCache(
	ttl time.Duration,
	inspectFn func(modelDir string) (inspectedCacheEntry, error),
) *modelInspectCache {
	if ttl <= 0 {
		ttl = inspectCacheTTL
	}
	return &modelInspectCache{
		ttl:       ttl,
		inspectFn: inspectFn,
		entries:   make(map[string]inspectedCacheEntry),
	}
}

func normalizeInspectCacheKey(id string) string {
	return strings.ToLower(strings.TrimSpace(id))
}

func (c *modelInspectCache) Invalidate(id string) {
	if c == nil {
		return
	}
	c.cacheMu.Lock()
	c.gen++
	delete(c.entries, normalizeInspectCacheKey(id))
	c.cacheMu.Unlock()
}

func (c *modelInspectCache) GetOrInspect(id, modelDir string) (inspectedModel, error) {
	if c == nil || c.inspectFn == nil {
		return inspectedModel{}, errors.New("live2d inspect cache is not configured")
	}
	key := normalizeInspectCacheKey(id)

	c.cacheMu.RLock()
	entry, ok := c.entries[key]
	c.cacheMu.RUnlock()
	if ok && isInspectCacheFresh(modelDir, entry, c.ttl) {
		return cloneInspectedModel(entry.model), nil
	}

	// Coalesce concurrent cache misses (e.g. ~20 simultaneous model file fetches on page load)
	// so WalkDir + magic-header validation executes only once per model directory.
	c.inspectMu.Lock()
	defer c.inspectMu.Unlock()

	c.cacheMu.RLock()
	startGen := c.gen
	entry, ok = c.entries[key]
	c.cacheMu.RUnlock()
	if ok && isInspectCacheFresh(modelDir, entry, c.ttl) {
		return cloneInspectedModel(entry.model), nil
	}

	detailed, err := c.inspectFn(modelDir)
	if err != nil {
		// inspectMu serializes misses so no newer GetOrInspect could have populated key concurrently;
		// evict unconditionally even if another model's Invalidate bumped global gen.
		c.cacheMu.Lock()
		delete(c.entries, key)
		c.cacheMu.Unlock()
		return inspectedModel{}, err
	}

	stored := detailed
	stored.model = cloneInspectedModel(detailed.model)
	if stored.cachedAt.IsZero() {
		stored.cachedAt = time.Now()
	}

	c.cacheMu.Lock()
	if c.gen == startGen {
		c.entries[key] = stored
	}
	c.cacheMu.Unlock()
	return cloneInspectedModel(stored.model), nil
}

func cloneInspectedModel(src inspectedModel) inspectedModel {
	out := src
	out.expressions = append([]string{}, src.expressions...)
	out.motionGroups = append([]string{}, src.motionGroups...)
	out.lipSyncParams = append([]string{}, src.lipSyncParams...)
	return out
}

func isInspectCacheFresh(modelDir string, entry inspectedCacheEntry, ttl time.Duration) bool {
	if time.Since(entry.cachedAt) >= ttl {
		return false
	}
	dirInfo, err := os.Lstat(modelDir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 || !dirInfo.ModTime().Equal(entry.dirModTime) {
		return false
	}
	entryInfo, err := os.Stat(entry.entryAbs)
	if err != nil || entryInfo.IsDir() || !entryInfo.ModTime().Equal(entry.entryModTime) || entryInfo.Size() != entry.entrySize {
		return false
	}
	mocInfo, err := os.Stat(entry.mocAbs)
	if err != nil || mocInfo.IsDir() || !mocInfo.ModTime().Equal(entry.mocModTime) || mocInfo.Size() != entry.mocSize {
		return false
	}
	return true
}
