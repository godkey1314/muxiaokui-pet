package petassets

import (
	"fmt"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

func isValidAIChatState(s string) bool {
	switch s {
	case "thinking", "speaking", "listening":
		return true
	default:
		return false
	}
}
func isValidDesktopState(s string) bool {
	switch s {
	case "edge_peek", "snapped_bottom", "airborne", "landed", "landed_hard":
		return true
	default:
		return false
	}
}

func isSustainedDesktopState(s string) bool {
	switch s {
	case "edge_peek", "snapped_bottom", "airborne":
		return true
	default:
		return false
	}
}

func validateDesktopStateTrigger(ruleID string, t protocol.PetRuleTrigger) (protocol.PetRuleTrigger, error) {
	state := strings.ToLower(strings.TrimSpace(t.DesktopState))
	if !isValidDesktopState(state) {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 desktop_state 仅支持 edge_peek / snapped_bottom / airborne / landed / landed_hard", ErrInvalidRule, ruleID)
	}
	return protocol.PetRuleTrigger{
		Type:         "desktop_state",
		DesktopState: state,
	}, nil
}

func ruleSupportsUntilStateExit(triggers []protocol.PetRuleTrigger) bool {
	if len(triggers) == 0 {
		return false
	}
	for _, t := range triggers {
		switch t.Type {
		case "ai_chat_state":
			continue
		case "desktop_state":
			if !isSustainedDesktopState(t.DesktopState) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func normalizeStepDurationMode(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "fixed":
		return "", true
	case "until_state_exit":
		return "until_state_exit", true
	default:
		return "", false
	}
}

func validateStepDurationMode(
	ruleID, phaseLabel string,
	stepNum int,
	kind string,
	rawDurationMode string,
	durationMS int,
	allowUntilStateExit bool,
) (string, error) {
	if kind != "perform" {
		if strings.TrimSpace(rawDurationMode) != "" {
			return "", fmt.Errorf("%w: 规则 %q %s第 %d 步非剧场播片类型，不支持配置 durationMode", ErrInvalidRule, ruleID, phaseLabel, stepNum)
		}
		return "", nil
	}
	mode, ok := normalizeStepDurationMode(rawDurationMode)
	if !ok {
		return "", fmt.Errorf("%w: 规则 %q %s第 %d 步的 durationMode %q 无效（仅支持 fixed / until_state_exit）", ErrInvalidRule, ruleID, phaseLabel, stepNum, rawDurationMode)
	}
	if mode == "until_state_exit" {
		if !allowUntilStateExit {
			return "", fmt.Errorf("%w: 规则 %q %s第 %d 步配置了 until_state_exit，仅允许用于「触发中」最后一个步骤且所有触发器必须均为持续状态（ai_chat_state 或 edge_peek/snapped_bottom/airborne）", ErrInvalidRule, ruleID, phaseLabel, stepNum)
		}
		if durationMS != 0 {
			return "", fmt.Errorf("%w: 规则 %q %s第 %d 步为持续到状态结束模式，durationMs 须省略或为 0", ErrInvalidRule, ruleID, phaseLabel, stepNum)
		}
		return mode, nil
	}
	if durationMS < minStepDurationMS || durationMS > maxStepDurationMS {
		return "", fmt.Errorf("%w: 规则 %q %s第 %d 步的 durationMs 必须在 %d~%d 毫秒之间", ErrInvalidRule, ruleID, phaseLabel, stepNum, minStepDurationMS, maxStepDurationMS)
	}
	return "", nil
}
