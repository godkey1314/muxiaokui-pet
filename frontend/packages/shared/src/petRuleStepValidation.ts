import {
	type UntilStateExitEligibility,
	validateStepDurationModeForSave,
} from "./petDesktopState.ts";
import { MAX_RULE_STEP_EQUIP_ITEMS } from "./petEquipSlots.ts";
import {
	INTERACTIVE_ALLOWED_METRICS,
	INTERACTIVE_METRIC_LIMITS,
	PET_INTERACTIVE_EXIT_CONDITIONS_MAX,
} from "./petInteractiveStep.ts";
import { validateMoveStepConfig } from "./petMoveStep.ts";
import {
	PET_RULE_QUICK_ACTION_LABEL_MAX_RUNES,
	PET_RULE_STEP_BUBBLE_MAX_RUNES,
	PET_RULE_STEP_DURATION_MAX_MS,
	PET_RULE_STEP_DURATION_MIN_MS,
	VALID_INTERACTIVE_MODES,
	VALID_STEP_KINDS,
	WINDOWS_RESERVED_ASSET_IDS,
	countUnicodeRunes,
	isValidItemCategorySlug,
	isValidRuleSlug,
	readOptionalString,
} from "./petRuleConstants.ts";
import type {
	PetInteractiveLocalMetric,
	PetInteractiveMode,
	PetRuleStep,
	PetRuleStepKind,
} from "./petRuleProtocol.ts";

function validateInteractiveStepForSave(prefix: string, step: PetRuleStep): string | null {
	if (step.quickAction != null) {
		return `${prefix}为持续互动步骤，不支持配置快捷按钮 quickAction`;
	}
	const cfg = step.interactive;
	if (!cfg || typeof cfg !== "object") {
		return `${prefix}为持续互动步骤，缺少 interactive 配置`;
	}
	const modeRes = readOptionalString(cfg.mode);
	if (!modeRes.ok || !VALID_INTERACTIVE_MODES.has(modeRes.text)) {
		return `${prefix}的持续互动模式无效（仅支持 tap_accelerate / timed_performance / cursor_chase）`;
	}
	const mode = modeRes.text as PetInteractiveMode;
	const exitModeRes = readOptionalString(cfg.exitMode);
	if (!exitModeRes.ok) {
		return `${prefix}的结束条件模式 exitMode 仅支持 any / all`;
	}
	const exitMode = exitModeRes.text || "any";
	if (exitMode !== "any" && exitMode !== "all") {
		return `${prefix}的结束条件模式 exitMode 仅支持 any / all`;
	}
	if (
		!Array.isArray(cfg.exitConditions) ||
		cfg.exitConditions.length < 1 ||
		cfg.exitConditions.length > PET_INTERACTIVE_EXIT_CONDITIONS_MAX
	) {
		return `${prefix}须配置 1~${PET_INTERACTIVE_EXIT_CONDITIONS_MAX} 条局部变量结束条件`;
	}
	const allowedMetrics = INTERACTIVE_ALLOWED_METRICS[mode];
	for (let ci = 0; ci < cfg.exitConditions.length; ci++) {
		const cond = cfg.exitConditions[ci];
		if (!cond || typeof cond !== "object") {
			return `${prefix}第 ${ci + 1} 条结束条件格式无效`;
		}
		const exitOp = typeof cond.op === "string" ? cond.op.trim() : "";
		if (exitOp !== "gte") {
			return `${prefix}第 ${ci + 1} 条结束条件的运算符仅支持 gte`;
		}
		const metricStr = typeof cond.metric === "string" ? cond.metric.trim() : "";
		if (!allowedMetrics.includes(metricStr as PetInteractiveLocalMetric)) {
			return `${prefix}第 ${ci + 1} 条结束条件的指标「${String(cond.metric)}」不适用于当前互动模式 ${mode}`;
		}
		const metric = metricStr as PetInteractiveLocalMetric;
		const limits = INTERACTIVE_METRIC_LIMITS[metric];
		if (
			typeof cond.value !== "number" ||
			!Number.isFinite(cond.value) ||
			cond.value < limits.min ||
			cond.value > limits.max
		) {
			return `${prefix}第 ${ci + 1} 条结束条件的指标「${metric}」阈值须在 ${limits.min}~${limits.max} 之间`;
		}
		if (limits.integer && !Number.isInteger(cond.value)) {
			return `${prefix}第 ${ci + 1} 条结束条件的指标「${metric}」阈值须为整数`;
		}
	}

	if (mode === "tap_accelerate") {
		const baseFps = cfg.baseFps != null ? cfg.baseFps : 6;
		const defaultMaxFps =
			typeof baseFps === "number" && Number.isFinite(baseFps) ? Math.max(24, baseFps) : 24;
		const maxFps = cfg.maxFps != null ? cfg.maxFps : defaultMaxFps;
		const tapBoost = cfg.tapBoost != null ? cfg.tapBoost : 2.4;
		const decayPerSec = cfg.decayPerSec != null ? cfg.decayPerSec : 1.2;
		if (typeof baseFps !== "number" || !Number.isFinite(baseFps) || baseFps < 1 || baseFps > 30) {
			return `${prefix}的基础帧率须在 1~30 之间`;
		}
		if (typeof maxFps !== "number" || !Number.isFinite(maxFps) || maxFps < baseFps || maxFps > 60) {
			return `${prefix}的最高帧率须在基础帧率~60 之间`;
		}
		if (
			typeof tapBoost !== "number" ||
			!Number.isFinite(tapBoost) ||
			tapBoost < 0.2 ||
			tapBoost > 20
		) {
			return `${prefix}的每次点击加速值须在 0.2~20 之间`;
		}
		if (
			typeof decayPerSec !== "number" ||
			!Number.isFinite(decayPerSec) ||
			decayPerSec < 0 ||
			decayPerSec > 20
		) {
			return `${prefix}的每秒减速值须在 0~20 之间`;
		}
	} else if (mode === "timed_performance") {
		if (cfg.allowTapCombo != null && typeof cfg.allowTapCombo !== "boolean") {
			return `${prefix}的点击加速开关 allowTapCombo 须为布尔值`;
		}
	} else if (mode === "cursor_chase") {
		const spd = cfg.chaseSpeedPx != null ? cfg.chaseSpeedPx : 240;
		const rad = cfg.catchRadiusPx != null ? cfg.catchRadiusPx : 72;
		if (typeof spd !== "number" || !Number.isFinite(spd) || spd < 80 || spd > 520) {
			return `${prefix}的追逐速度须在 80~520 px/s 之间`;
		}
		if (typeof rad !== "number" || !Number.isFinite(rad) || rad < 24 || rad > 220) {
			return `${prefix}的抓捕判定半径须在 24~220 px 之间`;
		}
		if (
			cfg.baseFps != null &&
			(typeof cfg.baseFps !== "number" ||
				!Number.isFinite(cfg.baseFps) ||
				cfg.baseFps < 1 ||
				cfg.baseFps > 30)
		) {
			return `${prefix}的基础帧率须在 1~30 之间`;
		}
		const cursorItemRes = readOptionalString(cfg.cursorItemId);
		if (!cursorItemRes.ok) {
			return `${prefix}的跟随光标物品 ID 须为字符串`;
		}
		if (cursorItemRes.text && !isValidRuleSlug(cursorItemRes.text)) {
			return `${prefix}的跟随光标物品 ID「${cfg.cursorItemId}」无效`;
		}
	}
	return null;
}

export function validateRuleStepForSave(
	ruleLabel: string,
	phaseLabel: string,
	si: number,
	step: PetRuleStep | null | undefined,
	allowInteractive: boolean,
	untilExitEligibility: UntilStateExitEligibility,
): string | null {
	const prefix = `规则「${ruleLabel}」${phaseLabel}第 ${si + 1} 步`;
	if (!step || typeof step !== "object") {
		return `${prefix}格式无效`;
	}

	const kindRes = readOptionalString(step.kind);
	if (!kindRes.ok) {
		return `${prefix}的步骤类型无效（仅支持 perform / interactive / move）`;
	}
	const kindStr = kindRes.text || "perform";
	if (!VALID_STEP_KINDS.has(kindStr)) {
		return `${prefix}的步骤类型无效（仅支持 perform / interactive / move）`;
	}
	const kind = kindStr as PetRuleStepKind;
	if (!allowInteractive && (kind === "interactive" || step.interactive != null)) {
		return `${prefix}位于触发后阶段，禁止配置持续互动玩法`;
	}
	if (kind !== "interactive" && step.interactive != null) {
		return `${prefix}不是持续互动步骤，禁止配置 interactive 字段`;
	}
	if (kind !== "move" && step.move != null) {
		return `${prefix}不是桌面移动步骤，禁止配置 move 字段`;
	}

	const durErr = validateStepDurationModeForSave(
		prefix,
		kind,
		step,
		untilExitEligibility,
		PET_RULE_STEP_DURATION_MIN_MS,
		PET_RULE_STEP_DURATION_MAX_MS,
	);
	if (durErr) {
		return durErr;
	}
	if (kind === "move") {
		if (step.quickAction != null) {
			return `${prefix}为桌面移动步骤，不支持配置快捷按钮 quickAction`;
		}
		const moveErr = validateMoveStepConfig(step.move, prefix);
		if (moveErr) {
			return moveErr;
		}
	} else if (kind === "interactive") {
		const interErr = validateInteractiveStepForSave(prefix, step);
		if (interErr) {
			return interErr;
		}
	}

	const perfRes = readOptionalString(step.performanceId);
	if (!perfRes.ok) {
		return `${prefix}的演出 ID 须为字符串`;
	}
	if (
		perfRes.text &&
		(!isValidRuleSlug(perfRes.text) ||
			Object.hasOwn(WINDOWS_RESERVED_ASSET_IDS, perfRes.text.toLowerCase()))
	) {
		return `${prefix}的演出 ID 无效`;
	}
	if ("equipItemId" in step && Reflect.get(step, "equipItemId") !== undefined) {
		return `${prefix}不支持旧字段 equipItemId，请改用 equipItemIds`;
	}
	if (step.equipItemIds != null) {
		if (!Array.isArray(step.equipItemIds)) {
			return `${prefix}的临时佩戴物品列表须为数组`;
		}
		if (step.equipItemIds.length > MAX_RULE_STEP_EQUIP_ITEMS) {
			return `${prefix}最多临时佩戴 ${MAX_RULE_STEP_EQUIP_ITEMS} 件物品`;
		}
		for (const rawEquip of step.equipItemIds) {
			if (typeof rawEquip !== "string" || !isValidRuleSlug(rawEquip.trim())) {
				return `${prefix}包含无效的临时佩戴物品 ID「${String(rawEquip)}」`;
			}
		}
	}
	const voiceSlotRes = readOptionalString(step.voiceSlot);
	if (!voiceSlotRes.ok) {
		return `${prefix}的语音槽位标识须为字符串`;
	}
	if (voiceSlotRes.text && !isValidRuleSlug(voiceSlotRes.text)) {
		return `${prefix}的语音槽位标识须为合法 slug（a-z/0-9/-/_）`;
	}
	const bubbleRes = readOptionalString(step.bubbleText);
	if (!bubbleRes.ok) {
		return `${prefix}气泡文案须为字符串`;
	}
	if (countUnicodeRunes(bubbleRes.text) > PET_RULE_STEP_BUBBLE_MAX_RUNES) {
		return `${prefix}气泡文案不能超过 ${PET_RULE_STEP_BUBBLE_MAX_RUNES} 字符`;
	}
	if (step.quickAction != null) {
		const qa = step.quickAction as {
			type?: unknown;
			label?: unknown;
			category?: unknown;
			ruleId?: unknown;
		};
		if (typeof qa !== "object" || typeof qa.label !== "string") {
			return `${prefix}快捷按钮配置格式无效`;
		}
		const qaLabelRunes = countUnicodeRunes(qa.label.trim());
		if (qaLabelRunes < 1 || qaLabelRunes > PET_RULE_QUICK_ACTION_LABEL_MAX_RUNES) {
			return `${prefix}已配置快捷按钮，请填写 1~${PET_RULE_QUICK_ACTION_LABEL_MAX_RUNES} 字符的按钮文案`;
		}
		const qaType = typeof qa.type === "string" ? qa.type.trim() : "";
		switch (qaType) {
			case "open_inventory": {
				const qaCatRes = readOptionalString(qa.category);
				if (!qaCatRes.ok || (qaCatRes.text && !isValidItemCategorySlug(qaCatRes.text))) {
					return `${prefix}快捷按钮的物品栏分类无效`;
				}
				break;
			}
			case "trigger_rule": {
				const rIdRes = readOptionalString(qa.ruleId);
				if (!rIdRes.ok) {
					return `${prefix}快捷按钮的目标规则 ID 须为字符串`;
				}
				if (!rIdRes.text) {
					return `${prefix}的「触发规则」快捷按钮须填写目标规则 ID`;
				}
				if (!isValidRuleSlug(rIdRes.text)) {
					return `${prefix}快捷按钮的目标规则 ID 无效`;
				}
				break;
			}
			case "dismiss":
				break;
			default:
				return `${prefix}包含不支持的快捷按钮动作类型`;
		}
	}

	return null;
}
