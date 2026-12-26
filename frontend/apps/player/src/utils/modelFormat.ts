import type { BenchmarkTier } from "@muxiaokui/shared";

export function benchmarkBadgeStyle(rating: BenchmarkTier): string {
	switch (rating) {
		case "optimal":
			return "border-[#3e9e7a]/45 bg-[#e6f7f0] text-[#1f6e50]";
		case "usable":
			return "border-[#c98722]/45 bg-[#fff2cc] text-[#8a5108]";
		case "unsuitable":
		case "error":
			return "border-[#d94b3e]/45 bg-[#ffe5e2] text-[#a52b20]";
	}
}

export function formatSizeMB(mb: number): string {
	if (!Number.isFinite(mb) || mb <= 0) {
		return "";
	}
	if (mb >= 1024) {
		return `${(mb / 1024).toFixed(1)}G`;
	}
	return `${mb}M`;
}

export function formatBytesCompact(bytes: number): string {
	if (!Number.isFinite(bytes) || bytes <= 0) {
		return "0M";
	}
	const gb = bytes / (1024 * 1024 * 1024);
	if (gb >= 1) {
		return `${gb.toFixed(1)}G`;
	}
	const mb = bytes / (1024 * 1024);
	return `${Math.max(1, Math.round(mb))}M`;
}

export function formatSpeed(bytesPerSec?: number): string {
	if (bytesPerSec == null || !Number.isFinite(bytesPerSec) || bytesPerSec <= 0) {
		return "";
	}
	if (bytesPerSec >= 1024 * 1024) {
		return `${(bytesPerSec / (1024 * 1024)).toFixed(1)} MB/s`;
	}
	if (bytesPerSec >= 1024) {
		return `${Math.round(bytesPerSec / 1024)} KB/s`;
	}
	return `${Math.round(bytesPerSec)} B/s`;
}
