import { requestJson } from "./apiTransport.ts";
import type {
	MinigameListResponse,
	ReportMinigameScoreRequest,
	ReportMinigameScoreResponse,
} from "./minigame.ts";

/** Limits mirrored from backend/internal/minigame/state.go (authoritative server-side). */
export const MINIGAME_STATE_KEY_PATTERN = /^[A-Za-z0-9._-]{1,64}$/;
export const MINIGAME_STATE_MAX_KEYS = 32;
export const MINIGAME_STATE_MAX_VALUE_BYTES = 256 * 1024;
export const MINIGAME_STATE_MAX_TOTAL_BYTES = 1024 * 1024;

/** Host-persisted per-game key-value state (key -> JSON value). */
export type MinigameStateMap = Record<string, unknown>;

export interface MinigameSetStateRequest {
	key: string;
	/** Any JSON-serializable value; null deletes the key. */
	value: unknown;
}

export interface MinigameSetStateResponse {
	gameId: string;
	state: MinigameStateMap;
}

export function isValidMinigameStateKey(key: unknown): key is string {
	return typeof key === "string" && MINIGAME_STATE_KEY_PATTERN.test(key);
}

export function minigameStateValueFitsLimit(value: unknown): boolean {
	try {
		const serialized = JSON.stringify(value);
		if (serialized === undefined) {
			return false;
		}
		return new TextEncoder().encode(serialized).length <= MINIGAME_STATE_MAX_VALUE_BYTES;
	} catch {
		return false;
	}
}

function withMinigameModelQuery(path: string, modelId: string): string {
	if (!modelId) {
		return path;
	}
	const sep = path.includes("?") ? "&" : "?";
	return `${path}${sep}modelId=${encodeURIComponent(modelId)}`;
}

export function listMinigamesRequest(
	baseUrl: string,
	modelId: string,
	signal?: AbortSignal,
): Promise<MinigameListResponse> {
	return requestJson<MinigameListResponse>(
		baseUrl,
		withMinigameModelQuery("/api/minigames", modelId),
		{ signal },
	);
}

export function reportMinigameScoreRequest(
	baseUrl: string,
	id: string,
	payload: ReportMinigameScoreRequest,
	signal?: AbortSignal,
): Promise<ReportMinigameScoreResponse> {
	return requestJson<ReportMinigameScoreResponse>(
		baseUrl,
		`/api/minigames/${encodeURIComponent(id)}/score`,
		{
			method: "POST",
			body: JSON.stringify(payload),
			signal,
		},
	);
}

export function saveMinigameStateRequest(
	baseUrl: string,
	id: string,
	payload: MinigameSetStateRequest,
	signal?: AbortSignal,
): Promise<MinigameSetStateResponse> {
	return requestJson<MinigameSetStateResponse>(
		baseUrl,
		`/api/minigames/${encodeURIComponent(id)}/state`,
		{
			method: "PUT",
			body: JSON.stringify(payload),
			signal,
		},
	);
}

export interface MinigameStateHolder {
	id: string;
	state: MinigameStateMap;
}

/**
 * Serializes `PUT /api/minigames/{id}/state` requests per game in FIFO order so an older HTTP
 * response can never overwrite newer state, and protects local state from being clobbered by a
 * concurrent list refresh that started before an in-flight save completed.
 */
export class MinigameStateSaveQueue {
	private readonly queues = new Map<string, Promise<void>>();
	private readonly pending = new Map<string, number>();
	private readonly appliedEpochs = new Map<string, number>();
	private readonly deferredServerState = new Map<string, MinigameStateMap>();

	enqueue(
		gameId: string,
		persist: () => Promise<MinigameSetStateResponse>,
		onApplied: (res: MinigameSetStateResponse) => void,
		onError?: (err: unknown) => void,
	): Promise<void> {
		this.pending.set(gameId, (this.pending.get(gameId) ?? 0) + 1);
		const prev = this.queues.get(gameId) ?? Promise.resolve();
		const next = prev
			.then(() =>
				persist().then((res) => {
					this.deferredServerState.delete(gameId);
					onApplied(res);
					this.appliedEpochs.set(gameId, (this.appliedEpochs.get(gameId) ?? 0) + 1);
				}),
			)
			.catch((err: unknown) => {
				onError?.(err);
			})
			.finally(() => {
				const left = (this.pending.get(gameId) ?? 1) - 1;
				if (left <= 0) {
					this.pending.delete(gameId);
					// If every queued save failed while a newer server snapshot arrived via a
					// concurrent refresh, heal local state with that deferred snapshot instead of
					// silently discarding it.
					const deferred = this.deferredServerState.get(gameId);
					if (deferred !== undefined) {
						this.deferredServerState.delete(gameId);
						try {
							onApplied({ gameId, state: deferred });
						} catch {
							// Ignore non-fatal deferred state application error.
						}
					}
				} else {
					this.pending.set(gameId, left);
				}
			});
		this.queues.set(gameId, next);
		void next.finally(() => {
			if (this.queues.get(gameId) === next) {
				this.queues.delete(gameId);
			}
		});
		return next;
	}

	async waitForIdle(gameId: string): Promise<void> {
		for (;;) {
			const tail = this.queues.get(gameId);
			if (!tail) return;
			await tail;
		}
	}

	captureRefreshEpoch(): Map<string, number> {
		return new Map(this.appliedEpochs);
	}

	mergeRefreshedList<T extends MinigameStateHolder>(
		freshItems: readonly T[],
		prevItems: readonly T[],
		epochAtStart: ReadonlyMap<string, number>,
	): T[] {
		return freshItems.map((item) => {
			const hasPending = (this.pending.get(item.id) ?? 0) > 0;
			const savedDuringRefresh =
				(this.appliedEpochs.get(item.id) ?? 0) !== (epochAtStart.get(item.id) ?? 0);
			if (hasPending && !savedDuringRefresh) {
				this.deferredServerState.set(item.id, item.state);
			}
			const local =
				hasPending || savedDuringRefresh ? prevItems.find((p) => p.id === item.id) : undefined;
			return local ? { ...item, state: local.state } : item;
		});
	}

	pendingCount(gameId: string): number {
		return this.pending.get(gameId) ?? 0;
	}
}
