package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/dsh"
	"muxiaokui-companion/internal/provider/localllm"
)

// GetBrainBenchmarks returns persisted real-inference hardware suitability benchmarks for tested models.
func (s *ChatService) GetBrainBenchmarks(ctx context.Context) protocol.BrainBenchmarksResponse {
	items := make([]protocol.BrainBenchmarkResult, 0)
	for _, v := range s.loadBenchmarkMap(ctx) {
		items = append(items, v)
	}
	return protocol.BrainBenchmarksResponse{Items: items}
}

// TestBrain executes a real streaming inference benchmark (never a bare HEAD ping) for either a local
// Qwen model or a configured DSH cloud provider, returning TTFT, throughput (tok/s), reply preview,
// and a 3-tier hardware suitability verdict persisted for subsequent visits.
func (s *ChatService) TestBrain(ctx context.Context, req protocol.TestBrainRequest) (protocol.BrainBenchmarkResult, error) {
	s.brainOpMu.Lock()
	defer s.brainOpMu.Unlock()

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	provider := strings.TrimSpace(req.Provider)
	model := strings.TrimSpace(req.Model)

	if mode == "" {
		if provider == protocol.DSHLocalProviderID {
			mode = "local"
		} else if provider != "" {
			mode = "api"
		}
	}

	if mode == "" || model == "" || (mode == "api" && provider == "") {
		st := s.Status(ctx)
		if st.DefaultModel != nil {
			if provider == "" {
				provider = st.DefaultModel.Provider
			}
			if model == "" {
				model = st.DefaultModel.Model
			}
			if mode == "" {
				if provider == protocol.DSHLocalProviderID {
					mode = "local"
				} else {
					mode = "api"
				}
			}
		}
	}

	var res protocol.BrainBenchmarkResult
	if mode == "local" || provider == protocol.DSHLocalProviderID {
		res = s.runLocalBrainBenchmarkLocked(ctx, model)
		return res, nil
	}
	res = s.runCloudBrainBenchmarkLocked(ctx, provider, model)
	if ctx.Err() == nil && res.Provider != "" && res.Model != "" {
		s.saveBenchmarkResult(res)
	}
	return res, nil
}

func (s *ChatService) runLocalBrainBenchmarkLocked(ctx context.Context, modelID string) protocol.BrainBenchmarkResult {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return localllm.ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, "", false, 0, 0, 0, 0, "", "请先指定要测试的本地模型")
	}
	s.mu.Lock()
	localHost := s.localLLM
	finder := s.localModels
	s.mu.Unlock()
	if localHost == nil || finder == nil {
		return localllm.ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, modelID, false, 0, 0, 0, 0, "", "本地推理引擎未初始化")
	}

	modelView, ok, err := finder.FindModelByID(ctx, modelID)
	if err != nil {
		return localllm.ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, modelID, false, 0, 0, 0, 0, "", "查询本地模型失败："+err.Error())
	}
	if !ok || modelView.Slot != "llm" {
		return localllm.ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, modelID, false, 0, 0, 0, 0, "", "未知本地模型："+modelID)
	}
	if modelView.Status != "ready" || strings.TrimSpace(modelView.LocalPath) == "" {
		return localllm.ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, modelID, false, 0, 0, 0, 0, "", "该本地模型尚未下载完成，请先下载再测速")
	}

	prevActiveLocal := ""
	if s.store != nil {
		if v, found, _ := s.store.GetSetting(ctx, settingKeyActiveLocalLLMModel); found {
			prevActiveLocal = strings.TrimSpace(v)
		}
	}
	// Only restore prevActiveLocal if it was genuinely loaded in VRAM before this benchmark started.
	// Never wake up a previously stopped model in pure-pet mode, and never revive VRAM after AI chat is disabled.
	preBenchStatus := localHost.Status()
	wasPrevLocalRunning := prevActiveLocal != "" && preBenchStatus.State == "ready" && preBenchStatus.ModelID == prevActiveLocal
	aiChatAtStart := s.GetCompanionFeatures(ctx).AIChatEnabled

	opCtx, endOp := s.beginLocalOpContext(ctx, modelView.ID)
	defer endOp()

	shouldSuppressRestore := func() bool {
		return s.isLocalLLMReleasing() || (aiChatAtStart && !s.GetCompanionFeatures(s.baseCtx).AIChatEnabled)
	}

	restorePrev := func(async bool) {
		if !wasPrevLocalRunning || prevActiveLocal == "" || prevActiveLocal == modelID || s.baseCtx.Err() != nil {
			return
		}
		if shouldSuppressRestore() {
			localHost.Stop()
			return
		}
		if async {
			s.restoreLocalModelAsync(prevActiveLocal, aiChatAtStart)
			return
		}
		restoreCtx, restoreCancel := context.WithTimeout(s.baseCtx, 2*time.Minute)
		if _, rErr := s.activateLocalModelLocked(restoreCtx, prevActiveLocal, 0, aiChatAtStart); rErr != nil {
			s.logger.Warn("restore previous active local model after benchmark failed", "modelId", prevActiveLocal, "error", rErr)
			localHost.Stop()
		}
		restoreCancel()
	}

	inst, err := localHost.EnsureModel(opCtx, localllm.StartSpec{
		ModelID:       modelView.ID,
		ModelName:     modelView.Name,
		ModelPath:     modelView.LocalPath,
		ContextWindow: s.resolveLocalContextWindow(opCtx, modelView, 0),
		MaxTokens:     modelView.MaxTokens,
	})
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(opCtx.Err(), context.Canceled) {
			restorePrev(true)
			return localllm.ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, modelID, false, 0, 0, 0, 0, "", "已取消测速")
		}
		res := localllm.ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, modelID, false, 0, 0, 0, 0, "", err.Error())
		if ctx.Err() == nil {
			s.saveBenchmarkResult(res)
		}
		restorePrev(false)
		return res
	}

	if prevActiveLocal == modelID {
		if client, cErr := s.requireClient(opCtx); cErr == nil {
			_ = s.syncLocalProviderToDSH(opCtx, client, inst)
		}
	}

	res := localHost.BenchmarkActive(opCtx)
	wasCanceled := errors.Is(opCtx.Err(), context.Canceled) || errors.Is(ctx.Err(), context.Canceled)
	if wasCanceled && !res.OK {
		res = localllm.ClassifyBrainBenchmark("local", protocol.DSHLocalProviderID, modelID, false, 0, 0, 0, 0, "", "已取消测速")
	}
	if !wasCanceled && opCtx.Err() == nil && ctx.Err() == nil && res.Provider != "" && res.Model != "" {
		s.saveBenchmarkResult(res)
	}

	if !wasPrevLocalRunning {
		if res.OK && !wasCanceled && !shouldSuppressRestore() {
			localHost.ArmIdleStop(modelID, 90*time.Second)
		} else {
			localHost.Stop()
		}
	} else if prevActiveLocal != modelID {
		restorePrev(wasCanceled)
	} else if wasCanceled && shouldSuppressRestore() {
		localHost.Stop()
	}
	return res
}

func (s *ChatService) runCloudBrainBenchmarkLocked(ctx context.Context, provider, model string) protocol.BrainBenchmarkResult {
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)
	if provider == "" || model == "" {
		return localllm.ClassifyBrainBenchmark("api", provider, model, false, 0, 0, 0, 0, "", "请先选择平台、填好 API 密钥并选定对话模型")
	}
	client, err := s.requireClient(ctx)
	if err != nil {
		return localllm.ClassifyBrainBenchmark("api", provider, model, false, 0, 0, 0, 0, "", err.Error())
	}

	var prevDefault *protocol.DSHModelSelection
	if snap, sErr := client.GetProvidersSnapshot(ctx); sErr == nil && snap.DefaultModel != nil {
		cp := *snap.DefaultModel
		prevDefault = &cp
	}

	probeSessionID, err := s.createFreshProbeSession(ctx, client)
	if err != nil {
		return localllm.ClassifyBrainBenchmark("api", provider, model, false, 0, 0, 0, 0, "", "创建测试会话失败："+s.classifyError(ctx, err).Error())
	}

	probeSelection := protocol.DSHModelSelection{Provider: provider, Model: model}
	if prevDefault != nil && prevDefault.Provider == provider && prevDefault.Model == model {
		probeSelection.ReasoningEffort = prevDefault.ReasoningEffort
	}
	if _, err := client.SelectModel(ctx, probeSessionID, probeSelection); err != nil {
		return localllm.ClassifyBrainBenchmark("api", provider, model, false, 0, 0, 0, 0, "", friendlyBrainTestError(s.classifyError(ctx, err).Error()))
	}
	defer func() {
		if prevDefault != nil && *prevDefault != probeSelection {
			restoreCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			restoreSession := s.ActiveSessionID()
			if restoreSession == "" {
				restoreSession = probeSessionID
			}
			if _, rErr := client.SelectModel(restoreCtx, restoreSession, *prevDefault); rErr == nil {
				s.waitDefaultModelSettled(restoreCtx, *prevDefault)
			}
		}
	}()

	probeCtx, cancel := context.WithTimeout(ctx, cloudProbeTimeout)
	defer cancel()

	stream, err := client.FollowSession(probeCtx, probeSessionID)
	if err != nil {
		return localllm.ClassifyBrainBenchmark("api", provider, model, false, 0, 0, 0, 0, "", friendlyBrainTestError(s.classifyError(probeCtx, err).Error()))
	}
	defer func() {
		cCtx, cCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = stream.Cancel(cCtx)
		cCancel()
	}()

	reqID := "bench-" + randomHexID()
	startedAt := time.Now()
	if err := client.PromptSession(probeCtx, probeSessionID, reqID, cloudProbePromptText); err != nil {
		return localllm.ClassifyBrainBenchmark("api", provider, model, false, 0, time.Since(startedAt).Milliseconds(), 0, 0, "", friendlyBrainTestError(s.classifyError(probeCtx, err).Error()))
	}

	var (
		replyBuf     strings.Builder
		firstTokenAt time.Time
		outputTokens int
		promptSeen   bool
	)

	finishSuccess := func() protocol.BrainBenchmarkResult {
		totalMS := time.Since(startedAt).Milliseconds()
		reply := strings.TrimSpace(replyBuf.String())
		if reply == "" {
			return localllm.ClassifyBrainBenchmark("api", provider, model, false, 0, totalMS, 0, 0, "", "接口返回空回复")
		}
		ttftMS := totalMS
		if !firstTokenAt.IsZero() {
			ttftMS = firstTokenAt.Sub(startedAt).Milliseconds()
		}
		if ttftMS < 1 {
			ttftMS = 1
		}
		if outputTokens <= 0 {
			outputTokens = localllm.EstimateTextTokens(reply)
		}
		genMS := totalMS - ttftMS
		if genMS < 100 {
			genMS = totalMS
		}
		if genMS < 1 {
			genMS = 1
		}
		tps := float64(outputTokens) / (float64(genMS) / 1000.0)
		return localllm.ClassifyBrainBenchmark("api", provider, model, true, ttftMS, totalMS, tps, outputTokens, localllm.TruncatePreview(reply, 70), "")
	}

	for {
		select {
		case <-probeCtx.Done():
			cCtx, cCancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = client.CancelSession(cCtx, probeSessionID)
			cCancel()
			return localllm.ClassifyBrainBenchmark("api", provider, model, false, 0, time.Since(startedAt).Milliseconds(), 0, 0, "", "测试超时（55 秒内未收到完整回复），请检查网络或接口可用性")
		case frame, ok := <-stream.Events():
			if !ok {
				return localllm.ClassifyBrainBenchmark("api", provider, model, false, 0, time.Since(startedAt).Milliseconds(), 0, 0, "", "诊断流意外中断")
			}
			if frame.Type == "error" {
				msg := "模型调用失败"
				if frame.Error != nil && frame.Error.Message != "" {
					msg = dsh.SanitizeSensitiveText(frame.Error.Message)
				}
				return localllm.ClassifyBrainBenchmark("api", provider, model, false, 0, time.Since(startedAt).Milliseconds(), 0, 0, "", friendlyBrainTestError(msg))
			}
			if frame.Type != "item" || len(frame.Value) == 0 {
				continue
			}

			var env struct {
				Type  string                `json:"type"`
				Event *dsh.SessionWireEvent `json:"event,omitempty"`
				Frame json.RawMessage       `json:"frame,omitempty"`
			}
			if json.Unmarshal(frame.Value, &env) != nil {
				continue
			}

			switch env.Type {
			case "assistant-stream":
				if !promptSeen {
					continue
				}
				var sf struct {
					Type  string          `json:"type"`
					Chunk json.RawMessage `json:"chunk,omitempty"`
				}
				if json.Unmarshal(env.Frame, &sf) == nil && sf.Type == "chunk" {
					var ck struct {
						Type string `json:"type"`
						Text string `json:"text"`
					}
					if json.Unmarshal(sf.Chunk, &ck) == nil && ck.Type == "text-delta" && ck.Text != "" {
						if firstTokenAt.IsZero() {
							firstTokenAt = time.Now()
						}
						replyBuf.WriteString(ck.Text)
					}
				}
			case "event":
				if env.Event == nil {
					continue
				}
				switch env.Event.Type {
				case "user/message":
					if extractUserRPCID(env.Event.Data) == reqID {
						promptSeen = true
					}
				case "assistant/message":
					if !promptSeen {
						continue
					}
					if msg, ok := parseAssistantWireEvent(*env.Event, false); ok && msg.Content != "" {
						if replyBuf.Len() == 0 {
							replyBuf.WriteString(msg.Content)
						}
					}
					if tok := extractAssistantOutputTokens(env.Event.Data); tok > 0 {
						outputTokens = tok
					}
					return finishSuccess()
				case "turn/end":
					if !promptSeen {
						continue
					}
					if errText := extractTurnEndError(env.Event.Data); errText != "" {
						return localllm.ClassifyBrainBenchmark("api", provider, model, false, 0, time.Since(startedAt).Milliseconds(), 0, 0, "", friendlyBrainTestError(errText))
					}
					if strings.TrimSpace(replyBuf.String()) != "" {
						return finishSuccess()
					}
					return localllm.ClassifyBrainBenchmark("api", provider, model, false, 0, time.Since(startedAt).Milliseconds(), 0, 0, "", "接口已完成响应但未返回有效文本")
				}
			}
		}
	}
}

func friendlyBrainTestError(raw string) string {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "select an available model") || strings.Contains(lower, "model-unavailable") {
		return "该平台尚未配置有效 API 密钥或模型未启用，请先填写密钥并点击「保存并启用」"
	}
	return trimmed
}

func (s *ChatService) loadBenchmarkMap(ctx context.Context) map[string]protocol.BrainBenchmarkResult {
	out := make(map[string]protocol.BrainBenchmarkResult)
	if s.store == nil {
		return out
	}
	raw, ok, err := s.store.GetSetting(ctx, settingKeyBrainBenchmarks)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func (s *ChatService) saveBenchmarkResult(res protocol.BrainBenchmarkResult) {
	if s.store == nil {
		return
	}
	persistCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cur := s.loadBenchmarkMap(persistCtx)
	key := res.Provider + "/" + res.Model
	if !res.OK {
		if existing, exists := cur[key]; exists && existing.OK {
			return
		}
	}
	cur[key] = res
	encoded, err := json.Marshal(cur)
	if err != nil {
		return
	}
	if err := s.store.SetSetting(persistCtx, settingKeyBrainBenchmarks, string(encoded)); err != nil {
		s.logger.Warn("persist brain_benchmarks_json failed", "error", err)
	}
}

func (s *ChatService) deleteBenchmarkResult(ctx context.Context, provider, model string) {
	if s.store == nil || strings.TrimSpace(provider) == "" || strings.TrimSpace(model) == "" {
		return
	}
	cur := s.loadBenchmarkMap(ctx)
	key := provider + "/" + model
	if _, exists := cur[key]; !exists {
		return
	}
	delete(cur, key)
	encoded, err := json.Marshal(cur)
	if err != nil {
		return
	}
	if err := s.store.SetSetting(ctx, settingKeyBrainBenchmarks, string(encoded)); err != nil {
		s.logger.Warn("delete benchmark entry failed", "key", key, "error", err)
	}
}
