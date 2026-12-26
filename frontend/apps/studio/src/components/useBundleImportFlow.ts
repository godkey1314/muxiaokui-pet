import type {
	BundleImportMode,
	BundleImportResult,
	BundlePreviewResponse,
	BundleSelection,
	StudioApiClient,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useRef, useState } from "react";

export interface BundleImportExtraOptions {
	name?: string;
	description?: string;
}

export interface PendingBundleImport {
	file: File;
	preview: BundlePreviewResponse;
	extra: BundleImportExtraOptions;
}

export interface UseBundleImportFlowParams {
	api: StudioApiClient;
	setFeedback: (fb: { ok: boolean; text: string } | null) => void;
	/** 未保存修改确认；返回 false 则取消本次导入。 */
	confirmDiscard?: () => Promise<boolean>;
	/** 确认通过、请求预览之前调用（例如回滚未提交的舞台预览）。 */
	prepareImport?: () => void;
	/** 导入成功后的列表刷新等收尾；成功反馈文案由本 hook 统一写入。 */
	onImported?: (result: BundleImportResult) => Promise<void> | void;
}

/** 组装导入成功反馈文案：模块列表 + 增量应用摘要 + 服务端提示。 */
export function describeBundleImportResult(res: BundleImportResult): string {
	const parts: string[] = [];
	if (res.live2d) {
		parts.push(`Live2D 形象「${res.live2d.name}」（含专属物品/演出/交互规则）`);
	}
	if (res.voicePack) {
		parts.push(`语音包「${res.voicePack.name}」`);
	}
	if (res.personaName) {
		parts.push(
			res.personaStaged
				? `DSH 角色卡「${res.personaName}」（已暂存，DSH 启动后自动写入）`
				: `DSH 角色卡「${res.personaName}」（已写入）`,
		);
	}
	const applied = res.applied;
	let appliedNote = "";
	if (applied) {
		const appliedParts: string[] = [];
		if (applied.modelUpdated) {
			appliedParts.push("模型文件与构图/标签");
		}
		const pushCount = (label: string, ids?: string[]) => {
			if (ids && ids.length > 0) {
				appliedParts.push(`${label} ×${ids.length}`);
			}
		};
		pushCount("物品", applied.items);
		pushCount("人物演出", applied.animations);
		pushCount("交互规则", applied.rules);
		pushCount("玩法状态", applied.stateVars);
		pushCount("物品分类", applied.itemCategories);
		pushCount("语音分组", applied.voiceGroups);
		pushCount("语音槽位", applied.voiceSlots);
		pushCount("语音台词", applied.voiceLines);
		pushCount("小游戏绑定", applied.bindings);
		if (applied.minigames && applied.minigames.length > 0) {
			parts.push(`小游戏本体（${applied.minigames.join("、")}）`);
		}
		appliedNote = appliedParts.join("、");
	}
	if (applied?.pluginsApplied || (!applied && res.includes.includes("dsh-plugins"))) {
		parts.push("DSH 插件配置（dsh-plugins/）");
	}
	if (!applied && res.includes.includes("minigames") && !res.live2d && !res.voicePack) {
		parts.push("小游戏本体（minigames/）");
	}
	const summary = parts.join(" + ") || (applied ? "没有可应用的新增或变更内容" : "资产包");
	const appliedText = appliedNote ? `（增量更新：${appliedNote}）` : "";
	const warnText =
		res.warnings && res.warnings.length > 0 ? `；提示：${res.warnings.join("；")}` : "";
	return `${summary}${appliedText}${warnText}`;
}

export function useBundleImportFlow({
	api,
	setFeedback,
	confirmDiscard,
	prepareImport,
	onImported,
}: UseBundleImportFlowParams) {
	const [previewing, setPreviewing] = useState(false);
	const [importing, setImporting] = useState(false);
	const [pending, setPending] = useState<PendingBundleImport | null>(null);
	const [importError, setImportError] = useState<string | null>(null);

	const busyRef = useRef(false);
	const previewAbortRef = useRef<AbortController | null>(null);
	const mountedRef = useRef(true);
	const callbacksRef = useRef({ setFeedback, confirmDiscard, prepareImport, onImported });
	callbacksRef.current = { setFeedback, confirmDiscard, prepareImport, onImported };

	useEffect(() => {
		mountedRef.current = true;
		return () => {
			mountedRef.current = false;
			previewAbortRef.current?.abort();
		};
	}, []);

	const beginImport = useCallback(
		async (file: File, extra?: BundleImportExtraOptions) => {
			if (busyRef.current) {
				return;
			}
			if (!file.name.toLowerCase().endsWith(".zip")) {
				callbacksRef.current.setFeedback({
					ok: false,
					text: "仅支持导入 .zip 格式的资产压缩包",
				});
				return;
			}
			const {
				setFeedback: report,
				confirmDiscard: confirmFn,
				prepareImport: prepareFn,
			} = callbacksRef.current;
			busyRef.current = true;
			setPreviewing(true);
			report(null);
			try {
				if (confirmFn) {
					const ok = await confirmFn();
					if (!ok || !mountedRef.current) {
						return;
					}
				}
				prepareFn?.();
				previewAbortRef.current?.abort();
				const ctrl = new AbortController();
				previewAbortRef.current = ctrl;
				const preview = await api.previewStudioBundleZip(file, ctrl.signal);
				if (ctrl.signal.aborted || !mountedRef.current) {
					return;
				}
				setImportError(null);
				setPending({ file, preview, extra: extra ?? {} });
			} catch (err) {
				if (err instanceof DOMException && err.name === "AbortError") {
					return;
				}
				if (mountedRef.current) {
					report({
						ok: false,
						text: err instanceof Error ? err.message : "预览资产压缩包失败",
					});
				}
			} finally {
				busyRef.current = false;
				if (mountedRef.current) {
					setPreviewing(false);
				}
			}
		},
		[api],
	);

	const cancelPending = useCallback(() => {
		if (busyRef.current) {
			return;
		}
		setPending(null);
		setImportError(null);
	}, []);

	const confirmImport = useCallback(
		async (mode: BundleImportMode | null, selection?: BundleSelection) => {
			if (!pending || busyRef.current) {
				return;
			}
			const { setFeedback: report, onImported: importedCb } = callbacksRef.current;
			busyRef.current = true;
			setImporting(true);
			setImportError(null);
			report(null);
			let res: BundleImportResult;
			try {
				res = await api.importStudioBundleZip(pending.file, {
					name: pending.extra.name,
					description: pending.extra.description,
					mode: mode ?? undefined,
					selection: mode === "incremental" ? selection : undefined,
				});
			} catch (err) {
				const text = err instanceof Error ? err.message : "导入 .zip 资产包失败";
				busyRef.current = false;
				if (mountedRef.current) {
					setImporting(false);
					setImportError(text);
					report({ ok: false, text });
				}
				return;
			}
			busyRef.current = false;
			if (!mountedRef.current) {
				return;
			}
			setImporting(false);
			setPending(null);
			report({ ok: true, text: `已自动识别并导入：${describeBundleImportResult(res)}` });
			if (importedCb) {
				try {
					await importedCb(res);
				} catch (err) {
					report({
						ok: false,
						text: `导入已完成，但刷新界面失败：${err instanceof Error ? err.message : "未知错误"}`,
					});
				}
			}
		},
		[api, pending],
	);

	return { previewing, importing, pending, importError, beginImport, cancelPending, confirmImport };
}
