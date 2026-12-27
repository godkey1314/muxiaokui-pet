package tts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muxiaokui-companion/internal/provider/voice"
)

func buildMinimalWAV(sampleRate uint32, durationMS int) []byte {
	numSamples := int(sampleRate) * durationMS / 1000
	dataSize := uint32(numSamples * 2) // 16-bit mono
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))            // PCM
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))            // mono
	_ = binary.Write(&buf, binary.LittleEndian, sampleRate)           // sample rate
	_ = binary.Write(&buf, binary.LittleEndian, sampleRate*2)         // byte rate
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))            // block align
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))           // bits per sample
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, dataSize)
	buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

func TestOpenAIProviderSynthesizeWAVAndErrors(t *testing.T) {
	wavBytes := buildMinimalWAV(24000, 1500)
	var (
		gotPath  string
		gotAuth  string
		gotBody  map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path == "/json-instead-of-audio" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"error":{"message":"quota exceeded for token=secret999"}}`))
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(wavBytes)
	}))
	defer srv.Close()

	provider := NewOpenAIProvider(nil)
	res, err := provider.Synthesize(context.Background(), SynthesizeRequest{
		Text:     "你好，沐小葵",
		Endpoint: srv.URL + "/v1",
		Model:    "tts-1-hd",
		Voice:    "nova",
		APIKey:   "sk-tts-secret-4321",
	})
	if err != nil {
		t.Fatalf("synthesize failed: %v", err)
	}
	if gotPath != "/v1/audio/speech" || gotAuth != "Bearer sk-tts-secret-4321" {
		t.Fatalf("unexpected request: path=%q auth=%q", gotPath, gotAuth)
	}
	if gotBody["model"] != "tts-1-hd" || gotBody["voice"] != "nova" || gotBody["input"] != "你好，沐小葵" {
		t.Fatalf("unexpected json body: %+v", gotBody)
	}
	if res.MimeType != "audio/wav" || res.SampleRate != 24000 || res.AudioDurationMS != 1500 || len(res.Audio) != len(wavBytes) {
		t.Fatalf("unexpected wav metadata: mime=%q sr=%d dur=%dms bytes=%d", res.MimeType, res.SampleRate, res.AudioDurationMS, len(res.Audio))
	}

	// JSON response on 200 must be rejected and redacted.
	_, err = provider.Synthesize(context.Background(), SynthesizeRequest{
		Text:     "测试",
		Endpoint: srv.URL + "/json-instead-of-audio",
	})
	if err == nil || strings.Contains(err.Error(), "secret999") {
		t.Fatalf("expected sanitized error for non-audio JSON body, got %v", err)
	}
}

func TestResolveSpeechURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://api.openai.com/v1", "https://api.openai.com/v1/audio/speech"},
		{"https://api.openai.com", "https://api.openai.com/audio/speech"},
		{"https://api.openai.com/v1/audio/speech", "https://api.openai.com/v1/audio/speech"},
		{"https://tts.local/custom/speak", "https://tts.local/custom/speak"},
	}
	for _, tc := range cases {
		got, err := ResolveSpeechURL(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("ResolveSpeechURL(%q) = (%q, %v), want %q", tc.in, got, err, tc.want)
		}
	}
}

type recordingLocalSidecar struct {
	lastSynth  voice.SynthesizePayload
	lastStream voice.SynthesizePayload
	synthHits  int
	streamHits int
	wav        []byte
}

func (r *recordingLocalSidecar) Synthesize(_ context.Context, payload voice.SynthesizePayload) (voice.SynthesizeOutcome, error) {
	r.synthHits++
	r.lastSynth = payload
	return voice.SynthesizeOutcome{
		AudioWAV:        r.wav,
		SampleRate:      24000,
		AudioDurationMS: 1000,
		InferenceMS:     180,
		Device:          "rocm-graph",
	}, nil
}

func (r *recordingLocalSidecar) SynthesizeStream(_ context.Context, payload voice.SynthesizePayload) (voice.SynthesizeStreamOutcome, error) {
	r.streamHits++
	r.lastStream = payload
	return voice.SynthesizeStreamOutcome{
		Body:         io.NopCloser(bytes.NewReader([]byte{0x01, 0x02, 0x03, 0x04})),
		SampleRate:   24000,
		Channels:     1,
		SampleFormat: "s16le",
		Device:       "rocm-graph",
	}, nil
}

func TestCustomVoiceModelDetectionAndDefaultSpeaker(t *testing.T) {
	root := t.TempDir()

	// 1. model-meta.json defaultSpeaker takes precedence over alphabetical order when valid in spk_id.
	metaDir := filepath.Join(root, "with-meta")
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(metaDir, "config.json"), []byte(`{
		"tts_model_type": "custom_voice",
		"talker_config": {"spk_id": {"alpha": 2999, "zeta": 3001, "gamma": 3000}}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(metaDir, "model-meta.json"), []byte(`{
		"defaultSpeaker": "zeta"
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	isCustom, defSpk, speakers := InspectCustomVoiceModelDir(metaDir)
	if !isCustom || defSpk != "zeta" || len(speakers) != 3 || speakers[0] != "alpha" || speakers[2] != "zeta" {
		t.Fatalf("InspectCustomVoiceModelDir(metaDir) = (%v, %q, %v), want (true, zeta, [alpha gamma zeta])", isCustom, defSpk, speakers)
	}
	if !IsCustomVoiceModelDir(metaDir) || DefaultCustomVoiceSpeaker(metaDir) != "zeta" {
		t.Fatalf("expected helper wrappers to match InspectCustomVoiceModelDir")
	}

	// 2. Without model-meta.json (or with unknown defaultSpeaker), falls back to first sorted speaker key.
	otherDir := filepath.Join(root, "other")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherDir, "config.json"), []byte(`{
		"tts_model_type": "custom_voice",
		"talker_config": {"spk_id": {"zeta": 3001, "beta": 3000}}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherDir, "model-meta.json"), []byte(`{
		"defaultSpeaker": "nonexistent"
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsCustomVoiceModelDir(otherDir) || DefaultCustomVoiceSpeaker(otherDir) != "beta" {
		t.Fatalf("expected otherDir custom_voice to fall back to first sorted speaker beta, got %q", DefaultCustomVoiceSpeaker(otherDir))
	}

	// 2b. Official multi-speaker CustomVoice directory without model-meta.json prefers Serena over alphabetical Aiden.
	officialCVDir := filepath.Join(root, "official-cv")
	if err := os.MkdirAll(officialCVDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(officialCVDir, "config.json"), []byte(`{
		"tts_model_type": "custom_voice",
		"talker_config": {"spk_id": {"aiden": 2861, "ono_anna": 2873, "serena": 3066, "vivian": 3065}}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DefaultCustomVoiceSpeaker(officialCVDir); got != "serena" {
		t.Fatalf("expected official CustomVoice without model-meta.json to prefer serena, got %q", got)
	}

	// 3. Empty spk_id reports isCustom=true with empty defaultSpeaker and nil speakers.
	emptySpkDir := filepath.Join(root, "empty-spk")
	if err := os.MkdirAll(emptySpkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(emptySpkDir, "config.json"), []byte(`{
		"tts_model_type": "custom_voice",
		"talker_config": {"spk_id": {}}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if c, d, s := InspectCustomVoiceModelDir(emptySpkDir); !c || d != "" || len(s) != 0 {
		t.Fatalf("expected empty spk_id to return (true, \"\", nil), got (%v, %q, %v)", c, d, s)
	}

	// 4. Base model, corrupted JSON, and missing config all return false / "".
	baseDir := filepath.Join(root, "base")
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "config.json"), []byte(`{"tts_model_type": "base"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	badDir := filepath.Join(root, "bad")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "config.json"), []byte(`{not-json`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"", filepath.Join(root, "nonexistent"), baseDir, badDir} {
		if IsCustomVoiceModelDir(dir) {
			t.Fatalf("expected IsCustomVoiceModelDir(%q) == false", dir)
		}
		if got := DefaultCustomVoiceSpeaker(dir); got != "" {
			t.Fatalf("expected DefaultCustomVoiceSpeaker(%q) == \"\", got %q", dir, got)
		}
	}
}

func TestLocalProviderCustomVoiceWithoutRefAndBaseStrictRef(t *testing.T) {
	root := t.TempDir()
	cvDir := filepath.Join(root, "cv")
	baseDir := filepath.Join(root, "base")
	for _, d := range []string{cvDir, baseDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cvDir, "config.json"), []byte(`{
		"tts_model_type": "custom_voice",
		"talker_config": {"spk_id": {"muxiaokui_calm": 3000, "muxiaokui_lively": 3001}}
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(baseDir, "config.json"), []byte(`{"tts_model_type": "base"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	sidecar := &recordingLocalSidecar{wav: buildMinimalWAV(24000, 1000)}
	provider := NewLocalProvider(sidecar)
	ctx := context.Background()

	// custom_voice allows empty RefAudioPath and forwards Speaker on both Synthesize and SynthesizeStream.
	res, err := provider.Synthesize(ctx, SynthesizeRequest{
		Text:     "今天开心吗",
		ModelDir: cvDir,
		Voice:    "muxiaokui_lively",
	})
	if err != nil {
		t.Fatalf("custom_voice Synthesize without ref failed: %v", err)
	}
	if res.SampleRate != 24000 || sidecar.synthHits != 1 {
		t.Fatalf("unexpected custom_voice Synthesize result: %+v hits=%d", res, sidecar.synthHits)
	}
	if sidecar.lastSynth.RefAudioPath != "" || sidecar.lastSynth.Speaker != "muxiaokui_lively" {
		t.Fatalf("unexpected custom_voice Synthesize payload: %+v", sidecar.lastSynth)
	}

	streamRes, err := provider.SynthesizeStream(ctx, SynthesizeRequest{
		Text:      "流式合成测试",
		ModelDir:  cvDir,
		Voice:     "muxiaokui_calm",
		ChunkSize: 6,
	})
	if err != nil {
		t.Fatalf("custom_voice SynthesizeStream without ref failed: %v", err)
	}
	_, _ = io.ReadAll(streamRes.Body)
	_ = streamRes.Body.Close()
	if sidecar.streamHits != 1 || sidecar.lastStream.RefAudioPath != "" || sidecar.lastStream.Speaker != "muxiaokui_calm" || sidecar.lastStream.ChunkSize != 6 {
		t.Fatalf("unexpected custom_voice SynthesizeStream payload: %+v", sidecar.lastStream)
	}

	// Base model still strictly rejects empty RefAudioPath on both Synthesize and SynthesizeStream.
	if _, err := provider.Synthesize(ctx, SynthesizeRequest{Text: "缺干声", ModelDir: baseDir}); err == nil {
		t.Fatalf("expected base Synthesize without RefAudioPath to fail")
	}
	if _, err := provider.SynthesizeStream(ctx, SynthesizeRequest{Text: "缺干声", ModelDir: baseDir}); err == nil {
		t.Fatalf("expected base SynthesizeStream without RefAudioPath to fail")
	}
	// Base model with RefAudioPath succeeds and does not leak Voice into Speaker.
	if _, err := provider.Synthesize(ctx, SynthesizeRequest{
		Text:         "有干声",
		ModelDir:     baseDir,
		RefAudioPath: "/packs/demo/ref.wav",
		Voice:        "alloy",
	}); err != nil {
		t.Fatalf("base Synthesize with ref failed: %v", err)
	}
	if sidecar.lastSynth.Speaker != "" || sidecar.lastSynth.RefAudioPath != "/packs/demo/ref.wav" {
		t.Fatalf("expected base Synthesize to keep Speaker empty and pass RefAudioPath, got %+v", sidecar.lastSynth)
	}

	// Explicit ModelType hint avoids redundant disk reads (works even without config.json on disk).
	hintOnlyDir := filepath.Join(root, "hint-only")
	if _, err := provider.Synthesize(ctx, SynthesizeRequest{
		Text:      "显式模型类型提示",
		ModelDir:  hintOnlyDir,
		ModelType: "custom_voice",
		Voice:     "slot_a",
	}); err != nil {
		t.Fatalf("Synthesize with ModelType=custom_voice hint failed: %v", err)
	}
	if sidecar.lastSynth.Speaker != "slot_a" || sidecar.lastSynth.RefAudioPath != "" {
		t.Fatalf("unexpected hint-based payload: %+v", sidecar.lastSynth)
	}
}
