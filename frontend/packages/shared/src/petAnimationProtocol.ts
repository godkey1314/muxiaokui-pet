export type PetAnimationKind = "pose_override" | "prop_overlay" | "live2d_performance";
export type PetMotionStyle = "none" | "float" | "orbit" | "shake" | "pop";
export type PetStageEffect = "none" | "head_wobble" | "bounce" | "shake";

export interface PetLive2DPerformanceSpec {
	expression?: string;
	motionGroup?: string;
	motionLoop?: boolean;
}

export interface PetAnimationPlacement {
	offsetX: number;
	offsetY: number;
	scale: number;
	rotation: number;
	motionStyle?: PetMotionStyle;
}

export interface PetAssetFrameView {
	filename: string;
	url: string;
	mimeType: string;
	width: number;
	height: number;
	sizeBytes: number;
}

export interface PetAnimationView {
	id: string;
	name: string;
	description: string;
	builtin: boolean;
	kind: PetAnimationKind;
	fps: number;
	loop: boolean;
	fadeMs: number;
	placement: PetAnimationPlacement;
	frameCount: number;
	frames: PetAssetFrameView[];
	versionTag: string;
	live2d?: PetLive2DPerformanceSpec;
	stageEffect?: PetStageEffect;
	propOverlayIds?: string[];
	mirrorOnMove?: boolean;
}

export interface PetAnimationListResponse {
	petAssetsDir: string;
	items: PetAnimationView[];
}

export interface CreateLive2DPerformanceRequest {
	id?: string;
	name: string;
	description?: string;
	kind: "live2d_performance";
	live2d?: PetLive2DPerformanceSpec;
	stageEffect?: PetStageEffect;
	propOverlayIds?: string[];
}

export interface UpdatePetAnimationRequest {
	name?: string;
	description?: string;
	kind?: PetAnimationKind;
	fps?: number;
	loop?: boolean;
	fadeMs?: number;
	placement?: PetAnimationPlacement;
	live2d?: PetLive2DPerformanceSpec;
	stageEffect?: PetStageEffect;
	propOverlayIds?: string[];
	mirrorOnMove?: boolean;
}

export interface PetAssetDeleteResponse {
	status: string;
	id: string;
}
