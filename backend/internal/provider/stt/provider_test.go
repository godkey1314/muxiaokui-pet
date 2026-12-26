package stt

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAIProviderTranscribeProtocolAndSanitization(t *testing.T) {
	var (
		gotAuth     string
		gotModel    string
		gotLang     string
		gotFileLen  int
		gotPath     string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path == "/auth-fail" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid api_key=sk-super-secret-leak"}}`))
			return
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		gotModel = r.FormValue("model")
		gotLang = r.FormValue("language")
		f, _, err := r.FormFile("file")
		if err != nil {
			http.Error(w, "missing file", http.StatusBadRequest)
			return
		}
		defer f.Close()
		b, _ := io.ReadAll(f)
		gotFileLen = len(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"今天风很轻","language":"zh"}`))
	}))
	defer srv.Close()

	provider := NewOpenAIProvider(nil)
	res, err := provider.Transcribe(context.Background(), TranscribeRequest{
		AudioWAV: []byte("RIFFfakewavpayload"),
		Filename: "sample.wav",
		Language: "zh",
		Endpoint: srv.URL + "/v1",
		Model:    "whisper-large-v3",
		APIKey:   "sk-test-key-9876",
	})
	if err != nil {
		t.Fatalf("transcribe failed: %v", err)
	}
	if gotPath != "/v1/audio/transcriptions" {
		t.Fatalf("expected /v1/audio/transcriptions, got %q", gotPath)
	}
	if gotAuth != "Bearer sk-test-key-9876" || gotModel != "whisper-large-v3" || gotLang != "zh" || gotFileLen == 0 {
		t.Fatalf("unexpected multipart payload: auth=%q model=%q lang=%q fileLen=%d", gotAuth, gotModel, gotLang, gotFileLen)
	}
	if res.Text != "今天风很轻" || res.Device != "api" {
		t.Fatalf("unexpected result: %+v", res)
	}

	// Upstream error must redact embedded secret.
	_, err = provider.Transcribe(context.Background(), TranscribeRequest{
		AudioWAV: []byte("RIFFfake"),
		Endpoint: srv.URL + "/auth-fail",
		APIKey:   "sk-super-secret-leak",
	})
	if err == nil {
		t.Fatalf("expected error on 401")
	}
	if strings.Contains(err.Error(), "sk-super-secret-leak") {
		t.Fatalf("error leaked secret: %v", err)
	}
}

func TestResolveTranscriptionsURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"https://api.openai.com/v1", "https://api.openai.com/v1/audio/transcriptions"},
		{"https://api.openai.com/v1/", "https://api.openai.com/v1/audio/transcriptions"},
		{"https://api.openai.com", "https://api.openai.com/audio/transcriptions"},
		{"https://api.openai.com/v1/audio/transcriptions", "https://api.openai.com/v1/audio/transcriptions"},
		{"https://custom.local/asr/recognize", "https://custom.local/asr/recognize"},
	}
	for _, tc := range cases {
		got, err := ResolveTranscriptionsURL(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("ResolveTranscriptionsURL(%q) = (%q, %v), want %q", tc.in, got, err, tc.want)
		}
	}
}
