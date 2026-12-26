/**
 * Pure state controller for looping non-Idle Live2D motions (zero PixiJS / DOM dependencies).
 *
 * Uses a monotonic generation token so any concurrent stop, motion switch, detach, or dispose
 * cleanly invalidates in-flight async replay attempts.
 */

import {
	type Live2DMotionPlayableModelLike,
	hasPlayableMotionTarget,
	isIdleMotionGroup,
	playLive2DMotion,
	resetLive2DMotionParameters,
	stopActiveLive2DMotion,
} from "./live2dMotionControl.ts";
export interface Live2DMotionLoopTarget {
	readonly group: string;
	readonly index?: number;
	readonly gen: number;
}

export class Live2DMotionLoopController {
	private target: Live2DMotionLoopTarget | null = null;
	private gen = 0;

	start(group: string, index?: number, idleGroupName?: string | null): number {
		const trimmed = group.trim();
		this.gen += 1;
		if (!trimmed || isIdleMotionGroup(trimmed, idleGroupName)) {
			this.target = null;
			return this.gen;
		}
		this.target = {
			group: trimmed,
			index,
			gen: this.gen,
		};
		return this.gen;
	}

	stop(): number {
		this.gen += 1;
		this.target = null;
		return this.gen;
	}

	getTarget(): Live2DMotionLoopTarget | null {
		if (!this.target) {
			return null;
		}
		return { ...this.target };
	}

	isLooping(): boolean {
		return this.target !== null;
	}

	isCurrentGen(gen: number): boolean {
		return this.target !== null && this.target.gen === gen;
	}

	shouldReplayOnFinish(finishedGroup?: string | null): Live2DMotionLoopTarget | null {
		if (!this.target) {
			return null;
		}
		const trimmed = finishedGroup?.trim() ?? "";
		if (trimmed.length === 0 || trimmed.toLowerCase() === this.target.group.toLowerCase()) {
			return { ...this.target };
		}
		return null;
	}
}

export interface ControlledLive2DMotionContext<TPriority extends number = number> {
	readonly model: Live2DMotionPlayableModelLike<TPriority>;
	readonly availableParamIds?: ReadonlySet<string> | null;
	readonly priorities?: { readonly idle: TPriority; readonly force: TPriority };
	readonly allocateRequestSeq: () => number;
	readonly isRequestSeqCurrent: (seq: number) => boolean;
}

/**
 * Plays a Live2D motion with optional non-Idle looping under a single loop controller.
 * - Non-loop calls and Idle-group calls (even if `loop: true`) always clear any prior loop target.
 * - In-flight async loads cancelled via `stop()` or superseded by another request are stopped and
 *   parameter-reset so stale clips never leak onto the stage.
 */
export async function playControlledLive2DMotion<TPriority extends number = number>(
	controller: Live2DMotionLoopController,
	ctx: ControlledLive2DMotionContext<TPriority>,
	group: string,
	index?: number,
	options?: { loop?: boolean },
): Promise<boolean> {
	const trimmed = group.trim();
	const motionManager = ctx.model.internalModel?.motionManager;
	const idleGroup = motionManager?.groups?.idle;
	const shouldLoop = Boolean(options?.loop) && !isIdleMotionGroup(trimmed, idleGroup);
	if (!shouldLoop) {
		controller.stop();
	}
	if (!trimmed || !hasPlayableMotionTarget(motionManager, trimmed, index)) {
		return false;
	}
	const loopGen = shouldLoop ? controller.start(trimmed, index, idleGroup) : null;
	const reqSeq = ctx.allocateRequestSeq();
	const isCurrent = () =>
		ctx.isRequestSeqCurrent(reqSeq) && (loopGen === null || controller.isCurrentGen(loopGen));
	try {
		const ok = await playLive2DMotion<TPriority>(ctx.model, trimmed, index, {
			availableParamIds: ctx.availableParamIds,
			priorities: ctx.priorities,
			isRequestCurrent: isCurrent,
		});
		if (loopGen !== null && !controller.isCurrentGen(loopGen)) {
			if (ok && ctx.isRequestSeqCurrent(reqSeq)) {
				stopActiveLive2DMotion(ctx.model, ctx.availableParamIds);
			}
			return false;
		}
		if (!ok && loopGen !== null && controller.isCurrentGen(loopGen)) {
			controller.stop();
		}
		return ok;
	} catch {
		if (loopGen !== null && controller.isCurrentGen(loopGen)) {
			controller.stop();
		}
		return false;
	}
}

/**
 * Handles Cubism `motionFinish`: when the loop controller matches `finishedGroup`, immediately
 * replays at `FORCE` priority without notifying external `onMotionFinish`; otherwise resets
 * non-Idle `.moc3` parameters and forwards `onMotionFinish`.
 */
export async function handleControlledMotionFinish<TPriority extends number = number>(
	controller: Live2DMotionLoopController,
	ctx: ControlledLive2DMotionContext<TPriority>,
	finishedGroup: string | null,
	onMotionFinish?: (group: string | null) => void,
): Promise<boolean> {
	const internal = ctx.model.internalModel;
	const replay = controller.shouldReplayOnFinish(finishedGroup);
	if (replay) {
		// Yield one microtask so pixi-live2d-display finishes `state.complete()` + auto-Idle
		// after emitting `motionFinish`; otherwise synchronous `model.motion()` gets wiped by `state.complete()`.
		await Promise.resolve();
		if (!controller.isCurrentGen(replay.gen)) {
			return false;
		}
		const reqSeq = ctx.allocateRequestSeq();
		let replayed = false;
		try {
			replayed = await playLive2DMotion<TPriority>(ctx.model, replay.group, replay.index, {
				availableParamIds: ctx.availableParamIds,
				priorities: ctx.priorities,
				isRequestCurrent: () =>
					ctx.isRequestSeqCurrent(reqSeq) && controller.isCurrentGen(replay.gen),
			});
		} catch {
			replayed = false;
		}
		if (!controller.isCurrentGen(replay.gen)) {
			if (replayed && ctx.isRequestSeqCurrent(reqSeq)) {
				stopActiveLive2DMotion(ctx.model, ctx.availableParamIds);
			}
			return false;
		}
		if (replayed) {
			return true;
		}
		controller.stop();
	}
	if (finishedGroup && !isIdleMotionGroup(finishedGroup, internal?.motionManager?.groups?.idle)) {
		resetLive2DMotionParameters(internal?.coreModel, ctx.availableParamIds);
	}
	onMotionFinish?.(finishedGroup);
	return false;
}
