package dsh

import (
	"context"
	"sync"
	"sync/atomic"
)

// stateNotifier decouples Supervisor lifecycle callbacks from opMu/mu so external listeners
// never run while supervisor locks are held, while a single-flight coalescing drain guarantees
// strictly monotonic serial delivery without reentrant deadlock.
type stateNotifier struct {
	mu         sync.RWMutex
	onReady    func(ctx context.Context, client *Client)
	onState    func(state, errMsg string)
	seq        atomic.Uint64
	suppressed atomic.Bool

	emitMu      sync.Mutex
	emitting    bool
	pending     *stateEvent
	lastEmitted uint64
	idleCh      chan struct{}
}

// stateEvent is a lock-free token capturing one state transition for emission after unlocking.
type stateEvent struct {
	notifier *stateNotifier
	seq      uint64
	state    string
	errMsg   string
}

func newStateNotifier(onReady func(ctx context.Context, client *Client), onState func(state, errMsg string)) *stateNotifier {
	return &stateNotifier{
		onReady: onReady,
		onState: onState,
	}
}

func (n *stateNotifier) SetCallbacks(onReady func(ctx context.Context, client *Client), onState func(state, errMsg string)) {
	n.mu.Lock()
	n.onReady = onReady
	n.onState = onState
	n.mu.Unlock()
}

func (n *stateNotifier) OnReady() func(ctx context.Context, client *Client) {
	n.mu.RLock()
	fn := n.onReady
	n.mu.RUnlock()
	return fn
}

// Suppress permanently silences future state emissions (used during Supervisor.Shutdown).
func (n *stateNotifier) Suppress() {
	n.suppressed.Store(true)
	n.seq.Add(1)
	n.emitMu.Lock()
	n.pending = nil
	n.emitMu.Unlock()
}

// WaitIdle blocks until any currently executing onState callback finishes draining.
func (n *stateNotifier) WaitIdle() {
	for {
		n.emitMu.Lock()
		if !n.emitting {
			n.emitMu.Unlock()
			return
		}
		ch := n.idleCh
		n.emitMu.Unlock()
		<-ch
	}
}

// SuppressAndWait permanently silences future state emissions and waits for any in-flight callback to exit.
func (n *stateNotifier) SuppressAndWait() {
	n.Suppress()
	n.WaitIdle()
}

// AdvanceSeq invalidates any previously prepared but not yet emitted state events.
func (n *stateNotifier) AdvanceSeq() {
	n.seq.Add(1)
}

// Prepare atomically records a new observable state transition without taking any mutex.
func (n *stateNotifier) Prepare(state, errMsg string) stateEvent {
	seq := n.seq.Add(1)
	if n.suppressed.Load() {
		return stateEvent{}
	}
	return stateEvent{
		notifier: n,
		seq:      seq,
		state:    state,
		errMsg:   errMsg,
	}
}

// Emit invokes the registered onState listener with zero locks held using single-flight
// coalescing drain: superseded or suppressed events are skipped, concurrent/reentrant callers
// enqueue only the newest state and return immediately without deadlocking.
func (e stateEvent) Emit() {
	n := e.notifier
	if n == nil || n.suppressed.Load() {
		return
	}

	n.emitMu.Lock()
	if n.suppressed.Load() || e.seq <= n.lastEmitted || n.seq.Load() != e.seq {
		n.emitMu.Unlock()
		return
	}
	if n.emitting {
		if n.pending == nil || e.seq > n.pending.seq {
			cp := e
			n.pending = &cp
		}
		n.emitMu.Unlock()
		return
	}
	n.emitting = true
	n.idleCh = make(chan struct{})
	cur := e
	n.emitMu.Unlock()

	finishedNormally := false
	defer func() {
		if finishedNormally {
			return
		}
		n.emitMu.Lock()
		n.emitting = false
		n.pending = nil
		ch := n.idleCh
		n.idleCh = nil
		n.emitMu.Unlock()
		if ch != nil {
			close(ch)
		}
	}()

	for {
		if !n.suppressed.Load() && n.seq.Load() == cur.seq {
			n.mu.RLock()
			fn := n.onState
			n.mu.RUnlock()
			if fn != nil && !n.suppressed.Load() && n.seq.Load() == cur.seq {
				fn(cur.state, cur.errMsg)
			}
		}

		n.emitMu.Lock()
		if cur.seq > n.lastEmitted {
			n.lastEmitted = cur.seq
		}
		next := n.pending
		n.pending = nil
		if next != nil && !n.suppressed.Load() && next.seq > n.lastEmitted && n.seq.Load() == next.seq {
			cur = *next
			n.emitMu.Unlock()
			continue
		}
		n.emitting = false
		ch := n.idleCh
		n.idleCh = nil
		finishedNormally = true
		n.emitMu.Unlock()
		if ch != nil {
			close(ch)
		}
		return
	}
}
