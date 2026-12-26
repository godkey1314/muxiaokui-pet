package dsh

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"muxiaokui-companion/internal/protocol"
)

func TestDSHSupervisorHelperProcess(t *testing.T) {
	mode := os.Getenv("GO_WANT_DSH_HELPER_MODE")
	if mode == "" {
		return
	}
	switch mode {
	case "hang_with_stderr":
		fmt.Fprintln(os.Stderr, "booting companion plugins without web launch url")
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "emit_url_then_sleep":
		if u := os.Getenv("GO_WANT_DSH_LAUNCH_URL"); u != "" {
			fmt.Fprintln(os.Stdout, "DSH ready at "+u)
		}
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "exit_with_grandchild_pipe":
		// Spawn a sleeping grandchild that inherits stdout/stderr, then exit immediately with code 1.
		// Without WaitDelay-aware io.Writer plumbing, parent cmd.Wait/pipeWG would hang until grandchild exits.
		cmd := exec.Command(os.Args[0], "-test.run=^TestDSHSupervisorHelperProcess$")
		cmd.Dir = os.TempDir()
		cmd.Env = append(os.Environ(), "GO_WANT_DSH_HELPER_MODE=grandchild_sleep")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err == nil && cmd.Process != nil {
			if pidFile := os.Getenv("GO_WANT_DSH_GRANDCHILD_PID_FILE"); pidFile != "" {
				f, openErr := os.OpenFile(pidFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
				if openErr == nil {
					_, _ = fmt.Fprintf(f, "%d\n", cmd.Process.Pid)
					_ = f.Close()
				}
			}
		}
		fmt.Fprintln(os.Stderr, "simulated early crash with lingering grandchild")
		os.Exit(1)
	case "grandchild_sleep":
		time.Sleep(15 * time.Second)
		os.Exit(0)
	default:
		os.Exit(2)
	}
}

func newVersionProbeRunner(wantEntry string) *stubProfileRunner {
	return &stubProfileRunner{
		fn: func(_ context.Context, _ []string, _, _ string, args ...string) ([]byte, error) {
			if len(args) == 1 && args[0] == "-v" {
				return []byte("v24.24.0\n"), nil
			}
			if len(args) == 2 && args[0] == wantEntry && args[1] == "--version" {
				return []byte("0.3.0-rc.3\n"), nil
			}
			return nil, fmt.Errorf("unexpected probe args: %v", args)
		},
	}
}

func seedFakeDSHRuntimeAndProfile(t *testing.T, root string) (rtDir, dshHome string) {
	t.Helper()
	rtDir = filepath.Join(root, ".runtime")
	dshHome = filepath.Join(root, ".dsh-home")
	for rel, body := range map[string]string{
		"node/node.exe":                                  "stub-node",
		"node/bin/node":                                  "stub-node",
		"dsh/node_modules/@deepseek-ai/dsh/package.json": `{"version":"0.3.0-rc.3","bin":{"dsh":"lib/bin.js"}}`,
		"dsh/node_modules/@deepseek-ai/dsh/lib/bin.js":   "stub-dsh-js",
	} {
		p := filepath.Join(rtDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	profileDir := filepath.Join(dshHome, "profiles", protocol.DSHCompanionProfileName)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatalf("mkdir profileDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(`{"name":"dsh-profile-companion"}`), 0o644); err != nil {
		t.Fatalf("write profile package.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "cordis.patch.yml"), []byte("- id: modules\n  disabled: true\n"), 0o644); err != nil {
		t.Fatalf("write cordis.patch.yml: %v", err)
	}
	for _, spec := range protocol.DefaultDSHPlugins() {
		pkgPath := filepath.Join(profileDir, "node_modules", filepath.FromSlash(spec.Package), "package.json")
		if err := os.MkdirAll(filepath.Dir(pkgPath), 0o755); err != nil {
			t.Fatalf("mkdir plugin %s: %v", spec.Package, err)
		}
		if err := os.WriteFile(pkgPath, []byte(`{"name":"`+spec.Package+`","version":"`+spec.Version+`"}`), 0o644); err != nil {
			t.Fatalf("write plugin %s: %v", spec.Package, err)
		}
	}
	return rtDir, dshHome
}

func killRecordedPIDs(pidFile string) {
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(raw), "\n") {
		pid, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil || pid <= 0 {
			continue
		}
		if proc, findErr := os.FindProcess(pid); findErr == nil {
			_ = proc.Kill()
		}
	}
}

func newMockDSHServer(t *testing.T) (*httptest.Server, func()) {
	t.Helper()
	var (
		wsMu    sync.Mutex
		wsConns []*websocket.Conn
		wsReady = make(chan struct{}, 16)
	)
	closeAllWS := func() {
		deadline := time.After(3 * time.Second)
		for {
			wsMu.Lock()
			if len(wsConns) > 0 {
				conns := append([]*websocket.Conn(nil), wsConns...)
				wsConns = nil
				wsMu.Unlock()
				for _, c := range conns {
					_ = c.Close(websocket.StatusGoingAway, "simulated drop")
				}
				return
			}
			wsMu.Unlock()
			select {
			case <-wsReady:
			case <-deadline:
				return
			}
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/connect":
			http.SetCookie(w, &http.Cookie{Name: "dsh-auth-test", Value: "v2.test", Path: "/"})
			w.WriteHeader(http.StatusFound)
		case r.URL.Path == "/api/remote.mux":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			wsMu.Lock()
			wsConns = append(wsConns, conn)
			wsMu.Unlock()
			select {
			case wsReady <- struct{}{}:
			default:
			}
			defer conn.CloseNow()
			for {
				if _, _, err := conn.Read(r.Context()); err != nil {
					return
				}
			}
		case strings.HasPrefix(r.URL.Path, "/api/"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"type":  "server-response",
				"rpcId": "mock",
				"result": map[string]any{
					"ok":    true,
					"value": map[string]any{},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(func() {
		closeAllWS()
		srv.Close()
	})
	return srv, closeAllWS
}

func TestSupervisorEarlyExitWithGrandchildPipeHoldDoesNotDeadlock(t *testing.T) {
	root := t.TempDir()
	rtDir, dshHome := seedFakeDSHRuntimeAndProfile(t, root)
	pidFile := filepath.Join(root, "grandchildren.pid")
	t.Cleanup(func() { killRecordedPIDs(pidFile) })

	sup := NewSupervisor(SupervisorConfig{
		RuntimeDir:       rtDir,
		DSHHome:          dshHome,
		Runner:           newVersionProbeRunner(FindDSHEntryScript(rtDir)),
		StartupTimeout:   3 * time.Second,
		WaitDelay:        150 * time.Millisecond,
		RetryBaseBackoff: 10 * time.Millisecond,
		CommandFactory: func(ctx context.Context, _ []string, workDir, _, _, _ string, _ []string) *exec.Cmd {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDSHSupervisorHelperProcess$")
			cmd.Dir = workDir
			cmd.Env = append(append([]string(nil), os.Environ()...),
				"GO_WANT_DSH_HELPER_MODE=exit_with_grandchild_pipe",
				"GO_WANT_DSH_GRANDCHILD_PID_FILE="+pidFile,
			)
			return cmd
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(sup.Shutdown)

	t0 := time.Now()
	if err := sup.StartAsync(); err != nil {
		t.Fatalf("StartAsync: %v", err)
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := sup.WaitReady(waitCtx); err == nil {
		t.Fatalf("expected error after early crashes, got nil")
	}
	// Grandchildren sleep 15s; WaitDelay=150ms across 4 attempts must finish well below 8s.
	if elapsed := time.Since(t0); elapsed > 7*time.Second {
		t.Fatalf("supervisor hung waiting for grandchild stdio pipe: elapsed=%v", elapsed)
	}
	st := sup.Status(context.Background(), "")
	if st.State != "error" || !strings.Contains(st.Error, "simulated early crash with lingering grandchild") {
		t.Fatalf("expected error state preserving stderr tail, got %+v", st)
	}
}

func TestSupervisorStartupTimeoutTransitionsToErrorWithStderrTail(t *testing.T) {
	rtDir, dshHome := seedFakeDSHRuntimeAndProfile(t, t.TempDir())
	sup := NewSupervisor(SupervisorConfig{
		RuntimeDir:       rtDir,
		DSHHome:          dshHome,
		Runner:           newVersionProbeRunner(FindDSHEntryScript(rtDir)),
		StartupTimeout:   250 * time.Millisecond,
		WaitDelay:        150 * time.Millisecond,
		RetryBaseBackoff: 10 * time.Millisecond,
		CommandFactory: func(ctx context.Context, _ []string, workDir, _, _, _ string, _ []string) *exec.Cmd {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDSHSupervisorHelperProcess$")
			cmd.Dir = workDir
			cmd.Env = append(append([]string(nil), os.Environ()...), "GO_WANT_DSH_HELPER_MODE=hang_with_stderr")
			return cmd
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(sup.Shutdown)

	if err := sup.StartAsync(); err != nil {
		t.Fatalf("StartAsync: %v", err)
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := sup.WaitReady(waitCtx); err == nil {
		t.Fatalf("expected startup timeout error")
	}
	st := sup.Status(context.Background(), "")
	if st.State != "error" || !strings.Contains(st.Error, "等待隔离 DSH 就绪超时") || !strings.Contains(st.Error, "booting companion plugins without web launch url") {
		t.Fatalf("expected timeout error with stderr tail, got %+v", st)
	}
}

func TestSupervisorWSDropAfterReadyTriggersAutoRestartAndRecovery(t *testing.T) {
	srv, closeAllWS := newMockDSHServer(t)
	rtDir, dshHome := seedFakeDSHRuntimeAndProfile(t, t.TempDir())
	var launches atomic.Int32
	readyCh := make(chan struct{}, 4)

	sup := NewSupervisor(SupervisorConfig{
		RuntimeDir:       rtDir,
		DSHHome:          dshHome,
		Runner:           newVersionProbeRunner(FindDSHEntryScript(rtDir)),
		StartupTimeout:   5 * time.Second,
		WaitDelay:        200 * time.Millisecond,
		RetryBaseBackoff: 25 * time.Millisecond,
		OnState: func(state, _ string) {
			if state == "ready" {
				select {
				case readyCh <- struct{}{}:
				default:
				}
			}
		},
		CommandFactory: func(ctx context.Context, _ []string, workDir, _, _, _ string, _ []string) *exec.Cmd {
			launches.Add(1)
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDSHSupervisorHelperProcess$")
			cmd.Dir = workDir
			cmd.Env = append(append([]string(nil), os.Environ()...),
				"GO_WANT_DSH_HELPER_MODE=emit_url_then_sleep",
				"GO_WANT_DSH_LAUNCH_URL="+srv.URL+"/?token=test-tok",
			)
			return cmd
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(sup.Shutdown)

	if err := sup.StartAsync(); err != nil {
		t.Fatalf("StartAsync: %v", err)
	}
	select {
	case <-readyCh:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for initial ready")
	}

	// Simulate unexpected WS drop after ready -> Supervisor must detect disconnect, kill old child, and auto-restart to ready.
	closeAllWS()

	select {
	case <-readyCh:
	case <-time.After(6 * time.Second):
		t.Fatalf("timed out waiting for auto-restart ready after WS drop; status=%+v", sup.Status(context.Background(), ""))
	}
	if launches.Load() < 2 {
		t.Fatalf("expected at least 2 launches after WS drop, got %d", launches.Load())
	}
}

func TestSupervisorRestartRecoversFromStuckStarting(t *testing.T) {
	srv, _ := newMockDSHServer(t)
	rtDir, dshHome := seedFakeDSHRuntimeAndProfile(t, t.TempDir())
	startedCh := make(chan struct{}, 2)
	var useHealthy atomic.Bool

	sup := NewSupervisor(SupervisorConfig{
		RuntimeDir:       rtDir,
		DSHHome:          dshHome,
		Runner:           newVersionProbeRunner(FindDSHEntryScript(rtDir)),
		StartupTimeout:   5 * time.Second,
		WaitDelay:        200 * time.Millisecond,
		RetryBaseBackoff: 20 * time.Millisecond,
		CommandFactory: func(ctx context.Context, _ []string, workDir, _, _, _ string, _ []string) *exec.Cmd {
			select {
			case startedCh <- struct{}{}:
			default:
			}
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDSHSupervisorHelperProcess$")
			cmd.Dir = workDir
			if useHealthy.Load() {
				cmd.Env = append(append([]string(nil), os.Environ()...),
					"GO_WANT_DSH_HELPER_MODE=emit_url_then_sleep",
					"GO_WANT_DSH_LAUNCH_URL="+srv.URL+"/?token=healthy-tok",
				)
			} else {
				cmd.Env = append(append([]string(nil), os.Environ()...), "GO_WANT_DSH_HELPER_MODE=hang_with_stderr")
			}
			return cmd
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(sup.Shutdown)

	if err := sup.StartAsync(); err != nil {
		t.Fatalf("StartAsync: %v", err)
	}
	select {
	case <-startedCh:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for initial launch")
	}

	useHealthy.Store(true)
	restartCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := sup.Restart(restartCtx); err != nil {
		t.Fatalf("Restart failed to recover from stuck starting: %v", err)
	}
	st := sup.Status(context.Background(), "")
	if st.State != "ready" || st.DSHVersion != "0.3.0-rc.3" {
		t.Fatalf("expected state=ready dshVersion=0.3.0-rc.3 after Restart, got %+v", st)
	}
}

func TestBuildDefaultDSHCommandPrefersPortableNodeEntryScriptUnderAmpersandPath(t *testing.T) {
	ampDir := filepath.Join(t.TempDir(), "0205_AI_&_Modeling", ".runtime")
	nodeBin := filepath.Join(ampDir, "node", "node.exe")
	entryScript := filepath.Join(ampDir, "dsh", "node_modules", "@deepseek-ai", "dsh", "lib", "bin.js")
	dshBin := filepath.Join(ampDir, "dsh", "node_modules", ".bin", "dsh.cmd")

	cmd := buildDefaultDSHCommand(context.Background(), []string{"A=1"}, ampDir, nodeBin, entryScript, dshBin, []string{"--profile", "companion"})
	if cmd.Path != nodeBin {
		t.Fatalf("expected nodeBin %q, got %q", nodeBin, cmd.Path)
	}
	if len(cmd.Args) < 4 || cmd.Args[1] != entryScript || cmd.Args[2] != "--profile" || cmd.Args[3] != "companion" {
		t.Fatalf("unexpected cmd.Args: %v", cmd.Args)
	}

	// Fallback to dshBin only when entryScript is empty.
	cmdFallback := buildDefaultDSHCommand(context.Background(), []string{"A=1"}, ampDir, nodeBin, "", dshBin, []string{"--profile", "companion"})
	if cmdFallback.Path != dshBin {
		t.Fatalf("expected fallback dshBin %q, got %q", dshBin, cmdFallback.Path)
	}
}

func TestLineCallbackWriterSplitsCRLFAndCapsLongLines(t *testing.T) {
	var lines []string
	w := newLineCallbackWriter(func(line string) {
		lines = append(lines, line)
	})
	_, _ = w.Write([]byte("alpha\r\nbe"))
	_, _ = w.Write([]byte("ta\ngamma"))
	w.Flush()

	if len(lines) != 3 || lines[0] != "alpha" || lines[1] != "beta" || lines[2] != "gamma" {
		t.Fatalf("unexpected split lines: %#v", lines)
	}

	var capped []string
	w2 := newLineCallbackWriter(func(line string) {
		capped = append(capped, line)
	})
	huge := strings.Repeat("x", maxOutputLineBytes+128) + "\n"
	_, _ = w2.Write([]byte(huge))
	if len(capped) != 1 || len(capped[0]) != maxOutputLineBytes {
		t.Fatalf("expected line capped at %d bytes, got count=%d len=%d", maxOutputLineBytes, len(capped), len(capped[0]))
	}
}

func TestSupervisorConcurrentStopAndStartSerializesPIDAndState(t *testing.T) {
	srv, _ := newMockDSHServer(t)
	rtDir, dshHome := seedFakeDSHRuntimeAndProfile(t, t.TempDir())

	var stateMu sync.Mutex
	var stateHistory []string
	sup := NewSupervisor(SupervisorConfig{
		RuntimeDir:       rtDir,
		DSHHome:          dshHome,
		Runner:           newVersionProbeRunner(FindDSHEntryScript(rtDir)),
		StartupTimeout:   5 * time.Second,
		WaitDelay:        200 * time.Millisecond,
		RetryBaseBackoff: 20 * time.Millisecond,
		OnState: func(state, _ string) {
			stateMu.Lock()
			stateHistory = append(stateHistory, state)
			stateMu.Unlock()
		},
		CommandFactory: func(ctx context.Context, _ []string, workDir, _, _, _ string, _ []string) *exec.Cmd {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDSHSupervisorHelperProcess$")
			cmd.Dir = workDir
			cmd.Env = append(append([]string(nil), os.Environ()...),
				"GO_WANT_DSH_HELPER_MODE=emit_url_then_sleep",
				"GO_WANT_DSH_LAUNCH_URL="+srv.URL+"/?token=concurrent-tok",
			)
			return cmd
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(sup.Shutdown)

	if err := sup.StartAsync(); err != nil {
		t.Fatalf("initial StartAsync: %v", err)
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := sup.WaitReady(waitCtx); err != nil {
		t.Fatalf("initial WaitReady: %v", err)
	}
	pidBefore, stBefore := sup.ProcessSnapshot()
	if pidBefore <= 0 || stBefore != "ready" {
		t.Fatalf("expected positive PID and ready state before stop, got pid=%d state=%q", pidBefore, stBefore)
	}

	// Concurrent StopProcess + StopProcess + StartAsync must serialize cleanly without stale "stopped" clobbering.
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		sup.StopProcess()
	}()
	go func() {
		defer wg.Done()
		sup.StopProcess()
	}()
	go func() {
		defer wg.Done()
		time.Sleep(5 * time.Millisecond)
		_ = sup.StartAsync()
	}()
	wg.Wait()

	// Final StopProcess must leave PID zeroed and state stopped cleanly.
	sup.StopProcess()
	pidAfter, stAfter := sup.ProcessSnapshot()
	if pidAfter != 0 || stAfter != "stopped" {
		t.Fatalf("expected pid=0 state=stopped after StopProcess, got pid=%d state=%q", pidAfter, stAfter)
	}

	stateMu.Lock()
	lastState := ""
	if len(stateHistory) > 0 {
		lastState = stateHistory[len(stateHistory)-1]
	}
	stateMu.Unlock()
	if lastState != "stopped" {
		t.Fatalf("expected final state callback to be stopped, got history=%v", stateHistory)
	}
}
