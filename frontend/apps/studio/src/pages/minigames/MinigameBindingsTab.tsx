import {
	MINIGAME_DEFAULT_GLOBAL_THROTTLE_MS,
	type MinigameCustomReaction,
	type MinigameEventBinding,
	type MinigameView,
	type PetAnimationView,
	type PetInteractionRule,
	type VoicePackSlotView,
	countUnicodeRunes,
	isRuleSupportedForMinigame,
	isVideoFrameMime,
} from "@muxiaokui/shared";
import { StudioPickerField } from "../../components/StudioPickerModal";
import { ZineStamp } from "../../components/ZineUI";
import {
	MINIGAME_PRIORITY_META,
	type MinigameActivePickerState,
	createDefaultBindingForEvent,
} from "./minigamePageHelpers";

export interface MinigameBindingsTabProps {
	selectedGame: MinigameView;
	draftThrottleMs: number;
	draftBindings: readonly MinigameEventBinding[];
	expandedEventKeys: Readonly<Record<string, boolean>>;
	voiceSlotsByKey: ReadonlyMap<string, VoicePackSlotView>;
	animationsById: ReadonlyMap<string, PetAnimationView>;
	rulesById: ReadonlyMap<string, PetInteractionRule>;
	performOnlyRules: readonly PetInteractionRule[];
	onThrottleMsChange: (ms: number) => void;
	onToggleExpandEvent: (eventKey: string) => void;
	onUpdateBinding: (
		eventKey: string,
		updater: (prev: MinigameEventBinding) => MinigameEventBinding,
	) => void;
	onUpdateCustomReaction: (eventKey: string, patch: Partial<MinigameCustomReaction>) => void;
	onOpenPicker: (picker: Exclude<MinigameActivePickerState, null>) => void;
}

export function MinigameBindingsTab({
	selectedGame,
	draftThrottleMs,
	draftBindings,
	expandedEventKeys,
	voiceSlotsByKey,
	animationsById,
	rulesById,
	performOnlyRules,
	onThrottleMsChange,
	onToggleExpandEvent,
	onUpdateBinding,
	onUpdateCustomReaction,
	onOpenPicker,
}: MinigameBindingsTabProps) {
	return (
		<div className="space-y-3">
			<div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-current/15 bg-white/75 px-3 py-2">
				<div className="min-w-0">
					<div className="font-extrabold">全局防刷屏间隔</div>
					<div className="text-[10px] opacity-70">
						常规事件在此间隔内自动合并；显式标为紧急 P0 的事件允许插队提醒
					</div>
				</div>
				<label className="flex shrink-0 items-center gap-1.5 text-[11px] font-bold">
					<input
						type="number"
						min={0}
						max={60}
						step={0.5}
						value={Number((draftThrottleMs / 1000).toFixed(1))}
						onChange={(e) => {
							const sec = Number.parseFloat(e.target.value);
							const ms = Number.isFinite(sec)
								? Math.max(0, Math.min(60000, Math.round(sec * 1000)))
								: MINIGAME_DEFAULT_GLOBAL_THROTTLE_MS;
							onThrottleMsChange(ms);
						}}
						className="h-8 w-20 rounded-lg border border-current/25 bg-white px-2 text-right font-mono text-xs"
					/>
					<span>秒</span>
				</label>
			</div>

			<div className="space-y-2">
				{selectedGame.events.length === 0 && (
					<div className="rounded-xl border border-dashed border-current/25 bg-white/60 p-6 text-center text-[11px] leading-relaxed opacity-75">
						<div className="font-extrabold">当前小游戏未声明陪玩事件</div>
						<div className="mt-1 text-[10.5px]">
							纯休闲游玩不受影响；若希望桌宠随局内节点互动，只需在 <code>game.json</code> 的{" "}
							<code>events[]</code> 中自由添加自定义 <code>key</code> + <code>label</code>{" "}
							事件，再重新导入同名 <code>.zip</code> 覆盖更新即可自动读取。
						</div>
					</div>
				)}
				{selectedGame.events.map((ev) => {
					const binding =
						draftBindings.find((b) => b.eventKey === ev.key) ?? createDefaultBindingForEvent(ev);
					const expanded = Boolean(expandedEventKeys[ev.key]);
					const prio = MINIGAME_PRIORITY_META[ev.priority] ?? {
						label: "常规 P1",
						tone: "primary" as const,
					};
					const custom = binding.custom ?? { durationMs: 3200 };
					const selectedVoice = custom.voiceSlot ? voiceSlotsByKey.get(custom.voiceSlot) : null;
					const selectedPerformance = custom.performanceId
						? animationsById.get(custom.performanceId)
						: null;
					const boundRule = binding.ruleId ? (rulesById.get(binding.ruleId) ?? null) : null;
					const boundRuleUnsupported = Boolean(boundRule && !isRuleSupportedForMinigame(boundRule));

					return (
						<div key={ev.key} className="rounded-xl border border-current/18 bg-white/80">
							<div className="flex items-center justify-between gap-2 px-3 py-2">
								<div className="flex min-w-0 flex-1 items-center gap-2">
									<input
										type="checkbox"
										checked={binding.enabled}
										aria-label={`启用事件 ${ev.label}`}
										onChange={(e) =>
											onUpdateBinding(ev.key, (prev) => ({
												...prev,
												enabled: e.target.checked,
											}))
										}
										className="shrink-0 accent-amber-500"
									/>
									<button
										type="button"
										onClick={() => onToggleExpandEvent(ev.key)}
										className="flex min-w-0 flex-1 items-center gap-1.5 text-left focus:outline-none"
									>
										<span className="truncate font-extrabold">{ev.label}</span>
										<span className="hidden shrink-0 font-mono text-[10px] opacity-60 sm:inline">
											{ev.key}
										</span>
										<ZineStamp label={prio.label} tone={prio.tone} />
									</button>
								</div>

								<div className="flex shrink-0 items-center gap-1.5">
									<span className="text-[10px] font-bold opacity-70">
										{binding.enabled ? (binding.mode === "rule" ? "复用规则" : "自定义") : "未启用"}
									</span>
									<button
										type="button"
										aria-expanded={expanded}
										onClick={() => onToggleExpandEvent(ev.key)}
										className="rounded border border-current/20 px-1.5 py-0.5 text-[10px] font-bold opacity-75 hover:opacity-100"
									>
										{expanded ? "收起 ▴" : "展开 ▾"}
									</button>
								</div>
							</div>

							{expanded && (
								<div className="space-y-3 border-t border-dashed border-current/15 px-3 py-3">
									{ev.description && (
										<div className="text-[11px] opacity-75">
											{ev.description}
											{ev.payloadHint ? ` · 载荷示例：${ev.payloadHint}` : ""}
										</div>
									)}

									<div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
										<div className="space-y-1 sm:col-span-2">
											<div className="text-[11px] font-bold opacity-80">反应来源</div>
											<div className="grid grid-cols-2 gap-1.5">
												<button
													type="button"
													onClick={() =>
														onUpdateBinding(ev.key, (prev) => ({
															...prev,
															enabled: true,
															mode: "custom",
														}))
													}
													className={`h-8 rounded-lg border text-xs font-bold transition ${
														binding.mode === "custom"
															? "border-amber-500 bg-amber-500/20"
															: "border-current/20 bg-white opacity-75 hover:opacity-100"
													}`}
												>
													自定义演出 + 语音 + 气泡
												</button>
												<button
													type="button"
													onClick={() =>
														onUpdateBinding(ev.key, (prev) => ({
															...prev,
															enabled: true,
															mode: "rule",
														}))
													}
													className={`h-8 rounded-lg border text-xs font-bold transition ${
														binding.mode === "rule"
															? "border-amber-500 bg-amber-500/20"
															: "border-current/20 bg-white opacity-75 hover:opacity-100"
													}`}
												>
													复用交互规则
												</button>
											</div>
										</div>

										<label className="space-y-1">
											<span className="block truncate text-[11px] font-bold opacity-80">
												独立冷却（秒）
											</span>
											<input
												type="number"
												min={0}
												max={600}
												step={0.5}
												value={Number(
													((binding.cooldownMs ?? ev.defaultCooldownMs ?? 0) / 1000).toFixed(1),
												)}
												onChange={(e) => {
													const sec = Number.parseFloat(e.target.value);
													const ms = Number.isFinite(sec)
														? Math.max(0, Math.min(600000, Math.round(sec * 1000)))
														: 0;
													onUpdateBinding(ev.key, (prev) => ({ ...prev, cooldownMs: ms }));
												}}
												className="h-8 w-full rounded-lg border border-current/25 bg-white px-2.5 text-xs"
											/>
										</label>

										<label className="space-y-1">
											<span className="block truncate text-[11px] font-bold opacity-80">
												最低分数门槛（留空不限）
											</span>
											<input
												type="number"
												min={0}
												step={100}
												placeholder="不限制"
												value={binding.minScore != null ? String(binding.minScore) : ""}
												onChange={(e) => {
													const raw = e.target.value.trim();
													if (raw === "") {
														onUpdateBinding(ev.key, (prev) => ({ ...prev, minScore: null }));
														return;
													}
													const n = Number.parseInt(raw, 10);
													if (Number.isFinite(n) && n >= 0) {
														onUpdateBinding(ev.key, (prev) => ({ ...prev, minScore: n }));
													}
												}}
												className="h-8 w-full rounded-lg border border-current/25 bg-white px-2.5 text-xs"
											/>
										</label>
									</div>

									{binding.mode === "rule" ? (
										<div className="space-y-1">
											<label
												htmlFor={`minigame-rule-${ev.key}`}
												className="block text-[11px] font-bold opacity-80"
											>
												选择要复用的交互规则（仅支持纯播片规则）
											</label>
											<select
												id={`minigame-rule-${ev.key}`}
												value={binding.ruleId ?? ""}
												onChange={(e) =>
													onUpdateBinding(ev.key, (prev) => ({
														...prev,
														ruleId: e.target.value,
													}))
												}
												className={`h-8 w-full rounded-lg border bg-white px-2.5 text-xs ${
													boundRuleUnsupported
														? "border-rose-500 text-rose-700"
														: "border-current/25"
												}`}
											>
												<option value="">请选择规则...</option>
												{boundRule && boundRuleUnsupported && (
													<option value={boundRule.id} disabled>
														⚠ {boundRule.name}（含持续互动或桌面移动步骤 · 不可选）
													</option>
												)}
												{performOnlyRules.map((r) => (
													<option key={r.id} value={r.id}>
														{r.name}
														{!r.enabled ? "（规则已停用）" : ""}
													</option>
												))}
											</select>
											{boundRuleUnsupported && (
												<div className="text-[10px] font-bold text-rose-600">
													⚠
													该规则包含持续互动或桌面移动步骤，无法作为小游戏陪玩反应，请改选纯播片规则
												</div>
											)}
											{binding.ruleId && !boundRule && (
												<div className="text-[10px] font-bold text-amber-700">
													⚠ 原绑定的规则「{binding.ruleId}」已不存在，游玩时将自动跳过
												</div>
											)}
										</div>
									) : (
										<div className="space-y-2.5">
											<div className="grid grid-cols-1 items-end gap-2.5 sm:grid-cols-2">
												<div className="space-y-1">
													<div className="truncate text-[11px] font-bold opacity-80">
														配音台词场景
													</div>
													<StudioPickerField
														placeholder="不播预录配音"
														valueTitle={
															selectedVoice ? selectedVoice.label || selectedVoice.slot : null
														}
														valueMeta={
															selectedVoice
																? `${selectedVoice.lines.filter((l) => l.audioReady).length}/${selectedVoice.lines.length} 条`
																: null
														}
														missingWarning={
															custom.voiceSlot && !selectedVoice
																? `缺失：${custom.voiceSlot}`
																: null
														}
														onOpen={() => onOpenPicker({ kind: "voice", eventKey: ev.key })}
														onClear={() => onUpdateCustomReaction(ev.key, { voiceSlot: "" })}
													/>
												</div>

												<label className="space-y-1">
													<span className="block truncate text-[11px] font-bold opacity-80">
														反应持续时长（秒）
													</span>
													<input
														type="number"
														min={0.5}
														max={30}
														step={0.1}
														value={Number(((custom.durationMs ?? 3200) / 1000).toFixed(1))}
														onChange={(e) => {
															const sec = Number.parseFloat(e.target.value);
															const ms = Number.isFinite(sec)
																? Math.max(500, Math.min(30000, Math.round(sec * 1000)))
																: 3200;
															onUpdateCustomReaction(ev.key, { durationMs: ms });
														}}
														className="h-8 w-full rounded-lg border border-current/25 bg-white px-2.5 text-xs"
													/>
												</label>
											</div>

											<div className="space-y-1">
												<div className="truncate text-[11px] font-bold opacity-80">人物演出</div>
												<StudioPickerField
													placeholder="不播放演出（仅气泡/配音）"
													valueTitle={selectedPerformance?.name ?? null}
													thumbnailUrl={selectedPerformance?.frames[0]?.url ?? null}
													thumbnailIsVideo={Boolean(
														selectedPerformance?.frames[0] &&
															isVideoFrameMime(
																selectedPerformance.frames[0].mimeType,
																selectedPerformance.frames[0].filename,
															),
													)}
													missingWarning={
														custom.performanceId && !selectedPerformance
															? `缺失：${custom.performanceId}`
															: null
													}
													onOpen={() => onOpenPicker({ kind: "performance", eventKey: ev.key })}
													onClear={() => onUpdateCustomReaction(ev.key, { performanceId: "" })}
												/>
											</div>

											<label className="block space-y-1">
												<div className="flex items-center justify-between text-[11px] font-bold opacity-80">
													<span>头顶气泡台词（留空跟随配音行的气泡文字）</span>
													<span className="font-mono text-[10px] opacity-65">
														{countUnicodeRunes(custom.bubbleText ?? "")}/240
													</span>
												</div>
												<input
													type="text"
													maxLength={240}
													value={custom.bubbleText ?? ""}
													placeholder="例如：太厉害啦，继续加油！"
													onChange={(e) =>
														onUpdateCustomReaction(ev.key, { bubbleText: e.target.value })
													}
													className="h-8 w-full rounded-lg border border-current/25 bg-white px-2.5 text-xs"
												/>
											</label>
										</div>
									)}
								</div>
							)}
						</div>
					);
				})}
			</div>
		</div>
	);
}
