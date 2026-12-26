package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"muxiaokui-companion/internal/provider/voice"
)

const (
	defaultOpenAIModel  = "tts-1"
	defaultOpenAIVoice  = "alloy"
	maxSpeechAudioBytes = 16 * 1024 * 1024
)

// OpenAIProvider calls OpenAI-compatible Audio Speech endpoints (`/v1/audio/speech`).
type OpenAIProvider struct {
	client *http.Client
}

func NewOpenAIProvider(baseClient *http.Client) *OpenAIProvider {
	return &OpenAIProvider{client: voice.NewSecureExternalClient(baseClient, 45*time.Second)}
}

func (p *OpenAIProvider) Synthesize(ctx context.Context, req SynthesizeRequest) (SynthesizeResult, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return SynthesizeResult{}, ErrEmptyText
	}
	targetURL, err := ResolveSpeechURL(req.Endpoint)
	if err != nil {
		return SynthesizeResult{}, err
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = defaultOpenAIModel
	}
	voiceID := strings.TrimSpace(req.Voice)
	if voiceID == "" {
		voiceID = defaultOpenAIVoice
	}

	bodyPayload := map[string]any{
		"model":           model,
		"input":           text,
		"voice":           voiceID,
		"response_format": "wav",
	}
	rawBody, err := json.Marshal(bodyPayload)
	if err != nil {
		return SynthesizeResult{}, fmt.Errorf("marshal speech request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(rawBody))
	if err != nil {
		return SynthesizeResult{}, fmt.Errorf("构造语音合成请求失败: %s", voice.SanitizeText(err.Error()))
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(req.APIKey); key != "" {
		httpReq.Header.Set("Authorization", "Bearer "+key)
	}

	started := time.Now()
	resp, err := p.client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return SynthesizeResult{}, ctx.Err()
		}
		return SynthesizeResult{}, fmt.Errorf("语音合成接口不可达：%s", voice.SanitizeText(err.Error()))
	}
	defer resp.Body.Close()

	firstByteMS := time.Since(started).Milliseconds()
	rawAudio, err := io.ReadAll(io.LimitReader(resp.Body, maxSpeechAudioBytes+1))
	if err != nil {
		return SynthesizeResult{}, fmt.Errorf("读取语音合成音频失败: %s", voice.SanitizeText(err.Error()))
	}
	if len(rawAudio) > maxSpeechAudioBytes {
		return SynthesizeResult{}, errors.New("语音合成接口返回音频超出大小限制")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return SynthesizeResult{}, fmt.Errorf("语音合成 API 返回 HTTP %d：%s", resp.StatusCode, extractOpenAIError(rawAudio))
	}
	if len(rawAudio) == 0 {
		return SynthesizeResult{}, errors.New("语音合成 API 返回空音频")
	}

	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]))
	if strings.HasPrefix(ct, "application/json") || strings.HasPrefix(ct, "text/html") {
		return SynthesizeResult{}, fmt.Errorf("语音合成 API 未返回音频流：%s", extractOpenAIError(rawAudio))
	}
	mimeType := detectAudioMime(rawAudio, ct)
	sr, durMS := InspectWAVMetadata(rawAudio)

	return SynthesizeResult{
		Audio:           rawAudio,
		MimeType:        mimeType,
		SampleRate:      sr,
		AudioDurationMS: durMS,
		FirstAudioMS:    firstByteMS,
		LatencyMS:       time.Since(started).Milliseconds(),
		Device:          "api",
	}, nil
}

// ResolveSpeechURL normalizes base URLs (e.g. `https://api.example.com/v1`) to `/audio/speech`
// while preserving explicit custom full paths.
func ResolveSpeechURL(raw string) (string, error) {
	u, err := voice.ValidateExternalHTTPURL(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrInvalidEndpoint, err.Error())
	}
	cleanPath := strings.TrimRight(u.Path, "/")
	switch {
	case strings.HasSuffix(cleanPath, "/audio/speech"):
		// Already full OpenAI speech path.
	case cleanPath == "" || strings.HasSuffix(cleanPath, "/v1"):
		u.Path = cleanPath + "/audio/speech"
	}
	return u.String(), nil
}

func detectAudioMime(raw []byte, headerMime string) string {
	if len(raw) >= 12 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WAVE" {
		return "audio/wav"
	}
	if len(raw) >= 4 && string(raw[0:4]) == "OggS" {
		return "audio/ogg"
	}
	if len(raw) >= 4 && string(raw[0:4]) == "fLaC" {
		return "audio/flac"
	}
	if len(raw) >= 3 && (string(raw[0:3]) == "ID3" || (raw[0] == 0xff && (raw[1]&0xe0) == 0xe0)) {
		return "audio/mpeg"
	}
	if strings.HasPrefix(headerMime, "audio/") {
		return headerMime
	}
	return "audio/wav"
}

func extractOpenAIError(raw []byte) string {
	var envelope struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
		Detail  string `json:"detail"`
	}
	if json.Unmarshal(raw, &envelope) == nil {
		for _, candidate := range []string{envelope.Error.Message, envelope.Message, envelope.Detail} {
			if s := strings.TrimSpace(candidate); s != "" {
				return truncateSanitized(s)
			}
		}
	}
	return truncateSanitized(strings.TrimSpace(string(raw)))
}

func truncateSanitized(s string) string {
	if s == "" {
		return "无详细信息"
	}
	sanitized := voice.SanitizeText(s)
	runes := []rune(sanitized)
	if len(runes) > 180 {
		return string(runes[:180]) + "..."
	}
	return sanitized
}
