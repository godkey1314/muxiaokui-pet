package localllm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
)

const (
	defaultBenchmarkWait = 60 * time.Second
	benchmarkPromptText  = "请用两三句自然轻松的中文向我打招呼，并简单聊聊今天的心情（约50字）。"

	// Hardware suitability rating thresholds for real-time companion dialogue & voice playback.
	optimalMinTPS  = 20.0
	optimalMaxTTFT = int64(2000)
	usableMinTPS   = 10.0
	usableMaxTTFT  = int64(5000)
)

// BenchmarkActive executes a real streaming completion probe against the running local llama-server,
// serialized under opMu so concurrent Stop/EnsureModel calls cannot interrupt an active benchmark.
func (s *Supervisor) BenchmarkActive(ctx context.Context) protocol.BrainBenchmarkResult {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	inst, ok := s.lifecycle.ReadyInstance()
	if !ok {
		return ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, "", false, 0, 0, 0, 0, "", ErrServerStopped.Error())
	}
	return RunOpenAICompatibleBenchmark(ctx, s.httpClient, inst.BaseURL, inst.APIKey, protocol.DSHLocalProviderID, inst.ModelID)
}

// RunOpenAICompatibleBenchmark runs one bounded streaming inference probe against a local llama-server endpoint.
func RunOpenAICompatibleBenchmark(
	ctx context.Context,
	client *http.Client,
	baseURL, apiKey, providerID, modelID string,
) protocol.BrainBenchmarkResult {
	if client == nil {
		tr := &http.Transport{Proxy: nil}
		defer tr.CloseIdleConnections()
		client = &http.Client{Transport: tr}
	}
	benchCtx, cancel := context.WithTimeout(ctx, defaultBenchmarkWait)
	defer cancel()

	bodyObj := map[string]any{
		"model":          modelID,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
		"max_tokens":     96,
		"temperature":    0.7,
		"messages": []map[string]string{
			{"role": "system", "content": "请用自然简短的中文回复，不输出思考过程。"},
			{"role": "user", "content": benchmarkPromptText},
		},
	}
	rawBody, err := json.Marshal(bodyObj)
	if err != nil {
		return ClassifyBrainBenchmark("local", providerID, modelID, false, 0, 0, 0, 0, "", "构造测速请求失败")
	}

	endpoint := strings.TrimRight(baseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(benchCtx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return ClassifyBrainBenchmark("local", providerID, modelID, false, 0, 0, 0, 0, "", sanitizeText(err.Error()))
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	startedAt := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return ClassifyBrainBenchmark("local", providerID, modelID, false, 0, time.Since(startedAt).Milliseconds(), 0, 0, "", "无法连接本地推理引擎："+sanitizeText(err.Error()))
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := fmt.Sprintf("本地推理返回 HTTP %d：%s", resp.StatusCode, summarizeTail(string(errBody)))
		return ClassifyBrainBenchmark("local", providerID, modelID, false, 0, time.Since(startedAt).Milliseconds(), 0, 0, "", sanitizeText(msg))
	}

	var (
		replyBuilder      strings.Builder
		firstTokenAt      time.Time
		chunkTokens       int
		reportedTokens    int
		reportedTPS       float64
		reportedPromptMS  float64
		reportedPredictMS float64
	)

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 16*1024), 512*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
			Timings *struct {
				PromptMS           float64 `json:"prompt_ms"`
				PredictedMS        float64 `json:"predicted_ms"`
				PredictedN         int     `json:"predicted_n"`
				PredictedPerSecond float64 `json:"predicted_per_second"`
			} `json:"timings"`
		}
		if json.Unmarshal([]byte(payload), &chunk) != nil {
			continue
		}
		if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
			if firstTokenAt.IsZero() {
				firstTokenAt = time.Now()
			}
			chunkTokens++
			replyBuilder.WriteString(chunk.Choices[0].Delta.Content)
		}
		if chunk.Usage != nil && chunk.Usage.CompletionTokens > 0 {
			reportedTokens = chunk.Usage.CompletionTokens
		}
		if chunk.Timings != nil {
			if chunk.Timings.PredictedN > 0 {
				reportedTokens = chunk.Timings.PredictedN
			}
			if chunk.Timings.PredictedPerSecond > 0 {
				reportedTPS = chunk.Timings.PredictedPerSecond
			}
			if chunk.Timings.PromptMS > 0 {
				reportedPromptMS = chunk.Timings.PromptMS
			}
			if chunk.Timings.PredictedMS > 0 {
				reportedPredictMS = chunk.Timings.PredictedMS
			}
		}
	}
	if scanErr := scanner.Err(); scanErr != nil {
		return ClassifyBrainBenchmark("local", providerID, modelID, false, 0, time.Since(startedAt).Milliseconds(), 0, 0, "", "读取推理流中断："+sanitizeText(scanErr.Error()))
	}

	totalMS := time.Since(startedAt).Milliseconds()
	reply := strings.TrimSpace(replyBuilder.String())
	if reply == "" {
		return ClassifyBrainBenchmark("local", providerID, modelID, false, 0, totalMS, 0, 0, "", "模型未返回有效文本内容")
	}

	ttftMS := totalMS
	if !firstTokenAt.IsZero() {
		ttftMS = firstTokenAt.Sub(startedAt).Milliseconds()
	} else if reportedPromptMS > 0 {
		ttftMS = int64(math.Round(reportedPromptMS))
	}
	if ttftMS < 1 {
		ttftMS = 1
	}

	outTokens := reportedTokens
	if outTokens <= 0 {
		if chunkTokens > 0 {
			outTokens = chunkTokens
		} else {
			outTokens = EstimateTextTokens(reply)
		}
	}

	tps := reportedTPS
	if tps <= 0 {
		genMS := reportedPredictMS
		if genMS <= 0 && !firstTokenAt.IsZero() {
			genMS = float64(time.Since(firstTokenAt).Milliseconds())
		}
		if genMS < 100 {
			genMS = float64(totalMS)
		}
		if genMS < 1 {
			genMS = 1
		}
		tps = float64(outTokens) / (genMS / 1000.0)
	}

	return ClassifyBrainBenchmark("local", providerID, modelID, true, ttftMS, totalMS, tps, outTokens, TruncatePreview(reply, 70), "")
}

// ClassifyBrainBenchmark maps measured latency and throughput to a deterministic 3-tier hardware suitability verdict.
func ClassifyBrainBenchmark(
	mode, provider, model string,
	ok bool,
	ttftMS, totalMS int64,
	tokensPerSec float64,
	outputTokens int,
	replyPreview, errMsg string,
) protocol.BrainBenchmarkResult {
	roundedTPS := math.Round(tokensPerSec*10) / 10
	res := protocol.BrainBenchmarkResult{
		Mode:         mode,
		Provider:     provider,
		Model:        model,
		OK:           ok,
		TTFTMS:       ttftMS,
		TotalMS:      totalMS,
		TokensPerSec: roundedTPS,
		OutputTokens: outputTokens,
		ReplyPreview: replyPreview,
		TestedAt:     time.Now().UTC().Format(time.RFC3339),
		Error:        sanitizeText(errMsg),
	}
	if !ok {
		res.Rating = protocol.BenchmarkTierError
		res.RatingLabel = "测试失败"
		if res.Error != "" {
			res.Summary = res.Error
		} else {
			res.Summary = "推理调用失败，请检查模型配置或显存状态"
		}
		return res
	}

	switch {
	case roundedTPS >= optimalMinTPS && ttftMS <= optimalMaxTTFT:
		res.Rating = protocol.BenchmarkTierOptimal
		res.RatingLabel = "流畅适配"
		if mode == "local" {
			res.Summary = fmt.Sprintf("当前电脑可流畅本地运行（%.1f tok/s，首字 %.2fs），足以跟上实时语音播报", res.TokensPerSec, float64(ttftMS)/1000.0)
		} else {
			res.Summary = fmt.Sprintf("云端接口响应流畅（%.1f tok/s，首字 %.2fs），适合实时语音对话", res.TokensPerSec, float64(ttftMS)/1000.0)
		}
	case roundedTPS >= usableMinTPS && ttftMS <= usableMaxTTFT:
		res.Rating = protocol.BenchmarkTierUsable
		res.RatingLabel = "偏慢可用"
		if mode == "local" {
			res.Summary = fmt.Sprintf("当前配置勉强可用（%.1f tok/s，首字 %.2fs），文字对话没问题，实时语音可能略有停顿", res.TokensPerSec, float64(ttftMS)/1000.0)
		} else {
			res.Summary = fmt.Sprintf("云端响应偏慢（%.1f tok/s，首字 %.2fs），文字对话可用", res.TokensPerSec, float64(ttftMS)/1000.0)
		}
	default:
		res.Rating = protocol.BenchmarkTierUnsuitable
		res.RatingLabel = "硬件吃力"
		if mode == "local" {
			res.Summary = fmt.Sprintf("本机运行此模型偏慢（%.1f tok/s，首字 %.2fs），建议改用更小尺寸模型或切换云端 API", res.TokensPerSec, float64(ttftMS)/1000.0)
		} else {
			res.Summary = fmt.Sprintf("云端响应过慢（%.1f tok/s，首字 %.2fs），建议更换节点或更轻量的对话模型", res.TokensPerSec, float64(ttftMS)/1000.0)
		}
	}
	return res
}

// EstimateTextTokens provides a conservative token estimate when an upstream provider omits usage counts.
func EstimateTextTokens(text string) int {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return 0
	}
	runes := []rune(trimmed)
	// Chinese characters are roughly ~0.7-1.0 tokens each; ASCII words average ~0.25-0.35 tokens per char.
	est := 0.0
	for _, r := range runes {
		if r > 127 {
			est += 0.85
		} else {
			est += 0.30
		}
	}
	n := int(math.Ceil(est))
	if n < 1 {
		n = 1
	}
	return n
}

func TruncatePreview(text string, maxRunes int) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	return string(runes[:maxRunes]) + "..."
}
