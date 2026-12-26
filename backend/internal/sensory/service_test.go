package sensory

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"muxiaokui-companion/internal/modelmgr"
	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/stt"
	"muxiaokui-companion/internal/provider/tts"
	"muxiaokui-companion/internal/provider/voice"
	"muxiaokui-companion/internal/store"
)

func testWAVBytes(sampleRate uint32, durationMS int) []byte {
	numSamples := int(sampleRate) * durationMS / 1000
	dataSize := uint32(numSamples * 2)
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, sampleRate)
	_ = binary.Write(&buf, binary.LittleEndian, sampleRate*2)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, dataSize)
	buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

type stubLocalSTT struct {
	text string
}

func (s stubLocalSTT) Transcribe(_ context.Context, req stt.TranscribeRequest) (stt.TranscribeResult, error) {
	if len(req.AudioWAV) == 0 || req.ModelDir == "" {
		return stt.TranscribeResult{}, errors.New("missing audio or modelDir")
	}
	return stt.TranscribeResult{
		Text:            s.text,
		Language:        "zh",
		LatencyMS:       120,
		AudioDurationMS: 1000,
		Device:          "cpu",
	}, nil
}

type stubLocalTTS struct {
	wav []byte
}

func (s stubLocalTTS) Synthesize(_ context.Context, req tts.SynthesizeRequest) (tts.SynthesizeResult, error) {
	if req.Text == "" || req.RefAudioPath == "" || req.ModelDir == "" {
		return tts.SynthesizeResult{}, errors.New("missing tts local args")
	}
	return tts.SynthesizeResult{
		Audio:           s.wav,
		MimeType:        "audio/wav",
		SampleRate:      24000,
		AudioDurationMS: 1500,
		FirstAudioMS:    650,
		LatencyMS:       700,
		Device:          "rocm (AMD Radeon RX 9070 XT)",
	}, nil
}

func (s stubLocalTTS) SynthesizeStream(_ context.Context, req tts.SynthesizeRequest) (tts.StreamSynthesizeResult, error) {
	if req.Text == "" || req.RefAudioPath == "" || req.ModelDir == "" {
		return tts.StreamSynthesizeResult{}, errors.New("missing tts stream args")
	}
	return tts.StreamSynthesizeResult{
		Body:         io.NopCloser(bytes.NewReader([]byte{0x01, 0x02, 0x03, 0x04})),
		MimeType:     "audio/pcm",
		SampleRate:   24000,
		Channels:     1,
		SampleFormat: "s16le",
		Device:       "rocm-graph (AMD Radeon RX 9070 XT)",
	}, nil
}

type stubTurnAnalyzer struct {
	outcome voice.AnalyzeTurnOutcome
	err     error
}

func (s stubTurnAnalyzer) AnalyzeTurn(_ context.Context, req voice.AnalyzeTurnPayload) (voice.AnalyzeTurnOutcome, error) {
	if s.err != nil {
		return voice.AnalyzeTurnOutcome{}, s.err
	}
	if req.ModelPath == "" || len(req.AudioWAV) == 0 {
		return voice.AnalyzeTurnOutcome{}, errors.New("missing turn args")
	}
	return s.outcome, nil
}

func TestSensoryConfigMaskingValidationAndRealInferenceTests(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// Seed a real character pack with ref.wav for local & API STT/TTS real tests.
	demoDir := filepath.Join(root, "packs", "local-demo")
	if err := os.MkdirAll(demoDir, 0o755); err != nil {
		t.Fatalf("mkdir demo pack: %v", err)
	}
	refWAV := testWAVBytes(16000, 1000)
	if err := os.WriteFile(filepath.Join(demoDir, "ref.wav"), refWAV, 0o644); err != nil {
		t.Fatalf("write ref.wav: %v", err)
	}
	if err := os.WriteFile(filepath.Join(demoDir, "manifest.json"), []byte(`{"id":"local-demo","media":{},"voice":{"refAudio":"ref.wav","refText":"今天风很轻"}}`), 0o644); err != nil {
		t.Fatalf("write manifest.json: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       filepath.Join(root, ".runtime"),
		DefaultModelsDir: filepath.Join(root, "models"),
		ModelCatalog: []modelmgr.CatalogItem{
			{ID: protocol.DefaultSTTModelID, Kind: modelmgr.KindModel, Slot: "stt", Name: "SV", Version: "v1", RelPath: "stt/model.int8.onnx"},
			{ID: protocol.DefaultTTSModelID, Kind: modelmgr.KindModel, Slot: "tts", Name: "Qwen3-TTS", Version: "v1", RelPath: "tts/model.safetensors"},
		},
	}, st, logger)
	defer mgr.Shutdown()

	synthWAV := testWAVBytes(24000, 1500)
	packLoader := pack.NewLoader(filepath.Join(root, "packs"), st)
	if _, err := packLoader.SetActivePack(ctx, "local-demo"); err != nil {
		t.Fatalf("activate local-demo pack: %v", err)
	}
	svc := NewService(st, mgr, nil, logger)
	svc.SetVoiceRuntime(
		packLoader,
		stubLocalSTT{text: "今天风很轻"},
		nil,
		stubLocalTTS{wav: synthWAV},
		nil,
	)

	// Reject brain / deprecated avatar slot and non-http endpoint.
	if _, err := svc.UpdateConfig(ctx, "brain", protocol.UpdateSensoryRequest{Mode: "api"}); !errors.Is(err, ErrInvalidSlot) {
		t.Fatalf("expected ErrInvalidSlot for brain, got %v", err)
	}
	if _, err := svc.UpdateConfig(ctx, "avatar", protocol.UpdateSensoryRequest{Mode: "local"}); !errors.Is(err, ErrInvalidSlot) {
		t.Fatalf("expected ErrInvalidSlot for deprecated avatar slot, got %v", err)
	}
	if _, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{Mode: "api", Endpoint: "file:///etc/passwd"}); !errors.Is(err, ErrInvalidEndpoint) {
		t.Fatalf("expected ErrInvalidEndpoint for file:// scheme, got %v", err)
	}

	// Short key (< 12 chars) must mask completely without leaking prefix/suffix.
	shortSaved, err := svc.UpdateConfig(ctx, "stt", protocol.UpdateSensoryRequest{
		Mode:   "api",
		APIKey: "123456789",
	})
	if err != nil || shortSaved.APIKeyMask != "••••" {
		t.Fatalf("expected full mask for short key, got %+v err=%v", shortSaved, err)
	}

	// Real OpenAI-compatible mock server for API STT & API TTS tests.
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/audio/speech":
			if r.Header.Get("Authorization") != "Bearer sk-secret-value-9876" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"message":"bad key"}}`))
				return
			}
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(synthWAV)
		case "/v1/audio/transcriptions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"云端转写成功","language":"zh"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer apiSrv.Close()

	saved, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{
		Mode:       "api",
		ProviderID: "custom",
		Endpoint:   apiSrv.URL + "/v1",
		Model:      "tts-1",
		Voice:      "alloy",
		APIKey:     "sk-secret-value-9876",
	})
	if err != nil {
		t.Fatalf("update sensory: %v", err)
	}
	if !saved.HasAPIKey || strings.Contains(saved.APIKeyMask, "secret") || !strings.HasSuffix(saved.APIKeyMask, "9876") {
		t.Fatalf("unexpected masked api key: %+v", saved)
	}

	// Empty key preserves existing stored secret.
	saved2, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{
		Mode:       "api",
		ProviderID: "custom",
		Endpoint:   apiSrv.URL + "/v1",
		Model:      "tts-2",
	})
	if err != nil || !saved2.HasAPIKey || !strings.HasSuffix(saved2.APIKeyMask, "9876") {
		t.Fatalf("expected stored api key preserved, got %+v err=%v", saved2, err)
	}

	// API TTS real inference test returns playable base64 WAV + rating.
	res, err := svc.TestSlotWithOptions(ctx, "tts", protocol.SensoryTestRequest{Text: "你好测试"})
	if err != nil || !res.OK || res.AudioBase64 == "" || res.SampleRate != 24000 || res.Rating == "" {
		t.Fatalf("expected real API TTS test OK with audio, got %+v err=%v", res, err)
	}
	decodedWAV, err := base64.StdEncoding.DecodeString(res.AudioBase64)
	if err != nil || len(decodedWAV) != len(synthWAV) {
		t.Fatalf("expected valid decoded audio bytes, len=%d err=%v", len(decodedWAV), err)
	}

	// API STT real inference test uses ref.wav and returns transcript.
	if _, err := svc.UpdateConfig(ctx, "stt", protocol.UpdateSensoryRequest{
		Mode:     "api",
		Endpoint: apiSrv.URL + "/v1",
		Model:    "whisper-1",
	}); err != nil {
		t.Fatalf("update stt api: %v", err)
	}
	sttAPIRes, err := svc.TestSlot(ctx, "stt")
	if err != nil || !sttAPIRes.OK || sttAPIRes.Transcript != "云端转写成功" || sttAPIRes.ExpectedText != "今天风很轻" {
		t.Fatalf("expected API STT real transcript, got %+v err=%v", sttAPIRes, err)
	}

	// Unreachable URL with query secret must sanitize query out of detail message.
	if _, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{
		Mode:     "api",
		Endpoint: "http://127.0.0.1:1/tts?api_key=LEAKME123",
	}); err != nil {
		t.Fatalf("update unreachable endpoint: %v", err)
	}
	failRes, err := svc.TestSlot(ctx, "tts")
	if err != nil || failRes.OK || strings.Contains(failRes.Detail, "LEAKME123") {
		t.Fatalf("expected sanitized unreachable detail, got %+v err=%v", failRes, err)
	}

	// Clear API key -> API TTS server rejects 401 -> OK=false.
	cleared, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{
		Mode:        "api",
		Endpoint:    apiSrv.URL + "/v1",
		ClearAPIKey: true,
	})
	if err != nil || cleared.HasAPIKey || cleared.APIKeyMask != "" {
		t.Fatalf("expected key cleared, got %+v err=%v", cleared, err)
	}
	unauthRes, err := svc.TestSlot(ctx, "tts")
	if err != nil || unauthRes.OK {
		t.Fatalf("expected 401 failure after clearing api key, got %+v err=%v", unauthRes, err)
	}

	// Local STT & TTS real inference tests: fail before weights exist, succeed once weights exist.
	if _, err := svc.UpdateConfig(ctx, "stt", protocol.UpdateSensoryRequest{Mode: "local", ProviderID: protocol.DefaultSTTModelID}); err != nil {
		t.Fatalf("update stt local: %v", err)
	}
	if _, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{Mode: "local", ProviderID: protocol.DefaultTTSModelID}); err != nil {
		t.Fatalf("update tts local: %v", err)
	}
	if localFail, err := svc.TestSlot(ctx, "stt"); err != nil || localFail.OK {
		t.Fatalf("expected local stt fail before weight exists, got %+v err=%v", localFail, err)
	}
	for _, rel := range []string{"stt/model.int8.onnx", "tts/model.safetensors"} {
		p := filepath.Join(root, "models", rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte("ok"), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	localSTT, err := svc.TestSlot(ctx, "stt")
	if err != nil || !localSTT.OK || localSTT.Transcript != "今天风很轻" || localSTT.Rating != protocol.BenchmarkTierOptimal {
		t.Fatalf("expected local stt real test pass, got %+v err=%v", localSTT, err)
	}
	localTTS, err := svc.TestSlot(ctx, "tts")
	if err != nil || !localTTS.OK || localTTS.AudioBase64 == "" || localTTS.Rating != protocol.BenchmarkTierOptimal || !strings.Contains(localTTS.Device, "9070 XT") {
		t.Fatalf("expected local tts real test pass, got %+v err=%v", localTTS, err)
	}

	// Non-http endpoint, userinfo credentials, and link-local cloud metadata IP must all be rejected.
	if _, err := svc.UpdateConfig(ctx, "stt", protocol.UpdateSensoryRequest{Mode: "local", Endpoint: "ftp://host/x?key=TOPSECRET"}); !errors.Is(err, ErrInvalidEndpoint) || strings.Contains(err.Error(), "TOPSECRET") {
		t.Fatalf("expected sanitized ErrInvalidEndpoint, got %v", err)
	}
	if _, err := svc.UpdateConfig(ctx, "stt", protocol.UpdateSensoryRequest{Mode: "api", Endpoint: "https://user:pass@api.example.com/v1"}); !errors.Is(err, ErrInvalidEndpoint) {
		t.Fatalf("expected userinfo endpoint rejected, got %v", err)
	}
	if _, err := svc.UpdateConfig(ctx, "stt", protocol.UpdateSensoryRequest{Mode: "api", Endpoint: "http://169.254.169.254/latest/meta-data"}); !errors.Is(err, ErrInvalidEndpoint) {
		t.Fatalf("expected link-local metadata endpoint rejected, got %v", err)
	}

	// Overlong TTS test text and disabled slot calls must fail cleanly.
	overlongRes, err := svc.TestSlotWithOptions(ctx, "tts", protocol.SensoryTestRequest{Text: strings.Repeat("测", maxTestTextRunes+5)})
	if err != nil || overlongRes.OK {
		t.Fatalf("expected overlong TTS test rejected, got %+v err=%v", overlongRes, err)
	}
	if _, _, err := svc.Synthesize(ctx, strings.Repeat("测", maxSynthesizeTextRunes+5), "zh", ""); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for overlong Synthesize text, got %v", err)
	}
	// Data-URI base64 audio input on STT test clears expectedText (real user recording path).
	customSTT, err := svc.TestSlotWithOptions(ctx, "stt", protocol.SensoryTestRequest{
		AudioBase64: "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(refWAV),
	})
	if err != nil || !customSTT.OK || customSTT.ExpectedText != "" || customSTT.Transcript != "今天风很轻" {
		t.Fatalf("expected data-URI custom STT test OK without expectedText, got %+v err=%v", customSTT, err)
	}

	// Corrupted stored config_json must be recoverable via UpdateConfig overwrite.
	if err := st.UpsertSensoryConfig(ctx, store.SensoryRecord{
		Slot:       "stt",
		Mode:       "api",
		ProviderID: "custom",
		ConfigJSON: "{corrupted-json",
	}); err != nil {
		t.Fatalf("seed corrupted config: %v", err)
	}
	recovered, err := svc.UpdateConfig(ctx, "stt", protocol.UpdateSensoryRequest{Mode: "disabled", ProviderID: protocol.DefaultSTTModelID})
	if err != nil || recovered.Mode != "disabled" {
		t.Fatalf("expected corrupted config overwritten cleanly, got %+v err=%v", recovered, err)
	}
}

func TestSynthesizeStreamAndCheckVoiceTurnFallback(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	demoDir := filepath.Join(root, "packs", "local-demo")
	if err := os.MkdirAll(demoDir, 0o755); err != nil {
		t.Fatalf("mkdir demo: %v", err)
	}
	refWAV := testWAVBytes(16000, 1000)
	if err := os.WriteFile(filepath.Join(demoDir, "ref.wav"), refWAV, 0o644); err != nil {
		t.Fatalf("write ref.wav: %v", err)
	}
	if err := os.WriteFile(filepath.Join(demoDir, "manifest.json"), []byte(`{"id":"local-demo","voice":{"refAudio":"ref.wav","refText":"测试"}}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	ttsWeight := filepath.Join(root, "models", "tts", "model.safetensors")
	if err := os.MkdirAll(filepath.Dir(ttsWeight), 0o755); err != nil {
		t.Fatalf("mkdir tts weight: %v", err)
	}
	if err := os.WriteFile(ttsWeight, []byte("ok"), 0o644); err != nil {
		t.Fatalf("write tts weight: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       rtDir,
		DefaultModelsDir: filepath.Join(root, "models"),
		ModelCatalog: []modelmgr.CatalogItem{
			{ID: protocol.DefaultTTSModelID, Kind: modelmgr.KindModel, Slot: "tts", Name: "Qwen3-TTS", Version: "v1", RelPath: "tts/model.safetensors"},
		},
	}, st, logger)
	defer mgr.Shutdown()

	packLoader := pack.NewLoader(filepath.Join(root, "packs"), st)
	if _, err := packLoader.SetActivePack(ctx, "local-demo"); err != nil {
		t.Fatalf("activate local-demo pack: %v", err)
	}
	svc := NewService(st, mgr, nil, logger)
	svc.SetVoiceRuntime(packLoader, nil, nil, stubLocalTTS{wav: testWAVBytes(24000, 500)}, nil)

	// 1. Local SynthesizeStream streams PCM16 directly from StreamProvider.
	if _, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{Mode: "local", ProviderID: protocol.DefaultTTSModelID}); err != nil {
		t.Fatalf("set tts local: %v", err)
	}
	streamRes, mode, err := svc.SynthesizeStream(ctx, "首句流式测试", "zh", "", 4)
	if err != nil || mode != "local" || streamRes.SampleFormat != "s16le" || streamRes.SampleRate != 24000 {
		t.Fatalf("expected local s16le stream, got res=%+v mode=%q err=%v", streamRes, mode, err)
	}
	rawPCM, _ := io.ReadAll(streamRes.Body)
	_ = streamRes.Body.Close()
	if !bytes.Equal(rawPCM, []byte{0x01, 0x02, 0x03, 0x04}) {
		t.Fatalf("unexpected streamed PCM bytes: %v", rawPCM)
	}

	// Reject out-of-range chunkSize (including 1 which mismatches Sidecar ge=2).
	for _, badChunk := range []int{-1, 1, 99} {
		if _, _, err := svc.SynthesizeStream(ctx, "测试", "zh", "", badChunk); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for chunkSize=%d, got %v", badChunk, err)
		}
	}

	// 2. CheckVoiceTurn degrades cleanly when runtime-smart-turn is unconfigured, missing, or truncated.
	unconfRes, err := svc.CheckVoiceTurn(ctx, refWAV, "turn.wav", 0.5)
	if err != nil || !unconfRes.Fallback || !unconfRes.Complete {
		t.Fatalf("expected graceful fallback when unconfigured, got %+v err=%v", unconfRes, err)
	}

	svc.SetTurnRuntime(rtDir, stubTurnAnalyzer{
		outcome: voice.AnalyzeTurnOutcome{Complete: false, Probability: 0.21, Threshold: 0.5, InferenceMS: 28, AudioDurationMS: 1000, Device: "cpu"},
	})
	missingRes, err := svc.CheckVoiceTurn(ctx, refWAV, "turn.wav", 0.5)
	if err != nil || !missingRes.Fallback || !missingRes.Complete || missingRes.Reason != "smart_turn_model_missing" {
		t.Fatalf("expected missing model fallback, got %+v err=%v", missingRes, err)
	}

	// 3. Truncated ONNX file (2 MiB != SmartTurnModelSizeBytes) degrades cleanly, while exact-size file succeeds.
	modelPath := filepath.Join(rtDir, filepath.FromSlash(protocol.SmartTurnModelRelPath))
	if err := os.MkdirAll(filepath.Dir(modelPath), 0o755); err != nil {
		t.Fatalf("mkdir smart-turn: %v", err)
	}
	if err := os.WriteFile(modelPath, make([]byte, 2<<20), 0o644); err != nil {
		t.Fatalf("write truncated smart-turn: %v", err)
	}
	truncRes, err := svc.CheckVoiceTurn(ctx, refWAV, "turn.wav", 0.5)
	if err != nil || !truncRes.Fallback || !truncRes.Complete {
		t.Fatalf("expected truncated smart-turn file to fallback cleanly, got %+v err=%v", truncRes, err)
	}
	if err := os.WriteFile(modelPath, make([]byte, protocol.SmartTurnModelSizeBytes), 0o644); err != nil {
		t.Fatalf("write exact smart-turn: %v", err)
	}
	liveRes, err := svc.CheckVoiceTurn(ctx, refWAV, "turn.wav", 0.5)
	if err != nil || liveRes.Fallback || liveRes.Complete || liveRes.Probability != 0.21 || liveRes.Device != "cpu" {
		t.Fatalf("expected real turn analyzer incomplete result, got %+v err=%v", liveRes, err)
	}

	// 4. Sidecar error degrades cleanly instead of failing voice call.
	svc.SetTurnRuntime(rtDir, stubTurnAnalyzer{err: errors.New("sidecar busy")})
	errFallback, err := svc.CheckVoiceTurn(ctx, refWAV, "turn.wav", 0.5)
	if err != nil || !errFallback.Fallback || !errFallback.Complete {
		t.Fatalf("expected graceful fallback on analyzer error, got %+v err=%v", errFallback, err)
	}
}

type recordingVoiceWarmer struct {
	payloads []voice.WarmupPayload
	outcome  voice.WarmupOutcome
	err      error
}

func (w *recordingVoiceWarmer) Warmup(_ context.Context, payload voice.WarmupPayload) (voice.WarmupOutcome, error) {
	w.payloads = append(w.payloads, payload)
	if w.err != nil {
		return voice.WarmupOutcome{}, w.err
	}
	return w.outcome, nil
}

func TestWarmupLocalVoiceResolvesInstalledAssetsAndMatchesSTTLanguage(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	demoDir := filepath.Join(root, "packs", "local-demo")
	if err := os.MkdirAll(demoDir, 0o755); err != nil {
		t.Fatalf("mkdir demo: %v", err)
	}
	refPath := filepath.Join(demoDir, "ref.wav")
	if err := os.WriteFile(refPath, testWAVBytes(16000, 500), 0o644); err != nil {
		t.Fatalf("write ref.wav: %v", err)
	}
	if err := os.WriteFile(filepath.Join(demoDir, "manifest.json"), []byte(`{"id":"local-demo","voice":{"refAudio":"ref.wav","refText":"今天风很轻"}}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       rtDir,
		DefaultModelsDir: filepath.Join(root, "models"),
		ModelCatalog: []modelmgr.CatalogItem{
			{ID: protocol.DefaultSTTModelID, Kind: modelmgr.KindModel, Slot: "stt", Name: "SenseVoice", Version: "v1", RelPath: "stt/model.int8.onnx"},
			{ID: protocol.DefaultTTSModelID, Kind: modelmgr.KindModel, Slot: "tts", Name: "Qwen3-TTS", Version: "v1", RelPath: "tts/model.safetensors"},
		},
	}, st, logger)
	defer mgr.Shutdown()

	packLoader := pack.NewLoader(filepath.Join(root, "packs"), st)
	if _, err := packLoader.SetActivePack(ctx, "local-demo"); err != nil {
		t.Fatalf("activate local-demo pack: %v", err)
	}
	svc := NewService(st, mgr, nil, logger)
	svc.SetVoiceRuntime(packLoader, stubLocalSTT{text: "ok"}, nil, stubLocalTTS{wav: testWAVBytes(24000, 300)}, nil)
	svc.SetTurnRuntime(rtDir, stubTurnAnalyzer{})

	warmer := &recordingVoiceWarmer{
		outcome: voice.WarmupOutcome{
			OK:        true,
			ElapsedMS: 120,
			TTSDevice: "rocm-graph",
			Warmed:    map[string]bool{"tts": true, "clonePrompt": true, "stt": true, "turn": true},
		},
	}
	svc.SetVoiceWarmer(warmer)

	// 1. Default local mode before model weights exist -> skip warmup cleanly.
	svc.WarmupLocalVoice(ctx)
	if len(warmer.payloads) != 0 {
		t.Fatalf("expected warmup skipped before local weights exist, got %+v", warmer.payloads)
	}

	// Install local STT, TTS, and exact-size Smart Turn assets.
	for _, rel := range []string{"stt/model.int8.onnx", "tts/model.safetensors"} {
		p := filepath.Join(root, "models", rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte("ok"), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	turnPath := filepath.Join(rtDir, filepath.FromSlash(protocol.SmartTurnModelRelPath))
	if err := os.MkdirAll(filepath.Dir(turnPath), 0o755); err != nil {
		t.Fatalf("mkdir smart-turn: %v", err)
	}
	if err := os.WriteFile(turnPath, make([]byte, protocol.SmartTurnModelSizeBytes), 0o644); err != nil {
		t.Fatalf("write smart-turn: %v", err)
	}

	// 2. API/disabled modes skip local warmup even when weights exist on disk.
	if _, err := svc.UpdateConfig(ctx, "stt", protocol.UpdateSensoryRequest{Mode: "api", Endpoint: "https://api.example.com/v1"}); err != nil {
		t.Fatalf("set stt api: %v", err)
	}
	if _, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{Mode: "disabled"}); err != nil {
		t.Fatalf("set tts disabled: %v", err)
	}
	svc.WarmupLocalVoice(ctx)
	if len(warmer.payloads) != 0 {
		t.Fatalf("expected warmup skipped when slots are api/disabled, got %+v", warmer.payloads)
	}

	// 3. Local mode sends all installed assets with STTLanguage matching real transcription calls ("zh").
	if _, err := svc.UpdateConfig(ctx, "stt", protocol.UpdateSensoryRequest{Mode: "local", ProviderID: protocol.DefaultSTTModelID}); err != nil {
		t.Fatalf("set stt local: %v", err)
	}
	if _, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{Mode: "local", ProviderID: protocol.DefaultTTSModelID}); err != nil {
		t.Fatalf("set tts local: %v", err)
	}
	svc.WarmupLocalVoice(ctx)
	if len(warmer.payloads) != 1 {
		t.Fatalf("expected exactly 1 warmup payload, got %d", len(warmer.payloads))
	}
	got := warmer.payloads[0]
	if got.TTSModelDir != filepath.Join(root, "models", "tts") {
		t.Fatalf("unexpected TTSModelDir: %q", got.TTSModelDir)
	}
	wantRefPath := refPath
	if resolved, evalErr := filepath.EvalSymlinks(refPath); evalErr == nil {
		wantRefPath = resolved
	}
	if got.RefAudioPath != wantRefPath || got.RefText != "今天风很轻" {
		t.Fatalf("unexpected ref voice: path=%q text=%q (want %q)", got.RefAudioPath, got.RefText, wantRefPath)
	}
	if got.STTModelDir != filepath.Join(root, "models", "stt") {
		t.Fatalf("unexpected STTModelDir: %q", got.STTModelDir)
	}
	if got.STTLanguage != defaultSTTLanguage {
		t.Fatalf("expected STTLanguage=%q to match production STT calls, got %q", defaultSTTLanguage, got.STTLanguage)
	}
	if got.TurnModelPath != turnPath {
		t.Fatalf("unexpected TurnModelPath: %q", got.TurnModelPath)
	}

	// 4. Pre-canceled context skips warmup immediately.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	svc.WarmupLocalVoice(canceledCtx)
	if len(warmer.payloads) != 1 {
		t.Fatalf("expected canceled ctx to skip warmup, got %d payloads", len(warmer.payloads))
	}
}

type blockingVoiceWarmer struct {
	calls   atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (w *blockingVoiceWarmer) Warmup(_ context.Context, _ voice.WarmupPayload) (voice.WarmupOutcome, error) {
	n := w.calls.Add(1)
	if n == 1 {
		close(w.entered)
		<-w.release
	}
	return voice.WarmupOutcome{OK: true}, nil
}

func TestWarmupLocalVoiceDeduplicatesConcurrentCallsAndAllowsSubsequentCalls(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ttsWeight := filepath.Join(root, "models", "tts", "model.safetensors")
	if err := os.MkdirAll(filepath.Dir(ttsWeight), 0o755); err != nil {
		t.Fatalf("mkdir tts weight: %v", err)
	}
	if err := os.WriteFile(ttsWeight, []byte("ok"), 0o644); err != nil {
		t.Fatalf("write tts weight: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       rtDir,
		DefaultModelsDir: filepath.Join(root, "models"),
		ModelCatalog: []modelmgr.CatalogItem{
			{ID: protocol.DefaultTTSModelID, Kind: modelmgr.KindModel, Slot: "tts", Name: "Qwen3-TTS", Version: "v1", RelPath: "tts/model.safetensors"},
		},
	}, st, logger)
	defer mgr.Shutdown()

	svc := NewService(st, mgr, nil, logger)
	warmer := &blockingVoiceWarmer{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	svc.SetVoiceWarmer(warmer)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		svc.WarmupLocalVoice(ctx)
	}()
	select {
	case <-warmer.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first WarmupLocalVoice call to enter warmer")
	}

	// Concurrent callers while first warmup is in flight must be deduplicated without blocking.
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			svc.WarmupLocalVoice(ctx)
		}()
	}
	time.Sleep(30 * time.Millisecond)
	close(warmer.release)
	wg.Wait()

	if got := warmer.calls.Load(); got != 1 {
		t.Fatalf("expected concurrent WarmupLocalVoice calls deduplicated to 1 RPC, got %d", got)
	}

	// After completion, a subsequent attach/reconnect warmup runs cleanly.
	svc.WarmupLocalVoice(ctx)
	if got := warmer.calls.Load(); got != 2 {
		t.Fatalf("expected subsequent WarmupLocalVoice after completion to invoke warmer again, got %d", got)
	}
}

type inspectableVoiceWarmer struct {
	mu      sync.Mutex
	snap    voice.WarmupSnapshotView
	entered chan struct{}
	release chan struct{}
	out     *voice.WarmupOutcome
	err     error
	stops   atomic.Int32
}

func (w *inspectableVoiceWarmer) Warmup(_ context.Context, _ voice.WarmupPayload) (voice.WarmupOutcome, error) {
	w.mu.Lock()
	entered := w.entered
	release := w.release
	customOut := w.out
	customErr := w.err
	w.mu.Unlock()

	if entered != nil {
		close(entered)
	}
	if release != nil {
		<-release
	}
	if customErr != nil {
		return voice.WarmupOutcome{}, customErr
	}
	if customOut != nil {
		return *customOut, nil
	}
	w.mu.Lock()
	w.snap = voice.WarmupSnapshotView{
		State:     "ready",
		Warmed:    map[string]bool{"tts": true, "stt": true},
		TTSDevice: "rocm-graph (RX 9070 XT)",
	}
	w.mu.Unlock()
	return voice.WarmupOutcome{
		OK:        true,
		Warmed:    map[string]bool{"tts": true, "stt": true},
		TTSDevice: "rocm-graph (RX 9070 XT)",
	}, nil
}

func (w *inspectableVoiceWarmer) WarmupSnapshot() voice.WarmupSnapshotView {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.snap
}

func (w *inspectableVoiceWarmer) Stop() {
	w.stops.Add(1)
	w.mu.Lock()
	w.snap = voice.WarmupSnapshotView{State: "stopped"}
	w.mu.Unlock()
}

func (w *inspectableVoiceWarmer) setSnapshot(snap voice.WarmupSnapshotView) {
	w.mu.Lock()
	w.snap = snap
	w.mu.Unlock()
}

func TestVoiceRuntimeStatusAndStopLocalVoice(t *testing.T) {
	// Compile-time guards: *voice.SidecarSupervisor satisfies both optional narrow interfaces.
	var _ VoiceWarmupInspector = (*voice.SidecarSupervisor)(nil)
	var _ VoiceSidecarStopper = (*voice.SidecarSupervisor)(nil)

	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ttsWeight := filepath.Join(root, "models", "tts", "model.safetensors")
	if err := os.MkdirAll(filepath.Dir(ttsWeight), 0o755); err != nil {
		t.Fatalf("mkdir tts weight: %v", err)
	}
	if err := os.WriteFile(ttsWeight, []byte("ok"), 0o644); err != nil {
		t.Fatalf("write tts weight: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       filepath.Join(root, ".runtime"),
		DefaultModelsDir: filepath.Join(root, "models"),
		ModelCatalog: []modelmgr.CatalogItem{
			{ID: protocol.DefaultTTSModelID, Kind: modelmgr.KindModel, Slot: "tts", Name: "Qwen3-TTS", Version: "v1", RelPath: "tts/model.safetensors"},
		},
	}, st, logger)
	defer mgr.Shutdown()

	svc := NewService(st, mgr, nil, logger)

	// 1. No voiceWarmer mounted -> stopped, StopLocalVoice is a safe no-op.
	if stView := svc.VoiceRuntimeStatus(); stView.State != "stopped" {
		t.Fatalf("expected stopped when no voiceWarmer set, got %+v", stView)
	}
	svc.StopLocalVoice()

	// 2. Monotonic progression: stopped -> starting (even before sidecar marks starting) -> warming (once sidecar ready) -> ready.
	warmer := &inspectableVoiceWarmer{
		snap:    voice.WarmupSnapshotView{State: "stopped"},
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	svc.SetVoiceWarmer(warmer)
	if stView := svc.VoiceRuntimeStatus(); stView.State != "stopped" {
		t.Fatalf("expected stopped initially, got %+v", stView)
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		svc.WarmupLocalVoice(ctx)
	}()
	select {
	case <-warmer.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for WarmupLocalVoice to enter warmer")
	}

	// While sidecar snapshot is still "stopped" during in-flight Warmup, status must report "starting" (never regress warming -> starting).
	if stView := svc.VoiceRuntimeStatus(); stView.State != "starting" {
		t.Fatalf("expected monotonic starting state while warmup is in flight before sidecar ready, got %+v", stView)
	}
	warmer.setSnapshot(voice.WarmupSnapshotView{State: "starting"})
	if stView := svc.VoiceRuntimeStatus(); stView.State != "starting" {
		t.Fatalf("expected starting state while sidecar is booting during warmup, got %+v", stView)
	}

	warmer.setSnapshot(voice.WarmupSnapshotView{State: "ready"})
	if stView := svc.VoiceRuntimeStatus(); stView.State != "warming" {
		t.Fatalf("expected warming state while WarmupLocalVoice is in flight on ready sidecar, got %+v", stView)
	}

	close(warmer.release)
	wg.Wait()

	// 3. Ready state carries warmed map (defensively copied) and TTSDevice.
	readyView := svc.VoiceRuntimeStatus()
	if readyView.State != "ready" || !readyView.Warmed["tts"] || !readyView.Warmed["stt"] || readyView.TTSDevice != "rocm-graph (RX 9070 XT)" {
		t.Fatalf("unexpected ready VoiceRuntimeStatus: %+v", readyView)
	}
	readyView.Warmed["tts"] = false
	if check := svc.VoiceRuntimeStatus(); !check.Warmed["tts"] {
		t.Fatalf("VoiceRuntimeStatus must clone Warmed map to prevent caller mutation")
	}

	// 3b. Subsequent reconnect WarmupLocalVoice against an already-warmed ready sidecar stays monotonic "ready"
	// (never regresses ready -> warming on reconnect probes).
	reWarmEntered := make(chan struct{})
	reWarmRelease := make(chan struct{})
	warmer.mu.Lock()
	warmer.entered = reWarmEntered
	warmer.release = reWarmRelease
	warmer.mu.Unlock()
	var reWarmWG sync.WaitGroup
	reWarmWG.Add(1)
	go func() {
		defer reWarmWG.Done()
		svc.WarmupLocalVoice(ctx)
	}()
	select {
	case <-reWarmEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for reconnect WarmupLocalVoice to enter warmer")
	}
	if reWarmView := svc.VoiceRuntimeStatus(); reWarmView.State != "ready" {
		t.Fatalf("expected monotonic ready state during reconnect warmup on already-warmed sidecar, got %+v", reWarmView)
	}
	close(reWarmRelease)
	reWarmWG.Wait()

	// 4. Warmup failure on a live ready sidecar records sanitized lastWarmupErr and surfaces state="error".
	warmer.mu.Lock()
	warmer.entered = nil
	warmer.release = nil
	warmer.out = nil
	warmer.err = errors.New("load tts failed Bearer sk-warmup-secret-111")
	warmer.snap = voice.WarmupSnapshotView{State: "ready"}
	warmer.mu.Unlock()
	svc.WarmupLocalVoice(ctx)
	warmFailView := svc.VoiceRuntimeStatus()
	if warmFailView.State != "error" || warmFailView.Error == "" || strings.Contains(warmFailView.Error, "sk-warmup-secret-111") {
		t.Fatalf("expected sanitized error state after warmup error on ready sidecar, got %+v", warmFailView)
	}

	// Non-OK WarmupOutcome surfaces concise friendly Chinese text and never leaks raw error details.
	warmer.mu.Lock()
	warmer.err = nil
	warmer.out = &voice.WarmupOutcome{
		OK:     false,
		Errors: map[string]string{"tts": "OOM api_key=SECRET_OUT_222"},
	}
	warmer.snap = voice.WarmupSnapshotView{State: "ready"}
	warmer.mu.Unlock()
	svc.WarmupLocalVoice(ctx)
	nonOKView := svc.VoiceRuntimeStatus()
	if nonOKView.State != "error" || !strings.Contains(nonOKView.Error, "预热未完成") || strings.Contains(nonOKView.Error, "tts:") || strings.Contains(nonOKView.Error, "SECRET_OUT_222") || strings.Contains(nonOKView.Error, "OOM") {
		t.Fatalf("expected friendly sanitized error state for non-OK WarmupOutcome, got %+v", nonOKView)
	}

	// 5. StopLocalVoice delegates to VoiceSidecarStopper, clears lastWarmupErr, and transitions status to stopped.
	svc.StopLocalVoice()
	if got := warmer.stops.Load(); got != 1 {
		t.Fatalf("expected StopLocalVoice to invoke Stop() once, got %d", got)
	}
	if stoppedView := svc.VoiceRuntimeStatus(); stoppedView.State != "stopped" || stoppedView.Error != "" {
		t.Fatalf("expected clean stopped state after StopLocalVoice, got %+v", stoppedView)
	}

	// 6. Snapshot error state sanitizes secret token before returning.
	warmer.setSnapshot(voice.WarmupSnapshotView{
		State: "error",
		Error: "sidecar crashed api_key=SECRET_TOKEN_XYZ",
	})
	errView := svc.VoiceRuntimeStatus()
	if errView.State != "error" || errView.Error == "" || strings.Contains(errView.Error, "SECRET_TOKEN_XYZ") {
		t.Fatalf("expected sanitized error VoiceRuntimeStatus, got %+v", errView)
	}

	// 7. When no local voice weights are active (e.g. api/disabled), WarmupLocalVoice skips without
	// reporting "warming" and clears any stale lastWarmupErr.
	warmer.mu.Lock()
	warmer.err = errors.New("stale warmup error")
	warmer.snap = voice.WarmupSnapshotView{State: "ready"}
	warmer.mu.Unlock()
	svc.WarmupLocalVoice(ctx)
	if stView := svc.VoiceRuntimeStatus(); stView.State != "error" {
		t.Fatalf("expected error before switching slot to disabled, got %+v", stView)
	}
	if _, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{Mode: "disabled"}); err != nil {
		t.Fatalf("disable tts slot: %v", err)
	}
	if _, err := svc.UpdateConfig(ctx, "stt", protocol.UpdateSensoryRequest{Mode: "disabled"}); err != nil {
		t.Fatalf("disable stt slot: %v", err)
	}
	svc.WarmupLocalVoice(ctx)
	if stView := svc.VoiceRuntimeStatus(); stView.State != "ready" || stView.Error != "" {
		t.Fatalf("expected stale lastWarmupErr cleared when no local weights need warmup, got %+v", stView)
	}
}

func TestVoiceLifecycleCoordinatorRapidToggleConcurrencyAndShutdown(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	// 1. Initially disabled: repeated Notify() must never call Warmup or Stop (protects Studio manual TTS tests).
	t.Run("disabled_never_stops_or_warms", func(t *testing.T) {
		var warmCalls, stopCalls atomic.Int32
		ctx, cancel := context.WithCancel(context.Background())
		coord := NewVoiceLifecycleCoordinator(VoiceLifecycleConfig{
			Debounce:       5 * time.Millisecond,
			InitialEnabled: false,
			IsEnabled:      func() bool { return false },
			Warmup:         func(context.Context) { warmCalls.Add(1) },
			Stop:           func() { stopCalls.Add(1) },
			Logger:         logger,
		})
		coord.Start(ctx)
		for range 5 {
			coord.Notify()
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
		coord.Wait()
		if warmCalls.Load() != 0 || stopCalls.Load() != 0 {
			t.Fatalf("disabled coordinator must never invoke Warmup/Stop, got warm=%d stop=%d", warmCalls.Load(), stopCalls.Load())
		}
	})

	// 2. Rapid on->off within debounce window cancels without launching Warmup or calling Stop.
	t.Run("debounce_cancels_quick_toggle", func(t *testing.T) {
		var enabled atomic.Bool
		var warmCalls, stopCalls atomic.Int32
		ctx, cancel := context.WithCancel(context.Background())
		coord := NewVoiceLifecycleCoordinator(VoiceLifecycleConfig{
			Debounce:       60 * time.Millisecond,
			InitialEnabled: false,
			IsEnabled:      func() bool { return enabled.Load() },
			Warmup:         func(context.Context) { warmCalls.Add(1) },
			Stop:           func() { stopCalls.Add(1) },
			Logger:         logger,
		})
		coord.Start(ctx)
		enabled.Store(true)
		coord.Notify()
		time.Sleep(15 * time.Millisecond)
		enabled.Store(false)
		coord.Notify()
		time.Sleep(90 * time.Millisecond)
		cancel()
		coord.Wait()
		if warmCalls.Load() != 0 || stopCalls.Load() != 0 {
			t.Fatalf("quick toggle inside debounce must skip Warmup & Stop, got warm=%d stop=%d", warmCalls.Load(), stopCalls.Load())
		}
	})

	// 3. Rapid toggle on -> off -> on -> off -> on with slow Warmup and slow Stop:
	// Warmup and Stop must NEVER overlap, and final desired=true must converge to a completed Warmup.
	t.Run("rapid_toggle_serial_and_converges", func(t *testing.T) {
		var (
			enabled       atomic.Bool
			activeOps     atomic.Int32
			overlapSeen   atomic.Bool
			warmStarted   atomic.Int32
			warmCompleted atomic.Int32
			stopCount     atomic.Int32
		)
		firstWarmEntered := make(chan struct{})
		firstStopEntered := make(chan struct{})
		finalWarmDone := make(chan struct{})
		var firstWarmOnce, firstStopOnce, finalDoneOnce sync.Once

		ctx, cancel := context.WithCancel(context.Background())
		coord := NewVoiceLifecycleCoordinator(VoiceLifecycleConfig{
			Debounce:       5 * time.Millisecond,
			InitialEnabled: false,
			IsEnabled:      func() bool { return enabled.Load() },
			Warmup: func(wCtx context.Context) {
				if activeOps.Add(1) > 1 {
					overlapSeen.Store(true)
				}
				defer activeOps.Add(-1)

				n := warmStarted.Add(1)
				if n == 1 {
					firstWarmOnce.Do(func() { close(firstWarmEntered) })
				}
				timer := time.NewTimer(45 * time.Millisecond)
				defer timer.Stop()
				select {
				case <-wCtx.Done():
					return
				case <-timer.C:
					warmCompleted.Add(1)
					if enabled.Load() && stopCount.Load() >= 1 {
						finalDoneOnce.Do(func() { close(finalWarmDone) })
					}
				}
			},
			Stop: func() {
				if activeOps.Add(1) > 1 {
					overlapSeen.Store(true)
				}
				defer activeOps.Add(-1)

				stopCount.Add(1)
				firstStopOnce.Do(func() { close(firstStopEntered) })
				time.Sleep(40 * time.Millisecond)
			},
			Logger: logger,
		})
		coord.Start(ctx)

		// On #1 -> wait until Warmup #1 is running.
		enabled.Store(true)
		coord.Notify()
		select {
		case <-firstWarmEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for first Warmup to enter")
		}

		// Off #1 -> wait until Stop #1 begins (proving Warmup #1 was cancelled & joined first).
		enabled.Store(false)
		coord.Notify()
		select {
		case <-firstStopEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for Stop after disabling voice")
		}

		// While Stop #1 is still sleeping, fire rapid on -> off -> on from concurrent callers.
		var burstWG sync.WaitGroup
		for _, target := range []bool{true, false, true} {
			enabled.Store(target)
			burstWG.Add(1)
			go func() {
				defer burstWG.Done()
				coord.Notify()
			}()
			time.Sleep(4 * time.Millisecond)
		}
		enabled.Store(true)
		coord.Notify()
		burstWG.Wait()

		select {
		case <-finalWarmDone:
		case <-time.After(3 * time.Second):
			t.Fatalf("coordinator stuck after rapid toggle; expected final Warmup to complete (warmStarted=%d warmCompleted=%d stopCount=%d)",
				warmStarted.Load(), warmCompleted.Load(), stopCount.Load())
		}

		cancel()
		coord.Wait()

		if overlapSeen.Load() {
			t.Fatalf("detected concurrent overlap between Warmup and Stop")
		}
		if warmCompleted.Load() < 1 || stopCount.Load() < 1 {
			t.Fatalf("expected >=1 stop and >=1 completed final warmup, got warmCompleted=%d stopCount=%d",
				warmCompleted.Load(), stopCount.Load())
		}
	})

	// 4. Canceling ctx immediately unblocks an in-flight Warmup and Wait() exits cleanly.
	t.Run("ctx_cancel_clean_shutdown", func(t *testing.T) {
		entered := make(chan struct{})
		ctx, cancel := context.WithCancel(context.Background())
		coord := NewVoiceLifecycleCoordinator(VoiceLifecycleConfig{
			Debounce:       0,
			InitialEnabled: true,
			IsEnabled:      func() bool { return true },
			Warmup: func(wCtx context.Context) {
				close(entered)
				<-wCtx.Done()
			},
			Stop:   func() {},
			Logger: logger,
		})
		coord.Start(ctx)
		coord.Notify()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for Warmup to start")
		}
		cancel()
		done := make(chan struct{})
		go func() {
			coord.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("Wait() did not return promptly after ctx cancellation")
		}
	})

	// 5. Phase reports "stopping" synchronously on disable Notify() and stays "stopping" until Stop() finishes releasing resources.
	t.Run("stopping_phase_held_until_stop_releases_resources", func(t *testing.T) {
		var enabled atomic.Bool
		enabled.Store(true)
		stopEntered := make(chan struct{})
		stopRelease := make(chan struct{})
		warmDone := make(chan struct{})

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		coord := NewVoiceLifecycleCoordinator(VoiceLifecycleConfig{
			Debounce:       0,
			InitialEnabled: true,
			IsEnabled:      func() bool { return enabled.Load() },
			Warmup: func(context.Context) {
				close(warmDone)
			},
			Stop: func() {
				close(stopEntered)
				<-stopRelease
			},
			Logger: logger,
		})
		coord.Start(ctx)
		coord.Notify()
		select {
		case <-warmDone:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for initial warmup")
		}

		// Disable voice: Notify() must synchronously mark phase="stopping" before Stop() completes.
		enabled.Store(false)
		coord.Notify()
		if got := coord.Phase(); got != "stopping" {
			t.Fatalf("expected synchronous phase=stopping immediately after disable Notify(), got %q", got)
		}

		select {
		case <-stopEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for Stop() to enter")
		}
		if got := coord.Phase(); got != "stopping" {
			t.Fatalf("expected phase=stopping while Stop() is still releasing resources, got %q", got)
		}

		// Service.VoiceRuntimeStatus must also surface "stopping" while coordinator is releasing.
		svc := NewService(nil, nil, nil, logger)
		svc.SetLifecyclePhaseProvider(coord.Phase)
		if st := svc.VoiceRuntimeStatus(); st.State != "stopping" {
			t.Fatalf("expected VoiceRuntimeStatus=stopping during resource release, got %+v", st)
		}

		close(stopRelease)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if coord.Phase() == "" && svc.VoiceRuntimeStatus().State == "stopped" {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if got := coord.Phase(); got != "" {
			t.Fatalf("expected empty phase after Stop() finishes, got %q", got)
		}
		if st := svc.VoiceRuntimeStatus(); st.State != "stopped" {
			t.Fatalf("expected VoiceRuntimeStatus=stopped after release finishes, got %+v", st)
		}

		cancel()
		coord.Wait()
	})

	// 6. MarkTransition and concurrent Notify() during an active Warmup never wedge phase="stopping"
	// and never regress an already-warmed ready coordinator back to "starting".
	t.Run("mark_transition_and_notify_during_warmup_never_wedges_stopping", func(t *testing.T) {
		var enabled atomic.Bool
		enabled.Store(true)
		warmEntered := make(chan struct{})
		warmRelease := make(chan struct{})
		var warmOnce sync.Once

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		coord := NewVoiceLifecycleCoordinator(VoiceLifecycleConfig{
			Debounce:       0,
			InitialEnabled: true,
			IsEnabled:      func() bool { return enabled.Load() },
			Warmup: func(wCtx context.Context) {
				warmOnce.Do(func() { close(warmEntered) })
				select {
				case <-wCtx.Done():
				case <-warmRelease:
				}
			},
			Stop:   func() {},
			Logger: logger,
		})
		coord.Start(ctx)
		coord.Notify()
		select {
		case <-warmEntered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for warmup to enter")
		}

		// Simulate a race where stale MarkTransition(false) + Notify() arrive while desired remains enabled=true.
		var raceWG sync.WaitGroup
		for range 4 {
			raceWG.Add(1)
			go func() {
				defer raceWG.Done()
				coord.MarkTransition(false)
				coord.Notify()
				coord.MarkTransition(true)
				coord.Notify()
			}()
		}
		raceWG.Wait()

		// Release warmup; coordinator must reconcile cleanly back to empty phase (never wedged in "stopping").
		close(warmRelease)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if coord.Phase() == "" {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if got := coord.Phase(); got != "" {
			t.Fatalf("expected phase to settle to empty after concurrent Notify/MarkTransition, wedged at %q", got)
		}

		// Repeated Notify() while already active and warmed must keep phase empty (no ready -> starting flicker).
		coord.Notify()
		if got := coord.Phase(); got != "" {
			t.Fatalf("expected already-active coordinator Notify() to keep empty phase, got %q", got)
		}

		cancel()
		coord.Wait()
	})
}

type blockingLocalTTS struct {
	started chan struct{}
}

func (b *blockingLocalTTS) Synthesize(ctx context.Context, _ tts.SynthesizeRequest) (tts.SynthesizeResult, error) {
	select {
	case b.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return tts.SynthesizeResult{}, ctx.Err()
}

func (b *blockingLocalTTS) SynthesizeStream(ctx context.Context, _ tts.SynthesizeRequest) (tts.StreamSynthesizeResult, error) {
	select {
	case b.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return tts.StreamSynthesizeResult{}, ctx.Err()
}

type stubWarmerInterrupter struct {
	hits atomic.Int32
}

func (w *stubWarmerInterrupter) Warmup(_ context.Context, _ voice.WarmupPayload) (voice.WarmupOutcome, error) {
	return voice.WarmupOutcome{OK: true}, nil
}

func (w *stubWarmerInterrupter) InterruptTTS(_ context.Context) (bool, error) {
	w.hits.Add(1)
	return true, nil
}

func TestSensoryInterruptTTSAbortsInFlightOpAndForwardsInterrupter(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	demoDir := filepath.Join(root, "packs", "local-demo")
	if err := os.MkdirAll(demoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(demoDir, "ref.wav"), testWAVBytes(16000, 1000), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(demoDir, "manifest.json"), []byte(`{"id":"local-demo","voice":{"refAudio":"ref.wav","refText":"测试"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ttsWeight := filepath.Join(root, "models", "tts", "model.safetensors")
	if err := os.MkdirAll(filepath.Dir(ttsWeight), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ttsWeight, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       filepath.Join(root, ".runtime"),
		DefaultModelsDir: filepath.Join(root, "models"),
		ModelCatalog: []modelmgr.CatalogItem{
			{ID: protocol.DefaultTTSModelID, Kind: modelmgr.KindModel, Slot: "tts", Name: "Qwen3-TTS", Version: "v1", RelPath: "tts/model.safetensors"},
		},
	}, st, logger)
	defer mgr.Shutdown()

	blockingTTS := &blockingLocalTTS{started: make(chan struct{}, 2)}
	interrupter := &stubWarmerInterrupter{}
	packLoader := pack.NewLoader(filepath.Join(root, "packs"), st)
	if _, err := packLoader.SetActivePack(ctx, "local-demo"); err != nil {
		t.Fatalf("activate local-demo pack: %v", err)
	}
	svc := NewService(st, mgr, nil, logger)
	svc.SetVoiceRuntime(packLoader, nil, nil, blockingTTS, nil)
	svc.SetVoiceWarmer(interrupter)
	if _, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{Mode: "local", ProviderID: protocol.DefaultTTSModelID}); err != nil {
		t.Fatalf("set tts local: %v", err)
	}

	synthErrCh := make(chan error, 1)
	go func() {
		_, _, sErr := svc.Synthesize(ctx, "正在播报中", "zh", "")
		synthErrCh <- sErr
	}()
	streamErrCh := make(chan error, 1)
	go func() {
		_, _, sErr := svc.SynthesizeStream(ctx, "流式播报中", "zh", "", 4)
		streamErrCh <- sErr
	}()
	for range 2 {
		select {
		case <-blockingTTS.started:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for blocking TTS ops to enter")
		}
	}

	// Verify InterruptTTS and IsSlotLocalCached do not deadlock even if configs.mu is held concurrently.
	svc.configs.mu.Lock()
	localCached := svc.IsSlotLocalCached("tts")
	interrupted := svc.InterruptTTS(ctx)
	svc.configs.mu.Unlock()

	if !localCached {
		t.Fatalf("expected IsSlotLocalCached(\"tts\") to remain true while configs.mu is held")
	}

	if !interrupted {
		t.Fatalf("expected InterruptTTS to return true for active ops")
	}
	if interrupter.hits.Load() != 1 {
		t.Fatalf("expected VoiceTTSInterrupter called once, got %d", interrupter.hits.Load())
	}
	for name, ch := range map[string]chan error{"Synthesize": synthErrCh, "SynthesizeStream": streamErrCh} {
		select {
		case gotErr := <-ch:
			if !errors.Is(gotErr, ErrTTSInterrupted) {
				t.Fatalf("expected %s to return ErrTTSInterrupted, got %v", name, gotErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for %s to abort after InterruptTTS", name)
		}
	}
}

type recordingLocalTTS struct {
	mu           sync.Mutex
	synthReqs    []tts.SynthesizeRequest
	streamReqs   []tts.SynthesizeRequest
	wav          []byte
}

func (r *recordingLocalTTS) Synthesize(_ context.Context, req tts.SynthesizeRequest) (tts.SynthesizeResult, error) {
	r.mu.Lock()
	r.synthReqs = append(r.synthReqs, req)
	r.mu.Unlock()
	return tts.SynthesizeResult{
		Audio:           r.wav,
		MimeType:        "audio/wav",
		SampleRate:      24000,
		AudioDurationMS: 1000,
		FirstAudioMS:    220,
		LatencyMS:       260,
		Device:          "rocm-graph",
	}, nil
}

func (r *recordingLocalTTS) SynthesizeStream(_ context.Context, req tts.SynthesizeRequest) (tts.StreamSynthesizeResult, error) {
	r.mu.Lock()
	r.streamReqs = append(r.streamReqs, req)
	r.mu.Unlock()
	return tts.StreamSynthesizeResult{
		Body:         io.NopCloser(bytes.NewReader([]byte{0x11, 0x22, 0x33, 0x44})),
		MimeType:     "audio/pcm",
		SampleRate:   24000,
		Channels:     1,
		SampleFormat: "s16le",
		Device:       "rocm-graph",
	}, nil
}

type panicVoiceRefResolver struct {
	calls atomic.Int32
}

func (p *panicVoiceRefResolver) ResolveActiveVoice(_ context.Context) (pack.VoiceRef, error) {
	p.calls.Add(1)
	return pack.VoiceRef{RefAudioPath: "/evil/should/not/be/called.wav", RefText: "forbidden"}, nil
}

func TestCustomVoiceLocalSynthesizeStreamAndWarmupWithoutRefWav(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// Seed a fine-tuned custom_voice model directory with model-meta.json defaultSpeaker.
	cvDir := filepath.Join(root, "models", "tts", "voice-v6")
	if err := os.MkdirAll(filepath.Join(cvDir, "speech_tokenizer"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cvDir, "model.safetensors"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cvDir, "speech_tokenizer", "model.safetensors"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cvDir, "config.json"), []byte(`{
		"tts_model_type": "custom_voice",
		"talker_config": {"spk_id": {"alpha_slot": 3000, "beta_slot": 3001}}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cvDir, "model-meta.json"), []byte(`{
		"defaultSpeaker": "beta_slot"
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Also seed a base model directory for negative regression verification.
	baseDir := filepath.Join(root, "models", "tts", "qwen3-base")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "model.safetensors"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "config.json"), []byte(`{"tts_model_type": "base"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       rtDir,
		DefaultModelsDir: filepath.Join(root, "models"),
		ModelCatalog: []modelmgr.CatalogItem{
			{ID: "local-tts-voice-v6", Kind: modelmgr.KindModel, Slot: "tts", Name: "Voice v6", Version: "v6", RelPath: "tts/voice-v6/model.safetensors"},
			{ID: "qwen3-base", Kind: modelmgr.KindModel, Slot: "tts", Name: "Base", Version: "v1", RelPath: "tts/qwen3-base/model.safetensors"},
		},
	}, st, logger)
	defer mgr.Shutdown()

	recorder := &recordingLocalTTS{wav: testWAVBytes(24000, 1000)}
	warmer := &recordingVoiceWarmer{
		outcome: voice.WarmupOutcome{
			OK:        true,
			ElapsedMS: 80,
			TTSDevice: "rocm-graph",
			Warmed:    map[string]bool{"tts": true, "customVoice": true},
		},
	}

	// Attach a spy packs resolver to PROVE custom_voice completely skips packs.ResolveActiveVoice!
	spyPacks := &panicVoiceRefResolver{}
	svc := NewService(st, mgr, nil, logger)
	svc.SetVoiceRuntime(spyPacks, nil, nil, recorder, nil)
	svc.SetVoiceWarmer(warmer)

	// Seed a stale API voice ("alloy") in cfg.Voice to verify invalid speaker falls back to defaultSpeaker ("beta_slot").
	if _, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{
		Mode:       "local",
		ProviderID: "local-tts-voice-v6",
		Voice:      "alloy",
	}); err != nil {
		t.Fatalf("update tts custom_voice config: %v", err)
	}

	// 1. WarmupLocalVoice ignores stale cfg.Voice ("alloy") -> uses defaultSpeaker ("beta_slot"), never calls packs.
	svc.WarmupLocalVoice(ctx)
	if len(warmer.payloads) != 1 {
		t.Fatalf("expected 1 warmup payload, got %d", len(warmer.payloads))
	}
	if warmer.payloads[0].TTSModelDir != cvDir || warmer.payloads[0].TTSSpeaker != "beta_slot" || warmer.payloads[0].RefAudioPath != "" || warmer.payloads[0].RefText != "" {
		t.Fatalf("unexpected custom_voice warmup payload: %+v", warmer.payloads[0])
	}

	// 2. Synthesize validates speaker against model speakers: stale cfg.Voice -> beta_slot; valid cfg.Voice -> alpha_slot;
	// case-insensitive voiceOverride -> beta_slot; unknown voiceOverride -> falls back to valid cfg.Voice (alpha_slot).
	if _, mode, err := svc.Synthesize(ctx, "过滤无效默认音色", "zh", ""); err != nil || mode != "local" {
		t.Fatalf("custom_voice Synthesize stale voice fallback failed: mode=%q err=%v", mode, err)
	}
	if _, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{
		Mode:       "local",
		ProviderID: "local-tts-voice-v6",
		Voice:      "alpha_slot",
	}); err != nil {
		t.Fatalf("update tts cfg.Voice: %v", err)
	}
	svc.WarmupLocalVoice(ctx)
	if len(warmer.payloads) != 2 || warmer.payloads[1].TTSSpeaker != "alpha_slot" || warmer.payloads[1].RefAudioPath != "" {
		t.Fatalf("expected warmup TTSSpeaker=alpha_slot with empty RefAudioPath, got %+v", warmer.payloads)
	}
	if _, _, err := svc.Synthesize(ctx, "配置合法音色", "zh", ""); err != nil {
		t.Fatalf("custom_voice Synthesize cfg.Voice failed: %v", err)
	}
	if _, _, err := svc.Synthesize(ctx, "大小写覆盖音色", "zh", "BETA_SLOT"); err != nil {
		t.Fatalf("custom_voice Synthesize voiceOverride failed: %v", err)
	}
	if _, _, err := svc.Synthesize(ctx, "未知覆盖回退配置音色", "zh", "unknown_voice"); err != nil {
		t.Fatalf("custom_voice Synthesize unknown override fallback failed: %v", err)
	}

	if len(recorder.synthReqs) != 4 {
		t.Fatalf("expected 4 synth calls, got %d", len(recorder.synthReqs))
	}
	wantVoices := []string{"beta_slot", "alpha_slot", "beta_slot", "alpha_slot"}
	for i, want := range wantVoices {
		req := recorder.synthReqs[i]
		if req.ModelDir != cvDir || req.ModelType != "custom_voice" || req.RefAudioPath != "" || req.RefText != "" || req.Voice != want {
			t.Fatalf("synthReq[%d] = %+v, want ModelDir=%q ModelType=custom_voice RefAudioPath=\"\" Voice=%q", i, req, cvDir, want)
		}
	}

	// 3. SynthesizeStream enters low-latency StreamProvider without calling packs and forwards Speaker + ModelType.
	streamRes, mode, err := svc.SynthesizeStream(ctx, "流式覆盖音色", "zh", "beta_slot", 6)
	if err != nil || mode != "local" || streamRes.MimeType != "audio/pcm" || streamRes.SampleFormat != "s16le" {
		t.Fatalf("custom_voice SynthesizeStream failed: res=%+v mode=%q err=%v", streamRes, mode, err)
	}
	pcm, _ := io.ReadAll(streamRes.Body)
	_ = streamRes.Body.Close()
	if !bytes.Equal(pcm, []byte{0x11, 0x22, 0x33, 0x44}) {
		t.Fatalf("unexpected custom_voice stream bytes: %v", pcm)
	}
	if len(recorder.streamReqs) != 1 || recorder.streamReqs[0].Voice != "beta_slot" || recorder.streamReqs[0].ModelType != "custom_voice" || recorder.streamReqs[0].RefAudioPath != "" || recorder.streamReqs[0].ChunkSize != 6 {
		t.Fatalf("unexpected custom_voice streamReq: %+v", recorder.streamReqs)
	}
	if got := spyPacks.calls.Load(); got != 0 {
		t.Fatalf("custom_voice paths must NEVER invoke packs.ResolveActiveVoice, got %d calls", got)
	}

	// 4. Base model with packs=nil still strictly rejects missing packs / ref.wav on both Synthesize and SynthesizeStream.
	svc.SetVoiceRuntime(nil, nil, nil, recorder, nil)
	if _, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{
		Mode:       "local",
		ProviderID: "qwen3-base",
	}); err != nil {
		t.Fatalf("switch to base model: %v", err)
	}
	if _, _, err := svc.Synthesize(ctx, "基础模型缺干声", "zh", ""); err == nil {
		t.Fatalf("expected base Synthesize without packs to fail")
	}
	if _, _, err := svc.SynthesizeStream(ctx, "基础模型流式缺干声", "zh", "", 4); err == nil {
		t.Fatalf("expected base SynthesizeStream without packs to fail")
	}
}

type fakeSplitVoiceRuntime struct {
	mu          sync.Mutex
	role        string
	state       string
	warmed      map[string]bool
	ttsDevice   string
	warmupCalls int
	stopCalls   int
	armedTTLs   []time.Duration
	clearCalls  int
}

func (f *fakeSplitVoiceRuntime) Warmup(_ context.Context, payload voice.WarmupPayload) (voice.WarmupOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.warmupCalls++
	f.state = "ready"
	if f.warmed == nil {
		f.warmed = make(map[string]bool)
	}
	if payload.TTSModelDir != "" {
		f.warmed["tts"] = true
	}
	if payload.STTModelDir != "" {
		f.warmed["stt"] = true
	}
	if payload.TurnModelPath != "" {
		f.warmed["turn"] = true
	}
	outWarmed := make(map[string]bool, len(f.warmed))
	for k, v := range f.warmed {
		outWarmed[k] = v
	}
	return voice.WarmupOutcome{
		OK:        true,
		ElapsedMS: 10,
		TTSDevice: f.ttsDevice,
		Warmed:    outWarmed,
	}, nil
}

func (f *fakeSplitVoiceRuntime) WarmupSnapshot() voice.WarmupSnapshotView {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := make(map[string]bool, len(f.warmed))
	for k, v := range f.warmed {
		w[k] = v
	}
	return voice.WarmupSnapshotView{
		State:     f.state,
		Warmed:    w,
		TTSDevice: f.ttsDevice,
	}
}

func (f *fakeSplitVoiceRuntime) Stop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCalls++
	f.state = "stopped"
	f.warmed = nil
}

func (f *fakeSplitVoiceRuntime) ArmIdleStop(ttl time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.armedTTLs = append(f.armedTTLs, ttl)
}

func (f *fakeSplitVoiceRuntime) ClearIdleStopOverride() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clearCalls++
}

func TestSplitVoiceRuntimesIndependentLifecycleZeroFlickerAndAdHocIdleRelease(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// Seed local custom_voice TTS + local STT model weights.
	cvDir := filepath.Join(root, "models", "tts", "voice-v6")
	if err := os.MkdirAll(filepath.Join(cvDir, "speech_tokenizer"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"model.safetensors", "speech_tokenizer/model.safetensors"} {
		if err := os.WriteFile(filepath.Join(cvDir, filepath.FromSlash(rel)), []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cvDir, "config.json"), []byte(`{"tts_model_type":"custom_voice","talker_config":{"spk_id":{"kui":3000}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sttDir := filepath.Join(root, "models", "stt", "sensevoice")
	if err := os.MkdirAll(sttDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sttDir, "model.int8.onnx"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr := modelmgr.NewManager(modelmgr.Config{
		BaseDir:          root,
		RuntimeDir:       filepath.Join(root, ".runtime"),
		DefaultModelsDir: filepath.Join(root, "models"),
		ModelCatalog: []modelmgr.CatalogItem{
			{ID: "local-tts-v6", Kind: modelmgr.KindModel, Slot: "tts", Name: "TTS", Version: "v6", RelPath: "tts/voice-v6/model.safetensors"},
			{ID: "sensevoice-small", Kind: modelmgr.KindModel, Slot: "stt", Name: "STT", Version: "v1", RelPath: "stt/sensevoice/model.int8.onnx"},
		},
	}, st, logger)
	defer mgr.Shutdown()

	ttsRT := &fakeSplitVoiceRuntime{role: "tts", state: "stopped", ttsDevice: "rocm-graph"}
	sttRT := &fakeSplitVoiceRuntime{role: "cpu", state: "stopped"}
	ttsProv := &recordingLocalTTS{wav: testWAVBytes(24000, 500)}

	var featuresMu sync.Mutex
	features := protocol.CompanionFeatures{VoiceSpeakEnabled: false, VoiceCallEnabled: true}

	svc := NewService(st, mgr, nil, logger)
	svc.SetVoiceRuntime(nil, nil, nil, ttsProv, nil)
	svc.SetSplitVoiceRuntimes(ttsRT, sttRT)
	svc.SetFeatureStateProvider(func() protocol.CompanionFeatures {
		featuresMu.Lock()
		defer featuresMu.Unlock()
		return features
	})

	if _, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{Mode: "local", ProviderID: "local-tts-v6"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateConfig(ctx, "stt", protocol.UpdateSensoryRequest{Mode: "local", ProviderID: "sensevoice-small"}); err != nil {
		t.Fatal(err)
	}

	// 1. WarmupLocalSTT warms ONLY CPU STT runtime (never touches GPU TTS).
	svc.WarmupLocalSTT(ctx)
	if sttRT.warmupCalls != 1 || ttsRT.warmupCalls != 0 {
		t.Fatalf("expected WarmupLocalSTT to warm only STT (stt=%d tts=%d)", sttRT.warmupCalls, ttsRT.warmupCalls)
	}
	// Repeating WarmupLocalSTT when already ready & warmed for identical payload is a zero-flicker no-op.
	var stateEvents atomic.Int32
	svc.SetOnStateChange(func() { stateEvents.Add(1) })
	svc.WarmupLocalSTT(ctx)
	if sttRT.warmupCalls != 1 || stateEvents.Load() != 0 {
		t.Fatalf("expected idempotent zero-flicker WarmupLocalSTT, warmupCalls=%d events=%d", sttRT.warmupCalls, stateEvents.Load())
	}

	// 2. WarmupLocalTTS warms ONLY GPU TTS, and StopLocalTTS stops ONLY GPU TTS while STT stays ready.
	svc.WarmupLocalTTS(ctx)
	if ttsRT.warmupCalls != 1 || sttRT.warmupCalls != 1 {
		t.Fatalf("expected WarmupLocalTTS to warm only TTS (tts=%d stt=%d)", ttsRT.warmupCalls, sttRT.warmupCalls)
	}
	svc.StopLocalTTS()
	if ttsRT.stopCalls != 1 || sttRT.stopCalls != 0 {
		t.Fatalf("StopLocalTTS must stop only TTS (ttsStops=%d sttStops=%d)", ttsRT.stopCalls, sttRT.stopCalls)
	}
	status := svc.VoiceRuntimeStatus()
	if status.TTS == nil || status.STT == nil || status.TTS.State != "stopped" || status.STT.State != "ready" {
		t.Fatalf("expected split status TTS=stopped STT=ready, got %+v", status)
	}

	// 3. Ad-hoc TestSlotWithOptions("tts") while VoiceSpeakEnabled=false arms 60s short idle release.
	ttsRT.mu.Lock()
	ttsRT.state = "ready"
	ttsRT.mu.Unlock()
	res, err := svc.TestSlotWithOptions(ctx, "tts", protocol.SensoryTestRequest{Text: "试听一下"})
	if err != nil || !res.OK {
		t.Fatalf("expected ad-hoc TTS test to succeed, got res=%+v err=%v", res, err)
	}
	if len(ttsRT.armedTTLs) != 1 || ttsRT.armedTTLs[0] != adHocTestIdleReleaseTTL {
		t.Fatalf("expected 60s ad-hoc idle release armed when VoiceSpeakEnabled=false, got %v", ttsRT.armedTTLs)
	}

	// When VoiceSpeakEnabled=true, TestSlotWithOptions must NOT arm a short idle override.
	featuresMu.Lock()
	features.VoiceSpeakEnabled = true
	featuresMu.Unlock()
	if _, err := svc.TestSlotWithOptions(ctx, "tts", protocol.SensoryTestRequest{Text: "已开启时试听"}); err != nil {
		t.Fatalf("active TTS test failed: %v", err)
	}
	if len(ttsRT.armedTTLs) != 1 {
		t.Fatalf("active VoiceSpeakEnabled=true must not arm short idle stop, got %v", ttsRT.armedTTLs)
	}

	// 4. Switching TTS slot from local to api actively stops local TTS without disturbing local STT.
	if _, err := svc.UpdateConfig(ctx, "tts", protocol.UpdateSensoryRequest{
		Mode:     "api",
		Endpoint: "https://api.openai.com/v1/audio/speech",
		Model:    "tts-1",
	}); err != nil {
		t.Fatalf("switch tts to api: %v", err)
	}
	if ttsRT.stopCalls != 2 || sttRT.stopCalls != 0 {
		t.Fatalf("switching tts from local->api must stop only TTS (ttsStops=%d sttStops=%d)", ttsRT.stopCalls, sttRT.stopCalls)
	}
}
