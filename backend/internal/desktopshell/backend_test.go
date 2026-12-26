//go:build windows

package desktopshell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"muxiaokui-companion/internal/lifecycle"
)

// sharedHelperBin is the test double of muxiaokui-server, compiled once for the whole package.
var sharedHelperBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "helperserver-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "create helper dir:", err)
		os.Exit(1)
	}
	sharedHelperBin = filepath.Join(dir, "helper-server.exe")
	if out, buildErr := exec.Command("go", "build", "-o", sharedHelperBin, "./testdata/helperserver").CombinedOutput(); buildErr != nil {
		fmt.Fprintf(os.Stderr, "build helper server failed: %v\n%s\n", buildErr, out)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func writeIndex(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html>"), 0o644); err != nil {
		t.Fatal(err)
	}
}

type backendFixture struct {
	baseDir   string
	helperBin string
	logger    *slog.Logger

	mu      sync.Mutex
	spawned []int
}

// track remembers a backend this test spawned so cleanup only ever kills processes it started itself.
func (fx *backendFixture) track(h *backendHandle) {
	if h == nil || h.startedPID == 0 {
		return
	}
	fx.mu.Lock()
	fx.spawned = append(fx.spawned, h.startedPID)
	fx.mu.Unlock()
}

func newBackendFixture(t *testing.T) *backendFixture {
	t.Helper()
	fx := &backendFixture{
		baseDir:   t.TempDir(),
		helperBin: sharedHelperBin,
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	writeIndex(t, filepath.Join(fx.baseDir, "player-dist"))
	writeIndex(t, filepath.Join(fx.baseDir, "studio-dist"))
	t.Cleanup(func() {
		fx.mu.Lock()
		defer fx.mu.Unlock()
		for _, pid := range fx.spawned {
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
			}
		}
	})
	return fx
}

func (fx *backendFixture) cfg(mode LaunchMode, enableStudio bool) desktopConfig {
	return desktopConfig{
		Spec:          specForMode(mode),
		BaseDir:       fx.baseDir,
		ServerBinary:  fx.helperBin,
		PlayerDistDir: filepath.Join(fx.baseDir, "player-dist"),
		StudioDistDir: filepath.Join(fx.baseDir, "studio-dist"),
		EnableStudio:  enableStudio,
		LeaseGrace:    300 * time.Millisecond,
	}
}

func waitUntil(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestEnsureBackendEarlyExitSurfacesServerLogTailPromptly(t *testing.T) {
	fx := newBackendFixture(t)
	t.Setenv("TEST_HELPER_MODE", "early-exit")

	start := time.Now()
	_, err := ensureBackend(context.Background(), fx.cfg(ModePlayer, false), fx.logger)
	if err == nil || !strings.Contains(err.Error(), "FATAL_BOOT_DIAGNOSTIC") {
		t.Fatalf("expected server log tail in early-exit error, got: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("early exit must be reported promptly, took %v", elapsed)
	}
}

func TestEnsureBackendHonoursContextWhenServerNeverRegisters(t *testing.T) {
	fx := newBackendFixture(t)
	t.Setenv("TEST_HELPER_MODE", "never-ready")

	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := ensureBackend(ctx, fx.cfg(ModePlayer, false), fx.logger)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context deadline error, got: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("ctx cancellation took too long: %v", elapsed)
	}
}

func TestEnsureBackendSharesOneServerAndOutlivesTheFrontendThatStartedIt(t *testing.T) {
	fx := newBackendFixture(t)

	var wg sync.WaitGroup
	handles := make([]*backendHandle, 2)
	errs := make([]error, 2)
	for i, mode := range []LaunchMode{ModePlayer, ModeStudio} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			handles[i], errs[i] = ensureBackend(context.Background(), fx.cfg(mode, true), fx.logger)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("frontend %d failed to attach: %v", i, err)
		}
	}
	if handles[0].baseURL != handles[1].baseURL {
		t.Fatalf("frontends must share one backend, got %q and %q", handles[0].baseURL, handles[1].baseURL)
	}
	spawned := 0
	var starter, other *backendHandle
	for _, h := range handles {
		fx.track(h)
		if h.startedPID != 0 {
			spawned++
			starter = h
		} else {
			other = h
		}
	}
	if spawned != 1 {
		t.Fatalf("exactly one frontend must spawn the backend, %d did", spawned)
	}
	reg, err := lifecycle.ReadRegistration(registrationPath(fx.baseDir))
	if err != nil || reg.PID != starter.startedPID || !reg.EnableStudio {
		t.Fatalf("registration = %+v (err %v), want pid %d with studio enabled", reg, err, starter.startedPID)
	}

	// The frontend that started the backend leaves first: the backend must keep serving the other one.
	starter.Close()
	time.Sleep(900 * time.Millisecond) // 3x the 300ms grace
	if err := probeHealthOnce(context.Background(), other.baseURL); err != nil {
		t.Fatalf("backend died when the starting frontend left: %v", err)
	}

	// Last frontend leaves: backend retires on its own and withdraws its registration.
	other.Close()
	waitUntil(t, "backend exit after last lease", 5*time.Second, func() bool { return !processAlive(reg.PID) })
	if _, err := os.Stat(registrationPath(fx.baseDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("registration must be withdrawn on exit, stat err = %v", err)
	}
}

func TestEnsureBackendStudioFrontendRejectsBackendStartedWithoutStudio(t *testing.T) {
	fx := newBackendFixture(t)
	player, err := ensureBackend(context.Background(), fx.cfg(ModePlayer, false), fx.logger)
	if err != nil {
		t.Fatalf("player attach: %v", err)
	}
	fx.track(player)
	defer player.Close()

	_, err = ensureBackend(context.Background(), fx.cfg(ModeStudio, true), fx.logger)
	if err == nil || !strings.Contains(err.Error(), "未开启 Studio") {
		t.Fatalf("studio frontend must refuse a studio-less backend, got: %v", err)
	}
}

func TestEnsureBackendReplacesStaleRegistration(t *testing.T) {
	fx := newBackendFixture(t)
	stale := lifecycle.Registration{URL: "http://127.0.0.1:1", PID: 999999, EnableStudio: true}
	if err := lifecycle.WriteRegistration(registrationPath(fx.baseDir), stale); err != nil {
		t.Fatal(err)
	}

	h, err := ensureBackend(context.Background(), fx.cfg(ModePlayer, true), fx.logger)
	if err != nil {
		t.Fatalf("ensureBackend with stale registration: %v", err)
	}
	fx.track(h)
	defer h.Close()
	if h.startedPID == 0 || h.startedPID == stale.PID || h.baseURL == stale.URL {
		t.Fatalf("stale registration must be replaced by a freshly spawned backend, got %+v", h)
	}
}

func TestAttachLeaseMapsRetiringBackendTo503Sentinel(t *testing.T) {
	retiring := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "server is shutting down", http.StatusServiceUnavailable)
	}))
	defer retiring.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	_, err := attachLease(lifecycle.Registration{URL: retiring.URL, PID: 1}, 0, logger)
	if !errors.Is(err, errBackendRetiring) {
		t.Fatalf("503 lease must map to errBackendRetiring, got: %v", err)
	}
}

func TestLockBackendStartSerialisesFrontendsOfSameBaseDir(t *testing.T) {
	baseDir := t.TempDir()
	unlock, err := lockBackendStart(context.Background(), baseDir)
	if err != nil {
		t.Fatalf("first lock: %v", err)
	}

	result := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
		defer cancel()
		release, lockErr := lockBackendStart(ctx, baseDir)
		if lockErr == nil {
			release()
		}
		result <- lockErr
	}()
	if lockErr := <-result; !errors.Is(lockErr, context.DeadlineExceeded) {
		t.Fatalf("second frontend must wait while the start lock is held, got: %v", lockErr)
	}
	unlock()

	go func() {
		release, lockErr := lockBackendStart(context.Background(), baseDir)
		if lockErr == nil {
			release()
		}
		result <- lockErr
	}()
	select {
	case lockErr := <-result:
		if lockErr != nil {
			t.Fatalf("lock must be acquirable after release: %v", lockErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("lock was not released")
	}
}

func TestNormalizeBackendURLAcceptsOnlyPlainHTTPLoopbackOrigins(t *testing.T) {
	if got, ok := normalizeBackendURL("http://127.0.0.1:5123/studio/?x=1#f"); !ok || got != "http://127.0.0.1:5123" {
		t.Fatalf("loopback http URL must reduce to its origin, got %q ok=%v", got, ok)
	}
	for _, bad := range []string{"", "https://127.0.0.1:5123", "http://evil.example:5123", "file:///C:/x", "http://user:pw@127.0.0.1:1", "not a url"} {
		if got, ok := normalizeBackendURL(bad); ok {
			t.Fatalf("normalizeBackendURL(%q) must be rejected, got %q", bad, got)
		}
	}
}

func closedLoopbackURL(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + ln.Addr().String()
	_ = ln.Close()
	return url
}

func TestInspectRegistrationClassifiesAbsentHealthyAndUnresponsive(t *testing.T) {
	ctx := context.Background()
	regPath := filepath.Join(t.TempDir(), lifecycle.RegistrationFileName)
	self := os.Getpid()

	if _, state := inspectRegistration(ctx, regPath); state != registrationAbsent {
		t.Fatalf("missing registration state = %v, want absent", state)
	}
	for name, reg := range map[string]lifecycle.Registration{
		"tampered non-loopback URL": {URL: "http://evil.example:80", PID: self},
		"https URL":                 {URL: "https://127.0.0.1:9", PID: self},
		"dead process":              {URL: closedLoopbackURL(t), PID: 999999},
	} {
		if err := lifecycle.WriteRegistration(regPath, reg); err != nil {
			t.Fatal(err)
		}
		if _, state := inspectRegistration(ctx, regPath); state != registrationAbsent {
			t.Fatalf("%s: state = %v, want absent", name, state)
		}
	}

	if err := lifecycle.WriteRegistration(regPath, lifecycle.Registration{URL: closedLoopbackURL(t), PID: self}); err != nil {
		t.Fatal(err)
	}
	if _, state := inspectRegistration(ctx, regPath); state != registrationUnresponsive {
		t.Fatalf("live pid with silent address state = %v, want unresponsive", state)
	}

	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer healthy.Close()
	if err := lifecycle.WriteRegistration(regPath, lifecycle.Registration{URL: healthy.URL + "/studio/?x=1", PID: self}); err != nil {
		t.Fatal(err)
	}
	reg, state := inspectRegistration(ctx, regPath)
	if state != registrationHealthy || reg.URL != healthy.URL {
		t.Fatalf("healthy registration = %+v state %v, want url %q healthy", reg, state, healthy.URL)
	}
}

func TestEnsureBackendNeverStartsSecondBackendWhileRegisteredProcessIsAliveButSilent(t *testing.T) {
	fx := newBackendFixture(t)
	silent := lifecycle.Registration{URL: closedLoopbackURL(t), PID: os.Getpid(), EnableStudio: true}
	if err := lifecycle.WriteRegistration(registrationPath(fx.baseDir), silent); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	_, err := ensureBackend(ctx, fx.cfg(ModePlayer, true), fx.logger)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a live-but-silent backend must be waited on, not replaced; got: %v", err)
	}
	reg, readErr := lifecycle.ReadRegistration(registrationPath(fx.baseDir))
	if readErr != nil || reg != silent {
		t.Fatalf("registration of the live backend must be left untouched, got %+v (err %v)", reg, readErr)
	}
	if _, statErr := os.Stat(serverLogPath(fx.baseDir)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("no second server may be spawned (server.log must not exist), stat err = %v", statErr)
	}
}

func TestWithServerLogTailReportsOnlyOutputOfThisSpawn(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "server.log")
	if err := os.WriteFile(logPath, []byte("OLD_RUN_CRASH\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	start := fileSize(logPath)
	base := errors.New("boot failed")

	if got := withServerLogTail(base, logPath, start); got.Error() != base.Error() {
		t.Fatalf("a spawn that wrote nothing must not be blamed for the old run, got: %v", got)
	}
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("NEW_RUN_DIAGNOSTIC\n")
	_ = f.Close()
	got := withServerLogTail(base, logPath, start).Error()
	if !strings.Contains(got, "NEW_RUN_DIAGNOSTIC") || strings.Contains(got, "OLD_RUN_CRASH") {
		t.Fatalf("tail must contain only this spawn's output, got: %s", got)
	}
}

func TestRotateServerLogMovesOversizedFileAside(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "server.log")
	if err := os.WriteFile(logPath, make([]byte, serverLogMaxBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	rotateServerLog(logPath)
	if _, err := os.Stat(logPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("oversized log must be moved away, stat err = %v", err)
	}
	if fileSize(logPath+".old") != serverLogMaxBytes+1 {
		t.Fatal("oversized log must be kept as server.log.old")
	}

	small := filepath.Join(t.TempDir(), "server.log")
	if err := os.WriteFile(small, []byte("tiny"), 0o644); err != nil {
		t.Fatal(err)
	}
	rotateServerLog(small)
	if fileSize(small) != 4 {
		t.Fatal("a small log must stay in place")
	}
}

func TestProbeBackendRoutesEnforcesStudioPresenceMatchesLayout(t *testing.T) {
	newBackendDouble := func(studio bool) *httptest.Server {
		mux := http.NewServeMux()
		page := func(ct string) http.HandlerFunc {
			return func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", ct)
				w.WriteHeader(http.StatusOK)
			}
		}
		mux.HandleFunc("/", page("text/html"))
		mux.HandleFunc("/vendor/live2dcubismcore.min.js", page("application/javascript"))
		mux.HandleFunc("/api/app/version", page("application/json"))
		mux.HandleFunc("/api/live2d/active", page("application/json"))
		if studio {
			mux.HandleFunc("/studio", func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/studio/", http.StatusFound)
			})
			mux.HandleFunc("/studio/", page("text/html"))
			mux.HandleFunc("/studio/vendor/live2dcubismcore.min.js", page("application/javascript"))
			mux.HandleFunc("/api/studio/live2d", page("application/json"))
			mux.HandleFunc("/api/studio/metrics", page("application/json"))
			mux.HandleFunc("/api/studio/logs", page("application/json"))
		} else {
			for _, p := range []string{"/api/studio/packs", "/api/studio/live2d", "/api/studio/metrics", "/api/studio/logs", "/studio", "/studio/"} {
				mux.HandleFunc(p, http.NotFound)
			}
		}
		return httptest.NewServer(mux)
	}
	playerDist := t.TempDir()
	writeIndex(t, playerDist)

	withStudio := newBackendDouble(true)
	defer withStudio.Close()
	without := newBackendDouble(false)
	defer without.Close()

	cfgStudio := desktopConfig{PlayerDistDir: playerDist, EnableStudio: true}
	cfgPlain := desktopConfig{PlayerDistDir: playerDist, EnableStudio: false}
	ctx := context.Background()

	if err := probeBackendRoutes(ctx, withStudio.URL, cfgStudio); err != nil {
		t.Fatalf("studio layout against studio backend: %v", err)
	}
	if err := probeBackendRoutes(ctx, without.URL, cfgPlain); err != nil {
		t.Fatalf("release layout against studio-less backend: %v", err)
	}
	if err := probeBackendRoutes(ctx, withStudio.URL, cfgPlain); err == nil || !strings.Contains(err.Error(), "release studio isolation failed") {
		t.Fatalf("a release layout must fail when the backend leaks Studio routes, got: %v", err)
	}
	if err := probeBackendRoutes(ctx, without.URL, cfgStudio); err == nil {
		t.Fatal("a studio layout must fail when the backend lacks Studio routes")
	}
}

func TestProbeBackendRoutesAllowsEmptyLive2DLibraryAndRejectsUnexpected404(t *testing.T) {
	newServerWithActiveHandler := func(activeHandler http.HandlerFunc) *httptest.Server {
		mux := http.NewServeMux()
		page := func(ct string) http.HandlerFunc {
			return func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", ct)
				w.WriteHeader(http.StatusOK)
			}
		}
		mux.HandleFunc("/", page("text/html"))
		mux.HandleFunc("/vendor/live2dcubismcore.min.js", page("application/javascript"))
		mux.HandleFunc("/api/app/version", page("application/json"))
		mux.HandleFunc("/api/live2d/active", activeHandler)
		mux.HandleFunc("/studio", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/studio/", http.StatusFound)
		})
		mux.HandleFunc("/studio/", page("text/html"))
		mux.HandleFunc("/studio/vendor/live2dcubismcore.min.js", page("application/javascript"))
		mux.HandleFunc("/api/studio/live2d", page("application/json"))
		mux.HandleFunc("/api/studio/metrics", page("application/json"))
		mux.HandleFunc("/api/studio/logs", page("application/json"))
		return httptest.NewServer(mux)
	}

	playerDist := t.TempDir()
	writeIndex(t, playerDist)
	cfg := desktopConfig{PlayerDistDir: playerDist, EnableStudio: true}
	ctx := context.Background()

	emptyLibSrv := newServerWithActiveHandler(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"LIVE2D_NOT_FOUND","message":"Live2D 模型不存在"}}`))
	})
	defer emptyLibSrv.Close()
	if err := probeBackendRoutes(ctx, emptyLibSrv.URL, cfg); err != nil {
		t.Fatalf("expected empty live2d library (404 LIVE2D_NOT_FOUND) to pass runtime check, got: %v", err)
	}

	plain404Srv := newServerWithActiveHandler(http.NotFound)
	defer plain404Srv.Close()
	if err := probeBackendRoutes(ctx, plain404Srv.URL, cfg); err == nil {
		t.Fatal("expected plain text 404 on /api/live2d/active to fail runtime check")
	}

	wrongCode404Srv := newServerWithActiveHandler(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"ROUTE_NOT_FOUND","message":"not found"}}`))
	})
	defer wrongCode404Srv.Close()
	if err := probeBackendRoutes(ctx, wrongCode404Srv.URL, cfg); err == nil {
		t.Fatal("expected 404 with non-LIVE2D_NOT_FOUND error code to fail runtime check")
	}

	err500Srv := newServerWithActiveHandler(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"code":"INTERNAL_ERROR"}}`))
	})
	defer err500Srv.Close()
	if err := probeBackendRoutes(ctx, err500Srv.URL, cfg); err == nil {
		t.Fatal("expected 500 on /api/live2d/active to fail runtime check")
	}
}
