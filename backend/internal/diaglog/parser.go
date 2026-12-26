package diaglog

import (
	"bytes"
	"errors"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
)

var (
	reLeadingTimestamp = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:[.,]\d{1,9})?(?:Z|[+-]\d{2}:\d{2})?|\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}(?:\.\d{1,9})?)(?:\s+|$)`)
	reLeadingLevel     = regexp.MustCompile(`^(?:\[(ERROR|ERR|FATAL|CRITICAL|CRIT|WARN|WARNING|INFO|DEBUG)\]|(ERROR|ERR|FATAL|CRITICAL|CRIT|WARN|WARNING|INFO|DEBUG):?)(?:\s+|$)`)
	reInlineError      = regexp.MustCompile(`(?i)(?:^|[\s\[])(?:ERROR|FATAL|CRITICAL)(?:[\]:\s]|$)|Traceback \(most recent call last\):|\b(?:RuntimeError|ValueError|TypeError|OSError|KeyError|AttributeError|Exception):`)
	reInlineWarn       = regexp.MustCompile(`(?i)(?:^|[\s\[])(?:WARN|WARNING)(?:[\]:\s]|$)`)
)

func readTailLines(path string, maxBytes int64) ([]string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	modMS := info.ModTime().UnixMilli()
	size := info.Size()
	if size <= 0 {
		return nil, modMS, nil
	}

	var start int64
	sliced := false
	if size > maxBytes {
		start = size - maxBytes
		sliced = true
	}
	buf := make([]byte, size-start)
	n, err := f.ReadAt(buf, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, modMS, err
	}
	buf = buf[:n]
	if sliced {
		if idx := bytes.IndexByte(buf, '\n'); idx >= 0 {
			buf = buf[idx+1:]
		}
	}
	rawLines := strings.Split(string(buf), "\n")
	out := make([]string, 0, len(rawLines))
	for _, l := range rawLines {
		trimmed := strings.TrimRight(l, "\r")
		if strings.TrimSpace(trimmed) == "" {
			continue
		}
		out = append(out, trimmed)
	}
	return out, modMS, nil
}

type kvPair struct {
	key string
	val string
	raw string
}

func parseLogLine(rawLine, source, defaultModule string) protocol.DiagnosticLogEntry {
	sanitizedRaw := SanitizeLine(rawLine)
	entry := protocol.DiagnosticLogEntry{
		Source: source,
		Level:  "info",
		Module: defaultModule,
		Raw:    sanitizedRaw,
	}

	rest := strings.TrimSpace(sanitizedRaw)
	// 1. Check leading timestamp prefix (Python logging, Go std log, ISO timestamp).
	if m := reLeadingTimestamp.FindStringSubmatchIndex(rest); len(m) >= 4 {
		tsStr := rest[m[2]:m[3]]
		if parsed, ok := parseTimestamp(tsStr); ok {
			entry.Timestamp = parsed.Format(rfc3339MillisLayout)
			entry.TimestampMS = parsed.UnixMilli()
			rest = strings.TrimSpace(rest[m[1]:])
		}
	}

	// 2. Parse leading structured logfmt / Go slog key=value pairs.
	pairs, trailing := scanLeadingLogfmt(rest)
	if len(pairs) > 0 && hasRecognizedStructuredKey(pairs) {
		var msgVal string
		extras := make([]string, 0, len(pairs))
		for _, kv := range pairs {
			switch strings.ToLower(kv.key) {
			case "time":
				if entry.TimestampMS == 0 {
					if parsed, ok := parseTimestamp(kv.val); ok {
						entry.Timestamp = parsed.Format(rfc3339MillisLayout)
						entry.TimestampMS = parsed.UnixMilli()
					}
				}
			case "level":
				entry.Level = normalizeParsedLevel(kv.val)
			case "module", "component", "category":
				if strings.TrimSpace(kv.val) != "" {
					entry.Module = SanitizeLine(strings.TrimSpace(kv.val))
				}
			case "msg", "message":
				msgVal = kv.val
			default:
				extras = append(extras, kv.raw)
			}
		}
		msgParts := make([]string, 0, 3)
		if strings.TrimSpace(msgVal) != "" {
			msgParts = append(msgParts, msgVal)
		}
		if len(extras) > 0 {
			msgParts = append(msgParts, strings.Join(extras, " "))
		}
		if strings.TrimSpace(trailing) != "" {
			msgParts = append(msgParts, strings.TrimSpace(trailing))
		}
		entry.Message = SanitizeLine(strings.Join(msgParts, " "))
		if entry.Message == "" {
			entry.Message = sanitizedRaw
		}
		return entry
	}

	// 3. Parse unstructured or bracketed/prefixed level formats ([ERROR], WARNING:, INFO:, etc.).
	if m := reLeadingLevel.FindStringSubmatchIndex(rest); len(m) >= 6 {
		lvlToken := ""
		if m[2] >= 0 && m[3] >= 0 {
			lvlToken = rest[m[2]:m[3]]
		} else if m[4] >= 0 && m[5] >= 0 {
			lvlToken = rest[m[4]:m[5]]
		}
		entry.Level = normalizeParsedLevel(lvlToken)
		rest = strings.TrimSpace(rest[m[1]:])
	} else if reInlineError.MatchString(rest) {
		entry.Level = "error"
	} else if reInlineWarn.MatchString(rest) {
		entry.Level = "warn"
	}

	if rest == "" {
		entry.Message = sanitizedRaw
	} else {
		entry.Message = SanitizeLine(rest)
	}
	return entry
}

func hasRecognizedStructuredKey(pairs []kvPair) bool {
	for _, kv := range pairs {
		switch strings.ToLower(kv.key) {
		case "time", "level", "msg", "message", "module", "event":
			return true
		}
	}
	return false
}

// scanLeadingLogfmt parses consecutive key=value pairs from the start of s and returns any remaining text.
func scanLeadingLogfmt(s string) ([]kvPair, string) {
	var pairs []kvPair
	i := 0
	n := len(s)
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		start := i
		keyStart := i
		for i < n && isLogfmtKeyChar(s[i]) {
			i++
		}
		if i == keyStart || i >= n || s[i] != '=' {
			return pairs, s[start:]
		}
		key := s[keyStart:i]
		i++ // skip '='
		valStart := i
		var val string
		if i < n && s[i] == '"' {
			i++
			escaped := false
			closed := false
			for i < n {
				c := s[i]
				i++
				if escaped {
					escaped = false
					continue
				}
				if c == '\\' {
					escaped = true
					continue
				}
				if c == '"' {
					closed = true
					break
				}
			}
			rawQuoted := s[valStart:i]
			if closed {
				if uq, err := strconv.Unquote(rawQuoted); err == nil {
					val = uq
				} else {
					val = strings.Trim(rawQuoted, `"`)
				}
			} else {
				val = strings.TrimPrefix(rawQuoted, `"`)
			}
		} else {
			for i < n && s[i] != ' ' && s[i] != '\t' {
				i++
			}
			val = s[valStart:i]
		}
		pairs = append(pairs, kvPair{
			key: key,
			val: val,
			raw: s[start:i],
		})
	}
	return pairs, ""
}

func isLogfmtKeyChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-' || b == '.'
}

func parseTimestamp(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	normalized := strings.Replace(s, ",", ".", 1)
	localLayouts := []string{
		"2006-01-02 15:04:05.999999999",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		"2006/01/02 15:04:05.999999999",
		"2006/01/02 15:04:05",
	}
	for _, layout := range localLayouts {
		if t, err := time.ParseInLocation(layout, normalized, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func normalizeParsedLevel(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "ERROR", "ERR", "FATAL", "CRITICAL", "CRIT", "PANIC":
		return "error"
	case "WARN", "WARNING":
		return "warn"
	default:
		return "info"
	}
}
