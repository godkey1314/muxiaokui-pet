package dsh

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"muxiaokui-companion/internal/protocol"
)

type ConfigurableProvider struct {
	Provider       string   `json:"provider"`
	DisplayName    string   `json:"displayName"`
	SettingsNs     string   `json:"settingsNs"`
	SettingsPath   []string `json:"settingsPath"`
	Declared       bool     `json:"declared,omitempty"`
	DefaultBaseURL string   `json:"defaultBaseURL,omitempty"`
	BaseURLEnv     []string `json:"baseURLEnv,omitempty"`
	NativeAuth     *struct {
		Env   []string `json:"env,omitempty"`
		OAuth bool     `json:"oauth,omitempty"`
	} `json:"nativeAuth,omitempty"`
	Error string `json:"error,omitempty"`
}

type ModelCatalogModel struct {
	ID          string                      `json:"id"`
	Name        string                      `json:"name"`
	Description string                      `json:"description,omitempty"`
	Reasoning   *protocol.DSHModelReasoning `json:"reasoning,omitempty"`
}

type ModelProviderGroup struct {
	ID     string              `json:"id"`
	Name   string              `json:"name"`
	Models []ModelCatalogModel `json:"models"`
}

type ModelCatalogValue struct {
	Default           protocol.DSHModelSelection `json:"default"`
	RoutableProviders []string                   `json:"routableProviders"`
	Groups            []ModelProviderGroup       `json:"groups"`
}

func (c *Client) ListConfigurableProviders(ctx context.Context) ([]ConfigurableProvider, error) {
	var out []ConfigurableProvider
	if err := c.CallRPC(ctx, "llm/listConfigurableProviders", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) ModelCatalog(ctx context.Context) (ModelCatalogValue, error) {
	var out ModelCatalogValue
	if err := c.CallRPC(ctx, "models/catalog", nil, &out); err != nil {
		return ModelCatalogValue{}, err
	}
	return out, nil
}

func (c *Client) DiscoverModels(ctx context.Context, req protocol.DiscoverDSHModelsRequest) ([]protocol.DSHModelEntry, error) {
	callCtx, cancel := context.WithTimeout(ctx, discoverRPCTimeout)
	defer cancel()

	settingsNs := strings.TrimSpace(req.SettingsNs)
	if settingsNs == "" {
		settingsNs = "llm-pi-ai"
	} else if settingsNs != "llm-pi-ai" && !strings.HasPrefix(settingsNs, "llm-") {
		return nil, fmt.Errorf("%w: 非法模型配置命名空间 %q", ErrInvalidInput, settingsNs)
	}

	// Only llm-pi-ai registers `llm/discoverModels` in DSH 0.3.0-rc.3; single-provider DeepSeek
	// namespaces (`llm-deepseek` / `llm-deepseek-api-key`) publish their live catalog via `models/catalog`.
	if settingsNs != "llm-pi-ai" {
		if strings.TrimSpace(req.BaseURL) == "" {
			catalog, err := c.ModelCatalog(callCtx)
			if err != nil {
				return nil, err
			}
			targetID := strings.TrimSpace(req.Provider)
			if targetID == "" {
				targetID = "deepseek-official"
			}
			for _, g := range catalog.Groups {
				if g.ID == targetID && len(g.Models) > 0 {
					out := make([]protocol.DSHModelEntry, 0, len(g.Models))
					for _, m := range g.Models {
						name := strings.TrimSpace(m.Name)
						if name == "" {
							name = m.ID
						}
						out = append(out, protocol.DSHModelEntry{
							ID:          m.ID,
							Name:        name,
							Description: m.Description,
							Reasoning:   normalizeReasoning(m.Reasoning),
						})
					}
					return out, nil
				}
			}
			// Before an API key is configured, single-provider namespaces (e.g. llm-deepseek) may not appear
			// in live models/catalog; read their declared built-in models from settings/describe.
			if desc, dErr := c.DescribeSettings(callCtx); dErr == nil {
				for _, ns := range desc.Namespaces {
					if ns.Ns != settingsNs || len(ns.Value) == 0 {
						continue
					}
					var val map[string]any
					if json.Unmarshal(ns.Value, &val) == nil {
						if declared := parseConfiguredModels(val); len(declared) > 0 {
							return declared, nil
						}
					}
				}
			}
			return []protocol.DSHModelEntry{}, nil
		}
		// Custom BaseURL override on a built-in DeepSeek provider probes via llm-pi-ai.
		settingsNs = "llm-pi-ai"
		req.Provider = ""
	}

	wireReq := map[string]any{}
	if v := strings.TrimSpace(req.Provider); v != "" {
		wireReq["provider"] = v
	}
	if v := strings.TrimSpace(req.BaseURL); v != "" {
		wireReq["baseURL"] = v
	}
	if v := strings.TrimSpace(req.API); v != "" {
		wireReq["api"] = v
	}
	if v := strings.TrimSpace(req.APIKey); v != "" {
		wireReq["apiKey"] = v
	}

	var raw []struct {
		ID              string   `json:"id"`
		Name            string   `json:"name,omitempty"`
		ContextWindow   int      `json:"contextWindow,omitempty"`
		MaxTokens       int      `json:"maxTokens,omitempty"`
		InputModalities []string `json:"inputModalities,omitempty"`
	}
	if err := c.CallRPC(callCtx, "llm/discoverModels", map[string]any{
		"settingsNs": settingsNs,
		"request":    wireReq,
	}, &raw); err != nil {
		return nil, err
	}
	out := make([]protocol.DSHModelEntry, 0, len(raw))
	for _, m := range raw {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = m.ID
		}
		out = append(out, protocol.DSHModelEntry{
			ID:            m.ID,
			Name:          name,
			ContextWindow: m.ContextWindow,
			MaxTokens:     m.MaxTokens,
			Input:         m.InputModalities,
		})
	}
	c.attachDiscoverReasoning(callCtx, req.Provider, out)
	return out, nil
}

// GetProvidersSnapshot aggregates native DSH providers, settings, credentials status (write-only),
// and routable model catalog into a single frontend-friendly view, executing the three independent
// metadata RPCs in parallel to minimize startup and refresh latency.
func (c *Client) GetProvidersSnapshot(ctx context.Context) (protocol.DSHProvidersResponse, error) {
	subCtx, subCancel := context.WithCancel(ctx)
	defer subCancel()

	var (
		wg           sync.WaitGroup
		configurable []ConfigurableProvider
		cfgErr       error
		settingsDesc SettingsDescribeValue
		descErr      error
		catalog      ModelCatalogValue
		catErr       error
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		configurable, cfgErr = c.ListConfigurableProviders(subCtx)
		if cfgErr != nil {
			subCancel()
		}
	}()
	go func() {
		defer wg.Done()
		settingsDesc, descErr = c.DescribeSettings(subCtx)
		if descErr != nil {
			subCancel()
		}
	}()
	go func() {
		defer wg.Done()
		catalog, catErr = c.ModelCatalog(subCtx)
		if catErr != nil {
			subCancel()
		}
	}()
	wg.Wait()

	if cfgErr != nil {
		return protocol.DSHProvidersResponse{}, cfgErr
	}
	if descErr != nil {
		return protocol.DSHProvidersResponse{}, descErr
	}
	if catErr != nil {
		return protocol.DSHProvidersResponse{}, catErr
	}

	nsMap := make(map[string]map[string]any, len(settingsDesc.Namespaces))
	userNsMap := make(map[string]map[string]any, len(settingsDesc.Namespaces))
	for _, ns := range settingsDesc.Namespaces {
		var parsed map[string]any
		if len(ns.Value) > 0 && json.Unmarshal(ns.Value, &parsed) == nil {
			nsMap[ns.Ns] = parsed
		}
		var parsedUser map[string]any
		if len(ns.User) > 0 && json.Unmarshal(ns.User, &parsedUser) == nil {
			userNsMap[ns.Ns] = parsedUser
		}
	}

	routableSet := make(map[string]bool, len(catalog.RoutableProviders))
	for _, id := range catalog.RoutableProviders {
		if id == "deepseek-account" {
			continue
		}
		routableSet[id] = true
	}
	groupModels := make(map[string][]protocol.DSHModelEntry, len(catalog.Groups))
	modelGroups := make([]protocol.DSHModelGroupView, 0, len(catalog.Groups))
	for _, g := range catalog.Groups {
		if g.ID == "deepseek-account" {
			// Skip interactive OAuth account models in headless mode so model selector matches API-key providers.
			continue
		}
		entries := make([]protocol.DSHModelEntry, 0, len(g.Models))
		for _, m := range g.Models {
			entries = append(entries, protocol.DSHModelEntry{
				ID:          m.ID,
				Name:        m.Name,
				Description: m.Description,
				Reasoning:   normalizeReasoning(m.Reasoning),
			})
		}
		groupModels[g.ID] = entries
		modelGroups = append(modelGroups, protocol.DSHModelGroupView{
			ID:     g.ID,
			Name:   g.Name,
			Models: entries,
		})
	}

	credRefsSet := make(map[string]struct{})
	views := make([]protocol.DSHProviderView, 0, len(configurable))
	seenProvider := make(map[string]bool, len(configurable))

	for _, cp := range configurable {
		if cp.Provider == "deepseek-account" {
			// Skip interactive OAuth account provider in headless mode; API-key providers remain fully available.
			continue
		}
		seenProvider[cp.Provider] = true
		profile := lookupNestedMap(nsMap[cp.SettingsNs], cp.SettingsPath)
		userProfile := lookupNestedMap(userNsMap[cp.SettingsNs], cp.SettingsPath)
		apiKeyEnv := stringField(profile, "apiKeyEnv")
		if apiKeyEnv == "" {
			apiKeyEnv = resolveDefaultAPIKeyEnv(cp)
		}
		if validCredRef(apiKeyEnv) {
			credRefsSet[apiKeyEnv] = struct{}{}
		}
		models := resolveProviderModels(parseConfiguredModels(profile), groupModels[cp.Provider])
		if models == nil {
			models = []protocol.DSHModelEntry{}
		}
		settingsPath := make([]string, len(cp.SettingsPath))
		copy(settingsPath, cp.SettingsPath)
		baseURLVal := stringField(userProfile, "baseURL")
		if baseURLVal == "" && len(cp.SettingsPath) > 0 {
			baseURLVal = stringField(profile, "baseURL")
		}
		views = append(views, protocol.DSHProviderView{
			ID:           cp.Provider,
			DisplayName:  firstNonEmpty(stringField(profile, "displayName"), cp.DisplayName, cp.Provider),
			SettingsNs:   cp.SettingsNs,
			SettingsPath: settingsPath,
			Custom:       cp.Declared,
			Configured:   len(userProfile) > 0 || (len(cp.SettingsPath) > 0 && len(profile) > 0),
			APIKeyEnv:    apiKeyEnv,
			API:          stringField(profile, "api"),
			BaseURL:      baseURLVal,
			DefaultBase:  cp.DefaultBaseURL,
			Models:       models,
			Routable:     routableSet[cp.Provider],
			Error:        cp.Error,
		})
	}

	// Include any user-defined custom routes stored under llm-pi-ai.providers not returned above.
	if piAI, ok := nsMap["llm-pi-ai"]; ok {
		if providersObj, ok := piAI["providers"].(map[string]any); ok {
			for routeID, rawProfile := range providersObj {
				if seenProvider[routeID] {
					continue
				}
				profile, _ := rawProfile.(map[string]any)
				apiKeyEnv := stringField(profile, "apiKeyEnv")
				if apiKeyEnv == "" {
					apiKeyEnv = defaultAPIKeyEnv(routeID)
				}
				if validCredRef(apiKeyEnv) {
					credRefsSet[apiKeyEnv] = struct{}{}
				}
				models := resolveProviderModels(parseConfiguredModels(profile), groupModels[routeID])
				if models == nil {
					models = []protocol.DSHModelEntry{}
				}
				views = append(views, protocol.DSHProviderView{
					ID:           routeID,
					DisplayName:  firstNonEmpty(stringField(profile, "displayName"), routeID),
					SettingsNs:   "llm-pi-ai",
					SettingsPath: []string{"providers", routeID},
					Custom:       true,
					Configured:   true,
					APIKeyEnv:    apiKeyEnv,
					API:          stringField(profile, "api"),
					BaseURL:      stringField(profile, "baseURL"),
					Models:       models,
					Routable:     routableSet[routeID],
				})
			}
		}
	}

	if len(credRefsSet) > 0 {
		refs := make([]string, 0, len(credRefsSet))
		for r := range credRefsSet {
			refs = append(refs, r)
		}
		sort.Strings(refs)
		if infos, cErr := c.DescribeCredentials(ctx, refs); cErr == nil {
			configuredMap := make(map[string]bool, len(infos))
			for _, info := range infos {
				configuredMap[info.Ref] = info.Configured
			}
			for i := range views {
				views[i].HasAPIKey = configuredMap[views[i].APIKeyEnv]
			}
		} else {
			c.logger.Warn("describe dsh credentials failed", "error", SanitizeSensitiveText(cErr.Error()))
		}
	}

	// Prioritize routable / configured providers and DeepSeek at top for clean UX.
	sort.SliceStable(views, func(i, j int) bool {
		score := func(v protocol.DSHProviderView) int {
			if v.HasAPIKey && v.Routable {
				return 0
			}
			if v.HasAPIKey || v.Configured {
				return 1
			}
			if v.Routable {
				return 2
			}
			if strings.Contains(strings.ToLower(v.ID), "deepseek") {
				return 3
			}
			return 4
		}
		si, sj := score(views[i]), score(views[j])
		if si != sj {
			return si < sj
		}
		return views[i].ID < views[j].ID
	})

	var defModel *protocol.DSHModelSelection
	if catalog.Default.Provider != "" && catalog.Default.Provider != "deepseek-account" && catalog.Default.Model != "" {
		cp := catalog.Default
		defModel = &cp
	}

	return protocol.DSHProvidersResponse{
		Ready:        true,
		DefaultModel: defModel,
		Providers:    views,
		ModelGroups:  modelGroups,
	}, nil
}
