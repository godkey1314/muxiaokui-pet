import type { RefObject } from "react";
import { ElapsedSeconds } from "../ElapsedSeconds";
import { LEVEL_BARS } from "../sensoryCardSupport";
import type { SttTestSource } from "./useSensoryLiveTester";

export interface SensorySttLiveTesterProps {
	disabled: boolean;
	disabledHint?: string;
	micBusy: boolean;
	recordingMic: boolean;
	micStartedAtMs: number;
	micLevel: number;
	testing: boolean;
	testStartedAtMs: number;
	sttFileName: string;
	sttSource: SttTestSource;
	fileInputRef: RefObject<HTMLInputElement | null>;
	onStartMicTest: () => void;
	onStopMicAndTranscribe: () => void;
	onCancelMic: () => void;
	onCancelTest: () => void;
	onPickSttWav: (e: React.ChangeEvent<HTMLInputElement>) => void;
	onRunQuickSample: () => void;
}

export function SensorySttLiveTester({
	disabled,
	disabledHint,
	micBusy,
	recordingMic,
	micStartedAtMs,
	micLevel,
	testing,
	testStartedAtMs,
	sttFileName,
	sttSource,
	fileInputRef,
	onStartMicTest,
	onStopMicAndTranscribe,
	onCancelMic,
	onCancelTest,
	onPickSttWav,
	onRunQuickSample,
}: SensorySttLiveTesterProps) {
	const controlsLocked = disabled || micBusy || recordingMic || testing;

	return (
		<div className="space-y-2 border-t border-[#5a3e2b]/14 pt-2">
			{recordingMic ? (
				<div className="space-y-2 rounded-xl border border-[#d94b3e]/35 bg-[#ffe9e6] p-2.5">
					<div className="flex items-center justify-between gap-2 text-[11px]">
						<span className="flex items-center gap-1.5 font-semibold text-[#a52b20]">
							<span className="inline-block h-2 w-2 animate-pulse rounded-full bg-[#d94b3e]" />
							正在听你说话 <ElapsedSeconds startedAtMs={micStartedAtMs} />
						</span>
						<div
							className="flex h-4 items-end gap-0.5"
							aria-label="麦克风实时音量"
							title="麦克风音量"
						>
							{LEVEL_BARS.map((bar) => {
								const h = Math.max(18, Math.min(100, Math.round(micLevel * bar.weight * 100)));
								return (
									<span
										key={bar.id}
										style={{ height: `${h}%` }}
										className="w-1 rounded-full bg-[#d94b3e] transition-[height] duration-75"
									/>
								);
							})}
						</div>
					</div>
					<div className="flex items-center justify-end gap-1.5">
						<button
							type="button"
							onClick={onCancelMic}
							className="rounded-lg border border-[#5a3e2b]/22 bg-[#fffdf8] px-2.5 py-1 text-[11px] font-medium text-[#7b5d47] hover:bg-[#5a3e2b]/8"
						>
							取消
						</button>
						<button
							type="button"
							onClick={onStopMicAndTranscribe}
							className="pet-candy-btn pet-candy-btn-red rounded-lg px-2.5 py-1 text-[11px] font-bold"
						>
							说完了
						</button>
					</div>
				</div>
			) : testing ? (
				<button
					type="button"
					onClick={onCancelTest}
					className="w-full rounded-xl border border-[#c98722]/40 bg-[#fff2cc] px-3 py-1.5 text-[11px] font-semibold text-[#8a5108] transition hover:bg-[#ffe8a6]"
				>
					正在识别 <ElapsedSeconds startedAtMs={testStartedAtMs} /> · 取消
				</button>
			) : (
				<button
					type="button"
					disabled={disabled || micBusy}
					title={disabledHint}
					onClick={onStartMicTest}
					className="pet-candy-btn pet-candy-btn-gold flex w-full items-center justify-center gap-1.5 rounded-xl px-3 py-1.5 text-[11.5px] font-bold disabled:opacity-45"
				>
					<span>{micBusy ? "准备麦克风…" : "🎙 说句话试试"}</span>
				</button>
			)}

			<div className="flex items-center justify-between gap-2 text-[10.5px] text-[#7b5d47]">
				<span className="truncate">
					{sttFileName && sttSource === "file" ? `已选：${sttFileName}` : "其他测试"}
				</span>
				<div className="flex items-center gap-2.5 whitespace-nowrap">
					<label
						className={`cursor-pointer font-semibold text-[#944f08] hover:underline ${
							controlsLocked ? "pointer-events-none opacity-45" : ""
						}`}
					>
						<input
							ref={fileInputRef}
							type="file"
							accept=".wav,audio/wav"
							disabled={controlsLocked}
							className="sr-only"
							onChange={onPickSttWav}
						/>
						选音频
					</label>
					<button
						type="button"
						disabled={controlsLocked}
						onClick={onRunQuickSample}
						className="font-medium text-[#5a3e2b] hover:underline disabled:opacity-45"
					>
						快速自检
					</button>
				</div>
			</div>
		</div>
	);
}
