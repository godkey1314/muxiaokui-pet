import {
	PET_STATE_VARS_MAX_COUNT,
	type PetInteractionRule,
	type PetItemCategorySpec,
	type PetRuleListResponse,
	type PetStateVarSpec,
	type StudioApiClient,
	isValidRuleSlug,
	validatePetRuleBundleForSave,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ZineButton, ZineStamp, ZineTicket } from "../ZineUI";
import {
	type EditorStateVar,
	buildItemCategoryOptions,
	humanizeRuleValidationError,
	nextUid,
	stripEditorStateVar,
	toEditorStateVars,
} from "./ruleTemplates";
import { StateVarDetailEditor } from "./stateVars/StateVarDetailEditor";
import { StateVarListSidebar } from "./stateVars/StateVarListSidebar";
import {
	buildStateVarUsageMap,
	findDuplicateStateVarKeys,
	generateUniqueVarKey,
	serializeStateVars,
} from "./stateVars/stateVarHelpers";

export interface StateVarsPanelProps {
	api: StudioApiClient;
	stateVars: readonly PetStateVarSpec[];
	rules: readonly PetInteractionRule[];
	categories?: readonly PetItemCategorySpec[];
	versionTag: string;
	loading: boolean;
	onDirtyChange?: (dirty: boolean) => void;
	externalBusy?: boolean;
	onBusyChange?: (busy: boolean) => void;
	onRulesSaved: (res: PetRuleListResponse) => void;
	onOpenRuleById?: (ruleId: string) => void;
	onRefresh: () => Promise<boolean>;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

export function StateVarsPanel({
	api,
	stateVars,
	rules,
	categories,
	versionTag,
	loading,
	onDirtyChange,
	externalBusy = false,
	onBusyChange,
	onRulesSaved,
	onOpenRuleById,
	onRefresh,
	onFeedback,
}: StateVarsPanelProps) {
	const [draftVars, setDraftVars] = useState<EditorStateVar[]>(() => toEditorStateVars(stateVars));
	const [selectedUid, setSelectedUid] = useState<string>("");
	const [confirmDeleteUid, setConfirmDeleteUid] = useState<string | null>(null);
	const [showAdvancedKey, setShowAdvancedKey] = useState(false);
	const [saving, setSaving] = useState(false);

	const draftVarsRef = useRef<EditorStateVar[]>(draftVars);
	draftVarsRef.current = draftVars;

	const savedSerialized = useMemo(() => serializeStateVars(stateVars), [stateVars]);
	const [syncedBase, setSyncedBase] = useState(savedSerialized);
	const [prevExternalKey, setPrevExternalKey] = useState(`${versionTag}:${savedSerialized}`);
	const [externalConflict, setExternalConflict] = useState(false);

	const externalKey = `${versionTag}:${savedSerialized}`;
	const draftSerialized = useMemo(
		() => serializeStateVars(draftVars.map(stripEditorStateVar)),
		[draftVars],
	);
	const isDirty = draftSerialized !== savedSerialized;

	const latestDraftSerializedRef = useRef<string>(draftSerialized);
	const latestSelectedKeyRef = useRef<string>("");

	if (externalKey !== prevExternalKey) {
		setPrevExternalKey(externalKey);
		if (draftSerialized === savedSerialized) {
			setSyncedBase(savedSerialized);
			setExternalConflict(false);
		} else if (draftSerialized === syncedBase) {
			const currentKey = draftVars.find((v) => v._uid === selectedUid)?.key.trim() ?? "";
			const next = toEditorStateVars(stateVars);
			const rematch = currentKey ? next.find((v) => v.key.trim() === currentKey) : undefined;
			setSyncedBase(savedSerialized);
			setDraftVars(next);
			setSelectedUid(rematch?._uid ?? next[0]?._uid ?? "");
			setExternalConflict(false);
		} else if (savedSerialized !== syncedBase) {
			setExternalConflict(true);
		}
	}

	const commitDraftVars = useCallback((next: EditorStateVar[]) => {
		draftVarsRef.current = next;
		setDraftVars(next);
	}, []);

	const saveAbortRef = useRef<AbortController | null>(null);
	const onBusyChangeRef = useRef(onBusyChange);
	onBusyChangeRef.current = onBusyChange;

	useEffect(() => {
		onDirtyChange?.(isDirty);
	}, [isDirty, onDirtyChange]);

	useEffect(() => {
		return () => {
			const hadInFlight = saveAbortRef.current !== null;
			saveAbortRef.current?.abort();
			saveAbortRef.current = null;
			if (hadInFlight) {
				onBusyChangeRef.current?.(false);
			}
			onDirtyChange?.(false);
		};
	}, [onDirtyChange]);

	const selected = useMemo(
		() => draftVars.find((sv) => sv._uid === selectedUid) ?? draftVars[0] ?? null,
		[draftVars, selectedUid],
	);

	useLayoutEffect(() => {
		latestDraftSerializedRef.current = draftSerialized;
		latestSelectedKeyRef.current = selected?.key.trim() ?? "";
	}, [draftSerialized, selected]);

	const categoryOptions = useMemo(() => buildItemCategoryOptions(categories, false), [categories]);
	const categoryLabelMap = useMemo(() => {
		const map: Record<string, string> = {};
		for (const opt of categoryOptions) {
			if (opt.value) {
				map[opt.value] = opt.label;
			}
		}
		return map;
	}, [categoryOptions]);

	const usageMap = useMemo(() => buildStateVarUsageMap(rules), [rules]);
	const duplicateKeySet = useMemo(() => findDuplicateStateVarKeys(draftVars), [draftVars]);

	function updateSelected(patch: Partial<PetStateVarSpec>) {
		if (!selected) {
			return;
		}
		const targetUid = selected._uid;
		commitDraftVars(
			draftVarsRef.current.map((sv) => (sv._uid === targetUid ? { ...sv, ...patch } : sv)),
		);
	}

	function handleAddVar() {
		if (draftVarsRef.current.length >= PET_STATE_VARS_MAX_COUNT) {
			onFeedback({ ok: false, text: `玩法状态已达上限（最多 ${PET_STATE_VARS_MAX_COUNT} 个）` });
			return;
		}
		const key = generateUniqueVarKey(draftVarsRef.current);
		const created: EditorStateVar = {
			_uid: nextUid("sv"),
			key,
			label: `新状态 ${draftVarsRef.current.length + 1}`,
			type: "number",
			defaultValue: 0,
			min: 0,
			max: 10,
			persist: false,
		};
		commitDraftVars([...draftVarsRef.current, created]);
		setSelectedUid(created._uid);
	}

	function handleDeleteVar(uid: string) {
		const next = draftVarsRef.current.filter((sv) => sv._uid !== uid);
		commitDraftVars(next);
		if (selectedUid === uid) {
			setSelectedUid(next[0]?._uid ?? "");
		}
		setConfirmDeleteUid(null);
	}

	function handleDiscardDrafts(message = "已放弃未保存改动，恢复到当前已保存的玩法状态") {
		const currentKey = selected?.key.trim() ?? "";
		const next = toEditorStateVars(stateVars);
		setPrevExternalKey(`${versionTag}:${savedSerialized}`);
		setSyncedBase(savedSerialized);
		setExternalConflict(false);
		commitDraftVars(next);
		const rematch = currentKey ? next.find((sv) => sv.key.trim() === currentKey) : undefined;
		setSelectedUid(rematch?._uid ?? next[0]?._uid ?? "");
		setConfirmDeleteUid(null);
		onFeedback({ ok: true, text: message });
	}

	async function handleSaveAll() {
		if (saving || externalBusy || saveAbortRef.current !== null) {
			return;
		}
		if (document.activeElement instanceof HTMLInputElement) {
			document.activeElement.blur();
		}
		const payloadVars = draftVarsRef.current.map(stripEditorStateVar);
		const errMsg = validatePetRuleBundleForSave({
			stateVars: payloadVars,
			rules: [...rules],
		});
		if (errMsg) {
			onFeedback({ ok: false, text: humanizeRuleValidationError(errMsg) });
			return;
		}

		const submittedSerialized = serializeStateVars(payloadVars);
		const ctrl = new AbortController();
		saveAbortRef.current = ctrl;
		setSaving(true);
		onBusyChange?.(true);
		try {
			const saved = await api.updateStudioPetRules(
				{
					stateVars: payloadVars,
					rules: [...rules],
				},
				ctrl.signal,
			);
			if (ctrl.signal.aborted) {
				return;
			}
			const nextSavedSer = serializeStateVars(saved.stateVars);
			setPrevExternalKey(`${saved.versionTag}:${nextSavedSer}`);
			setSyncedBase(nextSavedSer);
			setExternalConflict(false);
			onRulesSaved(saved);

			if (latestDraftSerializedRef.current === submittedSerialized) {
				const currentKey = latestSelectedKeyRef.current;
				const nextEditors = toEditorStateVars(saved.stateVars);
				commitDraftVars(nextEditors);
				const rematch = currentKey
					? nextEditors.find((sv) => sv.key.trim() === currentKey)
					: undefined;
				setSelectedUid(rematch?._uid ?? nextEditors[0]?._uid ?? "");
				onFeedback({
					ok: true,
					text: `已保存 ${nextEditors.length} 个玩法状态，交互规则已同步更新`,
				});
			} else {
				onFeedback({
					ok: true,
					text: "已保存上一版玩法状态，你在保存期间的新修改已保留，可再次点击保存",
				});
			}
		} catch (err) {
			if (err instanceof DOMException && err.name === "AbortError") {
				return;
			}
			onFeedback({
				ok: false,
				text: err instanceof Error ? humanizeRuleValidationError(err.message) : "保存玩法状态失败",
			});
		} finally {
			if (saveAbortRef.current === ctrl) {
				saveAbortRef.current = null;
				setSaving(false);
				onBusyChange?.(false);
			}
		}
	}

	const selectedUsageRules = selected
		? (usageMap.get(selected.key.trim().toLowerCase()) ?? [])
		: [];
	const selectedKeyInvalid = selected ? !isValidRuleSlug(selected.key.trim()) : false;
	const selectedKeyDup = selected ? duplicateKeySet.has(selected.key.trim().toLowerCase()) : false;
	const otherBoolVars = useMemo(
		() => draftVars.filter((sv) => sv.type === "boolean" && sv._uid !== selected?._uid),
		[draftVars, selected?._uid],
	);

	return (
		<div className="flex flex-1 flex-col gap-3 text-xs lg:min-h-0">
			<div className="zine-clean-paper shrink-0 space-y-2 p-3">
				<div className="flex flex-wrap items-center justify-between gap-2">
					<div className="flex flex-wrap items-center gap-2">
						<span className="text-sm font-extrabold">玩法状态</span>
						<ZineTicket label={`${draftVars.length}/${PET_STATE_VARS_MAX_COUNT} 个状态`} />
						{isDirty ? (
							<ZineStamp label="有未保存改动" tone="warning" />
						) : (
							<ZineStamp label="已保存" tone="success" />
						)}
					</div>
					<div className="flex flex-wrap items-center gap-1.5">
						<ZineButton
							variant="default"
							size="sm"
							disabled={loading || saving || externalBusy}
							onClick={() => void onRefresh()}
						>
							{loading ? "刷新中..." : "刷新"}
						</ZineButton>
						{isDirty && (
							<ZineButton
								variant="default"
								size="sm"
								disabled={saving || externalBusy}
								onClick={() => handleDiscardDrafts()}
							>
								放弃改动
							</ZineButton>
						)}
						<ZineButton
							variant="primary"
							size="sm"
							disabled={saving || externalBusy || !isDirty}
							onClick={() => void handleSaveAll()}
						>
							{saving ? "保存中..." : isDirty ? "保存配置" : "已保存"}
						</ZineButton>
					</div>
				</div>
				<p className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
					管理角色的本地全局变量与状态开关（如饱腹次数、吃撑状态、逗食计数），与 AI
					对话独立；可在「交互规则」的触发前条件与触发后变化中自由读写。
				</p>
				{externalConflict && isDirty && (
					<div
						className="flex flex-wrap items-center justify-between gap-2 rounded-xl px-3 py-2 text-[11px] font-semibold"
						style={{
							background: "var(--color-warning-light)",
							color: "var(--color-warning-text)",
							border: "1px solid var(--color-amber-400)",
						}}
					>
						<span>
							检测到规则页或导入已更新全局变量，点击可载入最新状态，或继续点击「保存配置」覆盖。
						</span>
						<ZineButton
							variant="default"
							size="sm"
							disabled={saving || externalBusy}
							onClick={() => handleDiscardDrafts("已载入最新的全局变量状态")}
						>
							载入最新状态
						</ZineButton>
					</div>
				)}
			</div>

			<div className="grid flex-1 gap-3 lg:min-h-0 lg:grid-cols-12">
				<StateVarListSidebar
					draftVars={draftVars}
					selectedUid={selected?._uid ?? null}
					confirmDeleteUid={confirmDeleteUid}
					usageMap={usageMap}
					categoryLabelMap={categoryLabelMap}
					onSelect={setSelectedUid}
					onAdd={handleAddVar}
					onRequestDelete={setConfirmDeleteUid}
					onConfirmDelete={handleDeleteVar}
					onCancelDelete={() => setConfirmDeleteUid(null)}
				/>
				<StateVarDetailEditor
					selected={selected}
					draftVars={draftVars}
					otherBoolVars={otherBoolVars}
					categoryOptions={categoryOptions}
					categoryLabelMap={categoryLabelMap}
					usageRules={selectedUsageRules}
					keyInvalid={selectedKeyInvalid}
					keyDuplicate={selectedKeyDup}
					showAdvancedKey={showAdvancedKey}
					onToggleAdvancedKey={() => setShowAdvancedKey((v) => !v)}
					onUpdateSelected={updateSelected}
					onOpenRuleById={onOpenRuleById}
				/>
			</div>
		</div>
	);
}
