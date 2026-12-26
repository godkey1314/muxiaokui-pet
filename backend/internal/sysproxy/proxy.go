package sysproxy

import (
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"unicode"
)

// Config represents manual OS proxy settings (Windows WinINet Internet Settings).
type Config struct {
	Enabled  bool
	Server   string
	Override string
}

// LookupFunc reads current OS proxy settings on demand.
type LookupFunc func() Config

// IsDirectDomesticCDNHost reports whether host belongs to a trusted direct China CDN
// that must bypass proxies for maximum throughput and reliability.
func IsDirectDomesticCDNHost(host string) bool {
	h := normalizeHost(host)
	for _, suffix := range []string{
		"modelscope.cn",
		"aliyuncs.com",
		"alicdn.com",
		"npmmirror.com",
		"tsinghua.edu.cn",
		"nju.edu.cn",
		"hf-mirror.com",
	} {
		if h == suffix || strings.HasSuffix(h, "."+suffix) {
			return true
		}
	}
	return false
}

// IsLoopbackHost reports whether host refers to a local loopback interface.
func IsLoopbackHost(host string) bool {
	h := normalizeHost(host)
	if h == "localhost" {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return addr.Unmap().IsLoopback()
	}
	return false
}

// ParseProxyURL parses a proxy address into a validated URL using only schemes supported by Go's net/http Transport.
func ParseProxyURL(raw, defaultScheme string) *url.URL {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if !strings.Contains(trimmed, "://") {
		if defaultScheme == "" {
			defaultScheme = "http"
		}
		trimmed = defaultScheme + "://" + trimmed
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return nil
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	switch scheme {
	case "http", "https", "socks5", "socks5h":
		u.Scheme = scheme
		return u
	default:
		return nil
	}
}

// ParseWindowsProxyServer parses Windows WinINet ProxyServer values:
//   - simple host[:port] or URL applied to both http and https (e.g. "127.0.0.1:7897", "[::1]:7897")
//   - semicolon- or whitespace-separated per-scheme map (e.g. "http=127.0.0.1:7890;https=127.0.0.1:7891;socks=127.0.0.1:1080")
func ParseWindowsProxyServer(raw, reqScheme string) *url.URL {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	scheme := strings.ToLower(strings.TrimSpace(reqScheme))
	if scheme != "http" && scheme != "https" {
		return nil
	}

	entries := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == ';' || unicode.IsSpace(r)
	})
	perScheme := make(map[string]string, len(entries))
	hasSchemeMap := false
	for _, part := range entries {
		eqIdx := strings.IndexByte(part, '=')
		schemeSep := strings.Index(part, "://")
		if eqIdx > 0 && (schemeSep < 0 || eqIdx < schemeSep) {
			k := strings.ToLower(strings.TrimSpace(part[:eqIdx]))
			v := strings.TrimSpace(part[eqIdx+1:])
			if isSchemeKey(k) && v != "" {
				hasSchemeMap = true
				perScheme[k] = v
			}
		}
	}
	if !hasSchemeMap {
		for _, part := range entries {
			if candidate := strings.TrimSpace(part); candidate != "" {
				return ParseProxyURL(candidate, "http")
			}
		}
		return nil
	}

	if v, ok := perScheme[scheme]; ok {
		if u := ParseProxyURL(v, "http"); u != nil {
			return u
		}
	}
	if scheme == "https" {
		if v, ok := perScheme["http"]; ok {
			if u := ParseProxyURL(v, "http"); u != nil {
				return u
			}
		}
	}
	for _, socksKey := range []string{"socks", "socks5", "socks5h"} {
		if v, ok := perScheme[socksKey]; ok {
			if u := ParseProxyURL(v, "socks5"); u != nil {
				return u
			}
		}
	}
	return nil
}

// MatchesNoProxy checks standard NO_PROXY comma-separated host, suffix, wildcard '*', and IPv4/IPv6 CIDR rules.
func MatchesNoProxy(host, noProxy string) bool {
	h := normalizeHost(host)
	if h == "" || strings.TrimSpace(noProxy) == "" {
		return false
	}
	hostAddr, hasHostAddr := parseNormalizedAddr(h)
	for _, entry := range strings.Split(noProxy, ",") {
		raw := strings.TrimSpace(entry)
		if raw == "" {
			continue
		}
		if raw == "*" {
			return true
		}
		if hasHostAddr && matchesCIDR(hostAddr, raw) {
			return true
		}
		p := stripRuleHost(raw)
		if p == "" {
			continue
		}
		p = strings.TrimPrefix(p, ".")
		if h == p || strings.HasSuffix(h, "."+p) {
			return true
		}
	}
	return false
}

// MatchesWindowsProxyOverride checks Windows WinINet ProxyOverride rules separated by ';', ',' or whitespace.
// Supports '<local>', IPv4/IPv6 CIDR prefixes, '*' wildcards, and domain/host suffix matches.
func MatchesWindowsProxyOverride(host, override string) bool {
	h := normalizeHost(host)
	if h == "" || strings.TrimSpace(override) == "" {
		return false
	}
	hostAddr, hasHostAddr := parseNormalizedAddr(h)
	rules := strings.FieldsFunc(override, func(r rune) bool {
		return r == ';' || r == ',' || unicode.IsSpace(r)
	})
	for _, rawRule := range rules {
		r := strings.ToLower(strings.TrimSpace(rawRule))
		if r == "" {
			continue
		}
		if r == "<local>" {
			if !strings.Contains(h, ".") && !strings.Contains(h, ":") {
				return true
			}
			continue
		}
		if hasHostAddr && matchesCIDR(hostAddr, r) {
			return true
		}
		p := stripRuleHost(r)
		if p == "" {
			continue
		}
		if strings.Contains(p, "*") {
			if wildcardMatch(p, h) {
				return true
			}
			continue
		}
		p = strings.TrimPrefix(p, ".")
		if h == p || strings.HasSuffix(h, "."+p) {
			return true
		}
	}
	return false
}

// NewProxyFunc builds a dynamic per-request http.Transport.Proxy resolver:
//  1. Domestic direct CDNs and loopback hosts always connect directly.
//  2. NO_PROXY suppresses both environment and OS proxies.
//  3. Matching per-scheme env var (HTTPS_PROXY / HTTP_PROXY) takes precedence.
//  4. If the env var for that scheme is unset, falls back to live OS proxy settings (honoring ProxyOverride).
func NewProxyFunc(lookupEnv func(string) string, lookupSys LookupFunc) func(*http.Request) (*url.URL, error) {
	if lookupEnv == nil {
		lookupEnv = os.Getenv
	}
	if lookupSys == nil {
		lookupSys = Read
	}
	return func(req *http.Request) (*url.URL, error) {
		if req == nil || req.URL == nil {
			return nil, nil
		}
		host := req.URL.Hostname()
		if IsDirectDomesticCDNHost(host) || IsLoopbackHost(host) {
			return nil, nil
		}
		noProxy := lookupEnvFirstNonEmpty(lookupEnv, "NO_PROXY", "no_proxy")
		if MatchesNoProxy(host, noProxy) {
			return nil, nil
		}
		scheme := strings.ToLower(strings.TrimSpace(req.URL.Scheme))
		var rawEnv string
		switch scheme {
		case "https":
			rawEnv = lookupEnvFirstNonEmpty(lookupEnv, "HTTPS_PROXY", "https_proxy")
		case "http":
			rawEnv = lookupEnvFirstNonEmpty(lookupEnv, "HTTP_PROXY", "http_proxy")
		default:
			return nil, nil
		}
		if rawEnv != "" {
			return ParseProxyURL(rawEnv, "http"), nil
		}
		sysCfg := lookupSys()
		if !sysCfg.Enabled || strings.TrimSpace(sysCfg.Server) == "" || MatchesWindowsProxyOverride(host, sysCfg.Override) {
			return nil, nil
		}
		return ParseWindowsProxyServer(sysCfg.Server, scheme), nil
	}
}

// EnvValue returns the last non-empty value for a case-insensitive key in an environ slice.
// Empty entries (e.g. an empty lowercase "http_proxy=") do not shadow non-empty counterparts.
func EnvValue(env []string, key string) string {
	want := strings.ToUpper(strings.TrimSpace(key))
	if want == "" {
		return ""
	}
	found := ""
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || strings.ToUpper(strings.TrimSpace(k)) != want {
			continue
		}
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			found = trimmed
		}
	}
	return found
}

// MergeNoProxyWithOverrides merges existing NO_PROXY entries, mandatory loopback entries (127.0.0.1, localhost, ::1),
// and NO_PROXY-compatible rules extracted from a Windows ProxyOverride string.
func MergeNoProxyWithOverrides(existingNoProxy, winOverride string) string {
	seen := make(map[string]struct{}, 16)
	out := make([]string, 0, 16)
	add := func(token string) {
		t := strings.TrimSpace(token)
		if t == "" {
			return
		}
		norm := strings.ToLower(t)
		if _, ok := seen[norm]; ok {
			return
		}
		seen[norm] = struct{}{}
		out = append(out, t)
	}

	for _, entry := range strings.Split(existingNoProxy, ",") {
		add(entry)
	}
	add("127.0.0.1")
	add("localhost")
	add("::1")

	rules := strings.FieldsFunc(winOverride, func(r rune) bool {
		return r == ';' || r == ',' || unicode.IsSpace(r)
	})
	for _, rawRule := range rules {
		r := strings.ToLower(strings.TrimSpace(rawRule))
		if r == "" || r == "<local>" {
			continue
		}
		if prefix, err := netip.ParsePrefix(r); err == nil {
			add(prefix.Masked().String())
			continue
		}
		p := stripRuleHost(r)
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "*.") {
			suffix := strings.TrimPrefix(p, "*")
			if !strings.Contains(suffix, "*") && len(suffix) > 1 {
				add(suffix)
			}
			continue
		}
		if strings.Contains(p, "*") {
			// Skip WinINet-specific partial wildcards like "127.*" that standard NO_PROXY parsers reject.
			continue
		}
		add(p)
	}
	return strings.Join(out, ",")
}

// WithFallbackEnv injects OS system proxy variables for an overseas fallback subprocess (e.g. npm/uv)
// without overriding already-set scheme env vars and while preserving loopback & ProxyOverride bypass rules.
func WithFallbackEnv(base []string, targetHost string, lookupSys LookupFunc) []string {
	if lookupSys == nil {
		return base
	}
	if IsDirectDomesticCDNHost(targetHost) || IsLoopbackHost(targetHost) {
		return base
	}
	existingNoProxy := EnvValue(base, "NO_PROXY")
	if MatchesNoProxy(targetHost, existingNoProxy) {
		return base
	}
	hasHTTP := EnvValue(base, "HTTP_PROXY") != ""
	hasHTTPS := EnvValue(base, "HTTPS_PROXY") != ""
	if hasHTTP && hasHTTPS {
		return base
	}
	sysCfg := lookupSys()
	if !sysCfg.Enabled || strings.TrimSpace(sysCfg.Server) == "" || MatchesWindowsProxyOverride(targetHost, sysCfg.Override) {
		return base
	}

	out := base
	injected := false
	if !hasHTTP {
		if httpProxy := ParseWindowsProxyServer(sysCfg.Server, "http"); httpProxy != nil {
			out = setEnvVar(out, "HTTP_PROXY", httpProxy.String())
			injected = true
		}
	}
	if !hasHTTPS {
		if httpsProxy := ParseWindowsProxyServer(sysCfg.Server, "https"); httpsProxy != nil {
			out = setEnvVar(out, "HTTPS_PROXY", httpsProxy.String())
			injected = true
		}
	}
	if injected {
		out = setEnvVar(out, "NO_PROXY", MergeNoProxyWithOverrides(existingNoProxy, sysCfg.Override))
	}
	return out
}

func lookupEnvFirstNonEmpty(lookup func(string) string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(lookup(k)); v != "" {
			return v
		}
	}
	return ""
}

func normalizeHost(host string) string {
	h := strings.TrimSpace(strings.ToLower(host))
	h = strings.Trim(h, "[]")
	return strings.TrimSuffix(h, ".")
}

func parseNormalizedAddr(h string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(h)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func matchesCIDR(hostAddr netip.Addr, rule string) bool {
	prefix, err := netip.ParsePrefix(strings.TrimSpace(rule))
	if err != nil {
		return false
	}
	return prefix.Contains(hostAddr)
}

func isSchemeKey(k string) bool {
	if len(k) == 0 {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		isAlpha := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func stripRuleHost(rule string) string {
	p := strings.ToLower(strings.TrimSpace(rule))
	if p == "" {
		return ""
	}
	if idx := strings.Index(p, "://"); idx >= 0 {
		p = p[idx+3:]
	}
	if idx := strings.IndexByte(p, '/'); idx >= 0 {
		p = p[:idx]
	}
	if strings.HasPrefix(p, "[") {
		if end := strings.IndexByte(p, ']'); end > 0 {
			p = p[1:end]
		}
	} else if strings.Count(p, ":") == 1 {
		if h, _, ok := strings.Cut(p, ":"); ok {
			p = h
		}
	}
	return strings.TrimSuffix(strings.TrimSpace(p), ".")
}

func wildcardMatch(pattern, text string) bool {
	pi, ti := 0, 0
	starIdx, matchIdx := -1, 0
	for ti < len(text) {
		if pi < len(pattern) && pattern[pi] == text[ti] {
			pi++
			ti++
		} else if pi < len(pattern) && pattern[pi] == '*' {
			starIdx = pi
			matchIdx = ti
			pi++
		} else if starIdx != -1 {
			pi = starIdx + 1
			matchIdx++
			ti = matchIdx
		} else {
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}

func setEnvVar(base []string, key, value string) []string {
	prefix := strings.ToUpper(key) + "="
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if strings.HasPrefix(strings.ToUpper(kv), prefix) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, key+"="+value)
}
