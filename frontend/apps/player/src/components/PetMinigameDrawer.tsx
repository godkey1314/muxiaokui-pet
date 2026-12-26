import {
	type MinigameView,
	buildMinigameControlMessage,
	buildMinigameInitMessage,
	buildMinigameOverrideMaps,
	parseMinigameInboundMessage,
} from "@muxiaokui/shared";
import { type RefObject, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { computePetMinigameDrawerLayout } from "../constants/petLayout.ts";

export interface PetMinigameDrawerProps {
	drawerRef?: RefObject<HTMLElement | null>;
	standalone?: boolean;
	x: number;
	y: number;
	width: number;
	maxHeight: number;
	game: MinigameView;
	globalMuted: boolean;
	onBackToTray: () => void;
	onToggleMute: () => void;
	onClose: () => void;
	onGameEvent: (game: MinigameView, eventKey: string, payload: Record<string, unknown>) => void;
	onReportScore: (game: MinigameView, score: number, meta: Record<string, unknown>) => void;
	onSaveState: (game: MinigameView, key: string, value: unknown) => void;
}

export function PetMinigameDrawer({
	drawerRef,
	standalone = false,
	x,
	y,
	width,
	maxHeight,
	game,
	globalMuted,
	onBackToTray,
	onToggleMute,
	onClose,
	onGameEvent,
	onReportScore,
	onSaveState,
}: PetMinigameDrawerProps) {
	const iframeRef = useRef<HTMLIFrameElement | null>(null);
	const [reloadNonce, setReloadNonce] = useState(0);
	const [readyFrameKey, setReadyFrameKey] = useState<string | null>(null);
	const [brokenCoverUrl, setBrokenCoverUrl] = useState<string | null>(null);

	const activeGameRef = useRef<MinigameView>(game);
	activeGameRef.current = game;
	const mutedRef = useRef(globalMuted);
	mutedRef.current = globalMuted;
	const onGameEventRef = useRef(onGameEvent);
	onGameEventRef.current = onGameEvent;
	const onReportScoreRef = useRef(onReportScore);
	onReportScoreRef.current = onReportScore;
	const onSaveStateRef = useRef(onSaveState);
	onSaveStateRef.current = onSaveState;
	const lastSentMutedRef = useRef<boolean | null>(null);
	const lastSentOverridesTagRef = useRef<string | null>(null);
	const lastSentHighScoreRef = useRef<number | null>(null);
	const initSentWindowRef = useRef<Window | null>(null);

	const allowedEventKeys = useMemo(() => new Set(game.events.map((e) => e.key)), [game.events]);
	const allowedEventKeysRef = useRef(allowedEventKeys);
	allowedEventKeysRef.current = allowedEventKeys;

	const frameKey = `${game.id}:${game.versionTag}:${reloadNonce}`;
	const frameKeyRef = useRef(frameKey);
	frameKeyRef.current = frameKey;
	const sdkReady = readyFrameKey === frameKey;

	useEffect(() => {
		void frameKey;
		setReadyFrameKey(null);
		initSentWindowRef.current = null;
		lastSentMutedRef.current = null;
		lastSentOverridesTagRef.current = null;
		lastSentHighScoreRef.current = null;
	}, [frameKey]);

	const postInit = useCallback(() => {
		const win = iframeRef.current?.contentWindow;
		const currentGame = activeGameRef.current;
		if (!win || initSentWindowRef.current === win) {
			return;
		}
		initSentWindowRef.current = win;
		const msg = buildMinigameInitMessage(currentGame, {
			theme: "cream",
			muted: mutedRef.current,
		});
		lastSentMutedRef.current = msg.muted;
		lastSentOverridesTagRef.current = currentGame.overrides.versionTag;
		lastSentHighScoreRef.current = currentGame.record.bestScore;
		win.postMessage(msg, "*");
	}, []);

	useEffect(() => {
		const handleMessage = (ev: MessageEvent) => {
			const targetWin = iframeRef.current?.contentWindow;
			const currentGame = activeGameRef.current;
			if (!targetWin || ev.source !== targetWin || ev.origin !== "null") {
				return;
			}
			const parsed = parseMinigameInboundMessage(ev.data, allowedEventKeysRef.current);
			if (!parsed) {
				return;
			}
			if (parsed.type === "ready") {
				setReadyFrameKey(frameKeyRef.current);
				postInit();
				return;
			}
			if (parsed.type === "event") {
				onGameEventRef.current(currentGame, parsed.eventKey, parsed.payload);
				return;
			}
			if (parsed.type === "report_score") {
				onReportScoreRef.current(currentGame, parsed.score, parsed.meta);
				return;
			}
			if (parsed.type === "state_set") {
				onSaveStateRef.current(currentGame, parsed.key, parsed.value);
			}
		};
		window.addEventListener("message", handleMessage);
		return () => {
			window.removeEventListener("message", handleMessage);
			lastSentMutedRef.current = null;
			lastSentOverridesTagRef.current = null;
			lastSentHighScoreRef.current = null;
			initSentWindowRef.current = null;
		};
	}, [postInit]);

	// Keep sandboxed game audio synced strictly when globalMuted changes after init.
	useEffect(() => {
		const win = iframeRef.current?.contentWindow;
		if (!win || !sdkReady || lastSentMutedRef.current === globalMuted) {
			return;
		}
		lastSentMutedRef.current = globalMuted;
		win.postMessage(buildMinigameControlMessage("set_muted", { muted: globalMuted }), "*");
	}, [globalMuted, sdkReady]);

	// Hot-push L2 overrides strictly when overridesVTag changes after init.
	const overridesVTag = game.overrides.versionTag;
	useEffect(() => {
		const win = iframeRef.current?.contentWindow;
		const currentGame = activeGameRef.current;
		if (
			!win ||
			!sdkReady ||
			overridesVTag.length === 0 ||
			lastSentOverridesTagRef.current === overridesVTag
		) {
			return;
		}
		lastSentOverridesTagRef.current = overridesVTag;
		const { assets, texts } = buildMinigameOverrideMaps(currentGame);
		win.postMessage(
			buildMinigameControlMessage("reload_overrides", {
				highScore: currentGame.record.bestScore,
				assets,
				texts,
			}),
			"*",
		);
	}, [overridesVTag, sdkReady]);

	// Sync highScore via lightweight sync_score without triggering mid-game texture reloads.
	const bestScore = game.record.bestScore;
	useEffect(() => {
		const win = iframeRef.current?.contentWindow;
		if (!win || !sdkReady || lastSentHighScoreRef.current === bestScore) {
			return;
		}
		lastSentHighScoreRef.current = bestScore;
		win.postMessage(buildMinigameControlMessage("sync_score", { highScore: bestScore }), "*");
	}, [bestScore, sdkReady]);

	function handleRestart() {
		const win = iframeRef.current?.contentWindow;
		if (win && sdkReady) {
			win.postMessage(buildMinigameControlMessage("restart"), "*");
			return;
		}
		setReloadNonce((n) => n + 1);
	}

	const { showControlsHint, frameBox, effectiveDrawerWidth } = computePetMinigameDrawerLayout(
		game.frame,
		game.controls.length > 0,
		width,
		maxHeight,
	);
	const centeredX = x + Math.round((width - effectiveDrawerWidth) * 0.5);
	const headerCoverUrl = game.coverUrl && brokenCoverUrl !== game.coverUrl ? game.coverUrl : null;

	return (
		<section
			ref={drawerRef}
			aria-label={`小游戏：${game.name}`}
			data-testid="pet-minigame-drawer"
			style={
				standalone
					? {
							width: `${effectiveDrawerWidth}px`,
							maxHeight: `${maxHeight}px`,
						}
					: {
							left: `${centeredX}px`,
							top: `${y}px`,
							width: `${effectiveDrawerWidth}px`,
							maxHeight: `${maxHeight}px`,
						}
			}
			className={
				standalone
					? "pet-menu pet-cream-scroll relative flex flex-col overflow-hidden rounded-[22px] p-2.5 text-xs text-[#3e291c] [color-scheme:light]"
					: "pet-menu pet-cream-scroll fixed z-40 flex flex-col overflow-hidden rounded-[22px] p-2.5 text-xs text-[#3e291c] [color-scheme:light]"
			}
		>
			{/* Top Bar */}
			<div className="mb-2 flex h-6 shrink-0 items-center justify-between gap-2 px-1 leading-none">
				<div className="flex min-w-0 items-center gap-1.5">
					<button
						type="button"
						onClick={onBackToTray}
						className="shrink-0 rounded-full border border-[#5a3e2b]/25 bg-[#fffdf8] px-2 py-0.5 text-[10px] font-bold text-[#5a3e2b] transition hover:border-[#e9a93b] hover:bg-[#fff0c4]"
					>
						← 换游戏
					</button>
					{headerCoverUrl ? (
						<img
							src={headerCoverUrl}
							alt=""
							draggable={false}
							onError={() => setBrokenCoverUrl(headerCoverUrl)}
							className="h-4 w-4 shrink-0 rounded object-contain"
						/>
					) : (
						<span aria-hidden="true" className="text-[13px]">
							🎮
						</span>
					)}
					<span className="truncate text-[12px] font-bold tracking-wide text-[#3e291c]">
						{game.name}
					</span>
					<span className="shrink-0 rounded-full bg-[#fff0c4] px-1.5 py-0.5 font-mono text-[10px] font-bold text-[#7a4b0b]">
						🏆 {game.record.bestScore}
					</span>
				</div>

				<div className="flex shrink-0 items-center gap-1">
					<button
						type="button"
						onClick={handleRestart}
						title="重新开始本局"
						className="rounded-full border border-[#5a3e2b]/22 bg-[#fffdf8] px-2 py-0.5 text-[10px] font-bold text-[#5a3e2b] transition hover:border-[#e9a93b] hover:bg-[#fff0c4]"
					>
						重开
					</button>
					<button
						type="button"
						onClick={onToggleMute}
						title={globalMuted ? "已静音 · 点击恢复声音" : "一键静音"}
						aria-pressed={globalMuted}
						className={`rounded-full border px-2 py-0.5 text-[10px] font-bold transition ${
							globalMuted
								? "border-[#c84b3e]/50 bg-[#ffe4e1] text-[#9c2b21]"
								: "border-[#5a3e2b]/22 bg-[#fffdf8] text-[#5a3e2b] hover:border-[#e9a93b]"
						}`}
					>
						{globalMuted ? "🔇" : "🔊"}
					</button>
					<button
						type="button"
						aria-label="关闭小游戏"
						onClick={onClose}
						className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-[13px] font-bold text-[#7b5d47] transition hover:bg-[#5a3e2b]/12 hover:text-[#3e291c]"
					>
						×
					</button>
				</div>
			</div>

			{/* Sandboxed Play Frame */}
			<div className="flex min-h-0 flex-1 flex-col items-center gap-1.5">
				<div
					className="relative box-content shrink-0 overflow-hidden rounded-2xl border-2 border-[#5a3e2b]/70 bg-[#fffdf8] shadow-inner"
					style={{
						width: `${frameBox.width}px`,
						height: `${frameBox.height}px`,
					}}
				>
					<iframe
						ref={iframeRef}
						key={frameKey}
						src={game.entryUrl}
						title={`桌宠小游戏：${game.name}`}
						sandbox="allow-scripts"
						referrerPolicy="no-referrer"
						onLoad={() => {
							postInit();
						}}
						className="h-full w-full border-0 bg-transparent"
					/>
				</div>

				{showControlsHint && game.controls.length > 0 && (
					<div className="flex h-6 w-full shrink-0 items-center justify-center rounded-xl bg-[#fff6df] px-2.5 text-center text-[10px] font-semibold leading-none text-[#7b5d47]">
						<span className="truncate">{game.controls[0]}</span>
					</div>
				)}
			</div>
		</section>
	);
}
