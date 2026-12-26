package redact

import (
	"regexp"
	"strings"
	"sync"
	"unicode"
)

const (
	secretKeyStem    = `(?:api[_-]?key|apikey|token|access[_-]?token|refresh[_-]?token|id[_-]?token|client[_-]?secret|secret|password|passwd|pwd|auth)`
	secretKeyPattern = `(?:(?:[a-z0-9_-]*[_-])?` + secretKeyStem + `|[a-z0-9_-]*(?:secret|password|passwd)[a-z0-9_-]*)`
)

var (
	reANSICSI           = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	reURLAuth           = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)([^/\s@:]*)(:[^/\s@]*)?@`)
	reQueryToken        = regexp.MustCompile(`(?i)([?&](?:` + secretKeyPattern + `|authorization)=)([^&\s"'<>\\]+)`)
	reBearer            = regexp.MustCompile(`(?i)\b(bearer\s+)(?:\\"(?:\\\\\\"|\\\\[^"\\]|[^"\\\r\n])*\\"|"(?:\\.|[^"\\\r\n])*"|'(?:\\.|[^'\\\r\n])*'|[^\s"'&,;<>\\]+)`)
	reAuthBasic         = regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*basic\s+)(?:\\"(?:\\\\\\"|\\\\[^"\\]|[^"\\\r\n])*\\"|"(?:\\.|[^"\\\r\n])*"|'(?:\\.|[^'\\\r\n])*'|[^\s"'&,;<>\\]+)`)
	reAuthHeaderRaw     = regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*)(?:\\"(?:\\\\\\"|\\\\[^"\\]|[^"\\\r\n])*\\"|"(?:\\.|[^"\\\r\n])*"|'(?:\\.|[^'\\\r\n])*'|[^\s"'&,;<>\\]+)`)
	reEscapedJSONSecret = regexp.MustCompile(`(?i)(\\"(?:` + secretKeyPattern + `|authorization)\\"\s*:\s*\\")((?:\\\\\\"|\\\\[^"\\]|[^"\\\r\n])*)(\\")`)
	reJSONSecret        = regexp.MustCompile(`(?i)("(?:` + secretKeyPattern + `|authorization)"\s*:\s*")((?:\\.|[^"\\\r\n])*)(")`)
	reKeyValueSecret    = regexp.MustCompile(`(?i)(^|[^a-zA-Z0-9_-])(` + secretKeyPattern + `)\s*([=:])\s*(?:\\"(?:\\\\\\"|\\\\[^"\\]|[^"\\\r\n])*\\"|"(?:\\.|[^"\\\r\n])*"|'(?:\\.|[^'\\\r\n])*'|[^\s"'&,;<>\\]+)`)
)

func replaceSubmatch(re *regexp.Regexp, s string, fn func(s string, idx []int) string) string {
	matches := re.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, m := range matches {
		b.WriteString(s[last:m[0]])
		b.WriteString(fn(s, m))
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

// Text strips ANSI CSI escapes and non-whitespace control characters, then redacts URL
// credentials, query tokens, Authorization/Bearer/Basic headers, JSON secrets (plain and escaped),
// and key-value secrets while preserving newlines for multi-line error summaries.
func Text(raw string) string {
	if raw == "" {
		return ""
	}
	cleaned := reANSICSI.ReplaceAllString(raw, "")
	var pre strings.Builder
	pre.Grow(len(cleaned))
	for _, r := range cleaned {
		if r == '\t' || r == '\r' || r == '\n' {
			pre.WriteRune(r)
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		pre.WriteRune(r)
	}
	s := pre.String()

	s = replaceSubmatch(reURLAuth, s, func(src string, m []int) string {
		scheme := src[m[2]:m[3]]
		user := src[m[4]:m[5]]
		hasColon := m[6] >= 0 && m[7] > m[6]
		if user == "" && !hasColon {
			return src[m[0]:m[1]]
		}
		if hasColon {
			return scheme + "***:***@"
		}
		return scheme + "***@"
	})
	s = reQueryToken.ReplaceAllString(s, "${1}[REDACTED]")
	s = reBearer.ReplaceAllString(s, "${1}[REDACTED]")
	s = reAuthBasic.ReplaceAllString(s, "${1}[REDACTED]")
	s = replaceSubmatch(reAuthHeaderRaw, s, func(src string, m []int) string {
		prefix := src[m[2]:m[3]]
		valPart := strings.TrimSpace(src[m[3]:m[1]])
		val := strings.ToLower(strings.Trim(strings.ReplaceAll(valPart, `\"`, `"`), `"'`))
		if val == "bearer" || val == "basic" || val == "[redacted]" {
			return src[m[0]:m[1]]
		}
		return prefix + "[REDACTED]"
	})
	s = reEscapedJSONSecret.ReplaceAllString(s, "${1}[REDACTED]${3}")
	s = reJSONSecret.ReplaceAllString(s, "${1}[REDACTED]${3}")
	s = reKeyValueSecret.ReplaceAllString(s, "${1}${2}${3}[REDACTED]")
	return s
}

// Line applies Text redaction and escapes CR/LF characters to prevent log-line injection.
func Line(raw string) string {
	s := Text(raw)
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	var out strings.Builder
	out.Grow(len(s) + 8)
	for _, r := range s {
		switch r {
		case '\r':
			out.WriteString(`\r`)
		case '\n':
			out.WriteString(`\n`)
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

// IsSensitiveKey reports whether a structured metadata key likely stores a credential or secret.
func IsSensitiveKey(rawKey string) bool {
	k := strings.ToLower(strings.TrimSpace(rawKey))
	k = strings.ReplaceAll(k, "-", "_")
	switch k {
	case "api_key", "apikey", "token", "access_token", "refresh_token", "id_token", "client_secret", "secret", "password", "passwd", "pwd", "auth", "authorization":
		return true
	default:
		return strings.Contains(k, "secret") || strings.Contains(k, "password") || strings.Contains(k, "passwd") || strings.HasSuffix(k, "_token") || strings.HasSuffix(k, "api_key") || strings.HasSuffix(k, "apikey")
	}
}

// TailBuffer retains only the most recent maxBytes written to it safely across goroutines.
type TailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

// NewTailBuffer constructs a thread-safe TailBuffer capped at maxBytes.
func NewTailBuffer(maxBytes int) *TailBuffer {
	if maxBytes < 0 {
		maxBytes = 0
	}
	return &TailBuffer{max: maxBytes}
}

func (b *TailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if n == 0 || b.max == 0 {
		return n, nil
	}
	if n >= b.max {
		b.buf = append(b.buf[:0], p[n-b.max:]...)
		return n, nil
	}
	if len(b.buf)+n > b.max {
		drop := len(b.buf) + n - b.max
		copy(b.buf, b.buf[drop:])
		b.buf = b.buf[:len(b.buf)-drop]
	}
	b.buf = append(b.buf, p...)
	return n, nil
}

func (b *TailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
