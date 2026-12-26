package petassets

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

type triggerValidatorFunc func(ruleID string, t protocol.PetRuleTrigger) (protocol.PetRuleTrigger, error)

// triggerValidators provides a table-driven registry for all supported desktop-pet trigger types.
// Adding a new trigger (such as cursor_shake) requires registering one validator function here.
var triggerValidators = map[string]triggerValidatorFunc{
	"item_drop":      validateItemTrigger,
	"item_tease":     validateItemTrigger,
	"poke":           validatePokeTrigger,
	"cursor_orbit":   validateCursorOrbitTrigger,
	"hover_duration": validateHoverDurationTrigger,
	"idle_interval":  validateIdleIntervalTrigger,
	"schedule_time":  validateScheduleTimeTrigger,
	"holiday_date":   validateHolidayDateTrigger,
	"manual_play":    validateManualPlayTrigger,
	"ai_chat_state":  validateAIChatStateTrigger,
	"desktop_state":  validateDesktopStateTrigger,
}

func validateAndNormalizeTrigger(ruleID string, t protocol.PetRuleTrigger) (protocol.PetRuleTrigger, error) {
	typ := strings.TrimSpace(t.Type)
	if typ != "desktop_state" && strings.TrimSpace(t.DesktopState) != "" {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 %s 触发器不支持配置 desktopState", ErrInvalidRule, ruleID, typ)
	}
	validator, ok := triggerValidators[typ]
	if !ok {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 包含不支持的触发器类型 %q", ErrInvalidRule, ruleID, t.Type)
	}
	t.Type = typ
	return validator(ruleID, t)
}

func validateItemTrigger(ruleID string, t protocol.PetRuleTrigger) (protocol.PetRuleTrigger, error) {
	typ := t.Type
	itemID := strings.TrimSpace(t.ItemID)
	if itemID != "" && !isValidRuleSlug(itemID) {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 %s 触发器 itemId %q 无效", ErrInvalidRule, ruleID, typ, t.ItemID)
	}
	cat := strings.TrimSpace(t.ItemCategory)
	if cat != "" && !isValidItemCategory(cat) {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 %s 触发器 itemCategory %q 无效", ErrInvalidRule, ruleID, typ, t.ItemCategory)
	}
	zone := strings.TrimSpace(t.Zone)
	if zone == "" {
		zone = "any"
	}
	if !isValidDropZone(zone) {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 %s 触发器 zone %q 无效", ErrInvalidRule, ruleID, typ, t.Zone)
	}
	return protocol.PetRuleTrigger{
		Type:         typ,
		ItemID:       itemID,
		ItemCategory: cat,
		Zone:         zone,
	}, nil
}

func validatePokeTrigger(ruleID string, t protocol.PetRuleTrigger) (protocol.PetRuleTrigger, error) {
	if t.WindowMS != 0 {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 poke 触发器不支持 windowMs", ErrInvalidRule, ruleID)
	}
	return protocol.PetRuleTrigger{Type: t.Type}, nil
}

func validateCursorOrbitTrigger(ruleID string, t protocol.PetRuleTrigger) (protocol.PetRuleTrigger, error) {
	if math.IsNaN(t.MinTurns) || math.IsInf(t.MinTurns, 0) || t.MinTurns < MinOrbitTurns || t.MinTurns > MaxOrbitTurns {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 cursor_orbit 触发器 minTurns 必须在 %.1f~%.0f 之间", ErrInvalidRule, ruleID, MinOrbitTurns, MaxOrbitTurns)
	}
	if t.WindowMS < 0 || (t.WindowMS > 0 && (t.WindowMS < MinOrbitWindowMS || t.WindowMS > MaxOrbitWindowMS)) {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 cursor_orbit 触发器 windowMs 必须为 0 或在 %d~%d 毫秒之间", ErrInvalidRule, ruleID, MinOrbitWindowMS, MaxOrbitWindowMS)
	}
	return protocol.PetRuleTrigger{
		Type:     t.Type,
		MinTurns: round2(t.MinTurns),
		WindowMS: t.WindowMS,
	}, nil
}

func validateHoverDurationTrigger(ruleID string, t protocol.PetRuleTrigger) (protocol.PetRuleTrigger, error) {
	if t.MinMS < MinHoverDurationMS || t.MinMS > MaxHoverDurationMS {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 hover_duration 触发器 minMs 必须在 %d~%d 毫秒之间", ErrInvalidRule, ruleID, MinHoverDurationMS, MaxHoverDurationMS)
	}
	return protocol.PetRuleTrigger{Type: t.Type, MinMS: t.MinMS}, nil
}

func validateIdleIntervalTrigger(ruleID string, t protocol.PetRuleTrigger) (protocol.PetRuleTrigger, error) {
	if t.IntervalMS < MinIdleIntervalMS || t.IntervalMS > MaxIdleIntervalMS {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 idle_interval 触发器 intervalMs 必须在 %d~%d 毫秒之间", ErrInvalidRule, ruleID, MinIdleIntervalMS, MaxIdleIntervalMS)
	}
	return protocol.PetRuleTrigger{Type: t.Type, IntervalMS: t.IntervalMS}, nil
}

func validateScheduleTimeTrigger(ruleID string, t protocol.PetRuleTrigger) (protocol.PetRuleTrigger, error) {
	if len(t.Times) == 0 || len(t.Times) > maxScheduleTimes {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 schedule_time 触发器须配置 1~%d 个时间点", ErrInvalidRule, ruleID, maxScheduleTimes)
	}
	seen := make(map[string]struct{}, len(t.Times))
	times := make([]string, 0, len(t.Times))
	for _, rawTime := range t.Times {
		trimmed := strings.TrimSpace(rawTime)
		if !isValidClockHHMM(trimmed) {
			return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 包含无效的定时时间 %q（须为 HH:MM，范围 00:00~23:59）", ErrInvalidRule, ruleID, rawTime)
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		times = append(times, trimmed)
	}
	return protocol.PetRuleTrigger{Type: t.Type, Times: times}, nil
}

func validateHolidayDateTrigger(ruleID string, t protocol.PetRuleTrigger) (protocol.PetRuleTrigger, error) {
	cal := strings.ToLower(strings.TrimSpace(t.Calendar))
	switch cal {
	case "gregorian":
		if t.Month < 1 || t.Month > 12 {
			return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的公历月份必须在 1~12 之间", ErrInvalidRule, ruleID)
		}
		maxDay := maxGregorianDay(t.Month)
		if t.Day < 1 || t.Day > maxDay {
			return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的公历 %d 月日期必须在 1~%d 之间", ErrInvalidRule, ruleID, t.Month, maxDay)
		}
	case "lunar":
		if t.Month < 1 || t.Month > 12 {
			return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的农历月份必须在 1~12 之间", ErrInvalidRule, ruleID)
		}
		if t.Day < 1 || t.Day > MaxLunarMonthDay {
			return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的农历日期必须在 1~%d 之间", ErrInvalidRule, ruleID, MaxLunarMonthDay)
		}
	default:
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 holiday_date calendar 仅支持 gregorian 或 lunar", ErrInvalidRule, ruleID)
	}
	return protocol.PetRuleTrigger{
		Type:     t.Type,
		Calendar: cal,
		Month:    t.Month,
		Day:      t.Day,
	}, nil
}

func validateManualPlayTrigger(ruleID string, t protocol.PetRuleTrigger) (protocol.PetRuleTrigger, error) {
	panelLabel := strings.TrimSpace(t.PanelLabel)
	if utf8.RuneCountInString(panelLabel) > maxPanelLabelRunes {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 panelLabel 超出 %d 字符上限", ErrInvalidRule, ruleID, maxPanelLabelRunes)
	}
	panelIcon := strings.TrimSpace(t.PanelIcon)
	if utf8.RuneCountInString(panelIcon) > maxPanelIconRunes {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 panelIcon 超出 %d 字符上限", ErrInvalidRule, ruleID, maxPanelIconRunes)
	}
	return protocol.PetRuleTrigger{
		Type:       t.Type,
		PanelLabel: panelLabel,
		PanelIcon:  panelIcon,
	}, nil
}

func validateAIChatStateTrigger(ruleID string, t protocol.PetRuleTrigger) (protocol.PetRuleTrigger, error) {
	aiState := strings.ToLower(strings.TrimSpace(t.AIState))
	if !isValidAIChatState(aiState) {
		return protocol.PetRuleTrigger{}, fmt.Errorf("%w: 规则 %q 的 ai_chat_state 仅支持 thinking / speaking / listening", ErrInvalidRule, ruleID)
	}
	return protocol.PetRuleTrigger{
		Type:    t.Type,
		AIState: aiState,
	}, nil
}

func isValidClockHHMM(raw string) bool {
	if len(raw) != 5 || raw[2] != ':' {
		return false
	}
	hh, errH := strconv.Atoi(raw[:2])
	mm, errM := strconv.Atoi(raw[3:])
	if errH != nil || errM != nil {
		return false
	}
	if raw[0] < '0' || raw[0] > '9' || raw[1] < '0' || raw[1] > '9' || raw[3] < '0' || raw[3] > '9' || raw[4] < '0' || raw[4] > '9' {
		return false
	}
	return hh >= 0 && hh <= 23 && mm >= 0 && mm <= 59
}
