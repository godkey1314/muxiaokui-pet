package voice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type releaseOnCloseReader struct {
	body    io.ReadCloser
	release func()
	once    sync.Once
}

func (r *releaseOnCloseReader) Read(p []byte) (int, error) {
	return r.body.Read(p)
}

func (r *releaseOnCloseReader) Close() error {
	var closeErr error
	r.once.Do(func() {
		if r.body != nil {
			closeErr = r.body.Close()
		}
		if r.release != nil {
			r.release()
		}
	})
	return closeErr
}

// sidecarHTTPClient handles stateless HTTP requests and response decoding against the loopback voice sidecar.
type sidecarHTTPClient struct {
	httpClient *http.Client
}

func newSidecarHTTPClient(client *http.Client) *sidecarHTTPClient {
	if client == nil {
		client = &http.Client{
			Transport: &http.Transport{
				Proxy: nil, // Loopback only: bypass any system proxy.
			},
			Timeout: 0,
		}
	}
	return &sidecarHTTPClient{httpClient: client}
}

func (c *sidecarHTTPClient) ProbeHealth(ctx context.Context, endpoint string) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	pCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(pCtx, http.MethodGet, endpoint+"/health", nil)
	if err != nil {
		return false
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (c *sidecarHTTPClient) InterruptTTS(ctx context.Context, endpoint, token string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, reqCancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer reqCancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint+"/tts/interrupt", nil)
	if err != nil {
		return false, fmt.Errorf("build tts interrupt sidecar request: %w", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, fmt.Errorf("voice interrupt rejected (HTTP %d): %s", resp.StatusCode, extractSidecarError(rawResp))
	}
	var out struct {
		Interrupted bool `json:"interrupted"`
	}
	if json.Unmarshal(rawResp, &out) == nil && out.Interrupted {
		return true, nil
	}
	return false, nil
}

func (c *sidecarHTTPClient) Synthesize(ctx context.Context, endpoint, token string, payload SynthesizePayload) (SynthesizeOutcome, error) {
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return SynthesizeOutcome{}, fmt.Errorf("marshal tts payload: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/tts/synthesize", bytes.NewReader(rawBody))
	if err != nil {
		return SynthesizeOutcome{}, fmt.Errorf("build tts sidecar request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			if errors.Is(context.Cause(ctx), ErrTTSInterrupted) {
				return SynthesizeOutcome{}, ErrTTSInterrupted
			}
			return SynthesizeOutcome{}, ctx.Err()
		}
		return SynthesizeOutcome{}, fmt.Errorf("本地语音合成请求失败: %s", SanitizeText(err.Error()))
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxTTSResponseBytes+1))
	if err != nil {
		if errors.Is(context.Cause(ctx), ErrTTSInterrupted) {
			return SynthesizeOutcome{}, ErrTTSInterrupted
		}
		return SynthesizeOutcome{}, fmt.Errorf("read tts sidecar response: %w", err)
	}
	if len(rawResp) > maxTTSResponseBytes {
		return SynthesizeOutcome{}, errors.New("本地语音合成音频超出大小限制")
	}
	if resp.StatusCode == 499 {
		return SynthesizeOutcome{}, ErrTTSInterrupted
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return SynthesizeOutcome{}, fmt.Errorf("本地语音合成失败（HTTP %d）：%s", resp.StatusCode, extractSidecarError(rawResp))
	}

	sr, _ := strconv.Atoi(strings.TrimSpace(resp.Header.Get("X-Sample-Rate")))
	durMS, _ := strconv.ParseInt(strings.TrimSpace(resp.Header.Get("X-Audio-Duration-Ms")), 10, 64)
	inferMS, _ := strconv.ParseInt(strings.TrimSpace(resp.Header.Get("X-Inference-Ms")), 10, 64)
	device := strings.TrimSpace(resp.Header.Get("X-Inference-Device"))
	if device == "" {
		device = "local"
	}

	return SynthesizeOutcome{
		AudioWAV:        rawResp,
		SampleRate:      sr,
		AudioDurationMS: durMS,
		InferenceMS:     inferMS,
		Device:          device,
	}, nil
}

func (c *sidecarHTTPClient) SynthesizeStream(
	ctx context.Context,
	endpoint, token string,
	payload SynthesizePayload,
	cleanup func(),
) (SynthesizeStreamOutcome, error) {
	runCleanup := func() {
		if cleanup != nil {
			cleanup()
		}
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		runCleanup()
		return SynthesizeStreamOutcome{}, fmt.Errorf("marshal tts stream payload: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/tts/stream", bytes.NewReader(rawBody))
	if err != nil {
		runCleanup()
		return SynthesizeStreamOutcome{}, fmt.Errorf("build tts stream sidecar request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		runCleanup()
		if ctx.Err() != nil {
			if errors.Is(context.Cause(ctx), ErrTTSInterrupted) {
				return SynthesizeStreamOutcome{}, ErrTTSInterrupted
			}
			return SynthesizeStreamOutcome{}, ctx.Err()
		}
		return SynthesizeStreamOutcome{}, fmt.Errorf("本地流式语音合成请求失败: %s", SanitizeText(err.Error()))
	}
	if resp.StatusCode == 499 {
		_ = resp.Body.Close()
		runCleanup()
		return SynthesizeStreamOutcome{}, ErrTTSInterrupted
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
		runCleanup()
		return SynthesizeStreamOutcome{}, fmt.Errorf("本地流式语音合成失败（HTTP %d）：%s", resp.StatusCode, extractSidecarError(rawErr))
	}

	sr, _ := strconv.Atoi(strings.TrimSpace(resp.Header.Get("X-Sample-Rate")))
	if sr <= 0 {
		sr = 24000
	}
	channels, _ := strconv.Atoi(strings.TrimSpace(resp.Header.Get("X-Channels")))
	if channels <= 0 {
		channels = 1
	}
	sampleFormat := strings.TrimSpace(resp.Header.Get("X-Sample-Format"))
	if sampleFormat == "" {
		sampleFormat = "s16le"
	}
	device := strings.TrimSpace(resp.Header.Get("X-Inference-Device"))
	if device == "" {
		device = "local"
	}

	return SynthesizeStreamOutcome{
		Body:         &releaseOnCloseReader{body: resp.Body, release: cleanup},
		SampleRate:   sr,
		Channels:     channels,
		SampleFormat: sampleFormat,
		Device:       device,
	}, nil
}

func (c *sidecarHTTPClient) Transcribe(ctx context.Context, endpoint, token string, payload TranscribePayload) (TranscribeOutcome, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	filename := strings.TrimSpace(payload.Filename)
	if filename == "" {
		filename = "audio.wav"
	}
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return TranscribeOutcome{}, fmt.Errorf("create multipart audio field: %w", err)
	}
	if _, err := part.Write(payload.AudioWAV); err != nil {
		return TranscribeOutcome{}, fmt.Errorf("write multipart audio bytes: %w", err)
	}
	if err := mw.WriteField("model_dir", payload.ModelDir); err != nil {
		return TranscribeOutcome{}, fmt.Errorf("write model_dir field: %w", err)
	}
	if strings.TrimSpace(payload.Language) != "" {
		if err := mw.WriteField("language", strings.TrimSpace(payload.Language)); err != nil {
			return TranscribeOutcome{}, fmt.Errorf("write language field: %w", err)
		}
	}
	if err := mw.Close(); err != nil {
		return TranscribeOutcome{}, fmt.Errorf("close multipart writer: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/stt/transcribe", &body)
	if err != nil {
		return TranscribeOutcome{}, fmt.Errorf("build stt sidecar request: %w", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return TranscribeOutcome{}, ctx.Err()
		}
		return TranscribeOutcome{}, fmt.Errorf("本地语音识别请求失败: %s", SanitizeText(err.Error()))
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxSTTResponseBytes+1))
	if err != nil {
		return TranscribeOutcome{}, fmt.Errorf("read stt sidecar response: %w", err)
	}
	if len(rawResp) > maxSTTResponseBytes {
		return TranscribeOutcome{}, errors.New("本地语音识别响应超出大小限制")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return TranscribeOutcome{}, fmt.Errorf("本地语音识别失败（HTTP %d）：%s", resp.StatusCode, extractSidecarError(rawResp))
	}

	var out TranscribeOutcome
	if err := json.Unmarshal(rawResp, &out); err != nil {
		return TranscribeOutcome{}, fmt.Errorf("解析语音识别结果失败: %w", err)
	}
	return out, nil
}

func (c *sidecarHTTPClient) AnalyzeTurn(ctx context.Context, endpoint, token string, payload AnalyzeTurnPayload) (AnalyzeTurnOutcome, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	filename := strings.TrimSpace(payload.Filename)
	if filename == "" {
		filename = "turn.wav"
	}
	part, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return AnalyzeTurnOutcome{}, fmt.Errorf("create multipart turn audio field: %w", err)
	}
	if _, err := part.Write(payload.AudioWAV); err != nil {
		return AnalyzeTurnOutcome{}, fmt.Errorf("write multipart turn audio bytes: %w", err)
	}
	if err := mw.WriteField("model_path", strings.TrimSpace(payload.ModelPath)); err != nil {
		return AnalyzeTurnOutcome{}, fmt.Errorf("write model_path field: %w", err)
	}
	if payload.Threshold > 0 && payload.Threshold < 1 {
		if err := mw.WriteField("threshold", strconv.FormatFloat(payload.Threshold, 'f', 3, 64)); err != nil {
			return AnalyzeTurnOutcome{}, fmt.Errorf("write threshold field: %w", err)
		}
	}
	if err := mw.Close(); err != nil {
		return AnalyzeTurnOutcome{}, fmt.Errorf("close turn multipart writer: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/turn/analyze", &body)
	if err != nil {
		return AnalyzeTurnOutcome{}, fmt.Errorf("build turn analyze sidecar request: %w", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return AnalyzeTurnOutcome{}, ctx.Err()
		}
		return AnalyzeTurnOutcome{}, fmt.Errorf("语义轮次推理请求失败: %s", SanitizeText(err.Error()))
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxSTTResponseBytes+1))
	if err != nil {
		return AnalyzeTurnOutcome{}, fmt.Errorf("read turn analyze response: %w", err)
	}
	if len(rawResp) > maxSTTResponseBytes {
		return AnalyzeTurnOutcome{}, errors.New("语义轮次推理响应超出大小限制")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return AnalyzeTurnOutcome{}, fmt.Errorf("语义轮次推理失败（HTTP %d）：%s", resp.StatusCode, extractSidecarError(rawResp))
	}

	var out AnalyzeTurnOutcome
	if err := json.Unmarshal(rawResp, &out); err != nil {
		return AnalyzeTurnOutcome{}, fmt.Errorf("解析语义轮次推理结果失败: %w", err)
	}
	return out, nil
}

func (c *sidecarHTTPClient) Warmup(ctx context.Context, endpoint, token string, bodyBytes []byte) (WarmupOutcome, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/warmup", bytes.NewReader(bodyBytes))
	if err != nil {
		return WarmupOutcome{}, fmt.Errorf("build voice warmup request: %w", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return WarmupOutcome{}, ctx.Err()
		}
		return WarmupOutcome{}, fmt.Errorf("voice sidecar warmup failed: %s", SanitizeText(err.Error()))
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxSTTResponseBytes+1))
	if err != nil {
		return WarmupOutcome{}, fmt.Errorf("read voice warmup response: %w", err)
	}
	if len(rawResp) > maxSTTResponseBytes {
		return WarmupOutcome{}, errors.New("本地语音预热响应超出大小限制")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return WarmupOutcome{}, fmt.Errorf("voice warmup rejected (HTTP %d): %s", resp.StatusCode, extractSidecarError(rawResp))
	}

	var out WarmupOutcome
	if err := json.Unmarshal(rawResp, &out); err != nil {
		return WarmupOutcome{}, fmt.Errorf("decode voice warmup response: %w", err)
	}
	return out, nil
}
