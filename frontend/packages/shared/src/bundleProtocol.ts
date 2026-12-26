import type { CharacterPackView, Live2DModelView } from "./protocol.ts";

export interface BundleExportRequest {
	live2dModelId?: string;
	voicePackId?: string;
	personaName?: string;
	archiveName?: string;
	minigameIds?: string[];
	includePluginConfig?: boolean;
}

export interface BundleMinigameMeta {
	id: string;
	name: string;
	version?: string;
}

export interface BundleManifest {
	schemaVersion: number;
	name: string;
	createdAt?: string;
	includes: string[];
	live2d?: { id: string; name: string; description?: string };
	dshPersona?: { name: string };
	voicePack?: { id: string; name: string };
	minigames?: BundleMinigameMeta[];
}

/** Incremental import checklist returned by the Studio import preview panel. */
export interface BundleSelection {
	model?: boolean;
	items?: string[];
	animations?: string[];
	rules?: string[];
	stateVars?: string[];
	itemCategories?: string[];
	voiceGroups?: string[];
	voiceSlots?: string[];
	/** "<slot>/<lineId>" */
	voiceLines?: string[];
	minigames?: string[];
	/** "<gameId>/<eventKey>" */
	bindings?: string[];
	persona?: boolean;
	plugins?: boolean;
}

export type BundlePreviewStatus = "new" | "changed";

export interface BundlePreviewEntry {
	id: string;
	label: string;
	status: BundlePreviewStatus;
}

export interface BundlePreviewBinding {
	gameId: string;
	eventKey: string;
	mode: string;
	status: BundlePreviewStatus;
	missingRefs?: string[];
}

export interface BundlePreviewLive2D {
	id: string;
	name: string;
	exists: boolean;
	builtin?: boolean;
	modelChanged?: boolean;
	items?: BundlePreviewEntry[];
	animations?: BundlePreviewEntry[];
	rules?: BundlePreviewEntry[];
	stateVars?: BundlePreviewEntry[];
	itemCategories?: BundlePreviewEntry[];
	bindings?: BundlePreviewBinding[];
}

export interface BundlePreviewVoiceSlot {
	slot: string;
	label: string;
	status: BundlePreviewStatus;
}

export interface BundlePreviewVoiceLine {
	slotId: string;
	lineId: string;
	text: string;
	status: BundlePreviewStatus;
}

export interface BundlePreviewVoicePack {
	id: string;
	name: string;
	exists: boolean;
	groups?: BundlePreviewEntry[];
	slots?: BundlePreviewVoiceSlot[];
	lines?: BundlePreviewVoiceLine[];
}

export interface BundlePreviewMinigame {
	id: string;
	name: string;
	version: string;
	eventCount: number;
	exists: boolean;
	changed?: boolean;
}

export interface BundlePreviewPersona {
	name: string;
	exists: boolean;
}

export interface BundlePreviewPluginConfig {
	changed: boolean;
}

export interface BundlePreviewPlugins {
	fishMemory?: BundlePreviewPluginConfig;
}

export interface BundlePreviewResponse {
	detectedFormat: "bundle" | "raw-live2d" | "legacy-pack";
	manifest?: BundleManifest;
	live2d?: BundlePreviewLive2D;
	voicePack?: BundlePreviewVoicePack;
	minigames?: BundlePreviewMinigame[];
	persona?: BundlePreviewPersona;
	plugins?: BundlePreviewPlugins;
	warnings?: string[];
}

export interface BundleAppliedSummary {
	modelUpdated?: boolean;
	items?: string[];
	animations?: string[];
	rules?: string[];
	stateVars?: string[];
	itemCategories?: string[];
	voiceGroups?: string[];
	voiceSlots?: string[];
	voiceLines?: string[];
	minigames?: string[];
	bindings?: string[];
	skippedBindings?: string[];
	personaApplied?: boolean;
	pluginsApplied?: boolean;
}

export type BundleImportMode = "incremental" | "overwrite";

export interface BundleImportResult {
	detectedFormat: "bundle" | "raw-live2d" | "legacy-pack";
	includes: string[];
	live2d?: Live2DModelView;
	voicePack?: CharacterPackView;
	personaName?: string;
	personaStaged?: boolean;
	warnings?: string[];
	applied?: BundleAppliedSummary;
}
