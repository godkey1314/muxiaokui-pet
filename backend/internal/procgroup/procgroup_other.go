//go:build !windows

package procgroup

import (
	"context"
	"os"
	"sync"
	"time"
)

// ProcessGroup tracks a managed child process on non-Windows platforms.
type ProcessGroup struct {
	mu      sync.Mutex
	rootPID int
	closed  bool
}

func AttachProcessTree(rootPID int) *ProcessGroup {
	return &ProcessGroup{rootPID: rootPID}
}

func (g *ProcessGroup) HasJob() bool {
	return false
}

func (g *ProcessGroup) TerminateAndWait(_ context.Context, _ time.Duration) {
	if g == nil {
		return
	}
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	g.closed = true
	pid := g.rootPID
	g.rootPID = 0
	g.mu.Unlock()
	if pid <= 0 {
		return
	}
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

func (g *ProcessGroup) Close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.closed = true
	g.rootPID = 0
	g.mu.Unlock()
}
