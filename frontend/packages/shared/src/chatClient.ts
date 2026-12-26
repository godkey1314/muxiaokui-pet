import {
	CHAT_MAX_RECONNECT_ATTEMPTS,
	CHAT_MAX_RECONNECT_DELAY_MS,
	ChatHeartbeatMonitor,
	ChatStreamAccumulator,
	resolveDefaultChatWSUrl,
} from "./chatStreamAndHeartbeat.ts";
import type {
	ChatMessage,
	ChatWSConnectionState,
	ChatWSServerFrame,
	DSHStatusResponse,
} from "./protocol.ts";

export interface CompanionChatClientCallbacks {
	onConnectionStateChange?: (state: ChatWSConnectionState) => void;
	onStatus?: (status: DSHStatusResponse) => void;
	onSessionReady?: (sessionId: string, lastEventSeq: number) => void;
	onDelta?: (delta: string, accumulated: string) => void;
	onMessage?: (message: ChatMessage) => void;
	onDone?: (message?: ChatMessage) => void;
	onCancelled?: () => void;
	onError?: (error: string, code?: string) => void;
}

export interface CompanionChatClientOptions {
	wsUrl?: string;
	callbacks?: CompanionChatClientCallbacks;
}

/**
 * Headless WebSocket client for `/ws/chat`, aligned with ai_stock realtime transport discipline:
 * - strict read/write separation (sends & cancels go via HTTP REST);
 * - monotonic `lastEventSeq` cursor replay & idempotent deduplication;
 * - probe-based heartbeat with background timer-freeze detection & visibility half-open probing;
 * - non-reactive streaming accumulator with 80ms foreground flush & background pause.
 */
export class CompanionChatClient {
	private readonly wsUrl: string;
	private callbacks: CompanionChatClientCallbacks;
	private socket: WebSocket | null = null;
	private state: ChatWSConnectionState = "disconnected";
	private disposed = false;

	private sessionId = "";
	private lastEventSeq = 0;
	private skipReplay = true;
	private pendingResumeCursor: { sessionId: string; seq: number; allowZero: boolean } = {
		sessionId: "",
		seq: 0,
		allowZero: false,
	};

	private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
	private reconnectAttempt = 0;
	private visibilityBound = false;
	private readonly stream: ChatStreamAccumulator;
	private readonly heartbeat: ChatHeartbeatMonitor;

	private readonly handleVisibilityChange = (): void => {
		if (this.disposed || typeof document === "undefined") {
			return;
		}
		const visible = !document.hidden;
		if (this.isConnected()) {
			this.sendControl({ type: "page_visibility", visible });
		}
		if (!visible) {
			return;
		}
		this.stream.flush();
		if (this.isConnected()) {
			this.heartbeat.probeQuickIfStale();
		} else if (this.state === "exhausted") {
			this.reconnectNow();
		}
	};

	constructor(options: CompanionChatClientOptions = {}) {
		this.wsUrl = options.wsUrl ?? resolveDefaultChatWSUrl();
		this.callbacks = options.callbacks ?? {};
		this.stream = new ChatStreamAccumulator((chunk, accumulated) => {
			this.callbacks.onDelta?.(chunk, accumulated);
		});
		this.heartbeat = new ChatHeartbeatMonitor({
			isConnected: () => this.isConnected(),
			sendHeartbeat: () => this.sendControl({ type: "heartbeat" }),
			onDead: () => this.handleHeartbeatDead(),
		});
		this.bindVisibilityListener();
	}

	private bindVisibilityListener(): void {
		if (!this.visibilityBound && typeof document !== "undefined") {
			document.addEventListener("visibilitychange", this.handleVisibilityChange);
			this.visibilityBound = true;
		}
	}

	private unbindVisibilityListener(): void {
		if (this.visibilityBound && typeof document !== "undefined") {
			document.removeEventListener("visibilitychange", this.handleVisibilityChange);
			this.visibilityBound = false;
		}
	}

	setCallbacks(callbacks: CompanionChatClientCallbacks): void {
		this.callbacks = callbacks;
	}

	getState(): ChatWSConnectionState {
		return this.state;
	}

	getStreamingBuffer(): string {
		return this.stream.getBuffer();
	}

	isConnected(): boolean {
		return this.socket !== null && this.socket.readyState === WebSocket.OPEN;
	}

	/**
	 * Register the HTTP snapshot/send event cursor so the next `session_init` replays
	 * `(seq, now]` seamlessly without missing events in the send-to-connect window.
	 */
	setResumeCursor(sessionId: string, seq: number, opts?: { allowZero?: boolean }): void {
		const sid = sessionId.trim();
		if (!sid) {
			return;
		}
		const normalizedSeq = Number.isFinite(seq) && seq >= 0 ? Math.floor(seq) : 0;
		const allowZero = opts?.allowZero === true;
		this.pendingResumeCursor = { sessionId: sid, seq: normalizedSeq, allowZero };
		if (this.sessionId === sid && !this.isConnected() && normalizedSeq > this.lastEventSeq) {
			this.lastEventSeq = normalizedSeq;
		}
	}

	connect(sessionId = ""): void {
		this.disposed = false;
		this.bindVisibilityListener();
		const nextSid = sessionId.trim();
		if (nextSid && nextSid !== this.sessionId) {
			this.prepareSessionSwitch(nextSid);
			if (this.isConnected()) {
				this.sendSessionInit();
				return;
			}
		} else if (nextSid && nextSid === this.sessionId && this.isConnected()) {
			return;
		}

		if (
			this.socket &&
			(this.socket.readyState === WebSocket.OPEN || this.socket.readyState === WebSocket.CONNECTING)
		) {
			return;
		}
		if (this.socket) {
			this.teardownSocket(false);
		}
		this.reconnectAttempt = 0;
		this.openSocket("connecting");
	}

	bindSession(sessionId: string): void {
		const sid = sessionId.trim();
		if (!sid) {
			return;
		}
		if (sid === this.sessionId && this.isConnected()) {
			return;
		}
		if (sid !== this.sessionId) {
			this.prepareSessionSwitch(sid);
		}
		if (this.isConnected()) {
			this.sendSessionInit();
		} else if (!this.disposed) {
			this.connect(sid);
		}
	}

	reconnectNow(): void {
		if (this.disposed) {
			return;
		}
		this.teardownSocket(false);
		this.reconnectAttempt = 0;
		this.skipReplay = false;
		this.openSocket("reconnecting");
	}

	disconnect(): void {
		this.disposed = true;
		this.unbindVisibilityListener();
		this.teardownSocket(true);
		this.stream.clear();
		this.updateState("disconnected");
	}

	resetStreamingBuffer(): void {
		this.stream.clear();
	}

	private prepareSessionSwitch(nextSid: string): void {
		this.stream.clear();
		this.sessionId = nextSid;
		this.lastEventSeq = 0;
		if (
			this.pendingResumeCursor.sessionId === nextSid &&
			(this.pendingResumeCursor.seq > 0 || this.pendingResumeCursor.allowZero)
		) {
			this.lastEventSeq = this.pendingResumeCursor.seq;
			this.skipReplay = false;
		} else {
			this.skipReplay = true;
		}
		this.pendingResumeCursor = { sessionId: "", seq: 0, allowZero: false };
	}

	private openSocket(targetState: "connecting" | "reconnecting"): void {
		this.clearTimers();
		this.updateState(targetState);

		let ws: WebSocket;
		try {
			ws = new WebSocket(this.wsUrl);
		} catch {
			this.scheduleReconnect();
			return;
		}
		this.socket = ws;

		ws.onopen = () => {
			if (this.disposed || this.socket !== ws) {
				ws.onopen = null;
				ws.onmessage = null;
				ws.onerror = null;
				ws.onclose = null;
				try {
					ws.close(1000, "stale socket");
				} catch {
					// Ignore close errors.
				}
				return;
			}
			this.reconnectAttempt = 0;
			this.updateState("connected");
			this.heartbeat.start();
			if (typeof document !== "undefined") {
				this.sendControl({ type: "page_visibility", visible: !document.hidden });
			}
			this.sendSessionInit();
		};

		ws.onmessage = (event) => {
			if (this.disposed || this.socket !== ws || typeof event.data !== "string") {
				return;
			}
			this.heartbeat.markActivity();
			let frame: ChatWSServerFrame;
			try {
				frame = JSON.parse(event.data) as ChatWSServerFrame;
			} catch {
				return;
			}
			this.handleFrame(frame);
		};

		ws.onerror = () => {
			// Wait for onclose to drive reconnection cleanly.
		};

		ws.onclose = () => {
			if (this.socket !== ws) {
				return;
			}
			this.socket = null;
			this.clearTimers();
			if (this.disposed) {
				this.updateState("disconnected");
				return;
			}
			this.skipReplay = false;
			this.scheduleReconnect();
		};
	}

	private sendSessionInit(): void {
		this.sendControl({
			type: "session_init",
			sessionId: this.sessionId || undefined,
			lastEventSeq: this.lastEventSeq,
			skipReplay: this.skipReplay,
		});
		this.skipReplay = false;
	}

	private sendControl(payload: Record<string, unknown>): void {
		if (!this.socket || this.socket.readyState !== WebSocket.OPEN) {
			return;
		}
		try {
			this.socket.send(JSON.stringify(payload));
		} catch {
			// Connection errors will surface via onclose.
		}
	}

	private handleFrame(frame: ChatWSServerFrame): void {
		if (frame.type === "heartbeat_ack") {
			this.heartbeat.onAck();
			return;
		}
		if (frame.type === "session_ready") {
			if (frame.sessionId) {
				this.sessionId = frame.sessionId;
			}
			if (typeof frame.lastEventSeq === "number" && frame.lastEventSeq > this.lastEventSeq) {
				this.lastEventSeq = frame.lastEventSeq;
			}
			this.callbacks.onSessionReady?.(this.sessionId, this.lastEventSeq);
			return;
		}
		if (frame.type === "status") {
			if (frame.status) {
				const nextSid = frame.status.activeSessionId?.trim() ?? "";
				if (nextSid && !this.sessionId && this.isConnected()) {
					this.prepareSessionSwitch(nextSid);
					this.sendSessionInit();
				}
				this.callbacks.onStatus?.(frame.status);
			}
			return;
		}

		if (frame.sessionId && this.sessionId && frame.sessionId !== this.sessionId) {
			return;
		}
		if (typeof frame.seq === "number" && frame.seq > 0) {
			if (frame.seq <= this.lastEventSeq) {
				return;
			}
			this.lastEventSeq = frame.seq;
		}

		switch (frame.type) {
			case "delta":
				if (frame.delta) {
					this.stream.appendDelta(frame.delta);
				}
				break;
			case "message":
				this.stream.flush();
				this.stream.clear();
				if (frame.message) {
					this.callbacks.onMessage?.(frame.message);
				}
				break;
			case "done":
				this.stream.flush();
				this.stream.clear();
				this.callbacks.onDone?.(frame.message);
				break;
			case "cancelled":
				this.stream.flush();
				this.stream.clear();
				this.callbacks.onCancelled?.();
				break;
			case "error":
				this.stream.flush();
				this.stream.clear();
				if (frame.error) {
					this.callbacks.onError?.(frame.error, frame.code);
				}
				break;
		}
	}

	private handleHeartbeatDead(): void {
		this.teardownSocket(false);
		if (!this.disposed) {
			this.skipReplay = false;
			this.scheduleReconnect();
		}
	}

	private scheduleReconnect(): void {
		if (this.disposed) {
			return;
		}
		if (this.reconnectAttempt >= CHAT_MAX_RECONNECT_ATTEMPTS) {
			this.updateState("exhausted");
			return;
		}
		this.updateState("reconnecting");
		const delayMs = Math.min(1000 * 2 ** this.reconnectAttempt, CHAT_MAX_RECONNECT_DELAY_MS);
		this.reconnectAttempt += 1;
		this.reconnectTimer = setTimeout(() => {
			this.reconnectTimer = null;
			if (!this.disposed) {
				this.openSocket("reconnecting");
			}
		}, delayMs);
	}

	private teardownSocket(normalClose: boolean): void {
		this.clearTimers();
		const ws = this.socket;
		this.socket = null;
		if (!ws) {
			return;
		}
		const code = normalClose ? 1000 : 4000;
		const reason = normalClose ? "client disconnect" : "reconnect";
		ws.onmessage = null;
		ws.onerror = null;
		ws.onclose = null;
		if (ws.readyState === WebSocket.CONNECTING) {
			ws.onopen = () => {
				ws.onopen = null;
				ws.onclose = null;
				try {
					ws.close(code, reason);
				} catch {
					// Ignore close errors.
				}
			};
			ws.onclose = () => {
				ws.onopen = null;
				ws.onclose = null;
			};
			return;
		}
		ws.onopen = null;
		if (ws.readyState === WebSocket.OPEN) {
			try {
				ws.close(code, reason);
			} catch {
				// Ignore close errors.
			}
		}
	}

	private clearTimers(): void {
		this.heartbeat.stop();
		if (this.reconnectTimer !== null) {
			clearTimeout(this.reconnectTimer);
			this.reconnectTimer = null;
		}
	}

	private updateState(next: ChatWSConnectionState): void {
		if (this.state === next) {
			return;
		}
		this.state = next;
		this.callbacks.onConnectionStateChange?.(next);
	}
}
