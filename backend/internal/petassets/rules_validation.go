package petassets

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

func validateAndNormalizeRuleBundle(
	rawVars []protocol.PetStateVarSpec,
	rawRules []protocol.PetInteractionRule,
) ([]protocol.PetStateVarSpec, []protocol.PetInteractionRule, error) {
	normVars, err := validateAndNormalizeStateVars(rawVars)
	if err != nil {
		return nil, nil, err
	}
	normRules, err := validateAndNormalizeRules(rawRules)
	if err != nil {
		return nil, nil, err
	}
	return normVars, normRules, nil
}

func validateAndNormalizeStateVars(rawVars []protocol.PetStateVarSpec) ([]protocol.PetStateVarSpec, error) {
	if len(rawVars) > MaxPetStateVars {
		return nil, fmt.Errorf("%w: 玩法状态变量数量不能超过 %d 个", ErrInvalidRule, MaxPetStateVars)
	}
	out := make([]protocol.PetStateVarSpec, 0, len(rawVars))
	seenKeys := make(map[string]struct{}, len(rawVars))

	for i, sv := range rawVars {
		idx := i + 1
		key := strings.TrimSpace(sv.Key)
		if !isValidRuleSlug(key) {
			return nil, fmt.Errorf("%w: 第 %d 个状态变量的 key %q 无效（须为合法 slug）", ErrInvalidRule, idx, sv.Key)
		}
		if _, dup := seenKeys[key]; dup {
			return nil, fmt.Errorf("%w: 状态变量 key %q 重复", ErrInvalidRule, key)
		}
		seenKeys[key] = struct{}{}

		label := strings.TrimSpace(sv.Label)
		labelRunes := utf8.RuneCountInString(label)
		if labelRunes < 1 || labelRunes > maxStateVarLabelRunes {
			return nil, fmt.Errorf("%w: 状态变量 %q 的名称须为 1~%d 字符", ErrInvalidRule, key, maxStateVarLabelRunes)
		}

		typ := strings.TrimSpace(sv.Type)
		var normDefault any
		var normMin, normMax *float64
		switch typ {
		case "number":
			num, ok := asFiniteFloat(sv.DefaultValue)
			if !ok {
				return nil, fmt.Errorf("%w: 数值状态变量 %q 的默认值必须为有效数字", ErrInvalidRule, key)
			}
			if sv.Min != nil {
				if math.IsNaN(*sv.Min) || math.IsInf(*sv.Min, 0) {
					return nil, fmt.Errorf("%w: 状态变量 %q 的 min 必须为有效数字", ErrInvalidRule, key)
				}
				v := *sv.Min
				normMin = &v
			}
			if sv.Max != nil {
				if math.IsNaN(*sv.Max) || math.IsInf(*sv.Max, 0) {
					return nil, fmt.Errorf("%w: 状态变量 %q 的 max 必须为有效数字", ErrInvalidRule, key)
				}
				v := *sv.Max
				normMax = &v
			}
			if normMin != nil && normMax != nil && *normMax < *normMin {
				return nil, fmt.Errorf("%w: 状态变量 %q 的 max 不能小于 min", ErrInvalidRule, key)
			}
			if normMin != nil && num < *normMin {
				return nil, fmt.Errorf("%w: 状态变量 %q 的默认值不能小于 min", ErrInvalidRule, key)
			}
			if normMax != nil && num > *normMax {
				return nil, fmt.Errorf("%w: 状态变量 %q 的默认值不能大于 max", ErrInvalidRule, key)
			}
			normDefault = num
		case "boolean":
			b, ok := sv.DefaultValue.(bool)
			if !ok {
				return nil, fmt.Errorf("%w: 布尔状态变量 %q 的默认值必须为 true 或 false", ErrInvalidRule, key)
			}
			normDefault = b
		case "string":
			s, ok := sv.DefaultValue.(string)
			if !ok || utf8.RuneCountInString(strings.TrimSpace(s)) > maxStateVarStringRunes {
				return nil, fmt.Errorf("%w: 字符串状态变量 %q 的默认值须为 ≤ %d 字符字符串", ErrInvalidRule, key, maxStateVarStringRunes)
			}
			normDefault = strings.TrimSpace(s)
		default:
			return nil, fmt.Errorf("%w: 状态变量 %q 的类型 %q 无效（仅支持 number / boolean / string）", ErrInvalidRule, key, sv.Type)
		}

		if sv.DecayAfterMS < 0 || sv.DecayAfterMS > maxStateVarDecayMS {
			return nil, fmt.Errorf("%w: 状态变量 %q 的 decayAfterMs 必须在 0~%d 毫秒之间", ErrInvalidRule, key, maxStateVarDecayMS)
		}

		var normHud *protocol.PetStateVarHud
		if sv.Hud != nil {
			cat := strings.TrimSpace(sv.Hud.Category)
			if !isValidItemCategory(cat) {
				return nil, fmt.Errorf("%w: 状态变量 %q 的 hud.category %q 无效", ErrInvalidRule, key, sv.Hud.Category)
			}
			icon := strings.TrimSpace(sv.Hud.Icon)
			iconRunes := utf8.RuneCountInString(icon)
			if iconRunes < 1 || iconRunes > maxHudIconRunes {
				return nil, fmt.Errorf("%w: 状态变量 %q 的 hud.icon 须为 1~%d 字符", ErrInvalidRule, key, maxHudIconRunes)
			}
			fullFlagKey := strings.TrimSpace(sv.Hud.FullFlagKey)
			if fullFlagKey != "" && !isValidRuleSlug(fullFlagKey) {
				return nil, fmt.Errorf("%w: 状态变量 %q 的 hud.fullFlagKey %q 无效", ErrInvalidRule, key, sv.Hud.FullFlagKey)
			}
			fullPromptText := strings.TrimSpace(sv.Hud.FullPromptText)
			if utf8.RuneCountInString(fullPromptText) > maxHudTextRunes {
				return nil, fmt.Errorf("%w: 状态变量 %q 的 hud.fullPromptText 超出 %d 字符上限", ErrInvalidRule, key, maxHudTextRunes)
			}
			normHud = &protocol.PetStateVarHud{
				Category:       cat,
				Icon:           icon,
				FullFlagKey:    fullFlagKey,
				FullPromptText: fullPromptText,
			}
		}

		out = append(out, protocol.PetStateVarSpec{
			Key:          key,
			Label:        label,
			Type:         typ,
			DefaultValue: normDefault,
			Min:          normMin,
			Max:          normMax,
			Persist:      sv.Persist,
			DecayAfterMS: sv.DecayAfterMS,
			Hud:          normHud,
		})
	}
	return out, nil
}

func validateAndNormalizeRules(rawRules []protocol.PetInteractionRule) ([]protocol.PetInteractionRule, error) {
	if len(rawRules) > MaxPetInteractionRules {
		return nil, fmt.Errorf("%w: 交互规则数量不能超过 %d 条", ErrInvalidRule, MaxPetInteractionRules)
	}
	out := make([]protocol.PetInteractionRule, 0, len(rawRules))
	seenIDs := make(map[string]struct{}, len(rawRules))

	for i, r := range rawRules {
		idx := i + 1
		id := strings.TrimSpace(r.ID)
		if !isValidRuleSlug(id) {
			return nil, fmt.Errorf("%w: 第 %d 条规则的 id %q 无效（须为以小写字母或数字开头的 1~64 位小写字母、数字、短横线或下划线）", ErrInvalidRule, idx, r.ID)
		}
		if _, dup := seenIDs[id]; dup {
			return nil, fmt.Errorf("%w: 规则 id %q 重复", ErrInvalidRule, id)
		}
		seenIDs[id] = struct{}{}

		name := strings.TrimSpace(r.Name)
		nameRunes := utf8.RuneCountInString(name)
		if nameRunes < 1 || nameRunes > maxRuleNameRunes {
			return nil, fmt.Errorf("%w: 规则 %q 的名称须为 1~%d 字符", ErrInvalidRule, id, maxRuleNameRunes)
		}
		if r.CooldownMS < minRuleCooldownMS || r.CooldownMS > maxRuleCooldownMS {
			return nil, fmt.Errorf("%w: 规则 %q 的冷却时间必须在 %d~%d 毫秒之间", ErrInvalidRule, id, minRuleCooldownMS, maxRuleCooldownMS)
		}
		if r.Weight < minRuleWeight || r.Weight > maxRuleWeight {
			return nil, fmt.Errorf("%w: 规则 %q 的随机权重必须在 %d~%d 之间", ErrInvalidRule, id, minRuleWeight, maxRuleWeight)
		}

		if len(r.Triggers) < 1 || len(r.Triggers) > MaxPetRuleTriggers {
			return nil, fmt.Errorf("%w: 规则 %q 的触发来源数量必须在 1~%d 之间", ErrInvalidRule, id, MaxPetRuleTriggers)
		}
		normTriggers := make([]protocol.PetRuleTrigger, 0, len(r.Triggers))
		for _, trig := range r.Triggers {
			nt, trigErr := validateAndNormalizeTrigger(id, trig)
			if trigErr != nil {
				return nil, trigErr
			}
			normTriggers = append(normTriggers, nt)
		}

		condMode := strings.TrimSpace(r.ConditionMode)
		if condMode == "" {
			condMode = "all"
		}
		if condMode != "all" && condMode != "any" {
			return nil, fmt.Errorf("%w: 规则 %q 的 conditionMode %q 无效（仅支持 all / any）", ErrInvalidRule, id, r.ConditionMode)
		}

		normConditions, err := validateAndNormalizeConditions(id, r.Conditions)
		if err != nil {
			return nil, err
		}
		normAfterEffects, err := validateAndNormalizeEffects(id, r.AfterEffects)
		if err != nil {
			return nil, err
		}

		totalSteps := len(r.Steps) + len(r.AfterSteps)
		if totalSteps < 1 || totalSteps > MaxPetRuleSteps {
			return nil, fmt.Errorf("%w: 规则 %q 的触发中与触发后步骤合计必须在 1~%d 之间", ErrInvalidRule, id, MaxPetRuleSteps)
		}

		allowUntilStateExit := ruleSupportsUntilStateExit(normTriggers)
		var normSteps []protocol.PetRuleStep
		if len(r.Steps) > 0 {
			normSteps = make([]protocol.PetRuleStep, 0, len(r.Steps))
			for si, step := range r.Steps {
				ns, stepErr := validateAndNormalizeRuleStep(id, "触发中", si+1, step, true, allowUntilStateExit && si == len(r.Steps)-1)
				if stepErr != nil {
					return nil, stepErr
				}
				normSteps = append(normSteps, ns)
			}
		}

		var normAfterSteps []protocol.PetRuleStep
		if len(r.AfterSteps) > 0 {
			normAfterSteps = make([]protocol.PetRuleStep, 0, len(r.AfterSteps))
			for si, step := range r.AfterSteps {
				ns, stepErr := validateAndNormalizeRuleStep(id, "触发后", si+1, step, false, false)
				if stepErr != nil {
					return nil, stepErr
				}
				normAfterSteps = append(normAfterSteps, ns)
			}
		}

		out = append(out, protocol.PetInteractionRule{
			ID:            id,
			Name:          name,
			Enabled:       r.Enabled,
			CooldownMS:    r.CooldownMS,
			Weight:        r.Weight,
			Triggers:      normTriggers,
			ConditionMode: condMode,
			Conditions:    normConditions,
			Steps:         normSteps,
			AfterEffects:  normAfterEffects,
			AfterSteps:    normAfterSteps,
		})
	}
	return out, nil
}

func validateAndNormalizeConditions(ruleID string, raw []protocol.PetRuleCondition) ([]protocol.PetRuleCondition, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > MaxPetRuleConditions {
		return nil, fmt.Errorf("%w: 规则 %q 最多配置 %d 条条件", ErrInvalidRule, ruleID, MaxPetRuleConditions)
	}
	out := make([]protocol.PetRuleCondition, 0, len(raw))
	for i, c := range raw {
		varKey := strings.TrimSpace(c.VarKey)
		if !isValidRuleSlug(varKey) {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 条条件的 varKey %q 无效", ErrInvalidRule, ruleID, i+1, c.VarKey)
		}
		op := strings.TrimSpace(c.Op)
		if !isValidConditionOp(op) {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 条条件的运算符 %q 无效", ErrInvalidRule, ruleID, i+1, c.Op)
		}
		val, valKind, ok := normalizePrimitiveValue(c.Value)
		if !ok {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 条条件的 value 必须为数字、布尔或字符串", ErrInvalidRule, ruleID, i+1)
		}
		if (op == "gte" || op == "lte" || op == "gt" || op == "lt") && valKind != "number" {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 条条件的数值比较符 %q 仅支持数字值", ErrInvalidRule, ruleID, i+1, op)
		}
		out = append(out, protocol.PetRuleCondition{
			VarKey: varKey,
			Op:     op,
			Value:  val,
		})
	}
	return out, nil
}

func validateAndNormalizeEffects(ruleID string, raw []protocol.PetRuleEffect) ([]protocol.PetRuleEffect, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > MaxPetRuleEffects {
		return nil, fmt.Errorf("%w: 规则 %q 最多配置 %d 条状态副作用", ErrInvalidRule, ruleID, MaxPetRuleEffects)
	}
	out := make([]protocol.PetRuleEffect, 0, len(raw))
	for i, ef := range raw {
		typ := strings.TrimSpace(ef.Type)
		switch typ {
		case "set_var":
			varKey := strings.TrimSpace(ef.VarKey)
			if !isValidRuleSlug(varKey) {
				return nil, fmt.Errorf("%w: 规则 %q 第 %d 条副作用 set_var 缺少有效 varKey", ErrInvalidRule, ruleID, i+1)
			}
			val, _, ok := normalizePrimitiveValue(ef.Value)
			if !ok {
				return nil, fmt.Errorf("%w: 规则 %q 第 %d 条副作用 set_var 的 value 无效", ErrInvalidRule, ruleID, i+1)
			}
			out = append(out, protocol.PetRuleEffect{Type: typ, VarKey: varKey, Value: val})

		case "inc_var":
			varKey := strings.TrimSpace(ef.VarKey)
			if !isValidRuleSlug(varKey) {
				return nil, fmt.Errorf("%w: 规则 %q 第 %d 条副作用 inc_var 缺少有效 varKey", ErrInvalidRule, ruleID, i+1)
			}
			if ef.Delta == nil || math.IsNaN(*ef.Delta) || math.IsInf(*ef.Delta, 0) {
				return nil, fmt.Errorf("%w: 规则 %q 第 %d 条副作用 inc_var 缺少有效数字 delta", ErrInvalidRule, ruleID, i+1)
			}
			d := *ef.Delta
			out = append(out, protocol.PetRuleEffect{Type: typ, VarKey: varKey, Delta: &d})

		case "reset_var":
			varKey := strings.TrimSpace(ef.VarKey)
			if !isValidRuleSlug(varKey) {
				return nil, fmt.Errorf("%w: 规则 %q 第 %d 条副作用 reset_var 缺少有效 varKey", ErrInvalidRule, ruleID, i+1)
			}
			out = append(out, protocol.PetRuleEffect{Type: typ, VarKey: varKey})

		case "equip_dropped_item":
			slot := strings.TrimSpace(ef.Slot)
			if slot != "" && !isValidEquipSlot(slot) {
				return nil, fmt.Errorf("%w: 规则 %q 第 %d 条副作用 equip_dropped_item 的 slot %q 无效", ErrInvalidRule, ruleID, i+1, ef.Slot)
			}
			mode := strings.TrimSpace(ef.Mode)
			if mode == "" {
				mode = "manual"
			}
			if mode != "manual" && mode != "day" {
				return nil, fmt.Errorf("%w: 规则 %q 第 %d 条副作用 mode %q 无效（仅支持 manual / day）", ErrInvalidRule, ruleID, i+1, ef.Mode)
			}
			out = append(out, protocol.PetRuleEffect{Type: typ, Slot: slot, Mode: mode})

		case "equip_item":
			slot := strings.TrimSpace(ef.Slot)
			if !isValidEquipSlot(slot) {
				return nil, fmt.Errorf("%w: 规则 %q 第 %d 条副作用 equip_item 的 slot %q 无效", ErrInvalidRule, ruleID, i+1, ef.Slot)
			}
			itemID := strings.TrimSpace(ef.ItemID)
			if !isValidRuleSlug(itemID) {
				return nil, fmt.Errorf("%w: 规则 %q 第 %d 条副作用 equip_item 缺少有效 itemId", ErrInvalidRule, ruleID, i+1)
			}
			mode := strings.TrimSpace(ef.Mode)
			if mode == "" {
				mode = "manual"
			}
			if mode != "manual" && mode != "day" {
				return nil, fmt.Errorf("%w: 规则 %q 第 %d 条副作用 mode %q 无效（仅支持 manual / day）", ErrInvalidRule, ruleID, i+1, ef.Mode)
			}
			out = append(out, protocol.PetRuleEffect{Type: typ, Slot: slot, ItemID: itemID, Mode: mode})

		case "unequip_slot":
			slot := strings.TrimSpace(ef.Slot)
			if !isValidEquipSlot(slot) {
				return nil, fmt.Errorf("%w: 规则 %q 第 %d 条副作用 unequip_slot 的 slot %q 无效", ErrInvalidRule, ruleID, i+1, ef.Slot)
			}
			out = append(out, protocol.PetRuleEffect{Type: typ, Slot: slot})

		default:
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 条副作用类型 %q 不受支持", ErrInvalidRule, ruleID, i+1, ef.Type)
		}
	}
	return out, nil
}

func asFiniteFloat(raw any) (float64, bool) {
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	default:
		return 0, false
	}
}

func normalizePrimitiveValue(raw any) (any, string, bool) {
	if num, ok := asFiniteFloat(raw); ok {
		return num, "number", true
	}
	if b, ok := raw.(bool); ok {
		return b, "boolean", true
	}
	if s, ok := raw.(string); ok {
		trimmed := strings.TrimSpace(s)
		if utf8.RuneCountInString(trimmed) > maxStateVarStringRunes {
			return nil, "", false
		}
		return trimmed, "string", true
	}
	return nil, "", false
}

func isValidRuleSlug(id string) bool {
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
	return true
}

func isValidConditionOp(op string) bool {
	switch op {
	case "eq", "neq", "gte", "lte", "gt", "lt":
		return true
	default:
		return false
	}
}
