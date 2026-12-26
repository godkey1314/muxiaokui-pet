// Package lifecycle lets one local backend serve several desktop frontends and exit
// on its own once the last frontend is gone.
package lifecycle

import (
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	// EnvLeaseMode switches the server into lease-governed lifetime (set by desktop frontends).
	EnvLeaseMode = "MUXIAOKUI_LEASE_MODE"
	// EnvLeaseGrace optionally overrides the idle grace period (Go duration, 0-1m); used by --check-runtime.
	EnvLeaseGrace = "MUXIAOKUI_LEASE_GRACE"
	// LeaseRoute is the long-lived endpoint each frontend holds open while it is alive.
	LeaseRoute = "/api/lifecycle/lease"

	maxLeaseGrace = time.Minute
)

// GraceFromEnv returns the idle grace period from EnvLeaseGrace, falling back to def when the
// variable is unset or not a duration within [0, 1m].
func GraceFromEnv(def time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(EnvLeaseGrace))
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 || d > maxLeaseGrace {
		return def
	}
	return d
}

// LeaseTracker counts open lease connections. When the count falls to zero it waits for a grace
// period (absorbing close-then-reopen) and then fires onIdle exactly once.
//
// Go cannot recall an AfterFunc callback that already started, so every armed timer carries a
// generation; a callback only fires if it is still the latest generation while no lease is held,
// and the decision plus the stop transition happen under one lock so no lease can be granted in between.
type LeaseTracker struct {
	grace  time.Duration
	onIdle func()

	mu       sync.Mutex
	onAttach func()
	active   int
	stopped  bool
	gen      uint64
	timer    *time.Timer
	done     chan struct{}
}

// SetOnAttach registers an optional non-blocking hook invoked each time a frontend lease is granted.
func (t *LeaseTracker) SetOnAttach(fn func()) {
	t.mu.Lock()
	t.onAttach = fn
	t.mu.Unlock()
}

// NewLeaseTracker arms the first-lease deadline: if no frontend ever attaches within firstLeaseWait,
// onIdle fires so an orphaned server does not linger.
func NewLeaseTracker(grace, firstLeaseWait time.Duration, onIdle func()) *LeaseTracker {
	t := &LeaseTracker{
		grace:  grace,
		onIdle: onIdle,
		done:   make(chan struct{}),
	}
	t.mu.Lock()
	t.armLocked(firstLeaseWait)
	t.mu.Unlock()
	return t
}

// armLocked replaces any pending idle timer with a new one of the next generation.
func (t *LeaseTracker) armLocked(after time.Duration) {
	if t.timer != nil {
		t.timer.Stop()
	}
	t.gen++
	gen := t.gen
	t.timer = time.AfterFunc(after, func() { t.fireIfIdle(gen) })
}

func (t *LeaseTracker) fireIfIdle(gen uint64) {
	t.mu.Lock()
	if t.stopped || t.active != 0 || gen != t.gen {
		t.mu.Unlock()
		return
	}
	t.stopLocked()
	t.mu.Unlock()
	t.onIdle()
}

func (t *LeaseTracker) stopLocked() {
	if t.stopped {
		return
	}
	t.stopped = true
	if t.timer != nil {
		t.timer.Stop()
	}
	close(t.done)
}

// Stop rejects new leases, releases held ones and cancels pending timers. It is idempotent.
func (t *LeaseTracker) Stop() {
	t.mu.Lock()
	t.stopLocked()
	t.mu.Unlock()
}

func (t *LeaseTracker) acquireWithHook() (bool, func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped {
		return false, nil
	}
	t.active++
	t.gen++ // invalidates any idle timer that already started running
	t.timer.Stop()
	return true, t.onAttach
}

func (t *LeaseTracker) release() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active--
	if t.active == 0 && !t.stopped {
		t.armLocked(t.grace)
	}
}

// ServeHTTP holds the connection open until the frontend disconnects or the server stops.
func (t *LeaseTracker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ok, onAttach := t.acquireWithHook()
	if !ok {
		http.Error(w, "server is shutting down", http.StatusServiceUnavailable)
		return
	}
	defer t.release()
	if onAttach != nil {
		onAttach()
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	select {
	case <-r.Context().Done():
	case <-t.done:
	}
}
