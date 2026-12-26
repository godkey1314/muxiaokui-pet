import {
	type Live2DModelLabels,
	MAX_RULE_STEP_EQUIP_ITEMS,
	type PetAnimationView,
	type PetAssetCatalog,
	type PetItemCategorySpec,
	type PetItemView,
	type PetMoveStepConfig,
	type VoicePackSlotView,
	type VoicePackView,
	countUnicodeRunes,
	resolveStepAssetsGracefully,
} from "@muxiaokui/shared";
import type { CSSProperties } from "react";
import {
	AnimationPickerModal,
	ItemPickerModal,
	VoicePackPickerModal,
} from "../PetAssetPickerModals";
import {
	type EditorInteractiveStepConfig,
	type EditorStep,
	INTERACTIVE_METRIC_META,
	createDefaultInteractiveConfig,
	formatExpressionLabel,
	formatMotionGroupLabel,
} from "../ruleTemplates";
import { createDefaultMoveConfig, formatMoveStepDetails } from "./moveStepTemplates";

export interface StepViewModel {
	isInteractive: boolean;
	interactiveCfg: EditorInteractiveStepConfig | null;
	isMove: boolean;
	moveCfg: PetMoveStepConfig | null;
	matchedPerformance: PetAnimationView | null;
	performanceMissingFromCatalog: boolean;
	performanceMeta: string | null;
	selectedEquipIds: readonly string[];
	matchedEquipItems: readonly PetItemView[];
	orphanEquipIds: readonly string[];
	matchedCursorItem: PetItemView | null;
	cursorItemMissing: boolean;
	matchedVoiceSlot: VoicePackSlotView | null;
	readyVoiceCount: number;
	bubbleRunes: number;
	qaLabelRunes: number;
	summaryParts: string[];
	extraMissingRefs: string[];
}
export function getStepCardSurfaceStyle(
	isCurrentPlayingStep: boolean,
	vm: Pick<StepViewModel, "isInteractive" | "isMove">,
	isExpanded: boolean,
): CSSProperties {
	return {
		borderColor: isCurrentPlayingStep
			? "var(--color-success)"
			: vm.isInteractive
				? "color-mix(in srgb, var(--color-info, #3b82f6), transparent 45%)"
				: vm.isMove
					? "color-mix(in srgb, var(--color-success, #10b981), transparent 48%)"
					: isExpanded
						? "color-mix(in srgb, var(--color-primary), transparent 55%)"
						: "color-mix(in srgb, var(--zine-ink-border), transparent 62%)",
		background: isCurrentPlayingStep
			? "color-mix(in srgb, var(--color-success-light), transparent 55%)"
			: vm.isInteractive
				? "color-mix(in srgb, var(--color-periwinkle-100), var(--color-cream-150) 68%)"
				: vm.isMove
					? "color-mix(in srgb, var(--color-mint-100, #d1fae5), var(--color-cream-150) 72%)"
					: "color-mix(in srgb, var(--color-cream-150), transparent 55%)",
	};
}
export function formatExitSummary(cfg: EditorInteractiveStepConfig): string {
	const joiner = cfg.exitMode === "all" ? " 且 " : " 或 ";
	return cfg.exitConditions
		.map((c) => {
			const meta = INTERACTIVE_METRIC_META[c.metric];
			const shortName =
				c.metric === "elapsed_sec"
					? "时长"
					: c.metric === "tap_count"
						? "点击"
						: c.metric === "energy"
							? "能量"
							: "抓到";
			return `${shortName}≥${c.value}${meta.unit}`;
		})
		.join(joiner);
}

function formatPerformanceMeta(
	perf: PetAnimationView | null,
	modelLabels?: Live2DModelLabels | null,
): string | null {
	if (!perf) {
		return null;
	}
	if (perf.kind === "live2d_performance") {
		const parts: string[] = ["Live2D"];
		if (perf.live2d?.expression) {
			parts.push(formatExpressionLabel(perf.live2d.expression, modelLabels));
		}
		if (perf.live2d?.motionGroup) {
			const label = formatMotionGroupLabel(perf.live2d.motionGroup, modelLabels);
			parts.push(perf.live2d.motionLoop ? `${label}(循环)` : label);
		}
		if (perf.propOverlayIds && perf.propOverlayIds.length > 0) {
			parts.push(`贴纸×${perf.propOverlayIds.length}`);
		}
		return parts.join(" · ");
	}
	const parts: string[] = [`2D · ${perf.frameCount}帧`];
	if (perf.propOverlayIds && perf.propOverlayIds.length > 0) {
		parts.push(`贴纸×${perf.propOverlayIds.length}`);
	}
	return parts.join(" · ");
}

export function buildStepViewModel(
	step: EditorStep,
	allowInteractive: boolean,
	assetCatalog: PetAssetCatalog,
	playablePerformances: readonly PetAnimationView[],
	allItems: readonly PetItemView[],
	equippableItems: readonly PetItemView[],
	voiceSlots: readonly VoicePackSlotView[],
	modelLabels?: Live2DModelLabels | null,
): StepViewModel {
	const isInteractive = allowInteractive && step.kind === "interactive";
	const interactiveCfg = isInteractive
		? (step.interactive ?? createDefaultInteractiveConfig("tap_accelerate"))
		: null;
	const isMove = step.kind === "move";
	const moveCfg = isMove ? (step.move ?? createDefaultMoveConfig("horizontal")) : null;
	const resolution = resolveStepAssetsGracefully(step, assetCatalog);
	const matchedPerformance = step.performanceId
		? (playablePerformances.find((a) => a.id === step.performanceId) ?? null)
		: null;
	const performanceMissingFromCatalog = Boolean(step.performanceId) && !matchedPerformance;
	const performanceMeta = formatPerformanceMeta(matchedPerformance, modelLabels);
	const selectedEquipIds = step.equipItemIds ?? [];
	const matchedEquipItems = selectedEquipIds
		.map((eid) => equippableItems.find((it) => it.id === eid))
		.filter((it): it is PetItemView => Boolean(it));
	const orphanEquipIds = selectedEquipIds.filter(
		(eid) => !equippableItems.some((it) => it.id === eid),
	);
	const matchedCursorItem =
		interactiveCfg?.mode === "cursor_chase" && interactiveCfg.cursorItemId
			? (allItems.find((it) => it.id === interactiveCfg.cursorItemId) ?? null)
			: null;
	const cursorItemMissing =
		interactiveCfg?.mode === "cursor_chase" &&
		Boolean(interactiveCfg.cursorItemId) &&
		!matchedCursorItem;
	const matchedVoiceSlot = step.voiceSlot
		? (voiceSlots.find((s) => s.slot === step.voiceSlot) ?? null)
		: null;
	const readyVoiceCount = matchedVoiceSlot
		? matchedVoiceSlot.lines.filter((l) => l.audioReady).length
		: 0;
	const summaryParts: string[] = [];
	if (isInteractive && interactiveCfg) {
		summaryParts.push(formatExitSummary(interactiveCfg));
	}
	if (isMove && moveCfg) {
		summaryParts.push(formatMoveStepDetails(moveCfg));
	}
	if (matchedPerformance) {
		summaryParts.push(`演出:${matchedPerformance.name}`);
	} else if (performanceMissingFromCatalog) {
		summaryParts.push("演出缺失");
	}
	if (matchedVoiceSlot) {
		summaryParts.push(`配音:${matchedVoiceSlot.label || matchedVoiceSlot.slot}`);
	} else if (step.voiceSlot) {
		summaryParts.push("配音缺失");
	}
	if (matchedEquipItems.length > 0) {
		summaryParts.push(
			matchedEquipItems.length === 1
				? `穿戴:${matchedEquipItems[0].name}`
				: `穿戴×${matchedEquipItems.length}`,
		);
	} else if (orphanEquipIds.length > 0) {
		summaryParts.push("穿戴缺失");
	}
	if (step.bubbleText?.trim()) {
		summaryParts.push(`「${step.bubbleText.trim()}」`);
	}
	const extraMissingRefs = [...resolution.missingRefs];
	if (cursorItemMissing && interactiveCfg?.cursorItemId) {
		extraMissingRefs.push(`cursorItem:${interactiveCfg.cursorItemId}`);
	}
	return {
		isInteractive,
		interactiveCfg,
		isMove,
		moveCfg,
		matchedPerformance,
		performanceMissingFromCatalog,
		performanceMeta,
		selectedEquipIds,
		matchedEquipItems,
		orphanEquipIds,
		matchedCursorItem,
		cursorItemMissing,
		matchedVoiceSlot,
		readyVoiceCount,
		bubbleRunes: countUnicodeRunes(step.bubbleText ?? ""),
		qaLabelRunes: countUnicodeRunes(step.quickAction?.label ?? ""),
		summaryParts,
		extraMissingRefs,
	};
}

export type ActiveStepPicker =
	| { kind: "performance"; stepUid: string }
	| { kind: "equip"; stepUid: string }
	| { kind: "cursor_item"; stepUid: string }
	| { kind: "voice"; stepUid: string }
	| null;

export interface StepPickerModalsProps {
	activePicker: ActiveStepPicker;
	pickerStep: EditorStep | null;
	playablePerformances: readonly PetAnimationView[];
	modelLabels?: Live2DModelLabels | null;
	allItems: readonly PetItemView[];
	equippableItems: readonly PetItemView[];
	categories?: readonly PetItemCategorySpec[];
	voicePack: VoicePackView | null;
	onPatchStep: (stepUid: string, patch: Partial<EditorStep>) => void;
	onPatchInteractiveConfig: (
		step: EditorStep,
		updater: (prev: EditorInteractiveStepConfig) => EditorInteractiveStepConfig,
	) => void;
	onClose: () => void;
}

export function StepPickerModals({
	activePicker,
	pickerStep,
	playablePerformances,
	modelLabels,
	allItems,
	equippableItems,
	categories,
	voicePack,
	onPatchStep,
	onPatchInteractiveConfig,
	onClose,
}: StepPickerModalsProps) {
	return (
		<>
			<AnimationPickerModal
				open={activePicker?.kind === "performance" && pickerStep !== null}
				title="选择播放演出"
				subtitle="同时展示 Live2D 演出与 2D 帧/视频演出，留空（清除）则保持待机原样"
				mode="single"
				animations={playablePerformances}
				modelLabels={modelLabels}
				selectedId={pickerStep?.performanceId ?? null}
				onSelectSingle={(val) => {
					if (pickerStep) {
						onPatchStep(pickerStep._uid, { performanceId: val ?? undefined });
					}
				}}
				onClose={onClose}
			/>
			<ItemPickerModal
				open={activePicker?.kind === "equip" && pickerStep !== null}
				title="选择临时穿戴物品"
				subtitle={`同槽位自动互斥替换，跨槽位可多选（最多 ${MAX_RULE_STEP_EQUIP_ITEMS} 件），步骤结束后自动恢复原穿戴`}
				mode="multi"
				slotExclusive
				maxSelect={MAX_RULE_STEP_EQUIP_ITEMS}
				items={equippableItems}
				categories={categories}
				selectedIds={pickerStep?.equipItemIds ?? []}
				onSelectMulti={(ids) => {
					if (pickerStep) {
						onPatchStep(pickerStep._uid, {
							equipItemIds: ids.length > 0 ? ids : undefined,
						});
					}
				}}
				onClose={onClose}
			/>

			<ItemPickerModal
				open={activePicker?.kind === "cursor_item" && pickerStep !== null}
				title="选择跟随鼠标的物品贴图"
				subtitle="留空（清除）时将自动使用触发本规则的物品主图"
				items={allItems}
				categories={categories}
				selectedId={pickerStep?.interactive?.cursorItemId ?? null}
				onSelect={(val) => {
					if (pickerStep) {
						onPatchInteractiveConfig(pickerStep, (prev) => ({
							...prev,
							cursorItemId: val ?? undefined,
						}));
					}
				}}
				onClose={onClose}
			/>

			<VoicePackPickerModal
				open={activePicker?.kind === "voice" && pickerStep !== null}
				voicePack={voicePack}
				selectedSlot={pickerStep?.voiceSlot ?? null}
				onSelect={(slot) => {
					if (pickerStep) {
						onPatchStep(pickerStep._uid, { voiceSlot: slot ?? undefined });
					}
				}}
				onClose={onClose}
			/>
		</>
	);
}
