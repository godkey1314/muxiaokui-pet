import {
	PET_RULE_PANEL_ICON_MAX_RUNES,
	PET_RULE_PANEL_LABEL_MAX_RUNES,
	PET_TRIGGER_DEFAULTS,
	PET_TRIGGER_LIMITS,
	type PetRuleTrigger,
} from "@muxiaokui/shared";
import { NumericDraftInput } from "../NumericDraftInput";
import type { TriggerDisplayEntry } from "./ItemTriggerFields";

export interface SimpleTriggerFieldProps {
	entry: TriggerDisplayEntry;
	onReplaceTrigger: (entry: TriggerDisplayEntry, next: PetRuleTrigger) => void;
}

export function PokeTriggerFields() {
	return (
		<p className="rounded-lg border border-dashed border-[#5a3e2b]/20 bg-[#fff8ea]/70 px-2.5 py-1.5 text-[11px] text-[#7b5d47]">
			每次鼠标点击角色都会立即触发；如需「连戳 N
			次生气」及超时自动归零，请在「玩法状态」中配置全局变量并配合触发前条件与后置效果。
		</p>
	);
}

export function CursorOrbitTriggerFields({ entry, onReplaceTrigger }: SimpleTriggerFieldProps) {
	const { trigger } = entry;
	const { min: minTurns, max: maxTurns } = PET_TRIGGER_LIMITS.orbitTurns;
	const minWinSec = PET_TRIGGER_LIMITS.orbitWindowMs.min / 1000;
	const maxWinSec = PET_TRIGGER_LIMITS.orbitWindowMs.max / 1000;
	const defaultTurns = PET_TRIGGER_DEFAULTS.orbitMinTurns;
	const defaultWinMs = PET_TRIGGER_DEFAULTS.orbitWindowMs;

	return (
		<div className="grid items-end gap-2 sm:grid-cols-2">
			<div className="min-w-0 space-y-1">
				<label
					htmlFor={`${entry.uid}-orbit-turns`}
					className="block truncate text-[11px] font-bold"
				>
					绕头圈数（{minTurns} ~ {maxTurns} 圈）
				</label>
				<NumericDraftInput
					id={`${entry.uid}-orbit-turns`}
					syncKey={`${entry.uid}:orbit:turns`}
					value={trigger.minTurns ?? defaultTurns}
					min={minTurns}
					max={maxTurns}
					integer={false}
					decimals={2}
					onCommit={(next) =>
						onReplaceTrigger(entry, {
							type: "cursor_orbit",
							minTurns: next,
							windowMs: trigger.windowMs ?? defaultWinMs,
						})
					}
				/>
			</div>
			<div className="min-w-0 space-y-1">
				<label htmlFor={`${entry.uid}-orbit-win`} className="block truncate text-[11px] font-bold">
					判定窗口（{minWinSec} ~ {maxWinSec} 秒）
				</label>
				<NumericDraftInput
					id={`${entry.uid}-orbit-win`}
					syncKey={`${entry.uid}:orbit:win`}
					value={
						(trigger.windowMs && trigger.windowMs > 0 ? trigger.windowMs : defaultWinMs) / 1000
					}
					min={minWinSec}
					max={maxWinSec}
					integer={false}
					decimals={3}
					onCommit={(nextSec) =>
						onReplaceTrigger(entry, {
							type: "cursor_orbit",
							minTurns: trigger.minTurns ?? defaultTurns,
							windowMs: Math.round(nextSec * 1000),
						})
					}
				/>
			</div>
		</div>
	);
}

export function HoverDurationTriggerFields({ entry, onReplaceTrigger }: SimpleTriggerFieldProps) {
	const { trigger } = entry;
	const minSec = PET_TRIGGER_LIMITS.hoverDurationMs.min / 1000;
	const maxSec = PET_TRIGGER_LIMITS.hoverDurationMs.max / 1000;
	const defaultMs = PET_TRIGGER_DEFAULTS.hoverMinMs;

	return (
		<div className="space-y-1">
			<label htmlFor={`${entry.uid}-hover-min`} className="block text-[11px] font-bold">
				鼠标停留时间（秒，{minSec} ~ {maxSec} 秒）
			</label>
			<NumericDraftInput
				id={`${entry.uid}-hover-min`}
				syncKey={`${entry.uid}:hover:min`}
				value={(trigger.minMs ?? defaultMs) / 1000}
				min={minSec}
				max={maxSec}
				integer={false}
				decimals={3}
				onCommit={(nextSec) =>
					onReplaceTrigger(entry, {
						type: "hover_duration",
						minMs: Math.round(nextSec * 1000),
					})
				}
			/>
		</div>
	);
}

export function ManualPlayTriggerFields({ entry, onReplaceTrigger }: SimpleTriggerFieldProps) {
	const { trigger } = entry;
	return (
		<div className="space-y-1.5">
			<div className="grid gap-2 sm:grid-cols-2">
				<label className="min-w-0 space-y-1">
					<span className="block text-[11px] font-bold">面板按钮名称</span>
					<input
						type="text"
						maxLength={PET_RULE_PANEL_LABEL_MAX_RUNES}
						value={trigger.panelLabel ?? ""}
						onChange={(e) =>
							onReplaceTrigger(entry, {
								type: "manual_play",
								panelLabel: e.target.value,
								panelIcon: trigger.panelIcon,
							})
						}
						placeholder="如 傻笑放空"
						className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:border-amber-500 focus:outline-none"
					/>
				</label>
				<label className="min-w-0 space-y-1">
					<span className="block text-[11px] font-bold">按钮图标</span>
					<input
						type="text"
						maxLength={PET_RULE_PANEL_ICON_MAX_RUNES}
						value={trigger.panelIcon ?? ""}
						onChange={(e) =>
							onReplaceTrigger(entry, {
								type: "manual_play",
								panelLabel: trigger.panelLabel,
								panelIcon: e.target.value,
							})
						}
						placeholder="如 🤤 / ✨"
						className="h-8 w-full rounded-lg border border-current/20 bg-transparent px-2.5 text-xs focus:border-amber-500 focus:outline-none"
					/>
				</label>
			</div>
			<p className="text-[10px]" style={{ color: "var(--zine-paper-fg-2)" }}>
				添加此入口后，将在桌宠「互动面板」自动显示对应快捷按钮（名称留空默认取规则名）
			</p>
		</div>
	);
}
