import type { PackMediaSlotView } from "@muxiaokui/shared";
import { type ReactNode, useRef, useState } from "react";
import { formatFileSize, formatMediaDuration } from "../utils/format";
import { ZineButton, ZineStamp } from "./ZineUI";

export interface PackMediaSlotCardProps {
	slotInputName: string;
	title: string;
	spec: string;
	accept: string;
	media: PackMediaSlotView;
	busy: boolean;
	otherUploadBusy: boolean;
	allowDelete: boolean;
	extraHeader?: ReactNode;
	onUploadFile: (file: File) => void;
	onDelete?: () => void;
}

export function PackMediaSlotCard({
	slotInputName,
	title,
	spec,
	accept,
	media,
	busy,
	otherUploadBusy,
	allowDelete,
	extraHeader,
	onUploadFile,
	onDelete,
}: PackMediaSlotCardProps) {
	const inputRef = useRef<HTMLInputElement | null>(null);
	const [dragOver, setDragOver] = useState(false);
	const locked = busy || otherUploadBusy;

	function handleFiles(files: FileList | null) {
		if (locked || !files || files.length === 0) {
			return;
		}
		const file = files[0];
		if (file) {
			onUploadFile(file);
		}
	}

	return (
		<div className="zine-clean-paper flex flex-col justify-between space-y-3 p-4">
			<div className="space-y-2">
				<div className="flex flex-wrap items-center justify-between gap-2">
					<span className="text-xs font-extrabold">{title}</span>
					<div className="flex items-center gap-1.5">
						{extraHeader}
						<ZineStamp
							label={busy ? "处理中..." : media.exists ? "已就绪" : "未配置"}
							tone={busy ? "info" : media.exists ? "success" : "neutral"}
						/>
					</div>
				</div>
				<p className="text-[11px]" style={{ color: "var(--zine-paper-fg-2)" }}>
					{spec}
				</p>

				{media.exists && media.url && (
					<div className="space-y-1.5 rounded-lg border border-current/15 bg-black/15 p-2">
						{media.kind === "audio" && (
							<audio key={media.url} src={media.url} controls preload="metadata" className="w-full">
								<track kind="captions" label="参考干声预览" />
							</audio>
						)}
						<div
							className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[10px]"
							style={{ color: "var(--zine-paper-fg-2)" }}
						>
							{media.filename && <span>{media.filename}</span>}
							{media.sizeBytes != null && media.sizeBytes > 0 && (
								<span>{formatFileSize(media.sizeBytes)}</span>
							)}
							{media.sampleRate != null && media.sampleRate > 0 && (
								<span>
									{media.sampleRate} Hz ·{" "}
									{media.channels === 1 ? "单声道" : `${media.channels} 声道`}
								</span>
							)}
							{media.durationSec != null && media.durationSec > 0 && (
								<span>{formatMediaDuration(media.durationSec)}</span>
							)}
						</div>
					</div>
				)}
			</div>

			<div className="space-y-2">
				<input
					ref={inputRef}
					name={slotInputName}
					type="file"
					accept={accept}
					disabled={locked}
					onChange={(e) => {
						handleFiles(e.target.files);
						e.target.value = "";
					}}
					className="hidden"
					aria-label={`选择${title}文件`}
				/>
				<section
					aria-label={`${title}拖拽上传区`}
					onDragOver={(e) => {
						if (locked) {
							return;
						}
						e.preventDefault();
						setDragOver(true);
					}}
					onDragLeave={() => setDragOver(false)}
					onDrop={(e) => {
						e.preventDefault();
						setDragOver(false);
						handleFiles(e.dataTransfer.files);
					}}
					className={`rounded-lg border border-dashed px-3 py-2.5 text-center text-[11px] transition ${
						dragOver ? "border-amber-400 bg-amber-400/10" : "border-current/25"
					} ${locked ? "opacity-55" : ""}`}
				>
					{busy
						? "正在检查并转换音频格式..."
						: otherUploadBusy
							? "当前有其他素材正在处理，请稍候..."
							: "将音频拖到此处，或点击下方按钮选择文件替换"}
				</section>
				<div className="flex flex-wrap items-center justify-between gap-2">
					<ZineButton
						variant="primary"
						size="sm"
						disabled={locked}
						onClick={() => inputRef.current?.click()}
					>
						{busy ? "上传转码中..." : media.exists ? "上传替换" : "选择文件上传"}
					</ZineButton>
					{allowDelete && media.exists && onDelete && (
						<ZineButton variant="danger" size="sm" disabled={locked} onClick={onDelete}>
							移除素材
						</ZineButton>
					)}
				</div>
			</div>
		</div>
	);
}
