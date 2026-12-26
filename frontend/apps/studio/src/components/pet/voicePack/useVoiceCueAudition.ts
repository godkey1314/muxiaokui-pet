import { VoiceCueAuditionPlayer } from "@muxiaokui/shared";
import { useCallback, useEffect, useRef, useState } from "react";

export function useVoiceCueAudition(emitFeedback: (fb: { ok: boolean; text: string }) => void) {
	const [activeAuditionLineId, setActiveAuditionLineId] = useState<string | null>(null);
	const playerRef = useRef<VoiceCueAuditionPlayer | null>(null);
	const emitFeedbackRef = useRef(emitFeedback);
	emitFeedbackRef.current = emitFeedback;

	useEffect(() => {
		const player = new VoiceCueAuditionPlayer({
			onStateChange: (playing, lineId) => {
				setActiveAuditionLineId(playing ? lineId : null);
			},
			onError: (msg) => {
				emitFeedbackRef.current({ ok: false, text: msg });
			},
		});
		playerRef.current = player;
		return () => {
			player.dispose();
			if (playerRef.current === player) {
				playerRef.current = null;
			}
		};
	}, []);

	const stopAudition = useCallback(() => {
		playerRef.current?.stop();
	}, []);

	const toggleAudition = useCallback(
		(lineId: string, audioUrl: string) => {
			if (activeAuditionLineId === lineId) {
				playerRef.current?.stop();
				return;
			}
			void playerRef.current?.play(audioUrl, lineId);
		},
		[activeAuditionLineId],
	);

	return {
		activeAuditionLineId,
		stopAudition,
		toggleAudition,
	};
}
