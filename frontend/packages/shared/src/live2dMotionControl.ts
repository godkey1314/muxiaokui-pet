/**
 * Pure Cubism 4 motion-playback, priority, and full-model parameter-reset control helpers
 * (zero PixiJS / DOM / React dependencies).
 */

export const LIVE2D_MOTION_PRIORITY_IDLE = 1;
export const LIVE2D_MOTION_PRIORITY_FORCE = 3;

export interface ResettableExpressionManagerLike {
	defaultExpression: unknown;
	currentExpression: unknown;
	reserveExpressionIndex: number;
	resetExpression: () => void;
}

export interface ActiveMotionManagerLike {
	playing?: boolean;
	state?: {
		currentGroup?: string | null;
	} | null;
}

export interface Live2DMotionCoreModelLike {
	getModel?: () =>
		| {
				parameters?: {
					ids?: readonly string[];
				};
		  }
		| null
		| undefined;
	getParameterCount?: () => number;
	getParameterIndex?: (parameterId: string) => number;
	getParameterDefaultValue?: (parameterIndex: number) => number;
	setParameterValueByIndex?: (parameterIndex: number, value: number, weight?: number) => void;
	setParameterValueById?: (parameterId: string, value: number, weight?: number) => void;
	saveParameters?: () => void;
	loadParameters?: () => void;
}

export interface Live2DMotionStateLike {
	currentGroup?: string | null;
	currentIndex?: number;
	currentPriority: number;
	reservedGroup?: string | null;
	reservedIndex?: number;
	reservedIdleGroup?: string | null;
	reservedIdleIndex?: number;
}

export interface Live2DMotionManagerLike {
	definitions?: Record<string, readonly unknown[] | undefined>;
	motionGroups?: Record<string, readonly (unknown | null | undefined)[] | undefined>;
	groups?: {
		idle?: string | null;
	};
	state?: Live2DMotionStateLike | null;
	playing?: boolean;
	stopAllMotions?: () => void;
}

export interface Live2DMotionPlayableModelLike<TPriority extends number = number> {
	motion: (group: string, index?: number, priority?: TPriority) => Promise<boolean>;
	internalModel?: {
		coreModel?: Live2DMotionCoreModelLike | null;
		motionManager?: Live2DMotionManagerLike | null;
	} | null;
}

export interface Live2DMotionPlayPlan<TPriority extends number = number> {
	readonly isIdle: boolean;
	readonly priority: TPriority;
	readonly resolvedIndex: number | undefined;
	readonly stopBeforeStart: boolean;
}

export interface PlayLive2DMotionOptions<TPriority extends number = number> {
	readonly availableParamIds?: ReadonlySet<string> | null;
	readonly priorities?: { readonly idle: TPriority; readonly force: TPriority };
	/** Returns true when this request is still the latest active request on the current model. */
	readonly isRequestCurrent?: () => boolean;
}

/**
 * Resets a Cubism ExpressionManager back to defaultExpression while also clearing
 * `currentExpression` and `reserveExpressionIndex`, preventing pixi-live2d-display from
 * restoring the previous expression after motions or ignoring re-selection of the same expression.
 */
export function resetLive2DExpressionManager(
	expressionManager: ResettableExpressionManagerLike | null | undefined,
): boolean {
	if (!expressionManager) {
		return false;
	}
	expressionManager.reserveExpressionIndex = -1;
	expressionManager.currentExpression = expressionManager.defaultExpression;
	expressionManager.resetExpression();
	return true;
}

/**
 * Reads the currently active motion group from a Cubism MotionManager, or returns null
 * when no motion is actively playing.
 */
export function readActiveMotionGroup(
	motionManager: ActiveMotionManagerLike | null | undefined,
): string | null {
	if (!motionManager || !motionManager.playing) {
		return null;
	}
	const group = motionManager.state?.currentGroup?.trim() ?? "";
	return group.length > 0 ? group : null;
}

/**
 * Determines whether a motion group name represents an idle group, matching standard `"Idle"`
 * (case-insensitive) as well as any custom `motionManager.groups.idle` configuration.
 */
export function isIdleMotionGroup(group: string, idleGroupName?: string | null): boolean {
	const trimmed = group.trim();
	if (!trimmed) {
		return false;
	}
	if (/^idle$/i.test(trimmed)) {
		return true;
	}
	const configured = idleGroupName?.trim();
	return Boolean(configured && configured.toLowerCase() === trimmed.toLowerCase());
}

/**
 * Returns true when a non-idle motion with priority above IDLE is currently active.
 */
export function isHighPriorityMotionActive(
	motionManager: Live2DMotionManagerLike | null | undefined,
): boolean {
	const state = motionManager?.state;
	if (!state) {
		return false;
	}
	const group = state.currentGroup?.trim() ?? "";
	return (
		state.currentPriority > LIVE2D_MOTION_PRIORITY_IDLE &&
		group.length > 0 &&
		!isIdleMotionGroup(group, motionManager?.groups?.idle)
	);
}

function resolveAllModelParamIds(
	coreModel: Live2DMotionCoreModelLike,
	availableParamIds?: ReadonlySet<string> | null,
): readonly string[] {
	if (availableParamIds && availableParamIds.size > 0) {
		return Array.from(availableParamIds);
	}
	const rawIds = coreModel.getModel?.()?.parameters?.ids;
	if (Array.isArray(rawIds) && rawIds.length > 0) {
		return rawIds;
	}
	return [];
}

function readParameterDefaultValueById(
	coreModel: Live2DMotionCoreModelLike,
	paramId: string,
): number {
	if (
		typeof coreModel.getParameterIndex !== "function" ||
		typeof coreModel.getParameterDefaultValue !== "function" ||
		typeof coreModel.getParameterCount !== "function"
	) {
		return 0;
	}
	const count = coreModel.getParameterCount();
	const idx = coreModel.getParameterIndex(paramId);
	if (!Number.isInteger(idx) || idx < 0 || idx >= count) {
		return 0;
	}
	const raw = coreModel.getParameterDefaultValue(idx);
	return Number.isFinite(raw) ? raw : 0;
}

/**
 * Resets every authored `.moc3` parameter back to its Cubism default value and persists the
 * clean baseline into `saveParameters()` so `Cubism4InternalModel.update()`'s frame-end
 * `loadParameters()` rollback never resurrects stale motion curves (stand, limbs, mouth, torso,
 * eyes, or custom third-party rigs). Active expressions, eyeBlink, focus, breath, and lipSync
 * all apply after `saveParameters()` on the next frame and are unaffected.
 */
export function resetLive2DMotionParameters(
	coreModel: Live2DMotionCoreModelLike | null | undefined,
	availableParamIds?: ReadonlySet<string> | null,
): number {
	if (!coreModel) {
		return 0;
	}
	if (
		typeof coreModel.getParameterCount === "function" &&
		typeof coreModel.setParameterValueByIndex === "function"
	) {
		const count = coreModel.getParameterCount();
		if (!Number.isInteger(count) || count <= 0) {
			return 0;
		}
		coreModel.loadParameters?.();
		const hasDefaultReader = typeof coreModel.getParameterDefaultValue === "function";
		for (let i = 0; i < count; i += 1) {
			const raw = hasDefaultReader ? coreModel.getParameterDefaultValue?.(i) : 0;
			const defaultVal = raw !== undefined && Number.isFinite(raw) ? raw : 0;
			coreModel.setParameterValueByIndex(i, defaultVal, 1);
		}
		coreModel.saveParameters?.();
		return count;
	}

	if (typeof coreModel.setParameterValueById !== "function") {
		return 0;
	}
	const paramIds = resolveAllModelParamIds(coreModel, availableParamIds);
	if (paramIds.length === 0) {
		return 0;
	}
	coreModel.loadParameters?.();
	for (const paramId of paramIds) {
		const defaultVal = readParameterDefaultValueById(coreModel, paramId);
		coreModel.setParameterValueById(paramId, defaultVal, 1);
	}
	coreModel.saveParameters?.();
	return paramIds.length;
}

function collectPlayableMotionIndices(
	motionManager: Live2DMotionManagerLike | null | undefined,
	group: string,
): number[] {
	const defs = motionManager?.definitions?.[group];
	if (!Array.isArray(defs) || defs.length === 0) {
		return [];
	}
	const loaded = motionManager?.motionGroups?.[group];
	const indices: number[] = [];
	for (let i = 0; i < defs.length; i += 1) {
		if (loaded?.[i] !== null) {
			indices.push(i);
		}
	}
	return indices;
}

/**
 * Validates that the requested `(group, index)` points to at least one playable definition when
 * `motionManager.definitions` is available, preventing invalid indices or failed slots from
 * tearing down an already playing motion.
 */
export function hasPlayableMotionTarget(
	motionManager: Live2DMotionManagerLike | null | undefined,
	group: string,
	index?: number,
): boolean {
	const definitions = motionManager?.definitions;
	if (!definitions) {
		return true;
	}
	const defs = definitions[group];
	if (!Array.isArray(defs) || defs.length === 0) {
		return false;
	}
	const loaded = motionManager.motionGroups?.[group];
	if (index !== undefined) {
		return Number.isInteger(index) && index >= 0 && index < defs.length && loaded?.[index] !== null;
	}
	return collectPlayableMotionIndices(motionManager, group).length > 0;
}

function isGroupActiveInMotionState(
	state: Live2DMotionStateLike | null | undefined,
	group: string,
): boolean {
	if (!state) {
		return false;
	}
	return (
		state.currentGroup === group ||
		state.reservedGroup === group ||
		state.reservedIdleGroup === group
	);
}

/**
 * Computes how `Live2DStageEngine.playMotion` should drive `pixi-live2d-display`'s MotionManager:
 * - Idle motions always stop active motions first and play at `IDLE` priority (never `FORCE`),
 *   preventing looping idle clips from permanently deadlocking lower-priority motions.
 * - Single-file groups (or explicit indices) stop the active queue and play the explicit index
 *   so re-clicking a single-clip group like `Walk`/`Wave` mid-playback restarts from the beginning.
 * - Multi-file non-idle groups (e.g. `TapBody`) keep active state intact when re-triggering the
 *   same group so `startRandomMotion` excludes the currently playing index and stays non-repeating.
 */
export function resolveLive2DMotionPlan<TPriority extends number = number>(
	motionManager: Live2DMotionManagerLike | null | undefined,
	group: string,
	index?: number,
	priorities?: { readonly idle: TPriority; readonly force: TPriority },
): Live2DMotionPlayPlan<TPriority> {
	const idlePriority = (priorities?.idle ?? LIVE2D_MOTION_PRIORITY_IDLE) as TPriority;
	const forcePriority = (priorities?.force ?? LIVE2D_MOTION_PRIORITY_FORCE) as TPriority;
	const isIdle = isIdleMotionGroup(group, motionManager?.groups?.idle);
	const priority = isIdle ? idlePriority : forcePriority;

	if (index !== undefined) {
		return {
			isIdle,
			priority,
			resolvedIndex: index,
			stopBeforeStart: true,
		};
	}

	const playableIndices = collectPlayableMotionIndices(motionManager, group);
	if (playableIndices.length === 1) {
		return {
			isIdle,
			priority,
			resolvedIndex: playableIndices[0],
			stopBeforeStart: true,
		};
	}

	const sameGroupActive = isGroupActiveInMotionState(motionManager?.state, group);
	return {
		isIdle,
		priority,
		resolvedIndex: undefined,
		stopBeforeStart: isIdle || !sameGroupActive,
	};
}

function stopMotionManagerSilently(
	motionManager: Live2DMotionManagerLike | null | undefined,
): void {
	if (!motionManager) {
		return;
	}
	motionManager.stopAllMotions?.();
	// pixi-live2d-display's stopAllMotions() resets state & queue without clearing `playing`,
	// which would cause a frame ticking during async loadMotion() to emit a spurious `motionFinish`
	// with `currentGroup = undefined` and clear the incoming motion's UI badge.
	if (typeof motionManager.playing === "boolean") {
		motionManager.playing = false;
	}
}

/**
 * Immediately stops any active/queued Live2D motion without emitting a spurious `motionFinish`
 * and resets all `.moc3` motion parameters back to their default baseline.
 */
export function stopActiveLive2DMotion(
	model:
		| {
				readonly internalModel?: {
					readonly coreModel?: Live2DMotionCoreModelLike | null;
					readonly motionManager?: Live2DMotionManagerLike | null;
				} | null;
		  }
		| null
		| undefined,
	availableParamIds?: ReadonlySet<string> | null,
): void {
	const internal = model?.internalModel;
	if (!internal) {
		return;
	}
	stopMotionManagerSilently(internal.motionManager);
	resetLive2DMotionParameters(internal.coreModel, availableParamIds);
}

/**
 * Executes a motion transition against a Cubism 4 `Live2DModel`, validating the target before
 * stopping active playback, resetting all `.moc3` motion parameters across
 * `saveParameters()`/`loadParameters()`, applying Idle vs Force priority, and handling
 * single-file group replay.
 */
export async function playLive2DMotion<TPriority extends number = number>(
	model: Live2DMotionPlayableModelLike<TPriority>,
	group: string,
	index?: number,
	options: PlayLive2DMotionOptions<TPriority> = {},
): Promise<boolean> {
	const trimmed = group.trim();
	if (!trimmed) {
		return false;
	}
	const internal = model.internalModel;
	const motionManager = internal?.motionManager;
	if (!hasPlayableMotionTarget(motionManager, trimmed, index)) {
		return false;
	}
	const coreModel = internal?.coreModel;
	const plan = resolveLive2DMotionPlan(motionManager, trimmed, index, options.priorities);

	if (plan.stopBeforeStart) {
		stopMotionManagerSilently(motionManager);
		resetLive2DMotionParameters(coreModel, options.availableParamIds);
	}

	const started = await model.motion(trimmed, plan.resolvedIndex, plan.priority);
	if (started && (options.isRequestCurrent?.() ?? true)) {
		resetLive2DMotionParameters(coreModel, options.availableParamIds);
	}
	return started;
}
