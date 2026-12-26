import type { MinigameStateMap } from "./minigameState.ts";

export const MINIGAME_POSTMESSAGE_CHANNEL = "muxiaokui-pet-game-v1" as const;
export const MINIGAME_MAX_PAYLOAD_BYTES = 4096;
export const MINIGAME_DEFAULT_GLOBAL_THROTTLE_MS = 4000;
export const MINIGAME_MAX_SCORE = 1_000_000_000;

export const MINIGAME_PORTRAIT_MIN_WIDTH = 240;
export const MINIGAME_PORTRAIT_MAX_WIDTH = 460;
export const MINIGAME_PORTRAIT_MIN_HEIGHT = 320;
export const MINIGAME_PORTRAIT_MAX_HEIGHT = 600;

export const MINIGAME_LANDSCAPE_MIN_WIDTH = 360;
export const MINIGAME_LANDSCAPE_MAX_WIDTH = 640;
export const MINIGAME_LANDSCAPE_MIN_HEIGHT = 220;
export const MINIGAME_LANDSCAPE_MAX_HEIGHT = 420;

const DEFAULT_MINIGAME_BASE_WIDTH = 360;
const DEFAULT_MINIGAME_BASE_HEIGHT = 560;
const MIN_MINIGAME_BOX_DIM = 120;

export type MinigameOrientation = "portrait" | "landscape";
export type MinigameEventPriority = 0 | 1 | 2;
export type MinigameBindingMode = "rule" | "custom";
export type MinigameControlAction =
	| "pause"
	| "resume"
	| "restart"
	| "set_muted"
	| "reload_overrides"
	| "sync_score";

export interface MinigameFrameSpec {
	orientation: MinigameOrientation;
	baseWidth: number;
	baseHeight: number;
}

export interface MinigameEventSpec {
	key: string;
	label: string;
	description?: string;
	priority: MinigameEventPriority;
	defaultCooldownMs?: number;
	payloadHint?: string;
}

export interface MinigameAssetSlotSpec {
	key: string;
	label: string;
	default: string;
	recommendedSize?: string;
	description?: string;
}

export interface MinigameTextSlotSpec {
	key: string;
	label: string;
	default: string;
	maxRunes?: number;
}

export interface MinigameManifest {
	protocolVersion: number;
	id: string;
	name: string;
	version: string;
	entry: string;
	cover?: string;
	description?: string;
	author?: string;
	controls: string[];
	frame: MinigameFrameSpec;
	events: MinigameEventSpec[];
	assets?: MinigameAssetSlotSpec[];
	texts?: MinigameTextSlotSpec[];
}

export interface MinigameDiagnosticIssue {
	level: "error" | "warning";
	field: string;
	message: string;
}

export interface MinigameAssetSlotView {
	key: string;
	label: string;
	defaultPath: string;
	defaultUrl: string;
	effectiveUrl: string;
	overridden: boolean;
	recommendedSize?: string;
	description?: string;
	mimeType?: string;
	width?: number;
	height?: number;
	sizeBytes?: number;
}

export interface MinigameTextSlotView {
	key: string;
	label: string;
	default: string;
	value: string;
	overridden: boolean;
	maxRunes?: number;
}

export interface MinigameOverridesView {
	versionTag: string;
	assets: MinigameAssetSlotView[];
	texts: MinigameTextSlotView[];
}

export interface MinigameCustomReaction {
	voiceSlot?: string;
	performanceId?: string;
	bubbleText?: string;
	durationMs?: number;
}

export interface MinigameEventBinding {
	eventKey: string;
	enabled: boolean;
	mode: MinigameBindingMode;
	ruleId?: string;
	custom?: MinigameCustomReaction;
	cooldownMs?: number | null;
	minScore?: number | null;
}

export interface MinigameBindingsConfig {
	gameId: string;
	modelId: string;
	globalThrottleMs: number;
	bindings: MinigameEventBinding[];
}

export interface MinigameRecordView {
	bestScore: number;
	playCount: number;
	lastScore: number;
	updatedAt?: string;
}

export interface MinigameView {
	id: string;
	name: string;
	version: string;
	description: string;
	author?: string;
	builtin: boolean;
	enabled: boolean;
	entry: string;
	entryUrl: string;
	coverUrl?: string;
	coverOverridden?: boolean;
	versionTag: string;
	controls: string[];
	frame: MinigameFrameSpec;
	events: MinigameEventSpec[];
	overrides: MinigameOverridesView;
	bindings: MinigameBindingsConfig;
	record: MinigameRecordView;
	/** Host-persisted save state of this game (never null; `{}` when empty). */
	state: MinigameStateMap;
	fileCount: number;
	totalBytes: number;
}

export interface MinigameListResponse {
	minigamesDir: string;
	modelId: string;
	sdkUrl: string;
	items: MinigameView[];
}

export interface UpdateMinigameRequest {
	enabled?: boolean;
}

export interface UpdateMinigameBindingsRequest {
	globalThrottleMs?: number;
	bindings: MinigameEventBinding[];
}

export interface UpdateMinigameTextsRequest {
	texts: Record<string, string>;
}

export interface ReportMinigameScoreRequest {
	score: number;
	meta?: Record<string, unknown>;
}

export interface ReportMinigameScoreResponse {
	gameId: string;
	isNewRecord: boolean;
	record: MinigameRecordView;
}

export interface ImportMinigameResponse {
	game: MinigameView;
	diagnostics: MinigameDiagnosticIssue[];
}

export interface MinigameDeleteResponse {
	status: string;
	id: string;
}

export interface MinigameReadyMessage {
	channel: typeof MINIGAME_POSTMESSAGE_CHANNEL;
	type: "ready";
	meta: Record<string, unknown>;
}

export interface MinigameEventMessage {
	channel: typeof MINIGAME_POSTMESSAGE_CHANNEL;
	type: "event";
	eventKey: string;
	payload: Record<string, unknown>;
}

export interface MinigameReportScoreMessage {
	channel: typeof MINIGAME_POSTMESSAGE_CHANNEL;
	type: "report_score";
	score: number;
	meta: Record<string, unknown>;
}

export interface MinigameStateSetMessage {
	channel: typeof MINIGAME_POSTMESSAGE_CHANNEL;
	type: "state_set";
	key: string;
	/** null deletes the key. */
	value: unknown;
}

export type MinigameInboundMessage =
	| MinigameReadyMessage
	| MinigameEventMessage
	| MinigameReportScoreMessage
	| MinigameStateSetMessage;

export interface MinigameHostInitMessage {
	channel: typeof MINIGAME_POSTMESSAGE_CHANNEL;
	type: "init";
	gameId: string;
	theme: string;
	highScore: number;
	muted: boolean;
	assets: Record<string, string>;
	texts: Record<string, string>;
	state: MinigameStateMap;
	petAvatarUrl: string;
}

export interface MinigameHostControlMessage {
	channel: typeof MINIGAME_POSTMESSAGE_CHANNEL;
	type: "control";
	action: MinigameControlAction;
	muted?: boolean;
	highScore?: number;
	theme?: string;
	assets?: Record<string, string>;
	texts?: Record<string, string>;
}

export type MinigameInboundDiagnostic =
	| { kind: "message"; message: MinigameInboundMessage }
	| { kind: "undeclared_event"; eventKey: string; payload: Record<string, unknown> };

export interface MinigameFrameBox {
	width: number;
	height: number;
	scale: number;
}

/**
 * Renders the game at its exact declared fixed `baseWidth × baseHeight` (`scale = 1`) whenever
 * `(maxWidth, maxHeight)` accommodates it, and proportionally clamps (`scale < 1`) strictly when
 * the available physical screen or host viewport is smaller. Never stretches above 1:1.
 */
export function computeMinigameFrameBox(
	frame: MinigameFrameSpec,
	maxWidth: number,
	maxHeight: number,
): MinigameFrameBox {
	const baseW =
		Number.isFinite(frame.baseWidth) && frame.baseWidth > 0
			? frame.baseWidth
			: DEFAULT_MINIGAME_BASE_WIDTH;
	const baseH =
		Number.isFinite(frame.baseHeight) && frame.baseHeight > 0
			? frame.baseHeight
			: DEFAULT_MINIGAME_BASE_HEIGHT;
	const boundW = Math.max(MIN_MINIGAME_BOX_DIM, Number.isFinite(maxWidth) ? maxWidth : baseW);
	const boundH = Math.max(MIN_MINIGAME_BOX_DIM, Number.isFinite(maxHeight) ? maxHeight : baseH);
	const scale = Math.min(1, boundW / baseW, boundH / baseH);
	return {
		width: Math.max(MIN_MINIGAME_BOX_DIM, Math.floor(baseW * scale)),
		height: Math.max(MIN_MINIGAME_BOX_DIM, Math.floor(baseH * scale)),
		scale,
	};
}
