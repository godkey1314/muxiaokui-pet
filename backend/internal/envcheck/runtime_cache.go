package envcheck

import (
	"context"
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
)

type runtimeSnapshot struct {
	runtimes []protocol.RuntimeComponent
	warnings []string
	at       time.Time
}

// runtimeCache serializes isolated runtime probes behind probeMu and stores results under mu
// with a monotonic invalidation generation so concurrent Invalidate calls reject stale write-backs.
type runtimeCache struct {
	probeMu sync.Mutex
	mu      sync.RWMutex
	ttl     time.Duration
	gen     uint64
	cached  *runtimeSnapshot
}

func newRuntimeCache(ttl time.Duration) *runtimeCache {
	return &runtimeCache{ttl: ttl}
}

func cloneRuntimeSnapshot(s *runtimeSnapshot) ([]protocol.RuntimeComponent, []string) {
	if s == nil {
		return nil, nil
	}
	var runtimes []protocol.RuntimeComponent
	if len(s.runtimes) > 0 {
		runtimes = append([]protocol.RuntimeComponent(nil), s.runtimes...)
	}
	var warnings []string
	if len(s.warnings) > 0 {
		warnings = append([]string(nil), s.warnings...)
	}
	return runtimes, warnings
}

func (c *runtimeCache) readFresh() ([]protocol.RuntimeComponent, []string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.cached != nil && time.Since(c.cached.at) < c.ttl {
		runtimes, warnings := cloneRuntimeSnapshot(c.cached)
		return runtimes, warnings, true
	}
	return nil, nil, false
}

// Invalidate clears the cached runtime snapshot and advances gen so any in-flight probe started
// before invalidation cannot write stale results back into the cache.
func (c *runtimeCache) Invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.gen++
	c.cached = nil
	c.mu.Unlock()
}

// GetOrProbe returns a fresh cached runtime snapshot or coalesces concurrent probes via probeMu.
func (c *runtimeCache) GetOrProbe(
	ctx context.Context,
	forceRefresh bool,
	probeFn func(context.Context) ([]protocol.RuntimeComponent, []string, error),
) ([]protocol.RuntimeComponent, []string, error) {
	if !forceRefresh {
		if runtimes, warnings, ok := c.readFresh(); ok {
			return runtimes, warnings, nil
		}
	}

	c.probeMu.Lock()
	defer c.probeMu.Unlock()

	if !forceRefresh {
		if runtimes, warnings, ok := c.readFresh(); ok {
			return runtimes, warnings, nil
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if probeFn == nil {
		return nil, nil, nil
	}

	c.mu.RLock()
	probeGen := c.gen
	c.mu.RUnlock()

	runtimes, warnings, err := probeFn(ctx)
	if err != nil {
		return nil, nil, err
	}

	stored := runtimeSnapshot{
		at: time.Now(),
	}
	if len(runtimes) > 0 {
		stored.runtimes = append([]protocol.RuntimeComponent(nil), runtimes...)
	}
	if len(warnings) > 0 {
		stored.warnings = append([]string(nil), warnings...)
	}
	c.mu.Lock()
	if c.gen == probeGen {
		c.cached = &stored
	}
	c.mu.Unlock()

	outRuntimes, outWarnings := cloneRuntimeSnapshot(&stored)
	return outRuntimes, outWarnings, nil
}
