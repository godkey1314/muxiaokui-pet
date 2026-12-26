package voice

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/redact"
)

func extractSidecarError(raw []byte) string {
	var parsed struct {
		Detail string `json:"detail"`
		Error  string `json:"error"`
	}
	if json.Unmarshal(raw, &parsed) == nil {
		if msg := strings.TrimSpace(parsed.Detail); msg != "" {
			return SanitizeText(msg)
		}
		if msg := strings.TrimSpace(parsed.Error); msg != "" {
			return SanitizeText(msg)
		}
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "未知错误"
	}
	runes := []rune(SanitizeText(trimmed))
	if len(runes) > 200 {
		return string(runes[:200]) + "..."
	}
	return string(runes)
}

func SanitizeText(raw string) string {
	return redact.Text(raw)
}

// ValidateExternalHTTPURL enforces http/https scheme, non-empty host, no embedded userinfo credentials,
// and blocks cloud link-local metadata endpoints while permitting localhost/LAN self-hosted gateways.
func ValidateExternalHTTPURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("地址为空")
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("必须是合法的 http/https 地址")
	}
	if u.User != nil {
		return nil, errors.New("URL 中禁止携带明文用户名或密码，请使用 API Key 字段")
	}
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(u.Hostname())), ".")
	if host == "" || host == "metadata.google.internal" || host == "metadata.goog" {
		return nil, errors.New("不允许访问云元数据主机地址")
	}
	if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
		ip = ip.Unmap()
		if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return nil, errors.New("不允许访问链路本地或未指定地址")
		}
	}
	return u, nil
}

// NewSecureExternalClient returns an HTTP client that prevents HTTPS-to-HTTP downgrade,
// cross-host credential leakage on redirects, and redirects into blocked metadata addresses.
func NewSecureExternalClient(base *http.Client, defaultTimeout time.Duration) *http.Client {
	if base == nil {
		base = &http.Client{Timeout: defaultTimeout}
	}
	cloned := *base
	prevRedirect := cloned.CheckRedirect
	cloned.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("stopped after 5 redirects")
		}
		if _, err := ValidateExternalHTTPURL(req.URL.String()); err != nil {
			return fmt.Errorf("refused unsafe redirect target: %w", err)
		}
		if len(via) > 0 {
			prev := via[len(via)-1].URL
			if prev.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("refused insecure https-to-http redirect")
			}
			if !strings.EqualFold(via[0].URL.Hostname(), req.URL.Hostname()) {
				return errors.New("refused cross-host redirect to protect credentials")
			}
		}
		if prevRedirect != nil {
			return prevRedirect(req, via)
		}
		return nil
	}
	return &cloned
}

func reserveLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || addr.Port <= 0 {
		return 0, errors.New("failed to obtain ephemeral tcp port")
	}
	return addr.Port, nil
}

func randomHexToken() string {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("vt-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// bestEffortLineWriter buffers one subprocess output stream into complete lines before forwarding
// to dst and ignores downstream write errors so os/exec pipe draining and stderrTail never stall.
type bestEffortLineWriter struct {
	mu  sync.Mutex
	dst io.Writer
	buf []byte
}

func newBestEffortLineWriter(dst io.Writer) *bestEffortLineWriter {
	return &bestEffortLineWriter{dst: dst}
}

func (w *bestEffortLineWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	data := p
	for len(data) > 0 {
		nl := bytes.IndexByte(data, '\n')
		if nl < 0 {
			w.buf = append(w.buf, data...)
			if len(w.buf) >= maxLogLineBufferBytes {
				w.flushLocked(true)
			}
			break
		}
		w.buf = append(w.buf, data[:nl+1]...)
		w.flushLocked(false)
		data = data[nl+1:]
	}
	return len(p), nil
}

func (w *bestEffortLineWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) == 0 {
		return
	}
	w.flushLocked(true)
}

func (w *bestEffortLineWriter) flushLocked(appendNewline bool) {
	if len(w.buf) == 0 {
		return
	}
	if appendNewline && w.buf[len(w.buf)-1] != '\n' {
		w.buf = append(w.buf, '\n')
	}
	if w.dst != nil {
		_, _ = w.dst.Write(w.buf)
	}
	w.buf = w.buf[:0]
}

func summarizeTail(raw string) string {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" {
			sanitized := SanitizeText(line)
			runes := []rune(sanitized)
			if len(runes) > 220 {
				return string(runes[:220]) + "..."
			}
			return sanitized
		}
	}
	return ""
}
