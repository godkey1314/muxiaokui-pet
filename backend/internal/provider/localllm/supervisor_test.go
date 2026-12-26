package localllm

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
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"muxiaokui-companion/internal/protocol"
)

func TestBuildServerArgsIncludesQwenCompanionDefaults(t *testing.T) {
	args := BuildServerArgs(StartSpec{
		ModelID:       protocol.DefaultLLMModel9BID,
		ModelPath:     `F:\models\Qwen3.5-9B-Q4_K_M.gguf`,
		ContextWindow: 16384,
	}, "127.0.0.1", 19001, "local-secret")

	mustContainPair := func(flag, val string) {
		t.Helper()
		idx := slices.Index(args, flag)
		if idx < 0 || idx+1 >= len(args) || args[idx+1] != val {
			t.Fatalf("expected %s %s in args, got %v", flag, val, args)
		}
	}

	mustContainPair("-m", `F:\models\Qwen3.5-9B-Q4_K_M.gguf`)
	mustContainPair("--alias", protocol.DefaultLLMModel9BID)
	mustContainPair("--host", "127.0.0.1")
	mustContainPair("--port", "19001")
	mustContainPair("-c", "16384")
	mustContainPair("--fit", "on")
	mustContainPair("-fa", "on")
	mustContainPair("-ctk", "q8_0")
	mustContainPair("-ctv", "q8_0")
	mustContainPair("--reasoning", "off")
	mustContainPair("--api-key", "local-secret")
	if slices.Contains(args, "--chat-template-kwargs") {
		t.Fatalf("must not pass deprecated --chat-template-kwargs: %v", args)
	}
	if !slices.Contains(args, "--no-webui") {
		t.Fatalf("expected --no-webui in args: %v", args)
	}

	// Zero ContextWindow must default to 16384 for 16GB VRAM coexistence with voice sidecar.
	defaultArgs := BuildServerArgs(StartSpec{
		ModelID:   protocol.DefaultLLMModel9BID,
		ModelPath: `F:\models\Qwen3.5-9B-Q4_K_M.gguf`,
	}, "127.0.0.1", 19001, "local-secret")
	idx := slices.Index(defaultArgs, "-c")
	if idx < 0 || idx+1 >= len(defaultArgs) || defaultArgs[idx+1] != "16384" {
		t.Fatalf("expected zero ContextWindow to default to -c 16384, got %v", defaultArgs)
	}
}

func TestClassifyBrainBenchmarkBoundaries(t *testing.T) {
	cases := []struct {
		name   string
		mode   string
		ok     bool
		ttft   int64
		tps    float64
		want   protocol.BenchmarkTier
		label  string
	}{
		{"exact optimal boundary", "local", true, 2000, 20.0, protocol.BenchmarkTierOptimal, "流畅适配"},
		{"fast local GPU", "local", true, 320, 68.4, protocol.BenchmarkTierOptimal, "流畅适配"},
		{"slightly slow TTFT drops to usable", "local", true, 2001, 45.0, protocol.BenchmarkTierUsable, "偏慢可用"},
		{"exact usable boundary", "local", true, 5000, 10.0, protocol.BenchmarkTierUsable, "偏慢可用"},
		{"slow TPS unsuitable", "local", true, 800, 9.9, protocol.BenchmarkTierUnsuitable, "硬件吃力"},
		{"slow TTFT unsuitable", "api", true, 5001, 35.0, protocol.BenchmarkTierUnsuitable, "硬件吃力"},
		{"error case", "local", false, 0, 0, protocol.BenchmarkTierError, "测试失败"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyBrainBenchmark(tc.mode, "local-llm", "qwen3.5-9b-q4km", tc.ok, tc.ttft, tc.ttft+500, tc.tps, 32, "你好呀", "boom")
			if got.Rating != tc.want || got.RatingLabel != tc.label {
				t.Fatalf("got rating=%s label=%q, want rating=%s label=%q", got.Rating, got.RatingLabel, tc.want, tc.label)
			}
			if got.TestedAt == "" {
				t.Fatal("expected non-empty RFC3339 TestedAt")
			}
		})
	}
}

func TestRunOpenAICompatibleBenchmarkParsesStreamingSSEAndTimings(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"choices":[{"delta":{"content":"嘿，今天"}}]}`,
			`{"choices":[{"delta":{"content":"过得怎么样？"}}]}`,
			`{"choices":[{"delta":{"content":"想聊点什么随时叫我。"}}],"usage":{"completion_tokens":18},"timings":{"prompt_ms":145.5,"predicted_ms":280.0,"predicted_n":18,"predicted_per_second":64.28}}`,
		}
		for _, c := range chunks {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", c)
			if flusher != nil {
				flusher.Flush()
			}
		}
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	res := RunOpenAICompatibleBenchmark(context.Background(), srv.Client(), srv.URL+"/v1", "tok-123", protocol.DSHLocalProviderID, protocol.DefaultLLMModel9BID)
	if gotAuth != "Bearer tok-123" {
		t.Fatalf("expected Bearer auth header, got %q", gotAuth)
	}
	if !res.OK {
		t.Fatalf("expected OK benchmark result, got error=%q", res.Error)
	}
	if res.Rating != protocol.BenchmarkTierOptimal {
		t.Fatalf("expected optimal rating, got %s (%s)", res.Rating, res.Summary)
	}
	if res.TokensPerSec != 64.3 {
		t.Fatalf("expected rounded 64.3 tok/s from llama timings, got %.1f", res.TokensPerSec)
	}
	if res.OutputTokens != 18 {
		t.Fatalf("expected 18 output tokens, got %d", res.OutputTokens)
	}
	if !strings.Contains(res.ReplyPreview, "过得怎么样") {
		t.Fatalf("expected assembled reply preview, got %q", res.ReplyPreview)
	}
}

func TestRunOpenAICompatibleBenchmarkHandlesUpstreamFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "out of VRAM", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	res := RunOpenAICompatibleBenchmark(context.Background(), srv.Client(), srv.URL+"/v1", "tok-secret", protocol.DSHLocalProviderID, protocol.DefaultLLMModelQwen4ID)
	if res.OK || res.Rating != protocol.BenchmarkTierError {
		t.Fatalf("expected error rating on HTTP 503, got %+v", res)
	}
	if strings.Contains(res.Error, "tok-secret") {
		t.Fatalf("error leaked api key: %q", res.Error)
	}
}

func TestBuildLlamaEnvStripsHostSecrets(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:7890")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:7890")
	t.Setenv("OPENAI_API_KEY", "sk-super-secret-host-key")
	t.Setenv("LLAMA_ARG_MODEL", "/poison/model.gguf")
	t.Setenv("PYTHONHOME", "/poison/python")

	rtDir := t.TempDir()
	env := buildLlamaEnv(rtDir)
	joined := strings.Join(env, "\n")
	for _, forbidden := range []string{"sk-super-secret-host-key", "7890", "LLAMA_ARG_MODEL", "PYTHONHOME", "/poison/"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("buildLlamaEnv leaked host variable %q in env:\n%s", forbidden, joined)
		}
	}
	wantAppData := filepath.Join(rtDir, "appdata")
	if !strings.Contains(joined, "HOME="+wantAppData) || !strings.Contains(joined, "APPDATA="+wantAppData) {
		t.Fatalf("expected isolated HOME/APPDATA under %s, got:\n%s", wantAppData, joined)
	}
}

// TestHelperProcess acts as a lightweight fake llama-server subprocess for real OS process lifecycle tests.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_LLAMA_HELPER") != "1" {
		return
	}
	if os.Getenv("LLAMA_HELPER_MODE") == "crash" {
		_, _ = fmt.Fprintln(os.Stderr, "simulated Vulkan OOM crash")
		os.Exit(2)
	}
	slowHealth := os.Getenv("LLAMA_HELPER_MODE") == "slow_health"
	port := os.Getenv("LLAMA_HELPER_PORT")
	apiKey := os.Getenv("LLAMA_HELPER_KEY")
	ln, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "listen failed: %v\n", err)
		os.Exit(3)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		if slowHealth {
			http.Error(w, "still loading", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/props", func(w http.ResponseWriter, r *http.Request) {
		if apiKey != "" && r.Header.Get("Authorization") != "Bearer "+apiKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"default_generation_settings":{"n_ctx":32768},"total_slots":1}`))
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if apiKey != "" && r.Header.Get("Authorization") != "Bearer "+apiKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		bodyBytes, _ := io.ReadAll(r.Body)
		if strings.Contains(string(bodyBytes), `"stream":false`) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"好"}}],"usage":{"completion_tokens":1}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"你好呀，\"}}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"状态一切正常！\"}}],\"usage\":{\"completion_tokens\":16},\"timings\":{\"prompt_ms\":120.0,\"predicted_ms\":200.0,\"predicted_n\":16,\"predicted_per_second\":80.0}}\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	})
	_ = http.Serve(ln, mux)
	os.Exit(0)
}

func TestSupervisorLifecycleReuseSwitchBenchmarkStopAndCrash(t *testing.T) {
	root := t.TempDir()
	modelA := filepath.Join(root, "model-a.gguf")
	modelB := filepath.Join(root, "model-b.gguf")
	if err := os.WriteFile(modelA, []byte("gguf-a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modelB, []byte("gguf-b"), 0o644); err != nil {
		t.Fatal(err)
	}

	helperMode := "serve"
	spawnCount := 0
	var stateMu sync.Mutex
	var observedStates []string
	var observedPhases []string
	sup := NewSupervisor(SupervisorConfig{
		RuntimeDir: root,
		CommandFactory: func(ctx context.Context, _ StartSpec, _ string, port int, apiKey string) (*exec.Cmd, error) {
			spawnCount++
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_LLAMA_HELPER=1",
				"LLAMA_HELPER_MODE="+helperMode,
				"LLAMA_HELPER_PORT="+strconv.Itoa(port),
				"LLAMA_HELPER_KEY="+apiKey,
			)
			return cmd, nil
		},
		OnState: func(st protocol.LocalLLMStatusView) {
			stateMu.Lock()
			observedStates = append(observedStates, st.State)
			observedPhases = append(observedPhases, st.Phase)
			stateMu.Unlock()
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(sup.Shutdown)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// 1. Initial EnsureModel starts subprocess, reads fitted n_ctx=32768 from /props, warms up, and marks ready.
	instA, err := sup.EnsureModel(ctx, StartSpec{ModelID: "qwen-a", ModelName: "Qwen A", ModelPath: modelA, ContextWindow: 65536, MaxTokens: 2048})
	if err != nil {
		t.Fatalf("EnsureModel(A) failed: %v", err)
	}
	if spawnCount != 1 || sup.Status().State != "ready" || sup.Status().Phase != "ready" || sup.Status().ModelID != "qwen-a" {
		t.Fatalf("unexpected status after start A: spawns=%d status=%+v", spawnCount, sup.Status())
	}
	if instA.ContextWindow != 32768 || sup.Status().ContextWindow != 32768 {
		t.Fatalf("expected /props fitted n_ctx=32768, got inst=%d status=%d", instA.ContextWindow, sup.Status().ContextWindow)
	}

	// 2. Second EnsureModel with original requested ctx (65536) reuses live healthy process even after /props fit.
	instA2, err := sup.EnsureModel(ctx, StartSpec{ModelID: "qwen-a", ModelName: "Qwen A", ModelPath: modelA, ContextWindow: 65536, MaxTokens: 2048})
	if err != nil || instA2.BaseURL != instA.BaseURL || spawnCount != 1 {
		t.Fatalf("expected idempotent reuse of A after /props fit, got inst=%+v spawns=%d err=%v", instA2, spawnCount, err)
	}

	// 3. BenchmarkActive runs streaming inference against the live helper subprocess.
	bench := sup.BenchmarkActive(ctx)
	if !bench.OK || bench.Rating != protocol.BenchmarkTierOptimal || bench.TokensPerSec != 80.0 {
		t.Fatalf("expected optimal benchmark (80 tok/s) from subprocess, got %+v", bench)
	}

	// 4. Switching to model B stops A and launches a fresh subprocess for B.
	instB, err := sup.EnsureModel(ctx, StartSpec{ModelID: "qwen-b", ModelName: "Qwen B", ModelPath: modelB, ContextWindow: 16384, MaxTokens: 1024})
	if err != nil || spawnCount != 2 || instB.ModelID != "qwen-b" || sup.Status().ModelID != "qwen-b" {
		t.Fatalf("expected switch to B, got inst=%+v spawns=%d status=%+v err=%v", instB, spawnCount, sup.Status(), err)
	}

	// 5. StopIfModel ignores unrelated ID and stops matching ID.
	sup.StopIfModel("qwen-a")
	if sup.Status().State != "ready" {
		t.Fatalf("StopIfModel(non-active) must not stop qwen-b, got %+v", sup.Status())
	}
	sup.StopIfModel("qwen-b")
	if sup.Status().State != "stopped" {
		t.Fatalf("StopIfModel(active) must stop qwen-b, got %+v", sup.Status())
	}

	// 6. Instant subprocess crash returns stderr diagnostic and records error state.
	helperMode = "crash"
	if _, err := sup.EnsureModel(ctx, StartSpec{ModelID: "qwen-crash", ModelPath: modelA}); err == nil || !strings.Contains(err.Error(), "Vulkan OOM") {
		t.Fatalf("expected crash stderr diagnostic, got err=%v", err)
	}
	if sup.Status().State != "error" {
		t.Fatalf("expected error state after crash, got %+v", sup.Status())
	}

	stateMu.Lock()
	gotStates := append([]string(nil), observedStates...)
	gotPhases := append([]string(nil), observedPhases...)
	stateMu.Unlock()
	for _, want := range []string{"starting", "ready", "stopping", "stopped", "error"} {
		if !slices.Contains(gotStates, want) {
			t.Fatalf("expected OnState callback to observe %q, got %v", want, gotStates)
		}
	}
	for _, wantPhase := range []string{"loading", "warming", "ready", "stopping", "stopped", "error"} {
		if !slices.Contains(gotPhases, wantPhase) {
			t.Fatalf("expected OnState callback to observe phase %q, got %v", wantPhase, gotPhases)
		}
	}
}

func TestSupervisorCancelDuringStartupAndIdleKeepAlive(t *testing.T) {
	root := t.TempDir()
	modelPath := filepath.Join(root, "model.gguf")
	if err := os.WriteFile(modelPath, []byte("gguf"), 0o644); err != nil {
		t.Fatal(err)
	}

	mode := "slow_health"
	sup := NewSupervisor(SupervisorConfig{
		RuntimeDir: root,
		CommandFactory: func(ctx context.Context, _ StartSpec, _ string, port int, apiKey string) (*exec.Cmd, error) {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_LLAMA_HELPER=1",
				"LLAMA_HELPER_MODE="+mode,
				"LLAMA_HELPER_PORT="+strconv.Itoa(port),
				"LLAMA_HELPER_KEY="+apiKey,
			)
			return cmd, nil
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(sup.Shutdown)

	// 1. User-cancelled startup returns context.Canceled and resets state cleanly to stopped (not error).
	cancelCtx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(350 * time.Millisecond)
		cancel()
	}()
	if _, err := sup.EnsureModel(cancelCtx, StartSpec{ModelID: "qwen-cancel", ModelPath: modelPath}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on cancelled EnsureModel, got %v", err)
	}
	if st := sup.Status(); st.State != "stopped" || st.Error != "" {
		t.Fatalf("expected clean stopped state after cancel, got %+v", st)
	}

	// 2. ArmIdleStop auto-releases after TTL, while CancelIdleStop keeps the warmed process alive.
	mode = "serve"
	ctx, ctxCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer ctxCancel()
	if _, err := sup.EnsureModel(ctx, StartSpec{ModelID: "qwen-idle", ModelPath: modelPath}); err != nil {
		t.Fatalf("EnsureModel(serve) failed: %v", err)
	}
	sup.ArmIdleStop("qwen-idle", 120*time.Millisecond)
	sup.CancelIdleStop()
	time.Sleep(200 * time.Millisecond)
	if sup.Status().State != "ready" {
		t.Fatalf("CancelIdleStop must prevent idle shutdown, got %+v", sup.Status())
	}

	sup.ArmIdleStop("qwen-idle", 80*time.Millisecond)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sup.Status().State == "stopped" {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("expected ArmIdleStop to stop idle process, still %+v", sup.Status())
}

func TestClassifyBrainBenchmarkRoundingAndSanitization(t *testing.T) {
	// 19.96 rounds to 20.0 tok/s, so tier classification must agree with displayed rounded speed.
	res := ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, "qwen-4b", true, 500, 1200, 19.96, 24, "ok", "")
	if res.TokensPerSec != 20.0 || res.Rating != protocol.BenchmarkTierOptimal {
		t.Fatalf("expected 19.96 -> 20.0 optimal tier, got tps=%.1f rating=%s", res.TokensPerSec, res.Rating)
	}

	errRes := ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, "qwen-4b", false, 0, 100, 0, 0, "", "proxy https://admin:s3cr3t@127.0.0.1:8080/v1?token=tok-999 password=my-pass")
	if strings.Contains(errRes.Error, "s3cr3t") || strings.Contains(errRes.Error, "tok-999") || strings.Contains(errRes.Error, "my-pass") {
		t.Fatalf("ClassifyBrainBenchmark leaked credentials in Error: %q", errRes.Error)
	}
}

func TestSupervisorStopHoldsStoppingAndCleanlyTransitionsToStopped(t *testing.T) {
	root := t.TempDir()
	modelPath := filepath.Join(root, "model.gguf")
	if err := os.WriteFile(modelPath, []byte("gguf"), 0o644); err != nil {
		t.Fatal(err)
	}

	var (
		stoppingSeen   bool
		statusInStop   protocol.LocalLLMStatusView
		sup            *Supervisor
		stoppingMu     sync.Mutex
	)
	sup = NewSupervisor(SupervisorConfig{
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
		OnState: func(st protocol.LocalLLMStatusView) {
			if st.State == "stopping" {
				stoppingMu.Lock()
				stoppingSeen = true
				statusInStop = sup.Status()
				stoppingMu.Unlock()
			}
		},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(sup.Shutdown)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := sup.EnsureModel(ctx, StartSpec{ModelID: "qwen-stop", ModelPath: modelPath}); err != nil {
		t.Fatalf("EnsureModel failed: %v", err)
	}

	sup.Stop()
	// Give exit watcher a short window to settle; intentional Stop must never flip to "error".
	time.Sleep(30 * time.Millisecond)

	stoppingMu.Lock()
	saw := stoppingSeen
	midStatus := statusInStop
	stoppingMu.Unlock()
	if !saw {
		t.Fatal("expected OnState to observe stopping state during Stop()")
	}
	if midStatus.State != "stopping" || midStatus.Phase != "stopping" || midStatus.Error != "" {
		t.Fatalf("expected mid-stop Status() to be stopping without error, got %+v", midStatus)
	}

	finalSt := sup.Status()
	if finalSt.State != "stopped" || finalSt.Phase != "stopped" || finalSt.Error != "" {
		t.Fatalf("expected clean stopped status after Stop(), got %+v", finalSt)
	}
}
