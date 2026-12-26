import { ApiClientError, StudioApiClient } from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ZineButton, ZineCard } from "../components/ZineUI";

type ConsoleState =
	| { kind: "loading" }
	| { kind: "starting"; message: string; startedAt: number }
	| { kind: "ready"; url: string }
	| { kind: "not_installed"; message: string }
	| { kind: "unavailable"; message: string; retryable: boolean; hostMismatch?: boolean };

const STARTING_RETRY_INTERVAL_MS = 2000;
const RETRY_INTERVAL_MS = 3000;

interface DSHConsolePageProps {
	visible: boolean;
	onOpenStatus: () => void;
}

/**
 * Embeds DSH's own web app. Conversations, character cards, memory, plugins, models and agent presets
 * are all managed there, so Studio does not re-implement any of them. The backend answers with the DSH
 * address and sets DSH's login cookie (HttpOnly) on that response, which authenticates the iframe.
 */
export function DSHConsolePage({ visible, onOpenStatus }: DSHConsolePageProps) {
	const api = useMemo(() => new StudioApiClient(), []);
	const [state, setState] = useState<ConsoleState>({ kind: "loading" });
	const [refreshing, setRefreshing] = useState(false);
	const [frameKey, setFrameKey] = useState(0);
	const [nowMs, setNowMs] = useState(() => Date.now());
	// Guards against slow/overlapping attempts overwriting newer state and cancels superseded requests.
	const attemptSeqRef = useRef(0);
	const abortRef = useRef<AbortController | null>(null);
	const retryTimerRef = useRef<number | null>(null);
	const visibleRef = useRef(visible);
	const stateKindRef = useRef<ConsoleState["kind"]>("loading");
	stateKindRef.current = state.kind;

	const clearRetryTimer = useCallback(() => {
		if (retryTimerRef.current !== null) {
			window.clearTimeout(retryTimerRef.current);
			retryTimerRef.current = null;
		}
	}, []);

	const fetchSession = useCallback(
		async (options?: { manual?: boolean }) => {
			clearRetryTimer();
			abortRef.current?.abort();
			const ctrl = new AbortController();
			abortRef.current = ctrl;
			const seq = ++attemptSeqRef.current;
			if (options?.manual) {
				setRefreshing(true);
			}
			const scheduleNext = (delayMs: number) => {
				if (!visibleRef.current || delayMs <= 0) {
					return;
				}
				clearRetryTimer();
				retryTimerRef.current = window.setTimeout(() => {
					retryTimerRef.current = null;
					void fetchSession();
				}, delayMs);
			};
			try {
				const session = await api.getDSHWebSession(ctrl.signal);
				if (!ctrl.signal.aborted && seq === attemptSeqRef.current) {
					stateKindRef.current = "ready";
					setState({ kind: "ready", url: session.url });
				}
			} catch (err) {
				if (err instanceof DOMException && err.name === "AbortError") {
					return;
				}
				if (!ctrl.signal.aborted && seq === attemptSeqRef.current) {
					const code = err instanceof ApiClientError ? err.code : "";
					const message = err instanceof Error ? err.message : "暂时连不上 DSH";
					if (code === "DSH_STARTING") {
						const now = Date.now();
						if (stateKindRef.current !== "starting") {
							setNowMs(now);
						}
						stateKindRef.current = "starting";
						setState((prev) => ({
							kind: "starting",
							message,
							startedAt: prev.kind === "starting" ? prev.startedAt : now,
						}));
						scheduleNext(STARTING_RETRY_INTERVAL_MS);
						return;
					}
					if (code === "DSH_NOT_INSTALLED") {
						stateKindRef.current = "not_installed";
						setState({ kind: "not_installed", message });
						scheduleNext(RETRY_INTERVAL_MS);
						return;
					}
					const isClientErr =
						err instanceof ApiClientError && err.status >= 400 && err.status < 500;
					const isTerminalNotReady = code === "DSH_NOT_READY";
					const retryable = !isClientErr && !isTerminalNotReady;
					stateKindRef.current = "unavailable";
					setState({
						kind: "unavailable",
						message,
						retryable,
						hostMismatch: code === "DSH_HOST_MISMATCH",
					});
					if (retryable) {
						scheduleNext(RETRY_INTERVAL_MS);
					}
				}
			} finally {
				if (seq === attemptSeqRef.current) {
					setRefreshing(false);
				}
			}
		},
		[api, clearRetryTimer],
	);

	// Pause background polling while tab is hidden; probe immediately when returning to the DSH tab unless already ready.
	useEffect(() => {
		visibleRef.current = visible;
		if (!visible) {
			clearRetryTimer();
			return;
		}
		if (stateKindRef.current !== "ready") {
			void fetchSession();
		}
	}, [visible, clearRetryTimer, fetchSession]);

	useEffect(() => {
		return () => {
			clearRetryTimer();
			attemptSeqRef.current += 1;
			abortRef.current?.abort();
		};
	}, [clearRetryTimer]);

	// Smoothly tick elapsed seconds only while DSH is cold-starting and visible so the user sees live progress.
	useEffect(() => {
		if (!visible || state.kind !== "starting") {
			return;
		}
		setNowMs(Date.now());
		const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
		return () => window.clearInterval(timer);
	}, [visible, state.kind]);

	const reloadIframe = useCallback(() => {
		stateKindRef.current = "loading";
		setState({ kind: "loading" });
		setFrameKey((n) => n + 1);
		void fetchSession({ manual: true });
	}, [fetchSession]);

	const recheck = useCallback(() => {
		void fetchSession({ manual: true });
	}, [fetchSession]);

	const openOnLoopbackIP = useCallback(() => {
		const target = new URL(window.location.href);
		target.hostname = "127.0.0.1";
		window.location.assign(target.toString());
	}, []);
	if (state.kind === "ready") {
		return (
			<div className="flex h-full flex-col">
				<div
					className="flex h-9 shrink-0 items-center justify-between gap-3 px-4 text-[11px] font-semibold"
					style={{ color: "var(--zine-desk-muted)" }}
				>
					<span>与桌宠共用同一个大脑：这里改的人设、记忆、模型、插件会立刻对桌宠生效</span>
					<ZineButton
						variant="chrome"
						size="sm"
						disabled={refreshing}
						onClick={reloadIframe}
						title="重新载入 DSH 界面"
					>
						重新载入
					</ZineButton>
				</div>
				<iframe
					key={frameKey}
					title="DSH 控制台"
					src={state.url}
					className="min-h-0 w-full flex-1 border-0"
					allow="clipboard-read; clipboard-write"
				/>
			</div>
		);
	}

	if (state.kind === "starting") {
		const elapsedSec = Math.max(0, Math.floor((nowMs - state.startedAt) / 1000));
		return (
			<div className="mx-auto flex h-full max-w-xl items-center p-6">
				<ZineCard
					title="DSH 正在加载中…"
					subtitle="正在载入大脑框架与记忆插件，首次冷启动约需 15～30 秒（热启动约 3 秒），就绪后会自动进入控制台"
				>
					<div className="space-y-4">
						<div
							className="flex items-center gap-2.5 text-xs"
							style={{ color: "var(--zine-paper-fg-2)" }}
						>
							<span
								className="inline-block h-3.5 w-3.5 shrink-0 animate-spin rounded-full border-2 border-current border-t-transparent"
								aria-hidden="true"
							/>
							<span>{state.message}</span>
							<span className="ml-auto tabular-nums opacity-75">已等待 {elapsedSec}s</span>
						</div>
						<div className="flex flex-wrap gap-2">
							<ZineButton size="sm" disabled={refreshing} onClick={recheck}>
								{refreshing ? "刷新中…" : "立即刷新"}
							</ZineButton>
						</div>
					</div>
				</ZineCard>
			</div>
		);
	}

	if (state.kind === "not_installed") {
		const trimmedMsg = state.message.trim();
		const showDetail = trimmedMsg.length > 0 && !trimmedMsg.includes("尚未安装 DSH 运行环境");
		return (
			<div className="mx-auto flex h-full max-w-xl items-center p-6">
				<ZineCard
					title="尚未安装 DSH 运行环境"
					subtitle="需先在「运行状态」一键补齐便携运行环境，安装完成后会自动启动"
				>
					<div className="space-y-4">
						{showDetail && (
							<p className="text-xs" style={{ color: "var(--zine-paper-fg-2)" }}>
								{trimmedMsg}
							</p>
						)}
						<div className="flex flex-wrap gap-2">
							<ZineButton variant="primary" size="sm" onClick={onOpenStatus}>
								去「运行状态」一键补齐环境
							</ZineButton>
							<ZineButton size="sm" disabled={refreshing} onClick={recheck}>
								{refreshing ? "检测中…" : "重新检测"}
							</ZineButton>
						</div>
					</div>
				</ZineCard>
			</div>
		);
	}

	return (
		<div className="mx-auto flex h-full max-w-xl items-center p-6">
			<ZineCard
				title={
					state.kind === "loading"
						? "正在连接 DSH 控制台…"
						: state.hostMismatch
							? "请改用 127.0.0.1 访问 Studio"
							: "DSH 暂时不可用"
				}
				subtitle={
					state.kind === "loading"
						? "正在确认大脑运行状态，请稍候"
						: state.hostMismatch
							? "浏览器 Cookie 仅在同一主机名下共享，当前地址与 DSH 回环地址不一致"
							: state.retryable
								? "正在自动重试连接，也可手动重试或前往「运行状态」查看"
								: "请查看下方原因后手动重试，或前往「运行状态」检查"
				}
			>
				{state.kind === "unavailable" && (
					<div className="space-y-4">
						<p className="text-xs" style={{ color: "var(--zine-paper-fg-2)" }}>
							{state.message}
						</p>
						<div className="flex flex-wrap gap-2">
							{state.hostMismatch ? (
								<ZineButton variant="primary" size="sm" onClick={openOnLoopbackIP}>
									改用 127.0.0.1 打开 Studio
								</ZineButton>
							) : (
								<ZineButton variant="primary" size="sm" disabled={refreshing} onClick={recheck}>
									{refreshing ? "重试中…" : "立即重试"}
								</ZineButton>
							)}
							<ZineButton size="sm" onClick={onOpenStatus}>
								去「运行状态」检查环境
							</ZineButton>
						</div>
					</div>
				)}
			</ZineCard>
		</div>
	);
}
