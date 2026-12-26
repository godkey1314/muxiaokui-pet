package engine

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxStageDirectionRunes = 80
	maxPartialSilentRunes  = 12
	maxStageCueInnerRunes  = 14
)

func isStageOpenParen(r rune) bool {
	return r == '（' || r == '('
}

func isStageCloseParen(r rune) bool {
	return r == '）' || r == ')'
}

// hasUnclosedStageParen reports whether raw ends inside an open parenthesized stage direction
// whose buffered span has not yet exceeded the stripStageDirections search window.
// Accepts mixed full/half-width closers (`（...）`, `(...)`, `（...)`, `(...）`) to avoid stalling on LLM punctuation slips.
func hasUnclosedStageParen(raw string) bool {
	runes := []rune(raw)
	var stack []int
	for i, r := range runes {
		if isStageOpenParen(r) {
			stack = append(stack, i)
		} else if isStageCloseParen(r) && len(stack) > 0 {
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) == 0 {
		return false
	}
	openIdx := stack[0]
	return len(runes)-openIdx < maxStageDirectionRunes+2
}

// stripStageDirections removes balanced parenthesized stage directions (`（...）` / `(...)`, including mixed width)
// up to maxStageDirectionRunes so TTS speaks only actual dialogue while preserving unclosed text.
func stripStageDirections(raw string) string {
	runes := []rune(raw)
	n := len(runes)
	var out strings.Builder
	out.Grow(len(raw))

	i := 0
	for i < n {
		if isStageOpenParen(runes[i]) {
			depth := 1
			matched := -1
			limit := i + maxStageDirectionRunes + 2
			if limit > n {
				limit = n
			}
			for j := i + 1; j < limit; j++ {
				if isStageOpenParen(runes[j]) {
					depth++
				} else if isStageCloseParen(runes[j]) {
					depth--
					if depth == 0 {
						matched = j
						break
					}
				}
			}
			if matched > i {
				// Preserve word separation if the removed stage direction sat between two ASCII alphanumerics.
				if i > 0 && matched+1 < n && isASCIILetterOrDigit(runes[i-1]) && isASCIILetterOrDigit(runes[matched+1]) {
					out.WriteByte(' ')
				}
				i = matched + 1
				continue
			}
		}
		out.WriteRune(runes[i])
		i++
	}
	return out.String()
}

func isSilentOpenBracket(r rune) bool {
	return r == '[' || r == '【'
}

func isSilentCloseBracket(r rune) bool {
	return r == ']' || r == '】'
}

func hasTrailingPartialSilentMarker(raw string) bool {
	lastOpen := strings.LastIndexAny(raw, "[【")
	if lastOpen < 0 {
		return false
	}
	tail := raw[lastOpen:]
	if tail == "" || utf8.RuneCountInString(tail) > maxPartialSilentRunes {
		return false
	}
	_, openSize := utf8.DecodeRuneInString(tail)
	inner := strings.ToLower(strings.TrimLeftFunc(tail[openSize:], unicode.IsSpace))
	if inner == "" {
		return true
	}
	trimmed := strings.TrimRightFunc(inner, unicode.IsSpace)
	if trimmed == "silent" {
		return true
	}
	return len(trimmed) == len(inner) && strings.HasPrefix("silent", trimmed)
}

func stripSilentMarkers(raw string) (string, bool) {
	if !strings.ContainsAny(raw, "[【") {
		return raw, false
	}
	runes := []rune(raw)
	n := len(runes)
	var out strings.Builder
	out.Grow(len(raw))
	found := false
	i := 0
	for i < n {
		if isSilentOpenBracket(runes[i]) {
			limit := i + maxPartialSilentRunes + 2
			if limit > n {
				limit = n
			}
			matchedEnd := -1
			for j := i + 1; j < limit; j++ {
				if isSilentCloseBracket(runes[j]) {
					inner := strings.ToLower(strings.TrimSpace(string(runes[i+1 : j])))
					if inner == "silent" {
						matchedEnd = j
					}
					break
				}
			}
			if matchedEnd > i {
				found = true
				out.WriteByte(' ')
				i = matchedEnd + 1
				continue
			}
		}
		out.WriteRune(runes[i])
		i++
	}
	return out.String(), found
}

// whitelistedStageCueList is a fixed-size read-only table mirroring `STAGE_CUE_TOKENS`
// in `frontend/packages/shared/src/petStageCues.ts` with zero per-rune slice allocation.
var whitelistedStageCueList = [...]string{
	"开心", "高兴", "笑", "happy",
	"害羞", "脸红", "害臊", "shy",
	"生气", "气呼呼", "哼", "angry",
	"思考", "疑惑", "琢磨", "thinking",
	"惊讶", "吃惊", "哇", "surprised",
	"伤心", "难过", "委屈", "sad",
	"打盹", "犯困", "困", "sleepy",
	"晕", "头晕", "晕乎乎", "dizzy",
	"点头", "嗯嗯", "nod",
	"眨眼", "俏皮", "wink",
}

func isWhitelistedStageCueToken(token string) bool {
	switch token {
	case "开心", "高兴", "笑", "happy",
		"害羞", "脸红", "害臊", "shy",
		"生气", "气呼呼", "哼", "angry",
		"思考", "疑惑", "琢磨", "thinking",
		"惊讶", "吃惊", "哇", "surprised",
		"伤心", "难过", "委屈", "sad",
		"打盹", "犯困", "困", "sleepy",
		"晕", "头晕", "晕乎乎", "dizzy",
		"点头", "嗯嗯", "nod",
		"眨眼", "俏皮", "wink":
		return true
	default:
		return false
	}
}

func isWhitelistedStageCuePrefix(prefix string) bool {
	if prefix == "" {
		return false
	}
	for i := range whitelistedStageCueList {
		if strings.HasPrefix(whitelistedStageCueList[i], prefix) {
			return true
		}
	}
	return false
}

func hasTrailingPartialStageCue(raw string) bool {
	lastOpen := strings.LastIndexAny(raw, "[【")
	if lastOpen < 0 {
		return false
	}
	tail := raw[lastOpen:]
	// tail includes the opening bracket plus up to maxStageCueInnerRunes inner runes.
	if tail == "" || utf8.RuneCountInString(tail) > maxStageCueInnerRunes+1 {
		return false
	}
	_, openSize := utf8.DecodeRuneInString(tail)
	rest := tail[openSize:]
	if strings.ContainsAny(rest, "]】") {
		return false
	}
	inner := strings.ToLower(strings.TrimLeftFunc(rest, unicode.IsSpace))
	if inner == "" {
		return true
	}
	trimmed := strings.TrimRightFunc(inner, unicode.IsSpace)
	if isWhitelistedStageCueToken(trimmed) {
		return true
	}
	if len(trimmed) != len(inner) {
		return false
	}
	return isWhitelistedStageCuePrefix(trimmed)
}

// stripStageCueTags removes strictly whitelisted inline stage cues (`【开心】`, `[wink]`, etc.)
// so TTS never reads them aloud while preserving normal bracketed prose (`【重要通知】`, `[2026]`).
func stripStageCueTags(raw string) string {
	if !strings.ContainsAny(raw, "[【") {
		return raw
	}
	runes := []rune(raw)
	n := len(runes)
	var out strings.Builder
	out.Grow(len(raw))
	prevWasSpace := false
	prevWasASCIIAlnum := false
	i := 0
	for i < n {
		if isSilentOpenBracket(runes[i]) {
			limit := i + maxStageCueInnerRunes + 2
			if limit > n {
				limit = n
			}
			matchedEnd := -1
			for j := i + 1; j < limit; j++ {
				if isSilentOpenBracket(runes[j]) {
					break
				}
				if isSilentCloseBracket(runes[j]) {
					inner := strings.ToLower(strings.TrimSpace(string(runes[i+1 : j])))
					if isWhitelistedStageCueToken(inner) {
						matchedEnd = j
					}
					break
				}
			}
			if matchedEnd > i {
				if prevWasASCIIAlnum && matchedEnd+1 < n && isASCIILetterOrDigit(runes[matchedEnd+1]) {
					out.WriteByte(' ')
					prevWasSpace = true
					prevWasASCIIAlnum = false
				} else if prevWasSpace && matchedEnd+1 < n && runes[matchedEnd+1] == ' ' {
					i = matchedEnd + 2
					continue
				}
				i = matchedEnd + 1
				continue
			}
		}
		r := runes[i]
		out.WriteRune(r)
		prevWasSpace = r == ' '
		prevWasASCIIAlnum = isASCIILetterOrDigit(r)
		i++
	}
	return out.String()
}

func cleanSpokenText(raw string) string {
	s := stripStageDirections(raw)
	s, _ = stripSilentMarkers(s)
	s = stripStageCueTags(s)
	s = strings.ReplaceAll(s, "```", " ")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "`", "")
	lines := strings.Split(s, "\n")
	parts := make([]string, 0, len(lines))
	for _, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		trimmed = stripMarkdownLinePrefix(trimmed)
		if trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	joined := strings.Join(parts, " ")
	hasSpeakable := false
	for _, r := range joined {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			hasSpeakable = true
			break
		}
	}
	if !hasSpeakable {
		return ""
	}
	return joined
}

// stripMarkdownLinePrefix removes leading Markdown heading/quote/bullet markers while preserving negative numbers like "-5℃".
func stripMarkdownLinePrefix(s string) string {
	for {
		trimmed := strings.TrimSpace(s)
		switch {
		case strings.HasPrefix(trimmed, "#"):
			rest := strings.TrimLeft(trimmed, "#")
			if rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
				s = rest
				continue
			}
		case strings.HasPrefix(trimmed, "> ") || strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* "):
			s = trimmed[2:]
			continue
		}
		return trimmed
	}
}
