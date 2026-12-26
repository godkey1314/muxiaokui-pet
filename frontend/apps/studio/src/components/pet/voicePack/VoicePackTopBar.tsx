import type { SynthesizeVoicePackResponse, VoicePackView } from "@muxiaokui/shared";
import { ZineButton, ZineTicket } from "../../ZineUI";
import type { VoiceDraftSlot, VoicePackStats } from "./voicePackDraftHelpers";

export interface VoicePackTopBarPackSummary {
	voicePack: VoicePackView | null;
	draftSlots: readonly VoiceDraftSlot[];
	stats: VoicePackStats;
}

export interface VoicePackTopBarStatus {
	selectedModelName: string | null;
	loading: boolean;
	isPackAligned: boolean;
	saving: boolean;
	isReadonly: boolean;
	isDirty: boolean;
	anyWriteBusy: boolean;
	canSynthesize: boolean;
	synthBlockedHint?: string;
	synthBusyId: string | null;
	synthSummary: SynthesizeVoicePackResponse | null;
}

export interface VoicePackTopBarActions {
	onRefresh: () => void;
	onDiscard: () => void;
	onSaveAll: () => void;
	onBatchSynthesize: () => void;
}

export interface VoicePackTopBarProps {
	pack: VoicePackTopBarPackSummary;
	status: VoicePackTopBarStatus;
	actions: VoicePackTopBarActions;
}

export function VoicePackTopBar({ pack, status, actions }: VoicePackTopBarProps) {
	const { voicePack, draftSlots, stats } = pack;
	const {
		selectedModelName,
		loading,
		isPackAligned,
		saving,
		isReadonly,
		isDirty,
		anyWriteBusy,
		canSynthesize,
		synthBlockedHint,
		synthBusyId,
		synthSummary,
	} = status;
	const packBlocked = loading || !isPackAligned;

	return (
		<div className="space-y-2">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div className="flex flex-wrap items-center gap-2">
					<div className="flex items-center gap-2">
						<span className="font-extrabold">说话场景</span>
						<ZineTicket label={`${draftSlots.length} 个场景`} />
					</div>
					<ZineTicket label={`已配音 ${stats.readyLines}/${stats.totalLines}`} />
					<span className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
						{selectedModelName !== null ? (
							<>
								配音模型：<strong>{selectedModelName}</strong>
							</>
						) : (
							"尚未选用本地配音模型"
						)}
					</span>
				</div>

				<div className="flex flex-wrap items-center gap-1.5">
					<ZineButton
						variant="default"
						size="sm"
						disabled={loading || anyWriteBusy}
						onClick={actions.onRefresh}
					>
						{loading ? "加载中..." : "刷新"}
					</ZineButton>
					{!isReadonly && isDirty && (
						<ZineButton
							variant="default"
							size="sm"
							disabled={packBlocked || anyWriteBusy}
							onClick={actions.onDiscard}
						>
							放弃改动
						</ZineButton>
					)}
					<ZineButton
						variant="default"
						size="sm"
						disabled={packBlocked || isReadonly || anyWriteBusy || !isDirty}
						onClick={actions.onSaveAll}
					>
						{saving ? "保存中..." : isDirty ? "保存全部台词" : "台词已保存"}
					</ZineButton>
					<ZineButton
						variant="primary"
						size="sm"
						disabled={
							packBlocked || isReadonly || anyWriteBusy || stats.totalLines === 0 || !canSynthesize
						}
						title={synthBlockedHint}
						onClick={actions.onBatchSynthesize}
					>
						{synthBusyId === "__batch__"
							? "批量生成中..."
							: `一键批量配音${stats.pendingLines > 0 ? ` (${stats.pendingLines})` : ""}`}
					</ZineButton>
				</div>
			</div>

			{!packBlocked && voicePack && isReadonly && (
				<div
					className="rounded-lg px-3 py-1.5 text-[11px] font-bold"
					style={{
						background: "var(--color-warning-light)",
						color: "var(--color-warning-text)",
						border: "1px solid var(--color-amber-400)",
					}}
				>
					当前角色包为只读状态，请切换到你自己的角色包后再编辑台词和生成配音。
				</div>
			)}

			{synthBusyId !== null && (
				<div
					className="rounded-lg px-3 py-1.5 text-[11px] font-bold"
					style={{
						background: "var(--color-info-light)",
						color: "var(--color-info-text)",
						border: "1px solid var(--color-info)",
					}}
				>
					{synthBusyId === "__batch__"
						? "正在逐条生成未配音台词，请耐心等待（首次生成需要加载模型，稍慢属正常现象）..."
						: "正在为该条台词生成语音，请稍候..."}
				</div>
			)}

			{synthSummary && (
				<div
					className="space-y-1 rounded-lg px-3 py-1.5 text-[11px]"
					style={{
						background:
							synthSummary.failed.length === 0
								? "var(--color-success-light)"
								: "var(--color-warning-light)",
						color:
							synthSummary.failed.length === 0
								? "var(--color-success-text)"
								: "var(--color-warning-text)",
						border: `1px solid ${synthSummary.failed.length === 0 ? "var(--color-success)" : "var(--color-amber-400)"}`,
					}}
				>
					<div className="font-bold">
						配音结果：成功 {synthSummary.synthesized} 条 · 跳过已有 {synthSummary.skipped} 条 · 失败{" "}
						{synthSummary.failed.length} 条（耗时 {(synthSummary.elapsedMs / 1000).toFixed(1)} 秒）
					</div>
					{synthSummary.failed.length > 0 && (
						<ul className="list-disc space-y-0.5 pl-4 text-[10px]">
							{synthSummary.failed.map((fail) => {
								const slotLabel = draftSlots.find((s) => s.slot === fail.slot)?.label || fail.slot;
								return (
									<li key={`${fail.slot}:${fail.lineId}`}>
										「{slotLabel}」{fail.error}
									</li>
								);
							})}
						</ul>
					)}
				</div>
			)}
		</div>
	);
}
