import type { BundleImportMode, BundlePreviewResponse, BundleSelection } from "@muxiaokui/shared";
import { useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
	BundleImportIncrementalSections,
	BundleOverwriteSummary,
	InfoNote,
} from "./BundleImportPreviewSections";
import { getStudioColorMode, trapDialogTabKey } from "./StudioPickerModal";
import { ZineButton, ZineStamp } from "./ZineUI";
import {
	type SelectionListField,
	buildDefaultSelection,
	countSelection,
} from "./bundleImportSelection";

export interface BundleImportPreviewModalProps {
	fileName: string;
	preview: BundlePreviewResponse;
	importing: boolean;
	errorText?: string | null;
	onCancel: () => void;
	/** mode === null 表示外部 Live2D 压缩包走默认全新导入（不传 mode/selection）。 */
	onConfirm: (mode: BundleImportMode | null, selection?: BundleSelection) => void;
}

const FORMAT_LABEL: Record<BundlePreviewResponse["detectedFormat"], string> = {
	bundle: "标准资产包",
	"legacy-pack": "语音包压缩包",
	"raw-live2d": "外部 Live2D 压缩包",
};

export function BundleImportPreviewModal(props: BundleImportPreviewModalProps) {
	const { preview, importing } = props;
	const rawLive2d = preview.detectedFormat === "raw-live2d";
	const builtinTarget = Boolean(preview.live2d?.builtin);
	const [mode, setMode] = useState<BundleImportMode>(() =>
		preview.live2d?.builtin ? "overwrite" : "incremental",
	);
	const defaultSelection = useMemo(() => buildDefaultSelection(preview), [preview]);
	const defaultSelectable = useMemo(() => countSelection(defaultSelection) > 0, [defaultSelection]);
	const [selection, setSelection] = useState<BundleSelection>(() => buildDefaultSelection(preview));
	const selectedCount = countSelection(selection);

	const cardRef = useRef<HTMLDivElement | null>(null);
	const cancelRef = useRef(props.onCancel);
	cancelRef.current = props.onCancel;
	const importingRef = useRef(importing);
	importingRef.current = importing;

	useEffect(() => {
		const prevFocused =
			document.activeElement instanceof HTMLElement ? document.activeElement : null;
		const prevOverflow = document.body.style.overflow;
		document.body.style.overflow = "hidden";
		cardRef.current?.focus();
		const handleKeyDown = (ev: KeyboardEvent) => {
			if (ev.key === "Escape") {
				ev.preventDefault();
				ev.stopImmediatePropagation();
				if (!importingRef.current) {
					cancelRef.current();
				}
				return;
			}
			if (ev.key === "Tab") {
				trapDialogTabKey(ev, cardRef.current);
				ev.stopImmediatePropagation();
			}
		};
		window.addEventListener("keydown", handleKeyDown, true);
		return () => {
			document.body.style.overflow = prevOverflow;
			window.removeEventListener("keydown", handleKeyDown, true);
			if (prevFocused?.isConnected) {
				prevFocused.focus();
			}
		};
	}, []);

	const toggleList = (field: SelectionListField, id: string, checked: boolean) => {
		setSelection((prev) => {
			const cur = new Set(prev[field] ?? []);
			if (checked) {
				cur.add(id);
			} else {
				cur.delete(id);
			}
			return { ...prev, [field]: [...cur] };
		});
	};
	const toggleFlag = (key: "model" | "persona" | "plugins", checked: boolean) => {
		setSelection((prev) => ({ ...prev, [key]: checked }));
	};

	const incrementalEmptyBlocked =
		!rawLive2d && mode === "incremental" && defaultSelectable && selectedCount === 0;
	const confirmDisabled =
		importing ||
		(!rawLive2d && mode === "incremental" && (builtinTarget || incrementalEmptyBlocked));
	const hasFreshModule = Boolean(
		(preview.live2d && !preview.live2d.exists) || (preview.voicePack && !preview.voicePack.exists),
	);
	const confirmLabel = importing
		? "正在导入..."
		: rawLive2d
			? "开始导入"
			: mode === "overwrite"
				? "强制覆盖并导入"
				: defaultSelectable
					? `应用所选 ${selectedCount} 项`
					: hasFreshModule
						? "新建并导入"
						: "开始导入";
	const footerHint = importing
		? "正在上传并应用资产包，请勿关闭窗口..."
		: rawLive2d
			? "外部 Live2D 压缩包无法按 ID 比对，将直接作为新形象导入"
			: mode === "overwrite"
				? builtinTarget
					? "内置模型受保护，将作为新的自定义形象导入（不覆盖内置模型）"
					: "将按包内数据整体覆盖本机同 ID 模块"
				: !defaultSelectable
					? hasFreshModule
						? "本机尚无同 ID 模块，将完整新建（不受勾选限制）"
						: "本机已是最新，没有可应用的新增或变更项"
					: selectedCount === 0
						? "请至少勾选一项要应用的新增或变更内容"
						: `已勾选 ${selectedCount} 项新增/变更`;

	const handleConfirmClick = () => {
		if (importing) {
			return;
		}
		if (rawLive2d) {
			props.onConfirm(null);
			return;
		}
		if (mode === "overwrite") {
			props.onConfirm("overwrite");
			return;
		}
		props.onConfirm("incremental", defaultSelectable ? selection : undefined);
	};

	const warnings = preview.warnings ?? [];
	const colorMode = getStudioColorMode();

	return createPortal(
		<dialog
			open
			data-theme="zine"
			data-color-mode={colorMode}
			data-expressiveness="playful"
			aria-modal="true"
			aria-label="导入资产包预览"
			className="fixed inset-0 z-[150] m-0 flex h-full w-full max-h-none max-w-none items-center justify-center border-0 bg-black/45 p-4 text-inherit"
			onMouseDown={(ev) => {
				if (ev.target === ev.currentTarget && !importingRef.current) {
					cancelRef.current();
				}
			}}
		>
			<div
				ref={cardRef}
				tabIndex={-1}
				className="zine-paper-card flex max-h-[88vh] w-full max-w-[760px] flex-col overflow-hidden text-xs outline-none [color-scheme:light]"
			>
				<div className="zine-dashed-bottom flex shrink-0 items-center justify-between gap-2.5 px-4 py-3">
					<div className="min-w-0">
						<div className="flex flex-wrap items-center gap-2">
							<h3 className="text-sm font-extrabold">导入资产包预览</h3>
							<ZineStamp label={FORMAT_LABEL[preview.detectedFormat]} tone="info" />
						</div>
						<p
							className="mt-0.5 truncate font-mono text-[11px]"
							style={{ color: "var(--zine-paper-fg-2)" }}
						>
							{props.fileName}
						</p>
					</div>
					<button
						type="button"
						aria-label="关闭导入预览弹窗"
						disabled={importing}
						onClick={props.onCancel}
						className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-current/20 text-sm font-bold opacity-75 transition hover:opacity-100 disabled:opacity-40"
					>
						×
					</button>
				</div>

				<div className="min-h-0 flex-1 space-y-3 overflow-y-auto px-4 py-3">
					{props.errorText && (
						<div
							role="alert"
							className="rounded-lg px-2.5 py-2 text-[11px] font-bold"
							style={{
								background: "var(--color-danger-light)",
								color: "var(--color-danger-text)",
								border: "1px solid var(--color-danger)",
							}}
						>
							导入失败：{props.errorText}
						</div>
					)}
					{warnings.length > 0 && (
						<InfoNote tone="warning">
							{warnings.map((w) => (
								<div key={w}>提示：{w}</div>
							))}
						</InfoNote>
					)}

					{!rawLive2d && (
						<div className="space-y-1.5">
							<div className="text-[11px] font-bold opacity-80">导入方式</div>
							<label
								className={`flex items-start gap-2 rounded-lg border px-2.5 py-2 ${
									mode === "incremental" && !builtinTarget
										? "border-amber-500 bg-amber-400/10"
										: "border-current/15"
								} ${builtinTarget ? "opacity-55" : "cursor-pointer"}`}
							>
								<input
									type="radio"
									name="bundleImportMode"
									className="mt-0.5"
									checked={mode === "incremental"}
									disabled={builtinTarget || importing}
									onChange={() => setMode("incremental")}
								/>
								<span>
									<span className="font-bold">增量更新（推荐）</span>
									<span className="block text-[10.5px] opacity-75">
										{builtinTarget
											? "目标为本机内置模型，不支持增量更新，请改用下方「强制覆盖更新」（将作为新的自定义形象导入）"
											: "按 ID 对比本机与包内数据，只应用勾选的新增/变更项；本机独有的物品、演出、规则、台词与绑定原样保留，删除项忽略"}
									</span>
								</span>
							</label>
							<label
								className={`flex cursor-pointer items-start gap-2 rounded-lg border px-2.5 py-2 ${
									mode === "overwrite" ? "border-rose-500 bg-rose-500/10" : "border-current/15"
								}`}
							>
								<input
									type="radio"
									name="bundleImportMode"
									className="mt-0.5"
									checked={mode === "overwrite"}
									disabled={importing}
									onChange={() => setMode("overwrite")}
								/>
								<span>
									<span className="font-bold">强制覆盖更新</span>
									<span className="block text-[10.5px] opacity-75">
										不逐条比对，直接用包内同名模块整体覆盖本机；本机该模块中独有的数据会被替换
									</span>
								</span>
							</label>
						</div>
					)}

					{rawLive2d ? (
						<InfoNote>
							这是一个外部 Live2D 模型压缩包，无法按 ID
							与本机数据比对；确认后将直接作为新的自定义形象导入，并附带空白的专属物品、演出与交互规则。
						</InfoNote>
					) : mode === "overwrite" || builtinTarget ? (
						<BundleOverwriteSummary preview={preview} />
					) : (
						<BundleImportIncrementalSections
							preview={preview}
							selection={selection}
							onToggleList={toggleList}
							onToggleFlag={toggleFlag}
						/>
					)}
				</div>

				<div className="zine-dashed-top flex shrink-0 flex-wrap items-center justify-between gap-2 px-4 py-3">
					<span
						className="text-[11px] font-semibold"
						style={{
							color: incrementalEmptyBlocked
								? "var(--color-danger-text)"
								: "var(--zine-paper-fg-2)",
						}}
					>
						{footerHint}
					</span>
					<div className="flex items-center gap-2">
						<ZineButton variant="default" size="sm" disabled={importing} onClick={props.onCancel}>
							取消
						</ZineButton>
						<ZineButton
							variant={!rawLive2d && mode === "overwrite" ? "danger" : "primary"}
							size="sm"
							disabled={confirmDisabled}
							onClick={handleConfirmClick}
						>
							{confirmLabel}
						</ZineButton>
					</div>
				</div>
			</div>
		</dialog>,
		document.body,
	);
}
