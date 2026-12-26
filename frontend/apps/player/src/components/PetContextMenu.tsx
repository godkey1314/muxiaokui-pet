import type {
	CompanionCapabilitiesSnapshot,
	CompanionFeatureFlags,
	CompanionFeatureLocks,
} from "@muxiaokui/shared";
import type { KeyboardEvent, RefObject } from "react";
import { postPetBridgeMessage } from "../bridge/desktopBridge.ts";
import { ToggleSwitch } from "./ToggleSwitch.tsx";

export interface PetContextMenuProps {
	menuRef?: RefObject<HTMLElement | null>;
	standalone?: boolean;
	isPetShell: boolean;
	pos: { x: number; y: number; width: number };
	companionFeatures: CompanionFeatureFlags;
	globalMuted: boolean;
	topmost: boolean;
	edgeSnapEnabled: boolean;
	edgePeekEnabled: boolean;
	fullscreenFadeEnabled: boolean;
	clickThroughLocked: boolean;
	capabilities: CompanionCapabilitiesSnapshot;
	featureLocks: CompanionFeatureLocks;
	isSpeakingOrBusy: boolean;
	onClose: () => void;
	onKeyDown?: (e: KeyboardEvent<HTMLElement>) => void;
	onToggleAiChat: (nextEnabled: boolean) => void;
	onToggleVoiceSpeak: (nextEnabled: boolean) => void;
	onToggleVoiceCall: (nextEnabled: boolean) => void;
	onInterruptChat: () => void;
	onChangeTopmost: (next: boolean) => void;
	onChangeEdgeSnap: (next: boolean) => void;
	onChangeEdgePeek: (next: boolean) => void;
	onChangeFullscreenFade: (next: boolean) => void;
	onChangeClickThroughLock: (next: boolean) => void;
}

export function PetContextMenu({
	menuRef,
	standalone = false,
	isPetShell,
	pos,
	companionFeatures,
	globalMuted,
	topmost,
	edgeSnapEnabled,
	edgePeekEnabled,
	fullscreenFadeEnabled,
	clickThroughLocked,
	capabilities,
	featureLocks,
	isSpeakingOrBusy,
	onClose,
	onKeyDown,
	onToggleAiChat,
	onToggleVoiceSpeak,
	onToggleVoiceCall,
	onInterruptChat,
	onChangeTopmost,
	onChangeEdgeSnap,
	onChangeEdgePeek,
	onChangeFullscreenFade,
	onChangeClickThroughLock,
}: PetContextMenuProps) {
	return (
		<section
			ref={menuRef}
			aria-label="桌宠设置面板"
			tabIndex={-1}
			onKeyDown={onKeyDown}
			data-testid="pet-context-menu"
			style={
				standalone
					? { width: `${pos.width}px` }
					: {
							left: `${pos.x}px`,
							top: `${pos.y}px`,
							width: `${pos.width}px`,
						}
			}
			className={
				standalone
					? "pet-menu pet-cream-scroll relative max-h-[540px] overflow-y-auto rounded-[22px] p-2.5 text-xs text-[#3e291c] [color-scheme:light]"
					: "pet-menu pet-cream-scroll fixed z-40 max-h-[calc(100vh-20px)] overflow-y-auto rounded-[22px] p-2.5 text-xs text-[#3e291c] [color-scheme:light]"
			}
		>
			<div className="px-2 pb-1 pt-0.5 text-[10px] font-bold tracking-wider text-[#7b5d47]">
				聊天与语音
			</div>
			<div className="space-y-1">
				<div className="flex items-center justify-between gap-2 rounded-xl px-2.5 py-1.5 transition hover:bg-[#5a3e2b]/8">
					<div className="min-w-0">
						<div id="menu-switch-ai" className="text-[12px] font-semibold text-[#3e291c]">
							AI 对话
						</div>
						<div className="truncate text-[10px] text-[#7b5d47]">
							{capabilities.aiChat.statusText}
						</div>
					</div>
					<ToggleSwitch
						checked={companionFeatures.aiChatEnabled}
						disabled={featureLocks.aiChat.locked}
						pendingLabel={featureLocks.aiChat.pendingLabel}
						pendingTone={featureLocks.aiChat.tone}
						tone="cream"
						ariaLabelledBy="menu-switch-ai"
						title={featureLocks.aiChat.reason ?? undefined}
						onChange={onToggleAiChat}
					/>
				</div>

				<div className="flex items-center justify-between gap-2 rounded-xl px-2.5 py-1.5 transition hover:bg-[#5a3e2b]/8">
					<div className="min-w-0">
						<div id="menu-switch-speak" className="text-[12px] font-semibold text-[#3e291c]">
							对话语音播报
						</div>
						<div className="truncate text-[10px] text-[#7b5d47]">
							{companionFeatures.voiceSpeakEnabled && capabilities.voiceSpeak.canUse && globalMuted
								? "已就绪 · 当前处于静音"
								: capabilities.voiceSpeak.statusText}
						</div>
					</div>
					<ToggleSwitch
						checked={companionFeatures.voiceSpeakEnabled}
						disabled={featureLocks.voiceSpeak.locked}
						pendingLabel={featureLocks.voiceSpeak.pendingLabel}
						pendingTone={featureLocks.voiceSpeak.tone}
						tone="cream"
						ariaLabelledBy="menu-switch-speak"
						title={featureLocks.voiceSpeak.reason ?? undefined}
						onChange={onToggleVoiceSpeak}
					/>
				</div>

				<div className="flex items-center justify-between gap-2 rounded-xl px-2.5 py-1.5 transition hover:bg-[#5a3e2b]/8">
					<div className="min-w-0">
						<div id="menu-switch-call" className="text-[12px] font-semibold text-[#3e291c]">
							语音通话
						</div>
						<div className="truncate text-[10px] text-[#7b5d47]">
							{capabilities.voiceCall.statusText}
						</div>
					</div>
					<ToggleSwitch
						checked={companionFeatures.voiceCallEnabled}
						disabled={featureLocks.voiceCall.locked}
						pendingLabel={featureLocks.voiceCall.pendingLabel}
						pendingTone={featureLocks.voiceCall.tone}
						tone="cream"
						ariaLabelledBy="menu-switch-call"
						title={featureLocks.voiceCall.reason ?? undefined}
						onChange={onToggleVoiceCall}
					/>
				</div>
			</div>

			{isSpeakingOrBusy && (
				<button
					type="button"
					onClick={() => {
						onClose();
						onInterruptChat();
					}}
					className="flex w-full items-center justify-between rounded-xl px-2.5 py-1.5 text-left font-semibold text-[#b93025] transition hover:bg-[#d94b3e]/12"
				>
					<span>打断当前播报</span>
				</button>
			)}
			{isPetShell && (
				<>
					<div className="my-1.5 border-t border-[#5a3e2b]/18" />
					<div className="px-2 pb-1 pt-0.5 text-[10px] font-bold tracking-wider text-[#7b5d47]">
						窗口与系统设置
					</div>
					<div className="flex items-center justify-between gap-2 rounded-xl px-2.5 py-1.5 transition hover:bg-[#5a3e2b]/8">
						<span id="menu-switch-topmost" className="text-[12px] font-medium text-[#3e291c]">
							保持窗口置顶
						</span>
						<ToggleSwitch
							checked={topmost}
							tone="cream"
							ariaLabelledBy="menu-switch-topmost"
							onChange={onChangeTopmost}
						/>
					</div>
					<div className="flex items-center justify-between gap-2 rounded-xl px-2.5 py-1.5 transition hover:bg-[#5a3e2b]/8">
						<span id="menu-switch-edge-snap" className="text-[12px] font-medium text-[#3e291c]">
							任务栏自动吸附
						</span>
						<ToggleSwitch
							checked={edgeSnapEnabled}
							tone="cream"
							ariaLabelledBy="menu-switch-edge-snap"
							onChange={onChangeEdgeSnap}
						/>
					</div>
					<div className="flex items-center justify-between gap-2 rounded-xl px-2.5 py-1.5 transition hover:bg-[#5a3e2b]/8">
						<span id="menu-switch-edge-peek" className="text-[12px] font-medium text-[#3e291c]">
							贴边侧头偷看
						</span>
						<ToggleSwitch
							checked={edgePeekEnabled}
							tone="cream"
							ariaLabelledBy="menu-switch-edge-peek"
							onChange={onChangeEdgePeek}
						/>
					</div>
					<div className="flex items-center justify-between gap-2 rounded-xl px-2.5 py-1.5 transition hover:bg-[#5a3e2b]/8">
						<div className="min-w-0">
							<div
								id="menu-switch-fullscreen-fade"
								className="text-[12px] font-medium text-[#3e291c]"
							>
								全屏自动变淡
							</div>
							<div className="truncate text-[10px] text-[#7b5d47]">
								游戏或全屏看片时淡化不挡视线
							</div>
						</div>
						<ToggleSwitch
							checked={fullscreenFadeEnabled}
							tone="cream"
							ariaLabelledBy="menu-switch-fullscreen-fade"
							onChange={onChangeFullscreenFade}
						/>
					</div>
					<div className="flex items-center justify-between gap-2 rounded-xl px-2.5 py-1.5 transition hover:bg-[#5a3e2b]/8">
						<div className="min-w-0">
							<div
								id="menu-switch-click-through"
								className="text-[12px] font-medium text-[#3e291c]"
							>
								鼠标穿透模式
							</div>
							<div className="truncate text-[10px] text-[#7b5d47]">
								按住右 Ctrl 可临时交互或关闭
							</div>
						</div>
						<ToggleSwitch
							checked={clickThroughLocked}
							tone="cream"
							ariaLabelledBy="menu-switch-click-through"
							onChange={onChangeClickThroughLock}
						/>
					</div>
					<div className="my-1.5 border-t border-[#5a3e2b]/18" />
					<button
						type="button"
						onClick={() => {
							onClose();
							postPetBridgeMessage({ type: "pet-open-logs" });
						}}
						className="flex w-full items-center justify-between rounded-xl px-2.5 py-1.5 text-left font-medium text-[#3e291c] transition hover:bg-[#5a3e2b]/8"
					>
						<span>打开排障日志目录</span>
					</button>
					<button
						type="button"
						onClick={() => {
							onClose();
							postPetBridgeMessage({ type: "pet-quit" });
						}}
						className="flex w-full items-center justify-between rounded-xl px-2.5 py-1.5 text-left font-semibold text-[#b93025] transition hover:bg-[#d94b3e]/14"
					>
						<span>退出桌宠</span>
					</button>
				</>
			)}
		</section>
	);
}
