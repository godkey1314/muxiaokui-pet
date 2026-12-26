import type { CharacterPackView, DSHPersonaListResponse, Live2DModelView } from "@muxiaokui/shared";
import { ZineButton } from "../ZineUI";

export interface Live2DBundleExportCardProps {
	exportTarget: Live2DModelView;
	exportPacks: readonly CharacterPackView[];
	exportIncludeVoice: boolean;
	exportVoicePackId: string;
	exportPersonas: DSHPersonaListResponse | null;
	exportPersonasLoading: boolean;
	exportIncludePersona: boolean;
	exportPersonaName: string;
	exportIncludePluginConfig: boolean;
	exportMinigameCandidates: readonly { id: string; name: string; version: string }[];
	exportIncludeMinigames: boolean;
	exportMinigameIds: readonly string[];
	exportingBundle: boolean;
	onClose: () => void;
	onSetExportIncludeVoice: (val: boolean) => void;
	onSetExportVoicePackId: (id: string) => void;
	onSetExportIncludePersona: (val: boolean) => void;
	onSetExportPersonaName: (name: string) => void;
	onSetExportIncludePluginConfig: (val: boolean) => void;
	onSetExportIncludeMinigames: (val: boolean) => void;
	onToggleExportMinigame: (id: string, checked: boolean) => void;
	onReloadExportOptions: () => void;
	onConfirmExport: () => void;
}

export function Live2DBundleExportCard(props: Live2DBundleExportCardProps) {
	const { exportTarget, exportPacks, exportPersonas, exportPersonasLoading, exportingBundle } =
		props;
	return (
		<div
			className="zine-clean-paper space-y-3 p-4 text-xs"
			style={{ borderWidth: "1.5px", borderColor: "var(--color-primary)" }}
		>
			<div className="flex items-center justify-between gap-2">
				<span className="font-extrabold">导出角色包：{exportTarget.name}</span>
				<button
					type="button"
					onClick={props.onClose}
					className="rounded px-2 py-0.5 text-[11px] opacity-75 hover:opacity-100"
				>
					关闭
				</button>
			</div>
			<p className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
				导出为标准目录 .zip 资产包：默认打包该角色的 Live2D 模型、构图参数与专属物品/演出/交互规则（
				<code>live2d/</code>），并可按需附加语音包、小游戏本体、DSH 角色卡与插件配置。
			</p>

			<div className="space-y-2 rounded-lg border border-current/15 p-2.5">
				<label className="flex items-center gap-2 font-bold">
					<input
						type="checkbox"
						checked={props.exportIncludeVoice}
						disabled={exportPacks.length === 0 || exportingBundle}
						onChange={(e) => props.onSetExportIncludeVoice(e.target.checked)}
					/>
					<span>可选：同时打包语音包（voice-pack/）</span>
				</label>
				{props.exportIncludeVoice && exportPacks.length > 0 && (
					<select
						value={props.exportVoicePackId}
						disabled={exportingBundle}
						onChange={(e) => props.onSetExportVoicePackId(e.target.value)}
						aria-label="选择要附带导出的语音包"
						className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
					>
						{exportPacks.map((p) => (
							<option key={p.id} value={p.id}>
								{p.name}
								{p.active ? "（当前使用）" : ""}
							</option>
						))}
					</select>
				)}
			</div>

			<div className="space-y-2 rounded-lg border border-current/15 p-2.5">
				<label className="flex items-center gap-2 font-bold">
					<input
						type="checkbox"
						checked={props.exportIncludeMinigames}
						disabled={props.exportMinigameCandidates.length === 0 || exportingBundle}
						onChange={(e) => props.onSetExportIncludeMinigames(e.target.checked)}
					/>
					<span>可选：附带小游戏本体（minigames/，默认不勾选）</span>
				</label>
				{props.exportMinigameCandidates.length === 0 ? (
					<div className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
						该角色当前未绑定任何自定义小游戏，无可附带的小游戏本体。
					</div>
				) : props.exportIncludeMinigames ? (
					<ul className="space-y-1 pl-1 text-[11px]">
						{props.exportMinigameCandidates.map((mg) => (
							<li key={mg.id}>
								<label className="flex items-center gap-1.5">
									<input
										type="checkbox"
										checked={props.exportMinigameIds.includes(mg.id)}
										disabled={exportingBundle}
										onChange={(e) => props.onToggleExportMinigame(mg.id, e.target.checked)}
									/>
									<span>
										{mg.name}（{mg.id} · v{mg.version}）
									</span>
								</label>
							</li>
						))}
					</ul>
				) : (
					<div className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
						该角色绑定了 {props.exportMinigameCandidates.length} 个自定义小游戏（
						{props.exportMinigameCandidates.map((mg) => mg.name).join("、")}
						）；勾选后会把游戏本体一并打包，对方导入时可单独选择是否安装。
					</div>
				)}
			</div>

			<div className="space-y-2 rounded-lg border border-current/15 p-2.5">
				<div className="flex items-center justify-between gap-2">
					<label className="flex items-center gap-2 font-bold">
						<input
							type="checkbox"
							checked={props.exportIncludePersona}
							disabled={
								exportingBundle ||
								exportPersonasLoading ||
								!exportPersonas?.dshInstalled ||
								exportPersonas.cards.length === 0
							}
							onChange={(e) => props.onSetExportIncludePersona(e.target.checked)}
						/>
						<span>可选：同时打包 DSH 角色卡（dsh-persona/）</span>
					</label>
					<button
						type="button"
						disabled={exportPersonasLoading}
						onClick={props.onReloadExportOptions}
						className="text-[10px] underline opacity-75 hover:opacity-100"
					>
						{exportPersonasLoading ? "检测中..." : "重新检测"}
					</button>
				</div>
				{exportPersonasLoading ? (
					<div className="text-[11px] opacity-70">正在检测本机 DSH 安装与角色卡...</div>
				) : !exportPersonas?.dshInstalled ? (
					<div className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
						未检测到本机安装 DSH 运行环境，本次可跳过角色卡，仅导出形象或语音包。
					</div>
				) : exportPersonas.cards.length === 0 ? (
					<div className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
						{exportPersonas.dshReady
							? "DSH 中尚未配置角色卡。"
							: "DSH 已安装但当前未启动，请先在桌宠开启 AI 对话或后台唤醒 DSH 后再检测。"}
					</div>
				) : (
					props.exportIncludePersona && (
						<select
							value={props.exportPersonaName}
							disabled={exportingBundle}
							onChange={(e) => props.onSetExportPersonaName(e.target.value)}
							aria-label="选择要附带导出的 DSH 角色卡"
							className="w-full rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none"
						>
							{exportPersonas.cards.map((card) => (
								<option key={card.name} value={card.name}>
									{card.name}
									{card.active ? "（当前启用）" : card.staged ? "（已暂存）" : ""}
								</option>
							))}
						</select>
					)
				)}
			</div>

			<div className="space-y-1.5 rounded-lg border border-current/15 p-2.5">
				<label className="flex items-center gap-2 font-bold">
					<input
						type="checkbox"
						checked={props.exportIncludePluginConfig}
						disabled={exportingBundle || exportPersonasLoading || !exportPersonas?.dshInstalled}
						onChange={(e) => props.onSetExportIncludePluginConfig(e.target.checked)}
					/>
					<span>可选：同时打包 DSH 插件配置（dsh-plugins/）</span>
				</label>
				<div className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
					{!exportPersonasLoading && !exportPersonas?.dshInstalled
						? "未检测到本机安装 DSH 运行环境，本次无法打包插件配置。"
						: "只含记忆插件的模式、人称与调参配置，不含聊天记忆内容；对方导入时可按需选择是否应用。"}
				</div>
			</div>

			<div className="flex items-center justify-end gap-2">
				<ZineButton variant="default" size="sm" disabled={exportingBundle} onClick={props.onClose}>
					取消
				</ZineButton>
				<ZineButton
					variant="primary"
					size="sm"
					disabled={exportingBundle}
					onClick={props.onConfirmExport}
				>
					{exportingBundle ? "打包导出中..." : "开始导出 .zip"}
				</ZineButton>
			</div>
		</div>
	);
}
