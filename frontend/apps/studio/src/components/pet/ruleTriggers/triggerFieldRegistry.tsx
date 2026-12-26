import {
	PET_TRIGGER_DEFAULTS,
	type PetItemCategory,
	type PetItemView,
	type PetRuleTrigger,
	type PetRuleTriggerType,
	isSustainedDesktopState,
} from "@muxiaokui/shared";
import type { ReactNode } from "react";
import { ZineStamp } from "../../ZineUI";
import {
	CursorOrbitTriggerFields,
	HoverDurationTriggerFields,
	ManualPlayTriggerFields,
	PokeTriggerFields,
} from "./GestureTriggerFields";
import {
	type ItemInteractionMode,
	ItemTriggerFields,
	type TriggerDisplayEntry,
} from "./ItemTriggerFields";
import {
	AiChatStateTriggerFields,
	DesktopStateTriggerFields,
	HolidayDateTriggerFields,
	IdleIntervalTriggerFields,
	ScheduleTimeTriggerFields,
} from "./ScheduleAndStateTriggerFields";

export interface TriggerFieldRenderContext {
	entry: TriggerDisplayEntry;
	items: readonly PetItemView[];
	categoryOptions: readonly { value: "" | PetItemCategory; label: string }[];
	canEnableBoth: boolean;
	onReplaceTrigger: (entry: TriggerDisplayEntry, next: PetRuleTrigger) => void;
	onSwitchItemMode: (entry: TriggerDisplayEntry, mode: ItemInteractionMode) => void;
	onUpdateItemFields: (
		entry: TriggerDisplayEntry,
		patch: Pick<PetRuleTrigger, "itemId" | "itemCategory" | "zone">,
	) => void;
	onOpenItemPicker: (uid: string) => void;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

const renderItemTrigger = (ctx: TriggerFieldRenderContext): ReactNode => (
	<ItemTriggerFields
		entry={ctx.entry}
		items={ctx.items}
		categoryOptions={ctx.categoryOptions}
		canEnableBoth={ctx.canEnableBoth}
		onSwitchItemMode={ctx.onSwitchItemMode}
		onUpdateItemFields={ctx.onUpdateItemFields}
		onOpenItemPicker={ctx.onOpenItemPicker}
	/>
);

/**
 * Table-driven Studio UI form registry keyed by `PetRuleTriggerType`.
 * Adding a new trigger's editor UI requires registering one renderer entry here.
 */
export const TRIGGER_FIELD_RENDERERS: Readonly<
	Record<PetRuleTriggerType, (ctx: TriggerFieldRenderContext) => ReactNode>
> = {
	item_drop: renderItemTrigger,
	item_tease: renderItemTrigger,
	poke: () => <PokeTriggerFields />,
	cursor_orbit: (ctx) => (
		<CursorOrbitTriggerFields entry={ctx.entry} onReplaceTrigger={ctx.onReplaceTrigger} />
	),
	hover_duration: (ctx) => (
		<HoverDurationTriggerFields entry={ctx.entry} onReplaceTrigger={ctx.onReplaceTrigger} />
	),
	manual_play: (ctx) => (
		<ManualPlayTriggerFields entry={ctx.entry} onReplaceTrigger={ctx.onReplaceTrigger} />
	),
	idle_interval: (ctx) => (
		<IdleIntervalTriggerFields entry={ctx.entry} onReplaceTrigger={ctx.onReplaceTrigger} />
	),
	schedule_time: (ctx) => (
		<ScheduleTimeTriggerFields
			entry={ctx.entry}
			onReplaceTrigger={ctx.onReplaceTrigger}
			onFeedback={ctx.onFeedback}
		/>
	),
	holiday_date: (ctx) => (
		<HolidayDateTriggerFields entry={ctx.entry} onReplaceTrigger={ctx.onReplaceTrigger} />
	),
	ai_chat_state: (ctx) => (
		<AiChatStateTriggerFields entry={ctx.entry} onReplaceTrigger={ctx.onReplaceTrigger} />
	),
	desktop_state: (ctx) => (
		<DesktopStateTriggerFields entry={ctx.entry} onReplaceTrigger={ctx.onReplaceTrigger} />
	),
};

export function renderTriggerBadges(entry: TriggerDisplayEntry): ReactNode {
	const { trigger } = entry;
	if (entry.kind === "item_both") {
		return <ZineStamp label="拖放 + 晃逗（占 2 槽）" tone="primary" />;
	}
	if (trigger.type === "ai_chat_state") {
		return <ZineStamp label="仅开启 AI 对话时生效" tone="info" />;
	}
	if (trigger.type === "desktop_state") {
		const sustained = isSustainedDesktopState(
			trigger.desktopState ?? PET_TRIGGER_DEFAULTS.desktopState,
		);
		return (
			<ZineStamp
				label={sustained ? "持续状态" : "瞬时事件"}
				tone={sustained ? "success" : "warning"}
			/>
		);
	}
	return null;
}
