import { type ModelView, formatBuiltinTtsSpeakerLabel } from "@muxiaokui/shared";
import { useState } from "react";
import { useConfirm } from "../StudioConfirmDialog";
import { ZineButton, ZineStamp, ZineTicket } from "../ZineUI";
import type { StudioTtsEngineState } from "./useStudioTtsEngine";

export interface VoiceEnginePanelProps {
	engine: StudioTtsEngineState;
}

function modelStatusStamp(model: ModelView): {
	label: string;
	tone: "success" | "info" | "neutral" | "danger";
} {
	switch (model.status) {
		case "ready":
			return { label: "已就绪", tone: "success" };
		case "downloading":
			return { label: `下载中 ${Math.round(model.download.percent)}%`, tone: "info" };
		case "corrupted":
			return { label: "文件损坏", tone: "danger" };
		default:
			return { label: "未下载", tone: "neutral" };
	}
}

export function VoiceEnginePanel({ engine }: VoiceEnginePanelProps) {
	const confirm = useConfirm();
	const [importOpen, setImportOpen] = useState(false);
	const [importPath, setImportPath] = useState("");
	const [importBusy, setImportBusy] = useState(false);
	const [importError, setImportError] = useState<string | null>(null);
	const busy = engine.modelBusyId !== null;
	const switchDisabled = !engine.loaded || !engine.features || engine.voiceSpeakBusy;
	const switchTitle = switchDisabled
		? !engine.features
			? engine.featuresLoaded || !engine.loaded || !engine.loadError
				? "正在读取语音播报开关…"
				: "语音播报开关读取失败，请点击上方「重试」。"
			: "正在切换语音播报…"
		: undefined;

	async function handleImportSubmit() {
		if (importBusy || importPath.trim() === "") {
			return;
		}
		setImportBusy(true);
		setImportError(null);
		const result = await engine.importModel(importPath);
		setImportBusy(false);
		if (result.ok) {
			setImportPath("");
			setImportOpen(false);
		} else {
			setImportError(result.message);
		}
	}

	return (
		<div className="zine-clean-paper shrink-0 space-y-2 p-2.5 text-xs">
			<div className="flex flex-wrap items-center justify-between gap-2">
				<div className="flex flex-wrap items-center gap-2">
					<span className="font-extrabold">语音模型</span>
					<ZineTicket
						label={
							engine.selectedModel
								? `当前模型：${engine.selectedModel.name}`
								: engine.ttsConfig?.mode === "api"
									? "当前模式：第三方 API"
									: engine.selectedModelId
										? "所选模型尚未就绪"
										: "未选用本地模型"
						}
					/>
					<span className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
						{engine.voiceSpeakStatusText}
					</span>
				</div>

				<div className="flex flex-wrap items-center gap-2">
					<label
						className="inline-flex cursor-pointer items-center gap-1.5 text-[11px] font-extrabold"
						title={switchTitle}
					>
						<input
							type="checkbox"
							role="switch"
							aria-checked={engine.voiceSpeakEnabled}
							name="voiceSpeakEnabled"
							checked={engine.voiceSpeakEnabled}
							disabled={switchDisabled}
							onChange={(e) => void engine.setVoiceSpeakEnabled(e.target.checked)}
						/>
						<span>对话语音播报</span>
						{engine.voiceSpeakBusy && <span className="opacity-70">切换中…</span>}
					</label>
					<ZineButton
						variant="default"
						size="sm"
						onClick={() => {
							setImportOpen((prev) => !prev);
							setImportError(null);
						}}
					>
						{importOpen ? "收起导入" : "导入本地模型"}
					</ZineButton>
				</div>
			</div>

			<p className="text-[11px] leading-relaxed" style={{ color: "var(--zine-paper-fg-2)" }}>
				在此下载并选用语音模型，在「台词与语音包」合成配音时将直接使用当前选用的模型；开启「对话语音播报」后，桌宠端与本面板实时联动。
				说话不再区分固定风格，音色选项完全跟随所选模型。
			</p>

			{importOpen && (
				<div
					id="local-model-import-form"
					className="space-y-1.5 rounded-lg px-2.5 py-2 text-[11px]"
					style={{ background: "var(--color-cream-200)" }}
				>
					<div className="text-xs font-extrabold">导入本地语音模型</div>
					<p className="leading-relaxed" style={{ color: "var(--zine-paper-fg-2)" }}>
						填入本机已下载好的 Qwen3-TTS 模型文件夹绝对路径（支持 Base 零样本克隆模型与 custom_voice
						微调模型，文件夹需包含 config.json、model.safetensors、speech_tokenizer/
						与分词文件），导入会把整个文件夹复制到模型目录的 tts/&lt;文件夹名&gt;/ 下。
						{engine.modelsDir ? ` 当前模型目录：${engine.modelsDir}` : ""}
					</p>
					<div className="flex flex-wrap items-center gap-1.5">
						<input
							type="text"
							name="localModelImportPath"
							value={importPath}
							disabled={importBusy}
							onChange={(e) => {
								setImportPath(e.target.value);
								setImportError(null);
							}}
							onKeyDown={(e) => {
								if (e.key === "Enter" && !e.nativeEvent.isComposing) {
									e.preventDefault();
									void handleImportSubmit();
								}
							}}
							placeholder={"例如 D:\\models\\Qwen3-TTS-12Hz-1.7B-Base"}
							aria-label="本地模型文件夹路径"
							className="min-w-0 flex-1 rounded-lg border border-current/20 bg-transparent px-2.5 py-1.5 text-xs focus:outline-none disabled:opacity-60"
						/>
						<ZineButton
							variant="primary"
							size="sm"
							disabled={importBusy || importPath.trim() === ""}
							onClick={() => void handleImportSubmit()}
						>
							{importBusy ? "导入中…" : "校验并导入"}
						</ZineButton>
					</div>
					{importError && (
						<div
							role="alert"
							className="font-semibold"
							style={{ color: "var(--color-danger-text)" }}
						>
							{importError}
						</div>
					)}
				</div>
			)}

			{engine.loadError && (
				<div
					className="flex flex-wrap items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 text-[11px]"
					style={{
						background: "var(--color-danger-light)",
						color: "var(--color-danger-text)",
						border: "1px solid var(--color-danger)",
					}}
				>
					<span>{engine.loadError}</span>
					<ZineButton variant="default" size="sm" onClick={() => void engine.refresh()}>
						重试
					</ZineButton>
				</div>
			)}

			<div className="grid gap-1.5">
				{engine.models.length === 0 && (
					<div
						className="rounded-lg px-2.5 py-2 text-[11px]"
						style={{ background: "var(--color-cream-200)", color: "var(--zine-paper-fg-2)" }}
					>
						{engine.modelsLoaded
							? "未检测到可用的语音模型，请检查模型目录或在桌宠端刷新模型列表。"
							: engine.loadError
								? "语音模型列表加载失败，请点击上方「重试」。"
								: "正在读取语音模型列表…"}
					</div>
				)}

				{engine.models.map((model) => {
					const status = modelStatusStamp(model);
					const isCurrent = engine.selectedModel?.id === model.id;
					const isCustomVoice = (model.speakers?.length ?? 0) > 0;
					const downloading = model.status === "downloading" || model.download?.active === true;
					const percent = Math.max(0, Math.min(100, Math.round(model.download?.percent ?? 0)));
					const canDelete =
						!model.readOnly && (model.status === "ready" || model.status === "corrupted");
					return (
						<div
							key={model.id}
							className="zine-dashed-top flex flex-wrap items-center justify-between gap-2 pt-2 first:border-t-0 first:pt-0"
						>
							<div className="min-w-0 flex-1 space-y-0.5">
								<div className="flex flex-wrap items-center gap-1.5">
									<span className="font-extrabold">{model.name}</span>
									<ZineStamp label={status.label} tone={status.tone} />
									{model.readOnly && <ZineStamp label="外置检测" tone="info" />}
									{isCurrent && <ZineStamp label="使用中" tone="primary" />}
									{model.hardwareTag && <ZineTicket label={model.hardwareTag} />}
									{model.sizeHintMb > 0 && (
										<ZineTicket label={`${Math.round(model.sizeHintMb)} MB`} />
									)}
								</div>
								<div className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
									{model.description}
								</div>
								<div className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
									{isCustomVoice
										? `内置音色：${(model.speakers ?? []).join("、")}`
										: "零样本克隆模型：无内置音色，合成时使用角色包参考音频"}
								</div>
								{isCurrent && (model.speakers?.length ?? 0) > 1 && (
									<div className="flex flex-wrap items-center gap-1.5 pt-1">
										<span className="text-[11px] font-bold">对话播报音色：</span>
										<select
											aria-label="选择内置播报音色"
											disabled={busy}
											value={engine.selectedSpeaker}
											onChange={(e) => void engine.selectSpeaker(e.target.value)}
											className="rounded-lg border border-current/25 bg-transparent px-2 py-0.5 text-[11px] font-semibold focus:outline-none disabled:opacity-60"
										>
											{(model.speakers ?? []).map((spk) => (
												<option key={spk} value={spk}>
													{formatBuiltinTtsSpeakerLabel(spk)}
												</option>
											))}
										</select>
									</div>
								)}
								{downloading && (
									<div
										className="h-1.5 w-full max-w-xs overflow-hidden rounded-full"
										style={{ background: "var(--color-cream-200)" }}
									>
										<div
											className="h-full rounded-full transition-all"
											style={{
												width: `${percent}%`,
												background: "var(--color-periwinkle-500)",
											}}
										/>
									</div>
								)}
								{model.download?.error && (
									<div className="text-[11px]" style={{ color: "var(--color-danger-text)" }}>
										下载失败：{model.download.error}
									</div>
								)}
							</div>

							<div className="flex shrink-0 flex-wrap items-center gap-1.5">
								{downloading ? (
									<ZineButton
										variant="default"
										size="sm"
										disabled={busy}
										onClick={() => void engine.cancelDownload(model.id)}
									>
										取消下载
									</ZineButton>
								) : model.status === "ready" ? (
									isCurrent ? null : (
										<ZineButton
											variant="primary"
											size="sm"
											disabled={busy}
											onClick={() => void engine.selectModel(model.id)}
										>
											{engine.modelBusyId === model.id ? "切换中…" : "使用此模型"}
										</ZineButton>
									)
								) : !model.readOnly ? (
									<ZineButton
										variant="primary"
										size="sm"
										disabled={busy || model.status === "corrupted"}
										title={
											model.status === "corrupted" ? "模型文件损坏，请先删除后重新下载" : undefined
										}
										onClick={() => void engine.startDownload(model.id)}
									>
										{engine.modelBusyId === model.id ? "启动中…" : "下载模型"}
									</ZineButton>
								) : null}
								{canDelete && (
									<ZineButton
										variant="danger"
										size="sm"
										disabled={busy}
										onClick={() => {
											void confirm({
												title: "删除语音模型",
												message: `确定删除语音模型「${model.name}」吗？删除后需重新下载才能继续使用。`,
												confirmLabel: "删除",
												tone: "danger",
											}).then((ok) => {
												if (ok) {
													void engine.deleteModel(model.id);
												}
											});
										}}
									>
										删除
									</ZineButton>
								)}
							</div>
						</div>
					);
				})}
			</div>

			{engine.loaded && !engine.canSynthesize && engine.synthBlockedReason && (
				<div
					className="rounded-lg px-2.5 py-1.5 text-[11px] font-bold"
					style={{
						background: "var(--color-warning-light)",
						color: "var(--color-warning-text)",
						border: "1px solid var(--color-amber-400)",
					}}
				>
					{engine.synthBlockedReason}
				</div>
			)}
		</div>
	);
}
