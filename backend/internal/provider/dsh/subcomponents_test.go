package dsh

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestStreamRegistryConcurrentRegisterDispatchAndCloseAll(t *testing.T) {
	reg := newStreamRegistry()

	const workers = 16
	handles := make([]*StreamHandle, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			handles[idx] = reg.Register(nil)
		}(i)
	}
	wg.Wait()

	seen := make(map[string]struct{}, workers)
	for _, h := range handles {
		if h == nil || h.id == "" {
			t.Fatalf("expected non-empty handle from Register, got %+v", h)
		}
		if _, dup := seen[h.id]; dup {
			t.Fatalf("duplicate stream id allocated: %s", h.id)
		}
		seen[h.id] = struct{}{}
	}

	// Non-terminal frame keeps stream registered; terminal "end" removes and closes it.
	hEnd := handles[0]
	reg.Dispatch(hEnd.id, StreamFrame{Type: "item", Value: json.RawMessage(`"chunk-1"`)})
	reg.Dispatch(hEnd.id, StreamFrame{Type: "end"})
	// Dispatching again after terminal removal must be a safe no-op.
	reg.Dispatch(hEnd.id, StreamFrame{Type: "item", Value: json.RawMessage(`"late"`)})

	var endFrames []StreamFrame
	for f := range hEnd.Events() {
		endFrames = append(endFrames, f)
	}
	if len(endFrames) != 2 || endFrames[0].Type != "item" || endFrames[1].Type != "end" {
		t.Fatalf("unexpected frames on terminal end stream: %+v", endFrames)
	}
	if _, stillPresent := reg.Remove(hEnd.id); stillPresent {
		t.Fatalf("expected stream %s to be detached automatically on end frame", hEnd.id)
	}

	// Terminal "error" also removes and closes the stream.
	hErr := handles[1]
	reg.Dispatch(hErr.id, StreamFrame{Type: "error", Error: &RPCError{Code: "test/fail", Message: "boom"}})
	var errFrames []StreamFrame
	for f := range hErr.Events() {
		errFrames = append(errFrames, f)
	}
	if len(errFrames) != 1 || errFrames[0].Type != "error" || errFrames[0].Error == nil || errFrames[0].Error.Code != "test/fail" {
		t.Fatalf("unexpected frames on terminal error stream: %+v", errFrames)
	}
	if _, stillPresent := reg.Remove(hErr.id); stillPresent {
		t.Fatalf("expected stream %s to be detached automatically on error frame", hErr.id)
	}

	// RemoveIf only deletes when target pointer matches.
	hKeep := handles[2]
	if reg.RemoveIf(hKeep.id, handles[3]) {
		t.Fatalf("RemoveIf must not delete when target handle mismatches")
	}
	if !reg.RemoveIf(hKeep.id, hKeep) {
		t.Fatalf("RemoveIf must delete when target handle matches")
	}
	if reg.RemoveIf(hKeep.id, hKeep) {
		t.Fatalf("second RemoveIf must report false")
	}
	hKeep.closeChan()

	// Remove returns existing handle once.
	hRem := handles[3]
	got, ok := reg.Remove(hRem.id)
	if !ok || got != hRem {
		t.Fatalf("expected Remove to return handle %s, got ok=%v handle=%p", hRem.id, ok, got)
	}
	if _, ok := reg.Remove(hRem.id); ok {
		t.Fatalf("second Remove for %s must report false", hRem.id)
	}
	hRem.closeChan()

	// CloseAll detaches and closes every remaining registered stream safely and idempotently.
	reg.CloseAll()
	reg.CloseAll()
	for i := 4; i < workers; i++ {
		select {
		case _, open := <-handles[i].Events():
			if open {
				t.Fatalf("expected handle[%d] channel closed after CloseAll", i)
			}
		default:
			t.Fatalf("handle[%d] channel remained open after CloseAll", i)
		}
		if _, present := reg.Remove(handles[i].id); present {
			t.Fatalf("expected handle[%d] detached after CloseAll", i)
		}
	}
}

func TestRetrySchedulerReplaceCancelAndIdempotency(t *testing.T) {
	sched := newRetryScheduler()
	if sched.Cancel() {
		t.Fatalf("expected Cancel on empty scheduler to return false")
	}

	ctx1, clean1 := sched.Replace(context.Background())
	if ctx1.Err() != nil {
		t.Fatalf("expected ctx1 active before replacement, got %v", ctx1.Err())
	}

	// Replacing must cancel prior context immediately while keeping the new context active.
	ctx2, clean2 := sched.Replace(context.Background())
	if ctx1.Err() == nil {
		t.Fatalf("expected ctx1 to be canceled when superseded by Replace")
	}
	if ctx2.Err() != nil {
		t.Fatalf("expected ctx2 active after Replace, got %v", ctx2.Err())
	}
	// Running superseded cleanup must not clear the newer active registration.
	clean1()
	if ctx2.Err() != nil {
		t.Fatalf("stale cleanup must not cancel newer context, got %v", ctx2.Err())
	}

	// Cancel cancels active retry, returns true once, and is idempotent thereafter.
	if !sched.Cancel() {
		t.Fatalf("expected Cancel to return true when retry was pending")
	}
	if ctx2.Err() == nil {
		t.Fatalf("expected ctx2 canceled after Cancel")
	}
	if sched.Cancel() {
		t.Fatalf("expected second Cancel to be idempotent and return false")
	}
	clean2()

	// Active cleanup cancels its context and clears the registration so subsequent Cancel returns false.
	ctx3, clean3 := sched.Replace(context.Background())
	if ctx3.Err() != nil {
		t.Fatalf("expected ctx3 active after Replace, got %v", ctx3.Err())
	}
	clean3()
	if ctx3.Err() == nil {
		t.Fatalf("expected clean3 to cancel ctx3")
	}
	if sched.Cancel() {
		t.Fatalf("expected Cancel to return false after active cleanup cleared registration")
	}

	// Concurrent stress across Replace / Cancel / cleanup must not race or deadlock.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 40; j++ {
				_, c := sched.Replace(context.Background())
				if j%2 == 0 {
					sched.Cancel()
				}
				c()
			}
		}()
	}
	wg.Wait()
	sched.Cancel()
}

func TestStateNotifierSequenceDropsStaleAndSuppressesAfterShutdown(t *testing.T) {
	var (
		mu       sync.Mutex
		recorded []string
	)
	n := newStateNotifier(nil, func(state, errMsg string) {
		mu.Lock()
		recorded = append(recorded, state+":"+errMsg)
		mu.Unlock()
	})

	// Stale prepared event must be dropped once a newer Prepare supersedes its sequence number.
	evStale := n.Prepare("starting", "old")
	evLatest := n.Prepare("stopped", "")
	evStale.Emit()
	evLatest.Emit()

	mu.Lock()
	got := append([]string(nil), recorded...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "stopped:" {
		t.Fatalf("expected only latest event emitted, got %v", got)
	}

	// AdvanceSeq invalidates previously prepared events.
	evInvalidated := n.Prepare("starting", "before-advance")
	n.AdvanceSeq()
	evInvalidated.Emit()
	mu.Lock()
	countAfterAdvance := len(recorded)
	mu.Unlock()
	if countAfterAdvance != 1 {
		t.Fatalf("expected AdvanceSeq to drop stale prepared event, got %v", recorded)
	}

	// Reentrant SetCallbacks/OnReady inside onState must not deadlock (zero locks held during Emit).
	var reentrantOK atomic.Bool
	n.SetCallbacks(
		func(context.Context, *Client) {},
		func(state, _ string) {
			if state == "ready" {
				if n.OnReady() == nil {
					t.Errorf("expected OnReady callback visible inside onState")
				}
				n.SetCallbacks(nil, func(string, string) {})
				reentrantOK.Store(true)
			}
		},
	)
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		n.Prepare("ready", "").Emit()
	}()
	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("reentrant SetCallbacks/OnReady inside onState deadlocked")
	}
	if !reentrantOK.Load() {
		t.Fatalf("expected reentrant onState callback to execute")
	}

	// Suppress silences both already-prepared and newly-prepared events.
	var afterSuppress atomic.Int32
	n.SetCallbacks(nil, func(string, string) {
		afterSuppress.Add(1)
	})
	evBeforeSuppress := n.Prepare("starting", "")
	n.Suppress()
	evAfterSuppress := n.Prepare("stopped", "")
	evBeforeSuppress.Emit()
	evAfterSuppress.Emit()
	if afterSuppress.Load() != 0 {
		t.Fatalf("expected 0 emissions after Suppress, got %d", afterSuppress.Load())
	}
}

// TestStateNotifierSingleFlightCoalescingOrder verifies [P1-1]: concurrent Emit calls while a lower-seq
// callback is blocked are coalesced into a single strictly monotonic serial drain, and stale low-seq
// events can never overwrite newer states.
func TestStateNotifierSingleFlightCoalescingOrder(t *testing.T) {
	var (
		enteredFirst  = make(chan struct{})
		releaseFirst  = make(chan struct{})
		activeCount   atomic.Int32
		maxConcurrent atomic.Int32
		histMu        sync.Mutex
		history       []string
	)
	n := newStateNotifier(nil, func(state, _ string) {
		cur := activeCount.Add(1)
		for {
			prev := maxConcurrent.Load()
			if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer activeCount.Add(-1)

		histMu.Lock()
		history = append(history, state)
		histMu.Unlock()

		if state == "starting" {
			close(enteredFirst)
			<-releaseFirst
		}
	})

	evStaleBefore := n.Prepare("error", "stale")
	ev1 := n.Prepare("starting", "")

	g1Done := make(chan struct{})
	go func() {
		defer close(g1Done)
		ev1.Emit()
	}()
	<-enteredFirst

	// While ev1("starting") is blocked inside onState, prepare higher-seq events and emit them concurrently.
	ev2 := n.Prepare("ready", "")
	ev3 := n.Prepare("stopped", "")

	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); ev2.Emit() }()
	go func() { defer wg.Done(); ev3.Emit() }()
	go func() { defer wg.Done(); evStaleBefore.Emit() }()

	doneWait := make(chan struct{})
	go func() {
		wg.Wait()
		close(doneWait)
	}()
	select {
	case <-doneWait:
	case <-time.After(2 * time.Second):
		t.Fatalf("concurrent Emit callers blocked instead of coalescing immediately")
	}

	close(releaseFirst)
	select {
	case <-g1Done:
	case <-time.After(2 * time.Second):
		t.Fatalf("single-flight drain did not complete in time")
	}

	// Late stale emission after drain must also be dropped (seq <= lastEmitted).
	evStaleBefore.Emit()
	ev2.Emit()

	if maxConcurrent.Load() != 1 {
		t.Fatalf("expected strictly serial onState execution (maxConcurrent=1), got %d", maxConcurrent.Load())
	}
	histMu.Lock()
	got := append([]string(nil), history...)
	histMu.Unlock()
	if len(got) != 2 || got[0] != "starting" || got[1] != "stopped" {
		t.Fatalf("expected coalesced monotonic sequence [starting stopped], got %v", got)
	}
}

// TestStateNotifierAdvanceSeqBlocksStaleReadyDuringStopWindow verifies that invalidating pending
// events during the stopping window drops stale prepared "ready" callbacks before "stopped" fires.
func TestStateNotifierAdvanceSeqBlocksStaleReadyDuringStopWindow(t *testing.T) {
	var (
		mu      sync.Mutex
		history []string
	)
	n := newStateNotifier(nil, func(state, _ string) {
		mu.Lock()
		history = append(history, state)
		mu.Unlock()
	})

	evReady := n.Prepare("ready", "")
	// Simulate stopProcessLocked transitioning to "stopping" and calling AdvanceSeq().
	n.AdvanceSeq()
	evReady.Emit()

	n.Prepare("stopped", "").Emit()

	mu.Lock()
	got := append([]string(nil), history...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "stopped" {
		t.Fatalf("expected stale ready event dropped during stop window leaving only [stopped], got %v", got)
	}
}

// TestStateNotifierSuppressAndWaitDrainsInFlightCallback verifies SuppressAndWait / WaitIdle block
// until an active onState callback exits and silence any subsequent emissions.
func TestStateNotifierSuppressAndWaitDrainsInFlightCallback(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var (
		exited       atomic.Bool
		afterWaitCnt atomic.Int32
	)
	n := newStateNotifier(nil, func(state, _ string) {
		if state == "starting" {
			close(entered)
			<-release
			exited.Store(true)
			return
		}
		afterWaitCnt.Add(1)
	})

	go n.Prepare("starting", "").Emit()
	<-entered

	waitDone := make(chan struct{})
	go func() {
		defer close(waitDone)
		n.SuppressAndWait()
	}()

	select {
	case <-waitDone:
		t.Fatalf("SuppressAndWait returned before in-flight callback finished")
	case <-time.After(50 * time.Millisecond):
	}

	close(release)
	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("SuppressAndWait did not return after in-flight callback exited")
	}
	if !exited.Load() {
		t.Fatalf("expected in-flight callback to have fully exited before SuppressAndWait returned")
	}

	n.Prepare("stopped", "").Emit()
	if afterWaitCnt.Load() != 0 {
		t.Fatalf("expected 0 callbacks after SuppressAndWait, got %d", afterWaitCnt.Load())
	}
}

// TestSupervisorStopWindowDropsPreparedReady verifies stopProcessLocked invalidates any pre-prepared
// stale "ready" event as soon as the supervisor enters "stopping", before the child finishes exiting.
func TestSupervisorStopWindowDropsPreparedReady(t *testing.T) {
	rtDir, dshHome := seedFakeDSHRuntimeAndProfile(t, t.TempDir())
	probeEntered := make(chan struct{})
	releaseProbe := make(chan struct{})
	var probeOnce sync.Once
	var (
		histMu  sync.Mutex
		history []string
	)
	sup := NewSupervisor(SupervisorConfig{
		RuntimeDir: rtDir,
		DSHHome:    dshHome,
		Runner: &stubProfileRunner{
			fn: func(_ context.Context, _ []string, _, _ string, _ ...string) ([]byte, error) {
				probeOnce.Do(func() { close(probeEntered) })
				select {
				case <-releaseProbe:
				case <-time.After(3 * time.Second):
				}
				return []byte("v24.24.0\n"), nil
			},
		},
		StartupTimeout:   5 * time.Second,
		WaitDelay:        150 * time.Millisecond,
		RetryBaseBackoff: 20 * time.Millisecond,
		OnState: func(state, _ string) {
			histMu.Lock()
			history = append(history, state)
			histMu.Unlock()
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() {
		select {
		case <-releaseProbe:
		default:
			close(releaseProbe)
		}
		sup.Shutdown()
	})

	if err := sup.StartAsync(); err != nil {
		t.Fatalf("StartAsync: %v", err)
	}
	select {
	case <-probeEntered:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for superviseProcess version probe")
	}

	// Simulate an in-flight "ready" event prepared just before StopProcess enters "stopping".
	staleReady := sup.notifier.Prepare("ready", "")

	stopDone := make(chan struct{})
	go func() {
		defer close(stopDone)
		sup.StopProcess()
	}()

	// Wait until StopProcess has transitioned into the "stopping" window while blocked on <-done.
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, st := sup.ProcessSnapshot(); st == "stopping" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for supervisor to enter stopping state")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Emit stale "ready" right inside the "stopping" window (before "stopped" is prepared).
	staleReady.Emit()

	histMu.Lock()
	midHistory := append([]string(nil), history...)
	histMu.Unlock()
	if len(midHistory) != 1 || midHistory[0] != "starting" {
		t.Fatalf("stale ready leaked during stopping window: %v", midHistory)
	}

	close(releaseProbe)
	select {
	case <-stopDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for StopProcess to finish")
	}

	histMu.Lock()
	got := append([]string(nil), history...)
	histMu.Unlock()
	if len(got) != 2 || got[0] != "starting" || got[1] != "stopped" {
		t.Fatalf("expected stale ready event dropped leaving [starting stopped], got %v", got)
	}
}

// TestSupervisorOnStateCallbackReentrantStatusAndStopProcessNoDeadlock is the [P3-5] regression test:
// calling Status() and StopProcess() synchronously inside OnState("starting") must never deadlock on opMu/mu
// and must settle cleanly in "stopped" with zero stale state overwrite.
func TestSupervisorOnStateCallbackReentrantStatusAndStopProcessNoDeadlock(t *testing.T) {
	srv, _ := newMockDSHServer(t)
	rtDir, dshHome := seedFakeDSHRuntimeAndProfile(t, t.TempDir())

	var (
		sup           *Supervisor
		triggeredStop atomic.Bool
		statusInCB    atomic.Value
		activeCB      atomic.Int32
		maxConcurrent atomic.Int32
		histMu        sync.Mutex
		history       []string
	)

	sup = NewSupervisor(SupervisorConfig{
		RuntimeDir:       rtDir,
		DSHHome:          dshHome,
		Runner:           newVersionProbeRunner(FindDSHEntryScript(rtDir)),
		StartupTimeout:   5 * time.Second,
		WaitDelay:        150 * time.Millisecond,
		RetryBaseBackoff: 20 * time.Millisecond,
		OnState: func(state, _ string) {
			cur := activeCB.Add(1)
			for {
				prev := maxConcurrent.Load()
				if cur <= prev || maxConcurrent.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer activeCB.Add(-1)

			histMu.Lock()
			history = append(history, state)
			histMu.Unlock()
			if state == "starting" && triggeredStop.CompareAndSwap(false, true) {
				st := sup.Status(context.Background(), "")
				statusInCB.Store(st.State)
				sup.StopProcess()
			}
		},
		CommandFactory: func(ctx context.Context, _ []string, workDir, _, _, _ string, _ []string) *exec.Cmd {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDSHSupervisorHelperProcess$")
			cmd.Dir = workDir
			cmd.Env = append(append([]string(nil), os.Environ()...),
				"GO_WANT_DSH_HELPER_MODE=emit_url_then_sleep",
				"GO_WANT_DSH_LAUNCH_URL="+srv.URL+"/?token=reentrant-tok",
			)
			return cmd
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(sup.Shutdown)

	errCh := make(chan error, 1)
	go func() {
		errCh <- sup.StartAsync()
	}()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("StartAsync failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("deadlock detected: StartAsync did not return within 3s when OnState called Status+StopProcess")
	}

	if !triggeredStop.Load() {
		t.Fatalf("expected OnState(\"starting\") callback to trigger reentrant StopProcess")
	}
	if gotStatus, _ := statusInCB.Load().(string); gotStatus != "starting" {
		t.Fatalf("expected Status() inside OnState(\"starting\") to report \"starting\", got %q", gotStatus)
	}

	pid, st := sup.ProcessSnapshot()
	if pid != 0 || st != "stopped" {
		t.Fatalf("expected final snapshot pid=0 state=stopped after reentrant StopProcess, got pid=%d state=%q", pid, st)
	}

	if maxConcurrent.Load() != 1 {
		t.Fatalf("expected strictly serial onState callback execution, got maxConcurrent=%d", maxConcurrent.Load())
	}
	histMu.Lock()
	gotHistory := append([]string(nil), history...)
	histMu.Unlock()
	if len(gotHistory) != 2 || gotHistory[0] != "starting" || gotHistory[1] != "stopped" {
		t.Fatalf("expected strictly ordered callback sequence [starting stopped], got %v", gotHistory)
	}
}

// TestSupervisorOnStateErrorCallbackReentrantStopProcessNoDeadlock verifies early-error launch paths
// also invoke OnState outside opMu/mu without deadlocking when listeners reenter Status/StopProcess.
func TestSupervisorOnStateErrorCallbackReentrantStopProcessNoDeadlock(t *testing.T) {
	var (
		sup           *Supervisor
		triggeredStop atomic.Bool
	)
	sup = NewSupervisor(SupervisorConfig{
		RuntimeDir: t.TempDir(), // missing portable node -> immediate error path
		DSHHome:    t.TempDir(),
		OnState: func(state, _ string) {
			if state == "error" && triggeredStop.CompareAndSwap(false, true) {
				_ = sup.Status(context.Background(), "")
				sup.StopProcess()
			}
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(sup.Shutdown)

	errCh := make(chan error, 1)
	go func() {
		errCh <- sup.StartAsync()
	}()

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatalf("expected StartAsync error when portable node is missing")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("deadlock detected on early-error OnState reentrant StopProcess")
	}

	if !triggeredStop.Load() {
		t.Fatalf("expected OnState(\"error\") to run and call StopProcess")
	}
	if pid, st := sup.ProcessSnapshot(); pid != 0 || st != "stopped" {
		t.Fatalf("expected final state stopped after reentrant StopProcess, got pid=%d state=%q", pid, st)
	}
}
