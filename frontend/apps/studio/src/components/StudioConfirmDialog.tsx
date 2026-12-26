import {
	type ReactNode,
	createContext,
	useCallback,
	useContext,
	useEffect,
	useId,
	useRef,
	useState,
} from "react";
import { createPortal } from "react-dom";
import { getStudioColorMode, trapDialogTabKey } from "./StudioPickerModal";
import { ZineButton } from "./ZineUI";

export type StudioConfirmTone = "default" | "warning" | "danger";

export interface StudioConfirmOptions {
	title?: string;
	message: string;
	confirmLabel?: string;
	cancelLabel?: string;
	tone?: StudioConfirmTone;
}

export type StudioConfirmFn = (input: string | StudioConfirmOptions) => Promise<boolean>;

interface NormalizedConfirmRequest {
	id: number;
	ownerId: number;
	title: string;
	message: string;
	confirmLabel: string;
	cancelLabel: string;
	tone: StudioConfirmTone;
	resolve: (confirmed: boolean) => void;
}

interface StudioConfirmContextValue {
	enqueue: (ownerId: number, input: string | StudioConfirmOptions) => Promise<boolean>;
	cancelOwner: (ownerId: number) => void;
	allocateOwnerId: () => number;
}

const StudioConfirmContext = createContext<StudioConfirmContextValue | null>(null);

function normalizeConfirmInput(
	input: string | StudioConfirmOptions,
	id: number,
	ownerId: number,
	resolve: (confirmed: boolean) => void,
): NormalizedConfirmRequest {
	if (typeof input === "string") {
		return {
			id,
			ownerId,
			title: "请确认操作",
			message: input,
			confirmLabel: "确定",
			cancelLabel: "取消",
			tone: "warning",
			resolve,
		};
	}
	const tone: StudioConfirmTone = input.tone ?? "warning";
	return {
		id,
		ownerId,
		title: input.title?.trim() || (tone === "danger" ? "请确认危险操作" : "请确认操作"),
		message: input.message,
		confirmLabel: input.confirmLabel?.trim() || (tone === "danger" ? "确认删除" : "确定"),
		cancelLabel: input.cancelLabel?.trim() || "取消",
		tone,
		resolve,
	};
}

export function StudioConfirmProvider({ children }: { children: ReactNode }) {
	const [queue, setQueue] = useState<NormalizedConfirmRequest[]>([]);
	const queueRef = useRef<NormalizedConfirmRequest[]>([]);
	const nextIdRef = useRef(1);
	const nextOwnerIdRef = useRef(1);
	const dialogCardRef = useRef<HTMLDivElement | null>(null);
	const cancelButtonWrapRef = useRef<HTMLDivElement | null>(null);
	const titleId = useId();
	const descId = useId();

	const activeRequest = queue[0] ?? null;

	const settleActive = useCallback((confirmed: boolean) => {
		const head = queueRef.current[0];
		if (!head) {
			return;
		}
		const rest = queueRef.current.slice(1);
		queueRef.current = rest;
		setQueue(rest);
		head.resolve(confirmed);
	}, []);

	const allocateOwnerId = useCallback(() => nextOwnerIdRef.current++, []);

	const cancelOwner = useCallback((ownerId: number) => {
		const current = queueRef.current;
		if (!current.some((item) => item.ownerId === ownerId)) {
			return;
		}
		const removed: NormalizedConfirmRequest[] = [];
		const kept: NormalizedConfirmRequest[] = [];
		for (const item of current) {
			if (item.ownerId === ownerId) {
				removed.push(item);
			} else {
				kept.push(item);
			}
		}
		queueRef.current = kept;
		setQueue(kept);
		for (const req of removed) {
			req.resolve(false);
		}
	}, []);

	const enqueue = useCallback((ownerId: number, input: string | StudioConfirmOptions) => {
		return new Promise<boolean>((resolve) => {
			const id = nextIdRef.current++;
			const entry = normalizeConfirmInput(input, id, ownerId, resolve);
			// Single-flight per calling component + deduplicate identical pending prompts so overlays never stack.
			if (
				queueRef.current.some(
					(item) =>
						item.ownerId === ownerId ||
						(item.title === entry.title && item.message === entry.message),
				)
			) {
				resolve(false);
				return;
			}
			const nextQueue = [...queueRef.current, entry];
			queueRef.current = nextQueue;
			setQueue(nextQueue);
		});
	}, []);

	const contextValueRef = useRef<StudioConfirmContextValue | null>(null);
	if (contextValueRef.current === null) {
		contextValueRef.current = { enqueue, cancelOwner, allocateOwnerId };
	} else {
		contextValueRef.current.enqueue = enqueue;
		contextValueRef.current.cancelOwner = cancelOwner;
		contextValueRef.current.allocateOwnerId = allocateOwnerId;
	}

	// Resolve any pending confirmations as false if provider unmounts.
	useEffect(() => {
		return () => {
			const pending = queueRef.current;
			queueRef.current = [];
			for (const req of pending) {
				req.resolve(false);
			}
		};
	}, []);

	const activeRequestId = activeRequest?.id ?? null;

	// Lock body scroll, trap Tab focus, intercept Escape in capture phase, and restore focus on close.
	useEffect(() => {
		if (activeRequestId === null) {
			return;
		}
		const prevFocused =
			document.activeElement instanceof HTMLElement ? document.activeElement : null;
		const prevOverflow = document.body.style.overflow;
		document.body.style.overflow = "hidden";

		const focusSafeButton = () => {
			const cancelBtn = cancelButtonWrapRef.current?.querySelector<HTMLButtonElement>("button");
			if (cancelBtn) {
				cancelBtn.focus();
			} else {
				dialogCardRef.current?.focus();
			}
		};
		focusSafeButton();

		const handleKeyDown = (ev: KeyboardEvent) => {
			if (ev.key === "Escape") {
				ev.preventDefault();
				ev.stopImmediatePropagation();
				settleActive(false);
				return;
			}
			if (ev.key === "Tab") {
				trapDialogTabKey(ev, dialogCardRef.current);
				ev.stopImmediatePropagation();
				return;
			}
			if (
				ev.key === "ArrowLeft" ||
				ev.key === "ArrowRight" ||
				ev.key === "ArrowUp" ||
				ev.key === "ArrowDown"
			) {
				ev.stopImmediatePropagation();
			}
		};
		window.addEventListener("keydown", handleKeyDown, true);
		return () => {
			document.body.style.overflow = prevOverflow;
			window.removeEventListener("keydown", handleKeyDown, true);
			if (prevFocused?.isConnected) {
				prevFocused.focus();
			}
		};
	}, [activeRequestId, settleActive]);

	const colorMode = getStudioColorMode();

	const toneBadgeStyle =
		activeRequest?.tone === "danger"
			? {
					background: "var(--color-danger-light)",
					color: "var(--color-danger-text)",
					border: "1px solid var(--color-danger)",
				}
			: activeRequest?.tone === "warning"
				? {
						background: "var(--color-warning-light)",
						color: "var(--color-warning-text)",
						border: "1px solid var(--color-amber-400)",
					}
				: {
						background: "var(--color-primary-light)",
						color: "var(--color-primary)",
						border: "1px solid var(--color-periwinkle-500)",
					};

	return (
		<StudioConfirmContext.Provider value={contextValueRef.current}>
			{children}
			{activeRequest &&
				typeof document !== "undefined" &&
				createPortal(
					<dialog
						open
						role="alertdialog"
						data-theme="zine"
						data-color-mode={colorMode}
						data-expressiveness="playful"
						aria-modal="true"
						aria-labelledby={titleId}
						aria-describedby={descId}
						className="fixed inset-0 z-[200] m-0 flex h-full w-full max-h-none max-w-none items-center justify-center border-0 bg-black/45 p-4 text-inherit"
						onMouseDown={(ev) => {
							if (ev.target === ev.currentTarget) {
								settleActive(false);
							}
						}}
					>
						<div
							ref={dialogCardRef}
							tabIndex={-1}
							className="zine-paper-card flex w-full max-w-[440px] flex-col overflow-hidden text-xs outline-none [color-scheme:light]"
						>
							<div className="zine-dashed-bottom flex items-center justify-between gap-2.5 px-4 py-3">
								<div className="flex min-w-0 items-center gap-2">
									<span
										aria-hidden="true"
										className="flex h-6 w-6 shrink-0 items-center justify-center rounded-lg text-xs font-extrabold"
										style={toneBadgeStyle}
									>
										{activeRequest.tone === "danger"
											? "!"
											: activeRequest.tone === "warning"
												? "?"
												: "i"}
									</span>
									<h3 id={titleId} className="truncate text-sm font-extrabold">
										{activeRequest.title}
									</h3>
								</div>
								<button
									type="button"
									aria-label="关闭确认弹窗"
									onClick={() => settleActive(false)}
									className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-current/20 text-sm font-bold opacity-75 transition hover:opacity-100"
								>
									×
								</button>
							</div>

							<div className="px-4 py-4">
								<p
									id={descId}
									className="whitespace-pre-wrap text-[13px] leading-relaxed font-medium"
									style={{ color: "var(--zine-paper-fg)" }}
								>
									{activeRequest.message}
								</p>
							</div>

							<div className="zine-dashed-top flex items-center justify-end gap-2 px-4 py-3">
								<div ref={cancelButtonWrapRef}>
									<ZineButton variant="default" size="sm" onClick={() => settleActive(false)}>
										{activeRequest.cancelLabel}
									</ZineButton>
								</div>
								<ZineButton
									variant={activeRequest.tone === "danger" ? "danger" : "primary"}
									size="sm"
									onClick={() => settleActive(true)}
								>
									{activeRequest.confirmLabel}
								</ZineButton>
							</div>
						</div>
					</dialog>,
					document.body,
				)}
		</StudioConfirmContext.Provider>
	);
}

export function useConfirm(): StudioConfirmFn {
	const ctx = useContext(StudioConfirmContext);
	if (!ctx) {
		throw new Error("useConfirm must be used within StudioConfirmProvider");
	}
	const ownerIdRef = useRef<number | null>(null);
	if (ownerIdRef.current === null) {
		ownerIdRef.current = ctx.allocateOwnerId();
	}
	const ownerId = ownerIdRef.current;

	useEffect(() => {
		return () => {
			ctx.cancelOwner(ownerId);
		};
	}, [ctx, ownerId]);

	return useCallback<StudioConfirmFn>((input) => ctx.enqueue(ownerId, input), [ctx, ownerId]);
}
