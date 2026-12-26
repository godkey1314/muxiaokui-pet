import { VOICE_PACK_MAX_GROUPS } from "@muxiaokui/shared";
import { useState } from "react";
import { formatFileSize, formatMediaDuration } from "../../../utils/format";
import { ZineButton, ZineStamp, ZineTicket } from "../../ZineUI";
import type {
	ResolvedVoiceGrouping,
	VoiceDraftLine,
	VoiceDraftSlot,
	VoiceLineAudioMeta,
} from "./voicePackDraftHelpers";

export interface VoiceSlotEditorPermissions {
	isReadonly: boolean;
	anyWriteBusy: boolean;
	canSynthesize: boolean;
	synthBlockedHint?: string;
}

export interface VoiceSlotEditorBusyIds {
	synthBusyId: string | null;
	uploadingLineId: string | null;
	deletingAudioId: string | null;
	activeAuditionLineId: string | null;
}

export interface VoiceSlotEditorCatalog {
	selectableSpeakers: readonly string[];
	resolvedGrouping: ResolvedVoiceGrouping;
	lineAudioMap: ReadonlyMap<string, VoiceLineAudioMeta>;
}

export interface VoiceSlotEditorSlotActions {
	onUpdateLabel: (slotKey: string, label: string) => void;
	onRemoveSlot: (slotKey: string) => void;
	onToggleGroup: (slotKey: string, groupId: string) => void;
	onOpenNewGroup: () => void;
}

export interface VoiceSlotEditorLineActions {
	onAddLine: (slotKey: string) => void;
	onUpdateLine: (slotKey: string, lineId: string, patch: Partial<VoiceDraftLine>) => void;
	onRemoveLine: (slotKey: string, lineId: string) => void;
	onSynthesizeOne: (lineId: string) => void;
	onTriggerUploadAudio: (lineId: string) => void;
	onToggleAudition: (line: VoiceDraftLine, audioUrl: string) => void;
	onDeleteAudio: (lineId: string) => void;
}

export interface VoiceSlotLinesEditorProps {
	selectedSlot: VoiceDraftSlot | null;
	transientResetNonce: number;
	permissions: VoiceSlotEditorPermissions;
	busyIds: VoiceSlotEditorBusyIds;
	catalog: VoiceSlotEditorCatalog;
	slotActions: VoiceSlotEditorSlotActions;
	lineActions: VoiceSlotEditorLineActions;
}

export function VoiceSlotLinesEditor({
	selectedSlot,
	transientResetNonce,
	permissions,
	busyIds,
	catalog,
	slotActions,
	lineActions,
}: VoiceSlotLinesEditorProps) {
	const { isReadonly, anyWriteBusy, canSynthesize, synthBlockedHint } = permissions;
	const { synthBusyId, uploadingLineId, deletingAudioId, activeAuditionLineId } = busyIds;
	const { selectableSpeakers, resolvedGrouping, lineAudioMap } = catalog;
	const [confirmRemoveSlot, setConfirmRemoveSlot] = useState<string | null>(null);
	const currentSlotKey = selectedSlot?.slot ?? "";
	const resetKey = `${currentSlotKey}:${transientResetNonce}`;
	const [prevResetKey, setPrevResetKey] = useState(resetKey);
	if (resetKey !== prevResetKey) {
		setPrevResetKey(resetKey);
		setConfirmRemoveSlot(null);
	}

	if (!selectedSlot) {
		return (
			<div className="flex min-w-0 flex-col lg:min-h-0 lg:col-span-8 xl:col-span-9">
				<div
					className="zine-clean-paper flex flex-1 items-center justify-center p-6 text-center text-xs"
					style={{ color: "var(--zine-paper-fg-2)" }}
				>
					请从左侧选择一个说话场景查看或编辑台词，或添加新场景。
				</div>
			</div>
		);
	}

	const assignedGroups = resolvedGrouping.slotGroupMap.get(selectedSlot.slot) ?? [];

	return (
		<div className="flex min-w-0 flex-col lg:min-h-0 lg:col-span-8 xl:col-span-9">
			<div className="zine-clean-paper flex flex-1 flex-col p-3.5 lg:min-h-0">
				<div className="zine-dashed-bottom mb-3 flex shrink-0 flex-wrap items-center justify-between gap-2 pb-2.5">
					<div className="flex min-w-0 flex-wrap items-center gap-2">
						{isReadonly ? (
							<span className="text-sm font-extrabold">
								{selectedSlot.label || selectedSlot.slot}
							</span>
						) : (
							<input
								type="text"
								value={selectedSlot.label}
								onChange={(e) => slotActions.onUpdateLabel(selectedSlot.slot, e.target.value)}
								aria-label="场景名称"
								className="w-48 rounded border border-current/20 bg-transparent px-2 py-0.5 text-xs font-extrabold focus:outline-none"
							/>
						)}
						<ZineTicket label={`${selectedSlot.lines.length} 条台词`} />
					</div>

					{!isReadonly && (
						<div className="flex items-center gap-1.5">
							<ZineButton
								variant="default"
								size="sm"
								onClick={() => lineActions.onAddLine(selectedSlot.slot)}
							>
								+ 加台词
							</ZineButton>
							{confirmRemoveSlot === selectedSlot.slot ? (
								<>
									<ZineButton
										variant="danger"
										size="sm"
										onClick={() => {
											slotActions.onRemoveSlot(selectedSlot.slot);
											setConfirmRemoveSlot(null);
										}}
									>
										确认删除场景
									</ZineButton>
									<ZineButton
										variant="default"
										size="sm"
										onClick={() => setConfirmRemoveSlot(null)}
									>
										取消
									</ZineButton>
								</>
							) : (
								<ZineButton
									variant="danger"
									size="sm"
									onClick={() => setConfirmRemoveSlot(selectedSlot.slot)}
								>
									删除场景
								</ZineButton>
							)}
						</div>
					)}
				</div>

				<div className="mb-3 flex shrink-0 flex-wrap items-center gap-1.5 text-[11px]">
					<span className="font-bold opacity-75">所属分组：</span>
					{isReadonly ? (
						assignedGroups.length === 0 ? (
							<span className="text-[10px] opacity-65">未分组</span>
						) : (
							assignedGroups.map((gid) => {
								const grp = resolvedGrouping.groups.find((g) => g.id === gid);
								return <ZineStamp key={gid} label={grp?.label ?? gid} tone="info" />;
							})
						)
					) : (
						<>
							{resolvedGrouping.groups.map((grp) => {
								const checked = assignedGroups.includes(grp.id);
								return (
									<button
										key={grp.id}
										type="button"
										onClick={() => slotActions.onToggleGroup(selectedSlot.slot, grp.id)}
										className={`rounded-md border px-2 py-0.5 text-[10px] font-bold transition ${
											checked
												? "border-amber-500 bg-amber-400/30"
												: "border-current/20 opacity-75 hover:opacity-100"
										}`}
									>
										{checked ? "✓ " : "+ "}
										{grp.label}
									</button>
								);
							})}
							{resolvedGrouping.groups.length === 0 && (
								<span className="text-[10px] opacity-65">暂无分组</span>
							)}
							{assignedGroups.length === 0 && resolvedGrouping.groups.length > 0 && (
								<span className="text-[10px] opacity-60">（当前未分组）</span>
							)}
							{resolvedGrouping.groups.length < VOICE_PACK_MAX_GROUPS && (
								<button
									type="button"
									onClick={slotActions.onOpenNewGroup}
									className="rounded-md border border-dashed border-current/35 px-2 py-0.5 text-[10px] font-bold opacity-80 transition hover:border-amber-500 hover:bg-amber-500/15 hover:opacity-100"
								>
									+ 新分组
								</button>
							)}
						</>
					)}
				</div>

				{selectedSlot.lines.length === 0 ? (
					<div
						className="flex flex-1 items-center justify-center py-6 text-xs"
						style={{ color: "var(--zine-paper-fg-2)" }}
					>
						该场景暂无台词，点击右上角「+ 加台词」添加。
					</div>
				) : (
					<div className="flex-1 space-y-2.5 overflow-y-auto pr-1 lg:min-h-0">
						{selectedSlot.lines.map((line, lineIdx) => {
							const audioMeta = lineAudioMap.get(line.id);
							const isReady = Boolean(audioMeta?.audioReady && audioMeta.audioUrl);
							const isPlaying = activeAuditionLineId === line.id;
							const isSynthesizing = synthBusyId === line.id;
							const isUploading = uploadingLineId === line.id;
							const isDeletingAudio = deletingAudioId === line.id;
							const hasUnlistedSpeaker =
								line.speakerSlot.trim().length > 0 &&
								!selectableSpeakers.includes(line.speakerSlot.trim());

							const durationText =
								isReady && audioMeta?.durationSec != null && audioMeta.durationSec > 0
									? formatMediaDuration(audioMeta.durationSec)
									: "";
							const technicalAudioTitle =
								isReady && audioMeta
									? [
											durationText,
											audioMeta.sampleRate != null && audioMeta.sampleRate > 0
												? `${audioMeta.sampleRate} Hz`
												: "",
											audioMeta.sizeBytes != null && audioMeta.sizeBytes > 0
												? formatFileSize(audioMeta.sizeBytes)
												: "",
										]
											.filter(Boolean)
											.join(" · ")
									: undefined;

							return (
								<div
									key={line.id}
									className="space-y-2 rounded-xl border border-current/15 bg-black/5 p-3"
								>
									<div className="flex flex-wrap items-center justify-between gap-2">
										<div className="flex flex-wrap items-center gap-1.5">
											<span className="text-[11px] font-extrabold opacity-80">
												台词 #{lineIdx + 1}
											</span>
											<ZineStamp
												label={isSynthesizing ? "生成中..." : isReady ? "配音就绪" : "未配音"}
												tone={isSynthesizing ? "info" : isReady ? "success" : "neutral"}
											/>
											{durationText && (
												<span
													className="text-[10px]"
													style={{ color: "var(--zine-paper-fg-2)" }}
													title={technicalAudioTitle}
												>
													时长 {durationText}
												</span>
											)}
										</div>

										<div className="flex flex-wrap items-center gap-1.5">
											{!isReadonly && (
												<ZineButton
													variant="primary"
													size="sm"
													disabled={anyWriteBusy || !line.text.trim() || !canSynthesize}
													title={synthBlockedHint}
													onClick={() => lineActions.onSynthesizeOne(line.id)}
												>
													{isSynthesizing ? "生成中..." : isReady ? "重新生成" : "一键配音"}
												</ZineButton>
											)}
											{!isReadonly && (
												<ZineButton
													variant="default"
													size="sm"
													disabled={anyWriteBusy}
													onClick={() => lineActions.onTriggerUploadAudio(line.id)}
												>
													{isUploading ? "上传中..." : "上传音频"}
												</ZineButton>
											)}
											{isReady && audioMeta?.audioUrl && (
												<ZineButton
													variant={isPlaying ? "danger" : "default"}
													size="sm"
													onClick={() =>
														lineActions.onToggleAudition(line, audioMeta.audioUrl ?? "")
													}
												>
													{isPlaying ? "停止试听 ■" : "试听 ▶"}
												</ZineButton>
											)}
											{!isReadonly && isReady && (
												<ZineButton
													variant="danger"
													size="sm"
													disabled={anyWriteBusy}
													onClick={() => lineActions.onDeleteAudio(line.id)}
												>
													{isDeletingAudio ? "删除中..." : "删配音"}
												</ZineButton>
											)}
											{!isReadonly && (
												<button
													type="button"
													onClick={() => lineActions.onRemoveLine(selectedSlot.slot, line.id)}
													className="ml-1 text-[11px] font-bold opacity-70 hover:opacity-100"
													style={{ color: "var(--color-danger-text)" }}
												>
													移除该条
												</button>
											)}
										</div>
									</div>

									<div className="grid gap-2.5 sm:grid-cols-12">
										<label className="space-y-1 sm:col-span-5">
											<span className="block text-[10px] font-bold opacity-80">语音朗读内容</span>
											<input
												type="text"
												value={line.text}
												disabled={isReadonly}
												onChange={(e) =>
													lineActions.onUpdateLine(selectedSlot.slot, line.id, {
														text: e.target.value,
													})
												}
												placeholder="输入桌宠会念出来的台词内容"
												className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none disabled:opacity-60"
											/>
										</label>
										<label className="space-y-1 sm:col-span-4">
											<span className="block text-[10px] font-bold opacity-80">
												头顶气泡文字（可选）
											</span>
											<input
												type="text"
												value={line.bubbleText}
												disabled={isReadonly}
												onChange={(e) =>
													lineActions.onUpdateLine(selectedSlot.slot, line.id, {
														bubbleText: e.target.value,
													})
												}
												placeholder="留空则不显示气泡"
												className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none disabled:opacity-60"
											/>
										</label>
										<label
											className={
												selectableSpeakers.length > 0 ? "space-y-1 sm:col-span-3" : "hidden"
											}
										>
											<span className="block text-[10px] font-bold opacity-80">音色</span>
											<select
												value={line.speakerSlot}
												disabled={isReadonly}
												onChange={(e) =>
													lineActions.onUpdateLine(selectedSlot.slot, line.id, {
														speakerSlot: e.target.value,
													})
												}
												className="w-full rounded-lg border border-current/20 bg-transparent px-2 py-1.5 text-[11px] focus:outline-none disabled:opacity-60"
											>
												<option value="">默认音色</option>
												{selectableSpeakers.map((sp) => (
													<option key={sp} value={sp}>
														{sp}
													</option>
												))}
												{hasUnlistedSpeaker && (
													<option value={line.speakerSlot}>{line.speakerSlot}</option>
												)}
											</select>
										</label>
									</div>
								</div>
							);
						})}
					</div>
				)}
			</div>
		</div>
	);
}
