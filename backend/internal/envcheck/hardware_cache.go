package envcheck

import (
	"context"
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
)

type hwSnapshot struct {
	cpuName  string
	ramGB    float64
	gpus     []protocol.GPUInfo
	gpuLUIDs []string
	warnings []string
	at       time.Time
}

// hardwareCache serializes hardware probes behind probeMu to prevent concurrent probe stampedes
// and stores cacheable snapshots under mu with defensive deep copies.
type hardwareCache struct {
	probeMu sync.Mutex
	mu      sync.RWMutex
	ttl     time.Duration
	cached  *hwSnapshot
}

func newHardwareCache(ttl time.Duration) *hardwareCache {
	return &hardwareCache{ttl: ttl}
}

func cloneHWSnapshot(s *hwSnapshot) hwSnapshot {
	if s == nil {
		return hwSnapshot{}
	}
	out := *s
	if len(s.gpus) > 0 {
		out.gpus = append([]protocol.GPUInfo(nil), s.gpus...)
	} else {
		out.gpus = nil
	}
	if len(s.gpuLUIDs) > 0 {
		out.gpuLUIDs = append([]string(nil), s.gpuLUIDs...)
	} else {
		out.gpuLUIDs = nil
	}
	if len(s.warnings) > 0 {
		out.warnings = append([]string(nil), s.warnings...)
	} else {
		out.warnings = nil
	}
	return out
}

func (c *hardwareCache) readFresh() (hwSnapshot, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.cached != nil && time.Since(c.cached.at) < c.ttl {
		return cloneHWSnapshot(c.cached), true
	}
	return hwSnapshot{}, false
}

// GetOrProbe returns a fresh cached hardware snapshot or coalesces concurrent probes via probeMu.
// Non-cacheable degraded snapshots (cacheable == false) are returned as deep copies without
// polluting the cache.
func (c *hardwareCache) GetOrProbe(
	ctx context.Context,
	forceRefresh bool,
	probeFn func(context.Context) (hwSnapshot, bool, error),
) (hwSnapshot, error) {
	if !forceRefresh {
		if cached, ok := c.readFresh(); ok {
			return cached, nil
		}
	}

	c.probeMu.Lock()
	defer c.probeMu.Unlock()

	if !forceRefresh {
		if cached, ok := c.readFresh(); ok {
			return cached, nil
		}
	}

	if err := ctx.Err(); err != nil {
		return hwSnapshot{}, err
	}
	if probeFn == nil {
		return hwSnapshot{}, nil
	}

	snap, cacheable, err := probeFn(ctx)
	if err != nil {
		return hwSnapshot{}, err
	}
	if cacheable {
		if snap.at.IsZero() {
			snap.at = time.Now()
		}
		stored := cloneHWSnapshot(&snap)
		c.mu.Lock()
		c.cached = &stored
		c.mu.Unlock()
	}
	return cloneHWSnapshot(&snap), nil
}

// CachedOrNative returns any cached hardware snapshot without checking TTL, or runs the fast
// native probe once to populate an empty cache without spawning PowerShell.
func (c *hardwareCache) CachedOrNative(nativeFn func() (hwSnapshot, bool)) (hwSnapshot, bool) {
	if c == nil {
		return hwSnapshot{}, false
	}
	c.mu.RLock()
	if c.cached != nil {
		cached := cloneHWSnapshot(c.cached)
		c.mu.RUnlock()
		return cached, true
	}
	c.mu.RUnlock()

	if nativeFn == nil {
		return hwSnapshot{}, false
	}
	snap, ok := nativeFn()
	if !ok {
		return hwSnapshot{}, false
	}
	if snap.at.IsZero() {
		snap.at = time.Now()
	}
	c.mu.Lock()
	if c.cached == nil {
		stored := cloneHWSnapshot(&snap)
		c.cached = &stored
	}
	cached := cloneHWSnapshot(c.cached)
	c.mu.Unlock()
	return cached, true
}
