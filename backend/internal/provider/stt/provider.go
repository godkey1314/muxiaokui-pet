package stt

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"muxiaokui-companion/internal/provider/voice"
)

const (
	defaultOpenAIModel  = "whisper-1"
	maxAPIResponseBytes = 4 * 1024 * 1024
)

var (
	ErrEmptyAudio      = errors.New("音频内容不能为空")
	ErrInvalidEndpoint = errors.New("无效的语音识别 API 地址")
)

type TranscribeRequest struct {
	AudioWAV []byte
	Filename string
	MimeType string
	Language string
	ModelDir string // Used by LocalProvider
	Endpoint string // Used by OpenAIProvider
	Model    string // Used by OpenAIProvider
	APIKey   string // Used by OpenAIProvider
}

type TranscribeResult struct {
	Text            string
	Language        string
	Emotion         string
	Events          []string
	LatencyMS       int64
	AudioDurationMS int64
	Device          string
}

// Provider defines the unified speech-to-text capability boundary for local and API adapters.
type Provider interface {
	Transcribe(ctx context.Context, req TranscribeRequest) (TranscribeResult, error)
}

// LocalSidecarClient is the narrow subset of voice.SidecarSupervisor needed by LocalProvider.
type LocalSidecarClient interface {
	Transcribe(ctx context.Context, payload voice.TranscribePayload) (voice.TranscribeOutcome, error)
}

type LocalProvider struct {
	sidecar LocalSidecarClient
}

func NewLocalProvider(sidecar LocalSidecarClient) *LocalProvider {
	return &LocalProvider{sidecar: sidecar}
}

func (p *LocalProvider) Transcribe(ctx context.Context, req TranscribeRequest) (TranscribeResult, error) {
	if len(req.AudioWAV) == 0 {
		return TranscribeResult{}, ErrEmptyAudio
	}
	if p.sidecar == nil {
		return TranscribeResult{}, errors.New("本地语音识别托管器未初始化")
	}
	if strings.TrimSpace(req.ModelDir) == "" {
		return TranscribeResult{}, errors.New("本地 SenseVoice 模型目录未就绪")
	}
	start := time.Now()
	out, err := p.sidecar.Transcribe(ctx, voice.TranscribePayload{
		ModelDir: strings.TrimSpace(req.ModelDir),
		AudioWAV: req.AudioWAV,
		Filename: req.Filename,
		Language: req.Language,
	})
	if err != nil {
		return TranscribeResult{}, err
	}
	latency := out.InferenceMS
	if latency <= 0 {
		latency = time.Since(start).Milliseconds()
	}
	device := strings.TrimSpace(out.Device)
	if device == "" {
		device = "cpu"
	}
	return TranscribeResult{
		Text:            strings.TrimSpace(out.Text),
		Language:        strings.TrimSpace(out.Language),
		Emotion:         strings.TrimSpace(out.Emotion),
		Events:          append([]string(nil), out.Events...),
		LatencyMS:       latency,
		AudioDurationMS: out.AudioDurationMS,
		Device:          device,
	}, nil
}

// OpenAIProvider calls OpenAI-compatible Audio Transcriptions endpoints (`/v1/audio/transcriptions`).
type OpenAIProvider struct {
	client *http.Client
}

func NewOpenAIProvider(baseClient *http.Client) *OpenAIProvider {
	return &OpenAIProvider{client: voice.NewSecureExternalClient(baseClient, 30*time.Second)}
}

func (p *OpenAIProvider) Transcribe(ctx context.Context, req TranscribeRequest) (TranscribeResult, error) {
	if len(req.AudioWAV) == 0 {
		return TranscribeResult{}, ErrEmptyAudio
	}
	targetURL, err := ResolveTranscriptionsURL(req.Endpoint)
	if err != nil {
		return TranscribeResult{}, err
	}

	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = defaultOpenAIModel
	}
	filename := strings.TrimSpace(req.Filename)
	if filename == "" {
		filename = "audio.wav"
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return TranscribeResult{}, fmt.Errorf("create multipart file: %w", err)
	}
	if _, err := part.Write(req.AudioWAV); err != nil {
		return TranscribeResult{}, fmt.Errorf("write audio bytes: %w", err)
	}
	if err := mw.WriteField("model", model); err != nil {
		return TranscribeResult{}, fmt.Errorf("write model field: %w", err)
	}
	if lang := strings.TrimSpace(req.Language); lang != "" {
		if err := mw.WriteField("language", lang); err != nil {
			return TranscribeResult{}, fmt.Errorf("write language field: %w", err)
		}
	}
	if err := mw.Close(); err != nil {
		return TranscribeResult{}, fmt.Errorf("close multipart body: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, &body)
	if err != nil {
		return TranscribeResult{}, fmt.Errorf("构造语音识别请求失败: %s", voice.SanitizeText(err.Error()))
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	if key := strings.TrimSpace(req.APIKey); key != "" {
		httpReq.Header.Set("Authorization", "Bearer "+key)
	}

	started := time.Now()
	resp, err := p.client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return TranscribeResult{}, ctx.Err()
		}
		return TranscribeResult{}, fmt.Errorf("语音识别接口不可达：%s", voice.SanitizeText(err.Error()))
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponseBytes+1))
	if err != nil {
		return TranscribeResult{}, fmt.Errorf("读取语音识别响应失败: %s", voice.SanitizeText(err.Error()))
	}
	if len(raw) > maxAPIResponseBytes {
		return TranscribeResult{}, errors.New("语音识别接口响应超出大小限制")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return TranscribeResult{}, fmt.Errorf("语音识别 API 返回 HTTP %d：%s", resp.StatusCode, extractOpenAIError(raw))
	}

	text, lang := parseTranscriptionResponse(raw, resp.Header.Get("Content-Type"))
	if text == "" {
		return TranscribeResult{}, errors.New("语音识别 API 返回空文本")
	}
	return TranscribeResult{
		Text:            text,
		Language:        lang,
		LatencyMS:       time.Since(started).Milliseconds(),
		AudioDurationMS: inspectWAVDurationMS(req.AudioWAV),
		Device:          "api",
	}, nil
}

// ResolveTranscriptionsURL normalizes base URLs (e.g. `https://api.example.com/v1`) to `/audio/transcriptions`
// while preserving explicit full custom paths.
func ResolveTranscriptionsURL(raw string) (string, error) {
	u, err := voice.ValidateExternalHTTPURL(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrInvalidEndpoint, err.Error())
	}
	cleanPath := strings.TrimRight(u.Path, "/")
	switch {
	case strings.HasSuffix(cleanPath, "/audio/transcriptions"):
		// Already full OpenAI transcriptions path.
	case cleanPath == "" || strings.HasSuffix(cleanPath, "/v1"):
		u.Path = cleanPath + "/audio/transcriptions"
	}
	return u.String(), nil
}

func inspectWAVDurationMS(data []byte) int64 {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0
	}
	var byteRate uint32
	offset := 12
	for offset+8 <= len(data) {
		chunkID := string(data[offset : offset+4])
		chunkSize := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		payloadStart := offset + 8
		if chunkSize < 0 || payloadStart+chunkSize > len(data) {
			break
		}
		if chunkID == "fmt " && chunkSize >= 16 {
			byteRate = binary.LittleEndian.Uint32(data[payloadStart+8 : payloadStart+12])
		} else if chunkID == "data" {
			if byteRate > 0 {
				return (int64(chunkSize) * 1000) / int64(byteRate)
			}
			return 0
		}
		offset = payloadStart + chunkSize
		if chunkSize%2 == 1 {
			offset++
		}
	}
	return 0
}

func parseTranscriptionResponse(raw []byte, contentType string) (string, string) {
	var parsed struct {
		Text     string `json:"text"`
		Language string `json:"language"`
	}
	if json.Unmarshal(raw, &parsed) == nil && strings.TrimSpace(parsed.Text) != "" {
		return strings.TrimSpace(parsed.Text), strings.TrimSpace(parsed.Language)
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "text/plain") {
		return strings.TrimSpace(string(raw)), ""
	}
	return "", ""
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
