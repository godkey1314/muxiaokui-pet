import type { PetInteractionRule, PetItemCategory, PetItemView } from "@muxiaokui/shared";
import type { KeyboardEvent, RefObject } from "react";
import { ToggleSwitch } from "./ToggleSwitch.tsx";

export interface PetInteractionPanelProps {
	panelRef?: RefObject<HTMLElement | null>;
	standalone?: boolean;
	x: number;
	y: number;
	width: number;
	quickPanelRules: readonly PetInteractionRule[];
	inventoryOpen: boolean;
	headwearItems: readonly PetItemView[];
	equippedHeadItemId: string | null;
	expressionCount: number;
	petVoiceCuesEnabled: boolean;
	globalMuted: boolean;
	onKeyDown?: (e: KeyboardEvent<HTMLElement>) => void;
	onClose: () => void;
	onToggleInventory: (category?: PetItemCategory) => void;
	onTriggerRule: (ruleId: string) => void;
	onCycleExpression: () => void;
	onTriggerMotion: () => void;
	onToggleHeadwear: (item: PetItemView) => void;
	onUnequipHeadwear: () => void;
	onToggleVoiceCues: (next: boolean) => void;
}

export function PetInteractionPanel({
	panelRef,
	standalone = false,
	x,
	y,
	width,
	quickPanelRules,
	inventoryOpen,
	headwearItems,
	equippedHeadItemId,
	expressionCount,
	petVoiceCuesEnabled,
	globalMuted,
	onKeyDown,
	onClose,
	onToggleInventory,
	onTriggerRule,
	onCycleExpression,
	onTriggerMotion,
	onToggleHeadwear,
	onUnequipHeadwear,
	onToggleVoiceCues,
}: PetInteractionPanelProps) {
	return (
		<section
			ref={panelRef}
			aria-label="桌宠互动面板"
			tabIndex={-1}
			onKeyDown={onKeyDown}
			data-testid="pet-interaction-panel"
			style={
				standalone
					? { width: `${width}px` }
					: {
							left: `${x}px`,
							top: `${y}px`,
							width: `${width}px`,
						}
			}
			className={
				standalone
					? "pet-menu pet-cream-scroll relative max-h-[540px] overflow-y-auto rounded-[22px] p-2.5 text-xs text-[#3e291c] [color-scheme:light]"
					: "pet-menu pet-cream-scroll fixed z-40 max-h-[calc(100vh-20px)] overflow-y-auto rounded-[22px] p-2.5 text-xs text-[#3e291c] [color-scheme:light]"
			}
		>
			<div className="mb-2 flex items-center justify-between gap-2 px-1 pt-0.5">
				<div className="flex min-w-0 items-center gap-1.5">
					<span aria-hidden="true" className="text-[13px]">
						✨
					</span>
					<span className="truncate text-[12px] font-bold tracking-wide text-[#3e291c]">
						桌宠互动
					</span>
				</div>
				<button
					type="button"
					aria-label="关闭互动面板"
					onClick={onClose}
					className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-[13px] font-bold text-[#7b5d47] transition hover:bg-[#5a3e2b]/12 hover:text-[#3e291c]"
				>
					×
				</button>
			</div>

			{/* Dynamic Interaction Grid: Universal Inventory + Configurable Quick-Panel Manual Rules + Expression/Motion */}
			<div className="grid grid-cols-3 gap-1.5">
				<button
					type="button"
					onClick={() => {
						onClose();
						onToggleInventory();
					}}
					className={`flex flex-col items-center justify-center gap-0.5 rounded-xl border px-1.5 py-2 text-center transition ${
						inventoryOpen
							? "border-[#c98722] bg-[#fff0c4] text-[#3e291c]"
							: "border-[#5a3e2b]/20 bg-[#fffdf8] text-[#3e291c] hover:border-[#e9a93b] hover:bg-[#fff6de]"
					}`}
				>
					<span aria-hidden="true" className="text-[15px] leading-none">
						🎒
					</span>
					<span className="text-[10.5px] font-semibold">
						{inventoryOpen ? "收起物品栏" : "物品栏"}
					</span>
				</button>

				{quickPanelRules.map((rule) => {
					const manualTrigger = rule.triggers.find((t) => t.type === "manual_play");
					const icon = manualTrigger?.panelIcon?.trim() || "🎬";
					const label = manualTrigger?.panelLabel?.trim() || rule.name;
					return (
						<button
							key={rule.id}
							type="button"
							data-testid={`pet-quick-rule-${rule.id}`}
							onClick={() => {
								onClose();
								onTriggerRule(rule.id);
							}}
							className="flex flex-col items-center justify-center gap-0.5 rounded-xl border border-[#5a3e2b]/20 bg-[#fffdf8] px-1.5 py-2 text-center text-[#3e291c] transition hover:border-[#e9a93b] hover:bg-[#fff6de]"
						>
							<span aria-hidden="true" className="text-[15px] leading-none">
								{icon}
							</span>
							<span className="max-w-full truncate text-[10.5px] font-semibold">{label}</span>
						</button>
					);
				})}

				{expressionCount > 0 && (
					<button
						type="button"
						onClick={onCycleExpression}
						className="flex flex-col items-center justify-center gap-0.5 rounded-xl border border-[#5a3e2b]/20 bg-[#fffdf8] px-1.5 py-2 text-center text-[#3e291c] transition hover:border-[#5a3e2b]/50 hover:bg-[#f9ecd4]"
					>
						<span aria-hidden="true" className="text-[15px] leading-none">
							😊
						</span>
						<span className="text-[10.5px] font-semibold">换个表情</span>
					</button>
				)}

				<button
					type="button"
					onClick={onTriggerMotion}
					className="flex flex-col items-center justify-center gap-0.5 rounded-xl border border-[#5a3e2b]/20 bg-[#fffdf8] px-1.5 py-2 text-center text-[#3e291c] transition hover:border-[#5a3e2b]/50 hover:bg-[#f9ecd4]"
				>
					<span aria-hidden="true" className="text-[15px] leading-none">
						🐾
					</span>
					<span className="text-[10.5px] font-semibold">互动动作</span>
				</button>
			</div>

			{/* Quick Headwear Switcher (all enabled headwear items, scrollable without arbitrary slice caps) */}
			{headwearItems.length > 0 && (
				<div className="mt-2 border-t border-[#5a3e2b]/14 pt-2">
					<div className="mb-1 flex items-center justify-between px-0.5">
						<span className="text-[10px] font-bold tracking-wider text-[#7b5d47]">
							快捷头饰（{headwearItems.length}）
						</span>
						<button
							type="button"
							onClick={() => {
								onClose();
								onToggleInventory("headwear");
							}}
							className="text-[10px] font-bold text-[#9a6318] hover:underline"
						>
							拖帽互动 ↗
						</button>
					</div>
					<div className="pet-cream-scroll flex max-h-[84px] flex-wrap gap-1 overflow-y-auto rounded-xl border border-[#5a3e2b]/16 bg-[#fffaf0] p-1.5">
						<button
							type="button"
							onClick={onUnequipHeadwear}
							className={`rounded-full border px-2 py-0.5 text-[10px] font-semibold transition ${
								equippedHeadItemId === null
									? "border-[#5a3e2b] bg-[#f8d274] text-[#3e291c]"
									: "border-[#5a3e2b]/25 bg-[#fffdf8] text-[#7b5d47] hover:text-[#3e291c]"
							}`}
						>
							不戴
						</button>
						{headwearItems.map((item) => {
							const active = equippedHeadItemId === item.id;
							return (
								<button
									key={item.id}
									type="button"
									onClick={() => onToggleHeadwear(item)}
									className={`max-w-[104px] truncate rounded-full border px-2 py-0.5 text-[10px] font-semibold transition ${
										active
											? "border-[#5a3e2b] bg-[#f8d274] text-[#3e291c]"
											: "border-[#5a3e2b]/25 bg-[#fffdf8] text-[#7b5d47] hover:text-[#3e291c]"
									}`}
								>
									{item.name}
								</button>
							);
						})}
					</div>
				</div>
			)}

			{/* Pre-recorded Interaction Voice Cues Toggle */}
			<div className="mt-2 border-t border-[#5a3e2b]/14 pt-1.5">
				<div className="flex items-center justify-between gap-2 rounded-xl px-1.5 py-1 transition hover:bg-[#5a3e2b]/8">
					<div className="min-w-0">
						<div
							id="interaction-switch-voice-cues"
							className="text-[11.5px] font-semibold text-[#3e291c]"
						>
							互动小语音
						</div>
						<div className="truncate text-[10px] text-[#7b5d47]">
							{globalMuted && petVoiceCuesEnabled
								? "已开启 · 当前处于静音"
								: "戳一戳、投喂与道具互动时的小台词"}
						</div>
					</div>
					<ToggleSwitch
						checked={petVoiceCuesEnabled}
						tone="cream"
						size="sm"
						ariaLabelledBy="interaction-switch-voice-cues"
						onChange={onToggleVoiceCues}
					/>
				</div>
			</div>
		</section>
	);
}
