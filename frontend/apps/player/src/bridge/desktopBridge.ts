import { type Live2DClientRect, padClientRect } from "@muxiaokui/shared";

export interface MuxiaokuiDesktopBridgeInfo {
	runtime?: string;
	aec3?: boolean;
	mode?: string;
	role?: "stage" | "panel";
	transparent?: boolean;
	topmost?: boolean;
}

export type PetEdgeDockState = "normal" | "snapped_bottom" | "peek_left" | "peek_right";

export interface PetPhysicsBridgeEvent {
	kind?: string;
	tiltDeg?: number;
	dir?: number;
	speed?: number;
	dist?: number;
	caughtCount?: number;
	sessionId?: string;
	screenNormX?: number;
	reason?: string;
}

export interface PetShellStatusBridgeEvent {
	fullscreenFade?: boolean;
	clickThroughLocked?: boolean;
	ctrlOverride?: boolean;
	screenNormX?: number;
}

export interface PetWindow extends Window {
	__MUXIAOKUI_DESKTOP__?: MuxiaokuiDesktopBridgeInfo;
	__muxiaokuiPetGaze?: (nx: number, ny: number) => void;
	__muxiaokuiPetHover?: (inside: boolean) => void;
	__muxiaokuiPetEdgeState?: (state: string) => void;
	__muxiaokuiPetPanelClosed?: (reason: string) => void;
	__muxiaokuiPanelHostClosed?: (reason: string) => void;
	__muxiaokuiPetViewportSync?: () => void;
	__muxiaokuiPetPhysics?: (ev: PetPhysicsBridgeEvent) => void;
	__muxiaokuiPetShellStatus?: (st: PetShellStatusBridgeEvent) => void;
	chrome?: {
		webview?: {
			postMessage?: (message: string) => void;
		};
	};
}

export interface PetContextMenuState {
	x: number;
	y: number;
	seq: number;
}

export const PET_EDGE_SNAP_STORAGE_KEY = "muxiaokui.pet.edgeSnap";
export const PET_EDGE_PEEK_STORAGE_KEY = "muxiaokui.pet.edgePeek";
export const PET_FULLSCREEN_FADE_STORAGE_KEY = "muxiaokui.pet.fullscreenFade";
export const PET_GLOBAL_MUTED_STORAGE_KEY = "muxiaokui.pet.globalMuted";
export const PET_VOICE_CUES_STORAGE_KEY = "muxiaokui.pet.voiceCues";

export function readStoredBoolean(key: string, defaultValue: boolean): boolean {
	if (typeof window === "undefined") {
		return defaultValue;
	}
	try {
		const raw = window.localStorage.getItem(key);
		if (raw === null) {
			return defaultValue;
		}
		if (raw === "false" || raw === "0") {
			return false;
		}
		if (raw === "true" || raw === "1") {
			return true;
		}
		return defaultValue;
	} catch {
		return defaultValue;
	}
}

export function writeStoredBoolean(key: string, value: boolean): void {
	if (typeof window === "undefined") {
		return;
	}
	try {
		window.localStorage.setItem(key, value ? "true" : "false");
	} catch {
		// Ignore storage quota or private-mode restrictions.
	}
}

export function getDesktopBridgeInfo(): MuxiaokuiDesktopBridgeInfo | undefined {
	if (typeof window === "undefined") {
		return undefined;
	}
	return (window as PetWindow).__MUXIAOKUI_DESKTOP__;
}

export function isCompanionPanelView(): boolean {
	if (typeof window === "undefined") {
		return false;
	}
	const info = (window as PetWindow).__MUXIAOKUI_DESKTOP__;
	if (info?.role === "panel") {
		return true;
	}
	try {
		const params = new URLSearchParams(window.location.search);
		return params.get("view") === "panel";
	} catch {
		return false;
	}
}

export function postPetBridgeMessage(payload: Record<string, unknown>): void {
	if (typeof window === "undefined") {
		return;
	}
	const w = window as PetWindow;
	if (w.__MUXIAOKUI_DESKTOP__?.mode !== "pet") {
		return;
	}
	const post = w.chrome?.webview?.postMessage;
	if (typeof post === "function") {
		post(JSON.stringify(payload));
	}
}

export function openExternalUrl(url: string): void {
	if (typeof window === "undefined") {
		return;
	}
	const trimmed = url.trim();
	if (!/^https:\/\//i.test(trimmed)) {
		return;
	}
	if ((window as PetWindow).__MUXIAOKUI_DESKTOP__?.mode === "pet") {
		postPetBridgeMessage({ type: "pet-open-url", url: trimmed });
		return;
	}
	window.open(trimmed, "_blank", "noopener,noreferrer");
}

export function padUnscaledElementHitRect(
	el: HTMLElement | null,
	padPx: number,
): Live2DClientRect | null {
	if (!el) {
		return null;
	}
	const r = el.getBoundingClientRect();
	if (!(r.width > 0 && r.height > 0)) {
		return null;
	}
	const elW = Math.max(r.width, el.offsetWidth);
	const elH = Math.max(r.height, el.offsetHeight);
	const cx = r.left + r.width * 0.5;
	const cy = r.top + r.height * 0.5;
	return padClientRect(
		{
			left: cx - elW * 0.5,
			top: cy - elH * 0.5,
			width: elW,
			height: elH,
		},
		padPx,
	);
}
