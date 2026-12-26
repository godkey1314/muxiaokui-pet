import { useEffect, useState } from "react";

interface ElapsedSecondsProps {
	startedAtMs?: number;
	prefix?: string;
}

export function ElapsedSeconds({ startedAtMs = 0, prefix = " " }: ElapsedSecondsProps) {
	const [elapsedSec, setElapsedSec] = useState(0);

	useEffect(() => {
		const originMs = startedAtMs > 0 ? startedAtMs : Date.now();
		const update = () => {
			setElapsedSec(Math.max(0, Math.floor((Date.now() - originMs) / 1000)));
		};
		update();
		const id = window.setInterval(update, 1000);
		return () => window.clearInterval(id);
	}, [startedAtMs]);

	if (elapsedSec <= 0) {
		return null;
	}
	return (
		<>
			{prefix}
			{elapsedSec}s
		</>
	);
}
