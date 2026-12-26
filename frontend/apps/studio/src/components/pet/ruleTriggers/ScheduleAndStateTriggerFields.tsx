import {
	PET_RULE_SCHEDULE_TIMES_MAX,
	PET_TRIGGER_DEFAULTS,
	PET_TRIGGER_LIMITS,
	type PetAiChatState,
	type PetDesktopState,
	type PetRuleTrigger,
	daysInGregorianMonth,
	normalizeScheduleHHMM,
} from "@muxiaokui/shared";
import { useState } from "react";
import { ZineButton } from "../../ZineUI";
import { NumericDraftInput } from "../NumericDraftInput";
import { DESKTOP_STATE_OPTIONS, getDesktopStateHint } from "../ruleSteps/desktopStateTemplates";
import type { SimpleTriggerFieldProps } from "./GestureTriggerFields";
import type { TriggerDisplayEntry } from "./ItemTriggerFields";
import { AI_CHAT_STATE_OPTIONS } from "./triggerCatalog";

export function IdleIntervalTriggerFields({ entry, onReplaceTrigger }: SimpleTriggerFieldProps) {
	const { trigger } = entry;
	const minSec = PET_TRIGGER_LIMITS.idleIntervalMs.min / 1000;
	const maxSec = PET_TRIGGER_LIMITS.idleIntervalMs.max / 1000;
	const defaultMs = PET_TRIGGER_DEFAULTS.idleIntervalMs;

	return (
		<div className="space-y-1">
			<label htmlFor={`${entry.uid}-idle-int`} className="block text-[11px] font-bold">
				无操作间隔时间（秒，{minSec} ~ {maxSec} 秒）
			</label>
			<NumericDraftInput
				id={`${entry.uid}-idle-int`}
				syncKey={`${entry.uid}:idle:int`}
				value={(trigger.intervalMs ?? defaultMs) / 1000}
				min={minSec}
				max={maxSec}
				integer={false}
				decimals={3}
				onCommit={(nextSec) =>
					onReplaceTrigger(entry, {
						type: "idle_interval",
						intervalMs: Math.round(nextSec * 1000),
					})
				}
			/>
		</div>
	);
}

export interface ScheduleTimeTriggerFieldsProps extends SimpleTriggerFieldProps {
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function ScheduleTimeTriggerFields({
	entry,
	onReplaceTrigger,
	onFeedback,
}: ScheduleTimeTriggerFieldsProps) {
	const { trigger } = entry;
	const [draft, setDraft] = useState("12:00");

	function handleAddTime(raw: string) {
		const normalized = normalizeScheduleHHMM(raw);
		if (!normalized) {
			onFeedback({ ok: false, text: "请输入有效的 HH:MM 时间（00:00~23:59）" });
			return;
		}
		const existing = trigger.times ?? [];
		if (existing.includes(normalized)) {
			return;
		}
		if (existing.length >= PET_RULE_SCHEDULE_TIMES_MAX) {
			onFeedback({
				ok: false,
				text: `单条定时规则最多设置 ${PET_RULE_SCHEDULE_TIMES_MAX} 个时间点`,
			});
			return;
		}
		onReplaceTrigger(entry, {
			type: "schedule_time",
			times: [...existing, normalized].sort(),
		});
	}

	function handleRemoveTime(target: string) {
		onReplaceTrigger(entry, {
			type: "schedule_time",
			times: (trigger.times ?? []).filter((t) => t !== target),
		});
	}

	return (
		<div className="space-y-2">
			<div className="flex flex-wrap items-center gap-1.5">
				{(trigger.times ?? []).map((t) => (
					<span
						key={t}
						className="inline-flex items-center gap-1 rounded-md border border-current/25 px-2 py-0.5 font-mono text-[11px] font-bold"
					>
						{t}
						<button
							type="button"
							onClick={() => handleRemoveTime(t)}
							className="text-rose-600 hover:opacity-100"
							title={`移除 ${t}`}
						>
							×
						</button>
					</span>
				))}
				{(trigger.times ?? []).length === 0 && (
					<span className="text-[11px] text-rose-600">请至少添加 1 个时间点</span>
				)}
			</div>
			<div className="flex flex-wrap items-center gap-2">
				<input
					type="time"
					value={draft}
					onChange={(e) => setDraft(e.target.value)}
					aria-label="新增每日定时时间点"
					className="rounded-lg border border-current/20 bg-transparent px-2 py-1 font-mono text-xs focus:outline-none"
				/>
				<ZineButton variant="default" size="sm" onClick={() => handleAddTime(draft)}>
					+ 添加时间点
				</ZineButton>
				<button
					type="button"
					onClick={() =>
						onReplaceTrigger(entry, {
							type: "schedule_time",
							times: [...PET_TRIGGER_DEFAULTS.scheduleTimes],
						})
					}
					className="rounded-md border border-current/20 px-2 py-1 text-[10px] font-bold opacity-80 hover:opacity-100"
				>
					填入三餐（{PET_TRIGGER_DEFAULTS.scheduleTimes.join(" / ")}）
				</button>
			</div>
		</div>
	);
}

export function HolidayDateTriggerFields({ entry, onReplaceTrigger }: SimpleTriggerFieldProps) {
	const { trigger } = entry;
	const calendar = trigger.calendar?.trim().toLowerCase() === "lunar" ? "lunar" : "gregorian";
	const month = trigger.month ?? PET_TRIGGER_DEFAULTS.holidayMonth;
	const maxDay =
		calendar === "lunar" ? PET_TRIGGER_LIMITS.lunarMaxDay : daysInGregorianMonth(month);

	return (
		<div className="space-y-2">
			<div className="grid items-end gap-2 sm:grid-cols-3">
				<label className="min-w-0 space-y-1">
					<span className="block truncate text-[11px] font-bold">历法</span>
					<select
						value={calendar}
						onChange={(e) => {
							const nextCal = e.target.value === "lunar" ? "lunar" : "gregorian";
							const nextMaxDay =
								nextCal === "lunar" ? PET_TRIGGER_LIMITS.lunarMaxDay : daysInGregorianMonth(month);
							onReplaceTrigger(entry, {
								type: "holiday_date",
								calendar: nextCal,
								month,
								day: Math.max(
									1,
									Math.min(nextMaxDay, trigger.day ?? PET_TRIGGER_DEFAULTS.holidayDay),
								),
							});
						}}
						className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
					>
						<option value="gregorian">公历</option>
						<option value="lunar">农历</option>
					</select>
				</label>
				<div className="space-y-1">
					<label htmlFor={`${entry.uid}-holiday-month`} className="block text-[11px] font-bold">
						月份（1~12）
					</label>
					<NumericDraftInput
						id={`${entry.uid}-holiday-month`}
						syncKey={`${entry.uid}:holiday:month`}
						value={month}
						min={1}
						max={12}
						onCommit={(nextMonth) => {
							const nextMaxDay =
								calendar === "lunar"
									? PET_TRIGGER_LIMITS.lunarMaxDay
									: daysInGregorianMonth(nextMonth);
							onReplaceTrigger(entry, {
								type: "holiday_date",
								calendar,
								month: nextMonth,
								day: Math.max(1, Math.min(nextMaxDay, trigger.day ?? 1)),
							});
						}}
					/>
				</div>
				<div className="space-y-1">
					<label htmlFor={`${entry.uid}-holiday-day`} className="block text-[11px] font-bold">
						日期（1~{maxDay}）
					</label>
					<NumericDraftInput
						id={`${entry.uid}-holiday-day`}
						syncKey={`${entry.uid}:holiday:day:${calendar}:${month}`}
						value={trigger.day ?? PET_TRIGGER_DEFAULTS.holidayDay}
						min={1}
						max={maxDay}
						onCommit={(nextDay) =>
							onReplaceTrigger(entry, {
								type: "holiday_date",
								calendar,
								month,
								day: nextDay,
							})
						}
					/>
				</div>
			</div>
			<p className="text-[10px]" style={{ color: "var(--zine-paper-fg-2)" }}>
				提示：如需在节日当天自动戴上专属帽子，请在「④
				触发后」的状态变化中添加「穿戴物品（仅当日生效）」。
			</p>
		</div>
	);
}

export function AiChatStateTriggerFields({ entry, onReplaceTrigger }: SimpleTriggerFieldProps) {
	const { trigger } = entry;
	return (
		<div className="space-y-1.5">
			<label className="block space-y-1">
				<span className="text-[11px] font-bold">AI 对话状态</span>
				<select
					value={trigger.aiState ?? PET_TRIGGER_DEFAULTS.aiState}
					onChange={(e) =>
						onReplaceTrigger(entry, {
							type: "ai_chat_state",
							aiState: e.target.value as PetAiChatState,
						})
					}
					className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:border-amber-500 focus:outline-none"
				>
					{AI_CHAT_STATE_OPTIONS.map((opt) => (
						<option key={opt.value} value={opt.value}>
							{opt.label}
						</option>
					))}
				</select>
			</label>
			<p className="text-[10px]" style={{ color: "var(--zine-paper-fg-2)" }}>
				未开启 AI 文字/语音对话的纯桌宠模式下，此触发入口会自动静默跳过。
			</p>
		</div>
	);
}

export function DesktopStateTriggerFields({
	entry,
	onReplaceTrigger,
}: {
	entry: TriggerDisplayEntry;
	onReplaceTrigger: (entry: TriggerDisplayEntry, next: PetRuleTrigger) => void;
}) {
	const { trigger } = entry;
	return (
		<div className="space-y-1.5">
			<label className="block space-y-1">
				<span className="text-[11px] font-bold">桌面物理 / 边缘状态</span>
				<select
					value={trigger.desktopState ?? PET_TRIGGER_DEFAULTS.desktopState}
					onChange={(e) =>
						onReplaceTrigger(entry, {
							type: "desktop_state",
							desktopState: e.target.value as PetDesktopState,
						})
					}
					className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:border-amber-500 focus:outline-none"
				>
					{DESKTOP_STATE_OPTIONS.map((opt) => (
						<option key={opt.value} value={opt.value}>
							{opt.label}
						</option>
					))}
				</select>
			</label>
			<p className="text-[10px]" style={{ color: "var(--zine-paper-fg-2)" }}>
				{getDesktopStateHint(trigger.desktopState)}
			</p>
		</div>
	);
}
