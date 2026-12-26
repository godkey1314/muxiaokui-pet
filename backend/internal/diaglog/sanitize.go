package diaglog

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"muxiaokui-companion/internal/redact"
)

const (
	maxClientEventBatch = 16
	maxCategoryRunes    = 32
	maxEventRunes       = 64
	maxDetailRunes      = 512
	maxMetaKeys         = 12
	maxMetaKeyRunes     = 32
	maxMetaValueRunes   = 160
	maxRawInputRunes    = 16384
)

// SanitizeLine redacts credentials/tokens, strips unsafe control characters (preserving '\t'),
// and escapes '\r'/'\n' to prevent log-line injection.
func SanitizeLine(raw string) string {
	return redact.Line(raw)
}

func normalizeClientLevelUpper(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "ERROR", "ERR", "FATAL", "CRITICAL", "CRIT":
		return "ERROR"
	case "WARN", "WARNING":
		return "WARN"
	default:
		return "INFO"
	}
}

func resolveEventTime(tsMS int64, fallback time.Time) time.Time {
	// Accept reasonable millisecond epoch timestamps between 2000-01-01 and 2100-01-01.
	const minEpochMS int64 = 946684800000
	const maxEpochMS int64 = 4102444800000
	if tsMS >= minEpochMS && tsMS <= maxEpochMS {
		return time.UnixMilli(tsMS).In(time.Local)
	}
	return fallback
}

func sanitizeTokenField(raw string, maxRunes int) string {
	trimmed := strings.TrimSpace(truncateRunes(raw, maxRawInputRunes))
	if trimmed == "" {
		return ""
	}
	sanitized := SanitizeLine(trimmed)
	var b strings.Builder
	b.Grow(len(sanitized))
	for _, r := range sanitized {
		if unicode.IsSpace(r) || r == '=' || r == '"' || r == '\'' || r == '\\' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	return truncateRunes(strings.Trim(b.String(), "_"), maxRunes)
}

func sanitizeMetaKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	key := truncateRunes(strings.Trim(b.String(), "_"), maxMetaKeyRunes)
	if key == "" {
		return ""
	}
	switch strings.ToLower(key) {
	case "time", "level", "module", "component", "category", "event", "msg", "message", "source":
		return truncateRunes("meta_"+key, maxMetaKeyRunes)
	default:
		return key
	}
}

func isSensitiveKey(rawKey string) bool {
	return redact.IsSensitiveKey(rawKey)
}

func formatMetaValue(rawKey string, v any) string {
	if isSensitiveKey(rawKey) {
		return "[REDACTED]"
	}
	var text string
	switch val := v.(type) {
	case nil:
		text = "null"
	case string:
		text = truncateRunes(val, maxRawInputRunes)
	case bool:
		text = strconv.FormatBool(val)
	case int:
		text = strconv.Itoa(val)
	case int64:
		text = strconv.FormatInt(val, 10)
	case float64:
		text = strconv.FormatFloat(val, 'f', -1, 64)
	default:
		if rawJSON, err := json.Marshal(val); err == nil {
			text = truncateRunes(string(rawJSON), maxRawInputRunes)
		} else {
			text = truncateRunes(fmt.Sprint(val), maxRawInputRunes)
		}
	}
	return truncateRunes(SanitizeLine(text), maxMetaValueRunes)
}

func formatLogfmtValue(v string) string {
	if v == "" {
		return `""`
	}
	needsQuote := false
	for _, r := range v {
		if unicode.IsSpace(r) || r == '=' || r == '"' || r == '\\' {
			needsQuote = true
			break
		}
	}
	if !needsQuote {
		return v
	}
	return strconv.Quote(v)
}

func truncateRunes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
