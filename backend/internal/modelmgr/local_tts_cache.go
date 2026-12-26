package modelmgr

import (
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
)

const localTTSCacheTTL = 15 * time.Second

type localTTSCacheEntry struct {
	modelsDirKey string
	ttsDirExists bool
	ttsDirMod    time.Time
	cachedAt     time.Time
	items        []protocol.ModelView
}

// localTTSCache caches scanned external local TTS models under an isolated leaf RWMutex
// with a monotonic generation counter so concurrent scans started before Invalidate cannot
// write stale entries back into the cache within the same filesystem mtime quantum.
// It never references Manager or invokes callbacks while holding mu.
type localTTSCache struct {
	mu    sync.RWMutex
	ttl   time.Duration
	gen   uint64
	entry *localTTSCacheEntry
}

func newLocalTTSCache(ttl time.Duration) *localTTSCache {
	if ttl <= 0 {
		ttl = localTTSCacheTTL
	}
	return &localTTSCache{ttl: ttl}
}

// Generation returns the current cache generation. Callers should capture this before inspecting
// the filesystem so any concurrent Invalidate() during the observation window rejects stale writes.
func (c *localTTSCache) Generation() uint64 {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	gen := c.gen
	c.mu.RUnlock()
	return gen
}

func (c *localTTSCache) Get(dirKey string, ttsExists bool, ttsModTime time.Time) ([]protocol.ModelView, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	e := c.entry
	if e == nil ||
		e.modelsDirKey != dirKey ||
		e.ttsDirExists != ttsExists ||
		(ttsExists && !e.ttsDirMod.Equal(ttsModTime)) ||
		time.Since(e.cachedAt) >= c.ttl {
		return nil, false
	}
	return cloneModelViews(e.items), true
}

func (c *localTTSCache) SetMissing(gen uint64, dirKey string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen {
		return
	}
	c.entry = &localTTSCacheEntry{
		modelsDirKey: dirKey,
		ttsDirExists: false,
		cachedAt:     time.Now(),
	}
}

func (c *localTTSCache) SetReady(gen uint64, dirKey string, ttsModTime time.Time, items []protocol.ModelView) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen {
		return
	}
	c.entry = &localTTSCacheEntry{
		modelsDirKey: dirKey,
		ttsDirExists: true,
		ttsDirMod:    ttsModTime,
		cachedAt:     time.Now(),
		items:        cloneModelViews(items),
	}
}

func (c *localTTSCache) Invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.gen++
	c.entry = nil
	c.mu.Unlock()
}

func cloneModelViews(src []protocol.ModelView) []protocol.ModelView {
	if len(src) == 0 {
		return nil
	}
	out := make([]protocol.ModelView, len(src))
	for i, item := range src {
		if len(item.Speakers) > 0 {
			item.Speakers = append([]string(nil), item.Speakers...)
		} else {
			item.Speakers = nil
		}
		out[i] = item
	}
	return out
}
