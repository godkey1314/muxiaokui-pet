package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/localllm"
)

// OnLocalLLMStateChange broadcasts live local llama-server transitions (starting/ready/error/stopped)
// to connected WebSocket clients asynchronously with coalescing so it never blocks localllm.opMu.
func (s *ChatService) OnLocalLLMStateChange(_ protocol.LocalLLMStatusView) {
	s.mu.Lock()
	if s.shuttingDown {
		s.mu.Unlock()
		return
	}
	if s.localStateNotifyActive {
		s.localStateNotifyDirty = true
		s.mu.Unlock()
		return
	}
	s.localStateNotifyActive = true
	s.localStateNotifyDirty = false
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		for {
			s.mu.Lock()
			gen := s.statusBroadcastGen
			s.mu.Unlock()

			ctx, cancel := context.WithTimeout(s.baseCtx, 2*time.Second)
			status := s.Status(ctx)
			cancel()

			s.mu.Lock()
			superseded := s.statusBroadcastGen != gen
			s.mu.Unlock()
			if !superseded {
				s.broadcastControl(protocol.ChatWSServerFrame{
					Type:      "status",
					SessionID: status.ActiveSessionID,
					Status:    &status,
				})
				s.notifyExternalStateChange()
			}

			s.mu.Lock()
			if s.shuttingDown || !s.localStateNotifyDirty {
				s.localStateNotifyActive = false
				s.localStateNotifyDirty = false
				s.mu.Unlock()
				return
			}
			s.localStateNotifyDirty = false
			s.mu.Unlock()
		}
	}()
}

// OnLocalModelDeleted stops llama-server if it holds modelID open, clears persisted active pointer,
// and drops any stale benchmark score for the deleted model.
func (s *ChatService) OnLocalModelDeleted(ctx context.Context, modelID string) {
	s.brainOpMu.Lock()
	defer s.brainOpMu.Unlock()

	s.mu.Lock()
	localHost := s.localLLM
	s.mu.Unlock()
	if localHost != nil {
		localHost.StopIfModel(modelID)
	}

	cleared := false
	if s.store != nil {
		if v, ok, err := s.store.GetSetting(ctx, settingKeyActiveLocalLLMModel); err == nil && ok && strings.TrimSpace(v) == modelID {
			_ = s.store.SetSetting(ctx, settingKeyActiveLocalLLMModel, "")
			cleared = true
		}
		s.deleteBenchmarkResult(ctx, protocol.DSHLocalProviderID, modelID)
		s.deleteLocalContextWindowPref(ctx, modelID)
	}
	if cleared {
		status := s.Status(ctx)
		s.broadcastControl(protocol.ChatWSServerFrame{
			Type:      "status",
			SessionID: status.ActiveSessionID,
			Status:    &status,
		})
	}
}

// CancelLocalActivation cancels an in-flight local model startup or local benchmark without acquiring brainOpMu.
func (s *ChatService) CancelLocalActivation() bool {
	s.mu.Lock()
	cancel := s.localOpCancel
	s.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

// CancelLocalActivationForModel cancels an in-flight local model startup or benchmark only if it targets modelID.
// Acquires only s.mu (never brainOpMu) so it obeys the global dirMu -> chatSvc.mu / localllm.opMu lock hierarchy.
func (s *ChatService) CancelLocalActivationForModel(modelID string) bool {
	s.mu.Lock()
	var cancel context.CancelFunc
	if s.localOpCancel != nil && s.localOpModelID == strings.TrimSpace(modelID) {
		cancel = s.localOpCancel
	}
	s.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

func (s *ChatService) beginLocalOpContext(parent context.Context, modelID string) (context.Context, func()) {
	opCtx, opCancel := context.WithCancel(parent)
	s.mu.Lock()
	s.localOpSeq++
	seq := s.localOpSeq
	s.localOpModelID = strings.TrimSpace(modelID)
	s.localOpCancel = opCancel
	s.mu.Unlock()
	return opCtx, func() {
		opCancel()
		s.mu.Lock()
		if s.localOpSeq == seq {
			s.localOpCancel = nil
			s.localOpModelID = ""
		}
		s.mu.Unlock()
	}
}

// ActivateLocalModel launches the portable llama-server for a downloaded local Qwen GGUF,
// applies any validated contextWindow override (persisted for subsequent restarts),
// wires DSH's preset `local-llm` provider with /props-fitted contextWindow/maxTokens, and selects it as default.
func (s *ChatService) ActivateLocalModel(ctx context.Context, req protocol.ActivateLocalLLMRequest) (protocol.DSHStatusResponse, error) {
	s.brainOpMu.Lock()
	defer s.brainOpMu.Unlock()
	return s.activateLocalModelLocked(ctx, req.ModelID, req.ContextWindow, false)
}

func (s *ChatService) isLocalLLMReleasing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.localLLMReleasing
}

func validateLocalContextWindow(ctxWin int) error {
	if ctxWin == 0 {
		return nil
	}
	if ctxWin < minLocalLLMContextWindow || ctxWin > maxLocalLLMContextWindow {
		return &DomainError{
			Sentinel: ErrInvalidArgument,
			Message:  fmt.Sprintf("本地模型上下文窗口必须在 %d 至 %d tokens 之间", minLocalLLMContextWindow, maxLocalLLMContextWindow),
		}
	}
	return nil
}

func (s *ChatService) resolveLocalContextWindow(ctx context.Context, modelView protocol.ModelView, requestedCtx int) int {
	if requestedCtx > 0 {
		return requestedCtx
	}
	if prefs := s.loadLocalContextWindowPrefs(ctx); prefs[modelView.ID] > 0 {
		return prefs[modelView.ID]
	}
	return modelView.ContextWindow
}

func (s *ChatService) activateLocalModelLocked(ctx context.Context, rawModelID string, requestedCtx int, requireAIChatEnabled bool) (protocol.DSHStatusResponse, error) {
	modelID := strings.TrimSpace(rawModelID)
	if modelID == "" {
		return protocol.DSHStatusResponse{}, &DomainError{Sentinel: ErrInvalidArgument, Message: "请选择一个本地对话模型"}
	}
	if err := validateLocalContextWindow(requestedCtx); err != nil {
		return protocol.DSHStatusResponse{}, err
	}
	client, err := s.requireClient(ctx)
	if err != nil {
		return protocol.DSHStatusResponse{}, err
	}
	s.mu.Lock()
	localHost := s.localLLM
	finder := s.localModels
	s.mu.Unlock()
	if localHost == nil || finder == nil {
		return protocol.DSHStatusResponse{}, &DomainError{Sentinel: ErrUpstreamRejected, Message: "本地推理引擎模块未挂载"}
	}

	modelView, ok, err := finder.FindModelByID(ctx, modelID)
	if err != nil {
		return protocol.DSHStatusResponse{}, fmt.Errorf("lookup local model: %w", err)
	}
	if !ok || modelView.Slot != "llm" {
		return protocol.DSHStatusResponse{}, &DomainError{Sentinel: ErrInvalidArgument, Message: "未知的本地对话模型：" + modelID}
	}
	if modelView.Status != "ready" || strings.TrimSpace(modelView.LocalPath) == "" {
		return protocol.DSHStatusResponse{}, &DomainError{Sentinel: ErrInvalidArgument, Message: "该本地模型尚未下载就绪，请先点击下载"}
	}

	opCtx, endOp := s.beginLocalOpContext(ctx, modelView.ID)
	defer endOp()

	// Check AI-chat / VRAM-release guard AFTER registering localOpCancel under brainOpMu
	// so a concurrent UpdateCompanionFeatures(AIChatEnabled: false) either wins this check
	// or cancels opCtx via CancelLocalActivation(), closing the TOCTOU window completely.
	if s.isLocalLLMReleasing() || (requireAIChatEnabled && !s.GetCompanionFeatures(opCtx).AIChatEnabled) {
		return protocol.DSHStatusResponse{}, &DomainError{Sentinel: ErrInvalidArgument, Message: "已取消加载本地模型"}
	}

	isOpCanceled := func(err error) bool {
		return errors.Is(err, context.Canceled) || errors.Is(opCtx.Err(), context.Canceled)
	}

	targetCtx := s.resolveLocalContextWindow(opCtx, modelView, requestedCtx)
	inst, err := localHost.EnsureModel(opCtx, localllm.StartSpec{
		ModelID:       modelView.ID,
		ModelName:     modelView.Name,
		ModelPath:     modelView.LocalPath,
		ContextWindow: targetCtx,
		MaxTokens:     modelView.MaxTokens,
	})
	if err != nil {
		if isOpCanceled(err) {
			return protocol.DSHStatusResponse{}, &DomainError{Sentinel: ErrInvalidArgument, Message: "已取消加载本地模型", Cause: err}
		}
		return protocol.DSHStatusResponse{}, &DomainError{Sentinel: ErrUpstreamRejected, Message: err.Error(), Cause: err}
	}
	if opCtx.Err() != nil || s.isLocalLLMReleasing() || (requireAIChatEnabled && !s.GetCompanionFeatures(opCtx).AIChatEnabled) {
		localHost.Stop()
		return protocol.DSHStatusResponse{}, &DomainError{Sentinel: ErrInvalidArgument, Message: "已取消加载本地模型"}
	}
	localHost.CancelIdleStop()

	if lv := localHost.Status(); lv.State != "ready" || lv.ModelID != inst.ModelID {
		return protocol.DSHStatusResponse{}, &DomainError{Sentinel: ErrInvalidArgument, Message: "本地模型已停止或被删除，请重新启用"}
	}

	if err := s.syncLocalProviderToDSH(opCtx, client, inst); err != nil {
		localHost.Stop()
		if isOpCanceled(err) {
			return protocol.DSHStatusResponse{}, &DomainError{Sentinel: ErrInvalidArgument, Message: "已取消加载本地模型", Cause: err}
		}
		return protocol.DSHStatusResponse{}, s.classifyError(opCtx, err)
	}

	sessionID, err := s.EnsureActiveSession(opCtx)
	if err != nil {
		localHost.Stop()
		if isOpCanceled(err) {
			return protocol.DSHStatusResponse{}, &DomainError{Sentinel: ErrInvalidArgument, Message: "已取消加载本地模型", Cause: err}
		}
		return protocol.DSHStatusResponse{}, err
	}

	if lv := localHost.Status(); lv.State != "ready" || lv.ModelID != inst.ModelID {
		return protocol.DSHStatusResponse{}, &DomainError{Sentinel: ErrInvalidArgument, Message: "本地模型已停止或被删除，请重新启用"}
	}

	selected, err := client.SelectModel(opCtx, sessionID, protocol.DSHModelSelection{
		Provider: protocol.DSHLocalProviderID,
		Model:    inst.ModelID,
	})
	if err != nil {
		localHost.Stop()
		if isOpCanceled(err) {
			return protocol.DSHStatusResponse{}, &DomainError{Sentinel: ErrInvalidArgument, Message: "已取消加载本地模型", Cause: err}
		}
		return protocol.DSHStatusResponse{}, s.classifyError(opCtx, err)
	}
	if selected.Provider == "" || selected.Model == "" {
		selected = protocol.DSHModelSelection{
			Provider: protocol.DSHLocalProviderID,
			Model:    inst.ModelID,
		}
	}

	if s.store != nil {
		if setErr := s.store.SetSetting(opCtx, settingKeyActiveLocalLLMModel, inst.ModelID); setErr != nil {
			s.logger.Warn("persist active_local_llm_model_id failed", "error", setErr)
		}
		if requestedCtx > 0 {
			if requestedCtx == modelView.ContextWindow {
				s.deleteLocalContextWindowPref(opCtx, inst.ModelID)
			} else {
				s.saveLocalContextWindowPref(opCtx, inst.ModelID, requestedCtx)
			}
		}
	}

	status := s.waitDefaultModelSettled(opCtx, selected)
	s.mu.Lock()
	s.statusBroadcastGen++
	s.mu.Unlock()
	s.broadcastControl(protocol.ChatWSServerFrame{
		Type:      "status",
		SessionID: sessionID,
		Status:    &status,
	})
	return status, nil
}

func (s *ChatService) syncLocalProviderToDSH(ctx context.Context, client DSHClient, inst localllm.ActiveInstance) error {
	return client.SaveProvider(ctx, protocol.DSHLocalProviderID, protocol.UpdateDSHProviderRequest{
		SettingsNs:  "llm-pi-ai",
		DisplayName: "本地免费模型",
		API:         "openai-completions",
		BaseURL:     inst.BaseURL,
		APIKeyEnv:   protocol.DSHLocalAPIKeyEnv,
		APIKey:      inst.APIKey,
		Models: []protocol.DSHModelEntry{
			{
				ID:            inst.ModelID,
				Name:          firstNonEmptyStr(inst.ModelName, inst.ModelID),
				ContextWindow: inst.ContextWindow,
				MaxTokens:     inst.MaxTokens,
				Input:         []string{"text"},
			},
		},
	})
}

func (s *ChatService) autoRestoreLocalLLMAsync(status protocol.DSHStatusResponse) {
	if !s.GetCompanionFeatures(s.baseCtx).AIChatEnabled {
		return
	}
	var targetModel string
	if status.DefaultModel != nil && status.DefaultModel.Provider == protocol.DSHLocalProviderID && status.DefaultModel.Model != "" {
		targetModel = status.DefaultModel.Model
	} else if s.store != nil {
		if v, ok, err := s.store.GetSetting(s.baseCtx, settingKeyActiveLocalLLMModel); err == nil && ok && strings.TrimSpace(v) != "" {
			if status.DefaultModel == nil || status.DefaultModel.Provider == protocol.DSHLocalProviderID {
				targetModel = strings.TrimSpace(v)
			}
		}
	}
	if targetModel == "" {
		return
	}
	s.restoreLocalModelAsync(targetModel, true)
}

func (s *ChatService) restoreLocalModelAsync(targetModel string, requireAIChatEnabled bool) {
	targetModel = strings.TrimSpace(targetModel)
	if targetModel == "" {
		return
	}

	s.mu.Lock()
	if s.shuttingDown || s.localLLM == nil || s.localModels == nil {
		s.mu.Unlock()
		return
	}
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(s.baseCtx, 2*time.Minute)
		defer cancel()
		if s.isLocalLLMReleasing() || (requireAIChatEnabled && !s.GetCompanionFeatures(ctx).AIChatEnabled) {
			return
		}
		s.brainOpMu.Lock()
		_, err := s.activateLocalModelLocked(ctx, targetModel, 0, requireAIChatEnabled)
		s.brainOpMu.Unlock()
		if err != nil && ctx.Err() == nil && !errors.Is(err, ErrInvalidArgument) {
			s.logger.Warn("auto-restore local llm failed", "modelId", targetModel, "error", err)
		}
	}()
}

func (s *ChatService) loadLocalContextWindowPrefs(ctx context.Context) map[string]int {
	out := make(map[string]int)
	if s.store == nil {
		return out
	}
	raw, ok, err := s.store.GetSetting(ctx, settingKeyLocalLLMCtxWindows)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return out
	}
	var parsed map[string]int
	if json.Unmarshal([]byte(raw), &parsed) == nil {
		for id, ctxWin := range parsed {
			trimmed := strings.TrimSpace(id)
			if trimmed != "" && ctxWin >= minLocalLLMContextWindow && ctxWin <= maxLocalLLMContextWindow {
				out[trimmed] = ctxWin
			}
		}
	}
	return out
}

func (s *ChatService) saveLocalContextWindowPref(ctx context.Context, modelID string, ctxWin int) {
	if s.store == nil || strings.TrimSpace(modelID) == "" || validateLocalContextWindow(ctxWin) != nil || ctxWin <= 0 {
		return
	}
	cur := s.loadLocalContextWindowPrefs(ctx)
	cur[strings.TrimSpace(modelID)] = ctxWin
	encoded, err := json.Marshal(cur)
	if err != nil {
		return
	}
	if err := s.store.SetSetting(ctx, settingKeyLocalLLMCtxWindows, string(encoded)); err != nil {
		s.logger.Warn("persist local_llm_context_windows_json failed", "error", err)
	}
}

func (s *ChatService) deleteLocalContextWindowPref(ctx context.Context, modelID string) {
	if s.store == nil || strings.TrimSpace(modelID) == "" {
		return
	}
	cur := s.loadLocalContextWindowPrefs(ctx)
	key := strings.TrimSpace(modelID)
	if _, exists := cur[key]; !exists {
		return
	}
	delete(cur, key)
	encoded, err := json.Marshal(cur)
	if err != nil {
		return
	}
	if err := s.store.SetSetting(ctx, settingKeyLocalLLMCtxWindows, string(encoded)); err != nil {
		s.logger.Warn("delete local context window pref failed", "modelId", key, "error", err)
	}
}
