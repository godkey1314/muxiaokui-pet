import { AppUpdateClient, tryLegacyExecCopy } from "./appUpdateClient.ts";
import {
	type AppUpdateControllerSnapshot,
	type AppUpdateFeedback,
	type UpdateConfig,
	type UpdateConfigPatch,
	type UpdateRelaunchMode,
	type UpdateStatus,
	formatUpdateVersion,
	isUpdateBusyState,
	validateLocalPatchFileName,
	validateManifestUrlInput,
	validateUpdateChannelInput,
} from "./appUpdateProtocol.ts";
import type { PetSyncEvent } from "./petRuleProtocol.ts";

export { AppUpdateClient } from "./appUpdateClient.ts";
export * from "./appUpdateProtocol.ts";

const POLL_ACTIVE_MS = 1500;
const errMsg = (err: unknown, fallback: string): string =>
	err instanceof Error ? err.message : fallback;
const okFb = (text: string): AppUpdateFeedback => ({ ok: true, text });

/** Headless update controller shared by Studio and Player (StrictMode-safe for useSyncExternalStore). */
export class AppUpdateController {
	private readonly client: AppUpdateClient;
	private readonly listeners = new Set<() => void>();
	private snapshot: AppUpdateControllerSnapshot = {
		status: null,
		loading: false,
		busy: false,
		savingConfig: false,
		applyingRestart: false,
		feedback: null,
	};
	private visible = false;
	private disposed = false;
	private statusSeq = 0;
	private refreshInFlight = false;
	private visibilityBound = false;
	private restartBaselineFinishedAt: string | null = null;
	private fetchAbort: AbortController | null = null;
	private eventSource: EventSource | null = null;
	private pollTimer: ReturnType<typeof setTimeout> | null = null;

	constructor(client = new AppUpdateClient()) {
		this.client = client;
	}

	readonly subscribe = (listener: () => void): (() => void) => {
		this.listeners.add(listener);
		return () => {
			this.listeners.delete(listener);
		};
	};

	readonly getSnapshot = (): AppUpdateControllerSnapshot => this.snapshot;

	clearFeedback = (): void => this.patch({ feedback: null });

	private fail(text: string): null {
		this.patch({ feedback: { ok: false, text } });
		return null;
	}

	private patch(partial: Partial<AppUpdateControllerSnapshot>): void {
		if (this.disposed) return;
		this.snapshot = { ...this.snapshot, ...partial };
		for (const listener of this.listeners) listener();
		this.syncPolling();
	}

	setVisible(nextVisible: boolean): void {
		if (nextVisible) {
			this.disposed = false;
			if (this.visible) return;
			this.visible = true;
			void this.refresh(false);
			this.openSSE();
			this.attachVisibilityListener();
			this.syncPolling();
			return;
		}
		if (!this.visible) return;
		this.visible = false;
		this.teardownConnections();
		if (this.snapshot.loading && !this.disposed) {
			this.patch({ loading: false });
		}
	}

	dispose(): void {
		this.disposed = true;
		this.visible = false;
		this.teardownConnections();
	}

	private cancelPendingRefresh(): void {
		this.fetchAbort?.abort();
		this.fetchAbort = null;
		this.statusSeq += 1;
		this.refreshInFlight = false;
	}

	async refresh(silent = false): Promise<void> {
		if (this.disposed) return;
		this.stopPolling();
		this.cancelPendingRefresh();
		const ctrl = new AbortController();
		this.fetchAbort = ctrl;
		const seq = this.statusSeq;
		this.refreshInFlight = true;
		if (!silent) this.patch({ loading: true });
		try {
			const next = await this.client.getStatus(ctrl.signal);
			if (this.disposed || ctrl.signal.aborted || seq !== this.statusSeq) return;
			const wasRestarting = this.snapshot.applyingRestart;
			const applyingRestart = next.state === "applying";
			if (!wasRestarting && applyingRestart) {
				this.restartBaselineFinishedAt =
					this.snapshot.status?.lastResult?.finishedAt ?? next.lastResult?.finishedAt ?? null;
			}
			const nextPatch: Partial<AppUpdateControllerSnapshot> = {
				status: next,
				loading: false,
				applyingRestart,
			};
			if (wasRestarting && !applyingRestart) {
				const baseline = this.restartBaselineFinishedAt;
				this.restartBaselineFinishedAt = null;
				nextPatch.feedback = this.buildRestartSettledFeedback(next, baseline);
			}
			this.patch(nextPatch);
		} catch (err: unknown) {
			const isAbort = err instanceof DOMException && err.name === "AbortError";
			if (isAbort || this.disposed || seq !== this.statusSeq) return;
			if (silent) {
				if (this.snapshot.loading) this.patch({ loading: false });
				return;
			}
			const feedback = this.snapshot.applyingRestart
				? this.snapshot.feedback
				: { ok: false, text: errMsg(err, "读取更新状态失败") };
			this.patch({ loading: false, feedback });
		} finally {
			if (seq === this.statusSeq) {
				this.refreshInFlight = false;
				if (this.fetchAbort === ctrl) this.fetchAbort = null;
				if (!this.disposed) this.syncPolling();
			}
		}
	}

	private buildRestartSettledFeedback(
		next: UpdateStatus,
		baselineFinishedAt: string | null,
	): AppUpdateFeedback | null {
		if (next.error?.trim()) {
			return { ok: false, text: next.error.trim() };
		}
		const res = next.lastResult;
		if (!res || res.finishedAt === baselineFinishedAt) {
			return null;
		}
		if (res.status === "succeeded") {
			return okFb(`已更新至 ${formatUpdateVersion(next.currentVersion)}`);
		}
		if (res.status === "rolled_back") {
			return {
				ok: false,
				text:
					res.message?.trim() ||
					`上次更新未通过自检，已自动回滚至 ${formatUpdateVersion(next.currentVersion)}`,
			};
		}
		if (res.status === "failed") {
			return { ok: false, text: res.message?.trim() || "应用更新失败，请查看更新日志后重试" };
		}
		return null;
	}

	private async runOp(
		fallback: string,
		fn: () => Promise<Partial<AppUpdateControllerSnapshot>>,
		opts?: { refreshOnError?: boolean },
	): Promise<boolean> {
		if (this.disposed || this.snapshot.busy || this.snapshot.applyingRestart) {
			return false;
		}
		this.cancelPendingRefresh();
		this.patch({ busy: true, loading: false, feedback: null });
		try {
			const resultPatch = await fn();
			if (this.disposed) return false;
			// Invalidate any SSE/poll refresh started while the mutation request was in flight.
			this.cancelPendingRefresh();
			this.patch({ busy: false, ...resultPatch });
			return true;
		} catch (err: unknown) {
			if (this.disposed) return false;
			this.patch({ busy: false, feedback: { ok: false, text: errMsg(err, fallback) } });
			if (this.visible && opts?.refreshOnError !== false) void this.refresh(true);
			return false;
		}
	}

	async check(overrideManifestUrl?: string): Promise<UpdateStatus | null> {
		if (this.disposed || this.snapshot.busy || this.snapshot.applyingRestart) return null;
		const trimmed = overrideManifestUrl?.trim() ?? "";
		const urlErr = validateManifestUrlInput(trimmed);
		if (urlErr) return this.fail(urlErr);
		let next: UpdateStatus | null = null;
		await this.runOp("检查更新失败", async () => {
			next = await this.client.check(trimmed ? { manifestUrl: trimmed } : undefined);
			const text =
				next.hasUpdate && next.available
					? `发现新版本 ${formatUpdateVersion(next.available.version)}`
					: `当前已是最新版本 ${formatUpdateVersion(next.currentVersion)}`;
			return { status: next, feedback: okFb(text) };
		});
		return next;
	}

	async startDownload(): Promise<void> {
		await this.runOp("启动下载失败", async () => ({ status: await this.client.startDownload() }));
	}

	async cancelDownload(): Promise<void> {
		await this.runOp(
			"取消下载失败",
			async () => {
				const res = await this.client.cancelDownload();
				const text = res.cancelled ? "已取消本次更新下载" : "当前无进行中的下载";
				return { status: res.status, feedback: okFb(text) };
			},
			{ refreshOnError: false },
		);
	}

	async stageLocalPatch(file: File): Promise<boolean> {
		if (this.disposed || this.snapshot.busy || this.snapshot.applyingRestart) return false;
		const nameErr = validateLocalPatchFileName(file.name);
		if (nameErr) return this.fail(nameErr) !== null;
		return this.runOp("导入本地更新包失败", async () => ({
			status: await this.client.stageLocalPatch(file),
			feedback: okFb(`本地更新包「${file.name}」校验通过，点击即可重启更新`),
		}));
	}

	async apply(relaunchMode: UpdateRelaunchMode): Promise<boolean> {
		const baseline = this.snapshot.status?.lastResult?.finishedAt ?? null;
		return this.runOp("启动原地更新失败", async () => {
			const status = await this.client.apply({ relaunchMode });
			this.restartBaselineFinishedAt = baseline ?? status.lastResult?.finishedAt ?? null;
			return {
				status,
				applyingRestart: true,
				feedback: okFb("正在备份数据并重启更新，几秒后新版本会自动重新打开…"),
			};
		});
	}

	async setAutoCheck(autoCheck: boolean): Promise<boolean> {
		const saved = await this.saveConfigInternal(
			{ autoCheck },
			autoCheck ? "已开启自动检查更新" : "已关闭自动检查更新",
		);
		return saved !== null;
	}

	async saveConfig(config: UpdateConfig): Promise<UpdateConfig | null> {
		return this.saveConfigInternal(config, "更新设置已保存");
	}

	private async saveConfigInternal(
		patch: UpdateConfigPatch,
		successText: string,
	): Promise<UpdateConfig | null> {
		if (this.disposed || this.snapshot.savingConfig || this.snapshot.applyingRestart) return null;
		const payload: UpdateConfigPatch = {};
		if (patch.manifestUrl !== undefined) {
			const manifestUrl = patch.manifestUrl.trim();
			const urlErr = validateManifestUrlInput(manifestUrl);
			if (urlErr) return this.fail(urlErr);
			payload.manifestUrl = manifestUrl;
		}
		if (patch.channel !== undefined) {
			const channel = patch.channel.trim() || "release";
			const chErr = validateUpdateChannelInput(channel);
			if (chErr) return this.fail(chErr);
			payload.channel = channel;
		}
		if (patch.autoCheck !== undefined) {
			payload.autoCheck = patch.autoCheck;
		}

		this.patch({ savingConfig: true });
		try {
			const saved = await this.client.saveConfig(payload);
			if (this.disposed) return null;
			const nextStatus = this.snapshot.status ? { ...this.snapshot.status, config: saved } : null;
			this.patch({
				savingConfig: false,
				...(nextStatus ? { status: nextStatus } : {}),
				...(this.snapshot.busy ? {} : { feedback: okFb(successText) }),
			});
			if (this.visible && !this.snapshot.busy && !this.refreshInFlight) {
				void this.refresh(true);
			}
			return saved;
		} catch (saveErr: unknown) {
			if (this.disposed) return null;
			this.patch({
				savingConfig: false,
				feedback: { ok: false, text: errMsg(saveErr, "保存更新设置失败") },
			});
			return null;
		}
	}

	async copyFallbackUrl(url: string): Promise<void> {
		if (this.disposed) return;
		const target = url.trim();
		if (!target) return;
		try {
			if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
				await navigator.clipboard.writeText(target);
				this.patch({ feedback: okFb("已复制官方发布页地址，请在浏览器中粘贴打开") });
				return;
			}
		} catch {
			// Fall through to execCommand fallback for restricted WebView2 contexts.
		}
		if (tryLegacyExecCopy(target)) {
			this.patch({ feedback: okFb("已复制官方发布页地址，请在浏览器中粘贴打开") });
			return;
		}
		this.fail(`自动复制受限，请手动复制地址：${target}`);
	}

	private readonly handleVisibilityChange = (): void => {
		if (this.disposed || !this.visible) return;
		if (typeof document !== "undefined" && !document.hidden) {
			void this.refresh(true);
			this.syncPolling();
		}
	};

	private attachVisibilityListener(): void {
		if (this.visibilityBound || typeof document === "undefined") return;
		document.addEventListener("visibilitychange", this.handleVisibilityChange);
		this.visibilityBound = true;
	}

	private detachVisibilityListener(): void {
		if (!this.visibilityBound || typeof document === "undefined") return;
		document.removeEventListener("visibilitychange", this.handleVisibilityChange);
		this.visibilityBound = false;
	}

	private openSSE(): void {
		if (this.eventSource || typeof EventSource === "undefined") return;
		const es = new EventSource(`${this.client.getBaseUrl()}/api/pet/events`);
		let openedOnce = false;
		es.onopen = () => {
			if (openedOnce) {
				void this.refresh(true);
			} else {
				openedOnce = true;
			}
		};
		es.onmessage = (event: MessageEvent<string>) => {
			if (!event.data) return;
			try {
				if ((JSON.parse(event.data) as PetSyncEvent).type === "app_update_changed") {
					void this.refresh(true);
				}
			} catch {
				// Ignore non-JSON SSE frames.
			}
		};
		this.eventSource = es;
	}

	private stopPolling(): void {
		if (this.pollTimer === null) return;
		clearTimeout(this.pollTimer);
		this.pollTimer = null;
	}

	private syncPolling(): void {
		const active = Boolean(this.snapshot.status && isUpdateBusyState(this.snapshot.status.state));
		const need = this.visible && !this.disposed && (this.snapshot.applyingRestart || active);
		if (!need) {
			this.stopPolling();
			return;
		}
		if (this.refreshInFlight || this.pollTimer !== null) return;
		if (typeof document !== "undefined" && document.hidden) return;
		this.pollTimer = setTimeout(() => {
			this.pollTimer = null;
			if (!this.disposed && this.visible && (typeof document === "undefined" || !document.hidden)) {
				void this.refresh(true);
			}
		}, POLL_ACTIVE_MS);
	}

	private teardownConnections(): void {
		this.cancelPendingRefresh();
		this.eventSource?.close();
		this.eventSource = null;
		this.detachVisibilityListener();
		this.stopPolling();
	}
}
