import type { CharacterPackView, PackMediaSlot } from "@muxiaokui/shared";
import { PackMediaSlotCard } from "../../components/PackMediaSlotCard";
import { ZineButton, ZineCard, ZineTicket } from "../../components/ZineUI";
import type { PackMetaDraft } from "./useAssetsWorkspaceController";

export interface PackMetaEditorStatus {
	metaDirty: boolean;
	savingMeta: boolean;
	activatingId: string | null;
	uploadingOp: { packId: string; slotKey: string } | null;
}

export interface PackMetaEditorActions {
	onPatchDraft: (patch: Partial<PackMetaDraft>) => void;
	onSaveMeta: () => void;
	onActivatePack: (packId: string) => void;
	onUploadMedia: (slot: PackMediaSlot, file: File) => void;
	onDeleteMedia: (slot: PackMediaSlot) => void;
	onJumpToVoicePackTab: () => void;
}

export interface PackMetaEditorFormProps {
	pack: CharacterPackView;
	activePackName: string;
	draft: PackMetaDraft;
	status: PackMetaEditorStatus;
	actions: PackMetaEditorActions;
}

export function PackMetaEditorForm({
	pack,
	activePackName,
	draft,
	status,
	actions,
}: PackMetaEditorFormProps) {
	const isUploadingRefAudio =
		status.uploadingOp?.packId === pack.id && status.uploadingOp.slotKey === "refAudio";

	return (
		<ZineCard
			title={`正在编辑：${pack.name}`}
			subtitle={
				pack.active
					? "这是桌宠当前使用的角色包，修改后会自动转换音频格式并立即对桌宠生效。"
					: `桌宠当前使用的是「${activePackName}」。改好后点右侧「设为当前使用」，桌宠就会换成这个角色包。`
			}
			headerRight={
				<div className="flex flex-wrap items-center gap-2">
					<ZineButton variant="default" size="sm" onClick={actions.onJumpToVoicePackTab}>
						编辑台词与语音包 →
					</ZineButton>
					{!pack.active && (
						<ZineButton
							variant="primary"
							size="sm"
							disabled={status.activatingId !== null}
							onClick={() => actions.onActivatePack(pack.id)}
						>
							{status.activatingId === pack.id ? "切换中..." : "设为当前使用"}
						</ZineButton>
					)}
					<ZineButton
						variant="primary"
						size="sm"
						disabled={status.savingMeta || !status.metaDirty}
						onClick={actions.onSaveMeta}
					>
						{status.savingMeta ? "保存中..." : status.metaDirty ? "保存设定" : "已保存"}
					</ZineButton>
				</div>
			}
		>
			<div className="grid gap-4 lg:grid-cols-12">
				<div className="zine-clean-paper grid gap-3 p-4 text-xs md:grid-cols-2 lg:col-span-7">
					<label className="space-y-1">
						<span className="block text-[11px] font-bold">角色包名称</span>
						<input
							name="packEditName"
							type="text"
							value={draft.name}
							onChange={(e) => actions.onPatchDraft({ name: e.target.value })}
							className="w-full rounded-lg border border-current/20 bg-transparent px-3 py-1.5 text-xs focus:outline-none disabled:opacity-60"
						/>
					</label>
					<label className="space-y-1">
						<span className="block text-[11px] font-bold">角色包简介</span>
						<input
							name="packEditDesc"
							type="text"
							value={draft.description}
							onChange={(e) => actions.onPatchDraft({ description: e.target.value })}
							className="w-full rounded-lg border border-current/20 bg-transparent px-3 py-1.5 text-xs focus:outline-none disabled:opacity-60"
						/>
					</label>
					<label className="space-y-1 md:col-span-2">
						<span className="block text-[11px] font-bold">抖音主页链接（可选）</span>
						<input
							name="packEditDouyinUrl"
							type="text"
							value={draft.douyinUrl}
							onChange={(e) => actions.onPatchDraft({ douyinUrl: e.target.value })}
							placeholder="https://v.douyin.com/... ；填写后桌宠旁会多出一个音符球，点击在浏览器打开抖音主页"
							className="w-full rounded-lg border border-current/20 bg-transparent px-3 py-1.5 text-xs focus:outline-none disabled:opacity-60"
						/>
					</label>
					<label className="space-y-1 md:col-span-2">
						<span className="block text-[11px] font-bold">
							参考音色对应的台词（须与录音逐字一致）
						</span>
						<textarea
							name="packEditRefText"
							rows={2}
							value={draft.refText}
							onChange={(e) => actions.onPatchDraft({ refText: e.target.value })}
							placeholder="与参考音频逐字一致的中文文本，可显著提升音色相似度"
							className="w-full resize-y rounded-lg border border-current/20 bg-transparent px-3 py-1.5 text-xs leading-relaxed focus:outline-none disabled:opacity-60"
						/>
					</label>
					<label className="space-y-1 md:col-span-2">
						<span className="block text-[11px] font-bold">角色设定备注（可选）</span>
						<textarea
							name="packEditPrompt"
							rows={2}
							value={draft.systemPrompt}
							onChange={(e) => actions.onPatchDraft({ systemPrompt: e.target.value })}
							className="w-full resize-y rounded-lg border border-current/20 bg-transparent px-3 py-1.5 text-xs leading-relaxed focus:outline-none disabled:opacity-60"
						/>
					</label>
				</div>

				<div className="lg:col-span-5">
					<PackMediaSlotCard
						slotInputName="packMediaRefAudio"
						title="参考音色（用于声音克隆）"
						spec="支持常见音频格式（wav / mp3 / m4a 等），最大 32MB；上传后会自动转换成标准语音格式。"
						accept=".wav,.mp3,.m4a,.aac,.ogg,.opus,.flac,.webm,audio/*"
						media={pack.refAudio}
						busy={isUploadingRefAudio}
						otherUploadBusy={status.uploadingOp !== null && !isUploadingRefAudio}
						allowDelete
						extraHeader={
							pack.refAudio.sampleRate === 16000 && pack.refAudio.channels === 1 ? (
								<ZineTicket label="音频格式已达标" />
							) : undefined
						}
						onUploadFile={(file) => actions.onUploadMedia("refAudio", file)}
						onDelete={() => actions.onDeleteMedia("refAudio")}
					/>
				</div>
			</div>
		</ZineCard>
	);
}
