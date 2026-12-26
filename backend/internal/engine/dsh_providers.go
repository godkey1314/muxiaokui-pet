package engine

import (
	"context"
	"net/http"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
)

func (s *ChatService) GetProviders(ctx context.Context) (protocol.DSHProvidersResponse, error) {
	client, err := s.requireClient(ctx)
	if err != nil {
		return protocol.DSHProvidersResponse{
			Ready:       false,
			Providers:   []protocol.DSHProviderView{},
			ModelGroups: []protocol.DSHModelGroupView{},
		}, nil
	}
	snap, err := client.GetProvidersSnapshot(ctx)
	if err != nil {
		return protocol.DSHProvidersResponse{}, s.classifyError(ctx, err)
	}
	if snap.Providers == nil {
		snap.Providers = []protocol.DSHProviderView{}
	}
	for i := range snap.Providers {
		if snap.Providers[i].Models == nil {
			snap.Providers[i].Models = []protocol.DSHModelEntry{}
		}
		if snap.Providers[i].SettingsPath == nil {
			snap.Providers[i].SettingsPath = []string{}
		}
	}
	if snap.ModelGroups == nil {
		snap.ModelGroups = []protocol.DSHModelGroupView{}
	}
	for i := range snap.ModelGroups {
		if snap.ModelGroups[i].Models == nil {
			snap.ModelGroups[i].Models = []protocol.DSHModelEntry{}
		}
	}
	return snap, nil
}

func (s *ChatService) SaveProvider(ctx context.Context, providerID string, req protocol.UpdateDSHProviderRequest) error {
	if err := validateDSHProviderSaveRequest(req); err != nil {
		return err
	}
	client, err := s.requireClient(ctx)
	if err != nil {
		return err
	}
	return s.classifyError(ctx, client.SaveProvider(ctx, providerID, req))
}

func (s *ChatService) DiscoverModels(ctx context.Context, req protocol.DiscoverDSHModelsRequest) ([]protocol.DSHModelEntry, error) {
	client, err := s.requireClient(ctx)
	if err != nil {
		return nil, err
	}
	models, err := client.DiscoverModels(ctx, req)
	if err != nil {
		return nil, s.classifyError(ctx, err)
	}
	if models == nil {
		return []protocol.DSHModelEntry{}, nil
	}
	return models, nil
}

func (s *ChatService) SetDefaultModel(ctx context.Context, req protocol.SetDSHDefaultModelRequest) (protocol.DSHModelSelection, error) {
	s.brainOpMu.Lock()
	defer s.brainOpMu.Unlock()

	provider := strings.TrimSpace(req.Provider)
	model := strings.TrimSpace(req.Model)
	if provider == "" || model == "" {
		return protocol.DSHModelSelection{}, &DomainError{Sentinel: ErrInvalidArgument, Message: "provider 与 model 不能为空"}
	}
	client, err := s.requireClient(ctx)
	if err != nil {
		return protocol.DSHModelSelection{}, err
	}
	sessionID, err := s.EnsureActiveSession(ctx)
	if err != nil {
		return protocol.DSHModelSelection{}, err
	}
	selected, err := client.SelectModel(ctx, sessionID, protocol.DSHModelSelection{
		Provider:        provider,
		Model:           model,
		ReasoningEffort: strings.TrimSpace(req.ReasoningEffort),
	})
	if err != nil {
		return protocol.DSHModelSelection{}, s.classifyError(ctx, err)
	}
	if provider != protocol.DSHLocalProviderID {
		// Free GPU VRAM immediately when switching from local LLM back to a cloud provider.
		if s.store != nil {
			_ = s.store.SetSetting(ctx, settingKeyActiveLocalLLMModel, "")
		}
		s.mu.Lock()
		localHost := s.localLLM
		s.mu.Unlock()
		if localHost != nil {
			localHost.Stop()
		}
	}
	status := s.waitDefaultModelSettled(ctx, selected)
	s.mu.Lock()
	s.statusBroadcastGen++
	s.mu.Unlock()
	s.broadcastControl(protocol.ChatWSServerFrame{
		Type:      "status",
		SessionID: sessionID,
		Status:    &status,
	})
	return selected, nil
}

func (s *ChatService) waitDefaultModelSettled(ctx context.Context, want protocol.DSHModelSelection) protocol.DSHStatusResponse {
	const (
		settleTimeout = 2500 * time.Millisecond
		pollInterval  = 50 * time.Millisecond
	)
	deadline := time.Now().Add(settleTimeout)
	for {
		status := s.Status(ctx)
		if want.Provider == "" || want.Model == "" {
			return status
		}
		if status.DefaultModel != nil && sameModelSelection(want, *status.DefaultModel) {
			return status
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			s.logger.Warn("dsh defaultModel did not settle within window after selectModel; returning accepted selection",
				"provider", want.Provider, "model", want.Model)
			cp := want
			status.DefaultModel = &cp
			return status
		}
		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return status
		case <-timer.C:
		}
	}
}

// WebSession hands the Studio DSH console an independent browser-logged-in DSH session via `GET /?token=`.
// The launch token itself never leaves provider/dsh.
func (s *ChatService) WebSession(ctx context.Context) (string, []*http.Cookie, error) {
	client, err := s.requireClientOrStart(ctx)
	if err != nil {
		return "", nil, err
	}
	baseURL, cookies, err := client.WebSession(ctx)
	if err != nil {
		return "", nil, s.classifyError(ctx, err)
	}
	return baseURL, cookies, nil
}
