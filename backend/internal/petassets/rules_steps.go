package petassets

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

func validateAndNormalizeRuleStep(
	ruleID string,
	phaseLabel string,
	stepNum int,
	s protocol.PetRuleStep,
	allowInteractive, allowUntilStateExit bool,
) (protocol.PetRuleStep, error) {
	kind := strings.TrimSpace(s.Kind)
	if kind == "" {
		kind = "perform"
	}
	if kind != "perform" && kind != "interactive" && kind != "move" {
		return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步的 kind %q 无效（仅支持 perform / interactive / move）", ErrInvalidRule, ruleID, phaseLabel, stepNum, s.Kind)
	}
	if !allowInteractive && (kind == "interactive" || s.Interactive != nil) {
		return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步不允许配置持续互动玩法（仅支持剧场播片 / 桌面移动）", ErrInvalidRule, ruleID, phaseLabel, stepNum)
	}

	perfID := strings.TrimSpace(s.PerformanceID)
	if perfID != "" && !isValidAssetID(perfID) {
		return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步的 performanceId %q 格式无效", ErrInvalidRule, ruleID, phaseLabel, stepNum, s.PerformanceID)
	}
	equipItemIDs, err := normalizeStepSlugList(s.EquipItemIDs, maxRuleStepEquipItems, ruleID, phaseLabel, stepNum, "临时穿戴", "equipItemId")
	if err != nil {
		return protocol.PetRuleStep{}, err
	}
	voiceSlot := strings.TrimSpace(s.VoiceSlot)
	if voiceSlot != "" && !isValidRuleSlug(voiceSlot) {
		return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步的 voiceSlot %q 格式无效", ErrInvalidRule, ruleID, phaseLabel, stepNum, s.VoiceSlot)
	}
	bubbleText := strings.TrimSpace(s.BubbleText)
	if utf8.RuneCountInString(bubbleText) > maxStepBubbleTextRunes {
		return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步的 bubbleText 长度超出 %d 字符上限", ErrInvalidRule, ruleID, phaseLabel, stepNum, maxStepBubbleTextRunes)
	}

	base := protocol.PetRuleStep{
		PerformanceID: perfID,
		EquipItemIDs:  equipItemIDs,
		VoiceSlot:     voiceSlot,
		BubbleText:    bubbleText,
	}
	durationMode, err := validateStepDurationMode(ruleID, phaseLabel, stepNum, kind, s.DurationMode, s.DurationMS, allowUntilStateExit)
	if err != nil {
		return protocol.PetRuleStep{}, err
	}
	if kind == "move" {
		return validateAndNormalizeMoveStep(ruleID, phaseLabel, stepNum, s, base)
	}
	if kind != "interactive" && s.Interactive != nil {
		return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步不是持续互动步骤，不支持配置 interactive", ErrInvalidRule, ruleID, phaseLabel, stepNum)
	}
	if s.Move != nil {
		return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步非桌面移动类型，不支持配置 move", ErrInvalidRule, ruleID, phaseLabel, stepNum)
	}
	if kind == "interactive" {
		if s.DurationMS != 0 {
			return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步为持续互动玩法，durationMs 须省略或为 0", ErrInvalidRule, ruleID, phaseLabel, stepNum)
		}
		if s.QuickAction != nil {
			return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步为持续互动玩法，不支持配置 quickAction", ErrInvalidRule, ruleID, phaseLabel, stepNum)
		}
		if s.Interactive == nil {
			return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步为持续互动玩法，必须提供 interactive 配置", ErrInvalidRule, ruleID, phaseLabel, stepNum)
		}
		normInteractive, err := validateAndNormalizeInteractiveStepConfig(ruleID, stepNum, *s.Interactive)
		if err != nil {
			return protocol.PetRuleStep{}, err
		}
		base.Kind = "interactive"
		base.Interactive = normInteractive
		return base, nil
	}

	var quickAction *protocol.PetQuickAction
	if s.QuickAction != nil {
		qaType := strings.TrimSpace(s.QuickAction.Type)
		qaLabel := strings.TrimSpace(s.QuickAction.Label)
		labelRunes := utf8.RuneCountInString(qaLabel)
		if labelRunes < 1 || labelRunes > maxQuickActionLabelRunes {
			return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步的 quickAction.label 须为 1~%d 字符", ErrInvalidRule, ruleID, phaseLabel, stepNum, maxQuickActionLabelRunes)
		}
		switch qaType {
		case "open_inventory":
			cat := strings.TrimSpace(s.QuickAction.Category)
			if cat != "" && !isValidItemCategory(cat) {
				return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步的 quickAction.category %q 无效", ErrInvalidRule, ruleID, phaseLabel, stepNum, s.QuickAction.Category)
			}
			quickAction = &protocol.PetQuickAction{Type: qaType, Label: qaLabel, Category: cat}
		case "trigger_rule":
			targetRuleID := strings.TrimSpace(s.QuickAction.RuleID)
			if targetRuleID == "" {
				return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步的 trigger_rule 必须填写 ruleId", ErrInvalidRule, ruleID, phaseLabel, stepNum)
			}
			if !isValidRuleSlug(targetRuleID) {
				return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步的 quickAction.ruleId %q 无效", ErrInvalidRule, ruleID, phaseLabel, stepNum, s.QuickAction.RuleID)
			}
			quickAction = &protocol.PetQuickAction{Type: qaType, Label: qaLabel, RuleID: targetRuleID}
		case "dismiss":
			quickAction = &protocol.PetQuickAction{Type: qaType, Label: qaLabel}
		default:
			return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步包含不支持的 quickAction.type %q", ErrInvalidRule, ruleID, phaseLabel, stepNum, s.QuickAction.Type)
		}
	}

	base.Kind = "perform"
	base.DurationMode = durationMode
	base.DurationMS = s.DurationMS
	base.QuickAction = quickAction
	return base, nil
}

func normalizeStepSlugList(raw []string, maxLen int, ruleID, phaseLabel string, stepNum int, limitLabel, fieldName string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > maxLen {
		return nil, fmt.Errorf("%w: 规则 %q %s第 %d 步最多%s %d 项", ErrInvalidRule, ruleID, phaseLabel, stepNum, limitLabel, maxLen)
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, rawID := range raw {
		id := strings.TrimSpace(rawID)
		if !isValidRuleSlug(id) {
			return nil, fmt.Errorf("%w: 规则 %q %s第 %d 步包含无效的 %s %q", ErrInvalidRule, ruleID, phaseLabel, stepNum, fieldName, rawID)
		}
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out, nil
}

func validateAndNormalizeInteractiveStepConfig(
	ruleID string,
	stepNum int,
	cfg protocol.PetInteractiveStepConfig,
) (*protocol.PetInteractiveStepConfig, error) {
	mode := strings.TrimSpace(cfg.Mode)
	switch mode {
	case "tap_accelerate", "timed_performance", "cursor_chase":
	default:
		return nil, fmt.Errorf("%w: 规则 %q 第 %d 步持续互动模式 %q 无效（仅支持 tap_accelerate / timed_performance / cursor_chase）", ErrInvalidRule, ruleID, stepNum, cfg.Mode)
	}

	exitMode := strings.TrimSpace(cfg.ExitMode)
	if exitMode == "" {
		exitMode = "any"
	}
	if exitMode != "any" && exitMode != "all" {
		return nil, fmt.Errorf("%w: 规则 %q 第 %d 步持续互动 exitMode %q 无效（仅支持 any / all）", ErrInvalidRule, ruleID, stepNum, cfg.ExitMode)
	}

	if len(cfg.ExitConditions) < 1 || len(cfg.ExitConditions) > MaxInteractiveExitConditions {
		return nil, fmt.Errorf("%w: 规则 %q 第 %d 步持续互动结束条件数量必须在 1~%d 条之间", ErrInvalidRule, ruleID, stepNum, MaxInteractiveExitConditions)
	}
	normExits := make([]protocol.PetInteractiveExitCondition, 0, len(cfg.ExitConditions))
	for ei, ec := range cfg.ExitConditions {
		op := strings.TrimSpace(ec.Op)
		if op != "gte" {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 步第 %d 条结束条件的运算符 %q 无效（仅支持 gte）", ErrInvalidRule, ruleID, stepNum, ei+1, ec.Op)
		}
		metric := strings.TrimSpace(ec.Metric)
		lo, hi, metricOK := interactiveExitMetricBounds(mode, metric)
		if !metricOK {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 步的 %s 模式不支持结束条件指标 %q", ErrInvalidRule, ruleID, stepNum, mode, ec.Metric)
		}
		if !isFiniteInRange(ec.Value, lo, hi) {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 步结束条件 %s 的阈值必须在 %.0f~%.0f 之间", ErrInvalidRule, ruleID, stepNum, metric, lo, hi)
		}
		if (metric == "tap_count" || metric == "catch_count") && math.Trunc(ec.Value) != ec.Value {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 步结束条件 %s 的阈值必须为整数", ErrInvalidRule, ruleID, stepNum, metric)
		}
		normExits = append(normExits, protocol.PetInteractiveExitCondition{
			Metric: metric,
			Op:     "gte",
			Value:  round2(ec.Value),
		})
	}

	norm := &protocol.PetInteractiveStepConfig{
		Mode:           mode,
		ExitMode:       exitMode,
		ExitConditions: normExits,
	}

	switch mode {
	case "tap_accelerate":
		baseFPS := 6.0
		if cfg.BaseFPS != nil {
			baseFPS = *cfg.BaseFPS
		}
		if !isFiniteInRange(baseFPS, 1, 30) {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 步的 baseFps 须在 1~30 之间", ErrInvalidRule, ruleID, stepNum)
		}
		maxFPSVal := 24.0
		if cfg.MaxFPS != nil {
			maxFPSVal = *cfg.MaxFPS
		} else if maxFPSVal < baseFPS {
			maxFPSVal = baseFPS
		}
		if !isFiniteInRange(maxFPSVal, baseFPS, 60) {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 步的 maxFps 须在 %.1f~60 之间", ErrInvalidRule, ruleID, stepNum, baseFPS)
		}
		tapBoost := 2.4
		if cfg.TapBoost != nil {
			tapBoost = *cfg.TapBoost
		}
		if !isFiniteInRange(tapBoost, 0.2, 20) {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 步的 tapBoost 须在 0.2~20 之间", ErrInvalidRule, ruleID, stepNum)
		}
		decay := 1.2
		if cfg.DecayPerSec != nil {
			decay = *cfg.DecayPerSec
		}
		if !isFiniteInRange(decay, 0, 20) {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 步的 decayPerSec 须在 0~20 之间", ErrInvalidRule, ruleID, stepNum)
		}
		norm.BaseFPS = newFloat64Ptr(round2(baseFPS))
		norm.MaxFPS = newFloat64Ptr(round2(maxFPSVal))
		norm.TapBoost = newFloat64Ptr(round2(tapBoost))
		norm.DecayPerSec = newFloat64Ptr(round2(decay))

	case "timed_performance":
		norm.AllowTapCombo = cfg.AllowTapCombo

	case "cursor_chase":
		chaseSpeed := 240.0
		if cfg.ChaseSpeedPx != nil {
			chaseSpeed = *cfg.ChaseSpeedPx
		}
		if !isFiniteInRange(chaseSpeed, 80, 520) {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 步的 chaseSpeedPx 须在 80~520 之间", ErrInvalidRule, ruleID, stepNum)
		}
		catchRadius := 72.0
		if cfg.CatchRadiusPx != nil {
			catchRadius = *cfg.CatchRadiusPx
		}
		if !isFiniteInRange(catchRadius, 24, 220) {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 步的 catchRadiusPx 须在 24~220 之间", ErrInvalidRule, ruleID, stepNum)
		}
		if cfg.BaseFPS != nil {
			baseFPS := *cfg.BaseFPS
			if !isFiniteInRange(baseFPS, 1, 30) {
				return nil, fmt.Errorf("%w: 规则 %q 第 %d 步的 baseFps 须在 1~30 之间", ErrInvalidRule, ruleID, stepNum)
			}
			norm.BaseFPS = newFloat64Ptr(round2(baseFPS))
		}
		cursorItemID := strings.TrimSpace(cfg.CursorItemID)
		if cursorItemID != "" && !isValidRuleSlug(cursorItemID) {
			return nil, fmt.Errorf("%w: 规则 %q 第 %d 步的 cursorItemId %q 无效", ErrInvalidRule, ruleID, stepNum, cfg.CursorItemID)
		}
		norm.ChaseSpeedPx = newFloat64Ptr(round2(chaseSpeed))
		norm.CatchRadiusPx = newFloat64Ptr(round2(catchRadius))
		norm.CursorItemID = cursorItemID
	}

	return norm, nil
}

func interactiveExitMetricBounds(mode, metric string) (float64, float64, bool) {
	switch mode {
	case "tap_accelerate":
		switch metric {
		case "elapsed_sec":
			return 1, 300, true
		case "tap_count":
			return 1, 200, true
		case "energy":
			return 1, 100, true
		}
	case "timed_performance":
		switch metric {
		case "elapsed_sec":
			return 1, 300, true
		case "tap_count":
			return 1, 200, true
		}
	case "cursor_chase":
		switch metric {
		case "elapsed_sec":
			return 1, 300, true
		case "catch_count":
			return 1, 30, true
		}
	}
	return 0, 0, false
}
