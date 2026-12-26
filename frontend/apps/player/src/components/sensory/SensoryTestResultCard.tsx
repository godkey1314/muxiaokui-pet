import type { SensorySlot, SensoryTestResult } from "@muxiaokui/shared";
import type { RefObject } from "react";
import { benchmarkBadgeStyle } from "../../utils/modelFormat";
import type { SttTestSource } from "./useSensoryLiveTester";

export interface SensoryTestResultCardProps {
	slot: SensorySlot;
	testResult: SensoryTestResult;
	testError: string | null;
	micWarning: string | null;
	sttSource: SttTestSource;
	micPreviewUrl: string | null;
	previewAudioUrl: string | null;
	playingAudio: boolean;
	audioPlayError: string | null;
	resultFocusRef: RefObject<HTMLDivElement | null>;
	onTogglePlayAudio: (url?: string | null) => void;
}

export function SensoryTestResultCard({
	slot,
	testResult,
	testError,
	micWarning,
	sttSource,
	micPreviewUrl,
	previewAudioUrl,
	playingAudio,
	audioPlayError,
	resultFocusRef,
	onTogglePlayAudio,
}: SensoryTestResultCardProps) {
	return (
		<div
			ref={!testError ? resultFocusRef : undefined}
			className="space-y-1.5 rounded-xl border border-[#5a3e2b]/18 bg-[#fffdf8] p-2.5 text-[11px]"
		>
			<div className="flex items-center justify-between gap-2">
				<span className="font-bold text-[#3e291c]">
					{testResult.ok ? "测试通过" : "测试未通过"} · {(testResult.latencyMs / 1000).toFixed(1)}s
				</span>
				<span
					className={`rounded-full border px-2 py-0.5 text-[10px] font-semibold ${benchmarkBadgeStyle(
						testResult.rating ?? (testResult.ok ? "optimal" : "error"),
					)}`}
				>
					{testResult.ratingLabel || (testResult.ok ? "流畅" : "异常")}
				</span>
			</div>

			{!testResult.ok && testResult.detail && (
				<div role="alert" className="text-[10.5px] leading-snug text-[#a52b20]">
					{testResult.detail}
				</div>
			)}

			{slot === "stt" && micWarning && <p className="text-[10.5px] text-[#8a5108]">{micWarning}</p>}

			{slot === "stt" && testResult.transcript && (
				<div className="rounded-lg bg-[#f6ecda]/70 px-2.5 py-1.5 text-[11px] text-[#3e291c]">
					识别结果：「{testResult.transcript}」
				</div>
			)}

			{slot === "stt" && sttSource === "mic" && micPreviewUrl && (
				<button
					type="button"
					onClick={() => onTogglePlayAudio(micPreviewUrl)}
					className="w-full rounded-lg border border-[#5a3e2b]/22 bg-[#fff6e2] px-2.5 py-1 text-[11px] font-semibold text-[#5a3e2b] hover:bg-[#ffe8be]"
				>
					{playingAudio ? "■ 停止回放" : "▶ 回放录音"}
				</button>
			)}

			{slot === "tts" && testResult.ok && previewAudioUrl && (
				<button
					type="button"
					onClick={() => onTogglePlayAudio(previewAudioUrl)}
					className="pet-candy-btn pet-candy-btn-gold w-full rounded-lg px-2.5 py-1.5 text-[11px] font-bold"
				>
					{playingAudio ? "■ 停止试听" : "▶ 重听"}
				</button>
			)}

			{audioPlayError && (
				<div role="alert" className="text-[10.5px] text-[#a52b20]">
					{audioPlayError}
				</div>
			)}
		</div>
	);
}
