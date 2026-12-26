import {
	MINIGAME_AI_CREATION_PROMPT,
	MINIGAME_LANDSCAPE_MAX_HEIGHT,
	MINIGAME_LANDSCAPE_MAX_WIDTH,
	MINIGAME_LANDSCAPE_MIN_HEIGHT,
	MINIGAME_LANDSCAPE_MIN_WIDTH,
	MINIGAME_PORTRAIT_MAX_HEIGHT,
	MINIGAME_PORTRAIT_MAX_WIDTH,
	MINIGAME_PORTRAIT_MIN_HEIGHT,
	MINIGAME_PORTRAIT_MIN_WIDTH,
} from "@muxiaokui/shared";
import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { getStudioColorMode, trapDialogTabKey } from "../StudioPickerModal";
import { ZineButton, ZineStamp, ZineTicket } from "../ZineUI";

export interface CreateMinigameGuideModalProps {
	open: boolean;
	downloadingTemplate: boolean;
	onDownloadTemplate: () => void;
	onClose: () => void;
}

export function CreateMinigameGuideModal({
	open,
	downloadingTemplate,
	onDownloadTemplate,
	onClose,
}: CreateMinigameGuideModalProps) {
	const dialogCardRef = useRef<HTMLDivElement | null>(null);
	const onCloseRef = useRef(onClose);
	onCloseRef.current = onClose;
	const [copied, setCopied] = useState(false);
	const copyTimerRef = useRef<number | null>(null);

	useEffect(() => {
		if (!open) {
			setCopied(false);
			if (copyTimerRef.current !== null) {
				window.clearTimeout(copyTimerRef.current);
				copyTimerRef.current = null;
			}
			return;
		}
		const prevFocused =
			document.activeElement instanceof HTMLElement ? document.activeElement : null;
		const prevOverflow = document.body.style.overflow;
		document.body.style.overflow = "hidden";
		window.requestAnimationFrame(() => {
			dialogCardRef.current?.focus();
		});
		const handleKeyDown = (ev: KeyboardEvent) => {
			if (ev.key === "Escape") {
				ev.preventDefault();
				onCloseRef.current();
				return;
			}
			trapDialogTabKey(ev, dialogCardRef.current);
		};
		window.addEventListener("keydown", handleKeyDown);
		return () => {
			document.body.style.overflow = prevOverflow;
			window.removeEventListener("keydown", handleKeyDown);
			if (copyTimerRef.current !== null) {
				window.clearTimeout(copyTimerRef.current);
				copyTimerRef.current = null;
			}
			prevFocused?.focus();
		};
	}, [open]);

	if (!open || typeof document === "undefined") {
		return null;
	}

	async function handleCopyPrompt() {
		let ok = false;
		try {
			await navigator.clipboard.writeText(MINIGAME_AI_CREATION_PROMPT);
			ok = true;
		} catch {
			const textarea = document.createElement("textarea");
			textarea.value = MINIGAME_AI_CREATION_PROMPT;
			textarea.style.position = "fixed";
			textarea.style.opacity = "0";
			document.body.appendChild(textarea);
			textarea.select();
			ok = document.execCommand("copy");
			textarea.remove();
		}
		if (ok) {
			setCopied(true);
			if (copyTimerRef.current !== null) {
				window.clearTimeout(copyTimerRef.current);
			}
			copyTimerRef.current = window.setTimeout(() => {
				copyTimerRef.current = null;
				setCopied(false);
			}, 2400);
		}
	}

	const colorMode = getStudioColorMode();

	return createPortal(
		<dialog
			open
			data-theme="zine"
			data-color-mode={colorMode}
			data-expressiveness="playful"
			aria-modal="true"
			aria-label="制作小游戏指南与模板"
			className="fixed inset-0 z-[110] m-0 flex h-full w-full max-h-none max-w-none items-center justify-center border-0 bg-black/50 p-4 text-inherit"
			onMouseDown={(ev) => {
				if (ev.target === ev.currentTarget) {
					onClose();
				}
			}}
		>
			<div
				ref={dialogCardRef}
				tabIndex={-1}
				className="zine-paper-card flex max-h-[86vh] w-full max-w-[780px] flex-col overflow-hidden text-xs outline-none [color-scheme:light]"
			>
				<div className="zine-dashed-bottom flex shrink-0 items-center justify-between gap-3 px-4 py-3">
					<div className="min-w-0">
						<div className="flex items-center gap-2">
							<h3 className="text-sm font-extrabold">制作小游戏 · 接入协议 v1 指南</h3>
							<ZineStamp label="L1 必选 + L2 可选" tone="primary" />
						</div>
						<p className="mt-0.5 text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
							纯静态离线 HTML5 / JS / Canvas 2D（无外网 fetch 与 WASM 依赖），打包 .zip 拖入即可接入
						</p>
					</div>
					<button
						type="button"
						aria-label="关闭制作指南"
						onClick={onClose}
						className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-current/20 text-sm font-bold opacity-75 hover:opacity-100"
					>
						×
					</button>
				</div>

				<div className="min-h-0 flex-1 space-y-4 overflow-y-auto p-4">
					<div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
						<div className="space-y-2 rounded-xl border border-current/18 bg-white/75 p-3">
							<div className="flex items-center justify-between gap-2">
								<span className="font-extrabold">1. 下载空白可运行模板</span>
								<ZineTicket label=".zip" />
							</div>
							<p
								className="text-[11px] leading-relaxed"
								style={{ color: "var(--zine-paper-fg-2)" }}
							>
								包含完整中文注释的 <code>game.json</code>、<code>index.html</code>、默认占位图与离线{" "}
								<code>pet-game-sdk.js</code>，下载后可直接改代码或重新导入验证。
							</p>
							<ZineButton
								variant="primary"
								size="sm"
								disabled={downloadingTemplate}
								onClick={onDownloadTemplate}
							>
								{downloadingTemplate ? "正在打包模板..." : "下载空白模板 (.zip)"}
							</ZineButton>
						</div>

						<div className="space-y-2 rounded-xl border border-current/18 bg-white/75 p-3">
							<div className="flex items-center justify-between gap-2">
								<span className="font-extrabold">2. 让 AI 帮你写合规小游戏</span>
								<ZineTicket label="标准 Prompt" />
							</div>
							<p
								className="text-[11px] leading-relaxed"
								style={{ color: "var(--zine-paper-fg-2)" }}
							>
								一键复制下方标准提示词发给任意 AI，写清楚你想做的玩法，AI 会按协议 v1 输出含{" "}
								<code>game.json</code> 与 SDK 埋点的静态页面。
							</p>
							<ZineButton variant="default" size="sm" onClick={() => void handleCopyPrompt()}>
								{copied ? "✓ 已复制标准提示词" : "一键复制 AI 造游戏提示词"}
							</ZineButton>
						</div>
					</div>

					<div className="space-y-2 rounded-xl border border-current/18 bg-white/75 p-3">
						<div className="font-extrabold">协议 v1 速查（仅 5 个 SDK 方法）</div>
						<div className="grid grid-cols-1 gap-2 text-[11px] sm:grid-cols-2">
							<div>
								<span className="font-mono font-bold">PetGame.ready()</span>
								<span className="ml-1.5 opacity-75">初始化完成，请求宿主下发配置</span>
							</div>
							<div>
								<span className="font-mono font-bold">PetGame.emit(eventKey, payload)</span>
								<span className="ml-1.5 opacity-75">上报自由定义的玩法事件触发桌宠陪玩反应</span>
							</div>
							<div>
								<span className="font-mono font-bold">PetGame.reportScore(score)</span>
								<span className="ml-1.5 opacity-75">持久化本地最高分与游玩次数</span>
							</div>
							<div>
								<span className="font-mono font-bold">PetGame.getAsset / getText</span>
								<span className="ml-1.5 opacity-75">读取 L2 玩家替换贴图与文案</span>
							</div>
						</div>
						<div
							className="space-y-1 rounded-lg px-2.5 py-1.5 text-[11px]"
							style={{
								background: "var(--color-warning-light)",
								color: "var(--color-warning-text)",
							}}
						>
							<div>
								<strong>固定画框上限：</strong>竖屏（portrait）宽 {MINIGAME_PORTRAIT_MIN_WIDTH}~
								{MINIGAME_PORTRAIT_MAX_WIDTH} × 高 {MINIGAME_PORTRAIT_MIN_HEIGHT}~
								{MINIGAME_PORTRAIT_MAX_HEIGHT}（高 ≥ 宽）；横屏（landscape）宽{" "}
								{MINIGAME_LANDSCAPE_MIN_WIDTH}~{MINIGAME_LANDSCAPE_MAX_WIDTH} × 高{" "}
								{MINIGAME_LANDSCAPE_MIN_HEIGHT}~{MINIGAME_LANDSCAPE_MAX_HEIGHT}（宽 ≥ 高）。
							</div>
							<div>
								<strong>命名与沙盒约束：</strong>包内全部目录与文件名仅允许小写字母 <code>a-z</code>
								、数字 <code>0-9</code>、<code>.</code>、<code>-</code>、<code>_</code>
								（禁中文/空格/大写/<code>.svg</code>/<code>.wasm</code>）；运行于{" "}
								<code>sandbox="allow-scripts"</code> 且 <code>connect-src 'none'</code>。
							</div>
						</div>
					</div>

					<div className="space-y-1.5">
						<div className="flex items-center justify-between">
							<span className="font-extrabold">AI 造游戏标准提示词预览</span>
							<button
								type="button"
								onClick={() => void handleCopyPrompt()}
								className="text-[11px] font-bold text-amber-700 hover:underline"
							>
								{copied ? "已复制 ✓" : "复制全文"}
							</button>
						</div>
						<pre className="max-h-56 overflow-auto rounded-xl border border-current/18 bg-black/5 p-3 font-mono text-[11px] leading-relaxed whitespace-pre-wrap">
							{MINIGAME_AI_CREATION_PROMPT}
						</pre>
					</div>
				</div>

				<div className="zine-dashed-top flex shrink-0 items-center justify-end gap-2 px-4 py-2.5">
					<ZineButton variant="default" size="sm" onClick={onClose}>
						关闭
					</ZineButton>
				</div>
			</div>
		</dialog>,
		document.body,
	);
}
