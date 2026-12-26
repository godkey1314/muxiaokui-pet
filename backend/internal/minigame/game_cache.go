package minigame

import (
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
)

const (
	gameCacheTTL = 10 * time.Second
)

type gameCacheEntry struct {
	dirModTime      time.Time
	manifestModTime time.Time
	manifestSize    int64
	cachedAt        time.Time
	game            loadedGame
}

// gameCatalogCache caches parsed minigame manifests and directory fingerprints under an isolated
// leaf RWMutex with defensive deep copies and a monotonic generation guard against stale writebacks.
// It never references Manager.
type gameCatalogCache struct {
	ttl     time.Duration
	mu      sync.RWMutex
	gen     uint64
	entries map[string]gameCacheEntry
}

func newGameCatalogCache(ttl time.Duration) *gameCatalogCache {
	if ttl <= 0 {
		ttl = gameCacheTTL
	}
	return &gameCatalogCache{
		ttl:     ttl,
		entries: make(map[string]gameCacheEntry),
	}
}

func (c *gameCatalogCache) Get(gameID string, dirMod, manifestMod time.Time, manifestSize int64) (loadedGame, bool, uint64) {
	if c == nil {
		return loadedGame{}, false, 0
	}
	c.mu.RLock()
	gen := c.gen
	entry, ok := c.entries[gameID]
	c.mu.RUnlock()

	if !ok {
		return loadedGame{}, false, gen
	}
	if time.Since(entry.cachedAt) >= c.ttl ||
		!entry.dirModTime.Equal(dirMod) ||
		!entry.manifestModTime.Equal(manifestMod) ||
		entry.manifestSize != manifestSize {
		return loadedGame{}, false, gen
	}
	return cloneLoadedGame(entry.game), true, gen
}

func (c *gameCatalogCache) Put(gen uint64, gameID string, dirMod, manifestMod time.Time, manifestSize int64, game loadedGame) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.gen == gen {
		c.entries[gameID] = gameCacheEntry{
			dirModTime:      dirMod,
			manifestModTime: manifestMod,
			manifestSize:    manifestSize,
			cachedAt:        time.Now(),
			game:            cloneLoadedGame(game),
		}
	}
	c.mu.Unlock()
}

func (c *gameCatalogCache) Invalidate(gameID string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.gen++
	delete(c.entries, gameID)
	c.mu.Unlock()
}

func cloneLoadedGame(src loadedGame) loadedGame {
	out := src
	out.manifest = cloneMinigameManifest(src.manifest)
	return out
}

func cloneMinigameManifest(src protocol.MinigameManifest) protocol.MinigameManifest {
	out := src
	if src.Controls != nil {
		out.Controls = append(make([]string, 0, len(src.Controls)), src.Controls...)
	}
	if src.Events != nil {
		out.Events = append(make([]protocol.MinigameEventSpec, 0, len(src.Events)), src.Events...)
	}
	if src.Assets != nil {
		out.Assets = append(make([]protocol.MinigameAssetSlotSpec, 0, len(src.Assets)), src.Assets...)
	}
	if src.Texts != nil {
		out.Texts = append(make([]protocol.MinigameTextSlotSpec, 0, len(src.Texts)), src.Texts...)
	}
	return out
}
