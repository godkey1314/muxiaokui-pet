export const CHAT_HEARTBEAT_INTERVAL_MS = 30_000;
export const CHAT_HEARTBEAT_PROBE_TIMEOUT_MS = 30_000;
export const CHAT_VISIBILITY_STALE_THRESHOLD_MS = 60_000;
export const CHAT_VISIBILITY_PROBE_TIMEOUT_MS = 3_000;
export const CHAT_STREAM_FLUSH_INTERVAL_MS = 80;
export const CHAT_MAX_RECONNECT_ATTEMPTS = 8;
export const CHAT_MAX_RECONNECT_DELAY_MS = 5_000;

export function resolveDefaultChatWSUrl(): string {
	if (typeof window === "undefined") {
		return "ws://127.0.0.1:18080/ws/chat";
	}
	const proto = window.location.protocol === "https:" ? "wss:" : "ws:";
	return `${proto}//${window.location.host}/ws/chat`;
}

/**
 * Non-reactive streaming delta accumulator with 80ms foreground batching
 * and background-tab deferral so background tabs never churn UI updates.
 */
export class ChatStreamAccumulator {
	private streamingBuffer = "";
	private pendingDeltaChunk = "";
	private flushTimer: ReturnType<typeof setTimeout> | null = null;
	private readonly onFlush: (deltaChunk: string, accumulated: string) => void;

	constructor(onFlush: (deltaChunk: string, accumulated: string) => void) {
		this.onFlush = onFlush;
	}

	getBuffer(): string {
		return this.streamingBuffer;
	}

	appendDelta(delta: string): void {
		if (!delta) {
			return;
		}
		this.streamingBuffer += delta;
		this.pendingDeltaChunk += delta;
		this.scheduleFlush();
	}

	private scheduleFlush(): void {
		if (typeof document !== "undefined" && document.hidden) {
			return;
		}
		if (this.flushTimer !== null) {
			return;
		}
		this.flushTimer = setTimeout(() => {
			this.flushTimer = null;
			this.flush();
		}, CHAT_STREAM_FLUSH_INTERVAL_MS);
	}

	flush(): void {
		if (this.flushTimer !== null) {
			clearTimeout(this.flushTimer);
			this.flushTimer = null;
		}
		if (!this.pendingDeltaChunk) {
			return;
		}
		const chunk = this.pendingDeltaChunk;
		this.pendingDeltaChunk = "";
		this.onFlush(chunk, this.streamingBuffer);
	}

	clear(): void {
		if (this.flushTimer !== null) {
			clearTimeout(this.flushTimer);
			this.flushTimer = null;
		}
		this.streamingBuffer = "";
		this.pendingDeltaChunk = "";
	}
}

export interface ChatHeartbeatCallbacks {
	isConnected: () => boolean;
	sendHeartbeat: () => void;
	onDead: () => void;
}

/**
 * Probe-based WebSocket heartbeat with background timer-freeze detection
 * and quick half-open connection probing upon foreground tab return.
 */
export class ChatHeartbeatMonitor {
	private heartbeatTimer: ReturnType<typeof setInterval> | null = null;
	private heartbeatProbeTimer: ReturnType<typeof setTimeout> | null = null;
	private visibilityProbeTimer: ReturnType<typeof setTimeout> | null = null;
	private lastHeartbeatTickAt = 0;
	private receivedHeartbeatAck = false;
	private lastActivityAt = 0;
	private readonly cb: ChatHeartbeatCallbacks;

	constructor(cb: ChatHeartbeatCallbacks) {
		this.cb = cb;
	}

	markActivity(nowMs = Date.now()): void {
		this.lastActivityAt = nowMs;
		this.clearVisibilityProbeTimer();
	}

	start(): void {
		this.stop();
		const now = Date.now();
		this.lastHeartbeatTickAt = now;
		this.lastActivityAt = now;
		this.receivedHeartbeatAck = false;
		this.heartbeatTimer = setInterval(() => {
			if (!this.cb.isConnected()) {
				return;
			}
			const tickNow = Date.now();
			// Timer-freeze guard: browser suspended timers in background -> rebase instead of false disconnect.
			if (
				this.receivedHeartbeatAck &&
				tickNow - this.lastHeartbeatTickAt >= 2 * CHAT_HEARTBEAT_INTERVAL_MS
			) {
				this.lastHeartbeatTickAt = tickNow;
				this.clearHeartbeatProbeTimer();
				return;
			}
			if (this.heartbeatProbeTimer !== null) {
				this.cb.onDead();
				return;
			}
			this.cb.sendHeartbeat();
			this.heartbeatProbeTimer = setTimeout(() => {
				this.heartbeatProbeTimer = null;
				this.cb.onDead();
			}, CHAT_HEARTBEAT_PROBE_TIMEOUT_MS);
		}, CHAT_HEARTBEAT_INTERVAL_MS);
	}

	onAck(): void {
		this.clearHeartbeatProbeTimer();
		this.clearVisibilityProbeTimer();
		this.lastHeartbeatTickAt = Date.now();
		this.receivedHeartbeatAck = true;
	}

	probeQuickIfStale(nowMs = Date.now()): void {
		if (!this.cb.isConnected() || this.lastActivityAt <= 0 || this.visibilityProbeTimer !== null) {
			return;
		}
		if (nowMs - this.lastActivityAt < CHAT_VISIBILITY_STALE_THRESHOLD_MS) {
			return;
		}
		this.cb.sendHeartbeat();
		this.visibilityProbeTimer = setTimeout(() => {
			this.visibilityProbeTimer = null;
			this.cb.onDead();
		}, CHAT_VISIBILITY_PROBE_TIMEOUT_MS);
	}

	clearVisibilityProbeTimer(): void {
		if (this.visibilityProbeTimer !== null) {
			clearTimeout(this.visibilityProbeTimer);
			this.visibilityProbeTimer = null;
		}
	}

	private clearHeartbeatProbeTimer(): void {
		if (this.heartbeatProbeTimer !== null) {
			clearTimeout(this.heartbeatProbeTimer);
			this.heartbeatProbeTimer = null;
		}
	}

	stop(): void {
		if (this.heartbeatTimer !== null) {
			clearInterval(this.heartbeatTimer);
			this.heartbeatTimer = null;
		}
		this.clearHeartbeatProbeTimer();
		this.clearVisibilityProbeTimer();
	}
}
