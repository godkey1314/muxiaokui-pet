import {
	MINIGAME_LANDSCAPE_MAX_HEIGHT,
	MINIGAME_LANDSCAPE_MAX_WIDTH,
	MINIGAME_PORTRAIT_MAX_HEIGHT,
	MINIGAME_PORTRAIT_MAX_WIDTH,
	type MinigameControlAction,
	type MinigameView,
	buildMinigameControlMessage,
	buildMinigameInitMessage,
	buildMinigameOverrideMaps,
	computeMinigameFrameBox,
	parseMinigameInboundDiagnostic,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

export {
	CreateMinigameGuideModal,
	type CreateMinigameGuideModalProps,
} from "./CreateMinigameGuideModal";

export interface MinigameControlSignal {
	action: MinigameControlAction;
	seq: number;
}

export interface MinigameSandboxFrameProps {
	game: MinigameView;
	muted: boolean;
	reloadNonce: number;
	controlSignal?: MinigameControlSignal | null;
	theme?: string;
	maxWidth?: number;
	maxHeight?: number;
	onReady?: () => void;
	onEvent: (eventKey: string, payload: Record<string, unknown>) => void;
	onUndeclaredEvent?: (eventKey: string, payload: Record<string, unknown>) => void;
	onReportScore: (score: number, meta: Record<string, unknown>) => void;
	onSaveState?: (gameId: string, key: string, value: unknown) => void;
}

export function MinigameSandboxFrame({
	game,
	muted,
	reloadNonce,
	controlSignal = null,
	theme = "cream",
	maxWidth,
	maxHeight,
	onReady,
	onEvent,
	onUndeclaredEvent,
	onReportScore,
	onSaveState,
}: MinigameSandboxFrameProps) {
	const iframeRef = useRef<HTMLIFrameElement | null>(null);
	const [readyFrameKey, setReadyFrameKey] = useState<string | null>(null);

	const gameRef = useRef(game);
	gameRef.current = game;
	const mutedRef = useRef(muted);
	mutedRef.current = muted;
	const themeRef = useRef(theme);
	themeRef.current = theme;
	const onReadyRef = useRef(onReady);
	onReadyRef.current = onReady;
	const onEventRef = useRef(onEvent);
	onEventRef.current = onEvent;
	const onUndeclaredEventRef = useRef(onUndeclaredEvent);
	onUndeclaredEventRef.current = onUndeclaredEvent;
	const onReportScoreRef = useRef(onReportScore);
	onReportScoreRef.current = onReportScore;
	const onSaveStateRef = useRef(onSaveState);
	useEffect(() => {
		onSaveStateRef.current = onSaveState;
	}, [onSaveState]);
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

	const postInitToIframe = useCallback(() => {
		const win = iframeRef.current?.contentWindow;
		if (!win || initSentWindowRef.current === win) {
			return;
		}
		initSentWindowRef.current = win;
		const currentGame = gameRef.current;
		const msg = buildMinigameInitMessage(currentGame, {
			theme: themeRef.current,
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
			if (!targetWin || ev.source !== targetWin || ev.origin !== "null") {
				return;
			}
			const diag = parseMinigameInboundDiagnostic(ev.data, allowedEventKeysRef.current);
			if (!diag) {
				return;
			}
			if (diag.kind === "undeclared_event") {
				onUndeclaredEventRef.current?.(diag.eventKey, diag.payload);
				return;
			}
			const parsed = diag.message;
			if (parsed.type === "ready") {
				setReadyFrameKey(frameKeyRef.current);
				postInitToIframe();
				onReadyRef.current?.();
				return;
			}
			if (parsed.type === "event") {
				onEventRef.current(parsed.eventKey, parsed.payload);
				return;
			}
			if (parsed.type === "report_score") {
				onReportScoreRef.current(parsed.score, parsed.meta);
				return;
			}
			if (parsed.type === "state_set") {
				onSaveStateRef.current?.(gameRef.current.id, parsed.key, parsed.value);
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
	}, [postInitToIframe]);

	useEffect(() => {
		const win = iframeRef.current?.contentWindow;
		if (!win || !sdkReady || lastSentMutedRef.current === muted) {
			return;
		}
		lastSentMutedRef.current = muted;
		win.postMessage(buildMinigameControlMessage("set_muted", { muted }), "*");
	}, [muted, sdkReady]);

	const overridesVersionTag = game.overrides.versionTag;
	useEffect(() => {
		const win = iframeRef.current?.contentWindow;
		if (
			!win ||
			!sdkReady ||
			overridesVersionTag.length === 0 ||
			lastSentOverridesTagRef.current === overridesVersionTag
		) {
			return;
		}
		lastSentOverridesTagRef.current = overridesVersionTag;
		const { assets, texts } = buildMinigameOverrideMaps(gameRef.current);
		win.postMessage(
			buildMinigameControlMessage("reload_overrides", {
				highScore: gameRef.current.record.bestScore,
				assets,
				texts,
			}),
			"*",
		);
	}, [overridesVersionTag, sdkReady]);

	const bestScore = game.record.bestScore;
	useEffect(() => {
		const win = iframeRef.current?.contentWindow;
		if (!win || !sdkReady || lastSentHighScoreRef.current === bestScore) {
			return;
		}
		lastSentHighScoreRef.current = bestScore;
		win.postMessage(buildMinigameControlMessage("sync_score", { highScore: bestScore }), "*");
	}, [bestScore, sdkReady]);

	useEffect(() => {
		if (!controlSignal) return;
		const win = iframeRef.current?.contentWindow;
		if (!win) return;
		win.postMessage(buildMinigameControlMessage(controlSignal.action), "*");
	}, [controlSignal]);

	const boundW =
		maxWidth ??
		(game.frame.orientation === "landscape"
			? MINIGAME_LANDSCAPE_MAX_WIDTH
			: MINIGAME_PORTRAIT_MAX_WIDTH);
	const boundH =
		maxHeight ??
		(game.frame.orientation === "landscape"
			? MINIGAME_LANDSCAPE_MAX_HEIGHT
			: MINIGAME_PORTRAIT_MAX_HEIGHT);
	const box = computeMinigameFrameBox(game.frame, boundW, boundH);

	return (
		<div
			className="relative flex shrink-0 items-center justify-center rounded-xl border border-dashed p-2.5"
			style={{
				borderColor: "color-mix(in srgb, var(--zine-ink-border), transparent 65%)",
				background:
					"radial-gradient(circle at 1px 1px, rgba(90, 62, 43, 0.14) 1px, transparent 0) 0 0 / 16px 16px, color-mix(in srgb, var(--color-cream-150), var(--theme-field-bg) 55%)",
			}}
		>
			<div
				className="relative box-content shrink-0 overflow-hidden rounded-2xl border-2 bg-[#fffdf8] shadow-md"
				style={{
					width: `${box.width}px`,
					height: `${box.height}px`,
					borderColor: "var(--zine-ink-border)",
				}}
			>
				<iframe
					ref={iframeRef}
					key={frameKey}
					src={game.entryUrl}
					title={`小游戏试玩：${game.name}`}
					sandbox="allow-scripts"
					referrerPolicy="no-referrer"
					onLoad={() => {
						postInitToIframe();
					}}
					className="h-full w-full border-0 bg-transparent"
				/>
			</div>

			<div className="pointer-events-none absolute right-2 bottom-2 flex items-center gap-1.5">
				<span
					className="rounded-md px-1.5 py-0.5 font-mono text-[10px] font-bold"
					style={{
						background: sdkReady ? "var(--color-success-light)" : "var(--color-cream-200)",
						color: sdkReady ? "var(--color-success-text)" : "var(--zine-paper-fg-2)",
					}}
				>
					{sdkReady ? "SDK 已连接" : "沙盒就绪"}
				</span>
			</div>
		</div>
	);
}
