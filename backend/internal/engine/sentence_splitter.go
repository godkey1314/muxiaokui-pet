package engine

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// Keep normal 1-2 sentence chat replies (~16-23 runes) in one streaming TTS call
	// while bounding each TTS segment within the voice model's comfortable length window (24-72 runes).
	firstSentenceStrongMinRunes = 24
	firstSentenceWeakMinRunes   = 44
	firstSentenceHardMaxRunes   = 58
	nextSentenceMinRunes        = 28
	softClauseSplitRunes        = 48
	hardSentenceMaxRunes        = 72
	interruptedMarker           = "[被打断]"
)

// SentenceSplitter incrementally segments streaming LLM text deltas into natural spoken sentences
// with low time-to-first-audio (TTFA).
type SentenceSplitter struct {
	buf          strings.Builder
	emittedCount int
}

func NewSentenceSplitter() *SentenceSplitter {
	return &SentenceSplitter{}
}

func (s *SentenceSplitter) Reset() {
	s.buf.Reset()
	s.emittedCount = 0
}

func (s *SentenceSplitter) Push(delta string) []string {
	if delta == "" {
		return nil
	}
	var emitted []string
	for _, r := range delta {
		s.buf.WriteRune(r)
		if seg, ok := s.tryCut(r); ok {
			emitted = append(emitted, seg)
		}
	}
	return emitted
}

func (s *SentenceSplitter) Flush() string {
	seg := cleanSpokenText(s.buf.String())
	s.buf.Reset()
	if seg != "" {
		s.emittedCount++
	}
	return seg
}

func (s *SentenceSplitter) tryCut(lastRune rune) (string, bool) {
	raw := s.buf.String()
	// Hold splitting while inside an open parenthesized stage direction, partial `[silent]`, or partial whitelisted stage cue.
	if hasUnclosedStageParen(raw) || hasTrailingPartialSilentMarker(raw) || hasTrailingPartialStageCue(raw) {
		return "", false
	}
	cleaned := cleanSpokenText(raw)
	runeLen := utf8.RuneCountInString(cleaned)

	isFirst := s.emittedCount == 0
	minStrong := nextSentenceMinRunes
	minWeak := softClauseSplitRunes
	maxHard := hardSentenceMaxRunes
	if isFirst {
		minStrong = firstSentenceStrongMinRunes
		minWeak = firstSentenceWeakMinRunes
		maxHard = firstSentenceHardMaxRunes
	}

	shouldCut := false
	switch {
	case isStrongSentencePunct(lastRune) && runeLen >= minStrong:
		shouldCut = true
	case lastRune == '\n' && runeLen >= minStrong:
		shouldCut = true
	case isWeakPausePunct(lastRune) && runeLen >= minWeak:
		shouldCut = true
	case isFirst && runeLen >= maxHard && (unicode.IsSpace(lastRune) || !isASCIILetterOrDigit(lastRune)):
		// Flush the first cohesive phrase cleanly (~24-58 runes) even without punctuation while avoiding splitting an ASCII word.
		shouldCut = true
	case runeLen >= hardSentenceMaxRunes:
		shouldCut = true
	}
	if !shouldCut {
		return "", false
	}
	s.buf.Reset()
	if cleaned == "" {
		return "", false
	}
	s.emittedCount++
	return cleaned, true
}

func isASCIILetterOrDigit(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

// TruncateSpokenText slices fullText cleanly at a UTF-8 rune boundary matching spokenChars.
// Returns the spoken prefix and whether the text was actually truncated before completion.
func TruncateSpokenText(fullText string, spokenChars int) (string, bool) {
	trimmed := strings.TrimSpace(fullText)
	if trimmed == "" {
		return "", false
	}
	runes := []rune(trimmed)
	if spokenChars <= 0 {
		return "", true
	}
	if spokenChars >= len(runes) {
		return trimmed, false
	}
	return strings.TrimSpace(string(runes[:spokenChars])), true
}

// FormatInterruptedSpoken appends the canonical `[被打断]` marker exactly once to an interrupted reply prefix.
func FormatInterruptedSpoken(spokenText string) string {
	trimmed := strings.TrimSpace(spokenText)
	if trimmed == "" {
		return "[尚未开口即被打断]"
	}
	if strings.HasSuffix(trimmed, interruptedMarker) {
		return trimmed
	}
	return trimmed + " " + interruptedMarker
}

func isStrongSentencePunct(r rune) bool {
	switch r {
	case '。', '！', '？', '!', '?', '…':
		return true
	default:
		return false
	}
}

func isWeakPausePunct(r rune) bool {
	switch r {
	case '，', ',', '；', ';', '：', ':', '、':
		return true
	default:
		return false
	}
}
