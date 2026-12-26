export const MAX_STAGE_CUE_INNER_RUNES = 14;
export const MAX_PARTIAL_STAGE_CUE_RUNES = MAX_STAGE_CUE_INNER_RUNES + 1;

/**
 * Canonical whitelisted inline AI stage cue tokens used only for silent-marker stripping.
 * Token vocabulary MUST stay in exact parity with `whitelistedStageCueList` in
 * `backend/internal/engine/voice.go` so subtitles and TTS never diverge.
 */
const STAGE_CUE_TOKENS: ReadonlySet<string> = new Set([
	"开心",
	"高兴",
	"笑",
	"happy",
	"害羞",
	"脸红",
	"害臊",
	"shy",
	"生气",
	"气呼呼",
	"哼",
	"angry",
	"思考",
	"疑惑",
	"琢磨",
	"thinking",
	"惊讶",
	"吃惊",
	"哇",
	"surprised",
	"伤心",
	"难过",
	"委屈",
	"sad",
	"打盹",
	"犯困",
	"困",
	"sleepy",
	"晕",
	"头晕",
	"晕乎乎",
	"dizzy",
	"点头",
	"嗯嗯",
	"nod",
	"眨眼",
	"俏皮",
	"wink",
]);

function isStageCueOpenBracket(ch: string): boolean {
	return ch === "[" || ch === "【";
}

function isStageCueCloseBracket(ch: string): boolean {
	return ch === "]" || ch === "】";
}

function isAsciiLetterOrDigitCode(code: number): boolean {
	return (code >= 48 && code <= 57) || (code >= 65 && code <= 90) || (code >= 97 && code <= 122);
}

function isWhitelistedStageCueToken(raw: string): boolean {
	const normalized = raw.trim().toLowerCase();
	return normalized.length > 0 && STAGE_CUE_TOKENS.has(normalized);
}

function isWhitelistedStageCuePrefix(prefix: string): boolean {
	if (!prefix) {
		return false;
	}
	for (const allowed of STAGE_CUE_TOKENS) {
		if (allowed.startsWith(prefix)) {
			return true;
		}
	}
	return false;
}

/**
 * Returns the UTF-16 start index of a trailing unclosed bracket that can still complete into
 * a whitelisted inline stage cue, or `-1` if no hold is needed.
 */
export function findTrailingPartialStageCueStart(raw: string): number {
	const lastOpen = Math.max(raw.lastIndexOf("["), raw.lastIndexOf("【"));
	if (lastOpen < 0) {
		return -1;
	}
	const tail = raw.slice(lastOpen);
	// tail includes the opening bracket plus up to MAX_STAGE_CUE_INNER_RUNES inner runes.
	if (tail.length === 0 || Array.from(tail).length > MAX_PARTIAL_STAGE_CUE_RUNES) {
		return -1;
	}
	const rest = tail.slice(1);
	if (rest.includes("]") || rest.includes("】")) {
		return -1;
	}
	const inner = rest.trimStart().toLowerCase();
	if (inner.length === 0) {
		return lastOpen;
	}
	const trimmed = inner.trimEnd();
	if (STAGE_CUE_TOKENS.has(trimmed)) {
		return lastOpen;
	}
	if (trimmed.length !== inner.length) {
		return -1;
	}
	return isWhitelistedStageCuePrefix(trimmed) ? lastOpen : -1;
}

/**
 * Strips strictly whitelisted inline stage cues while preserving normal prose brackets,
 * maintaining ASCII word separation (`foo[happy]bar` -> `foo bar`) and collapsing duplicate spaces.
 */
export function stripInlineStageCues(
	raw: string,
	opts?: { trimTrailingPartial?: boolean },
): string {
	let text = raw;
	if (text.includes("[") || text.includes("【")) {
		const n = text.length;
		const parts: string[] = [];
		let prevWasSpace = false;
		let prevWasAsciiAlnum = false;
		let i = 0;
		while (i < n) {
			const ch = text[i];
			if (isStageCueOpenBracket(ch)) {
				const limit = Math.min(n, i + MAX_STAGE_CUE_INNER_RUNES * 2 + 2);
				let matchedEnd = -1;
				for (let j = i + 1; j < limit; j++) {
					const cj = text[j];
					if (isStageCueOpenBracket(cj)) {
						break;
					}
					if (isStageCueCloseBracket(cj)) {
						const innerRaw = text.slice(i + 1, j);
						if (
							Array.from(innerRaw).length <= MAX_STAGE_CUE_INNER_RUNES &&
							isWhitelistedStageCueToken(innerRaw)
						) {
							matchedEnd = j;
						}
						break;
					}
				}
				if (matchedEnd > i) {
					const nextChar = matchedEnd + 1 < n ? text[matchedEnd + 1] : "";
					if (
						prevWasAsciiAlnum &&
						nextChar.length === 1 &&
						isAsciiLetterOrDigitCode(nextChar.charCodeAt(0))
					) {
						parts.push(" ");
						prevWasSpace = true;
						prevWasAsciiAlnum = false;
					} else if (prevWasSpace && nextChar === " ") {
						i = matchedEnd + 2;
						continue;
					}
					i = matchedEnd + 1;
					continue;
				}
			}
			parts.push(ch);
			prevWasSpace = ch === " ";
			prevWasAsciiAlnum = isAsciiLetterOrDigitCode(ch.charCodeAt(0));
			i += 1;
		}
		text = parts.join("");
	}

	if (opts?.trimTrailingPartial) {
		const cutIdx = findTrailingPartialStageCueStart(text);
		if (cutIdx >= 0) {
			text = text.slice(0, cutIdx);
		}
	}
	return text;
}
