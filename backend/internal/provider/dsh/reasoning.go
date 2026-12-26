package dsh

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

// thinkingLevels mirrors @deepseek-ai/dsh-llm-pi-ai THINKING_LEVELS in escalation order.
var thinkingLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

func isThinkingLevel(level string) bool {
	for _, l := range thinkingLevels {
		if l == level {
			return true
		}
	}
	return false
}

// ValidateModelReasoningEfforts enforces the dsh-llm-pi-ai resolveModelReasoning refusals for one
// model entry's reasoningEfforts field: absent (nil) leaves the inherited capability untouched,
// null clears the configured override, false declares a non-reasoning model, and an object maps
// thinking levels to the wire values sent to the provider. Only "off" may hold null/empty; every
// other declared level needs a non-empty string and at least one non-off level must exist.
func ValidateModelReasoningEfforts(modelID string, raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var flag bool
	if err := json.Unmarshal(trimmed, &flag); err == nil {
		if flag {
			return fmt.Errorf("模型 %s 的推理等级配置无效：只能为 false 或档位映射", modelID)
		}
		return nil
	}
	var levels map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &levels); err != nil {
		return fmt.Errorf("模型 %s 的推理等级配置无效：必须为 false 或档位映射对象", modelID)
	}
	hasThinkingLevel := false
	for level, value := range levels {
		if !isThinkingLevel(level) {
			return fmt.Errorf("模型 %s 的推理等级包含未知档位 %q", modelID, level)
		}
		wire := bytes.TrimSpace(value)
		if bytes.Equal(wire, []byte("null")) {
			if level != "off" {
				return fmt.Errorf("模型 %s 的推理等级档位 %q 必须填写 API 参数值", modelID, level)
			}
			continue
		}
		var text string
		if err := json.Unmarshal(wire, &text); err != nil {
			return fmt.Errorf("模型 %s 的推理等级档位 %q 的 API 参数值必须是字符串", modelID, level)
		}
		if text == "" {
			return fmt.Errorf("模型 %s 的推理等级档位 %q 的 API 参数值不能为空", modelID, level)
		}
		if level != "off" {
			hasThinkingLevel = true
		}
	}
	if !hasThinkingLevel {
		return fmt.Errorf("模型 %s 的推理等级至少需要声明一个 Off 以外的档位", modelID)
	}
	return nil
}

// parseReasoningEffortsConfig extracts the stored reasoningEfforts override from one settings
// model entry as raw JSON so false and per-level wire spellings survive unchanged.
func parseReasoningEffortsConfig(obj map[string]any) json.RawMessage {
	value, ok := obj["reasoningEfforts"]
	if !ok || value == nil {
		return nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	trimmed := bytes.TrimSpace(encoded)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	return json.RawMessage(trimmed)
}

// normalizeReasoning keeps the efforts list non-nil so a model carrying reasoning metadata never
// serializes "efforts": null.
func normalizeReasoning(r *protocol.DSHModelReasoning) *protocol.DSHModelReasoning {
	if r == nil {
		return nil
	}
	if r.Efforts == nil {
		r.Efforts = []protocol.DSHReasoningEffort{}
	}
	return r
}

// attachCatalogReasoning fills each configured model entry's read-only Reasoning metadata from the
// models/catalog group of the same provider, matching by model id.
func attachCatalogReasoning(entries []protocol.DSHModelEntry, catalogModels []protocol.DSHModelEntry) {
	if len(entries) == 0 || len(catalogModels) == 0 {
		return
	}
	metaByID := make(map[string]*protocol.DSHModelReasoning, len(catalogModels))
	for _, m := range catalogModels {
		if _, seen := metaByID[m.ID]; !seen && m.Reasoning != nil {
			metaByID[m.ID] = normalizeReasoning(m.Reasoning)
		}
	}
	for i := range entries {
		if entries[i].Reasoning != nil {
			continue
		}
		if meta := metaByID[entries[i].ID]; meta != nil {
			entries[i].Reasoning = meta
		}
	}
}

// resolveProviderModels prefers a provider's configured models and grafts the catalog reasoning
// metadata onto them; a provider without configured models is served by the catalog group as-is.
func resolveProviderModels(configured []protocol.DSHModelEntry, catalogModels []protocol.DSHModelEntry) []protocol.DSHModelEntry {
	if len(configured) == 0 {
		return catalogModels
	}
	attachCatalogReasoning(configured, catalogModels)
	return configured
}

// attachDiscoverReasoning grafts models/catalog reasoning metadata onto llm/discoverModels results
// for a catalog route; discovery results carry none of their own and gateways have no catalog group.
func (c *Client) attachDiscoverReasoning(ctx context.Context, providerID string, entries []protocol.DSHModelEntry) {
	gid := strings.TrimSpace(providerID)
	if gid == "" || len(entries) == 0 {
		return
	}
	catalog, err := c.ModelCatalog(ctx)
	if err != nil {
		return
	}
	for _, g := range catalog.Groups {
		if g.ID != gid {
			continue
		}
		meta := make([]protocol.DSHModelEntry, 0, len(g.Models))
		for _, m := range g.Models {
			meta = append(meta, protocol.DSHModelEntry{ID: m.ID, Reasoning: normalizeReasoning(m.Reasoning)})
		}
		attachCatalogReasoning(entries, meta)
		return
	}
}

// existingModelEntries returns the model entries already stored in one settings profile value.
func existingModelEntries(profile map[string]any) []map[string]any {
	rawList, ok := profile["models"].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(rawList))
	for _, item := range rawList {
		if obj, ok := item.(map[string]any); ok {
			out = append(out, obj)
		}
	}
	return out
}

// buildWireModelEntries assembles the models array written to DSH settings. Each request entry
// starts from the existing same-id entry (shallow-copied key by key) so fields companion does not
// edit — compat, systemPromptUpdate, toolUpdate and friends — survive the rewrite, then the edited
// fields are overlaid. contextWindow and maxTokens are companion-owned: a positive request value is
// written and zero removes the stored override. reasoningEfforts keeps three states: nil keeps the
// stored value, JSON null removes it (inherit the catalog), false or an object is written as given.
// Only llm-pi-ai model entries accept reasoningEfforts, matching the DSH schema.
func buildWireModelEntries(reqModels []protocol.DSHModelEntry, existing []map[string]any, isPiAiDict bool) ([]map[string]any, error) {
	existingByID := make(map[string]map[string]any, len(existing))
	for _, item := range existing {
		id := strings.TrimSpace(stringField(item, "id"))
		if id == "" {
			continue
		}
		if _, dup := existingByID[id]; !dup {
			existingByID[id] = item
		}
	}
	out := make([]map[string]any, 0, len(reqModels))
	for _, m := range reqModels {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		entry := map[string]any{}
		for k, v := range existingByID[id] {
			entry[k] = v
		}
		entry["id"] = id
		if name := strings.TrimSpace(m.Name); name != "" {
			entry["name"] = name
		}
		if m.ContextWindow > 0 {
			entry["contextWindow"] = m.ContextWindow
		} else {
			delete(entry, "contextWindow")
		}
		if m.MaxTokens > 0 {
			entry["maxTokens"] = m.MaxTokens
		} else {
			delete(entry, "maxTokens")
		}
		if filtered := filterSupportedModalities(m.Input); len(filtered) > 0 {
			if isPiAiDict {
				entry["input"] = filtered
			} else {
				entry["inputModalities"] = filtered
			}
		}
		trimmed := bytes.TrimSpace(m.ReasoningEfforts)
		if len(trimmed) > 0 {
			if !isPiAiDict {
				return nil, fmt.Errorf("%w: 模型 %s 所属供应商不支持配置推理等级", ErrInvalidInput, id)
			}
			if bytes.Equal(trimmed, []byte("null")) {
				delete(entry, "reasoningEfforts")
			} else {
				entry["reasoningEfforts"] = json.RawMessage(trimmed)
			}
		}
		out = append(out, entry)
	}
	return out, nil
}
