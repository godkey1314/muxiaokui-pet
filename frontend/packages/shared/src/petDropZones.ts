import {
	DEFAULT_HEAD_FOLLOW_PROFILE,
	type Live2DHeadTransform,
	clampPetAssetNum,
	computeModelAnchoredOffset,
	safeFiniteNum,
} from "./petHeadFollow.ts";
import type { PetConcreteDropZone, PetDropZone } from "./protocol.ts";

export const DEFAULT_PET_STAGE_VIEWPORT_W = 460;
export const DEFAULT_PET_STAGE_VIEWPORT_H = 620;
const PET_DROP_ZONE_TEASE_FAR_MULTIPLIER = 1.75;

export interface PetDropZoneGeometry {
	zone: PetConcreteDropZone;
	x: number;
	y: number;
	radius: number;
	distance: number;
	hit: boolean;
}

export interface PetDropZonesInput {
	clientX: number;
	clientY: number;
	head: Live2DHeadTransform | null;
	hostRect: { left: number; top: number } | null;
	modelBounds: { x: number; y: number; w: number; h: number } | null;
	viewportWidth?: number;
	viewportHeight?: number;
	preferredZone?: PetDropZone;
}

export interface PetDropZonesResult {
	normX: number;
	normY: number;
	head: PetDropZoneGeometry;
	mouth: PetDropZoneGeometry;
	body: PetDropZoneGeometry;
	matchedZone: PetConcreteDropZone | null;
	hitAny: boolean;
	farFromPreferred: boolean;
}

function makeDropZoneGeometry(
	zone: PetConcreteDropZone,
	x: number,
	y: number,
	radius: number,
	clientX: number,
	clientY: number,
): PetDropZoneGeometry {
	const cleanX = x === 0 ? 0 : x;
	const cleanY = y === 0 ? 0 : y;
	const distance = Math.hypot(clientX - cleanX, clientY - cleanY);
	return {
		zone,
		x: cleanX,
		y: cleanY,
		radius,
		distance,
		hit: distance <= radius,
	};
}

/**
 * Resolves viewport client hit zones (`head`, `mouth`, `body`) plus normalized gaze tracking
 * vector and teasing-withdrawal distance scaled proportionally to the rendered Live2D character.
 */
export function computePetDropZones(input: PetDropZonesInput): PetDropZonesResult {
	const clientX = safeFiniteNum(input.clientX);
	const clientY = safeFiniteNum(input.clientY);
	const vpW =
		input.viewportWidth != null && Number.isFinite(input.viewportWidth) && input.viewportWidth > 0
			? input.viewportWidth
			: DEFAULT_PET_STAGE_VIEWPORT_W;
	const vpH =
		input.viewportHeight != null &&
		Number.isFinite(input.viewportHeight) &&
		input.viewportHeight > 0
			? input.viewportHeight
			: DEFAULT_PET_STAGE_VIEWPORT_H;

	const head = input.head;
	const hostRect = input.hostRect;
	const bounds = input.modelBounds;

	let centerX: number;
	let centerY: number;
	let refW: number;
	let refH: number;
	let headX: number;
	let headY: number;
	let headRadius: number;
	let mouthX: number;
	let mouthY: number;
	let mouthRadius: number;
	let bodyX: number;
	let bodyY: number;
	let bodyRadius: number;

	if (
		head &&
		Number.isFinite(head.centerX) &&
		Number.isFinite(head.centerY) &&
		Number.isFinite(head.headWidth) &&
		Number.isFinite(head.headHeight) &&
		head.headWidth > 0 &&
		head.headHeight > 0 &&
		hostRect &&
		Number.isFinite(hostRect.left) &&
		Number.isFinite(hostRect.top)
	) {
		const baseX = hostRect.left + safeFiniteNum(head.centerX);
		const baseY = hostRect.top + safeFiniteNum(head.centerY);
		const refSize = Math.max(head.headWidth, head.headHeight);
		const centerOffset = computeModelAnchoredOffset(
			0,
			-head.headHeight * 0.04,
			head,
			true,
			DEFAULT_HEAD_FOLLOW_PROFILE,
		);
		const headOffset = computeModelAnchoredOffset(
			0,
			-head.headHeight * 0.3,
			head,
			true,
			DEFAULT_HEAD_FOLLOW_PROFILE,
		);
		const mouthOffset = computeModelAnchoredOffset(
			0,
			head.headHeight * 0.005,
			head,
			true,
			DEFAULT_HEAD_FOLLOW_PROFILE,
		);
		const bodyOffset = computeModelAnchoredOffset(
			0,
			head.headHeight * 0.3,
			head,
			false,
			DEFAULT_HEAD_FOLLOW_PROFILE,
		);

		centerX = baseX + centerOffset.relX;
		centerY = baseY + centerOffset.relY;
		refW = Math.max(80, refSize * 0.55);
		refH = Math.max(80, refSize * 0.55);

		headX = baseX + headOffset.relX;
		headY = baseY + headOffset.relY;
		headRadius = clampPetAssetNum(refSize * 0.26, 32, 108);

		mouthX = baseX + mouthOffset.relX;
		mouthY = baseY + mouthOffset.relY;
		mouthRadius = clampPetAssetNum(refSize * 0.22, 28, 96);

		bodyX = baseX + bodyOffset.relX;
		bodyY = baseY + bodyOffset.relY;
		bodyRadius = clampPetAssetNum(refSize * 0.3, 38, 130);
	} else if (
		bounds &&
		Number.isFinite(bounds.x) &&
		Number.isFinite(bounds.y) &&
		Number.isFinite(bounds.w) &&
		Number.isFinite(bounds.h) &&
		bounds.w > 0 &&
		bounds.h > 0
	) {
		const refSize = Math.max(bounds.w, bounds.h);
		centerX = bounds.x + bounds.w * 0.5;
		centerY = bounds.y + bounds.h * 0.46;
		refW = Math.max(80, bounds.w * 0.72);
		refH = Math.max(80, bounds.h * 0.6);

		headX = bounds.x + bounds.w * 0.5;
		headY = bounds.y + bounds.h * 0.24;
		headRadius = clampPetAssetNum(refSize * 0.22, 32, 108);

		mouthX = bounds.x + bounds.w * 0.5;
		mouthY = bounds.y + bounds.h * 0.44;
		mouthRadius = clampPetAssetNum(refSize * 0.2, 28, 96);

		bodyX = bounds.x + bounds.w * 0.5;
		bodyY = bounds.y + bounds.h * 0.68;
		bodyRadius = clampPetAssetNum(refSize * 0.28, 38, 130);
	} else {
		centerX = vpW * 0.5;
		centerY = vpH * 0.48;
		refW = Math.max(120, vpW * 0.36);
		refH = Math.max(120, vpH * 0.36);

		headX = vpW * 0.5;
		headY = vpH * 0.3;
		headRadius = 58;

		mouthX = vpW * 0.5;
		mouthY = vpH * 0.48;
		mouthRadius = 52;

		bodyX = vpW * 0.5;
		bodyY = vpH * 0.68;
		bodyRadius = 68;
	}

	const normX = clampPetAssetNum((clientX - centerX) / refW, -1, 1);
	const normY = clampPetAssetNum((clientY - centerY) / refH, -1, 1);

	const headZone = makeDropZoneGeometry("head", headX, headY, headRadius, clientX, clientY);
	const mouthZone = makeDropZoneGeometry("mouth", mouthX, mouthY, mouthRadius, clientX, clientY);
	const bodyZone = makeDropZoneGeometry("body", bodyX, bodyY, bodyRadius, clientX, clientY);
	const zonesByKey: Record<PetConcreteDropZone, PetDropZoneGeometry> = {
		head: headZone,
		mouth: mouthZone,
		body: bodyZone,
	};

	const pref = input.preferredZone;
	let matchedZone: PetConcreteDropZone | null = null;
	if (pref && pref !== "any" && zonesByKey[pref].hit) {
		matchedZone = pref;
	} else {
		const hitList = [headZone, mouthZone, bodyZone].filter((z) => z.hit);
		if (hitList.length > 0) {
			hitList.sort((a, b) => a.distance / a.radius - b.distance / b.radius);
			matchedZone = hitList[0].zone;
		}
	}

	const hitAny = matchedZone !== null;
	let farFromPreferred: boolean;
	if (pref && pref !== "any") {
		const target = zonesByKey[pref];
		farFromPreferred = target.distance >= target.radius * PET_DROP_ZONE_TEASE_FAR_MULTIPLIER;
	} else {
		farFromPreferred =
			headZone.distance >= headZone.radius * PET_DROP_ZONE_TEASE_FAR_MULTIPLIER &&
			mouthZone.distance >= mouthZone.radius * PET_DROP_ZONE_TEASE_FAR_MULTIPLIER &&
			bodyZone.distance >= bodyZone.radius * PET_DROP_ZONE_TEASE_FAR_MULTIPLIER;
	}

	return {
		normX,
		normY,
		head: headZone,
		mouth: mouthZone,
		body: bodyZone,
		matchedZone,
		hitAny,
		farFromPreferred,
	};
}
