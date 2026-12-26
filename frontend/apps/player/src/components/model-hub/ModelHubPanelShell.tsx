import type {
	CompanionCapabilitiesSnapshot,
	CompanionFeatureFlags,
	DSHStatusResponse,
	EnvReport,
	ModelView,
	SensoryConfigView,
	SensoryMode,
	SensorySlot,
} from "@muxiaokui/shared";
import type { ReactNode } from "react";
import { SENSORY_SLOT_META } from "../SensoryCapabilityCard";
import { CapabilityIcon } from "./ModelHubOrbButton";
import { type CapabilityKind, computeSensorySlotDotClass } from "./modelHubTypes";

export function ModelHubPanelShell({
	setMergedPanelRef,
	isCardOnly,
	cardPos,
	activeTab,
	activePanel,
	onSelectTab,
	onClosePanel,
	effectiveFeatures,
	capabilities,
	configBySlot,
	models,
	env,
	allRuntimesReady,
	effectiveDshStatus,
	isLocalBrainSelected,
	brainConfigured,
	localBrainReady,
	backendLocalStopping,
	isAnyLocalStarting,
	activeSensoryMode,
	children,
}: {
	setMergedPanelRef: (el: HTMLElement | null) => void;
	isCardOnly: boolean;
	cardPos: { x: number; y: number; width: number; height: number } | null;
	activeTab: CapabilityKind;
	activePanel: CapabilityKind;
	onSelectTab: (kind: CapabilityKind) => void;
	onClosePanel: () => void;
	effectiveFeatures: CompanionFeatureFlags;
	capabilities?: CompanionCapabilitiesSnapshot;
	configBySlot: ReadonlyMap<SensorySlot, SensoryConfigView>;
	models: readonly ModelView[];
	env: EnvReport | null;
	allRuntimesReady: boolean;
	effectiveDshStatus: DSHStatusResponse | null;
	isLocalBrainSelected: boolean;
	brainConfigured: boolean;
	localBrainReady: boolean;
	backendLocalStopping: boolean;
	isAnyLocalStarting: boolean;
	activeSensoryMode: SensoryMode;
	children: ReactNode;
}) {
	const slotDotClass = (slot: SensorySlot) =>
		computeSensorySlotDotClass({
			slot,
			configBySlot,
			capabilities,
			models,
			env,
		});

	const brainHasError =
		effectiveDshStatus?.state === "error" ||
		(isLocalBrainSelected && effectiveDshStatus?.localLlm?.state === "error");

	const brainDotClass = brainHasError
		? "bg-rose-400"
		: brainConfigured
			? "bg-emerald-400"
			: "bg-amber-400";

	const railItems: Array<{
		kind: CapabilityKind;
		label: string;
		dotClass: string;
	}> = [
		{
			kind: "brain",
			label: "对话模型",
			dotClass: effectiveFeatures.aiChatEnabled ? brainDotClass : "bg-[#9e8672]",
		},
		{
			kind: "stt",
			label: "语音识别",
			dotClass: effectiveFeatures.voiceCallEnabled ? slotDotClass("stt") : "bg-[#9e8672]",
		},
		{
			kind: "tts",
			label: "语音合成",
			dotClass: effectiveFeatures.voiceSpeakEnabled ? slotDotClass("tts") : "bg-[#9e8672]",
		},
		{
			kind: "env",
			label: "环境与目录",
			dotClass: allRuntimesReady ? "bg-[#3e9e7a]" : "bg-[#e9a93b]",
		},
	];

	const activePanelTitle =
		activePanel === "brain"
			? "对话模型"
			: activePanel === "env"
				? "环境与目录"
				: SENSORY_SLOT_META[activePanel].title;

	return (
		<section
			ref={setMergedPanelRef}
			aria-label="模型与环境配置中心"
			data-testid="pet-model-hub-panel"
			tabIndex={-1}
			onContextMenu={(e) => e.stopPropagation()}
			style={
				isCardOnly
					? { width: "544px", height: "364px" }
					: cardPos
						? {
								left: `${cardPos.x}px`,
								top: `${cardPos.y}px`,
								width: `${cardPos.width}px`,
								height: `${cardPos.height}px`,
							}
						: {
								left: "10px",
								top: "120px",
								width: "520px",
								height: "364px",
								visibility: "hidden",
							}
			}
			className={
				isCardOnly
					? "pet-menu relative flex overflow-hidden rounded-[22px] text-xs text-[#3e291c] select-text [color-scheme:light]"
					: "pet-menu fixed z-50 flex overflow-hidden rounded-[22px] text-xs text-[#3e291c] select-text [color-scheme:light]"
			}
		>
			<aside className="flex w-[142px] shrink-0 flex-col border-r border-[#5a3e2b]/14 bg-[#f5e7cc]/70 p-2.5">
				<div className="px-2 pb-2 pt-0.5 text-[11px] font-bold tracking-wide text-[#7b5d47]">
					模型与环境
				</div>
				<nav aria-label="配置分类" className="flex flex-1 flex-col gap-1">
					{railItems.map((item) => {
						const isSelected = activeTab === item.kind;
						return (
							<button
								key={item.kind}
								type="button"
								aria-current={isSelected ? "page" : undefined}
								onClick={() => onSelectTab(item.kind)}
								className={`flex w-full items-center gap-2 rounded-xl px-2.5 py-2 text-left text-[11.5px] transition ${
									isSelected
										? "border border-[#5a3e2b]/28 bg-[#fffdf8] font-bold text-[#3e291c] shadow-xs"
										: "border border-transparent font-medium text-[#6f523d] hover:bg-[#fffaf0]/80 hover:text-[#3e291c]"
								}`}
							>
								<span className="shrink-0 opacity-85">
									<CapabilityIcon kind={item.kind} />
								</span>
								<span className="flex-1 whitespace-nowrap">{item.label}</span>
								<span
									aria-hidden="true"
									className={`h-2 w-2 shrink-0 rounded-full ${item.dotClass}`}
								/>
							</button>
						);
					})}
				</nav>
			</aside>

			<div className="flex min-w-0 flex-1 flex-col">
				<div className="flex shrink-0 items-center justify-between gap-2 border-b border-[#5a3e2b]/14 px-3.5 py-2.5">
					<div className="flex items-center gap-1.5">
						<span className="text-[13px] font-bold text-[#3e291c]">{activePanelTitle}</span>
						{activePanel === "brain" ? (
							<span
								className={`rounded-full border px-2 py-0.5 text-[10px] font-semibold ${
									brainConfigured
										? "border-[#3e9e7a]/40 bg-[#e6f7f0] text-[#1f6e50]"
										: !effectiveFeatures.aiChatEnabled && effectiveDshStatus?.state === "stopped"
											? "border-[#5a3e2b]/20 bg-[#f6ecda] text-[#7b5d47]"
											: effectiveDshStatus?.state === "error" ||
													effectiveDshStatus?.localLlm?.state === "error"
												? "border-[#d94b3e]/40 bg-[#ffe5e2] text-[#a52b20]"
												: "border-[#c98722]/40 bg-[#fff2cc] text-[#8a5108]"
								}`}
							>
								{brainConfigured
									? localBrainReady
										? "本机就绪"
										: "云端就绪"
									: backendLocalStopping
										? "关闭中"
										: !effectiveFeatures.aiChatEnabled && effectiveDshStatus?.state === "stopped"
											? "未开启"
											: effectiveDshStatus?.state === "starting" || isAnyLocalStarting
												? "准备中"
												: effectiveDshStatus?.state === "error" ||
														effectiveDshStatus?.localLlm?.state === "error"
													? "异常"
													: "待选择"}
							</span>
						) : activePanel === "env" ? (
							<span
								className={`rounded-full border px-2 py-0.5 text-[10px] font-semibold ${
									allRuntimesReady
										? "border-[#3e9e7a]/40 bg-[#e6f7f0] text-[#1f6e50]"
										: "border-[#c98722]/40 bg-[#fff2cc] text-[#8a5108]"
								}`}
							>
								{allRuntimesReady ? "正常" : "需补齐"}
							</span>
						) : (
							<span className="rounded-full border border-[#5a3e2b]/20 bg-[#f6ecda] px-2 py-0.5 text-[10px] font-semibold text-[#5a3e2b]">
								{activeSensoryMode === "local" ? "本机" : "云端"}
							</span>
						)}
					</div>
					<button
						type="button"
						aria-label="关闭配置中心"
						onClick={onClosePanel}
						className="flex h-6 w-6 items-center justify-center rounded-full text-[14px] font-bold text-[#7b5d47] transition hover:bg-[#5a3e2b]/12 hover:text-[#3e291c]"
					>
						×
					</button>
				</div>

				{effectiveFeatures.voiceCallEnabled && (
					<output className="pet-status-pill mx-3.5 mt-2 shrink-0 self-start rounded-full px-3 py-1 text-[11px] font-semibold text-[#8a5108]">
						语音通话已暂停 · 试听/录音不会发给 AI · 关闭面板后自动恢复
					</output>
				)}
				<div className="pet-cream-scroll min-h-0 flex-1 overflow-y-auto px-3.5 pb-3 pt-1">
					{children}
				</div>
			</div>
		</section>
	);
}
