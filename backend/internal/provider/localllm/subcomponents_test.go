package localllm

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muxiaokui-companion/internal/protocol"
)

func TestIdleReleaserArmFiresOutsideLockAndTracksCurrent(t *testing.T) {
	r := newIdleReleaser()
	if r.IsCurrent(0) {
		t.Fatal("IsCurrent(0) must be false")
	}

	firedCh := make(chan uint64, 1)
	var currentInCallback atomic.Bool
	seq := r.Arm(25*time.Millisecond, func(firedSeq uint64) {
		// Re-entering idleReleaser methods from onFire verifies lock-free callback invocation.
		currentInCallback.Store(r.IsCurrent(firedSeq))
		r.Cancel()
		firedCh <- firedSeq
	})
	if seq == 0 {
		t.Fatal("expected non-zero sequence from Arm")
	}
	if !r.IsCurrent(seq) {
		t.Fatalf("expected IsCurrent(%d) to be true before firing", seq)
	}
	if r.IsCurrent(seq + 1) {
		t.Fatalf("expected IsCurrent(%d) to be false", seq+1)
	}

	select {
	case got := <-firedCh:
		if got != seq {
			t.Fatalf("fired with seq=%d, want %d", got, seq)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for idleReleaser callback")
	}

	if !currentInCallback.Load() {
		t.Fatal("expected IsCurrent(firedSeq) to be true at start of onFire")
	}
	if r.IsCurrent(seq) {
		t.Fatal("expected IsCurrent(seq) to be false after Cancel inside onFire")
	}
}

func TestIdleReleaserReArmSupersedesPreviousGeneration(t *testing.T) {
	r := newIdleReleaser()
	defer r.Shutdown()

	var firstFired atomic.Bool
	secondCh := make(chan uint64, 1)

	seq1 := r.Arm(25*time.Millisecond, func(uint64) {
		firstFired.Store(true)
	})
	seq2 := r.Arm(50*time.Millisecond, func(seq uint64) {
		secondCh <- seq
	})

	if seq2 <= seq1 {
		t.Fatalf("expected strictly increasing sequence, got seq1=%d seq2=%d", seq1, seq2)
	}
	if r.IsCurrent(seq1) {
		t.Fatalf("old generation seq1=%d must no longer be current", seq1)
	}
	if !r.IsCurrent(seq2) {
		t.Fatalf("latest generation seq2=%d must be current", seq2)
	}

	select {
	case got := <-secondCh:
		if got != seq2 {
			t.Fatalf("expected second callback seq=%d, got %d", seq2, got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second generation callback")
	}

	if firstFired.Load() {
		t.Fatal("superseded first generation callback must never fire")
	}
}

func TestIdleReleaserCancelPreventsFire(t *testing.T) {
	r := newIdleReleaser()
	defer r.Shutdown()

	var fired atomic.Bool
	seq := r.Arm(30*time.Millisecond, func(uint64) {
		fired.Store(true)
	})
	r.Cancel()

	if r.IsCurrent(seq) {
		t.Fatal("canceled generation must not be current")
	}
	time.Sleep(80 * time.Millisecond)
	if fired.Load() {
		t.Fatal("canceled timer must not fire")
	}
}

func TestIdleReleaserShutdownCancelsPendingAndRejectsArm(t *testing.T) {
	r := newIdleReleaser()

	var fired atomic.Int32
	seq := r.Arm(30*time.Millisecond, func(uint64) {
		fired.Add(1)
	})
	r.Shutdown()

	if r.IsCurrent(seq) {
		t.Fatal("generation must not be current after Shutdown")
	}
	if got := r.Arm(10*time.Millisecond, func(uint64) {
		fired.Add(1)
	}); got != 0 {
		t.Fatalf("Arm after Shutdown must return 0, got %d", got)
	}
	time.Sleep(80 * time.Millisecond)
	if fired.Load() != 0 {
		t.Fatalf("expected 0 callbacks after Shutdown, got %d", fired.Load())
	}
}

func TestIdleReleaserCancelIfSeqOnlyCancelsMatchingGeneration(t *testing.T) {
	r := newIdleReleaser()
	defer r.Shutdown()

	firedCh := make(chan uint64, 1)
	seq1 := r.Arm(40*time.Millisecond, func(uint64) {})
	seq2 := r.Arm(30*time.Millisecond, func(seq uint64) {
		firedCh <- seq
	})

	// Canceling stale seq1 must not cancel newer seq2.
	r.CancelIfSeq(seq1)
	if !r.IsCurrent(seq2) {
		t.Fatalf("CancelIfSeq(stale=%d) must not cancel current seq2=%d", seq1, seq2)
	}
	select {
	case got := <-firedCh:
		if got != seq2 {
			t.Fatalf("expected seq2=%d to fire, got %d", seq2, got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for seq2 callback")
	}

	// Canceling current seq prevents firing.
	var seq3Fired atomic.Bool
	seq3 := r.Arm(30*time.Millisecond, func(uint64) {
		seq3Fired.Store(true)
	})
	r.CancelIfSeq(seq3)
	if r.IsCurrent(seq3) {
		t.Fatal("CancelIfSeq(current) must clear current generation")
	}
	time.Sleep(70 * time.Millisecond)
	if seq3Fired.Load() {
		t.Fatal("seq3 must not fire after CancelIfSeq(seq3)")
	}
}

func TestIdleReleaserConcurrentArmCancelIsCurrent(t *testing.T) {
	r := newIdleReleaser()
	var wg sync.WaitGroup
	var firedCount atomic.Int32

	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				seq := r.Arm(5*time.Millisecond, func(firedSeq uint64) {
					_ = r.IsCurrent(firedSeq)
					firedCount.Add(1)
				})
				if seq != 0 {
					_ = r.IsCurrent(seq)
				}
				if j%3 == 0 {
					r.Cancel()
				}
			}
		}()
	}
	wg.Wait()
	r.Shutdown()

	var postShutdownFires atomic.Int32
	if got := r.Arm(time.Millisecond, func(uint64) { postShutdownFires.Add(1) }); got != 0 {
		t.Fatalf("expected Arm=0 after Shutdown, got %d", got)
	}
	time.Sleep(30 * time.Millisecond)
	if postShutdownFires.Load() != 0 {
		t.Fatalf("unexpected fires from post-Shutdown Arm: %d", postShutdownFires.Load())
	}
}

func TestLifecycleStateFullTransitionsAndSnapshots(t *testing.T) {
	var events []protocol.LocalLLMStatusView
	var mu sync.Mutex
	var ls *lifecycleState
	ls = newLifecycleState("vulkan", func(st protocol.LocalLLMStatusView) {
		// Re-enter Status() and ProcessSnapshot() inside callback to verify lock-free NotifyState.
		_ = ls.Status()
		_, _ = ls.ProcessSnapshot()
		mu.Lock()
		events = append(events, st)
		mu.Unlock()
	})

	if pid, st := ls.ProcessSnapshot(); pid != 0 || st != "stopped" {
		t.Fatalf("initial ProcessSnapshot = (%d, %q), want (0, stopped)", pid, st)
	}
	if _, ok := ls.ReadyInstance(); ok {
		t.Fatal("initial ReadyInstance must be false")
	}

	inst := &ActiveInstance{
		ModelID:       "qwen-9b",
		ModelName:     "Qwen 9B",
		ModelPath:     "/models/qwen-9b.gguf",
		BaseURL:       "http://127.0.0.1:18888/v1",
		APIKey:        "local-secret-key",
		ContextWindow: 65536,
		MaxTokens:     2048,
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	killed := false
	kill := func() { killed = true }

	startGen, started := ls.BeginStart(inst, 65536, kill, done, nil, 4321, &wg)
	if !started || startGen == 0 {
		t.Fatalf("BeginStart must succeed with non-zero gen before shutdown, got gen=%d ok=%v", startGen, started)
	}
	wg.Done() // balance BeginStart's wg.Add(1)
	ls.NotifyState()

	if pid, st := ls.ProcessSnapshot(); pid != 4321 || st != "starting" {
		t.Fatalf("after BeginStart ProcessSnapshot = (%d, %q), want (4321, starting)", pid, st)
	}
	if st := ls.Status(); st.State != "starting" || st.Phase != "loading" || st.StartedAtMs <= 0 || st.RequestedContextWindow != 65536 {
		t.Fatalf("unexpected starting status: %+v", st)
	}
	if _, ready := ls.ReadyModelGen("qwen-9b"); ready {
		t.Fatal("starting instance must not report ReadyModelGen")
	}
	if ls.MatchesActiveModelGen("qwen-9b", startGen) {
		t.Fatal("starting instance must not match MatchesActiveModelGen before ready")
	}

	// EnsureCheck returns a value copy isolated from internal active state.
	stopping, snapInst, hasActive, snapState, snapReqCtx, snapGen := ls.EnsureCheck()
	if stopping || !hasActive || snapState != "starting" || snapReqCtx != 65536 || snapGen != startGen || snapInst.ModelID != "qwen-9b" {
		t.Fatalf("unexpected EnsureCheck snapshot: stopping=%v hasActive=%v state=%q reqCtx=%d gen=%d inst=%+v", stopping, hasActive, snapState, snapReqCtx, snapGen, snapInst)
	}
	snapInst.ContextWindow = 999
	if ls.Status().ContextWindow != 65536 {
		t.Fatalf("mutating EnsureCheck value copy leaked into lifecycleState: %+v", ls.Status())
	}

	ls.UpdateEffectiveCtx(startGen+1, 8192)
	if ls.Status().ContextWindow != 65536 {
		t.Fatalf("stale-gen UpdateEffectiveCtx must be ignored: %+v", ls.Status())
	}
	ls.UpdateEffectiveCtx(startGen, 32768)
	if st := ls.Status(); st.ContextWindow != 32768 || st.RequestedContextWindow != 65536 {
		t.Fatalf("UpdateEffectiveCtx did not align ContextWindow: %+v", st)
	}

	if ok, errMsg := ls.MarkWarming(done); !ok || errMsg != "" {
		t.Fatalf("MarkWarming failed: ok=%v err=%q", ok, errMsg)
	}
	ls.NotifyState()
	if st := ls.Status(); st.State != "starting" || st.Phase != "warming" {
		t.Fatalf("unexpected warming status: %+v", st)
	}

	readyInst, ok, errMsg := ls.MarkReady(done)
	if !ok || errMsg != "" || readyInst.ContextWindow != 32768 || readyInst.ModelID != "qwen-9b" {
		t.Fatalf("MarkReady unexpected result: inst=%+v ok=%v err=%q", readyInst, ok, errMsg)
	}
	ls.NotifyState()

	ls.UpdateRequestedCtx(startGen+1, 4096)
	if ls.Status().RequestedContextWindow != 65536 {
		t.Fatalf("stale-gen UpdateRequestedCtx must be ignored: %+v", ls.Status())
	}
	ls.UpdateRequestedCtx(startGen, 32768)
	if st := ls.Status(); st.State != "ready" || st.Phase != "ready" || st.StartedAtMs != 0 || st.RequestedContextWindow != 32768 {
		t.Fatalf("unexpected ready status: %+v", st)
	}

	// ReadyInstance returns a defensive copy so mutating caller copy cannot mutate internal state.
	gotReady, ok := ls.ReadyInstance()
	if !ok || gotReady.ModelID != "qwen-9b" || gotReady.APIKey != "local-secret-key" {
		t.Fatalf("unexpected ReadyInstance: inst=%+v ok=%v", gotReady, ok)
	}
	gotReady.ContextWindow = 1024
	if ls.Status().ContextWindow != 32768 {
		t.Fatalf("mutating ReadyInstance copy leaked into lifecycleState: %+v", ls.Status())
	}

	gen, ok := ls.ReadyModelGen("qwen-9b")
	if !ok || gen != startGen || !ls.MatchesModel("qwen-9b") || !ls.MatchesActiveModelGen("qwen-9b", gen) {
		t.Fatalf("unexpected ready model checks for qwen-9b (gen=%d want=%d)", gen, startGen)
	}
	if _, otherOK := ls.ReadyModelGen("other"); otherOK || ls.MatchesModel("other") || ls.MatchesActiveModelGen("qwen-9b", gen+1) {
		t.Fatal("mismatched model or generation must return false")
	}

	tr := ls.BeginStop()
	if !tr.hasProc || tr.prevState != "ready" || tr.stoppingPID != 4321 || tr.done != done || tr.kill == nil {
		t.Fatalf("unexpected stopTransition: %+v", tr)
	}
	if pid, st := ls.ProcessSnapshot(); pid != 4321 || st != "stopping" {
		t.Fatalf("stopping phase must retain stoppingPID=4321, got (%d, %q)", pid, st)
	}
	tr.kill()
	if !killed {
		t.Fatal("expected returned kill func to be invoked")
	}
	ls.NotifyState()

	ls.FinishStop(tr.stoppingPID)
	ls.NotifyState()
	if pid, st := ls.ProcessSnapshot(); pid != 0 || st != "stopped" {
		t.Fatalf("after FinishStop ProcessSnapshot = (%d, %q), want (0, stopped)", pid, st)
	}

	// BeginStop when already stopped transitions cleanly with hasProc=false.
	trIdle := ls.BeginStop()
	if trIdle.hasProc || trIdle.prevState != "stopped" {
		t.Fatalf("expected idle BeginStop hasProc=false prevState=stopped, got %+v", trIdle)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 5 {
		t.Fatalf("expected 5 observed state notifications, got %d: %+v", len(events), events)
	}
}

func TestLifecycleStateHandleProcessExitCrashAndStaleIgnored(t *testing.T) {
	ls := newLifecycleState("vulkan", nil)
	done1 := make(chan struct{})
	var wg sync.WaitGroup
	inst1 := &ActiveInstance{ModelID: "m1", BaseURL: "http://127.0.0.1:19001/v1", ContextWindow: 16384}

	gen1, ok := ls.BeginStart(inst1, 16384, func() {}, done1, nil, 7001, &wg)
	if !ok {
		t.Fatal("BeginStart failed")
	}
	wg.Done()
	if _, readyOK, _ := ls.MarkReady(done1); !readyOK {
		t.Fatal("MarkReady failed")
	}

	// Unexpected crash transitions state to error while preserving active metadata,
	// and must immediately disqualify idle-stop guards (MatchesActiveModelGen / TryAddWGForActiveModel).
	crashed, orphan, exitPID, errMsg := ls.HandleProcessExit(done1, func() string {
		return "本地模型进程已退出：Vulkan OOM"
	})
	if !crashed || orphan != nil || exitPID != 7001 || errMsg != "本地模型进程已退出：Vulkan OOM" {
		t.Fatalf("unexpected crash result: crashed=%v orphan=%v pid=%d err=%q", crashed, orphan, exitPID, errMsg)
	}
	if st := ls.Status(); st.State != "error" || st.Phase != "error" || st.Error != "本地模型进程已退出：Vulkan OOM" || st.StartedAtMs != 0 {
		t.Fatalf("unexpected status after crash: %+v", st)
	}
	if ls.MatchesActiveModelGen("m1", gen1) {
		t.Fatal("MatchesActiveModelGen must return false after crash flips state to error")
	}
	if ls.TryAddWGForActiveModel(&wg, "m1", gen1) {
		t.Fatal("TryAddWGForActiveModel must return false after crash flips state to error")
	}
	if pid, _ := ls.ProcessSnapshot(); pid != 0 {
		t.Fatalf("expected osPID=0 after crash, got %d", pid)
	}

	// MarkWarming / MarkReady on crashed process must reject and surface lastErr.
	if ok, msg := ls.MarkWarming(done1); ok || msg != "本地模型进程已退出：Vulkan OOM" {
		t.Fatalf("MarkWarming on crashed done must fail with lastErr, got ok=%v msg=%q", ok, msg)
	}
	if _, ok, msg := ls.MarkReady(done1); ok || msg != "本地模型进程已退出：Vulkan OOM" {
		t.Fatalf("MarkReady on crashed done must fail with lastErr, got ok=%v msg=%q", ok, msg)
	}

	// Stale exit after BeginStop must be ignored without invoking crashErrMsg or mutating stopped state.
	done2 := make(chan struct{})
	if _, started2 := ls.BeginStart(inst1, 16384, func() {}, done2, nil, 7002, &wg); !started2 {
		t.Fatal("second BeginStart failed")
	}
	wg.Done()
	tr := ls.BeginStop()
	callbackCalled := false
	crashed2, _, _, _ := ls.HandleProcessExit(done2, func() string {
		callbackCalled = true
		return "should not run"
	})
	if crashed2 || callbackCalled {
		t.Fatalf("stale exit after BeginStop must be ignored: crashed=%v callbackCalled=%v", crashed2, callbackCalled)
	}
	ls.FinishStop(tr.stoppingPID)
	if st := ls.Status(); st.State != "stopped" || st.Error != "" {
		t.Fatalf("expected clean stopped status after stale exit, got %+v", st)
	}
}

func TestLifecycleStateSetErrorShutdownAndGenerationIsolation(t *testing.T) {
	var notified atomic.Int32
	ls := newLifecycleState("vulkan", nil)
	ls.SetOnState(func(protocol.LocalLLMStatusView) {
		notified.Add(1)
	})

	ls.SetError("启动失败")
	ls.NotifyState()
	if st := ls.Status(); st.State != "error" || st.Phase != "error" || st.Error != "启动失败" {
		t.Fatalf("unexpected status after SetError: %+v", st)
	}
	if notified.Load() != 1 {
		t.Fatalf("expected 1 notification before shutdown, got %d", notified.Load())
	}

	// Launch gen 1 and then gen 2 for the same modelID; gen 1 must not match TryAddWGForActiveModel.
	var wg sync.WaitGroup
	done1 := make(chan struct{})
	inst1 := &ActiveInstance{ModelID: "qwen-same", BaseURL: "http://127.0.0.1:19101/v1", ContextWindow: 16384}
	if _, ok := ls.BeginStart(inst1, 16384, func() {}, done1, nil, 8001, &wg); !ok {
		t.Fatal("gen1 BeginStart failed")
	}
	wg.Done()
	if _, ok, _ := ls.MarkReady(done1); !ok {
		t.Fatal("gen1 MarkReady failed")
	}
	gen1, ok := ls.ReadyModelGen("qwen-same")
	if !ok {
		t.Fatal("expected gen1 ready")
	}

	tr := ls.BeginStop()
	ls.FinishStop(tr.stoppingPID)

	done2 := make(chan struct{})
	inst2 := &ActiveInstance{ModelID: "qwen-same", BaseURL: "http://127.0.0.1:19102/v1", ContextWindow: 16384}
	if _, ok := ls.BeginStart(inst2, 16384, func() {}, done2, nil, 8002, &wg); !ok {
		t.Fatal("gen2 BeginStart failed")
	}
	wg.Done()
	if _, ok, _ := ls.MarkReady(done2); !ok {
		t.Fatal("gen2 MarkReady failed")
	}
	gen2, ok := ls.ReadyModelGen("qwen-same")
	if !ok || gen2 <= gen1 {
		t.Fatalf("expected gen2 > gen1, got gen1=%d gen2=%d ok=%v", gen1, gen2, ok)
	}

	if ls.TryAddWGForActiveModel(&wg, "qwen-same", gen1) {
		t.Fatal("stale generation must not be allowed to add to WaitGroup")
	}
	if !ls.TryAddWGForActiveModel(&wg, "qwen-same", gen2) {
		t.Fatal("current generation must succeed TryAddWGForActiveModel")
	}
	wg.Done()

	// MarkShuttingDown silences NotifyState and rejects BeginStart, MarkWarming, MarkReady, and TryAddWG.
	ls.MarkShuttingDown()
	if !ls.IsStopping() {
		t.Fatal("expected IsStopping=true after MarkShuttingDown")
	}
	ls.NotifyState()
	if notified.Load() != 1 {
		t.Fatalf("NotifyState must be silent after MarkShuttingDown, got count=%d", notified.Load())
	}
	if ls.TryAddWGForActiveModel(&wg, "qwen-same", gen2) {
		t.Fatal("TryAddWGForActiveModel must return false after MarkShuttingDown")
	}
	if _, ok := ls.BeginStart(inst2, 16384, func() {}, make(chan struct{}), nil, 8003, &wg); ok {
		t.Fatal("BeginStart must return false after MarkShuttingDown")
	}

	// Process exit during shutdown must not flip state to error.
	crashed, _, _, _ := ls.HandleProcessExit(done2, func() string { return "should not crash" })
	if crashed {
		t.Fatal("HandleProcessExit during shutdown must not mark crashed")
	}
	if st := ls.Status(); st.State == "error" {
		t.Fatalf("status must not become error during shutdown: %+v", st)
	}
}

func TestSupervisorConcurrentShutdownDuringBeginStartTerminatesChild(t *testing.T) {
	root := t.TempDir()
	modelPath := filepath.Join(root, "model.gguf")
	if err := os.WriteFile(modelPath, []byte("gguf"), 0o644); err != nil {
		t.Fatal(err)
	}

	var sup *Supervisor
	shutdownDone := make(chan struct{})
	sup = NewSupervisor(SupervisorConfig{
		RuntimeDir: root,
		CommandFactory: func(_ context.Context, _ StartSpec, _ string, port int, apiKey string) (*exec.Cmd, error) {
			// Trigger Shutdown concurrently before cmd.Start() returns so BeginStart observes stopping==true
			// while cmd itself is not bound to baseCtx (simulating Shutdown arriving right after cmd.Start).
			go func() {
				sup.Shutdown()
				close(shutdownDone)
			}()
			deadline := time.Now().Add(2 * time.Second)
			for !sup.lifecycle.IsStopping() && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_LLAMA_HELPER=1",
				"LLAMA_HELPER_MODE=serve",
				"LLAMA_HELPER_PORT="+strconv.Itoa(port),
				"LLAMA_HELPER_KEY="+apiKey,
			)
			return cmd, nil
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	_, err := sup.EnsureModel(context.Background(), StartSpec{
		ModelID:   "qwen-shutdown-race",
		ModelPath: modelPath,
	})
	if !errors.Is(err, ErrServerStopped) {
		t.Fatalf("expected ErrServerStopped when Shutdown arrives before BeginStart, got %v", err)
	}
	select {
	case <-shutdownDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for concurrent Shutdown to complete")
	}
	if pid, st := sup.ProcessSnapshot(); pid != 0 || st != "stopped" {
		t.Fatalf("expected clean stopped snapshot after concurrent shutdown, got pid=%d state=%q", pid, st)
	}
}

func TestSupervisorCrashWithConcurrentArmIdleStopPreservesErrorState(t *testing.T) {
	root := t.TempDir()
	modelPath := filepath.Join(root, "model.gguf")
	if err := os.WriteFile(modelPath, []byte("gguf"), 0o644); err != nil {
		t.Fatal(err)
	}

	sup := NewSupervisor(SupervisorConfig{
		RuntimeDir: root,
		CommandFactory: func(ctx context.Context, _ StartSpec, _ string, port int, apiKey string) (*exec.Cmd, error) {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_LLAMA_HELPER=1",
				"LLAMA_HELPER_MODE=serve",
				"LLAMA_HELPER_PORT="+strconv.Itoa(port),
				"LLAMA_HELPER_KEY="+apiKey,
			)
			return cmd, nil
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(sup.Shutdown)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	const modelID = "qwen-crash-idle"
	if _, err := sup.EnsureModel(ctx, StartSpec{ModelID: modelID, ModelPath: modelPath}); err != nil {
		t.Fatalf("EnsureModel failed: %v", err)
	}

	pid, st := sup.ProcessSnapshot()
	if pid <= 0 || st != "ready" {
		t.Fatalf("expected live ready process, got pid=%d state=%q", pid, st)
	}
	gen, ok := sup.lifecycle.ReadyModelGen(modelID)
	if !ok {
		t.Fatal("expected ReadyModelGen to succeed while ready")
	}

	// Arm a short idle stop and race concurrent ArmIdleStop calls against an abrupt subprocess kill.
	sup.ArmIdleStop(modelID, 25*time.Millisecond)
	var armWG sync.WaitGroup
	stopArm := make(chan struct{})
	armWG.Add(1)
	go func() {
		defer armWG.Done()
		for {
			select {
			case <-stopArm:
				return
			default:
				sup.ArmIdleStop(modelID, 15*time.Millisecond)
				time.Sleep(2 * time.Millisecond)
			}
		}
	}()

	proc, err := os.FindProcess(pid)
	if err != nil {
		close(stopArm)
		armWG.Wait()
		t.Fatalf("FindProcess(%d) failed: %v", pid, err)
	}
	if err := proc.Kill(); err != nil {
		close(stopArm)
		armWG.Wait()
		t.Fatalf("Kill(%d) failed: %v", pid, err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sup.Status().State == "error" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(stopArm)
	armWG.Wait()

	// Even if a pre-crash idle callback was already queued on opMu with a matching seq & gen,
	// stopIfIdleSeq must refuse to clear error state because state != "ready".
	armedSeq := sup.idle.Arm(time.Hour, func(uint64) {})
	sup.stopIfIdleSeq(armedSeq, modelID, gen)
	sup.idle.Cancel()

	// Wait beyond all short idle TTLs and verify error state & message remain intact.
	time.Sleep(80 * time.Millisecond)
	got := sup.Status()
	if got.State != "error" || got.Phase != "error" || got.Error == "" {
		t.Fatalf("expected error state and diagnostic to be preserved after crash+ArmIdleStop race, got %+v", got)
	}
}

func TestSupervisorStopConcurrentWithArmIdleStopLeavesNoResidualTimer(t *testing.T) {
	root := t.TempDir()
	modelPath := filepath.Join(root, "model.gguf")
	if err := os.WriteFile(modelPath, []byte("gguf"), 0o644); err != nil {
		t.Fatal(err)
	}

	sup := NewSupervisor(SupervisorConfig{
		RuntimeDir: root,
		CommandFactory: func(ctx context.Context, _ StartSpec, _ string, port int, apiKey string) (*exec.Cmd, error) {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_LLAMA_HELPER=1",
				"LLAMA_HELPER_MODE=serve",
				"LLAMA_HELPER_PORT="+strconv.Itoa(port),
				"LLAMA_HELPER_KEY="+apiKey,
			)
			return cmd, nil
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(sup.Shutdown)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const modelID = "qwen-stop-race"

	for round := 0; round < 3; round++ {
		if _, err := sup.EnsureModel(ctx, StartSpec{ModelID: modelID, ModelPath: modelPath}); err != nil {
			t.Fatalf("round %d EnsureModel failed: %v", round, err)
		}

		var armWG sync.WaitGroup
		stopArm := make(chan struct{})
		for i := 0; i < 4; i++ {
			armWG.Add(1)
			go func() {
				defer armWG.Done()
				for {
					select {
					case <-stopArm:
						return
					default:
						sup.ArmIdleStop(modelID, 25*time.Millisecond)
					}
				}
			}()
		}

		time.Sleep(5 * time.Millisecond)
		sup.Stop()
		close(stopArm)
		armWG.Wait()

		// Double-check protocol (BeginStop before idle.Cancel + MatchesActiveModelGen after idle.Arm)
		// guarantees no dangling timer remains once concurrent ArmIdleStop callers return.
		sup.idle.mu.Lock()
		hasResidualTimer := sup.idle.timer != nil
		sup.idle.mu.Unlock()
		if hasResidualTimer {
			t.Fatalf("round %d left a residual idle timer after Stop()", round)
		}
		if st := sup.Status(); st.State != "stopped" {
			t.Fatalf("round %d expected stopped state after Stop(), got %+v", round, st)
		}
	}

	// Re-start the same model and wait past the prior 25ms TTL: no residual timer may stop it.
	if _, err := sup.EnsureModel(ctx, StartSpec{ModelID: modelID, ModelPath: modelPath}); err != nil {
		t.Fatalf("final EnsureModel failed: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	if st := sup.Status(); st.State != "ready" {
		t.Fatalf("expected restarted model to stay ready with no residual idle stop, got %+v", st)
	}
}
