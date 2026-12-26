import {
	type CompanionApiClient,
	type CompanionFeatureFlags,
	type CompanionFeatureKey,
	type CompanionFeatureLocks,
	DEFAULT_COMPANION_FEATURES,
	type UpdateCompanionFeaturesRequest,
	findBlockedCompanionFeatureLock,
} from "@muxiaokui/shared";
import type { StoreApi } from "zustand";
import type { PlayerStore } from "../store/usePlayerStore.ts";

export interface CompanionFeatureControllerHooks {
	syncDerivedUiForFeatures: (flags: CompanionFeatureFlags) => void;
	ensureAdvancedEnvChecked: (opts?: { showOnboardingIfMissing?: boolean }) => Promise<void>;
	syncCompanionStateSnapshot: (opts?: { includeSensory?: boolean }) => Promise<void>;
}

export interface CompanionFeatureControllerDeps {
	api: Pick<CompanionApiClient, "updateCompanionFeatures" | "getCompanionFeatures">;
	store: StoreApi<PlayerStore>;
	showPetToast: (text: string, durationMs?: number) => void;
	getHooks: () => CompanionFeatureControllerHooks;
}

const EMPTY_LOCKS: CompanionFeatureLocks = {
	aiChat: { locked: false, pendingLabel: null, reason: null, tone: null },
	voiceSpeak: { locked: false, pendingLabel: null, reason: null, tone: null },
	voiceCall: { locked: false, pendingLabel: null, reason: null, tone: null },
};

export class CompanionFeatureController {
	private readonly deps: CompanionFeatureControllerDeps;
	private featureLocks: CompanionFeatureLocks = EMPTY_LOCKS;
	private syncedFeatures: CompanionFeatureFlags = DEFAULT_COMPANION_FEATURES;
	private featuresWriteChain: Promise<void> = Promise.resolve();
	private hasLocalFeatureMutation = false;
	private pendingFeatureWrites = 0;
	private writingFeatureCounts: Record<CompanionFeatureKey, number> = {
		aiChat: 0,
		voiceSpeak: 0,
		voiceCall: 0,
	};
	private disposed = false;

	constructor(deps: CompanionFeatureControllerDeps) {
		this.deps = deps;
	}

	mount(): void {
		this.disposed = false;
	}

	dispose(): void {
		this.disposed = true;
	}

	setFeatureLocks(locks: CompanionFeatureLocks): void {
		this.featureLocks = locks;
	}

	getFeatureLocks(): CompanionFeatureLocks {
		return this.featureLocks;
	}

	isWritePending(): boolean {
		return this.pendingFeatureWrites > 0;
	}

	hasLocalMutation(): boolean {
		return this.hasLocalFeatureMutation;
	}

	getSyncedFeatures(): CompanionFeatureFlags {
		return this.syncedFeatures;
	}

	setSyncedFeatures(flags: CompanionFeatureFlags): void {
		this.syncedFeatures = flags;
	}

	private syncWritingFeaturesState(): void {
		const active: CompanionFeatureKey[] = [];
		if (this.writingFeatureCounts.aiChat > 0) active.push("aiChat");
		if (this.writingFeatureCounts.voiceSpeak > 0) active.push("voiceSpeak");
		if (this.writingFeatureCounts.voiceCall > 0) active.push("voiceCall");
		this.deps.store.getState().setField("writingFeatures", active);
	}

	private releaseMutatedFeatures(keys: CompanionFeatureKey[]): void {
		for (const k of keys) {
			this.writingFeatureCounts[k] = Math.max(0, this.writingFeatureCounts[k] - 1);
		}
		this.syncWritingFeaturesState();
	}

	// Serialized partial-PATCH writer with resource-lifecycle lock protection against rapid repeat toggling.
	updateFeatures(
		patch: UpdateCompanionFeaturesRequest,
		opts?: { fromVoiceCallCoordinator?: boolean },
	): Promise<CompanionFeatureFlags | null> {
		const effectivePatch: UpdateCompanionFeaturesRequest = {};
		if (patch.aiChatEnabled !== undefined) effectivePatch.aiChatEnabled = patch.aiChatEnabled;
		if (patch.voiceSpeakEnabled !== undefined) {
			effectivePatch.voiceSpeakEnabled = patch.voiceSpeakEnabled;
		}
		if (patch.voiceCallEnabled !== undefined) {
			effectivePatch.voiceCallEnabled = patch.voiceCallEnabled;
		}
		if (patch.sessionRolloverMode !== undefined) {
			effectivePatch.sessionRolloverMode = patch.sessionRolloverMode;
		}

		const store = this.deps.store.getState();
		if (
			effectivePatch.aiChatEnabled === undefined &&
			effectivePatch.voiceSpeakEnabled === undefined &&
			effectivePatch.voiceCallEnabled === undefined &&
			effectivePatch.sessionRolloverMode === undefined
		) {
			return Promise.resolve(store.companionFeatures);
		}

		const prev = store.companionFeatures;
		const optimistic: CompanionFeatureFlags = {
			...prev,
			aiChatEnabled: effectivePatch.aiChatEnabled ?? prev.aiChatEnabled,
			voiceSpeakEnabled: effectivePatch.voiceSpeakEnabled ?? prev.voiceSpeakEnabled,
			voiceCallEnabled: effectivePatch.voiceCallEnabled ?? prev.voiceCallEnabled,
			...(effectivePatch.sessionRolloverMode !== undefined
				? { sessionRolloverMode: effectivePatch.sessionRolloverMode }
				: {}),
		};

		if (
			optimistic.aiChatEnabled === prev.aiChatEnabled &&
			optimistic.voiceSpeakEnabled === prev.voiceSpeakEnabled &&
			optimistic.voiceCallEnabled === prev.voiceCallEnabled &&
			optimistic.sessionRolloverMode === prev.sessionRolloverMode
		) {
			return Promise.resolve(prev);
		}

		const blockedLock = findBlockedCompanionFeatureLock(prev, optimistic, this.featureLocks, {
			allowVoiceCallTransition: opts?.fromVoiceCallCoordinator,
		});
		if (blockedLock) {
			this.deps.showPetToast(blockedLock.reason || "功能正在切换中，请稍候完成后再试");
			return Promise.resolve(null);
		}

		this.hasLocalFeatureMutation = true;
		this.pendingFeatureWrites += 1;
		store.patch({ initialFeaturesLoaded: true, featureWriteInFlight: true });

		const mutatedFeatures: CompanionFeatureKey[] = [];
		if (
			effectivePatch.aiChatEnabled !== undefined &&
			effectivePatch.aiChatEnabled !== prev.aiChatEnabled
		) {
			mutatedFeatures.push("aiChat");
		}
		if (
			effectivePatch.voiceSpeakEnabled !== undefined &&
			effectivePatch.voiceSpeakEnabled !== prev.voiceSpeakEnabled
		) {
			mutatedFeatures.push("voiceSpeak");
		}
		if (
			effectivePatch.voiceCallEnabled !== undefined &&
			effectivePatch.voiceCallEnabled !== prev.voiceCallEnabled
		) {
			mutatedFeatures.push("voiceCall");
		}
		for (const k of mutatedFeatures) {
			this.writingFeatureCounts[k] += 1;
		}
		this.syncWritingFeaturesState();

		store.setField("companionFeatures", optimistic);
		this.deps.getHooks().syncDerivedUiForFeatures(optimistic);

		const runWrite = async (): Promise<CompanionFeatureFlags | null> => {
			try {
				const saved = await this.deps.api.updateCompanionFeatures(effectivePatch);
				if (this.disposed) {
					return null;
				}
				const prevSynced = this.syncedFeatures;
				this.syncedFeatures = saved;
				this.pendingFeatureWrites = Math.max(0, this.pendingFeatureWrites - 1);
				this.releaseMutatedFeatures(mutatedFeatures);
				const hooks = this.deps.getHooks();
				if (this.pendingFeatureWrites === 0) {
					this.deps.store
						.getState()
						.patch({ featureWriteInFlight: false, companionFeatures: saved });
					hooks.syncDerivedUiForFeatures(saved);
				}

				const turnedOnChat = !prevSynced.aiChatEnabled && saved.aiChatEnabled;
				const turnedOnSpeak = !prevSynced.voiceSpeakEnabled && saved.voiceSpeakEnabled;
				const turnedOnCall = !prevSynced.voiceCallEnabled && saved.voiceCallEnabled;
				const voiceToggled =
					prevSynced.voiceSpeakEnabled !== saved.voiceSpeakEnabled ||
					prevSynced.voiceCallEnabled !== saved.voiceCallEnabled;

				if (turnedOnChat || turnedOnSpeak || turnedOnCall) {
					void hooks.ensureAdvancedEnvChecked({ showOnboardingIfMissing: true });
				}
				if (voiceToggled) {
					this.deps.store.getState().setField("bubbleActive", true);
				}
				void hooks.syncCompanionStateSnapshot({ includeSensory: turnedOnSpeak || turnedOnCall });
				return saved;
			} catch (err) {
				if (this.disposed) {
					return null;
				}
				this.pendingFeatureWrites = Math.max(0, this.pendingFeatureWrites - 1);
				this.releaseMutatedFeatures(mutatedFeatures);
				if (this.pendingFeatureWrites === 0) {
					this.deps.store.getState().setField("featureWriteInFlight", false);
				}
				this.deps.showPetToast(err instanceof Error ? err.message : "切换功能开关失败");
				let authoritative = this.syncedFeatures;
				try {
					const fetched = await this.deps.api.getCompanionFeatures();
					if (this.disposed) {
						return null;
					}
					authoritative = fetched;
					this.syncedFeatures = authoritative;
				} catch {
					// Keep last confirmed snapshot if re-fetch also fails.
				}
				if (!this.disposed && this.pendingFeatureWrites === 0) {
					this.deps.store.getState().setField("companionFeatures", authoritative);
					this.deps.getHooks().syncDerivedUiForFeatures(authoritative);
				}
				void this.deps.getHooks().syncCompanionStateSnapshot();
				return null;
			}
		};

		const resultPromise = this.featuresWriteChain.then(runWrite, runWrite);
		this.featuresWriteChain = resultPromise.then(
			() => undefined,
			() => undefined,
		);
		return resultPromise;
	}
}

/** Whether player runtime/env state should be resynced on SSE events, focus and reconnect. */
export function shouldSyncPlayerRuntimeState(
	features: Pick<CompanionFeatureFlags, "aiChatEnabled" | "voiceSpeakEnabled" | "voiceCallEnabled">,
	bootstrapActive: boolean,
	railPanelOpen: boolean,
): boolean {
	return (
		features.aiChatEnabled ||
		features.voiceSpeakEnabled ||
		features.voiceCallEnabled ||
		bootstrapActive ||
		railPanelOpen
	);
}

/** Opening the model hub before env was ever fetched (all switches off) must trigger GET /api/env. */
export function shouldRefreshEnvOnRailOpen(railPanelOpen: boolean, envLoaded: boolean): boolean {
	return railPanelOpen && !envLoaded;
}
