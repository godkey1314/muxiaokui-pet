package lifecycle

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func attach(t *testing.T, base string) (cancel context.CancelFunc, status int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+LeaseRoute, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("attach lease: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return cancel, resp.StatusCode
}

func newLeaseServer(t *testing.T, grace, firstWait time.Duration) (*httptest.Server, *LeaseTracker, *atomic.Int32) {
	t.Helper()
	var idleFired atomic.Int32
	tracker := NewLeaseTracker(grace, firstWait, func() { idleFired.Add(1) })
	mux := http.NewServeMux()
	mux.Handle("GET "+LeaseRoute, tracker)
	srv := httptest.NewServer(mux)
	t.Cleanup(func() {
		tracker.Stop()
		srv.Close()
	})
	return srv, tracker, &idleFired
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestLeaseTrackerFiresOnceAfterLastLeaseReleasedAndGrace(t *testing.T) {
	srv, _, idle := newLeaseServer(t, 80*time.Millisecond, time.Minute)
	cancelA, statusA := attach(t, srv.URL)
	cancelB, statusB := attach(t, srv.URL)
	if statusA != http.StatusOK || statusB != http.StatusOK {
		t.Fatalf("lease status = %d/%d, want 200/200", statusA, statusB)
	}

	cancelA()
	time.Sleep(250 * time.Millisecond)
	if idle.Load() != 0 {
		t.Fatal("idle fired while one lease was still held")
	}

	cancelB()
	waitFor(t, "idle after last lease released", func() bool { return idle.Load() == 1 })
	time.Sleep(200 * time.Millisecond)
	if got := idle.Load(); got != 1 {
		t.Fatalf("idle fired %d times, want exactly once", got)
	}
}

func TestLeaseTrackerReattachWithinGraceKeepsServerAlive(t *testing.T) {
	srv, _, idle := newLeaseServer(t, 300*time.Millisecond, time.Minute)
	cancel, _ := attach(t, srv.URL)
	cancel()
	time.Sleep(60 * time.Millisecond)
	cancelAgain, status := attach(t, srv.URL)
	defer cancelAgain()
	if status != http.StatusOK {
		t.Fatalf("re-attach status = %d, want 200", status)
	}
	time.Sleep(500 * time.Millisecond)
	if idle.Load() != 0 {
		t.Fatal("idle fired although a frontend re-attached within the grace window")
	}
}

func TestLeaseTrackerFiresWhenNoFrontendEverAttaches(t *testing.T) {
	_, _, idle := newLeaseServer(t, time.Minute, 80*time.Millisecond)
	waitFor(t, "idle without any lease", func() bool { return idle.Load() == 1 })
}

func TestLeaseTrackerRejectsLeaseAfterStop(t *testing.T) {
	srv, tracker, _ := newLeaseServer(t, time.Minute, time.Minute)
	tracker.Stop()
	_, status := attach(t, srv.URL)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("lease status after stop = %d, want 503", status)
	}
}

func TestLeaseTrackerStopReleasesHeldLeaseHandlers(t *testing.T) {
	srv, tracker, _ := newLeaseServer(t, time.Minute, time.Minute)
	_, status := attach(t, srv.URL)
	if status != http.StatusOK {
		t.Fatalf("lease status = %d, want 200", status)
	}
	closed := make(chan struct{})
	go func() {
		srv.Config.Shutdown(context.Background())
		close(closed)
	}()
	tracker.Stop()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("http server shutdown blocked on a held lease after tracker.Stop")
	}
}

func TestGraceFromEnvAcceptsBoundedDurationsOnly(t *testing.T) {
	const def = 8 * time.Second
	cases := map[string]time.Duration{
		"":      def,
		"300ms": 300 * time.Millisecond,
		"0s":    0,
		"1m":    time.Minute,
		"61s":   def,
		"-1s":   def,
		"soon":  def,
	}
	for raw, want := range cases {
		t.Setenv(EnvLeaseGrace, raw)
		if got := GraceFromEnv(def); got != want {
			t.Fatalf("GraceFromEnv(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestLeaseTrackerStaleIdleTimerNeverConsumesANewerGrace(t *testing.T) {
	var fired atomic.Int32
	tracker := NewLeaseTracker(time.Hour, time.Hour, func() { fired.Add(1) })
	t.Cleanup(tracker.Stop)

	if ok, _ := tracker.acquireWithHook(); !ok {
		t.Fatal("acquireWithHook must succeed on a live tracker")
	}
	tracker.release() // arms generation g1
	tracker.mu.Lock()
	staleGen := tracker.gen
	tracker.mu.Unlock()

	if ok, _ := tracker.acquireWithHook(); !ok {
		t.Fatal("re-acquire inside the grace window must succeed")
	}
	tracker.release() // arms generation g2; a g1 callback that already started must now be inert

	tracker.fireIfIdle(staleGen)
	if fired.Load() != 0 {
		t.Fatal("a stale idle timer must not fire after a newer grace window was armed")
	}
	tracker.mu.Lock()
	currentGen := tracker.gen
	tracker.mu.Unlock()
	tracker.fireIfIdle(currentGen)
	if fired.Load() != 1 {
		t.Fatalf("the current idle generation must fire exactly once, fired %d", fired.Load())
	}
}

func TestLeaseTrackerNeverGrantsALeaseThatIsAlreadyStopped(t *testing.T) {
	for i := 0; i < 300; i++ {
		tracker := NewLeaseTracker(time.Millisecond, time.Millisecond, func() {})
		var wg sync.WaitGroup
		failures := make(chan string, 8)
		for g := 0; g < 8; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for k := 0; k < 40; k++ {
					if ok, _ := tracker.acquireWithHook(); !ok {
						return
					}
					tracker.mu.Lock()
					stopped := tracker.stopped
					tracker.mu.Unlock()
					if stopped {
						failures <- "lease granted while the tracker was already stopped"
					}
					time.Sleep(time.Duration(k%3) * 400 * time.Microsecond)
					tracker.release()
				}
			}()
		}
		wg.Wait()
		tracker.Stop()
		select {
		case msg := <-failures:
			t.Fatalf("iteration %d: %s", i, msg)
		default:
		}
	}
}

func TestLeaseTrackerSetOnAttachFiresOnAcceptedLeaseAndSkipsAfterStop(t *testing.T) {
	srv, tracker, _ := newLeaseServer(t, time.Minute, time.Minute)
	var attaches atomic.Int32
	tracker.SetOnAttach(func() { attaches.Add(1) })

	cancelA, statusA := attach(t, srv.URL)
	if statusA != http.StatusOK {
		t.Fatalf("first attach status = %d, want 200", statusA)
	}
	cancelB, statusB := attach(t, srv.URL)
	if statusB != http.StatusOK {
		t.Fatalf("second attach status = %d, want 200", statusB)
	}
	if got := attaches.Load(); got != 2 {
		t.Fatalf("onAttach count = %d, want 2", got)
	}
	cancelA()
	cancelB()

	tracker.Stop()
	_, statusAfterStop := attach(t, srv.URL)
	if statusAfterStop != http.StatusServiceUnavailable {
		t.Fatalf("attach after stop status = %d, want 503", statusAfterStop)
	}
	if got := attaches.Load(); got != 2 {
		t.Fatalf("onAttach must not fire after Stop, count = %d", got)
	}
}
