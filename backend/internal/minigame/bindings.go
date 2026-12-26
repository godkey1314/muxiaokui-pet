package minigame

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

type storedGameBindings struct {
	GlobalThrottleMS *int                            `json:"globalThrottleMs,omitempty"`
	Bindings         []protocol.MinigameEventBinding `json:"bindings"`
}

const (
	maxBindingsGamesPerCharacter = 64
	maxBindingRuleIDRunes        = 64
)

// GetBindings returns the per-character event binding config for a minigame.
func (m *Manager) GetBindings(ctx context.Context, gameID, modelID string) (protocol.MinigameBindingsConfig, error) {
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return protocol.MinigameBindingsConfig{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return protocol.MinigameBindingsConfig{}, err
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	g, err := m.loadGameLocked(id)
	if err != nil {
		return protocol.MinigameBindingsConfig{}, err
	}
	bindingsMap, err := m.store.ReadBindingsMap(ctx, scopeModelID)
	if err != nil {
		return protocol.MinigameBindingsConfig{}, err
	}
	return normalizeBindingsForGame(g.id, scopeModelID, g.manifest, bindingsMap[g.id]), nil
}

// SaveBindings validates and persists per-character event bindings for one minigame.
func (m *Manager) SaveBindings(ctx context.Context, gameID, modelID string, req protocol.UpdateMinigameBindingsRequest) (protocol.MinigameBindingsConfig, error) {
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return protocol.MinigameBindingsConfig{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return protocol.MinigameBindingsConfig{}, err
	}
	if _, err := m.store.RequireWriter(); err != nil {
		return protocol.MinigameBindingsConfig{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	g, err := m.loadGameLocked(id)
	if err != nil {
		return protocol.MinigameBindingsConfig{}, err
	}

	validEventSet := make(map[string]struct{}, len(g.manifest.Events))
	for _, ev := range g.manifest.Events {
		validEventSet[ev.Key] = struct{}{}
	}

	stored, throttleMS, err := sanitizeGameBindings(g.id, req.GlobalThrottleMS, req.Bindings, validEventSet)
	if err != nil {
		return protocol.MinigameBindingsConfig{}, err
	}

	bindingsMap, err := m.store.ReadBindingsMap(ctx, scopeModelID)
	if err != nil {
		return protocol.MinigameBindingsConfig{}, err
	}
	bindingsMap[g.id] = stored
	if err := m.store.WriteBindingsMap(ctx, scopeModelID, bindingsMap); err != nil {
		return protocol.MinigameBindingsConfig{}, fmt.Errorf("persist minigame bindings: %w", err)
	}

	return protocol.MinigameBindingsConfig{
		GameID:           g.id,
		ModelID:          scopeModelID,
		GlobalThrottleMS: throttleMS,
		Bindings:         stored.Bindings,
	}, nil
}

func sanitizeGameBindings(
	gameID string,
	globalThrottleMS *int,
	bindings []protocol.MinigameEventBinding,
	validEventSet map[string]struct{},
) (storedGameBindings, int, error) {
	throttleMS := DefaultGlobalThrottleMS
	if globalThrottleMS != nil {
		throttleMS = *globalThrottleMS
	}
	if throttleMS < MinGlobalThrottleMS || throttleMS > MaxGlobalThrottleMS {
		return storedGameBindings{}, 0, fmt.Errorf("%w: 游戏 %q 全局防刷屏间隔须在 %d~%d 毫秒之间", ErrInvalidParam, gameID, MinGlobalThrottleMS, MaxGlobalThrottleMS)
	}
	if len(bindings) > maxEventsCount {
		return storedGameBindings{}, 0, fmt.Errorf("%w: 游戏 %q 事件绑定数量超过 %d 上限", ErrInvalidParam, gameID, maxEventsCount)
	}

	seen := make(map[string]struct{}, len(bindings))
	cleaned := make([]protocol.MinigameEventBinding, 0, len(bindings))
	for _, b := range bindings {
		evKey := strings.TrimSpace(b.EventKey)
		if validEventSet != nil {
			if _, ok := validEventSet[evKey]; !ok {
				return storedGameBindings{}, 0, fmt.Errorf("%w: 事件 %q 未在 game.json 中声明", ErrInvalidParam, evKey)
			}
		} else if !isValidEventKey(evKey) {
			return storedGameBindings{}, 0, fmt.Errorf("%w: 游戏 %q 包含非法事件标识 %q", ErrInvalidParam, gameID, b.EventKey)
		}
		if _, dup := seen[evKey]; dup {
			return storedGameBindings{}, 0, fmt.Errorf("%w: 游戏 %q 存在重复事件绑定 %q", ErrInvalidParam, gameID, evKey)
		}
		seen[evKey] = struct{}{}

		mode := strings.TrimSpace(b.Mode)
		if mode == "" {
			mode = "custom"
		}
		if mode != "rule" && mode != "custom" {
			return storedGameBindings{}, 0, fmt.Errorf("%w: 游戏 %q 事件 %q 绑定模式必须为 rule 或 custom", ErrInvalidParam, gameID, evKey)
		}
		if b.CooldownMS != nil && (*b.CooldownMS < 0 || *b.CooldownMS > MaxEventCooldownMS) {
			return storedGameBindings{}, 0, fmt.Errorf("%w: 游戏 %q 事件 %q 冷却时间须在 0~%d 毫秒之间", ErrInvalidParam, gameID, evKey, MaxEventCooldownMS)
		}
		if b.MinScore != nil && (*b.MinScore < 0 || *b.MinScore > maxReportedScore) {
			return storedGameBindings{}, 0, fmt.Errorf("%w: 游戏 %q 事件 %q 分数门槛超出允许范围", ErrInvalidParam, gameID, evKey)
		}
		ruleID := strings.TrimSpace(b.RuleID)
		if utf8.RuneCountInString(ruleID) > maxBindingRuleIDRunes {
			return storedGameBindings{}, 0, fmt.Errorf("%w: 游戏 %q 事件 %q 规则标识超出 %d 字符上限", ErrInvalidParam, gameID, evKey, maxBindingRuleIDRunes)
		}

		var cooldownCopy *int
		if b.CooldownMS != nil {
			v := *b.CooldownMS
			cooldownCopy = &v
		}
		var minScoreCopy *int
		if b.MinScore != nil {
			v := *b.MinScore
			minScoreCopy = &v
		}

		item := protocol.MinigameEventBinding{
			EventKey:   evKey,
			Enabled:    b.Enabled,
			Mode:       mode,
			RuleID:     ruleID,
			CooldownMS: cooldownCopy,
			MinScore:   minScoreCopy,
		}
		if item.Mode == "custom" {
			item.RuleID = ""
			if b.Custom != nil {
				custom, cErr := sanitizeCustomReaction(b.Custom)
				if cErr != nil {
					return storedGameBindings{}, 0, cErr
				}
				item.Custom = custom
			}
		} else {
			item.Custom = nil
		}
		cleaned = append(cleaned, item)
	}

	throttleCopy := throttleMS
	return storedGameBindings{
		GlobalThrottleMS: &throttleCopy,
		Bindings:         cleaned,
	}, throttleMS, nil
}

func parseAndSanitizeCharacterBindingsJSON(raw []byte) (map[string]storedGameBindings, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("%w: 小游戏绑定文件内容为空", ErrInvalidParam)
	}
	var decoded map[string]storedGameBindings
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("%w: 小游戏绑定 JSON 解析失败", ErrInvalidParam)
	}
	if decoded == nil {
		return nil, fmt.Errorf("%w: 小游戏绑定不能为 JSON null", ErrInvalidParam)
	}
	if len(decoded) > maxBindingsGamesPerCharacter {
		return nil, fmt.Errorf("%w: 小游戏绑定游戏数量超过 %d 上限", ErrInvalidParam, maxBindingsGamesPerCharacter)
	}

	cleanedMap := make(map[string]storedGameBindings, len(decoded))
	for rawGameID, entry := range decoded {
		gameID := strings.TrimSpace(rawGameID)
		if !isValidGameID(gameID) {
			return nil, fmt.Errorf("%w: 小游戏绑定包含非法游戏标识 %q", ErrInvalidParam, rawGameID)
		}
		if _, dup := cleanedMap[gameID]; dup {
			return nil, fmt.Errorf("%w: 小游戏绑定存在重复游戏标识 %q", ErrInvalidParam, gameID)
		}
		stored, _, err := sanitizeGameBindings(gameID, entry.GlobalThrottleMS, entry.Bindings, nil)
		if err != nil {
			return nil, err
		}
		cleanedMap[gameID] = stored
	}
	return cleanedMap, nil
}

// ValidateCharacterBindingsJSON validates a serialized character minigame-bindings.json payload
// without touching storage, enabling fail-closed pre-validation before multi-module bundle writes.
func ValidateCharacterBindingsJSON(raw []byte) error {
	_, err := parseAndSanitizeCharacterBindingsJSON(raw)
	return err
}

// ExportCharacterBindingsJSON serializes a Live2D character's persisted minigame companion
// bindings (`minigame_bindings_json:<modelId>`) under Manager lock for unified 3-folder bundle export.
// Returns (nil, false, nil) when the character has no saved bindings.
func (m *Manager) ExportCharacterBindingsJSON(ctx context.Context, modelID string) ([]byte, bool, error) {
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return nil, false, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	if !m.store.HasBackend() {
		return nil, false, nil
	}
	decoded, err := m.store.ReadBindingsMap(ctx, scopeModelID)
	if err != nil {
		return nil, false, err
	}
	if len(decoded) == 0 {
		return nil, false, nil
	}
	pretty, err := json.MarshalIndent(decoded, "", "  ")
	if err != nil {
		return nil, false, fmt.Errorf("marshal minigame bindings for %s: %w", scopeModelID, err)
	}
	return append(pretty, '\n'), true, nil
}

// ImportCharacterBindingsJSON strictly validates and persists a character's minigame companion
// bindings map under Manager lock so concurrent SaveBindings calls never suffer RMW races.
func (m *Manager) ImportCharacterBindingsJSON(ctx context.Context, modelID string, raw []byte) error {
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return err
	}
	if _, err := m.store.RequireWriter(); err != nil {
		return err
	}
	cleanedMap, err := parseAndSanitizeCharacterBindingsJSON(raw)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.store.WriteBindingsMap(ctx, scopeModelID, cleanedMap); err != nil {
		return fmt.Errorf("persist minigame bindings for %s: %w", scopeModelID, err)
	}
	return nil
}

// DeleteCharacterBindings clears persisted minigame companion bindings for a Live2D character
// under Manager lock (used for clean rollback when a newly imported character bundle fails mid-transaction).
func (m *Manager) DeleteCharacterBindings(ctx context.Context, modelID string) error {
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.store.ClearCharacterBindings(ctx, scopeModelID)
}

func normalizeModelScope(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultModelScopeID, nil
	}
	if !isValidModelScopeID(trimmed) {
		return "", fmt.Errorf("%w: 非法的角色模型标识", ErrInvalidParam)
	}
	return trimmed, nil
}

func normalizeBindingsForGame(gameID, modelID string, manifest protocol.MinigameManifest, stored storedGameBindings) protocol.MinigameBindingsConfig {
	throttle := DefaultGlobalThrottleMS
	if stored.GlobalThrottleMS != nil {
		throttle = *stored.GlobalThrottleMS
	}
	if throttle < MinGlobalThrottleMS || throttle > MaxGlobalThrottleMS {
		throttle = DefaultGlobalThrottleMS
	}

	validEventSet := make(map[string]struct{}, len(manifest.Events))
	for _, ev := range manifest.Events {
		validEventSet[ev.Key] = struct{}{}
	}
	bindings := make([]protocol.MinigameEventBinding, 0, len(stored.Bindings))
	for _, b := range stored.Bindings {
		if _, ok := validEventSet[b.EventKey]; !ok {
			continue
		}
		bindings = append(bindings, b)
	}
	return protocol.MinigameBindingsConfig{
		GameID:           gameID,
		ModelID:          modelID,
		GlobalThrottleMS: throttle,
		Bindings:         bindings,
	}
}

func isValidPerformanceID(id string) bool {
	if len(id) < 1 || len(id) > 64 {
		return false
	}
	first := id[0]
	if !((first >= 'a' && first <= 'z') || (first >= '0' && first <= '9')) {
		return false
	}
	for i := 1; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return !isWindowsReservedName(id)
}

func sanitizeCustomReaction(raw *protocol.MinigameCustomReaction) (*protocol.MinigameCustomReaction, error) {
	if raw == nil {
		return nil, nil
	}
	performanceID := strings.TrimSpace(raw.PerformanceID)
	if performanceID != "" && !isValidPerformanceID(performanceID) {
		return nil, fmt.Errorf("%w: 非法的人物演出标识 %q", ErrInvalidParam, performanceID)
	}

	bubbleText := strings.TrimSpace(raw.BubbleText)
	if utf8.RuneCountInString(bubbleText) > maxBubbleRunes {
		return nil, fmt.Errorf("%w: 气泡文案不能超过 %d 字符", ErrInvalidParam, maxBubbleRunes)
	}

	dur := raw.DurationMS
	if dur == 0 {
		dur = 3200
	}
	if dur < minCustomDurMS || dur > maxCustomDurMS {
		return nil, fmt.Errorf("%w: 反应持续时长须在 %d~%d 毫秒之间", ErrInvalidParam, minCustomDurMS, maxCustomDurMS)
	}

	return &protocol.MinigameCustomReaction{
		VoiceSlot:     strings.TrimSpace(raw.VoiceSlot),
		PerformanceID: performanceID,
		BubbleText:    bubbleText,
		DurationMS:    dur,
	}, nil
}
