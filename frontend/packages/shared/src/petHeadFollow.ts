import type { PetEquipSlot, PetItemAnchor, PetItemView } from "./protocol.ts";

export const PET_ASSET_OFFSET_MIN = -1;
export const PET_ASSET_OFFSET_MAX = 1;
export const PET_ASSET_SCALE_MIN = 0.1;
export const PET_ASSET_SCALE_MAX = 3;
export const PET_ASSET_ROTATION_MIN = -180;
export const PET_ASSET_ROTATION_MAX = 180;

export const DEFAULT_PET_ITEM_ANCHOR: PetItemAnchor = {
	offsetX: 0,
	offsetY: -0.35,
	scale: 0.65,
	rotation: 0,
};

export function clampPetAssetNum(value: number, min: number, max: number): number {
	const bounded = Math.max(min, Math.min(max, value));
	return bounded === 0 ? 0 : bounded;
}

export function normalizeFiniteOrDefault(
	value: number | undefined,
	min: number,
	max: number,
	fallback: number,
): number {
	if (value != null && Number.isFinite(value)) {
		return clampPetAssetNum(value, min, max);
	}
	return fallback;
}

export function safeFiniteNum(value: number, fallback = 0): number {
	return Number.isFinite(value) ? value : fallback;
}

function formatFixed2(value: number): string {
	const normalized = Math.abs(value) < 0.005 ? 0 : value;
	return normalized.toFixed(2);
}

export function normalizePetItemAnchor(raw?: Partial<PetItemAnchor> | null): PetItemAnchor {
	return {
		offsetX: normalizeFiniteOrDefault(
			raw?.offsetX,
			PET_ASSET_OFFSET_MIN,
			PET_ASSET_OFFSET_MAX,
			DEFAULT_PET_ITEM_ANCHOR.offsetX,
		),
		offsetY: normalizeFiniteOrDefault(
			raw?.offsetY,
			PET_ASSET_OFFSET_MIN,
			PET_ASSET_OFFSET_MAX,
			DEFAULT_PET_ITEM_ANCHOR.offsetY,
		),
		scale: normalizeFiniteOrDefault(
			raw?.scale,
			PET_ASSET_SCALE_MIN,
			PET_ASSET_SCALE_MAX,
			DEFAULT_PET_ITEM_ANCHOR.scale,
		),
		rotation: normalizeFiniteOrDefault(
			raw?.rotation,
			PET_ASSET_ROTATION_MIN,
			PET_ASSET_ROTATION_MAX,
			DEFAULT_PET_ITEM_ANCHOR.rotation,
		),
	};
}

export function getPetItemPrimaryImageUrl(item: PetItemView | null | undefined): string | null {
	const url = item?.frames?.[0]?.url?.trim() ?? "";
	return url.length > 0 ? url : null;
}

export interface Live2DHeadTransform {
	centerX: number;
	centerY: number;
	headWidth: number;
	headHeight: number;
	angleX: number;
	angleY: number;
	angleZ: number;
	breath: number;
	bodyAngleZ: number;
	bodyAngleX?: number;
	bodyAngleY?: number;
	stand?: number;
	armL?: number;
	armR?: number;
}

export interface PetHeadwearTransform {
	x: number;
	y: number;
	width: number;
	rotationDeg: number;
	cssTransform: string;
}

export interface Live2DHeadFollowProfile {
	/** Vertical offset of the head roll pivot relative to canvas center (fraction of headHeight, +down). */
	readonly neckPivotOffsetYRatio: number;
	readonly angleZDegRatio: number;
	readonly bodyZDegRatio: number;
	readonly bodyXDegRatio: number;
	readonly angleXShiftRatio: number;
	readonly angleYShiftRatio: number;
	readonly bodyXShiftRatio: number;
	readonly bodyYShiftRatio: number;
	readonly bodyZShiftRatio: number;
	readonly breathShiftRatio: number;
	/** Optional vertical lift of head/face slots at ParamStand=1 (fraction of headHeight, +up). */
	readonly standLiftRatio?: number;
	/** Shoulder pivot horizontal offset from model center (fraction of headWidth, magnitude for L/R). */
	readonly handShoulderOffsetXRatio?: number;
	/** Shoulder pivot vertical offset from model center (fraction of headHeight, +down). */
	readonly handShoulderOffsetYRatio?: number;
	/** Peak arm raise rotation in degrees when ParamArmL/R = +1. */
	readonly handArmRaiseDeg?: number;
	/** Peak arm tuck rotation in degrees when ParamArmL/R = -1. */
	readonly handArmTuckDeg?: number;
}

/**
 * Default head/body/arm follow geometry calibrated via Live2D Cubism Core WASM against
 * the built-in dual-posture Cubism 4 model (`live2d/muxiaokui`):
 * - neck roll pivot at +11.7% below canvas center, ParamAngleZ ±30 -> ±15°
 * - symmetric shoulder pivots at ±17.1% headWidth, +11.4% headHeight, ParamArm +1 -> 36°, -1 -> 22°
 * - ParamStand preserves Face_Base position (standLiftRatio 0); models with head lift can override.
 */
export const DEFAULT_HEAD_FOLLOW_PROFILE: Live2DHeadFollowProfile = {
	neckPivotOffsetYRatio: 0.117,
	angleZDegRatio: 0.5,
	bodyZDegRatio: 0.211,
	bodyXDegRatio: 0.104,
	angleXShiftRatio: 0.01,
	angleYShiftRatio: 0.006,
	bodyXShiftRatio: 0.023,
	bodyYShiftRatio: 0.0037,
	bodyZShiftRatio: 0.043,
	breathShiftRatio: 0.0131,
	standLiftRatio: 0,
	handShoulderOffsetXRatio: 0.171,
	handShoulderOffsetYRatio: 0.114,
	handArmRaiseDeg: 36,
	handArmTuckDeg: 22,
};

export interface HeadFollowOffsetResult {
	relX: number;
	relY: number;
	tiltDeg: number;
}

const HEAD_ANGLE_LIMIT_DEG = 45;

export function computeModelAnchoredOffset(
	restingRelX: number,
	restingRelY: number,
	head: Live2DHeadTransform,
	followHead: boolean,
	profile: Live2DHeadFollowProfile = DEFAULT_HEAD_FOLLOW_PROFILE,
): HeadFollowOffsetResult {
	const headWidth = Math.max(0, safeFiniteNum(head.headWidth));
	const headHeight = Math.max(0, safeFiniteNum(head.headHeight));
	const angleX = clampPetAssetNum(
		safeFiniteNum(head.angleX),
		-HEAD_ANGLE_LIMIT_DEG,
		HEAD_ANGLE_LIMIT_DEG,
	);
	const angleY = clampPetAssetNum(
		safeFiniteNum(head.angleY),
		-HEAD_ANGLE_LIMIT_DEG,
		HEAD_ANGLE_LIMIT_DEG,
	);
	const angleZ = clampPetAssetNum(
		safeFiniteNum(head.angleZ),
		-HEAD_ANGLE_LIMIT_DEG,
		HEAD_ANGLE_LIMIT_DEG,
	);
	const bodyAngleX = clampPetAssetNum(
		safeFiniteNum(head.bodyAngleX ?? 0),
		-HEAD_ANGLE_LIMIT_DEG,
		HEAD_ANGLE_LIMIT_DEG,
	);
	const bodyAngleY = clampPetAssetNum(
		safeFiniteNum(head.bodyAngleY ?? 0),
		-HEAD_ANGLE_LIMIT_DEG,
		HEAD_ANGLE_LIMIT_DEG,
	);
	const bodyAngleZ = clampPetAssetNum(
		safeFiniteNum(head.bodyAngleZ),
		-HEAD_ANGLE_LIMIT_DEG,
		HEAD_ANGLE_LIMIT_DEG,
	);
	const breath = clampPetAssetNum(safeFiniteNum(head.breath), 0, 1);
	const stand = clampPetAssetNum(safeFiniteNum(head.stand ?? 0), 0, 1);
	const standLiftRatio = safeFiniteNum(profile.standLiftRatio ?? 0);

	const bodyTiltDeg = bodyAngleZ * profile.bodyZDegRatio + bodyAngleX * profile.bodyXDegRatio;
	const bodyShiftX =
		(bodyAngleX / 10) * headWidth * profile.bodyXShiftRatio +
		(bodyAngleZ / 10) * headWidth * profile.bodyZShiftRatio;
	const bodyShiftY =
		-(bodyAngleY / 10) * headHeight * profile.bodyYShiftRatio -
		breath * headHeight * profile.breathShiftRatio;

	if (!followHead) {
		return {
			relX: restingRelX + bodyShiftX,
			relY: restingRelY + bodyShiftY,
			tiltDeg: bodyTiltDeg,
		};
	}

	const headRollDeg = angleZ * profile.angleZDegRatio;
	const pivotRelY = profile.neckPivotOffsetYRatio * headHeight;
	const headRollRad = (headRollDeg * Math.PI) / 180;
	const cosRoll = Math.cos(headRollRad);
	const sinRoll = Math.sin(headRollRad);
	const vecFromPivotY = restingRelY - pivotRelY;
	const orbitedRelX = restingRelX * cosRoll - vecFromPivotY * sinRoll;
	const orbitedRelY = pivotRelY + restingRelX * sinRoll + vecFromPivotY * cosRoll;

	const headShiftX = (angleX / 30) * headWidth * profile.angleXShiftRatio;
	const headShiftY =
		-(angleY / 30) * headHeight * profile.angleYShiftRatio - stand * headHeight * standLiftRatio;

	return {
		relX: orbitedRelX + headShiftX + bodyShiftX,
		relY: orbitedRelY + headShiftY + bodyShiftY,
		tiltDeg: headRollDeg + bodyTiltDeg,
	};
}

/**
 * Maps an equippable item anchor and real-time Cubism head/body/arm parameters into a stateless
 * GPU-accelerated CSS transform (`translate3d(...) translate(-50%, -50%) rotate(...)`).
 * - Head/face slots orbit rigidly around the neck pivot and honor optional stand lift.
 * - Hand slots orbit rigidly around the left/right shoulder pivot driven by ParamArmL/R plus torso sway.
 * - Back slots follow torso sway and breath only.
 */
export function computeHeadwearTransform(
	anchor: PetItemAnchor,
	head: Live2DHeadTransform,
	slot: PetEquipSlot = "head",
	profile: Live2DHeadFollowProfile = DEFAULT_HEAD_FOLLOW_PROFILE,
): PetHeadwearTransform {
	const normAnchor = normalizePetItemAnchor(anchor);
	const centerX = safeFiniteNum(head.centerX);
	const centerY = safeFiniteNum(head.centerY);
	const headWidth = Math.max(0, safeFiniteNum(head.headWidth));
	const headHeight = Math.max(0, safeFiniteNum(head.headHeight));
	const followHead = slot === "head" || slot === "face";

	let restingRelX = normAnchor.offsetX * headWidth;
	let restingRelY = normAnchor.offsetY * headHeight;
	let extraArmTiltDeg = 0;

	if (slot === "left_hand" || slot === "right_hand") {
		const isLeftArm = slot === "left_hand";
		const armVal = clampPetAssetNum(
			safeFiniteNum(isLeftArm ? (head.armL ?? 0) : (head.armR ?? 0)),
			-1,
			1,
		);
		if (Math.abs(armVal) > 1e-6) {
			const raiseDeg = safeFiniteNum(
				profile.handArmRaiseDeg ?? DEFAULT_HEAD_FOLLOW_PROFILE.handArmRaiseDeg ?? 36,
			);
			const tuckDeg = safeFiniteNum(
				profile.handArmTuckDeg ?? DEFAULT_HEAD_FOLLOW_PROFILE.handArmTuckDeg ?? 22,
			);
			const magDeg = armVal >= 0 ? armVal * raiseDeg : armVal * tuckDeg;
			// In CSS +Y-down coordinates, positive arm raise rotates viewer-left (ArmR) clockwise (+)
			// and viewer-right (ArmL) counter-clockwise (-).
			extraArmTiltDeg = isLeftArm ? -magDeg : magDeg;
			const shoulderXRatio = safeFiniteNum(
				profile.handShoulderOffsetXRatio ??
					DEFAULT_HEAD_FOLLOW_PROFILE.handShoulderOffsetXRatio ??
					0.171,
			);
			const shoulderYRatio = safeFiniteNum(
				profile.handShoulderOffsetYRatio ??
					DEFAULT_HEAD_FOLLOW_PROFILE.handShoulderOffsetYRatio ??
					0.114,
			);
			const pivotX = (isLeftArm ? shoulderXRatio : -shoulderXRatio) * headWidth;
			const pivotY = shoulderYRatio * headHeight;
			const rad = (extraArmTiltDeg * Math.PI) / 180;
			const cosA = Math.cos(rad);
			const sinA = Math.sin(rad);
			const dx = restingRelX - pivotX;
			const dy = restingRelY - pivotY;
			restingRelX = pivotX + dx * cosA - dy * sinA;
			restingRelY = pivotY + dx * sinA + dy * cosA;
		}
	}

	const offset = computeModelAnchoredOffset(restingRelX, restingRelY, head, followHead, profile);

	const x = centerX + offset.relX;
	const y = centerY + offset.relY;
	const rotationDeg = normAnchor.rotation + offset.tiltDeg + extraArmTiltDeg;
	const width = headWidth * normAnchor.scale;

	const cleanX = Math.abs(x) < 1e-9 ? 0 : x;
	const cleanY = Math.abs(y) < 1e-9 ? 0 : y;
	const cleanRot = Math.abs(rotationDeg) < 1e-9 ? 0 : rotationDeg;
	const cssTransform = `translate3d(${formatFixed2(cleanX)}px, ${formatFixed2(cleanY)}px, 0) translate(-50%, -50%) rotate(${formatFixed2(cleanRot)}deg)`;

	return {
		x: cleanX,
		y: cleanY,
		width,
		rotationDeg: cleanRot,
		cssTransform,
	};
}
