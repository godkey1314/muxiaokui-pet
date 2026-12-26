import { ruleSupportsUntilStateExit } from "./petDesktopState.ts";
import {
	PET_RULES_MAX_COUNT,
	PET_RULE_CONDITIONS_MAX,
	PET_RULE_COOLDOWN_MAX_MS,
	PET_RULE_EFFECTS_MAX,
	PET_RULE_MAX_STEPS,
	PET_RULE_NAME_MAX_RUNES,
	PET_RULE_TRIGGERS_MAX,
	PET_RULE_TRIGGERS_MIN,
	PET_RULE_WEIGHT_MAX,
	PET_RULE_WEIGHT_MIN,
	PET_STATE_VARS_MAX_COUNT,
	PET_STATE_VAR_DECAY_MAX_MS,
	PET_STATE_VAR_HUD_ICON_MAX_RUNES,
	PET_STATE_VAR_HUD_TEXT_MAX_RUNES,
	PET_STATE_VAR_LABEL_MAX_RUNES,
	PET_STATE_VAR_STRING_MAX_RUNES,
	VALID_CONDITION_MODES,
	VALID_CONDITION_OPS,
	VALID_EQUIP_SLOTS,
	countUnicodeRunes,
	isValidItemCategorySlug,
	isValidRuleSlug,
	readOptionalString,
} from "./petRuleConstants.ts";
import type { PetInteractionRule, PetStateVarSpec, PetStateVarValue } from "./petRuleProtocol.ts";
import { validateRuleStepForSave } from "./petRuleStepValidation.ts";
import { validateRuleTriggerForSave } from "./petTriggerRegistry.ts";

export interface PetRuleBundleForValidation {
	stateVars?: readonly PetStateVarSpec[];
	rules: readonly PetInteractionRule[];
}

function isValidPrimitiveValue(value: unknown): value is PetStateVarValue {
	if (typeof value === "number") {
		return Number.isFinite(value);
	}
	if (typeof value === "boolean") {
		return true;
	}
	if (typeof value === "string") {
		return countUnicodeRunes(value.trim()) <= PET_STATE_VAR_STRING_MAX_RUNES;
	}
	return false;
}

interface RawRuleEffectInput {
	type?: unknown;
	varKey?: unknown;
	value?: unknown;
	delta?: unknown;
	slot?: unknown;
	itemId?: unknown;
	mode?: unknown;
}

function validateEffectsListForSave(subjectLabel: string, effects: unknown): string | null {
	if (!Array.isArray(effects)) {
		return `${subjectLabel}的状态副作用须为数组`;
	}
	if (effects.length > PET_RULE_EFFECTS_MAX) {
		return `${subjectLabel}最多配置 ${PET_RULE_EFFECTS_MAX} 条状态副作用`;
	}
	for (let ei = 0; ei < effects.length; ei++) {
		const ef = effects[ei] as RawRuleEffectInput | null | undefined;
		if (!ef || typeof ef !== "object") {
			return `${subjectLabel}第 ${ei + 1} 条副作用格式无效`;
		}
		const efType = typeof ef.type === "string" ? ef.type.trim() : "";
		switch (efType) {
			case "set_var":
				if (typeof ef.varKey !== "string" || !isValidRuleSlug(ef.varKey.trim())) {
					return `${subjectLabel}第 ${ei + 1} 条副作用缺少有效变量标识`;
				}
				if (!isValidPrimitiveValue(ef.value)) {
					return `${subjectLabel}第 ${ei + 1} 条副作用 set_var 的值无效`;
				}
				break;
			case "inc_var":
				if (typeof ef.varKey !== "string" || !isValidRuleSlug(ef.varKey.trim())) {
					return `${subjectLabel}第 ${ei + 1} 条副作用缺少有效变量标识`;
				}
				if (typeof ef.delta !== "number" || !Number.isFinite(ef.delta)) {
					return `${subjectLabel}第 ${ei + 1} 条副作用 inc_var 须提供有效数字增量`;
				}
				break;
			case "reset_var":
				if (typeof ef.varKey !== "string" || !isValidRuleSlug(ef.varKey.trim())) {
					return `${subjectLabel}第 ${ei + 1} 条副作用 reset_var 缺少有效变量标识`;
				}
				break;
			case "equip_dropped_item": {
				const slotRes = readOptionalString(ef.slot);
				if (!slotRes.ok || (slotRes.text && !VALID_EQUIP_SLOTS.has(slotRes.text))) {
					return `${subjectLabel}第 ${ei + 1} 条副作用佩戴槽位无效`;
				}
				const modeRes = readOptionalString(ef.mode);
				if (!modeRes.ok) {
					return `${subjectLabel}第 ${ei + 1} 条副作用佩戴模式仅支持 manual / day`;
				}
				const mode = modeRes.text || "manual";
				if (mode !== "manual" && mode !== "day") {
					return `${subjectLabel}第 ${ei + 1} 条副作用佩戴模式仅支持 manual / day`;
				}
				break;
			}
			case "equip_item": {
				const slotRes = readOptionalString(ef.slot);
				if (!slotRes.ok || !VALID_EQUIP_SLOTS.has(slotRes.text)) {
					return `${subjectLabel}第 ${ei + 1} 条副作用 equip_item 槽位无效`;
				}
				if (typeof ef.itemId !== "string" || !isValidRuleSlug(ef.itemId.trim())) {
					return `${subjectLabel}第 ${ei + 1} 条副作用 equip_item 物品 ID 无效`;
				}
				const modeRes = readOptionalString(ef.mode);
				if (!modeRes.ok) {
					return `${subjectLabel}第 ${ei + 1} 条副作用佩戴模式仅支持 manual / day`;
				}
				const mode = modeRes.text || "manual";
				if (mode !== "manual" && mode !== "day") {
					return `${subjectLabel}第 ${ei + 1} 条副作用佩戴模式仅支持 manual / day`;
				}
				break;
			}
			case "unequip_slot": {
				const slotRes = readOptionalString(ef.slot);
				if (!slotRes.ok || !VALID_EQUIP_SLOTS.has(slotRes.text)) {
					return `${subjectLabel}第 ${ei + 1} 条副作用 unequip_slot 槽位无效`;
				}
				break;
			}
			default:
				return `${subjectLabel}第 ${ei + 1} 条副作用类型不受支持`;
		}
	}
	return null;
}

function validateStateVarsForSave(stateVars: readonly PetStateVarSpec[]): string | null {
	if (stateVars.length > PET_STATE_VARS_MAX_COUNT) {
		return `本地玩法状态变量数量不能超过 ${PET_STATE_VARS_MAX_COUNT} 个`;
	}
	const seenVarKeys = new Set<string>();
	for (let i = 0; i < stateVars.length; i++) {
		const sv = stateVars[i];
		if (!sv || typeof sv !== "object") {
			return `第 ${i + 1} 个状态变量必须是有效对象`;
		}
		if (typeof sv.key !== "string" || typeof sv.label !== "string") {
			return `第 ${i + 1} 个状态变量缺少有效的 key 或 label 字符串`;
		}
		const key = sv.key.trim();
		const label = sv.label.trim();
		const display = label || key || `第 ${i + 1} 个状态变量`;

		if (!isValidRuleSlug(key)) {
			return `状态变量「${display}」的标识「${sv.key}」无效（须以小写字母或数字开头，1~64 位 a-z / 0-9 / - / _）`;
		}
		if (seenVarKeys.has(key)) {
			return `存在重复的状态变量标识「${key}」`;
		}
		seenVarKeys.add(key);

		const labelRunes = countUnicodeRunes(label);
		if (labelRunes < 1 || labelRunes > PET_STATE_VAR_LABEL_MAX_RUNES) {
			return `状态变量「${key}」的显示名称须为 1~${PET_STATE_VAR_LABEL_MAX_RUNES} 字符`;
		}

		const svType = typeof sv.type === "string" ? sv.type.trim() : "";
		switch (svType) {
			case "number": {
				if (typeof sv.defaultValue !== "number" || !Number.isFinite(sv.defaultValue)) {
					return `状态变量「${display}」类型为 number，默认值须为有效数字`;
				}
				if (sv.min != null && !Number.isFinite(sv.min)) {
					return `状态变量「${display}」的最小值无效`;
				}
				if (sv.max != null && !Number.isFinite(sv.max)) {
					return `状态变量「${display}」的最大值无效`;
				}
				if (sv.min != null && sv.max != null && sv.min > sv.max) {
					return `状态变量「${display}」的最小值不能大于最大值`;
				}
				if (sv.min != null && sv.defaultValue < sv.min) {
					return `状态变量「${display}」的默认值不能小于最小值`;
				}
				if (sv.max != null && sv.defaultValue > sv.max) {
					return `状态变量「${display}」的默认值不能大于最大值`;
				}
				break;
			}
			case "boolean":
				if (typeof sv.defaultValue !== "boolean") {
					return `状态变量「${display}」类型为 boolean，默认值须为布尔值`;
				}
				break;
			case "string":
				if (typeof sv.defaultValue !== "string") {
					return `状态变量「${display}」类型为 string，默认值须为字符串`;
				}
				if (countUnicodeRunes(sv.defaultValue.trim()) > PET_STATE_VAR_STRING_MAX_RUNES) {
					return `状态变量「${display}」默认字符串不能超过 ${PET_STATE_VAR_STRING_MAX_RUNES} 字符`;
				}
				break;
			default:
				return `状态变量「${display}」的类型不受支持（仅支持 number / boolean / string）`;
		}

		const decayMs = sv.decayAfterMs ?? 0;
		if (
			!Number.isFinite(decayMs) ||
			!Number.isInteger(decayMs) ||
			decayMs < 0 ||
			decayMs > PET_STATE_VAR_DECAY_MAX_MS
		) {
			return `状态变量「${display}」的自动衰减时间须在 0~${PET_STATE_VAR_DECAY_MAX_MS} 毫秒之间`;
		}

		if (sv.hud != null) {
			if (typeof sv.hud !== "object") {
				return `状态变量「${display}」的 HUD 配置无效`;
			}
			if (!isValidItemCategorySlug(sv.hud.category)) {
				return `状态变量「${display}」的 HUD 分类无效`;
			}
			if (typeof sv.hud.icon !== "string") {
				return `状态变量「${display}」的 HUD 图标须为字符串`;
			}
			const iconRunes = countUnicodeRunes(sv.hud.icon.trim());
			if (iconRunes < 1 || iconRunes > PET_STATE_VAR_HUD_ICON_MAX_RUNES) {
				return `状态变量「${display}」的 HUD 图标须为 1~${PET_STATE_VAR_HUD_ICON_MAX_RUNES} 字符`;
			}
			if (sv.hud.fullFlagKey != null && typeof sv.hud.fullFlagKey !== "string") {
				return `状态变量「${display}」的 HUD 满值标记变量标识须为字符串`;
			}
			const fullFlagKey = (sv.hud.fullFlagKey ?? "").trim();
			if (fullFlagKey && !isValidRuleSlug(fullFlagKey)) {
				return `状态变量「${display}」的 HUD 满值标记变量标识无效`;
			}
			if (sv.hud.fullPromptText != null && typeof sv.hud.fullPromptText !== "string") {
				return `状态变量「${display}」的 HUD 满值提示文案须为字符串`;
			}
			if (
				countUnicodeRunes((sv.hud.fullPromptText ?? "").trim()) > PET_STATE_VAR_HUD_TEXT_MAX_RUNES
			) {
				return `状态变量「${display}」的 HUD 满值提示文案不能超过 ${PET_STATE_VAR_HUD_TEXT_MAX_RUNES} 字符`;
			}
		}
	}
	return null;
}

/**
 * Full save-time validation aligned with Go `backend/internal/petassets/rules_*.go`.
 */
export function validatePetRuleBundleForSave(bundle: PetRuleBundleForValidation): string | null {
	if (!bundle || typeof bundle !== "object") {
		return "规则包数据格式无效";
	}
	const stateVars = bundle.stateVars ?? [];
	const rules = bundle.rules ?? [];
	if (!Array.isArray(stateVars)) {
		return "stateVars 必须为数组";
	}
	if (!Array.isArray(rules)) {
		return "rules 必须为数组";
	}

	const svErr = validateStateVarsForSave(stateVars);
	if (svErr) {
		return svErr;
	}
	if (rules.length > PET_RULES_MAX_COUNT) {
		return `交互规则数量不能超过 ${PET_RULES_MAX_COUNT} 条`;
	}

	const seenIds = new Set<string>();
	for (let i = 0; i < rules.length; i++) {
		const r = rules[i];
		if (!r || typeof r !== "object") {
			return `第 ${i + 1} 条规则必须是有效对象`;
		}
		if (typeof r.id !== "string" || typeof r.name !== "string") {
			return `第 ${i + 1} 条规则缺少有效的 id 或 name 字符串`;
		}
		const id = r.id.trim();
		const name = r.name.trim();
		const label = name || id || `第 ${i + 1} 条规则`;

		if (!isValidRuleSlug(id)) {
			return `规则「${label}」的唯一 ID「${r.id}」无效（须以小写字母或数字开头，1~64 位 a-z / 0-9 / - / _）`;
		}
		if (seenIds.has(id)) {
			return `存在重复的规则 ID「${id}」，请修改后再保存`;
		}
		seenIds.add(id);

		const nameRunes = countUnicodeRunes(name);
		if (nameRunes < 1 || nameRunes > PET_RULE_NAME_MAX_RUNES) {
			return `规则「${id}」的名称须为 1~${PET_RULE_NAME_MAX_RUNES} 字符`;
		}
		if (typeof r.enabled !== "boolean") {
			return `规则「${label}」的启用标志 enabled 须为布尔值`;
		}
		if (
			!Number.isFinite(r.cooldownMs) ||
			!Number.isInteger(r.cooldownMs) ||
			r.cooldownMs < 0 ||
			r.cooldownMs > PET_RULE_COOLDOWN_MAX_MS
		) {
			return `规则「${label}」的冷却时间须在 0~${PET_RULE_COOLDOWN_MAX_MS} 毫秒之间`;
		}
		if (
			!Number.isFinite(r.weight) ||
			!Number.isInteger(r.weight) ||
			r.weight < PET_RULE_WEIGHT_MIN ||
			r.weight > PET_RULE_WEIGHT_MAX
		) {
			return `规则「${label}」的随机权重须在 ${PET_RULE_WEIGHT_MIN}~${PET_RULE_WEIGHT_MAX} 之间`;
		}
		if (
			!Array.isArray(r.triggers) ||
			r.triggers.length < PET_RULE_TRIGGERS_MIN ||
			r.triggers.length > PET_RULE_TRIGGERS_MAX
		) {
			return `规则「${label}」须配置 ${PET_RULE_TRIGGERS_MIN}~${PET_RULE_TRIGGERS_MAX} 个触发来源`;
		}
		for (let ti = 0; ti < r.triggers.length; ti++) {
			const trigErr = validateRuleTriggerForSave(label, ti, r.triggers[ti]);
			if (trigErr) {
				return trigErr;
			}
		}

		const condModeRes = readOptionalString(r.conditionMode);
		if (!condModeRes.ok || !VALID_CONDITION_MODES.has(condModeRes.text || "all")) {
			return `规则「${label}」的条件组合模式 conditionMode 仅支持 all / any`;
		}
		if (r.conditions != null) {
			if (!Array.isArray(r.conditions)) {
				return `规则「${label}」的前置条件 conditions 须为数组`;
			}
			if (r.conditions.length > PET_RULE_CONDITIONS_MAX) {
				return `规则「${label}」最多配置 ${PET_RULE_CONDITIONS_MAX} 条前置条件`;
			}
			for (let ci = 0; ci < r.conditions.length; ci++) {
				const cond = r.conditions[ci];
				if (!cond || typeof cond !== "object" || typeof cond.varKey !== "string") {
					return `规则「${label}」第 ${ci + 1} 条条件格式无效`;
				}
				if (!isValidRuleSlug(cond.varKey.trim())) {
					return `规则「${label}」第 ${ci + 1} 条条件的变量标识无效`;
				}
				const condOp = typeof cond.op === "string" ? cond.op.trim() : "";
				if (!VALID_CONDITION_OPS.has(condOp)) {
					return `规则「${label}」第 ${ci + 1} 条条件的比较符无效`;
				}
				if (!isValidPrimitiveValue(cond.value)) {
					return `规则「${label}」第 ${ci + 1} 条条件的比较值无效`;
				}
				if (
					(condOp === "gte" || condOp === "lte" || condOp === "gt" || condOp === "lt") &&
					typeof cond.value !== "number"
				) {
					return `规则「${label}」第 ${ci + 1} 条条件的数值比较符仅支持数字值`;
				}
			}
		}

		if (r.steps != null && !Array.isArray(r.steps)) {
			return `规则「${label}」的触发中步骤 steps 须为数组`;
		}
		if (r.afterSteps != null && !Array.isArray(r.afterSteps)) {
			return `规则「${label}」的触发后步骤 afterSteps 须为数组`;
		}
		const activeSteps = r.steps ?? [];
		const afterSteps = r.afterSteps ?? [];
		const totalSteps = activeSteps.length + afterSteps.length;
		if (totalSteps < 1 || totalSteps > PET_RULE_MAX_STEPS) {
			return `规则「${label}」的触发中与触发后步骤合计须在 1~${PET_RULE_MAX_STEPS} 步之间`;
		}

		const hold = ruleSupportsUntilStateExit(r.triggers);
		const lastIdx = activeSteps.length - 1;
		for (let si = 0; si < activeSteps.length; si++) {
			const elig = si !== lastIdx ? "position" : hold ? "allowed" : "trigger";
			const err = validateRuleStepForSave(label, "触发中", si, activeSteps[si], true, elig);
			if (err) {
				return err;
			}
		}
		if (r.afterEffects != null) {
			const effErr = validateEffectsListForSave(`规则「${label}」触发后`, r.afterEffects);
			if (effErr) {
				return effErr;
			}
		}
		for (let si = 0; si < afterSteps.length; si++) {
			const err = validateRuleStepForSave(label, "触发后", si, afterSteps[si], false, "position");
			if (err) {
				return err;
			}
		}
	}

	return null;
}
