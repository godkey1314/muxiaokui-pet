import { type SensorySlot, type SensoryTestResult, decodeBase64ToBlobUrl } from "@muxiaokui/shared";
import { useCallback, useEffect, useRef, useState } from "react";

export interface UseSensoryPreviewAudioOptions {
	slot: SensorySlot;
	testResult: SensoryTestResult | null;
	testResultSeq: number;
}

/**
 * Manages StrictMode-safe Blob URL lifecycle, single-shot auto-play on new TTS synthesis results,
 * and manual play/stop toggle for sensory preview audio.
 */
export function useSensoryPreviewAudio({
	slot,
	testResult,
	testResultSeq,
}: UseSensoryPreviewAudioOptions) {
	const [previewAudio, setPreviewAudio] = useState<{ seq: number; url: string | null } | null>(
		null,
	);
	const [playingAudio, setPlayingAudio] = useState(false);
	const [audioPlayError, setAudioPlayError] = useState<string | null>(null);

	const audioRef = useRef<HTMLAudioElement | null>(null);
	const lastAutoPlayedSeqRef = useRef(0);

	const stopAndCleanupAudio = useCallback(() => {
		if (audioRef.current) {
			audioRef.current.pause();
			audioRef.current.onended = null;
			audioRef.current.onerror = null;
			audioRef.current = null;
		}
		setPlayingAudio(false);
		setAudioPlayError(null);
	}, []);

	const resetPreviewAudio = useCallback(() => {
		lastAutoPlayedSeqRef.current = 0;
		stopAndCleanupAudio();
		setPreviewAudio(null);
	}, [stopAndCleanupAudio]);

	useEffect(() => {
		return () => {
			stopAndCleanupAudio();
		};
	}, [stopAndCleanupAudio]);

	const testResultOk = testResult?.ok === true;
	const testAudioBase64 = testResult?.audioBase64 ?? "";
	const testAudioMime = testResult?.audioMime || "audio/wav";
	const previewAudioUrl =
		previewAudio && previewAudio.seq === testResultSeq ? previewAudio.url : null;

	useEffect(() => {
		if (!testResultOk || !testAudioBase64 || testResultSeq === 0) {
			setPreviewAudio(null);
			return;
		}
		const url = decodeBase64ToBlobUrl(testAudioBase64, testAudioMime);
		setPreviewAudio({ seq: testResultSeq, url });
		return () => {
			if (url) URL.revokeObjectURL(url);
		};
	}, [testResultSeq, testResultOk, testAudioBase64, testAudioMime]);

	useEffect(() => {
		if (slot !== "tts" || !previewAudioUrl || testResultSeq === 0) {
			return;
		}
		if (lastAutoPlayedSeqRef.current === testResultSeq) {
			return;
		}
		let cancelled = false;
		stopAndCleanupAudio();
		const audio = new Audio(previewAudioUrl);
		audioRef.current = audio;
		audio.onended = () => {
			if (audioRef.current === audio) {
				audioRef.current = null;
				setPlayingAudio(false);
			}
		};
		audio.onerror = () => {
			if (audioRef.current === audio) {
				audioRef.current = null;
				setPlayingAudio(false);
				setAudioPlayError("浏览器解码试听音频失败");
			}
		};
		setPlayingAudio(true);
		setAudioPlayError(null);
		void audio.play().then(
			() => {
				if (!cancelled && audioRef.current === audio) {
					lastAutoPlayedSeqRef.current = testResultSeq;
				}
			},
			(err: unknown) => {
				if (cancelled || audioRef.current !== audio) {
					return;
				}
				lastAutoPlayedSeqRef.current = testResultSeq;
				audioRef.current = null;
				setPlayingAudio(false);
				if (err instanceof DOMException && err.name === "NotAllowedError") {
					setAudioPlayError("自动播放被浏览器拦截，请点击「▶ 重听」播放");
				} else {
					setAudioPlayError(err instanceof Error ? err.message : "无法播放音频");
				}
			},
		);
		return () => {
			cancelled = true;
			if (audioRef.current === audio) {
				audio.pause();
				audio.onended = null;
				audio.onerror = null;
				audioRef.current = null;
				setPlayingAudio(false);
			}
		};
	}, [slot, previewAudioUrl, testResultSeq, stopAndCleanupAudio]);

	const handleTogglePlayAudio = useCallback(
		(targetUrl?: string | null) => {
			const url = targetUrl ?? previewAudioUrl;
			if (!url) {
				return;
			}
			if (testResultSeq > 0) {
				lastAutoPlayedSeqRef.current = testResultSeq;
			}
			if (playingAudio && audioRef.current) {
				stopAndCleanupAudio();
				return;
			}
			stopAndCleanupAudio();
			const audio = new Audio(url);
			audioRef.current = audio;
			audio.onended = () => {
				if (audioRef.current === audio) {
					audioRef.current = null;
					setPlayingAudio(false);
				}
			};
			audio.onerror = () => {
				if (audioRef.current === audio) {
					audioRef.current = null;
					setPlayingAudio(false);
					setAudioPlayError("浏览器解码试听音频失败");
				}
			};
			setPlayingAudio(true);
			void audio.play().catch((err: unknown) => {
				if (audioRef.current === audio) {
					audioRef.current = null;
					setPlayingAudio(false);
					setAudioPlayError(err instanceof Error ? err.message : "无法播放音频");
				}
			});
		},
		[playingAudio, previewAudioUrl, stopAndCleanupAudio, testResultSeq],
	);

	const hasAudioPayload = slot === "tts" && testResultOk && Boolean(testAudioBase64);
	const isPreviewAudioPending = hasAudioPayload && previewAudio?.seq !== testResultSeq;

	return {
		previewAudioUrl,
		playingAudio,
		audioPlayError,
		isPreviewAudioPending,
		stopAndCleanupAudio,
		resetPreviewAudio,
		handleTogglePlayAudio,
	};
}
