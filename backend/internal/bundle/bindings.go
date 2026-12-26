package bundle

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

// bindingRefSets holds the lower-cased rule ids, animation ids and voice slot slugs that minigame
// event bindings may reference; missing references are surfaced in preview and skipped on apply.
type bindingRefSets struct {
	rules      map[string]struct{}
	animations map[string]struct{}
	voiceSlots map[string]struct{}
}

func newBindingRefSets() bindingRefSets {
	return bindingRefSets{
		rules:      map[string]struct{}{},
		animations: map[string]struct{}{},
		voiceSlots: map[string]struct{}{},
	}
}

func addLowerKeys(dst map[string]struct{}, values []string) {
	for _, v := range values {
		if k := strings.ToLower(strings.TrimSpace(v)); k != "" {
			dst[k] = struct{}{}
		}
	}
}

// bindingMissingRefs returns human-readable Chinese labels for rule / performance / voice-slot
// references that do not exist in refs.
func bindingMissingRefs(b protocol.MinigameEventBinding, refs bindingRefSets) []string {
	var missing []string
	mode := strings.TrimSpace(b.Mode)
	if mode == "" {
		mode = "custom"
	}
	if mode == "rule" {
		if rid := strings.TrimSpace(b.RuleID); rid != "" {
			if _, ok := refs.rules[strings.ToLower(rid)]; !ok {
				missing = append(missing, "规则 "+rid)
			}
		}
		return missing
	}
	if b.Custom != nil {
		if pid := strings.TrimSpace(b.Custom.PerformanceID); pid != "" {
			if _, ok := refs.animations[strings.ToLower(pid)]; !ok {
				missing = append(missing, "演出 "+pid)
			}
		}
		if vs := strings.TrimSpace(b.Custom.VoiceSlot); vs != "" {
			if _, ok := refs.voiceSlots[strings.ToLower(vs)]; !ok {
				missing = append(missing, "语音槽位 "+vs)
			}
		}
	}
	return missing
}

// characterBindingsPayload mirrors live2d/minigame-bindings.json and ExportCharacterBindingsJSON:
// { "<gameId>": { "globalThrottleMs": n, "bindings": [ ... ] } }.
type characterBindingsPayload map[string]struct {
	GlobalThrottleMS *int                            `json:"globalThrottleMs,omitempty"`
	Bindings         []protocol.MinigameEventBinding `json:"bindings"`
}

func parseBindingsPayload(raw []byte) (characterBindingsPayload, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	var out characterBindingsPayload
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%w: 小游戏绑定 JSON 解析失败: %v", ErrInvalidBundle, err)
	}
	return out, nil
}

func normalizeBindingForCompare(b protocol.MinigameEventBinding) protocol.MinigameEventBinding {
	out := b
	out.EventKey = strings.TrimSpace(out.EventKey)
	out.Mode = strings.TrimSpace(out.Mode)
	if out.Mode == "" {
		out.Mode = "custom"
	}
	out.RuleID = strings.TrimSpace(out.RuleID)
	if out.Mode == "custom" {
		out.RuleID = ""
	} else {
		out.Custom = nil
	}
	return out
}

func bindingsEqual(a, b protocol.MinigameEventBinding) bool {
	return reflect.DeepEqual(normalizeBindingForCompare(a), normalizeBindingForCompare(b))
}

func bindingKey(gameID, eventKey string) string {
	return gameID + "/" + eventKey
}

// collectLocalVoiceSlots returns every voice-pack slot slug across all locally installed packs
// (built-in and private) so binding reference checks treat them as existing.
func (s *Service) collectLocalVoiceSlots(ctx context.Context) []string {
	if s.packs == nil {
		return nil
	}
	list, err := s.packs.ListPacks(ctx)
	if err != nil {
		return nil
	}
	var out []string
	for _, it := range list.Items {
		view, vErr := s.packs.GetVoicePack(ctx, it.ID, false)
		if vErr != nil {
			continue
		}
		for _, sl := range view.Slots {
			out = append(out, sl.Slot)
		}
	}
	return out
}

// localCharacterRefIDs returns local rule ids and animation ids of a character via its asset snapshot.
func (s *Service) localCharacterRefIDs(ctx context.Context, modelID string) (rules []string, animations []string) {
	if s.petAssets == nil || strings.TrimSpace(modelID) == "" {
		return nil, nil
	}
	charMgr, err := s.petAssets.ForCharacter(modelID)
	if err != nil {
		return nil, nil
	}
	snap, err := charMgr.AssetSnapshot(ctx)
	if err != nil {
		return nil, nil
	}
	for _, r := range snap.Rules {
		rules = append(rules, r.ID)
	}
	for _, a := range snap.Animations {
		animations = append(animations, a.ID)
	}
	return rules, animations
}
