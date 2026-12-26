package petassets

import (
	"fmt"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

const (
	minMoveSpeedPx    = 40.0
	maxMoveSpeedPx    = 420.0
	minMoveDurationMS = 1000
	maxMoveDurationMS = 30000
	minMoveDistancePx = 40.0
	maxMoveDistancePx = 2000.0
)

func cloneMoveStepConfig(src *protocol.PetMoveStepConfig) *protocol.PetMoveStepConfig {
	if src == nil {
		return nil
	}
	cp := *src
	cp.SpeedPx = cloneFloat64Ptr(src.SpeedPx)
	cp.MinDistancePx = cloneFloat64Ptr(src.MinDistancePx)
	cp.MaxDistancePx = cloneFloat64Ptr(src.MaxDistancePx)
	return &cp
}

func validateAndNormalizeMoveStep(
	ruleID string,
	phaseLabel string,
	stepNum int,
	s protocol.PetRuleStep,
	base protocol.PetRuleStep,
) (protocol.PetRuleStep, error) {
	if s.Interactive != nil {
		return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步为桌面移动，不支持配置 interactive", ErrInvalidRule, ruleID, phaseLabel, stepNum)
	}
	if s.DurationMS != 0 {
		return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步为桌面移动，外层 durationMs 须省略或为 0", ErrInvalidRule, ruleID, phaseLabel, stepNum)
	}
	if s.QuickAction != nil {
		return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步为桌面移动，不支持配置 quickAction", ErrInvalidRule, ruleID, phaseLabel, stepNum)
	}
	if s.Move == nil {
		return protocol.PetRuleStep{}, fmt.Errorf("%w: 规则 %q %s第 %d 步为桌面移动，必须提供 move 配置", ErrInvalidRule, ruleID, phaseLabel, stepNum)
	}
	normMove, err := validateAndNormalizeMoveConfig(ruleID, phaseLabel, stepNum, *s.Move)
	if err != nil {
		return protocol.PetRuleStep{}, err
	}
	base.Kind = "move"
	base.DurationMS = 0
	base.Move = normMove
	return base, nil
}

func validateAndNormalizeMoveConfig(
	ruleID string,
	phaseLabel string,
	stepNum int,
	cfg protocol.PetMoveStepConfig,
) (*protocol.PetMoveStepConfig, error) {
	mode := strings.TrimSpace(cfg.Mode)
	if mode != "horizontal" && mode != "plane_2d" {
		return nil, fmt.Errorf("%w: 规则 %q %s第 %d 步的 move.mode %q 无效（仅支持 horizontal / plane_2d）", ErrInvalidRule, ruleID, phaseLabel, stepNum, cfg.Mode)
	}

	direction := strings.TrimSpace(cfg.Direction)
	if mode == "horizontal" {
		if direction == "" {
			direction = "random"
		}
		if direction != "random" && direction != "left" && direction != "right" {
			return nil, fmt.Errorf("%w: 规则 %q %s第 %d 步的 move.direction %q 无效（horizontal 模式仅支持 random / left / right）", ErrInvalidRule, ruleID, phaseLabel, stepNum, cfg.Direction)
		}
	} else {
		if direction != "" && direction != "random" {
			return nil, fmt.Errorf("%w: 规则 %q %s第 %d 步的 plane_2d 模式不支持指定 move.direction %q", ErrInvalidRule, ruleID, phaseLabel, stepNum, cfg.Direction)
		}
		direction = ""
	}

	motionStyle := strings.TrimSpace(cfg.MotionStyle)
	if motionStyle == "" {
		motionStyle = "glide"
	}
	if motionStyle != "glide" && motionStyle != "hop" {
		return nil, fmt.Errorf("%w: 规则 %q %s第 %d 步的 move.motionStyle %q 无效（仅支持 glide / hop）", ErrInvalidRule, ruleID, phaseLabel, stepNum, cfg.MotionStyle)
	}

	norm := &protocol.PetMoveStepConfig{
		Mode:        mode,
		Direction:   direction,
		MotionStyle: motionStyle,
	}

	if cfg.SpeedPx != nil {
		if !isFiniteInRange(*cfg.SpeedPx, minMoveSpeedPx, maxMoveSpeedPx) {
			return nil, fmt.Errorf("%w: 规则 %q %s第 %d 步的 move.speedPx 须在 %.0f~%.0f 之间", ErrInvalidRule, ruleID, phaseLabel, stepNum, minMoveSpeedPx, maxMoveSpeedPx)
		}
		norm.SpeedPx = newFloat64Ptr(round2(*cfg.SpeedPx))
	}

	if cfg.DurationMS != 0 {
		if cfg.DurationMS < minMoveDurationMS || cfg.DurationMS > maxMoveDurationMS {
			return nil, fmt.Errorf("%w: 规则 %q %s第 %d 步的 move.durationMs 必须在 %d~%d 毫秒之间", ErrInvalidRule, ruleID, phaseLabel, stepNum, minMoveDurationMS, maxMoveDurationMS)
		}
		norm.DurationMS = cfg.DurationMS
	}

	if cfg.MinDistancePx != nil {
		if !isFiniteInRange(*cfg.MinDistancePx, minMoveDistancePx, maxMoveDistancePx) {
			return nil, fmt.Errorf("%w: 规则 %q %s第 %d 步的 move.minDistancePx 须在 %.0f~%.0f 之间", ErrInvalidRule, ruleID, phaseLabel, stepNum, minMoveDistancePx, maxMoveDistancePx)
		}
		norm.MinDistancePx = newFloat64Ptr(round2(*cfg.MinDistancePx))
	}

	if cfg.MaxDistancePx != nil {
		if !isFiniteInRange(*cfg.MaxDistancePx, minMoveDistancePx, maxMoveDistancePx) {
			return nil, fmt.Errorf("%w: 规则 %q %s第 %d 步的 move.maxDistancePx 须在 %.0f~%.0f 之间", ErrInvalidRule, ruleID, phaseLabel, stepNum, minMoveDistancePx, maxMoveDistancePx)
		}
		norm.MaxDistancePx = newFloat64Ptr(round2(*cfg.MaxDistancePx))
	}

	if cfg.MinDistancePx != nil && cfg.MaxDistancePx != nil && *cfg.MinDistancePx > *cfg.MaxDistancePx {
		return nil, fmt.Errorf("%w: 规则 %q %s第 %d 步的 move.minDistancePx 不能大于 move.maxDistancePx", ErrInvalidRule, ruleID, phaseLabel, stepNum)
	}

	return norm, nil
}
