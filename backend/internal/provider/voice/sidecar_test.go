package voice

import (
	"context"
	"encoding/json"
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
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBuildIsolatedSidecarEnvAllowlistAndSanitization(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-must-not-leak-123456")
	t.Setenv("PYTHONPATH", `C:\evil\site-packages`)
	t.Setenv("HTTPS_PROXY", "http://user:pass@proxy.local:8080")

	root := t.TempDir()
	env := BuildIsolatedSidecarEnv(filepath.Join(root, ".runtime"), filepath.Join(root, "sidecars", "voice"), "ephemeral-tok-999", "cpu")

	joined := strings.Join(env, "\n")
	for _, forbidden := range []string{"OPENAI_API_KEY=", "PYTHONPATH=", "HTTPS_PROXY=", "PYTHONDONTWRITEBYTECODE="} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("isolated sidecar env leaked forbidden host var %q", forbidden)
		}
	}
	required := []string{
		"HOME=",
		"HF_HOME=",
		"TORCH_HOME=",
		"PYTHONNOUSERSITE=1",
		"PYTHONPYCACHEPREFIX=",
		"HF_HUB_OFFLINE=1",
		"TRANSFORMERS_OFFLINE=1",
		"TORCH_BLAS_PREFER_HIPBLASLT=0",
		"MUXIAOKUI_VOICE_TOKEN=ephemeral-tok-999",
	}
	if runtime.GOOS == "windows" {
		required = append(required, "USERPROFILE=")
	}
	for _, req := range required {
		if !strings.Contains(joined, req) {
			t.Fatalf("isolated sidecar env missing required var %q", req)
		}
	}
	wantIsolatedScripts := filepath.Join(root, ".runtime", "voice-venvs", ".venv-stt", "Scripts")
	if !strings.Contains(joined, wantIsolatedScripts) {
		t.Fatalf("expected PATH to default to isolated voice-venvs dir %q, got:\n%s", wantIsolatedScripts, joined)
	}

	// When only legacy sidecar venv exists, PATH falls back to it; once isolated venv exists, PATH prefers isolated.
	legacyPy := filepath.Join(root, "sidecars", "voice", ".venv-stt", "Scripts", "python.exe")
	if err := os.MkdirAll(filepath.Dir(legacyPy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPy, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	legacyEnv := strings.Join(BuildIsolatedSidecarEnv(filepath.Join(root, ".runtime"), filepath.Join(root, "sidecars", "voice"), "ephemeral-tok-999", "cpu"), "\n")
	if !strings.Contains(legacyEnv, filepath.Join(root, "sidecars", "voice", ".venv-stt", "Scripts")) {
		t.Fatalf("expected legacy PATH fallback when only legacy venv exists, got:\n%s", legacyEnv)
	}

	isolatedPy := filepath.Join(wantIsolatedScripts, "python.exe")
	if err := os.MkdirAll(filepath.Dir(isolatedPy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(isolatedPy, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	isoEnv := strings.Join(BuildIsolatedSidecarEnv(filepath.Join(root, ".runtime"), filepath.Join(root, "sidecars", "voice"), "ephemeral-tok-999", "cpu"), "\n")
	if !strings.Contains(isoEnv, wantIsolatedScripts) {
		t.Fatalf("expected isolated PATH priority when both venvs exist, got:\n%s", isoEnv)
	}

	sanitized := SanitizeText("failed http://admin:secret@host/api?token=abc123 Authorization: Bearer sk-xyz999")
	for _, leak := range []string{"secret", "abc123", "sk-xyz999"} {
		if strings.Contains(sanitized, leak) {
			t.Fatalf("SanitizeText leaked %q in %q", leak, sanitized)
		}
	}
}

func TestValidateExternalHTTPURLAndSecureClientRedirects(t *testing.T) {
	for _, bad := range []string{
		"",
		"file:///etc/passwd",
		"https://user:pass@api.example.com/v1",
		"http://169.254.169.254/latest/meta-data",
		"http://[::ffff:169.254.169.254]/latest/meta-data",
		"http://metadata.google.internal/computeMetadata/v1",
		"http://metadata.google.internal./computeMetadata/v1",
		"http://0.0.0.0:8000/v1",
	} {
		if _, err := ValidateExternalHTTPURL(bad); err == nil {
			t.Fatalf("expected ValidateExternalHTTPURL to reject %q", bad)
		}
	}
	for _, good := range []string{
		"https://api.example.com/v1",
		"http://127.0.0.1:8080/v1",
		"http://192.168.1.50:9000/v1",
	} {
		if _, err := ValidateExternalHTTPURL(good); err != nil {
			t.Fatalf("expected ValidateExternalHTTPURL to allow %q, got %v", good, err)
		}
	}

	// Cross-host redirect must be rejected so Authorization headers are never leaked across hosts.
	client := NewSecureExternalClient(nil, 5*time.Second)
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()
	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://localhost:"+strings.Split(targetSrv.Listener.Addr().String(), ":")[1]+"/leak", http.StatusFound)
	}))
	defer redirSrv.Close()

	req, _ := http.NewRequest(http.MethodGet, redirSrv.URL, nil)
	req.Header.Set("Authorization", "Bearer sk-must-not-forward")
	resp, err := client.Do(req)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatalf("expected cross-host redirect to be rejected")
	}
}

// TestVoiceSidecarHelperProcess acts as a lightweight real loopback HTTP subprocess for supervisor integration tests.
func TestVoiceSidecarHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_VOICE_HELPER_PROCESS") != "1" {
		return
	}
	port := os.Getenv("VOICE_HELPER_PORT")
	token := os.Getenv(tokenEnvName)
	delayMS, _ := strconv.Atoi(os.Getenv("VOICE_HELPER_DELAY_MS"))
	bootDelayMS, _ := strconv.Atoi(os.Getenv("VOICE_HELPER_BOOT_DELAY_MS"))
	if msg := os.Getenv("VOICE_HELPER_STDOUT_MSG"); msg != "" {
		fmt.Fprintln(os.Stdout, msg)
	}
	if msg := os.Getenv("VOICE_HELPER_STDERR_MSG"); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
	}
	if os.Getenv("VOICE_HELPER_FLOOD_AND_CRASH") == "1" {
		chunk := strings.Repeat("A", 1024) + "\n"
		for range 128 {
			_, _ = os.Stdout.WriteString(chunk)
			_, _ = os.Stderr.WriteString(chunk)
		}
		fmt.Fprintln(os.Stderr, "fatal-crash-after-failing-logwriter")
		os.Exit(3)
	}
	if os.Getenv("VOICE_HELPER_SPLIT_STREAMS") == "1" {
		_, _ = os.Stdout.WriteString("STDOUT_HALF_A_")
		_, _ = os.Stderr.WriteString("STDERR_HALF_X_")
		time.Sleep(25 * time.Millisecond)
		_, _ = os.Stdout.WriteString("STDOUT_HALF_B\n")
		_, _ = os.Stderr.WriteString("STDERR_HALF_Y\n")
		_, _ = os.Stdout.WriteString("STDOUT_NO_NL_TAIL")
		_, _ = os.Stderr.WriteString("STDERR_NO_NL_TAIL")
		os.Exit(3)
	}
	if os.Getenv("VOICE_HELPER_CRASH_AFTER_LOG") == "1" {
		os.Exit(3)
	}
	if bootDelayMS > 0 {
		time.Sleep(time.Duration(bootDelayMS) * time.Millisecond)
	}

	var warmupHits atomic.Int64
	var interruptHits atomic.Int64
	streamRelease := make(chan struct{})
	var streamReleaseOnce sync.Once
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","gpuProbed":false,"gpuAvailable":false}`))
	})
	mux.HandleFunc("POST /tts/interrupt", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"unauthorized"}`))
			return
		}
		hits := interruptHits.Add(1)
		streamReleaseOnce.Do(func() { close(streamRelease) })
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"ok":true,"interrupted":true,"generation":%d}`, hits)
	})
	mux.HandleFunc("POST /warmup", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"unauthorized"}`))
			return
		}
		var payload WarmupPayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		hits := warmupHits.Add(1)
		warmed := map[string]bool{
			"tts":         payload.TTSModelDir != "",
			"clonePrompt": payload.RefAudioPath != "",
			"stt":         payload.STTModelDir != "",
			"turn":        payload.TurnModelPath != "",
		}
		if payload.TTSSpeaker != "" {
			warmed["customVoice"] = true
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(WarmupOutcome{
			OK:        true,
			ElapsedMS: hits,
			Warmed:    warmed,
			TTSDevice: "rocm-graph (RX 9070 XT)",
		})
	})
	mux.HandleFunc("POST /stt/transcribe", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"unauthorized token=SECRET_SHOULD_REDACT"}`))
			return
		}
		if delayMS > 0 {
			time.Sleep(time.Duration(delayMS) * time.Millisecond)
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"detail":"bad multipart"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(TranscribeOutcome{
			Text:            "你好测试转写",
			Language:        "zh",
			Emotion:         "HAPPY",
			Events:          []string{"Laughter"},
			AudioDurationMS: 1200,
			InferenceMS:     42,
			Device:          "cpu",
		})
	})
	mux.HandleFunc("POST /tts/stream", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"unauthorized"}`))
			return
		}
		var payload SynthesizePayload
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if payload.Text == "TRIGGER_499" {
			w.WriteHeader(499)
			_, _ = w.Write([]byte(`{"detail":"tts interrupted"}`))
			return
		}
		if payload.Text == "ECHO_SPEAKER" {
			w.Header().Set("Content-Type", "audio/pcm")
			w.Header().Set("X-Sample-Rate", "24000")
			w.Header().Set("X-Channels", "1")
			w.Header().Set("X-Sample-Format", "s16le")
			w.Header().Set("X-Inference-Device", "speaker="+payload.Speaker+"|ref="+payload.RefAudioPath)
			_, _ = w.Write([]byte{0x10, 0x20})
			return
		}
		if payload.Text == "HOLD_STREAM" {
			w.Header().Set("Content-Type", "audio/pcm")
			w.Header().Set("X-Sample-Rate", "24000")
			w.Header().Set("X-Channels", "1")
			w.Header().Set("X-Sample-Format", "s16le")
			w.Header().Set("X-Inference-Device", "rocm-graph (RX 9070 XT)")
			_, _ = w.Write([]byte{0x10, 0x20})
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			select {
			case <-r.Context().Done():
			case <-streamRelease:
			case <-time.After(10 * time.Second):
			}
			return
		}
		if delayMS > 0 {
			time.Sleep(time.Duration(delayMS) * time.Millisecond)
		}
		w.Header().Set("Content-Type", "audio/pcm")
		w.Header().Set("X-Sample-Rate", "24000")
		w.Header().Set("X-Channels", "1")
		w.Header().Set("X-Sample-Format", "s16le")
		w.Header().Set("X-Inference-Device", "rocm-graph (RX 9070 XT)")
		_, _ = w.Write([]byte{0x10, 0x20, 0x30, 0x40})
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
	})
	mux.HandleFunc("POST /turn/analyze", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"unauthorized"}`))
			return
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(AnalyzeTurnOutcome{
			Complete:        false,
			Probability:     0.18,
			Threshold:       0.5,
			InferenceMS:     24,
			AudioDurationMS: 1200,
			Device:          "cpu",
		})
	})
	mux.HandleFunc("POST /tts/synthesize", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"unauthorized"}`))
			return
		}
		var payload SynthesizePayload
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if payload.Text == "TRIGGER_500" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"detail":"upstream failed api_key=SUPERSECRET999"}`))
			return
		}
		if payload.Text == "TRIGGER_499" {
			w.WriteHeader(499)
			_, _ = w.Write([]byte(`{"detail":"tts interrupted"}`))
			return
		}
		if payload.Text == "ECHO_SPEAKER" {
			w.Header().Set("Content-Type", "audio/wav")
			w.Header().Set("X-Sample-Rate", "24000")
			w.Header().Set("X-Audio-Duration-Ms", "500")
			w.Header().Set("X-Inference-Ms", "90")
			w.Header().Set("X-Inference-Device", "speaker="+payload.Speaker+"|ref="+payload.RefAudioPath)
			_, _ = w.Write([]byte("RIFFFAKEWAVE"))
			return
		}
		if delayMS > 0 {
			time.Sleep(time.Duration(delayMS) * time.Millisecond)
		}
		w.Header().Set("Content-Type", "audio/wav")
		w.Header().Set("X-Sample-Rate", "24000")
		w.Header().Set("X-Audio-Duration-Ms", "950")
		w.Header().Set("X-Inference-Ms", "180")
		w.Header().Set("X-Inference-Device", "rocm-graph (RX 9070 XT)")
		_, _ = w.Write([]byte("RIFFFAKEWAVE"))
	})

	ln, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		fmt.Fprintf(os.Stderr, "helper listen failed: %v\n", err)
		os.Exit(2)
	}
	srv := &http.Server{Handler: mux}
	_ = srv.Serve(ln)
	os.Exit(0)
}

func TestSidecarSupervisorLifecycleInFlightIdleProtectionAndErrors(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()

	makeFactory := func(delayMS int) CommandFactory {
		return func(ctx context.Context, _ string, port int, token string) (*exec.Cmd, error) {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVoiceSidecarHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_VOICE_HELPER_PROCESS=1",
				fmt.Sprintf("VOICE_HELPER_PORT=%d", port),
				fmt.Sprintf("VOICE_HELPER_DELAY_MS=%d", delayMS),
				tokenEnvName+"="+token,
			)
			return cmd, nil
		}
	}

	// Idle timeout (120ms) is intentionally shorter than inference delay (320ms):
	// in-flight reference counting must prevent idle shutdown from killing active inference.
	sup := NewSidecarSupervisor(Config{
		BaseDir:        root,
		RuntimeDir:     filepath.Join(root, ".runtime"),
		CommandFactory: makeFactory(320),
		StartupTimeout: 5 * time.Second,
		IdleTimeout:    120 * time.Millisecond,
	}, logger)
	defer sup.Shutdown()

	ctx := context.Background()
	tr, err := sup.Transcribe(ctx, TranscribePayload{
		ModelDir: "/models/stt",
		AudioWAV: []byte("RIFF0000WAVE"),
		Filename: "test.wav",
		Language: "zh",
	})
	if err != nil {
		t.Fatalf("expected slow Transcribe protected from idle timer, got err=%v", err)
	}
	if tr.Text != "你好测试转写" || tr.Language != "zh" || tr.Device != "cpu" || tr.Emotion != "HAPPY" || len(tr.Events) != 1 || tr.Events[0] != "Laughter" {
		t.Fatalf("unexpected TranscribeOutcome: %+v", tr)
	}

	turnOut, err := sup.AnalyzeTurn(ctx, AnalyzeTurnPayload{
		ModelPath: "/.runtime/smart-turn/smart-turn-v3.2-cpu.onnx",
		AudioWAV:  []byte("RIFF0000WAVE"),
		Filename:  "turn.wav",
		Threshold: 0.5,
	})
	if err != nil || turnOut.Complete || turnOut.Probability != 0.18 || turnOut.Device != "cpu" {
		t.Fatalf("unexpected AnalyzeTurnOutcome: %+v err=%v", turnOut, err)
	}

	streamOut, err := sup.SynthesizeStream(ctx, SynthesizePayload{
		ModelDir:     "/models/tts",
		Text:         "首句流式播报",
		RefAudioPath: "/packs/demo/ref.wav",
		Language:     "zh",
		ChunkSize:    4,
	})
	if err != nil {
		t.Fatalf("SynthesizeStream failed: %v", err)
	}
	pcmBytes, err := io.ReadAll(streamOut.Body)
	_ = streamOut.Body.Close()
	_ = streamOut.Body.Close() // idempotent close must not double-decrement inFlight
	if err != nil || len(pcmBytes) != 4 || streamOut.SampleRate != 24000 || streamOut.SampleFormat != "s16le" {
		t.Fatalf("unexpected SynthesizeStream outcome: %+v bytes=%v err=%v", streamOut, pcmBytes, err)
	}

	syn, err := sup.Synthesize(ctx, SynthesizePayload{
		ModelDir:     "/models/tts",
		Text:         "夜深了",
		RefAudioPath: "/packs/demo/ref.wav",
		Language:     "zh",
	})
	if err != nil {
		t.Fatalf("expected slow Synthesize protected from idle timer, got err=%v", err)
	}
	if syn.SampleRate != 24000 || syn.AudioDurationMS != 950 || !strings.Contains(syn.Device, "rocm-graph") {
		t.Fatalf("unexpected SynthesizeOutcome: %+v", syn)
	}

	// Error response from sidecar must redact secrets.
	if _, err := sup.Synthesize(ctx, SynthesizePayload{ModelDir: "/models/tts", Text: "TRIGGER_500", RefAudioPath: "/packs/demo/ref.wav"}); err == nil || strings.Contains(err.Error(), "SUPERSECRET999") {
		t.Fatalf("expected sanitized 500 error without secret, got %v", err)
	}

	// Context cancellation during in-flight call must abort promptly.
	cancelCtx, cancel := context.WithTimeout(ctx, 60*time.Millisecond)
	defer cancel()
	if _, err := sup.Synthesize(cancelCtx, SynthesizePayload{ModelDir: "/models/tts", Text: "取消测试", RefAudioPath: "/packs/demo/ref.wav"}); err == nil {
		t.Fatalf("expected error on cancelled context")
	}

	// After all in-flight calls complete, idle timer must stop the sidecar cleanly.
	deadline := time.Now().Add(2 * time.Second)
	for sup.Status().State != "stopped" && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if st := sup.Status(); st.State != "stopped" {
		t.Fatalf("expected idle sidecar stopped after idleTimeout, got %+v", st)
	}
}

func TestSidecarSupervisorMissingVenvAndCleanShutdown(t *testing.T) {
	root := t.TempDir()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	sup := NewSidecarSupervisor(Config{
		BaseDir:        root,
		RuntimeDir:     filepath.Join(root, ".runtime"),
		StartupTimeout: 2 * time.Second,
	}, logger)
	defer sup.Shutdown()

	if _, _, err := sup.EnsureRunning(context.Background()); err != ErrSidecarNotFound {
		t.Fatalf("expected ErrSidecarNotFound when server.py missing, got %v", err)
	}

	scriptPath := filepath.Join(root, "sidecars", "voice", "server.py")
	if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
		t.Fatalf("mkdir sidecar dir: %v", err)
	}
	if err := os.WriteFile(scriptPath, []byte("# placeholder"), 0o644); err != nil {
		t.Fatalf("write server.py: %v", err)
	}
	if _, _, err := sup.EnsureRunning(context.Background()); err != ErrSidecarVenvNotReady {
		t.Fatalf("expected ErrSidecarVenvNotReady when role venv missing, got %v", err)
	}

	// Verify buildDefaultCommand injects --allowed-root flags from AllowedRootsProvider plus base models/packs.
	venvPy := filepath.Join(root, "sidecars", "voice", ".venv-tts", "Scripts", "python.exe")
	if runtime.GOOS != "windows" {
		venvPy = filepath.Join(root, "sidecars", "voice", ".venv-tts", "bin", "python")
	}
	if err := os.MkdirAll(filepath.Dir(venvPy), 0o755); err != nil {
		t.Fatalf("mkdir venv dir: %v", err)
	}
	if err := os.WriteFile(venvPy, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write stub python: %v", err)
	}
	customModels := filepath.Join(root, "custom-models")
	supRoots := NewSidecarSupervisor(Config{
		BaseDir:    root,
		RuntimeDir: filepath.Join(root, ".runtime"),
		AllowedRootsProvider: func() []string {
			return []string{customModels}
		},
	}, logger)
	defer supRoots.Shutdown()
	cmd, err := supRoots.buildDefaultCommand(context.Background(), "127.0.0.1", 19001, "tok-xyz")
	if err != nil {
		t.Fatalf("buildDefaultCommand failed: %v", err)
	}
	joinedArgs := strings.Join(cmd.Args, " ")
	smartTurnRoot := filepath.Join(root, ".runtime", "smart-turn")
	voiceCacheDir := filepath.Join(root, ".runtime", "voice-cache")
	if !strings.Contains(joinedArgs, "--allowed-root") || !strings.Contains(joinedArgs, customModels) || !strings.Contains(joinedArgs, smartTurnRoot) {
		t.Fatalf("expected --allowed-root with customModels and smart-turn in args, got %v", cmd.Args)
	}
	if !strings.Contains(joinedArgs, "--cache-dir "+voiceCacheDir) {
		t.Fatalf("expected --cache-dir %q in args, got %v", voiceCacheDir, cmd.Args)
	}
	for _, sub := range []string{"voice-cache", "pycache"} {
		if info, statErr := os.Stat(filepath.Join(root, ".runtime", sub)); statErr != nil || !info.IsDir() {
			t.Fatalf("expected runtime subdir %q created, err=%v", sub, statErr)
		}
	}

	// Custom CommandFactory returning a command that exits immediately must surface error cleanly and shutdown idempotently.
	sup2 := NewSidecarSupervisor(Config{
		BaseDir:        root,
		RuntimeDir:     filepath.Join(root, ".runtime"),
		StartupTimeout: 2 * time.Second,
		CommandFactory: func(ctx context.Context, _ string, _ int, _ string) (*exec.Cmd, error) {
			return exec.CommandContext(ctx, "nonexistent-binary-for-voice-test-12345"), nil
		},
	}, logger)
	if _, _, err := sup2.EnsureRunning(context.Background()); err == nil {
		t.Fatalf("expected error for nonexistent binary")
	}
	if st := sup2.Status(); st.State != "error" {
		t.Fatalf("expected error state after failed start, got %+v", st)
	}
	sup2.Shutdown()
	sup2.Shutdown()
}

func TestSidecarCallerCancelDoesNotKillBootingProcessAndSharesStartupAndWarmup(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()

	var spawns atomic.Int32
	factory := func(ctx context.Context, _ string, port int, token string) (*exec.Cmd, error) {
		spawns.Add(1)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVoiceSidecarHelperProcess$")
		cmd.Env = append(os.Environ(),
			"GO_WANT_VOICE_HELPER_PROCESS=1",
			fmt.Sprintf("VOICE_HELPER_PORT=%d", port),
			"VOICE_HELPER_BOOT_DELAY_MS=400",
			tokenEnvName+"="+token,
		)
		return cmd, nil
	}

	sup := NewSidecarSupervisor(Config{
		BaseDir:        root,
		RuntimeDir:     filepath.Join(root, ".runtime"),
		CommandFactory: factory,
		StartupTimeout: 5 * time.Second,
		IdleTimeout:    5 * time.Second,
	}, logger)
	defer sup.Shutdown()

	// Caller 1 starts the sidecar with a short 80ms timeout and cancels mid-boot;
	// Caller 2 joins concurrently and must inherit the exact same booting process without respawn.
	var (
		wg   sync.WaitGroup
		err1 error
		err2 error
		ep2  string
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		shortCtx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
		defer cancel()
		_, _, err1 = sup.EnsureRunning(shortCtx)
	}()
	go func() {
		defer wg.Done()
		time.Sleep(30 * time.Millisecond)
		var tok string
		ep2, tok, err2 = sup.EnsureRunning(context.Background())
		if err2 == nil && tok == "" {
			err2 = fmt.Errorf("empty token")
		}
	}()
	wg.Wait()

	if err1 == nil {
		t.Fatalf("expected short-timeout caller 1 to time out during 400ms boot")
	}
	if err2 != nil || ep2 == "" {
		t.Fatalf("expected concurrent caller 2 to succeed on shared boot, got ep=%q err=%v", ep2, err2)
	}
	if got := spawns.Load(); got != 1 {
		t.Fatalf("short caller cancel must NOT kill & respawn booting sidecar: spawns=%d, want 1", got)
	}

	// Subsequent Warmup reuses the already-running single process without respawning,
	// and caches identical warm payloads on the live process so reconnects skip redundant HTTP RPCs.
	warmPayload := WarmupPayload{
		TTSModelDir:   filepath.Join(root, "models", "tts"),
		RefAudioPath:  filepath.Join(root, "packs", "demo", "ref.wav"),
		STTModelDir:   filepath.Join(root, "models", "stt"),
		TurnModelPath: filepath.Join(root, ".runtime", "smart-turn", "model.onnx"),
	}
	warmOut, err := sup.Warmup(context.Background(), warmPayload)
	if err != nil {
		t.Fatalf("Warmup failed: %v", err)
	}
	if !warmOut.OK || warmOut.ElapsedMS != 1 || !warmOut.Warmed["tts"] || !warmOut.Warmed["clonePrompt"] || !warmOut.Warmed["stt"] || !warmOut.Warmed["turn"] {
		t.Fatalf("unexpected warmup outcome: %+v", warmOut)
	}
	warmCached, err := sup.Warmup(context.Background(), warmPayload)
	if err != nil || warmCached.ElapsedMS != 1 {
		t.Fatalf("expected second identical Warmup on live process to return cached outcome without HTTP hit, got %+v err=%v", warmCached, err)
	}
	// Changing payload invalidates cache and hits /warmup again.
	changedPayload := warmPayload
	changedPayload.RefText = "新参考台词"
	warmChanged, err := sup.Warmup(context.Background(), changedPayload)
	if err != nil || warmChanged.ElapsedMS != 2 {
		t.Fatalf("expected changed Warmup payload to hit sidecar again (hits=2), got %+v err=%v", warmChanged, err)
	}
	if got := spawns.Load(); got != 1 {
		t.Fatalf("Warmup must reuse running sidecar without respawn: spawns=%d, want 1", got)
	}
	// After Stop(), a fresh sidecar process re-runs /warmup cleanly.
	sup.Stop()
	warmAfterRestart, err := sup.Warmup(context.Background(), warmPayload)
	if err != nil || warmAfterRestart.ElapsedMS != 1 || spawns.Load() != 2 {
		t.Fatalf("expected Warmup after Stop() to re-warm new process, got out=%+v spawns=%d err=%v", warmAfterRestart, spawns.Load(), err)
	}
}

func TestSidecarStopAbortsInFlightBootImmediatelyWithoutDanglingState(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()

	var bootDelayMS atomic.Int32
	bootDelayMS.Store(5000)

	factory := func(ctx context.Context, _ string, port int, token string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVoiceSidecarHelperProcess$")
		cmd.Env = append(os.Environ(),
			"GO_WANT_VOICE_HELPER_PROCESS=1",
			fmt.Sprintf("VOICE_HELPER_PORT=%d", port),
			fmt.Sprintf("VOICE_HELPER_BOOT_DELAY_MS=%d", bootDelayMS.Load()),
			tokenEnvName+"="+token,
		)
		return cmd, nil
	}

	sup := NewSidecarSupervisor(Config{
		BaseDir:        root,
		RuntimeDir:     filepath.Join(root, ".runtime"),
		CommandFactory: factory,
		StartupTimeout: 10 * time.Second,
		IdleTimeout:    5 * time.Second,
	}, logger)
	defer sup.Shutdown()

	ensureErrCh := make(chan error, 1)
	go func() {
		_, _, err := sup.EnsureRunning(context.Background())
		ensureErrCh <- err
	}()

	// Wait until the supervisor transitions into "starting".
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if sup.Status().State == "starting" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if st := sup.Status(); st.State != "starting" {
		t.Fatalf("expected starting state before Stop(), got %+v", st)
	}

	// Stop() must abort the 5s boot immediately rather than blocking on opMu until StartupTimeout.
	t0 := time.Now()
	sup.Stop()
	stopElapsed := time.Since(t0)
	if stopElapsed > 2*time.Second {
		t.Fatalf("Stop() blocked too long (%v) during in-flight boot", stopElapsed)
	}
	if st := sup.Status(); st.State != "stopped" {
		t.Fatalf("expected stopped state after Stop() aborts boot, got %+v", st)
	}

	select {
	case err := <-ensureErrCh:
		if !errors.Is(err, ErrSidecarStopped) {
			t.Fatalf("expected EnsureRunning aborted by Stop() to return ErrSidecarStopped, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for EnsureRunning to unblock after Stop()")
	}

	// Supervisor remains reusable after Stop(): a fast subsequent boot succeeds, and canceled Warmup preserves context.Canceled.
	bootDelayMS.Store(0)
	if ep, tok, err := sup.EnsureRunning(context.Background()); err != nil || ep == "" || tok == "" {
		t.Fatalf("expected supervisor reusable after Stop(), got ep=%q err=%v", ep, err)
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := sup.Warmup(canceledCtx, WarmupPayload{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected Warmup on canceled ctx to preserve context.Canceled, got %v", err)
	}
}

func TestSidecarWarmupSnapshotLifecycleAndConcurrency(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()

	factory := func(ctx context.Context, _ string, port int, token string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVoiceSidecarHelperProcess$")
		cmd.Env = append(os.Environ(),
			"GO_WANT_VOICE_HELPER_PROCESS=1",
			fmt.Sprintf("VOICE_HELPER_PORT=%d", port),
			tokenEnvName+"="+token,
		)
		return cmd, nil
	}

	sup := NewSidecarSupervisor(Config{
		BaseDir:        root,
		RuntimeDir:     filepath.Join(root, ".runtime"),
		CommandFactory: factory,
		StartupTimeout: 5 * time.Second,
		IdleTimeout:    5 * time.Second,
	}, logger)
	defer sup.Shutdown()

	// 1. Before startup: stopped with no warmed items.
	before := sup.WarmupSnapshot()
	if before.State != "stopped" || len(before.Warmed) != 0 || before.TTSDevice != "" || before.Error != "" {
		t.Fatalf("unexpected initial WarmupSnapshot: %+v", before)
	}

	// 2. Ready before Warmup: state is ready, warmed map remains empty.
	if _, _, err := sup.EnsureRunning(context.Background()); err != nil {
		t.Fatalf("EnsureRunning failed: %v", err)
	}
	readyNoWarm := sup.WarmupSnapshot()
	if readyNoWarm.State != "ready" || len(readyNoWarm.Warmed) != 0 || readyNoWarm.TTSDevice != "" {
		t.Fatalf("expected ready snapshot without warmed map before Warmup, got %+v", readyNoWarm)
	}

	// 3. After Warmup: returns cloned warmed map and TTSDevice.
	if _, err := sup.Warmup(context.Background(), WarmupPayload{
		TTSModelDir: filepath.Join(root, "models", "tts"),
		STTModelDir: filepath.Join(root, "models", "stt"),
	}); err != nil {
		t.Fatalf("Warmup failed: %v", err)
	}
	warmed := sup.WarmupSnapshot()
	if warmed.State != "ready" || !warmed.Warmed["tts"] || !warmed.Warmed["stt"] || warmed.TTSDevice != "rocm-graph (RX 9070 XT)" {
		t.Fatalf("unexpected WarmupSnapshot after Warmup: %+v", warmed)
	}

	// Mutating the returned map must not corrupt internal supervisor state.
	warmed.Warmed["tts"] = false
	warmed.Warmed["injected"] = true
	warmedAgain := sup.WarmupSnapshot()
	if !warmedAgain.Warmed["tts"] || warmedAgain.Warmed["injected"] {
		t.Fatalf("WarmupSnapshot must return a defensive copy of Warmed map, got %+v", warmedAgain.Warmed)
	}

	// 4. Concurrent readers while Stop() executes must remain race-free.
	stopReaders := make(chan struct{})
	var readerWG sync.WaitGroup
	for range 4 {
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
					snap := sup.WarmupSnapshot()
					_ = snap.State
					for k := range snap.Warmed {
						_ = k
					}
				}
			}
		}()
	}
	sup.Stop()
	close(stopReaders)
	readerWG.Wait()

	afterStop := sup.WarmupSnapshot()
	if afterStop.State != "stopped" || len(afterStop.Warmed) != 0 || afterStop.TTSDevice != "" || afterStop.Error != "" {
		t.Fatalf("expected cleared WarmupSnapshot after Stop(), got %+v", afterStop)
	}

	// 5. Startup error state must sanitize secret tokens in WarmupSnapshot().Error.
	errSup := NewSidecarSupervisor(Config{
		BaseDir:    root,
		RuntimeDir: filepath.Join(root, ".runtime"),
		CommandFactory: func(context.Context, string, int, string) (*exec.Cmd, error) {
			return nil, errors.New("boot failed Authorization: Bearer sk-voice-secret-999")
		},
		StartupTimeout: time.Second,
	}, logger)
	defer errSup.Shutdown()

	if _, _, err := errSup.EnsureRunning(context.Background()); err == nil {
		t.Fatalf("expected EnsureRunning failure from failing CommandFactory")
	}
	errSnap := errSup.WarmupSnapshot()
	if errSnap.State != "error" || errSnap.Error != "本地语音服务启动失败，请检查本地语音环境或稍后重试" || strings.Contains(errSnap.Error, "sk-voice-secret-999") {
		t.Fatalf("expected friendly sanitized error snapshot, got %+v", errSnap)
	}
}

func TestSidecarStopHoldsStoppingDuringTeardownAndCleanlyStops(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()

	// 1. Stopping while an EnsureRunning boot is in progress holds "stopping" until boot cancellation finishes,
	// and never overwrites state with "error".
	bootEntered := make(chan struct{})
	bootRelease := make(chan struct{})
	var bootOnce sync.Once

	sup := NewSidecarSupervisor(Config{
		BaseDir:    root,
		RuntimeDir: filepath.Join(root, ".runtime"),
		CommandFactory: func(ctx context.Context, _ string, port int, token string) (*exec.Cmd, error) {
			bootOnce.Do(func() { close(bootEntered) })
			<-bootRelease
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVoiceSidecarHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_VOICE_HELPER_PROCESS=1",
				fmt.Sprintf("VOICE_HELPER_PORT=%d", port),
				tokenEnvName+"="+token,
			)
			return cmd, nil
		},
		StartupTimeout: 5 * time.Second,
		IdleTimeout:    5 * time.Second,
	}, logger)
	defer sup.Shutdown()

	ensureDone := make(chan error, 1)
	go func() {
		_, _, err := sup.EnsureRunning(context.Background())
		ensureDone <- err
	}()
	select {
	case <-bootEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for EnsureRunning to enter CommandFactory")
	}

	stopDone := make(chan struct{})
	go func() {
		sup.Stop()
		close(stopDone)
	}()

	deadline := time.Now().Add(2 * time.Second)
	sawStopping := false
	for time.Now().Before(deadline) {
		if sup.Status().State == "stopping" && sup.WarmupSnapshot().State == "stopping" {
			sawStopping = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !sawStopping {
		t.Fatalf("expected sidecar Status and WarmupSnapshot to report stopping while Stop waits, got status=%+v snap=%+v", sup.Status(), sup.WarmupSnapshot())
	}

	close(bootRelease)
	select {
	case <-stopDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Stop() to finish after boot cancellation")
	}
	select {
	case err := <-ensureDone:
		if !errors.Is(err, ErrSidecarStopped) {
			t.Fatalf("expected ErrSidecarStopped from interrupted EnsureRunning, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for EnsureRunning to exit")
	}

	afterStop := sup.WarmupSnapshot()
	if afterStop.State != "stopped" || afterStop.Error != "" {
		t.Fatalf("expected clean stopped state without error after Stop(), got %+v", afterStop)
	}

	// 2. Stopping a live ready subprocess also transitions cleanly to stopped (exit watcher must not overwrite to error).
	liveSup := NewSidecarSupervisor(Config{
		BaseDir:    root,
		RuntimeDir: filepath.Join(root, ".runtime"),
		CommandFactory: func(ctx context.Context, _ string, port int, token string) (*exec.Cmd, error) {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVoiceSidecarHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_VOICE_HELPER_PROCESS=1",
				fmt.Sprintf("VOICE_HELPER_PORT=%d", port),
				tokenEnvName+"="+token,
			)
			return cmd, nil
		},
		StartupTimeout: 5 * time.Second,
		IdleTimeout:    5 * time.Second,
	}, logger)
	defer liveSup.Shutdown()

	if _, _, err := liveSup.EnsureRunning(context.Background()); err != nil {
		t.Fatalf("live EnsureRunning failed: %v", err)
	}
	liveSup.Stop()
	// Give exit watcher a brief window to settle if any race existed; state must remain cleanly stopped.
	time.Sleep(30 * time.Millisecond)
	liveAfter := liveSup.WarmupSnapshot()
	if liveAfter.State != "stopped" || liveAfter.Error != "" {
		t.Fatalf("exit watcher must not overwrite intentional Stop() with error, got %+v", liveAfter)
	}
}

func TestSidecarInterruptTTSCancelsStreamMaps499AndNeverSpawnsStoppedSidecar(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	var spawns atomic.Int32

	sup := NewSidecarSupervisor(Config{
		BaseDir:    root,
		RuntimeDir: filepath.Join(root, ".runtime"),
		CommandFactory: func(ctx context.Context, _ string, port int, token string) (*exec.Cmd, error) {
			spawns.Add(1)
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVoiceSidecarHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_VOICE_HELPER_PROCESS=1",
				fmt.Sprintf("VOICE_HELPER_PORT=%d", port),
				tokenEnvName+"="+token,
			)
			return cmd, nil
		},
		StartupTimeout: 5 * time.Second,
		IdleTimeout:    5 * time.Second,
	}, logger)
	defer sup.Shutdown()

	// 1. InterruptTTS on a stopped sidecar must return false, nil without spawning a subprocess.
	interrupted, err := sup.InterruptTTS(context.Background())
	if err != nil || interrupted || spawns.Load() != 0 {
		t.Fatalf("InterruptTTS on stopped sidecar must be a zero-spawn no-op: interrupted=%v err=%v spawns=%d", interrupted, err, spawns.Load())
	}

	// 2. Start sidecar and verify HTTP 499 maps to ErrTTSInterrupted for both Synthesize and SynthesizeStream.
	if _, _, err := sup.EnsureRunning(context.Background()); err != nil {
		t.Fatalf("EnsureRunning: %v", err)
	}
	if _, err := sup.Synthesize(context.Background(), SynthesizePayload{
		ModelDir:     "/models/tts",
		Text:         "TRIGGER_499",
		RefAudioPath: "/packs/demo/ref.wav",
	}); !errors.Is(err, ErrTTSInterrupted) {
		t.Fatalf("expected ErrTTSInterrupted for 499 Synthesize, got %v", err)
	}
	if _, err := sup.SynthesizeStream(context.Background(), SynthesizePayload{
		ModelDir:     "/models/tts",
		Text:         "TRIGGER_499",
		RefAudioPath: "/packs/demo/ref.wav",
	}); !errors.Is(err, ErrTTSInterrupted) {
		t.Fatalf("expected ErrTTSInterrupted for 499 SynthesizeStream, got %v", err)
	}

	// 3. Active HOLD_STREAM is aborted promptly by InterruptTTS which signals POST /tts/interrupt.
	streamOut, err := sup.SynthesizeStream(context.Background(), SynthesizePayload{
		ModelDir:     "/models/tts",
		Text:         "HOLD_STREAM",
		RefAudioPath: "/packs/demo/ref.wav",
	})
	if err != nil {
		t.Fatalf("SynthesizeStream HOLD_STREAM: %v", err)
	}
	firstChunk := make([]byte, 2)
	if _, err := io.ReadFull(streamOut.Body, firstChunk); err != nil {
		_ = streamOut.Body.Close()
		t.Fatalf("read initial stream bytes: %v", err)
	}

	readDone := make(chan error, 1)
	go func() {
		_, rErr := io.ReadAll(streamOut.Body)
		_ = streamOut.Body.Close()
		readDone <- rErr
	}()

	hit, err := sup.InterruptTTS(context.Background())
	if err != nil || !hit {
		t.Fatalf("expected InterruptTTS to report interrupted=true on running sidecar, got hit=%v err=%v", hit, err)
	}
	select {
	case <-readDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for active stream body to terminate after InterruptTTS")
	}
}

func TestSidecarCustomVoiceSpeakerPassthroughAndWarmupCacheKey(t *testing.T) {
	// 1. Verify JSON omitempty omits empty refAudioPath/refText and marshals speaker/ttsSpeaker.
	synBytes, err := json.Marshal(SynthesizePayload{
		ModelDir: "/models/tts/muxiaokui",
		Text:     "你好",
		Language: "zh",
		Speaker:  "muxiaokui_lively",
	})
	if err != nil {
		t.Fatalf("marshal SynthesizePayload: %v", err)
	}
	synJSON := string(synBytes)
	if strings.Contains(synJSON, "refAudioPath") || strings.Contains(synJSON, "refText") {
		t.Fatalf("expected empty refAudioPath/refText omitted in JSON, got %s", synJSON)
	}
	if !strings.Contains(synJSON, `"speaker":"muxiaokui_lively"`) {
		t.Fatalf("expected speaker marshaled in JSON, got %s", synJSON)
	}

	warmBytes, err := json.Marshal(WarmupPayload{
		TTSModelDir: "/models/tts/muxiaokui",
		TTSSpeaker:  "muxiaokui_calm",
	})
	if err != nil {
		t.Fatalf("marshal WarmupPayload: %v", err)
	}
	if !strings.Contains(string(warmBytes), `"ttsSpeaker":"muxiaokui_calm"`) {
		t.Fatalf("expected ttsSpeaker marshaled in JSON, got %s", string(warmBytes))
	}

	// 2. End-to-end helper subprocess verifies Speaker passthrough without RefAudioPath
	// and TTSSpeaker participation in Warmup cache key.
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()
	sup := NewSidecarSupervisor(Config{
		BaseDir:    root,
		RuntimeDir: filepath.Join(root, ".runtime"),
		CommandFactory: func(ctx context.Context, _ string, port int, token string) (*exec.Cmd, error) {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVoiceSidecarHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_VOICE_HELPER_PROCESS=1",
				fmt.Sprintf("VOICE_HELPER_PORT=%d", port),
				tokenEnvName+"="+token,
			)
			return cmd, nil
		},
		StartupTimeout: 5 * time.Second,
		IdleTimeout:    5 * time.Second,
	}, logger)
	defer sup.Shutdown()

	ctx := context.Background()
	syn, err := sup.Synthesize(ctx, SynthesizePayload{
		ModelDir: "/models/tts/muxiaokui",
		Text:     "ECHO_SPEAKER",
		Language: "zh",
		Speaker:  "muxiaokui_lively",
	})
	if err != nil {
		t.Fatalf("custom_voice Synthesize failed: %v", err)
	}
	if syn.Device != "speaker=muxiaokui_lively|ref=" {
		t.Fatalf("expected speaker forwarded without refAudioPath, got device=%q", syn.Device)
	}

	streamOut, err := sup.SynthesizeStream(ctx, SynthesizePayload{
		ModelDir: "/models/tts/muxiaokui",
		Text:     "ECHO_SPEAKER",
		Language: "zh",
		Speaker:  "muxiaokui_calm",
	})
	if err != nil {
		t.Fatalf("custom_voice SynthesizeStream failed: %v", err)
	}
	_, _ = io.ReadAll(streamOut.Body)
	_ = streamOut.Body.Close()
	if streamOut.Device != "speaker=muxiaokui_calm|ref=" {
		t.Fatalf("expected stream speaker forwarded without refAudioPath, got device=%q", streamOut.Device)
	}

	w1, err := sup.Warmup(ctx, WarmupPayload{
		TTSModelDir: "/models/tts/muxiaokui",
		TTSSpeaker:  "muxiaokui_calm",
	})
	if err != nil || !w1.OK || w1.ElapsedMS != 1 || !w1.Warmed["customVoice"] {
		t.Fatalf("unexpected first custom_voice warmup: %+v err=%v", w1, err)
	}
	// Changing TTSSpeaker must invalidate cache key and issue a second /warmup RPC.
	w2, err := sup.Warmup(ctx, WarmupPayload{
		TTSModelDir: "/models/tts/muxiaokui",
		TTSSpeaker:  "muxiaokui_lively",
	})
	if err != nil || !w2.OK || w2.ElapsedMS != 2 || !w2.Warmed["customVoice"] {
		t.Fatalf("expected changed TTSSpeaker to bypass warmup cache (hits=2), got %+v err=%v", w2, err)
	}
}

type lockedLogBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *lockedLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestSidecarSupervisorLogWriterCapturesStdoutStderrAndPreservesCrashTail(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()

	// 1. Healthy subprocess stdout & stderr both flow into injected LogWriter.
	logBuf := &lockedLogBuffer{}
	sup := NewSidecarSupervisor(Config{
		BaseDir:    root,
		RuntimeDir: filepath.Join(root, ".runtime"),
		LogWriter:  logBuf,
		CommandFactory: func(ctx context.Context, _ string, port int, token string) (*exec.Cmd, error) {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVoiceSidecarHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_VOICE_HELPER_PROCESS=1",
				fmt.Sprintf("VOICE_HELPER_PORT=%d", port),
				"VOICE_HELPER_STDOUT_MSG=sidecar-stdout-boot-marker",
				"VOICE_HELPER_STDERR_MSG=sidecar-stderr-boot-marker",
				tokenEnvName+"="+token,
			)
			return cmd, nil
		},
		StartupTimeout: 5 * time.Second,
		IdleTimeout:    5 * time.Second,
	}, logger)
	defer sup.Shutdown()

	if _, _, err := sup.EnsureRunning(context.Background()); err != nil {
		t.Fatalf("EnsureRunning with LogWriter failed: %v", err)
	}
	sup.Stop()

	captured := logBuf.String()
	for _, want := range []string{"sidecar-stdout-boot-marker", "sidecar-stderr-boot-marker"} {
		if !strings.Contains(captured, want) {
			t.Fatalf("expected LogWriter to capture %q, got %q", want, captured)
		}
	}

	// 2. Crashing subprocess must still preserve stderrTail crash summary while teeing to LogWriter.
	crashBuf := &lockedLogBuffer{}
	crashSup := NewSidecarSupervisor(Config{
		BaseDir:    root,
		RuntimeDir: filepath.Join(root, ".runtime"),
		LogWriter:  crashBuf,
		CommandFactory: func(ctx context.Context, _ string, port int, token string) (*exec.Cmd, error) {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVoiceSidecarHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_VOICE_HELPER_PROCESS=1",
				fmt.Sprintf("VOICE_HELPER_PORT=%d", port),
				"VOICE_HELPER_STDOUT_MSG=crash-stdout-line",
				"VOICE_HELPER_STDERR_MSG=fatal-sidecar-oom-marker",
				"VOICE_HELPER_CRASH_AFTER_LOG=1",
				tokenEnvName+"="+token,
			)
			return cmd, nil
		},
		StartupTimeout: 5 * time.Second,
	}, logger)
	defer crashSup.Shutdown()

	_, _, err := crashSup.EnsureRunning(context.Background())
	if err == nil {
		t.Fatalf("expected EnsureRunning to fail for crashing subprocess")
	}
	if !strings.Contains(err.Error(), "fatal-sidecar-oom-marker") {
		t.Fatalf("expected stderrTail crash summary preserved in error, got %v", err)
	}
	crashCaptured := crashBuf.String()
	for _, want := range []string{"crash-stdout-line", "fatal-sidecar-oom-marker"} {
		if !strings.Contains(crashCaptured, want) {
			t.Fatalf("expected crash LogWriter to capture %q, got %q", want, crashCaptured)
		}
	}

	// 3. Always-failing LogWriter must NOT deadlock os/exec pipe draining or break stderrTail crash summary.
	failSup := NewSidecarSupervisor(Config{
		BaseDir:    root,
		RuntimeDir: filepath.Join(root, ".runtime"),
		LogWriter:  alwaysFailWriter{},
		CommandFactory: func(ctx context.Context, _ string, port int, token string) (*exec.Cmd, error) {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVoiceSidecarHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_VOICE_HELPER_PROCESS=1",
				fmt.Sprintf("VOICE_HELPER_PORT=%d", port),
				"VOICE_HELPER_FLOOD_AND_CRASH=1",
				tokenEnvName+"="+token,
			)
			return cmd, nil
		},
		StartupTimeout: 5 * time.Second,
	}, logger)
	defer failSup.Shutdown()

	start := time.Now()
	_, _, failErr := failSup.EnsureRunning(context.Background())
	if failErr == nil {
		t.Fatalf("expected EnsureRunning to fail on flooded crash subprocess")
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("failing LogWriter stalled subprocess pipe draining for %v", elapsed)
	}
	if !strings.Contains(failErr.Error(), "fatal-crash-after-failing-logwriter") {
		t.Fatalf("expected stderrTail crash summary preserved despite failing LogWriter, got %v", failErr)
	}

	// 4. Interleaved half-lines across stdout and stderr must stay isolated per stream and flush trailing partial lines.
	splitBuf := &lockedLogBuffer{}
	splitSup := NewSidecarSupervisor(Config{
		BaseDir:    root,
		RuntimeDir: filepath.Join(root, ".runtime"),
		LogWriter:  splitBuf,
		CommandFactory: func(ctx context.Context, _ string, port int, token string) (*exec.Cmd, error) {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVoiceSidecarHelperProcess$")
			cmd.Env = append(os.Environ(),
				"GO_WANT_VOICE_HELPER_PROCESS=1",
				fmt.Sprintf("VOICE_HELPER_PORT=%d", port),
				"VOICE_HELPER_SPLIT_STREAMS=1",
				tokenEnvName+"="+token,
			)
			return cmd, nil
		},
		StartupTimeout: 5 * time.Second,
	}, logger)
	defer splitSup.Shutdown()

	_, _, _ = splitSup.EnsureRunning(context.Background())
	lines := strings.Split(strings.TrimSpace(splitBuf.String()), "\n")
	lineSet := make(map[string]bool, len(lines))
	for _, l := range lines {
		lineSet[strings.TrimRight(l, "\r")] = true
	}
	for _, want := range []string{
		"STDOUT_HALF_A_STDOUT_HALF_B",
		"STDERR_HALF_X_STDERR_HALF_Y",
		"STDOUT_NO_NL_TAIL",
		"STDERR_NO_NL_TAIL",
	} {
		if !lineSet[want] {
			t.Fatalf("expected un-glued line %q in split stream output, got lines=%q", want, lines)
		}
	}
}

type alwaysFailWriter struct{}

func (alwaysFailWriter) Write([]byte) (int, error) {
	return 0, errors.New("simulated disk full")
}

func TestSidecarRoleFlagOnStateChangeAndArmIdleStop(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	root := t.TempDir()

	// 1. Default command builder propagates --role cpu/tts and picks the matching role venv.
	for _, venvName := range []string{".venv-stt", ".venv-tts"} {
		fakeVenvPython := filepath.Join(root, "sidecars", "voice", venvName, "Scripts", "python.exe")
		if err := os.MkdirAll(filepath.Dir(fakeVenvPython), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fakeVenvPython, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "sidecars", "voice", "server.py"), []byte("# stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		cfgRole  string
		wantRole string
	}{
		{"cpu", "cpu"},
		{"tts", "tts"},
		{"invalid", "all"},
	} {
		s := NewSidecarSupervisor(Config{
			BaseDir:    root,
			RuntimeDir: filepath.Join(root, ".runtime"),
			Role:       tc.cfgRole,
		}, logger)
		cmd, err := s.buildDefaultCommand(context.Background(), "127.0.0.1", 19100, "tok-role")
		if err != nil {
			t.Fatalf("role %q buildDefaultCommand: %v", tc.cfgRole, err)
		}
		joined := strings.Join(cmd.Args, " ")
		if !strings.Contains(joined, "--role "+tc.wantRole) {
			t.Fatalf("role %q expected --role %s in args, got %v", tc.cfgRole, tc.wantRole, cmd.Args)
		}
		wantVenv := ".venv-tts"
		if tc.wantRole == "cpu" {
			wantVenv = ".venv-stt"
		}
		if !strings.Contains(cmd.Path, wantVenv) {
			t.Fatalf("role %q expected interpreter under %s, got %s", tc.cfgRole, wantVenv, cmd.Path)
		}
		s.Shutdown()
	}

	// 1b. Isolated .runtime/voice-venvs/ must take precedence over legacy sidecars/voice/.venv-*
	// for both cmd.Path and the injected PATH environment variable.
	isolatedSttDir := filepath.Join(root, ".runtime", "voice-venvs", ".venv-stt")
	isolatedSttPy := filepath.Join(isolatedSttDir, "Scripts", "python.exe")
	if err := os.MkdirAll(filepath.Dir(isolatedSttPy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(isolatedSttPy, []byte("isolated-stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	isoSup := NewSidecarSupervisor(Config{
		BaseDir:    root,
		RuntimeDir: filepath.Join(root, ".runtime"),
		Role:       "cpu",
	}, logger)
	isoCmd, err := isoSup.buildDefaultCommand(context.Background(), "127.0.0.1", 19101, "tok-iso")
	if err != nil {
		t.Fatalf("isolated buildDefaultCommand: %v", err)
	}
	if isoCmd.Path != isolatedSttPy {
		t.Fatalf("expected isolated interpreter %q, got %q", isolatedSttPy, isoCmd.Path)
	}
	if !strings.Contains(strings.Join(isoCmd.Env, "\n"), filepath.Join(isolatedSttDir, "Scripts")) {
		t.Fatalf("expected isolated Scripts dir in cmd.Env PATH, got %v", isoCmd.Env)
	}
	isoSup.Shutdown()

	// 2. SetOnStateChange emits live state transitions and ArmIdleStop releases idle process early;
	// ClearIdleStopOverride cancels a pending short override.
	factory := func(ctx context.Context, _ string, port int, token string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestVoiceSidecarHelperProcess$")
		cmd.Env = append(os.Environ(),
			"GO_WANT_VOICE_HELPER_PROCESS=1",
			fmt.Sprintf("VOICE_HELPER_PORT=%d", port),
			tokenEnvName+"="+token,
		)
		return cmd, nil
	}

	sup := NewSidecarSupervisor(Config{
		BaseDir:        root,
		RuntimeDir:     filepath.Join(root, ".runtime"),
		Role:           "tts",
		CommandFactory: factory,
		StartupTimeout: 5 * time.Second,
		IdleTimeout:    30 * time.Second,
	}, logger)
	defer sup.Shutdown()

	var (
		cbMu   sync.Mutex
		states []string
	)
	sup.SetOnStateChange(func() {
		st := sup.Status().State
		cbMu.Lock()
		states = append(states, st)
		cbMu.Unlock()
	})

	if _, _, err := sup.EnsureRunning(context.Background()); err != nil {
		t.Fatalf("EnsureRunning failed: %v", err)
	}

	// Arm a short idle stop then cancel it immediately: process must stay ready past the old deadline.
	sup.ArmIdleStop(120 * time.Millisecond)
	sup.ClearIdleStopOverride()
	time.Sleep(220 * time.Millisecond)
	if st := sup.Status(); st.State != "ready" {
		t.Fatalf("ClearIdleStopOverride must prevent early idle stop, got %+v", st)
	}

	// Now arm a real 120ms idle override: process must automatically stop without waiting 30s IdleTimeout.
	sup.ArmIdleStop(120 * time.Millisecond)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sup.Status().State == "stopped" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st := sup.Status(); st.State != "stopped" {
		t.Fatalf("expected ArmIdleStop(120ms) to stop idle sidecar, got %+v", st)
	}

	cbMu.Lock()
	gotStates := append([]string(nil), states...)
	cbMu.Unlock()
	hasState := func(want string) bool {
		for _, s := range gotStates {
			if s == want {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"starting", "ready", "stopping", "stopped"} {
		if !hasState(want) {
			t.Fatalf("expected SetOnStateChange to observe %q, got sequence=%v", want, gotStates)
		}
	}
}
