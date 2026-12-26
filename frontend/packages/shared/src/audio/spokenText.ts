import { findTrailingPartialStageCueStart, stripInlineStageCues } from "../petStageCues.ts";
import type { PlaybackInterruptionReport } from "../protocol.ts";

// Cohesive spoken-turn thresholds: keep normal 1-2 sentence chat replies (~16-23 chars)
// inside a single streaming TTS call while bounding each segment within the voice model's
// comfortable length window (24-72 chars).
const FIRST_SENTENCE_STRONG_MIN_CHARS = 24;
const FIRST_SENTENCE_WEAK_MIN_CHARS = 44;
const FIRST_SENTENCE_HARD_MAX_CHARS = 58;
const NEXT_SENTENCE_MIN_CHARS = 28;
const SOFT_CLAUSE_SPLIT_CHARS = 48;
const HARD_SENTENCE_MAX_CHARS = 72;
const MAX_STAGE_DIRECTION_CHARS = 80;

const SILENT_MARKER_TEST_RE = /[\[【]\s*silent\s*[\]】]/i;
const SILENT_MARKER_REPLACE_RE = /[\[【]\s*silent\s*[\]】]/gi;
const SILENT_PARTIAL_PREFIX_RE = /^[\[【]\s*(?:s(?:i(?:l(?:e(?:n(?:t\s*)?)?)?)?)?)?$/i;
const MAX_PARTIAL_SILENT_LEN = 12;

const STRONG_PUNCT = new Set(["。", "！", "？", "!", "?", "…"]);
const WEAK_PUNCT = new Set(["，", ",", "；", ";", "：", ":", "、"]);

export interface AudioPlaybackProgress {
	playedMs: number;
	totalMs: number;
}

export interface StreamAudioSpan {
	startSec: number;
	endSec: number;
}

export function hasSpeakableText(raw: string): boolean {
	return /[\p{L}\p{N}]/u.test(raw);
}

function findTrailingPartialSilentMarkerStart(raw: string): number {
	const lastOpen = Math.max(raw.lastIndexOf("["), raw.lastIndexOf("【"));
	if (lastOpen < 0) {
		return -1;
	}
	const tail = raw.slice(lastOpen);
	if (tail.length === 0 || tail.length > MAX_PARTIAL_SILENT_LEN) {
		return -1;
	}
	if (SILENT_PARTIAL_PREFIX_RE.test(tail)) {
		return lastOpen;
	}
	return -1;
}

export function isPartialSilentMarkerPrefix(raw: string): boolean {
	const withoutStage = stripInlineStageCues(stripStageDirections(raw))
		.replace(SILENT_MARKER_REPLACE_RE, "")
		.trim();
	if (!withoutStage) {
		return false;
	}
	return findTrailingPartialSilentMarkerStart(withoutStage) === 0;
}

export function stripDisplayControlMarkers(
	raw: string,
	opts?: { trimTrailingPartial?: boolean },
): string {
	let text = stripInlineStageCues(raw.replace(SILENT_MARKER_REPLACE_RE, ""));
	if (opts?.trimTrailingPartial) {
		const silentIdx = findTrailingPartialSilentMarkerStart(text);
		const cueIdx = findTrailingPartialStageCueStart(text);
		const cutIdx =
			silentIdx >= 0 && cueIdx >= 0
				? Math.min(silentIdx, cueIdx)
				: silentIdx >= 0
					? silentIdx
					: cueIdx;
		if (cutIdx >= 0) {
			text = text.slice(0, cutIdx);
		}
	}
	return text.trim();
}

export function isSilentTurnText(raw: string): boolean {
	if (!SILENT_MARKER_TEST_RE.test(raw)) {
		return false;
	}
	return cleanSpokenText(raw) === "";
}

function isStageOpenParen(ch: string): boolean {
	return ch === "（" || ch === "(";
}

function isStageCloseParen(ch: string): boolean {
	return ch === "）" || ch === ")";
}

function hasUnclosedStageParen(raw: string): boolean {
	const chars = Array.from(raw);
	const stack: number[] = [];
	for (let i = 0; i < chars.length; i++) {
		const ch = chars[i];
		if (isStageOpenParen(ch)) {
			stack.push(i);
		} else if (isStageCloseParen(ch) && stack.length > 0) {
			stack.pop();
		}
	}
	if (stack.length === 0) {
		return false;
	}
	return chars.length - stack[0] < MAX_STAGE_DIRECTION_CHARS + 2;
}

function stripStageDirections(raw: string): string {
	const chars = Array.from(raw);
	const n = chars.length;
	const out: string[] = [];
	let i = 0;
	while (i < n) {
		if (isStageOpenParen(chars[i])) {
			let depth = 1;
			let matched = -1;
			const limit = Math.min(n, i + MAX_STAGE_DIRECTION_CHARS + 2);
			for (let j = i + 1; j < limit; j++) {
				if (isStageOpenParen(chars[j])) {
					depth += 1;
				} else if (isStageCloseParen(chars[j])) {
					depth -= 1;
					if (depth === 0) {
						matched = j;
						break;
					}
				}
			}
			if (matched > i) {
				if (
					i > 0 &&
					matched + 1 < n &&
					isAsciiLetterOrDigit(chars[i - 1]) &&
					isAsciiLetterOrDigit(chars[matched + 1])
				) {
					out.push(" ");
				}
				i = matched + 1;
				continue;
			}
		}
		out.push(chars[i]);
		i += 1;
	}
	return out.join("");
}

function isAsciiLetterOrDigit(ch: string): boolean {
	if (ch.length !== 1) {
		return false;
	}
	const code = ch.charCodeAt(0);
	return (code >= 48 && code <= 57) || (code >= 65 && code <= 90) || (code >= 97 && code <= 122);
}

function stripMarkdownLinePrefix(raw: string): string {
	let s = raw;
	for (;;) {
		const trimmed = s.trim();
		if (trimmed.startsWith("#")) {
			const rest = trimmed.replace(/^#+/, "");
			if (rest.length > 0 && (rest[0] === " " || rest[0] === "\t")) {
				s = rest;
				continue;
			}
		}
		if (trimmed.startsWith("> ") || trimmed.startsWith("- ") || trimmed.startsWith("* ")) {
			s = trimmed.slice(2);
			continue;
		}
		return trimmed;
	}
}

export function cleanSpokenText(raw: string): string {
	const stripped = stripInlineStageCues(
		stripStageDirections(raw).replace(SILENT_MARKER_REPLACE_RE, " "),
	)
		.replaceAll("```", " ")
		.replaceAll("**", "")
		.replaceAll("__", "")
		.replaceAll("`", "");
	const parts: string[] = [];
	for (const line of stripped.split("\n")) {
		const cleaned = stripMarkdownLinePrefix(line);
		if (cleaned.length > 0) {
			parts.push(cleaned);
		}
	}
	const joined = parts.join(" ");
	if (!hasSpeakableText(joined)) {
		return "";
	}
	return joined;
}

export class IncrementalSentenceSplitter {
	private buf = "";
	private emittedCount = 0;

	reset(): void {
		this.buf = "";
		this.emittedCount = 0;
	}

	push(delta: string): string[] {
		if (!delta) {
			return [];
		}
		const emitted: string[] = [];
		for (const ch of delta) {
			this.buf += ch;
			const seg = this.tryCut(ch);
			if (seg) {
				emitted.push(seg);
			}
		}
		return emitted;
	}

	flush(): string | null {
		const seg = cleanSpokenText(this.buf);
		this.buf = "";
		if (!seg) {
			return null;
		}
		this.emittedCount += 1;
		return seg;
	}

	private tryCut(lastChar: string): string | null {
		// Hold splitting while inside an open parenthesized stage direction, partial `[silent]`, or partial stage cue.
		if (
			hasUnclosedStageParen(this.buf) ||
			findTrailingPartialSilentMarkerStart(this.buf) >= 0 ||
			findTrailingPartialStageCueStart(this.buf) >= 0
		) {
			return null;
		}
		const cleaned = cleanSpokenText(this.buf);
		const charLen = Array.from(cleaned).length;
		const isFirst = this.emittedCount === 0;
		const minStrong = isFirst ? FIRST_SENTENCE_STRONG_MIN_CHARS : NEXT_SENTENCE_MIN_CHARS;
		const minWeak = isFirst ? FIRST_SENTENCE_WEAK_MIN_CHARS : SOFT_CLAUSE_SPLIT_CHARS;
		const shouldCut =
			(STRONG_PUNCT.has(lastChar) && charLen >= minStrong) ||
			(lastChar === "\n" && charLen >= minStrong) ||
			(WEAK_PUNCT.has(lastChar) && charLen >= minWeak) ||
			(isFirst &&
				charLen >= FIRST_SENTENCE_HARD_MAX_CHARS &&
				(/\s/.test(lastChar) || !isAsciiLetterOrDigit(lastChar))) ||
			charLen >= HARD_SENTENCE_MAX_CHARS;
		if (!shouldCut) {
			return null;
		}
		this.buf = "";
		if (!cleaned) {
			return null;
		}
		this.emittedCount += 1;
		return cleaned;
	}
}

/**
 * Computes actual played duration (excluding any streaming underrun silence gaps)
 * and only reports totalMs once the PCM stream has finished (`streamDone === true`),
 * ensuring mid-stream Barge-in uses spoken-rate estimation instead of partial buffer ratios.
 */
export function computeStreamPlaybackProgress(
	nowSec: number,
	spans: readonly StreamAudioSpan[],
	streamDone: boolean,
): AudioPlaybackProgress {
	let playedSec = 0;
	let totalSec = 0;
	for (const sp of spans) {
		const dur = Math.max(0, sp.endSec - sp.startSec);
		totalSec += dur;
		if (nowSec > sp.startSec) {
			playedSec += Math.min(dur, nowSec - sp.startSec);
		}
	}
	return {
		playedMs: Math.round(playedSec * 1000),
		totalMs: streamDone ? Math.round(totalSec * 1000) : 0,
	};
}

export function computeSpokenTruncation(params: {
	fullTurnText: string;
	completedSegments: readonly string[];
	activeSegmentText: string;
	activePlayedMs: number;
	activeTotalMs: number;
	completedPlayedMs?: number;
}): PlaybackInterruptionReport {
	const fullCleaned = cleanSpokenText(params.fullTurnText);
	const fullChars = Array.from(fullCleaned);
	const completedJoined = params.completedSegments
		.map((s) => s.trim())
		.filter((s) => s.length > 0)
		.join("");

	let activeSpoken = "";
	const activeTrimmed = params.activeSegmentText.trim();
	if (activeTrimmed.length > 0 && params.activePlayedMs > 40) {
		const activeChars = Array.from(activeTrimmed);
		let ratio = 0;
		if (params.activeTotalMs > 0) {
			ratio = Math.max(0, Math.min(1, params.activePlayedMs / params.activeTotalMs));
		} else {
			// Conservative ~4.2 spoken CJK chars/sec fallback when streaming total duration is not yet known.
			const estimatedChars = Math.round((params.activePlayedMs / 1000) * 4.2);
			ratio = activeChars.length > 0 ? Math.min(1, estimatedChars / activeChars.length) : 0;
		}
		const spokenCount = Math.max(
			1,
			Math.min(activeChars.length, Math.round(activeChars.length * ratio)),
		);
		activeSpoken = activeChars.slice(0, spokenCount).join("");
	}

	const combined = `${completedJoined}${activeSpoken}`.trim();
	const combinedChars = Array.from(combined);
	const totalChars = Math.max(fullChars.length, combinedChars.length);
	const totalPlayedMs = Math.max(
		0,
		Math.round((params.completedPlayedMs ?? 0) + Math.max(0, params.activePlayedMs)),
	);

	if (totalChars === 0) {
		return {
			truncated: false,
			fullText: "",
			spokenText: "",
			spokenChars: 0,
			totalChars: 0,
			playedMs: totalPlayedMs,
		};
	}

	// If fullTurnText is longer than what was spoken (or nothing was spoken yet), mark truncated.
	const isTruncated = combinedChars.length < fullChars.length;
	const spokenText = isTruncated ? combined : fullCleaned;
	const spokenChars = Array.from(spokenText).length;
	return {
		truncated: isTruncated,
		fullText: fullCleaned || combined,
		spokenText,
		spokenChars,
		totalChars,
		playedMs: totalPlayedMs,
	};
}
