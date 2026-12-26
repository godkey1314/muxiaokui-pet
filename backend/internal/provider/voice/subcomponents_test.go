package voice

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTTSCancelRegistryConcurrencyIdempotencyAndUnlockedCallback(t *testing.T) {
	reg := newTTSCancelRegistry()

	if id := reg.Register(nil); id != 0 {
		t.Fatalf("Register(nil) = %d, want 0", id)
	}
	reg.Unregister(0)

	var keptCalls atomic.Int32
	var removedCalls atomic.Int32
	idKeep := reg.Register(func() { keptCalls.Add(1) })
	idRemove := reg.Register(func() { removedCalls.Add(1) })
	if idKeep == 0 || idRemove == 0 || idKeep == idRemove {
		t.Fatalf("expected distinct non-zero registration IDs, got %d and %d", idKeep, idRemove)
	}
	reg.Unregister(idRemove)

	if n := reg.CancelAll(); n != 1 {
		t.Fatalf("first CancelAll() = %d, want 1", n)
	}
	if keptCalls.Load() != 1 || removedCalls.Load() != 0 {
		t.Fatalf("unexpected callback counts: kept=%d removed=%d", keptCalls.Load(), removedCalls.Load())
	}
	if n := reg.CancelAll(); n != 0 {
		t.Fatalf("second idempotent CancelAll() = %d, want 0", n)
	}
	if keptCalls.Load() != 1 {
		t.Fatalf("canceled callback must not fire twice, got %d", keptCalls.Load())
	}

	// Callback invoked by CancelAll must execute strictly outside reg.mu so re-entrant
	// Register/Unregister/CancelAll calls never deadlock.
	reenterDone := make(chan struct{})
	reg.Register(func() {
		reID := reg.Register(func() {})
		reg.Unregister(reID)
		_ = reg.CancelAll()
		close(reenterDone)
	})

	cancelReturned := make(chan int, 1)
	go func() {
		cancelReturned <- reg.CancelAll()
	}()
	select {
	case <-reenterDone:
	case <-time.After(2 * time.Second):
		t.Fatal("CancelAll deadlocked on re-entrant callback; callback must execute outside mutex")
	}
	select {
	case n := <-cancelReturned:
		if n != 1 {
			t.Fatalf("re-entrant CancelAll() = %d, want 1", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for CancelAll to return")
	}

	// Concurrent Register/Unregister/CancelAll stress test.
	var wg sync.WaitGroup
	var totalRegistered atomic.Int64
	var totalCanceled atomic.Int64
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 64 {
				var fired atomic.Int32
				id := reg.Register(func() {
					if fired.Add(1) == 1 {
						totalCanceled.Add(1)
					}
				})
				totalRegistered.Add(1)
				if i%3 == 0 {
					reg.Unregister(id)
				}
				if i%7 == 0 {
					reg.CancelAll()
				}
			}
		}()
	}
	wg.Wait()
	reg.CancelAll()
	if totalRegistered.Load() != 8*64 {
		t.Fatalf("unexpected totalRegistered=%d", totalRegistered.Load())
	}
	if totalCanceled.Load() > totalRegistered.Load() {
		t.Fatalf("totalCanceled=%d exceeded totalRegistered=%d", totalCanceled.Load(), totalRegistered.Load())
	}
}

func TestWarmupCacheLookupDeepCopyAndCrossGenerationInvalidation(t *testing.T) {
	cache := newWarmupCache()

	if _, ok := cache.Lookup(0, "k1"); ok {
		t.Fatal("Lookup(0, ...) must miss")
	}
	if _, _, ok := cache.SnapshotForProc(0); ok {
		t.Fatal("SnapshotForProc(0) must miss")
	}
	if cache.Store(0, "k1", WarmupOutcome{OK: true}) {
		t.Fatal("Store(0, ...) must be rejected")
	}

	in := WarmupOutcome{
		OK:        true,
		ElapsedMS: 120,
		Warmed:    map[string]bool{"tts": true, "stt": true},
		Errors:    map[string]string{},
		TTSDevice: "rocm-graph",
	}
	if !cache.Store(1, "key-v1", in) {
		t.Fatal("Store(1, key-v1) expected true")
	}
	// Mutating caller's original maps must not corrupt stored cache.
	in.Warmed["tts"] = false
	in.Warmed["mutated"] = true

	if _, ok := cache.Lookup(1, "wrong-key"); ok {
		t.Fatal("Lookup with mismatched key must miss")
	}
	if _, ok := cache.Lookup(2, "key-v1"); ok {
		t.Fatal("Lookup with mismatched procID must miss")
	}
	got, ok := cache.Lookup(1, "key-v1")
	if !ok || !got.OK || !got.Warmed["tts"] || got.Warmed["mutated"] || got.TTSDevice != "rocm-graph" {
		t.Fatalf("unexpected Lookup outcome: %+v ok=%v", got, ok)
	}
	// Mutating returned Lookup map must not corrupt stored cache.
	got.Warmed["tts"] = false
	got.Warmed["injected"] = true

	warmedSnap, device, ok := cache.SnapshotForProc(1)
	if !ok || !warmedSnap["tts"] || warmedSnap["injected"] || device != "rocm-graph" {
		t.Fatalf("unexpected SnapshotForProc(1): warmed=%+v device=%q ok=%v", warmedSnap, device, ok)
	}
	warmedSnap["tts"] = false
	warmedSnap["snapInjected"] = true

	warmedSnap2, _, ok := cache.SnapshotForProc(1)
	if !ok || !warmedSnap2["tts"] || warmedSnap2["snapInjected"] {
		t.Fatalf("SnapshotForProc must return defensive map copy, got %+v", warmedSnap2)
	}
	if _, _, ok := cache.SnapshotForProc(2); ok {
		t.Fatal("SnapshotForProc for mismatched procID must miss")
	}

	// Cross-generation invalidation: Reset(1) clears proc 1 and permanently rejects late Store(1).
	cache.Reset(1)
	if _, ok := cache.Lookup(1, "key-v1"); ok {
		t.Fatal("Lookup(1) must miss after Reset(1)")
	}
	if _, _, ok := cache.SnapshotForProc(1); ok {
		t.Fatal("SnapshotForProc(1) must miss after Reset(1)")
	}
	if cache.Store(1, "key-v1", WarmupOutcome{OK: true, Warmed: map[string]bool{"tts": true}}) {
		t.Fatal("late Store(1) after Reset(1) must be rejected")
	}

	// Newer generation procID=2 succeeds and survives a stale out-of-order Reset(1).
	if !cache.Store(2, "key-v2", WarmupOutcome{OK: true, Warmed: map[string]bool{"tts": true}, TTSDevice: "cuda"}) {
		t.Fatal("Store(2) after Reset(1) expected true")
	}
	cache.Reset(1)
	got2, ok := cache.Lookup(2, "key-v2")
	if !ok || !got2.Warmed["tts"] || got2.TTSDevice != "cuda" {
		t.Fatalf("stale Reset(1) must not evict newer procID=2 entry, got %+v ok=%v", got2, ok)
	}
	cache.Reset(2)
	if cache.Store(2, "key-v2", WarmupOutcome{OK: true}) {
		t.Fatal("Store(2) after Reset(2) must be rejected")
	}

	// Concurrent readers, writers, and resets across generations.
	var wg sync.WaitGroup
	for g := range 6 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 100 {
				proc := uint64(3 + i)
				cache.Store(proc, "k", WarmupOutcome{
					OK:        true,
					Warmed:    map[string]bool{"tts": true},
					TTSDevice: "cpu",
				})
				if out, hit := cache.Lookup(proc, "k"); hit {
					out.Warmed["scratch"] = true
				}
				if snap, _, hit := cache.SnapshotForProc(proc); hit {
					snap["scratch"] = true
				}
				if worker == 0 && i%5 == 0 {
					cache.Reset(proc)
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestSidecarHTTPClientRealServerResponsesErrorsRedactionAndHealth(t *testing.T) {
	const expectedToken = "secret-loopback-token-42"

	var healthStatus atomic.Int32
	healthStatus.Store(http.StatusOK)

	var interruptMode atomic.Int32 // 0=true, 1=false, 2=500
	holdEntered := make(chan struct{}, 2)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(int(healthStatus.Load()))
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+expectedToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"detail":"bad auth Bearer sk-leak-auth-999"}`))
			return
		}

		switch r.URL.Path {
		case "/tts/interrupt":
			switch interruptMode.Load() {
			case 0:
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":true,"interrupted":true}`))
			case 1:
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":true,"interrupted":false}`))
			default:
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"detail":"interrupt fail api_key=TOPSECRET_INT_123"}`))
			}
		case "/tts/synthesize":
			var p SynthesizePayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			switch p.Text {
			case "OK_CUSTOM":
				w.Header().Set("X-Sample-Rate", "24000")
				w.Header().Set("X-Audio-Duration-Ms", "880")
				w.Header().Set("X-Inference-Ms", "130")
				w.Header().Set("X-Inference-Device", "rocm-graph")
				_, _ = w.Write([]byte("RIFFWAVDATA"))
			case "OK_DEFAULT_DEVICE":
				w.Header().Set("X-Sample-Rate", "22050")
				_, _ = w.Write([]byte("RIFFWAV2"))
			case "ERR_499":
				w.WriteHeader(499)
				_, _ = w.Write([]byte(`{"detail":"cancelled"}`))
			case "ERR_500":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"detail":"synth boom api_key=SECRET_SYNTH_888 Authorization: Bearer sk-secret-xyz"}`))
			case "HOLD_FOREVER":
				select {
				case holdEntered <- struct{}{}:
				default:
				}
				<-r.Context().Done()
			}
		case "/tts/stream":
			var p SynthesizePayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			switch p.Text {
			case "OK_DEFAULTS":
				_, _ = w.Write([]byte{0x01, 0x02, 0x03, 0x04})
			case "ERR_499":
				w.WriteHeader(499)
				_, _ = w.Write([]byte(`{"detail":"stream interrupted"}`))
			case "ERR_500":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"detail":"stream boom token=SECRET_STREAM_777"}`))
			}
		case "/stt/transcribe":
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.FormValue("model_dir") == "TRIGGER_500" {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"detail":"stt boom api_key=SECRET_STT_666"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(TranscribeOutcome{
				Text:     "转写内容",
				Language: r.FormValue("language"),
				Device:   "cpu",
			})
		case "/turn/analyze":
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.FormValue("model_path") == "TRIGGER_500" {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"detail":"turn boom token=SECRET_TURN_555"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(AnalyzeTurnOutcome{
				Complete:    r.FormValue("threshold") == "0.650",
				Probability: 0.72,
				Threshold:   0.65,
				Device:      "cpu",
			})
		case "/warmup":
			raw, _ := io.ReadAll(r.Body)
			if strings.Contains(string(raw), "TRIGGER_500") {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"detail":"warmup fail Bearer sk-warmup-secret-444"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(WarmupOutcome{
				OK:        true,
				ElapsedMS: 55,
				Warmed:    map[string]bool{"tts": true},
				TTSDevice: "rocm-graph",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := newSidecarHTTPClient(srv.Client())
	ctx := context.Background()

	// 1. ProbeHealth: 200 -> true, 503 -> false.
	if !client.ProbeHealth(ctx, srv.URL) {
		t.Fatal("ProbeHealth expected true on 200")
	}
	healthStatus.Store(http.StatusServiceUnavailable)
	if client.ProbeHealth(ctx, srv.URL) {
		t.Fatal("ProbeHealth expected false on 503")
	}
	healthStatus.Store(http.StatusOK)

	// 2. InterruptTTS: true, false, and 500 with redaction.
	if hit, err := client.InterruptTTS(ctx, srv.URL, expectedToken); err != nil || !hit {
		t.Fatalf("InterruptTTS(true) = (%v, %v), want (true, nil)", hit, err)
	}
	interruptMode.Store(1)
	if hit, err := client.InterruptTTS(ctx, srv.URL, expectedToken); err != nil || hit {
		t.Fatalf("InterruptTTS(false) = (%v, %v), want (false, nil)", hit, err)
	}
	interruptMode.Store(2)
	if _, err := client.InterruptTTS(ctx, srv.URL, expectedToken); err == nil || strings.Contains(err.Error(), "TOPSECRET_INT_123") {
		t.Fatalf("expected sanitized 500 error from InterruptTTS, got %v", err)
	}

	// 3. Synthesize: 200 custom & default headers, 499, 500 redaction, CancelCause ErrTTSInterrupted & deadline.
	out, err := client.Synthesize(ctx, srv.URL, expectedToken, SynthesizePayload{Text: "OK_CUSTOM"})
	if err != nil || string(out.AudioWAV) != "RIFFWAVDATA" || out.SampleRate != 24000 || out.AudioDurationMS != 880 || out.InferenceMS != 130 || out.Device != "rocm-graph" {
		t.Fatalf("unexpected Synthesize 200 outcome: %+v err=%v", out, err)
	}
	outDef, err := client.Synthesize(ctx, srv.URL, expectedToken, SynthesizePayload{Text: "OK_DEFAULT_DEVICE"})
	if err != nil || outDef.Device != "local" || outDef.SampleRate != 22050 {
		t.Fatalf("unexpected Synthesize default device outcome: %+v err=%v", outDef, err)
	}
	if _, err := client.Synthesize(ctx, srv.URL, expectedToken, SynthesizePayload{Text: "ERR_499"}); !errors.Is(err, ErrTTSInterrupted) {
		t.Fatalf("Synthesize 499 got %v, want ErrTTSInterrupted", err)
	}
	if _, err := client.Synthesize(ctx, srv.URL, expectedToken, SynthesizePayload{Text: "ERR_500"}); err == nil || strings.Contains(err.Error(), "SECRET_SYNTH_888") || strings.Contains(err.Error(), "sk-secret-xyz") {
		t.Fatalf("expected sanitized 500 error from Synthesize, got %v", err)
	}

	opCtx, opCancel := context.WithCancelCause(ctx)
	errCh := make(chan error, 1)
	go func() {
		_, sErr := client.Synthesize(opCtx, srv.URL, expectedToken, SynthesizePayload{Text: "HOLD_FOREVER"})
		errCh <- sErr
	}()
	select {
	case <-holdEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for HOLD_FOREVER request")
	}
	opCancel(ErrTTSInterrupted)
	if sErr := <-errCh; !errors.Is(sErr, ErrTTSInterrupted) {
		t.Fatalf("Synthesize canceled via ErrTTSInterrupted cause got %v, want ErrTTSInterrupted", sErr)
	}

	shortCtx, shortCancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer shortCancel()
	if _, sErr := client.Synthesize(shortCtx, srv.URL, expectedToken, SynthesizePayload{Text: "HOLD_FOREVER"}); !errors.Is(sErr, context.DeadlineExceeded) {
		t.Fatalf("Synthesize caller timeout got %v, want DeadlineExceeded", sErr)
	}

	// 4. SynthesizeStream: 200 defaults + idempotent Close cleanup, 499 cleanup, 500 redaction + cleanup.
	var cleanups atomic.Int32
	streamOut, err := client.SynthesizeStream(ctx, srv.URL, expectedToken, SynthesizePayload{Text: "OK_DEFAULTS"}, func() {
		cleanups.Add(1)
	})
	if err != nil {
		t.Fatalf("SynthesizeStream 200 failed: %v", err)
	}
	if streamOut.SampleRate != 24000 || streamOut.Channels != 1 || streamOut.SampleFormat != "s16le" || streamOut.Device != "local" {
		t.Fatalf("unexpected SynthesizeStream defaults: %+v", streamOut)
	}
	pcm, err := io.ReadAll(streamOut.Body)
	if err != nil || len(pcm) != 4 {
		t.Fatalf("unexpected stream pcm=%v err=%v", pcm, err)
	}
	_ = streamOut.Body.Close()
	_ = streamOut.Body.Close()
	if cleanups.Load() != 1 {
		t.Fatalf("expected cleanup invoked once on double Close, got %d", cleanups.Load())
	}

	var cleanup499 atomic.Int32
	if _, err := client.SynthesizeStream(ctx, srv.URL, expectedToken, SynthesizePayload{Text: "ERR_499"}, func() {
		cleanup499.Add(1)
	}); !errors.Is(err, ErrTTSInterrupted) || cleanup499.Load() != 1 {
		t.Fatalf("SynthesizeStream 499 got err=%v cleanups=%d, want ErrTTSInterrupted and 1", err, cleanup499.Load())
	}

	var cleanup500 atomic.Int32
	if _, err := client.SynthesizeStream(ctx, srv.URL, expectedToken, SynthesizePayload{Text: "ERR_500"}, func() {
		cleanup500.Add(1)
	}); err == nil || strings.Contains(err.Error(), "SECRET_STREAM_777") || cleanup500.Load() != 1 {
		t.Fatalf("SynthesizeStream 500 got err=%v cleanups=%d, want sanitized error and 1", err, cleanup500.Load())
	}

	// 5. Transcribe, AnalyzeTurn, Warmup: 200 and 500 redaction.
	trOut, err := client.Transcribe(ctx, srv.URL, expectedToken, TranscribePayload{
		ModelDir: "/models/stt",
		AudioWAV: []byte("RIFF"),
		Language: "zh",
	})
	if err != nil || trOut.Text != "转写内容" || trOut.Language != "zh" {
		t.Fatalf("unexpected Transcribe 200: %+v err=%v", trOut, err)
	}
	if _, err := client.Transcribe(ctx, srv.URL, expectedToken, TranscribePayload{ModelDir: "TRIGGER_500"}); err == nil || strings.Contains(err.Error(), "SECRET_STT_666") {
		t.Fatalf("expected sanitized Transcribe 500 error, got %v", err)
	}

	turnOut, err := client.AnalyzeTurn(ctx, srv.URL, expectedToken, AnalyzeTurnPayload{
		ModelPath: "/models/turn.onnx",
		AudioWAV:  []byte("RIFF"),
		Threshold: 0.65,
	})
	if err != nil || !turnOut.Complete || turnOut.Probability != 0.72 {
		t.Fatalf("unexpected AnalyzeTurn 200: %+v err=%v", turnOut, err)
	}
	if _, err := client.AnalyzeTurn(ctx, srv.URL, expectedToken, AnalyzeTurnPayload{ModelPath: "TRIGGER_500"}); err == nil || strings.Contains(err.Error(), "SECRET_TURN_555") {
		t.Fatalf("expected sanitized AnalyzeTurn 500 error, got %v", err)
	}

	warmOut, err := client.Warmup(ctx, srv.URL, expectedToken, []byte(`{"ttsModelDir":"/models/tts"}`))
	if err != nil || !warmOut.OK || !warmOut.Warmed["tts"] || warmOut.TTSDevice != "rocm-graph" {
		t.Fatalf("unexpected Warmup 200: %+v err=%v", warmOut, err)
	}
	if _, err := client.Warmup(ctx, srv.URL, expectedToken, []byte(`{"ttsModelDir":"TRIGGER_500"}`)); err == nil || strings.Contains(err.Error(), "sk-warmup-secret-444") {
		t.Fatalf("expected sanitized Warmup 500 error, got %v", err)
	}

	// 6. ProbeHealth returns false once server is closed.
	srv.Close()
	if client.ProbeHealth(ctx, srv.URL) {
		t.Fatal("ProbeHealth expected false after server shutdown")
	}
}
