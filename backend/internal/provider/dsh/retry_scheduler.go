package dsh

import (
	"context"
	"sync"
)

// retryScheduler manages the single pending backoff-retry timer cancellation handle under a leaf mutex.
type retryScheduler struct {
	mu     sync.Mutex
	seq    uint64
	cancel context.CancelFunc
}

func newRetryScheduler() *retryScheduler {
	return &retryScheduler{}
}

// Replace installs a new cancellable context derived from baseCtx and cancels any prior pending retry.
// The returned cleanup cancels the context and clears this registration if it is still current.
func (r *retryScheduler) Replace(baseCtx context.Context) (context.Context, context.CancelFunc) {
	ctx, rawCancel := context.WithCancel(baseCtx)
	r.mu.Lock()
	r.seq++
	mySeq := r.seq
	prev := r.cancel
	r.cancel = rawCancel
	r.mu.Unlock()
	if prev != nil {
		prev()
	}
	cleanup := func() {
		r.mu.Lock()
		if r.seq == mySeq {
			r.cancel = nil
		}
		r.mu.Unlock()
		rawCancel()
	}
	return ctx, cleanup
}

// Cancel aborts any pending retry timer outside the lock and reports whether one was active.
func (r *retryScheduler) Cancel() bool {
	r.mu.Lock()
	cancel := r.cancel
	r.cancel = nil
	r.mu.Unlock()
	if cancel != nil {
		cancel()
		return true
	}
	return false
}
