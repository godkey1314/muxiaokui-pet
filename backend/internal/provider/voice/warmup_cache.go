package voice

import "sync"

// warmupCache stores the latest successful warmup outcome for a live sidecar process generation
// under its own leaf RWMutex. Monotonic invalidatedUpTo rejects stale out-of-order Store calls
// after stop/restart without nesting locks with SidecarSupervisor.mu.
type warmupCache struct {
	mu              sync.RWMutex
	invalidatedUpTo uint64
	procID          uint64
	key             string
	outcome         WarmupOutcome
}

func newWarmupCache() *warmupCache {
	return &warmupCache{}
}

func cloneWarmupOutcome(src WarmupOutcome) WarmupOutcome {
	dst := src
	if src.Warmed != nil {
		dst.Warmed = make(map[string]bool, len(src.Warmed))
		for k, v := range src.Warmed {
			dst.Warmed[k] = v
		}
	}
	if src.Errors != nil {
		dst.Errors = make(map[string]string, len(src.Errors))
		for k, v := range src.Errors {
			dst.Errors[k] = v
		}
	}
	return dst
}

func (c *warmupCache) Lookup(procID uint64, key string) (WarmupOutcome, bool) {
	if c == nil || procID == 0 {
		return WarmupOutcome{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if procID <= c.invalidatedUpTo || c.procID != procID || c.key != key {
		return WarmupOutcome{}, false
	}
	return cloneWarmupOutcome(c.outcome), true
}

func (c *warmupCache) SnapshotForProc(procID uint64) (map[string]bool, string, bool) {
	if c == nil || procID == 0 {
		return nil, "", false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if procID <= c.invalidatedUpTo || c.procID != procID {
		return nil, "", false
	}
	var warmed map[string]bool
	if len(c.outcome.Warmed) > 0 {
		warmed = make(map[string]bool, len(c.outcome.Warmed))
		for k, v := range c.outcome.Warmed {
			warmed[k] = v
		}
	}
	return warmed, c.outcome.TTSDevice, true
}

func (c *warmupCache) Store(procID uint64, key string, out WarmupOutcome) bool {
	if c == nil || procID == 0 {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if procID <= c.invalidatedUpTo {
		return false
	}
	c.procID = procID
	c.key = key
	c.outcome = cloneWarmupOutcome(out)
	return true
}

func (c *warmupCache) Reset(upToProcID uint64) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if upToProcID > c.invalidatedUpTo {
		c.invalidatedUpTo = upToProcID
	}
	if c.procID <= c.invalidatedUpTo {
		c.procID = 0
		c.key = ""
		c.outcome = WarmupOutcome{}
	}
}
