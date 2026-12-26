import type {
	BundleExportRequest,
	DSHPersonaListResponse,
	StudioApiClient,
} from "@muxiaokui/shared";
import { useCallback, useEffect, useRef, useState } from "react";
import { ZineButton } from "../../components/ZineUI";
import { formatFileSize } from "../../utils/format";

export interface RevokeTimerEntry {
	timerId: number;
	url: string;
}

export function clearBlobRevokeTimers(timersRef: React.MutableRefObject<RevokeTimerEntry[]>) {
	for (const entry of timersRef.current) {
		window.clearTimeout(entry.timerId);
		URL.revokeObjectURL(entry.url);
	}
	timersRef.current = [];
}

export function triggerBlobDownloadWithRevoke(
	blob: Blob,
	filename: string,
	timersRef: React.MutableRefObject<RevokeTimerEntry[]>,
) {
	const url = URL.createObjectURL(blob);
	try {
		const link = document.createElement("a");
		link.href = url;
		link.download = filename;
		document.body.appendChild(link);
		link.click();
		link.remove();
	} finally {
		const timerId = window.setTimeout(() => {
			URL.revokeObjectURL(url);
			timersRef.current = timersRef.current.filter((entry) => entry.timerId !== timerId);
		}, 1500);
		timersRef.current.push({ timerId, url });
	}
}

export async function runGuardedBundleExport<TBusy>(options: {
	api: StudioApiClient;
	busyValue: TBusy;
	idleValue: TBusy;
	busyRef: React.MutableRefObject<boolean>;
	abortRef: React.MutableRefObject<AbortController | null>;
	setBusy: (next: TBusy) => void;
	request: BundleExportRequest;
	formatSuccess: (filename: string, sizeText: string) => string;
	fallbackError: string;
	isActive: () => boolean;
	onFeedback: (fb: { ok: boolean; text: string } | null) => void;
	revokeTimersRef: React.MutableRefObject<RevokeTimerEntry[]>;
}): Promise<void> {
	const {
		api,
		busyValue,
		idleValue,
		busyRef,
		abortRef,
		setBusy,
		request,
		formatSuccess,
		fallbackError,
		isActive,
		onFeedback,
		revokeTimersRef,
	} = options;
	if (busyRef.current) return;
	busyRef.current = true;
	setBusy(busyValue);
	onFeedback(null);
	const ctrl = new AbortController();
	abortRef.current = ctrl;
	try {
		const { blob, filename } = await api.exportStudioBundleZip(request, ctrl.signal);
		if (ctrl.signal.aborted || !isActive()) return;
		triggerBlobDownloadWithRevoke(blob, filename, revokeTimersRef);
		onFeedback({ ok: true, text: formatSuccess(filename, formatFileSize(blob.size)) });
	} catch (err) {
		if (ctrl.signal.aborted || !isActive()) return;
		if (err instanceof DOMException && err.name === "AbortError") return;
		onFeedback({ ok: false, text: err instanceof Error ? err.message : fallbackError });
	} finally {
		if (abortRef.current === ctrl) abortRef.current = null;
		busyRef.current = false;
		if (isActive()) setBusy(idleValue);
	}
}

export interface DshPersonaExportPanelProps {
	api: StudioApiClient;
	exportingPersona: boolean;
	onExportPersonaCard: (personaName: string, includePluginConfig: boolean) => void;
	onFeedback: (fb: { ok: boolean; text: string } | null) => void;
}

export function DshPersonaExportPanel({
	api,
	exportingPersona,
	onExportPersonaCard,
	onFeedback,
}: DshPersonaExportPanelProps) {
	const [dshPersonas, setDshPersonas] = useState<DSHPersonaListResponse | null>(null);
	const [dshPersonasLoading, setDshPersonasLoading] = useState(false);
	const [selectedPersonaName, setSelectedPersonaName] = useState("");
	const [exportIncludePluginConfig, setExportIncludePluginConfig] = useState(true);

	const personaAbortRef = useRef<AbortController | null>(null);
	const personaSeqRef = useRef(0);
	const onFeedbackRef = useRef(onFeedback);
	onFeedbackRef.current = onFeedback;

	const loadDSHPersonas = useCallback(async () => {
		personaAbortRef.current?.abort();
		const ctrl = new AbortController();
		personaAbortRef.current = ctrl;
		const seq = ++personaSeqRef.current;

		setDshPersonasLoading(true);
		try {
			const res = await api.listStudioDSHPersonas(ctrl.signal);
			if (ctrl.signal.aborted || seq !== personaSeqRef.current) {
				return;
			}
			setDshPersonas(res);
			const activeCard = res.cards.find((c) => c.active)?.name ?? res.cards[0]?.name ?? "";
			setSelectedPersonaName((prev) =>
				prev && res.cards.some((c) => c.name === prev) ? prev : activeCard,
			);
		} catch (err) {
			if (ctrl.signal.aborted || (err instanceof DOMException && err.name === "AbortError")) {
				return;
			}
			if (seq === personaSeqRef.current) {
				onFeedbackRef.current({
					ok: false,
					text: err instanceof Error ? err.message : "检测 DSH 角色卡失败",
				});
			}
		} finally {
			if (!ctrl.signal.aborted && seq === personaSeqRef.current) {
				setDshPersonasLoading(false);
			}
		}
	}, [api]);

	useEffect(() => {
		void loadDSHPersonas();
		return () => {
			personaAbortRef.current?.abort();
		};
	}, [loadDSHPersonas]);

	return (
		<div className="zine-clean-paper mb-5 space-y-2.5 p-4 text-xs">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<span className="font-extrabold">单独导出 DSH 角色卡（dsh-persona/）</span>
				<button
					type="button"
					disabled={dshPersonasLoading}
					onClick={() => void loadDSHPersonas()}
					className="text-[11px] underline opacity-75 hover:opacity-100"
				>
					{dshPersonasLoading ? "检测中..." : "重新检测 DSH"}
				</button>
			</div>
			{dshPersonasLoading ? (
				<p className="text-[11px] opacity-70">正在检测本机 DSH 安装与可用角色卡...</p>
			) : !dshPersonas?.dshInstalled ? (
				<p className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
					未检测到本机安装 DSH
					运行环境。请先前往「环境监测」一键补齐运行环境并启动对话大脑后再导出角色卡；导入角色卡时即使未安装
					DSH 也会自动暂存。
				</p>
			) : dshPersonas.cards.length === 0 ? (
				<p className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
					{dshPersonas.dshReady
						? "DSH 中暂无可导出的角色卡。"
						: "DSH 已安装但当前未运行，请先开启 AI 对话或在后台唤醒 DSH 后再检测。"}
				</p>
			) : (
				<div className="space-y-2.5">
					<div className="flex flex-wrap items-center gap-2">
						<select
							value={selectedPersonaName}
							disabled={exportingPersona}
							onChange={(e) => setSelectedPersonaName(e.target.value)}
							aria-label="选择要导出的 DSH 角色卡"
							className="min-w-[200px] flex-1 rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
						>
							{dshPersonas.cards.map((card) => (
								<option key={card.name} value={card.name}>
									{card.name}
									{card.active ? "（当前启用）" : card.staged ? "（已暂存）" : ""}
								</option>
							))}
						</select>
						<ZineButton
							variant="primary"
							size="sm"
							disabled={exportingPersona || !selectedPersonaName}
							onClick={() => onExportPersonaCard(selectedPersonaName, exportIncludePluginConfig)}
						>
							{exportingPersona ? "导出中..." : "导出角色卡 .zip"}
						</ZineButton>
					</div>
					<label className="flex items-start gap-2 text-[11px]">
						<input
							type="checkbox"
							className="mt-0.5"
							checked={exportIncludePluginConfig}
							disabled={exportingPersona}
							onChange={(e) => setExportIncludePluginConfig(e.target.checked)}
						/>
						<span>
							<span className="font-bold">同时导出 DSH 插件配置（dsh-plugins/）</span>
							<span className="block opacity-70">
								只含记忆插件的模式、人称与调参配置，不含聊天记忆内容
							</span>
						</span>
					</label>
				</div>
			)}
		</div>
	);
}
