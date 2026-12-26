import {
	LIVE2D_LABELS_MAX_PER_GROUP,
	LIVE2D_LABEL_KEY_MAX_RUNES,
	LIVE2D_LABEL_VALUE_MAX_RUNES,
	type Live2DModelLabels,
	type Live2DModelView,
	type StudioApiClient,
	countLive2DModelLabels,
	normalizeLive2DModelLabels,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useConfirm } from "../StudioConfirmDialog";
import { ZineButton, ZineStamp } from "../ZineUI";

type LabelGroupKind = "expressions" | "motionGroups";

export interface Live2DLabelsPanelProps {
	api: StudioApiClient;
	selectedModel: Live2DModelView | null;
	expressions: readonly string[];
	motionGroups: readonly string[];
	stageReady: boolean;
	activeExpression: string | null;
	lastMotion: string | null;
	onSelectExpression: (exp: string) => void;
	onTriggerMotion: (group: string) => void;
	onModelUpdated: (updated: Live2DModelView) => void;
	onDirtyChange?: (dirty: boolean) => void;
	onFeedback: (fb: { ok: boolean; text: string }) => void;
}

function serializeLabels(labels: Live2DModelLabels): string {
	const sortEntries = (rec: Record<string, string>) =>
		Object.entries(rec)
			.map(([k, v]) => [k.trim(), v.trim()] as const)
			.filter(([k, v]) => k.length > 0 && v.length > 0)
			.sort(([a], [b]) => a.localeCompare(b));
	return JSON.stringify({
		expressions: sortEntries(labels.expressions),
		motionGroups: sortEntries(labels.motionGroups),
	});
}

function cleanLabelsForSave(draft: Live2DModelLabels): Live2DModelLabels {
	const cleanMap = (src: Record<string, string>): Record<string, string> => {
		const out: Record<string, string> = {};
		for (const [rawKey, rawVal] of Object.entries(src)) {
			const k = rawKey.trim();
			const v = rawVal.trim();
			if (!k || !v) continue;
			out[k] = v;
		}
		return out;
	};
	return {
		expressions: cleanMap(draft.expressions),
		motionGroups: cleanMap(draft.motionGroups),
	};
}

interface LabelSectionProps {
	title: string;
	kind: LabelGroupKind;
	modelKeys: readonly string[];
	draftMap: Record<string, string>;
	stageReady: boolean;
	activeKey: string | null;
	onAudition: (key: string) => void;
	onChangeValue: (kind: LabelGroupKind, key: string, value: string) => void;
	onDeleteCustomKey: (kind: LabelGroupKind, key: string) => void;
	onAddCustomKey: (kind: LabelGroupKind, key: string, value: string) => boolean;
}

function LabelSection({
	title,
	kind,
	modelKeys,
	draftMap,
	stageReady,
	activeKey,
	onAudition,
	onChangeValue,
	onDeleteCustomKey,
	onAddCustomKey,
}: LabelSectionProps) {
	const [newKey, setNewKey] = useState("");
	const [newVal, setNewVal] = useState("");

	const modelKeySet = useMemo(() => new Set(modelKeys), [modelKeys]);
	const customKeys = useMemo(
		() => Object.keys(draftMap).filter((k) => !modelKeySet.has(k)),
		[draftMap, modelKeySet],
	);
	const allRows = useMemo(
		() => [
			...modelKeys.map((key) => ({ key, builtin: true })),
			...customKeys.map((key) => ({ key, builtin: false })),
		],
		[modelKeys, customKeys],
	);

	const handleAdd = () => {
		if (onAddCustomKey(kind, newKey, newVal)) {
			setNewKey("");
			setNewVal("");
		}
	};

	return (
		<div className="zine-clean-paper space-y-2.5 p-3">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div className="flex items-center gap-2">
					<span className="text-xs font-extrabold">{title}</span>
					<ZineStamp label={`${modelKeys.length} 项模型键`} tone="info" />
					{customKeys.length > 0 && (
						<ZineStamp label={`+${customKeys.length} 自定义`} tone="warning" />
					)}
				</div>
				<span className="text-[11px] opacity-65">留空则全站原样显示原始键名</span>
			</div>

			{allRows.length === 0 ? (
				<div className="rounded-lg border border-dashed border-current/20 px-3 py-4 text-center text-[11px] opacity-70">
					当前模型未在 .model3.json 中声明该类键名，可在下方手动添加自定义映射。
				</div>
			) : (
				<div className="space-y-1.5">
					{allRows.map(({ key, builtin }) => {
						const isActive = activeKey === key;
						return (
							<div
								key={key}
								className={`flex flex-wrap items-center gap-2 rounded-lg border px-2.5 py-1.5 transition ${
									isActive
										? "border-amber-500 bg-amber-500/10"
										: "border-current/15 bg-black/[0.015]"
								}`}
							>
								<div className="flex min-w-[140px] max-w-[220px] shrink-0 items-center gap-1.5">
									<span
										className="truncate rounded bg-black/10 px-1.5 py-0.5 font-mono text-[11px] font-bold"
										title={key}
									>
										{key}
									</span>
									<span className="shrink-0 text-[10px] opacity-60">
										{builtin ? "模型自带" : "自定义"}
									</span>
								</div>

								<input
									type="text"
									value={draftMap[key] ?? ""}
									maxLength={LIVE2D_LABEL_VALUE_MAX_RUNES}
									placeholder="留空则显示原始键名"
									onChange={(e) => onChangeValue(kind, key, e.target.value)}
									className="h-7 min-w-[140px] flex-1 rounded-md border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
								/>

								<div className="flex shrink-0 items-center gap-1">
									<button
										type="button"
										disabled={!stageReady || !builtin}
										title={
											!builtin
												? "自定义键名不在当前模型列表中，无法试播"
												: stageReady
													? `在左侧舞台试播 ${key}`
													: "等待左侧舞台加载就绪"
										}
										onClick={() => onAudition(key)}
										className="rounded-md border border-current/20 px-2 py-1 text-[11px] font-bold transition hover:border-amber-500 hover:bg-amber-500/15 disabled:cursor-not-allowed disabled:opacity-40"
									>
										▶ 试播
									</button>
									{!builtin && (
										<button
											type="button"
											onClick={() => onDeleteCustomKey(kind, key)}
											className="rounded-md border border-rose-500/40 px-2 py-1 text-[11px] font-bold text-rose-600 hover:bg-rose-500/10"
										>
											删除
										</button>
									)}
								</div>
							</div>
						);
					})}
				</div>
			)}

			<div className="zine-dashed-top flex flex-wrap items-center gap-2 pt-2">
				<input
					type="text"
					value={newKey}
					maxLength={LIVE2D_LABEL_KEY_MAX_RUNES}
					placeholder="新增自定义原始键名（如 happy_v2）"
					onChange={(e) => setNewKey(e.target.value)}
					className="h-7 min-w-[160px] flex-1 rounded-md border border-current/20 bg-transparent px-2 font-mono text-xs focus:border-amber-500 focus:outline-none"
				/>
				<input
					type="text"
					value={newVal}
					maxLength={LIVE2D_LABEL_VALUE_MAX_RUNES}
					placeholder="中文备注（如 开心挥手）"
					onChange={(e) => setNewVal(e.target.value)}
					onKeyDown={(e) => {
						if (e.key === "Enter") {
							e.preventDefault();
							handleAdd();
						}
					}}
					className="h-7 min-w-[140px] flex-1 rounded-md border border-current/20 bg-transparent px-2 text-xs focus:border-amber-500 focus:outline-none"
				/>
				<ZineButton variant="default" size="sm" onClick={handleAdd}>
					+ 新增自定义映射
				</ZineButton>
			</div>
		</div>
	);
}

export function Live2DLabelsPanel({
	api,
	selectedModel,
	expressions,
	motionGroups,
	stageReady,
	activeExpression,
	lastMotion,
	onSelectExpression,
	onTriggerMotion,
	onModelUpdated,
	onDirtyChange,
	onFeedback,
}: Live2DLabelsPanelProps) {
	const confirm = useConfirm();
	const [draft, setDraft] = useState<Live2DModelLabels>(() =>
		normalizeLive2DModelLabels(selectedModel?.labels),
	);
	const [saving, setSaving] = useState(false);
	const saveSeqRef = useRef(0);
	const syncedModelIdRef = useRef(selectedModel?.id ?? "");
	const lastSavedSerializedRef = useRef(
		serializeLabels(normalizeLive2DModelLabels(selectedModel?.labels)),
	);

	const savedLabels = useMemo(
		() => normalizeLive2DModelLabels(selectedModel?.labels),
		[selectedModel?.labels],
	);
	const savedSerialized = useMemo(() => serializeLabels(savedLabels), [savedLabels]);
	const draftSerialized = useMemo(() => serializeLabels(draft), [draft]);
	const dirty = selectedModel !== null && draftSerialized !== savedSerialized;

	const selectedModelId = selectedModel?.id ?? "";
	useEffect(() => {
		if (syncedModelIdRef.current !== selectedModelId) {
			syncedModelIdRef.current = selectedModelId;
			lastSavedSerializedRef.current = savedSerialized;
			saveSeqRef.current += 1;
			setSaving(false);
			setDraft(selectedModelId ? savedLabels : normalizeLive2DModelLabels(null));
			return;
		}
		if (lastSavedSerializedRef.current !== savedSerialized) {
			lastSavedSerializedRef.current = savedSerialized;
			if (!dirty) {
				setDraft(savedLabels);
			}
		}
	}, [selectedModelId, savedLabels, savedSerialized, dirty]);
	useEffect(() => {
		onDirtyChange?.(dirty);
	}, [dirty, onDirtyChange]);

	useEffect(() => () => onDirtyChange?.(false), [onDirtyChange]);

	const handleChangeValue = useCallback((kind: LabelGroupKind, key: string, value: string) => {
		setDraft((prev) => ({
			...prev,
			[kind]: {
				...prev[kind],
				[key]: value,
			},
		}));
	}, []);

	const handleDeleteCustomKey = useCallback((kind: LabelGroupKind, key: string) => {
		setDraft((prev) => {
			const nextMap = { ...prev[kind] };
			delete nextMap[key];
			return { ...prev, [kind]: nextMap };
		});
	}, []);

	const handleAddCustomKey = useCallback(
		(kind: LabelGroupKind, rawKey: string, rawVal: string): boolean => {
			const k = rawKey.trim();
			const v = rawVal.trim();
			if (!k) {
				onFeedback({ ok: false, text: "请输入要映射的原始键名" });
				return false;
			}
			if (!v) {
				onFeedback({ ok: false, text: "请输入中文备注名" });
				return false;
			}
			if (Array.from(k).length > LIVE2D_LABEL_KEY_MAX_RUNES) {
				onFeedback({ ok: false, text: `原始键名不能超过 ${LIVE2D_LABEL_KEY_MAX_RUNES} 个字符` });
				return false;
			}
			if (Array.from(v).length > LIVE2D_LABEL_VALUE_MAX_RUNES) {
				onFeedback({ ok: false, text: `备注名不能超过 ${LIVE2D_LABEL_VALUE_MAX_RUNES} 个字符` });
				return false;
			}
			const cleanedGroup = cleanLabelsForSave(draft)[kind];
			const existingCount = Object.keys(cleanedGroup).length;
			if (!Object.hasOwn(cleanedGroup, k) && existingCount >= LIVE2D_LABELS_MAX_PER_GROUP) {
				onFeedback({ ok: false, text: `每组最多支持 ${LIVE2D_LABELS_MAX_PER_GROUP} 条映射` });
				return false;
			}
			setDraft((prev) => ({
				...prev,
				[kind]: {
					...prev[kind],
					[k]: v,
				},
			}));
			return true;
		},
		[draft, onFeedback],
	);

	const handleClearAll = useCallback(async () => {
		if (!selectedModel) return;
		const ok = await confirm({
			title: "清空全部备注",
			message: `确定清空「${selectedModel.name}」的全部表情与动作中文备注吗？清空后需点击「保存标签」生效。`,
			confirmLabel: "清空",
			cancelLabel: "取消",
			tone: "danger",
		});
		if (!ok) return;
		setDraft({ expressions: {}, motionGroups: {} });
	}, [confirm, selectedModel]);

	const handleReset = useCallback(() => {
		setDraft(normalizeLive2DModelLabels(selectedModel?.labels));
	}, [selectedModel?.labels]);

	const handleSave = useCallback(async () => {
		if (!selectedModel || saving) return;
		const cleaned = cleanLabelsForSave(draft);
		if (
			Object.keys(cleaned.expressions).length > LIVE2D_LABELS_MAX_PER_GROUP ||
			Object.keys(cleaned.motionGroups).length > LIVE2D_LABELS_MAX_PER_GROUP
		) {
			onFeedback({ ok: false, text: `每组最多保存 ${LIVE2D_LABELS_MAX_PER_GROUP} 条标签映射` });
			return;
		}
		const seq = ++saveSeqRef.current;
		const modelId = selectedModel.id;
		setSaving(true);
		try {
			const updated = await api.updateStudioLive2DLabels(modelId, cleaned);
			if (seq !== saveSeqRef.current) return;
			const nextSaved = normalizeLive2DModelLabels(updated.labels);
			lastSavedSerializedRef.current = serializeLabels(nextSaved);
			setDraft(nextSaved);
			onModelUpdated(updated);
			onFeedback({ ok: true, text: `已保存「${updated.name}」的参数与标签映射` });
		} catch (err) {
			if (seq !== saveSeqRef.current) return;
			onFeedback({
				ok: false,
				text: err instanceof Error ? err.message : "保存标签映射失败",
			});
		} finally {
			if (seq === saveSeqRef.current) {
				setSaving(false);
			}
		}
	}, [api, draft, onFeedback, onModelUpdated, saving, selectedModel]);

	if (!selectedModel) {
		return (
			<div className="flex flex-1 items-center justify-center p-6 text-xs opacity-70">
				请先在左侧选择或导入一个 Live2D 模型。
			</div>
		);
	}

	const configuredCount = countLive2DModelLabels(cleanLabelsForSave(draft));

	return (
		<div className="flex flex-1 flex-col gap-3 overflow-y-auto pr-1 text-xs lg:min-h-0">
			<div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-current/15 px-3 py-2.5">
				<div className="min-w-0 space-y-0.5">
					<div className="flex flex-wrap items-center gap-2">
						<span className="truncate text-sm font-extrabold">
							参数与标签 · {selectedModel.name}
						</span>
						<ZineStamp label={`已配 ${configuredCount} 条备注`} tone="info" />
						{dirty && <ZineStamp label="未保存修改" tone="warning" />}
					</div>
					<p className="text-[11px] opacity-70">
						按模型独立保存：点击右侧「▶
						试播」在左侧舞台实时查看效果，再填写中文备注；全站试播区、规则与桌宠提示将实时同步。
					</p>
				</div>

				<div className="flex shrink-0 flex-wrap items-center gap-1.5">
					<ZineButton
						variant="default"
						size="sm"
						disabled={saving || configuredCount === 0}
						onClick={() => void handleClearAll()}
					>
						清空全部备注
					</ZineButton>
					{dirty && (
						<ZineButton variant="default" size="sm" disabled={saving} onClick={handleReset}>
							撤销修改
						</ZineButton>
					)}
					<ZineButton
						variant="primary"
						size="sm"
						disabled={!dirty || saving}
						onClick={() => void handleSave()}
					>
						{saving ? "保存中..." : "保存标签"}
					</ZineButton>
				</div>
			</div>

			<LabelSection
				title="面部表情标签（来自模型 .model3.json）"
				kind="expressions"
				modelKeys={expressions}
				draftMap={draft.expressions}
				stageReady={stageReady}
				activeKey={activeExpression}
				onAudition={onSelectExpression}
				onChangeValue={handleChangeValue}
				onDeleteCustomKey={handleDeleteCustomKey}
				onAddCustomKey={handleAddCustomKey}
			/>

			<LabelSection
				title="身体动作标签（来自模型 .model3.json）"
				kind="motionGroups"
				modelKeys={motionGroups}
				draftMap={draft.motionGroups}
				stageReady={stageReady}
				activeKey={lastMotion}
				onAudition={onTriggerMotion}
				onChangeValue={handleChangeValue}
				onDeleteCustomKey={handleDeleteCustomKey}
				onAddCustomKey={handleAddCustomKey}
			/>
		</div>
	);
}
