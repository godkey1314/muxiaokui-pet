import type {
	CompanionCapabilitiesSnapshot,
	CompanionFeatureLocks,
	PetChromeLayout,
} from "@muxiaokui/shared";
import type { ReactNode } from "react";
import { useShallow } from "zustand/react/shallow";
import { openExternalUrl } from "../bridge/desktopBridge.ts";
import { PET_INTERACTION_PANEL_WIDTH, PET_MENU_WIDTH } from "../constants/petLayout.ts";
import { usePlayerRuntime } from "../runtime/playerRuntime.ts";
import { usePlayerStore } from "../store/usePlayerStore.ts";

export interface PetControlsRailProps {
	controlsVisible: boolean;
	chromeLayout: PetChromeLayout;
	activeHudAlertPrompt: string | null;
	capabilities: CompanionCapabilitiesSnapshot;
	featureLocks: CompanionFeatureLocks;
	canShowChatBar: boolean;
	chatBarVisible: boolean;
	micActive: boolean;
	onToggleInteractionPanel: (rect: DOMRect, preferRight: boolean) => void;
	onToggleMinigameTray: () => void;
	onOpenOrToggleChat: (rect: DOMRect) => void;
	onSetVoiceCallEnabled: (enabled: boolean) => void;
	onToggleGlobalMute: () => void;
	onToggleContextMenu: (rect: DOMRect, preferRight: boolean) => void;
	modelHubNode: ReactNode;
}

export function PetControlsRail({
	controlsVisible,
	chromeLayout,
	activeHudAlertPrompt,
	capabilities,
	featureLocks,
	canShowChatBar,
	chatBarVisible,
	micActive,
	onToggleInteractionPanel,
	onToggleMinigameTray,
	onOpenOrToggleChat,
	onSetVoiceCallEnabled,
	onToggleGlobalMute,
	onToggleContextMenu,
	modelHubNode,
}: PetControlsRailProps) {
	const runtime = usePlayerRuntime();
	const {
		railPanelOpen,
		interactionPanelOpen,
		inventoryOpen,
		minigameOpen,
		minigameTrayOpen,
		minigameCount,
		companionFeatures,
		globalMuted,
		activePackDouyinUrl,
		petVoiceCuesEnabled,
		contextMenuOpen,
	} = usePlayerStore(
		useShallow((s) => ({
			railPanelOpen: s.railPanelOpen,
			interactionPanelOpen: s.interactionPanel !== null,
			inventoryOpen: s.inventoryOpen,
			minigameOpen: s.minigameOpen,
			minigameTrayOpen: s.minigameTrayOpen,
			minigameCount: s.minigames.length,
			companionFeatures: s.companionFeatures,
			globalMuted: s.globalMuted,
			activePackDouyinUrl: s.activePackDouyinUrl,
			petVoiceCuesEnabled: s.petVoiceCuesEnabled,
			contextMenuOpen: s.contextMenu !== null,
		})),
	);
	const orbSize = chromeLayout.orbSizePx;
	const orbIconSize = orbSize <= 28 ? 12 : orbSize <= 32 ? 14 : 16;
	const orbStyle = { width: `${orbSize}px`, height: `${orbSize}px` };

	return (
		<div
			ref={runtime.dom.controlsRailRef}
			data-testid="pet-hover-controls"
			data-visible={controlsVisible ? "true" : "false"}
			data-side={chromeLayout.controlsSide}
			aria-hidden={!controlsVisible}
			onPointerEnter={() => runtime.feedback.wakePetHover()}
			style={{
				left: `${chromeLayout.controlsLeftPx}px`,
				top: `${chromeLayout.controlsTopPx}px`,
				gap: `${chromeLayout.orbGapPx}px`,
			}}
			className={`absolute flex flex-col items-end transition-opacity duration-200 ${
				railPanelOpen ? "z-40" : "z-30"
			} ${controlsVisible ? "opacity-100" : "pointer-events-none opacity-0"}`}
		>
			{/* 0. Douyin Homepage Shortcut Orb (generic music-note glyph, only shown when the active pack configures a link) */}
			{activePackDouyinUrl && (
				<button
					type="button"
					data-testid="pet-douyin-orb"
					tabIndex={controlsVisible ? 0 : -1}
					style={orbStyle}
					onClick={() => openExternalUrl(activePackDouyinUrl)}
					title="抖音主页（在浏览器中打开）"
					aria-label="打开抖音主页"
					className="glass-orb relative flex items-center justify-center rounded-full"
				>
					<svg
						width={orbIconSize}
						height={orbIconSize}
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="1.9"
						strokeLinecap="round"
						strokeLinejoin="round"
						aria-hidden="true"
					>
						<path d="M9 18V5l12-2v13" />
						<circle cx="6" cy="18" r="3" />
						<circle cx="18" cy="16" r="3" />
					</svg>
				</button>
			)}

			{/* 1. First-Level Minigame Tray Orb */}
			<button
				type="button"
				data-testid="pet-minigame-orb"
				tabIndex={controlsVisible ? 0 : -1}
				style={orbStyle}
				onClick={onToggleMinigameTray}
				title={
					minigameOpen
						? "收起正在玩的小游戏"
						: minigameTrayOpen
							? "收起小游戏托盘"
							: minigameCount > 0
								? `桌宠小游戏（${minigameCount} 款）`
								: "桌宠小游戏"
				}
				aria-label={
					minigameOpen ? "收起小游戏" : minigameTrayOpen ? "收起小游戏托盘" : "打开小游戏托盘"
				}
				aria-expanded={minigameTrayOpen || minigameOpen}
				className={`glass-orb relative flex items-center justify-center rounded-full ${
					orbSize <= 30 ? "text-[12.5px]" : "text-[14.5px]"
				} ${minigameTrayOpen || minigameOpen ? "glass-orb-active" : ""}`}
			>
				<span aria-hidden="true">🎮</span>
			</button>

			{/* 2. Dedicated Interaction Panel Orb */}
			<button
				type="button"
				tabIndex={controlsVisible ? 0 : -1}
				style={orbStyle}
				onClick={(e) => {
					const rect = e.currentTarget.getBoundingClientRect();
					const preferRight =
						chromeLayout.controlsSide === "left" || rect.left < PET_INTERACTION_PANEL_WIDTH + 20;
					onToggleInteractionPanel(rect, preferRight);
				}}
				title={
					activeHudAlertPrompt
						? activeHudAlertPrompt
						: interactionPanelOpen
							? "收起互动面板"
							: "互动面板（物品栏、快捷剧场、头饰、互动配音）"
				}
				aria-label={interactionPanelOpen ? "收起互动面板" : "打开互动面板"}
				aria-expanded={interactionPanelOpen}
				className={`glass-orb relative flex items-center justify-center rounded-full ${
					orbSize <= 30 ? "text-[12.5px]" : "text-[14.5px]"
				} ${
					activeHudAlertPrompt
						? "pet-orb-feed-alert"
						: interactionPanelOpen || inventoryOpen
							? "glass-orb-active"
							: ""
				}`}
			>
				<span aria-hidden="true">✨</span>
			</button>

			{/* 3. AI Text Chat Orb */}
			<button
				type="button"
				tabIndex={controlsVisible ? 0 : -1}
				style={orbStyle}
				disabled={featureLocks.aiChat.locked}
				onClick={(e) => onOpenOrToggleChat(e.currentTarget.getBoundingClientRect())}
				title={
					featureLocks.aiChat.locked
						? (featureLocks.aiChat.reason ?? "对话大脑切换中…")
						: !companionFeatures.aiChatEnabled
							? "AI 对话未开启 · 点击打开功能开关"
							: !canShowChatBar
								? "对话大脑准备中…"
								: chatBarVisible
									? "收起聊天输入框"
									: "展开聊天输入框"
				}
				aria-label={
					!companionFeatures.aiChatEnabled
						? "AI 对话未开启，打开功能开关"
						: chatBarVisible
							? "收起聊天栏"
							: "展开聊天输入"
				}
				aria-expanded={chatBarVisible}
				className={`glass-orb relative flex items-center justify-center rounded-full disabled:cursor-not-allowed disabled:opacity-75 ${
					chatBarVisible
						? "glass-orb-active"
						: companionFeatures.aiChatEnabled
							? ""
							: "pet-orb-muted"
				}`}
			>
				{featureLocks.aiChat.locked ? (
					<span
						aria-hidden="true"
						className={`h-3.5 w-3.5 animate-spin rounded-full border-2 border-t-transparent ${
							featureLocks.aiChat.tone === "amber" ? "border-[#d98a26]" : "border-[#3e9e7a]"
						}`}
					/>
				) : (
					<svg
						width={orbIconSize}
						height={orbIconSize}
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="1.9"
						aria-hidden="true"
					>
						<path d="M21 15a2 2 0 0 1-2 2H8l-5 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2Z" />
					</svg>
				)}
			</button>

			{/* 4. Voice Call Orb */}
			<button
				type="button"
				tabIndex={controlsVisible ? 0 : -1}
				style={orbStyle}
				disabled={featureLocks.voiceCall.locked}
				onClick={() => onSetVoiceCallEnabled(!(companionFeatures.voiceCallEnabled || micActive))}
				title={
					featureLocks.voiceCall.locked
						? (featureLocks.voiceCall.reason ?? capabilities.voiceCall.statusText)
						: micActive
							? "关闭语音通话"
							: companionFeatures.voiceCallEnabled
								? `${capabilities.voiceCall.statusText} · 点击关闭`
								: "开启语音通话"
				}
				aria-label={
					companionFeatures.voiceCallEnabled || micActive ? "关闭语音通话" : "开启语音通话"
				}
				aria-pressed={micActive}
				className={`glass-orb relative flex items-center justify-center rounded-full disabled:cursor-not-allowed disabled:opacity-75 ${
					micActive
						? "pet-orb-call-active"
						: companionFeatures.voiceCallEnabled && capabilities.voiceCall.canUse
							? "pet-orb-call-ready"
							: "pet-orb-muted"
				}`}
			>
				{featureLocks.voiceCall.locked ? (
					<span
						aria-hidden="true"
						className={`h-3.5 w-3.5 animate-spin rounded-full border-2 border-t-transparent ${
							featureLocks.voiceCall.tone === "amber" ? "border-[#d98a26]" : "border-[#3e9e7a]"
						}`}
					/>
				) : (
					<svg
						width={orbIconSize}
						height={orbIconSize}
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="1.9"
						aria-hidden="true"
					>
						<rect x="9" y="3" width="6" height="11" rx="3" />
						<path d="M5 11a7 7 0 0 0 14 0M12 18v3" />
					</svg>
				)}
			</button>

			{/* 5. Pure Global Mute Orb (silences all pet audio without touching AI TTS engine / VRAM) */}
			<button
				type="button"
				tabIndex={controlsVisible ? 0 : -1}
				style={orbStyle}
				onClick={onToggleGlobalMute}
				title={globalMuted ? "已静音 · 点击恢复声音" : "一键静音（暂时安静）"}
				aria-label={globalMuted ? "取消全局静音" : "全局静音"}
				aria-pressed={globalMuted}
				className={`glass-orb relative flex items-center justify-center rounded-full ${
					globalMuted
						? "glass-orb-active"
						: companionFeatures.voiceSpeakEnabled || petVoiceCuesEnabled
							? "pet-orb-call-ready"
							: "pet-orb-muted"
				}`}
			>
				{globalMuted ? (
					<svg
						width={orbIconSize - 1}
						height={orbIconSize - 1}
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="1.9"
						aria-hidden="true"
					>
						<path d="M11 5 6 9H3v6h3l5 4V5Z" />
						<path d="m22 9-6 6M16 9l6 6" />
					</svg>
				) : (
					<svg
						width={orbIconSize - 1}
						height={orbIconSize - 1}
						viewBox="0 0 24 24"
						fill="none"
						stroke="currentColor"
						strokeWidth="1.9"
						aria-hidden="true"
					>
						<path d="M11 5 6 9H3v6h3l5 4V5Z" />
						<path d="M15.5 8.5a5 5 0 0 1 0 7" />
					</svg>
				)}
			</button>

			{/* 6. Pure Settings & Feature Switch Menu Orb */}
			<button
				type="button"
				tabIndex={controlsVisible ? 0 : -1}
				style={orbStyle}
				onClick={(e) => {
					const rect = e.currentTarget.getBoundingClientRect();
					const preferRight =
						chromeLayout.controlsSide === "left" || rect.left < PET_MENU_WIDTH + 20;
					onToggleContextMenu(rect, preferRight);
				}}
				title="设置与 AI 开关（也可右键点击角色）"
				aria-label="打开桌宠设置菜单"
				aria-expanded={contextMenuOpen}
				className={`glass-orb flex items-center justify-center rounded-full ${
					contextMenuOpen ? "glass-orb-active" : ""
				}`}
			>
				<svg
					width={orbIconSize}
					height={orbIconSize}
					viewBox="0 0 24 24"
					fill="none"
					stroke="currentColor"
					strokeWidth="1.85"
					strokeLinecap="round"
					strokeLinejoin="round"
					aria-hidden="true"
				>
					<circle cx="12" cy="12" r="3" />
					<path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.08a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.08a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1Z" />
				</svg>
			</button>

			{modelHubNode}
		</div>
	);
}
