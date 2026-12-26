package localllm

import (
	"sync"
	"time"
)

// idleReleaser manages a generation-tracked idle timer for releasing a temporarily
// started local llama-server instance, with its own isolated leaf mutex.
type idleReleaser struct {
	mu      sync.Mutex
	timer   *time.Timer
	seq     uint64
	stopped bool
}

func newIdleReleaser() *idleReleaser {
	return &idleReleaser{}
}

// Arm cancels any prior pending timer and schedules onFire after ttl for the new generation.
// Returns 0 if the releaser has already been shut down. onFire is always invoked outside mu.
func (r *idleReleaser) Arm(ttl time.Duration, onFire func(seq uint64)) uint64 {
	r.mu.Lock()
	if r.stopped {
		r.mu.Unlock()
		return 0
	}
	r.seq++
	seq := r.seq
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	r.timer = time.AfterFunc(ttl, func() {
		r.mu.Lock()
		active := !r.stopped && r.seq == seq
		if active {
			r.timer = nil
		}
		r.mu.Unlock()
		if !active || onFire == nil {
			return
		}
		onFire(seq)
	})
	r.mu.Unlock()
	return seq
}

// Cancel disarms any pending timer and invalidates all earlier generations.
func (r *idleReleaser) Cancel() {
	r.mu.Lock()
	r.seq++
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	r.mu.Unlock()
}

// CancelIfSeq disarms the timer only if seq is still the latest armed generation.
func (r *idleReleaser) CancelIfSeq(seq uint64) {
	if seq == 0 {
		return
	}
	r.mu.Lock()
	if r.seq == seq {
		r.seq++
		if r.timer != nil {
			r.timer.Stop()
			r.timer = nil
		}
	}
	r.mu.Unlock()
}

// IsCurrent reports whether seq is still the active non-stopped generation.
func (r *idleReleaser) IsCurrent(seq uint64) bool {
	if seq == 0 {
		return false
	}
	r.mu.Lock()
	ok := !r.stopped && r.seq == seq
	r.mu.Unlock()
	return ok
}

// Shutdown permanently disables future Arm calls and cancels any pending timer.
func (r *idleReleaser) Shutdown() {
	r.mu.Lock()
	r.stopped = true
	r.seq++
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	r.mu.Unlock()
}
