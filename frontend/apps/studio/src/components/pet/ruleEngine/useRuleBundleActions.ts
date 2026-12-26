import {
	PET_RULE_MAX_STEPS,
	type PetInteractionRule,
	type PetRuleConditionMode,
	type PetRuleExecutionPhase,
	type PetRuleListResponse,
	type PetRuleStepKind,
	type PetStateVarSpec,
	type StudioApiClient,
	validatePetRuleBundleForSave,
} from "@muxiaokui/shared";
import { useEffect, useRef, useState } from "react";
import {
	type EditorCondition,
	type EditorEffect,
	type EditorRule,
	type EditorStep,
	type EditorTrigger,
	createDefaultInteractiveStep,
	createDefaultMoveStep,
	createDefaultStep,
	humanizeRuleValidationError,
	normalizeStateVarForWire,
	serializeRuleBundleForDirtyCheck,
	stripEditorRule,
	stripEditorStateVar,
	switchEditorStepKind,
	toEditorRules,
	toEditorStateVars,
} from "../ruleTemplates";
import type { useRuleDraftState } from "./useRuleDraftState";

export interface UseRuleBundleActionsParams {
	api: StudioApiClient;
	stateVars: PetStateVarSpec[];
	rules: PetInteractionRule[];
	versionTag: string;
	playingRuleId: string | null;
	externalBusy: boolean;
	draft: ReturnType<typeof useRuleDraftState>;
	onStopRule: () => void;
	onBusyChange?: (busy: boolean) => void;
	onRulesSaved: (res: PetRuleListResponse) => void;
	onResetCompleted?: () => void;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function useRuleBundleActions({
	api,
	stateVars,
	rules,
	versionTag,
	playingRuleId,
	externalBusy,
	draft,
	onStopRule,
	onBusyChange,
	onRulesSaved,
	onResetCompleted,
	onFeedback,
}: UseRuleBundleActionsParams) {
	const {
		draftStateVarsRef,
		draftRulesRef,
		latestDraftSerializedRef,
		latestSelectedRuleIdRef,
		updateRuleByUid,
	} = draft;
	const [saving, setSaving] = useState(false);
	const [resetting, setResetting] = useState(false);
	const [confirmResetDefaults, setConfirmResetDefaults] = useState(false);
	const saveAbortRef = useRef<AbortController | null>(null);
	const onBusyChangeRef = useRef(onBusyChange);
	onBusyChangeRef.current = onBusyChange;
	const importInputRef = useRef<HTMLInputElement | null>(null);
	const exportRevokePendingRef = useRef<Map<number, string>>(new Map());

	useEffect(() => {
		return () => {
			const hadInFlight = saveAbortRef.current !== null;
			saveAbortRef.current?.abort();
			saveAbortRef.current = null;
			if (hadInFlight) {
				onBusyChangeRef.current?.(false);
			}
			for (const [timerId, url] of exportRevokePendingRef.current) {
				window.clearTimeout(timerId);
				URL.revokeObjectURL(url);
			}
			exportRevokePendingRef.current.clear();
		};
	}, []);

	function syncSavedRes(res: PetRuleListResponse) {
		const nextSavedSerialized = serializeRuleBundleForDirtyCheck(res.stateVars, res.rules);
		draft.syncSavedBaselines({
			externalKey: `${res.versionTag}:${nextSavedSerialized}`,
			stateVarsSerialized: JSON.stringify(res.stateVars.map(normalizeStateVarForWire)),
			rulesSerialized: serializeRuleBundleForDirtyCheck([], res.rules),
		});
	}

	function handleResetDrafts() {
		const currentId = draft.selectedRule?.id.trim() ?? "";
		const next = toEditorRules(rules);
		if (playingRuleId && !next.some((r) => r.id.trim() === playingRuleId)) {
			onStopRule();
		}
		draft.syncSavedBaselines({
			externalKey: `${versionTag}:${draft.savedSerialized}`,
			stateVarsSerialized: draft.savedStateVarsSerialized,
			rulesSerialized: draft.savedRulesSerialized,
		});
		draft.commitDraftStateVars(toEditorStateVars(stateVars));
		draft.commitDraftRules(next);
		const rematch = currentId ? next.find((r) => r.id.trim() === currentId) : undefined;
		draft.setSelectedUid(rematch?._uid ?? next[0]?._uid ?? "");
		draft.setConfirmDeleteUid(null);
		setConfirmResetDefaults(false);
		onFeedback({ ok: true, text: "已放弃未保存修改，恢复到当前已保存规则" });
	}

	async function handleResetToDefaults() {
		if (saveAbortRef.current !== null || resetting || externalBusy) {
			return;
		}
		setConfirmResetDefaults(false);
		const ctrl = new AbortController();
		saveAbortRef.current = ctrl;
		setResetting(true);
		onBusyChange?.(true);
		try {
			const res = await api.resetStudioPetRules(ctrl.signal);
			if (ctrl.signal.aborted) {
				return;
			}
			onStopRule();
			syncSavedRes(res);
			draft.commitDraftStateVars(toEditorStateVars(res.stateVars));
			const nextEditorRules = toEditorRules(res.rules);
			draft.commitDraftRules(nextEditorRules);
			draft.setSelectedUid(nextEditorRules[0]?._uid ?? "");
			onRulesSaved(res);
			onResetCompleted?.();
			onFeedback({
				ok: true,
				text: `已恢复默认规则模板（${res.stateVars.length} 个玩法状态、${res.rules.length} 条交互规则）`,
			});
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") {
				return;
			}
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "恢复默认规则失败",
			});
		} finally {
			if (saveAbortRef.current === ctrl) {
				saveAbortRef.current = null;
				setResetting(false);
				onBusyChange?.(false);
			}
		}
	}

	function handleExportJson() {
		const payload = {
			stateVars: draftStateVarsRef.current.map(stripEditorStateVar),
			rules: draftRulesRef.current.map(stripEditorRule),
		};
		const blob = new Blob([JSON.stringify(payload, null, 2)], { type: "application/json" });
		const url = URL.createObjectURL(blob);
		const a = document.createElement("a");
		a.href = url;
		a.download = "pet-rules.json";
		document.body.appendChild(a);
		a.click();
		document.body.removeChild(a);
		const timerId = window.setTimeout(() => {
			exportRevokePendingRef.current.delete(timerId);
			URL.revokeObjectURL(url);
		}, 1500);
		exportRevokePendingRef.current.set(timerId, url);
		onFeedback({
			ok: true,
			text: `已导出 ${payload.stateVars.length} 个玩法状态与 ${payload.rules.length} 条交互规则`,
		});
	}

	async function handleImportJsonFile(file: File) {
		try {
			const text = await file.text();
			const parsed = JSON.parse(text) as {
				stateVars?: unknown;
				rules?: unknown;
			};
			if (!parsed || typeof parsed !== "object" || !Array.isArray(parsed.rules)) {
				onFeedback({ ok: false, text: "导入失败：JSON 文件缺少 rules 数组" });
				return;
			}
			if (parsed.stateVars !== undefined && !Array.isArray(parsed.stateVars)) {
				onFeedback({ ok: false, text: "导入失败：stateVars 必须为数组" });
				return;
			}
			const rawStateVars = (parsed.stateVars ?? []) as PetStateVarSpec[];
			const rawRules = parsed.rules as PetInteractionRule[];
			const validationErr = validatePetRuleBundleForSave({
				stateVars: rawStateVars,
				rules: rawRules,
			});
			if (validationErr) {
				onFeedback({
					ok: false,
					text: `导入校验失败：${humanizeRuleValidationError(validationErr)}`,
				});
				return;
			}
			const importedStateVars = rawStateVars.map(normalizeStateVarForWire);
			const nextEditorStateVars = toEditorStateVars(importedStateVars);
			const nextEditorRules = toEditorRules(rawRules);
			onStopRule();
			draft.commitDraftStateVars(nextEditorStateVars);
			draft.commitDraftRules(nextEditorRules);
			draft.setSelectedUid(nextEditorRules[0]?._uid ?? "");
			onFeedback({
				ok: true,
				text: `已载入 ${importedStateVars.length} 个玩法状态与 ${rawRules.length} 条规则到草稿，点击「保存全部规则」生效`,
			});
		} catch (err) {
			onFeedback({
				ok: false,
				text: err instanceof Error ? `解析 JSON 失败：${err.message}` : "解析 JSON 文件失败",
			});
		}
	}

	async function handleSaveAll() {
		if (saveAbortRef.current !== null || resetting || externalBusy) {
			return;
		}
		if (document.activeElement instanceof HTMLInputElement) {
			document.activeElement.blur();
		}
		const payloadStateVars = draftStateVarsRef.current.map(stripEditorStateVar);
		const payloadRules = draftRulesRef.current.map(stripEditorRule);
		const validationError = validatePetRuleBundleForSave({
			stateVars: payloadStateVars,
			rules: payloadRules,
		});
		if (validationError) {
			onFeedback({ ok: false, text: humanizeRuleValidationError(validationError) });
			return;
		}

		const submittedSerialized = serializeRuleBundleForDirtyCheck(payloadStateVars, payloadRules);
		const ctrl = new AbortController();
		saveAbortRef.current = ctrl;
		setSaving(true);
		onBusyChange?.(true);
		try {
			const saved = await api.updateStudioPetRules(
				{
					stateVars: payloadStateVars,
					rules: payloadRules,
				},
				ctrl.signal,
			);
			if (ctrl.signal.aborted) {
				return;
			}
			syncSavedRes(saved);
			onRulesSaved(saved);

			if (latestDraftSerializedRef.current === submittedSerialized) {
				const currentId = latestSelectedRuleIdRef.current;
				const nextEditorRules = toEditorRules(saved.rules);
				draft.commitDraftStateVars(toEditorStateVars(saved.stateVars));
				draft.commitDraftRules(nextEditorRules);
				const rematch = currentId
					? nextEditorRules.find((r) => r.id.trim() === currentId)
					: undefined;
				draft.setSelectedUid(rematch?._uid ?? nextEditorRules[0]?._uid ?? "");
				onFeedback({
					ok: true,
					text: `已保存 ${saved.stateVars.length} 个玩法状态与 ${saved.rules.length} 条交互规则，桌宠端即时生效`,
				});
			} else {
				onFeedback({
					ok: true,
					text: "已保存上一版规则，你在保存期间的新修改已保留，可再次点击保存",
				});
			}
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") {
				return;
			}
			onFeedback({
				ok: false,
				text: err instanceof Error ? humanizeRuleValidationError(err.message) : "保存交互规则失败",
			});
		} finally {
			if (saveAbortRef.current === ctrl) {
				saveAbortRef.current = null;
				setSaving(false);
				onBusyChange?.(false);
			}
		}
	}

	function handleTriggersChange(ruleUid: string, nextTriggers: EditorTrigger[]) {
		updateRuleByUid(ruleUid, (rule) => ({ ...rule, triggers: nextTriggers }));
	}
	function handleConditionModeChange(ruleUid: string, nextMode: PetRuleConditionMode) {
		updateRuleByUid(ruleUid, (rule) => ({ ...rule, conditionMode: nextMode }));
	}
	function handleConditionsChange(ruleUid: string, nextConditions: EditorCondition[]) {
		updateRuleByUid(ruleUid, (rule) => ({
			...rule,
			conditions: nextConditions.length > 0 ? nextConditions : undefined,
		}));
	}
	function handleAfterEffectsChange(ruleUid: string, nextEffects: EditorEffect[]) {
		updateRuleByUid(ruleUid, (rule) => ({
			...rule,
			afterEffects: nextEffects.length > 0 ? nextEffects : undefined,
		}));
	}
	function updatePhaseSteps(
		ruleUid: string,
		phase: PetRuleExecutionPhase,
		updater: (list: EditorStep[], rule: EditorRule) => EditorStep[] | null,
	) {
		updateRuleByUid(ruleUid, (rule) => {
			const list = phase === "after" ? rule.afterSteps : rule.steps;
			const nextList = updater(list, rule);
			if (!nextList) {
				return rule;
			}
			return phase === "after" ? { ...rule, afterSteps: nextList } : { ...rule, steps: nextList };
		});
	}
	function handleStepAdd(ruleUid: string, phase: PetRuleExecutionPhase, kind: PetRuleStepKind) {
		updatePhaseSteps(ruleUid, phase, (list, rule) => {
			if (rule.steps.length + rule.afterSteps.length >= PET_RULE_MAX_STEPS) {
				return null;
			}
			const created =
				kind === "move"
					? createDefaultMoveStep()
					: phase === "active" && kind === "interactive"
						? createDefaultInteractiveStep("tap_accelerate")
						: createDefaultStep();
			return [...list, created];
		});
	}
	function handleStepMove(
		ruleUid: string,
		phase: PetRuleExecutionPhase,
		stepIndex: number,
		delta: -1 | 1,
	) {
		updatePhaseSteps(ruleUid, phase, (list) => {
			const target = stepIndex + delta;
			if (target < 0 || target >= list.length) {
				return null;
			}
			const nextList = [...list];
			const [moved] = nextList.splice(stepIndex, 1);
			nextList.splice(target, 0, moved);
			return nextList;
		});
	}
	function handleStepDelete(ruleUid: string, phase: PetRuleExecutionPhase, stepUid: string) {
		updatePhaseSteps(ruleUid, phase, (list, rule) =>
			rule.steps.length + rule.afterSteps.length <= 1
				? null
				: list.filter((s) => s._uid !== stepUid),
		);
	}
	function handleStepPatch(
		ruleUid: string,
		phase: PetRuleExecutionPhase,
		stepUid: string,
		patch: Partial<EditorStep>,
	) {
		updatePhaseSteps(ruleUid, phase, (list) =>
			list.map((s) => (s._uid === stepUid ? { ...s, ...patch } : s)),
		);
	}
	function handleStepSwitchKind(
		ruleUid: string,
		phase: PetRuleExecutionPhase,
		stepUid: string,
		nextKind: PetRuleStepKind,
	) {
		const targetKind = phase === "after" && nextKind === "interactive" ? "perform" : nextKind;
		updatePhaseSteps(ruleUid, phase, (list) =>
			list.map((s) => (s._uid === stepUid ? switchEditorStepKind(s, targetKind) : s)),
		);
	}

	return {
		saving,
		resetting,
		confirmResetDefaults,
		setConfirmResetDefaults,
		importInputRef,
		handleResetDrafts,
		handleResetToDefaults,
		handleExportJson,
		handleImportJsonFile,
		handleSaveAll,
		handleTriggersChange,
		handleConditionModeChange,
		handleConditionsChange,
		handleAfterEffectsChange,
		handleStepAdd,
		handleStepMove,
		handleStepDelete,
		handleStepPatch,
		handleStepSwitchKind,
	};
}
