package transport

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

func makeVoiceRefRouteWAV(amplitude int16, durationMs int) []byte {
	sampleRate := 16000
	numSamples := sampleRate * durationMs / 1000
	dataLen := numSamples * 2
	buf := make([]byte, 44+dataLen)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataLen))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataLen))
	for i := 0; i < numSamples; i++ {
		val := amplitude
		if (i/20)%2 == 1 {
			val = -amplitude
		}
		binary.LittleEndian.PutUint16(buf[44+i*2:46+i*2], uint16(val))
	}
	return buf
}

func TestVoiceReferenceAudioRouteReleaseModeCSRFAndTestVoice(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	packsDir := filepath.Join(root, "packs")
	packLoader := pack.NewLoader(packsDir, st)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: false,
		Packs:        packLoader,
	})
	wavBytes := makeVoiceRefRouteWAV(2400, 800)

	// Cross-site multipart upload must be blocked before touching any test voice or pack.
	csrfBody, csrfCT := makeMultipartFileBody(t, "file", "voice.wav", wavBytes, map[string]string{"refText": "你好呀"})
	csrfReq := loopbackReq(http.MethodPost, "/api/voice/reference-audio", csrfBody)
	csrfReq.Header.Set("Content-Type", csrfCT)
	csrfReq.Header.Set("Sec-Fetch-Site", "cross-site")
	csrfRec := httptest.NewRecorder()
	mux.ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-site upload, got %d: %s", csrfRec.Code, csrfRec.Body.String())
	}
	if got := packLoader.ActivePackID(context.Background()); got != "" {
		t.Fatalf("blocked CSRF upload must not create/activate packs, got %q", got)
	}
	if entries, readErr := os.ReadDir(packsDir); readErr == nil && len(entries) != 0 {
		t.Fatalf("blocked CSRF upload must not touch packs dir, entries=%v", entries)
	}

	// Release-mode upload stores a process-scoped test voice without creating any pack.
	upBody, upCT := makeMultipartFileBody(t, "file", "voice.wav", wavBytes, map[string]string{"refText": "你好呀"})
	upReq := loopbackReq(http.MethodPost, "/api/voice/reference-audio", upBody)
	upReq.Header.Set("Content-Type", upCT)
	upRec := httptest.NewRecorder()
	mux.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusOK {
		t.Fatalf("expected 200 uploading voice reference audio, got %d: %s", upRec.Code, upRec.Body.String())
	}
	var saved protocol.CharacterPackView
	if err := json.NewDecoder(upRec.Body).Decode(&saved); err != nil {
		t.Fatalf("decode saved view: %v", err)
	}
	if saved.ID != "user-voice" || saved.Name != "我的声音" || !saved.RefAudio.Exists {
		t.Fatalf("unexpected saved test voice view: %+v", saved)
	}
	ref, err := packLoader.ResolveActiveVoice(context.Background())
	if err != nil {
		t.Fatalf("ResolveActiveVoice after upload: %v", err)
	}
	if ref.PackID != "" || ref.RefText != "你好呀" {
		t.Fatalf("unexpected resolved test voice: %+v", ref)
	}
	if _, statErr := os.Stat(ref.RefAudioPath); statErr != nil {
		t.Fatalf("expected test ref.wav on disk: %v", statErr)
	}
	if entries, readErr := os.ReadDir(packsDir); readErr != nil {
		t.Fatalf("read packs dir after upload: %v", readErr)
	} else {
		for _, ent := range entries {
			if !strings.HasPrefix(ent.Name(), ".") {
				t.Fatalf("upload must not create any pack, entries=%v", entries)
			}
		}
	}
	if !strings.HasPrefix(ref.RefAudioPath, packsDir+string(os.PathSeparator)) || !strings.Contains(ref.RefAudioPath, ".test-voice-") {
		t.Fatalf("test voice must live in packsDir dot temp dir, got %q", ref.RefAudioPath)
	}

	// Silent standard WAV returns a user-facing 400 INVALID_MEDIA without replacing the test voice.
	silentBody, silentCT := makeMultipartFileBody(t, "file", "silent.wav", makeVoiceRefRouteWAV(0, 800), nil)
	silentReq := loopbackReq(http.MethodPost, "/api/voice/reference-audio", silentBody)
	silentReq.Header.Set("Content-Type", silentCT)
	silentRec := httptest.NewRecorder()
	mux.ServeHTTP(silentRec, silentReq)
	if silentRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for silent wav, got %d: %s", silentRec.Code, silentRec.Body.String())
	}
	var errResp struct {
		Error protocol.ErrorBody `json:"error"`
	}
	if err := json.NewDecoder(silentRec.Body).Decode(&errResp); err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if errResp.Error.Code != "INVALID_MEDIA" || !strings.Contains(errResp.Error.Message, "静音") {
		t.Fatalf("unexpected silent wav error response: %+v", errResp)
	}
	if refAfter, refErr := packLoader.ResolveActiveVoice(context.Background()); refErr != nil || refAfter.RefAudioPath != ref.RefAudioPath {
		t.Fatalf("silent wav must not replace existing test voice, ref=%+v err=%v", refAfter, refErr)
	}

	// DELETE clears the test voice so local TTS falls back to the active pack reference.
	if _, createErr := packLoader.CreatePack(context.Background(), protocol.CreatePackRequest{ID: "local-muxiaokui", Name: "沐小葵"}); createErr != nil {
		t.Fatalf("create active pack: %v", createErr)
	}
	clearReq := loopbackReq(http.MethodDelete, "/api/voice/reference-audio", nil)
	clearRec := httptest.NewRecorder()
	mux.ServeHTTP(clearRec, clearReq)
	if clearRec.Code != http.StatusOK {
		t.Fatalf("expected 200 clearing test voice, got %d: %s", clearRec.Code, clearRec.Body.String())
	}
	var cleared protocol.ActivePackResponse
	if err := json.NewDecoder(clearRec.Body).Decode(&cleared); err != nil {
		t.Fatalf("decode cleared active pack: %v", err)
	}
	if cleared.ID != "local-muxiaokui" || cleared.HasTestVoice || cleared.HasRefAudio {
		t.Fatalf("expected default fallback active pack view after clear, got %+v", cleared)
	}
	if _, refErr := packLoader.ResolveActiveVoice(context.Background()); !errors.Is(refErr, pack.ErrRefAudioMissing) {
		t.Fatalf("expected pack ref missing after clear, got %v", refErr)
	}
	if _, statErr := os.Stat(ref.RefAudioPath); !os.IsNotExist(statErr) {
		t.Fatalf("clear must remove test voice file, stat err=%v", statErr)
	}

	// Non-multipart requests are rejected cleanly.
	badReq := loopbackReq(http.MethodPost, "/api/voice/reference-audio", strings.NewReader(`{"file":"x"}`))
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-multipart request, got %d: %s", badRec.Code, badRec.Body.String())
	}
}
