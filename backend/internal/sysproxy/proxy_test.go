package sysproxy

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseWindowsProxyServerFormatsAndSecurity(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		reqScheme string
		want      string
	}{
		{name: "simple host:port", raw: "127.0.0.1:7897", reqScheme: "https", want: "http://127.0.0.1:7897"},
		{name: "simple trailing semicolon", raw: "127.0.0.1:7897;", reqScheme: "https", want: "http://127.0.0.1:7897"},
		{name: "ipv6 bracketed simple", raw: "[::1]:7897", reqScheme: "https", want: "http://[::1]:7897"},
		{name: "explicit socks5 url", raw: "socks5://127.0.0.1:7897", reqScheme: "https", want: "socks5://127.0.0.1:7897"},
		{name: "password containing equals without scheme", raw: "user:a=b@127.0.0.1:7897", reqScheme: "https", want: "http://user:a=b@127.0.0.1:7897"},
		{name: "per-scheme semicolon exact https", raw: "http=127.0.0.1:7890;https=127.0.0.1:7891;socks=127.0.0.1:1080", reqScheme: "https", want: "http://127.0.0.1:7891"},
		{name: "per-scheme whitespace separated", raw: "http=127.0.0.1:7890 https=127.0.0.1:7891", reqScheme: "https", want: "http://127.0.0.1:7891"},
		{name: "per-scheme ipv6", raw: "http=[::1]:7890;https=[::1]:7891", reqScheme: "https", want: "http://[::1]:7891"},
		{name: "per-scheme https falls back to http", raw: "http=127.0.0.1:7890", reqScheme: "https", want: "http://127.0.0.1:7890"},
		{name: "per-scheme http does not borrow https", raw: "https=127.0.0.1:7891", reqScheme: "http", want: ""},
		{name: "per-scheme socks fallback", raw: "socks=127.0.0.1:1080", reqScheme: "https", want: "socks5://127.0.0.1:1080"},
		{name: "reject ftp scheme", raw: "ftp://127.0.0.1:2121", reqScheme: "https", want: ""},
		{name: "reject file scheme", raw: "file:///etc/passwd", reqScheme: "https", want: ""},
		{name: "reject ftp-only map", raw: "ftp=127.0.0.1:2121", reqScheme: "https", want: ""},
		{name: "reject unsupported request scheme", raw: "127.0.0.1:7897", reqScheme: "ftp", want: ""},
	}
	for _, tc := range cases {
		got := ParseWindowsProxyServer(tc.raw, tc.reqScheme)
		gotStr := ""
		if got != nil {
			gotStr = got.String()
		}
		if gotStr != tc.want {
			t.Fatalf("%s: ParseWindowsProxyServer(%q, %q) = %q, want %q", tc.name, tc.raw, tc.reqScheme, gotStr, tc.want)
		}
	}
}

func TestOverrideAndNoProxyCIDRIPv6AndWildcards(t *testing.T) {
	override := "localhost;127.*;10.0.0.0/8;192.168.0.0/16 fe80::/10;[::1];*.corp.local;https://bypass.example.com:8443/path;<local>"
	for _, host := range []string{
		"localhost",
		"127.0.0.1",
		"10.24.3.9",
		"192.168.10.222",
		"fe80::1",
		"::1",
		"[::1]",
		"api.corp.local",
		"bypass.example.com",
		"sub.bypass.example.com",
		"intranet",
	} {
		if !MatchesWindowsProxyOverride(host, override) {
			t.Fatalf("expected host %q to match ProxyOverride", host)
		}
	}
	for _, host := range []string{
		"github.com",
		"corp.local",
		"172.16.0.1",
		"1270.0.0.1",
		"2606:2800:220:1::",
	} {
		if MatchesWindowsProxyOverride(host, override) {
			t.Fatalf("expected host %q NOT to match ProxyOverride", host)
		}
	}

	noProxy := "10.0.0.0/8,fe80::/10,.internal.example,[::1]"
	for _, host := range []string{"10.1.2.3", "fe80::abcd", "svc.internal.example", "internal.example", "::1"} {
		if !MatchesNoProxy(host, noProxy) {
			t.Fatalf("expected host %q to match NO_PROXY %q", host, noProxy)
		}
	}
	if MatchesNoProxy("github.com", noProxy) || MatchesNoProxy("2606:2800:220:1::", noProxy) {
		t.Fatalf("unexpected NO_PROXY match for public host")
	}
}

func TestNewProxyFuncLiveToggleSingleSchemeEnvAndRealHTTPSConnect(t *testing.T) {
	envMap := map[string]string{}
	lookupEnv := func(k string) string { return envMap[k] }
	sysCfg := Config{Enabled: false, Server: "127.0.0.1:7897", Override: "localhost;192.168.0.0/16;<local>"}
	proxyFn := NewProxyFunc(lookupEnv, func() Config { return sysCfg })

	ghURL, _ := url.Parse("https://github.com/ggml-org/llama.cpp/releases/download/b13385/llama-b13385-bin-win-vulkan-x64.zip")
	httpURL, _ := url.Parse("http://downloads.example.invalid/file.bin")
	msURL, _ := url.Parse("https://www.modelscope.cn/api/v1/models/modelmoree/llama.cpp-releases/repo")
	lanURL, _ := url.Parse("https://192.168.10.222/file.bin")

	// System proxy OFF -> direct.
	if p, err := proxyFn(&http.Request{URL: ghURL}); err != nil || p != nil {
		t.Fatalf("expected direct when disabled, got %v err=%v", p, err)
	}
	// Live toggle ON -> GitHub hits system proxy; domestic CDN & CIDR override stay direct.
	sysCfg.Enabled = true
	if p, err := proxyFn(&http.Request{URL: ghURL}); err != nil || p == nil || p.String() != "http://127.0.0.1:7897" {
		t.Fatalf("expected system proxy for github.com, got %v err=%v", p, err)
	}
	if p, err := proxyFn(&http.Request{URL: msURL}); err != nil || p != nil {
		t.Fatalf("domestic CDN must bypass system proxy, got %v err=%v", p, err)
	}
	if p, err := proxyFn(&http.Request{URL: lanURL}); err != nil || p != nil {
		t.Fatalf("CIDR override host must bypass system proxy, got %v err=%v", p, err)
	}

	// Single-scheme HTTP_PROXY must NOT block HTTPS requests from falling back to system proxy.
	envMap["HTTP_PROXY"] = "http://127.0.0.1:19998"
	if p, err := proxyFn(&http.Request{URL: httpURL}); err != nil || p == nil || p.String() != "http://127.0.0.1:19998" {
		t.Fatalf("expected HTTP_PROXY for http request, got %v err=%v", p, err)
	}
	if p, err := proxyFn(&http.Request{URL: ghURL}); err != nil || p == nil || p.String() != "http://127.0.0.1:7897" {
		t.Fatalf("single-scheme HTTP_PROXY must not block HTTPS system proxy fallback, got %v err=%v", p, err)
	}

	// Explicit HTTPS_PROXY takes precedence over system proxy.
	envMap["HTTPS_PROXY"] = "http://127.0.0.1:19999"
	if p, err := proxyFn(&http.Request{URL: ghURL}); err != nil || p == nil || p.String() != "http://127.0.0.1:19999" {
		t.Fatalf("explicit HTTPS_PROXY must win over system proxy, got %v err=%v", p, err)
	}
	delete(envMap, "HTTP_PROXY")
	delete(envMap, "HTTPS_PROXY")

	// NO_PROXY suppresses system proxy.
	envMap["NO_PROXY"] = "github.com"
	if p, err := proxyFn(&http.Request{URL: ghURL}); err != nil || p != nil {
		t.Fatalf("NO_PROXY must suppress system proxy, got %v err=%v", p, err)
	}
	delete(envMap, "NO_PROXY")

	// Live toggle OFF -> direct again.
	sysCfg.Enabled = false
	if p, err := proxyFn(&http.Request{URL: ghURL}); err != nil || p != nil {
		t.Fatalf("expected direct after live toggle OFF, got %v err=%v", p, err)
	}

	// Real HTTPS CONNECT tunnel round-trip through a local proxy server to a real TLS server.
	tlsTarget := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("tls-over-connect-ok"))
	}))
	defer tlsTarget.Close()

	var connectAuthority atomic.Value
	connectProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "connect only", http.StatusMethodNotAllowed)
			return
		}
		connectAuthority.Store(r.Host)
		upstream, err := net.Dial("tcp", tlsTarget.Listener.Addr().String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			_ = upstream.Close()
			http.Error(w, "no hijack", http.StatusInternalServerError)
			return
		}
		clientConn, bufRW, err := hj.Hijack()
		if err != nil {
			_ = upstream.Close()
			return
		}
		_, _ = bufRW.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		_ = bufRW.Flush()
		go func() {
			defer upstream.Close()
			defer clientConn.Close()
			_, _ = io.Copy(upstream, bufio.NewReader(clientConn))
		}()
		go func() {
			defer upstream.Close()
			defer clientConn.Close()
			_, _ = io.Copy(clientConn, upstream)
		}()
	}))
	defer connectProxy.Close()

	tr := tlsTarget.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig.ServerName = "127.0.0.1"
	tr.Proxy = NewProxyFunc(
		func(string) string { return "" },
		func() Config { return Config{Enabled: true, Server: connectProxy.Listener.Addr().String()} },
	)
	httpsClient := &http.Client{Transport: tr}
	resp, err := httpsClient.Get("https://downloads.example.invalid:443/llama-b13385.zip")
	if err != nil {
		t.Fatalf("real HTTPS CONNECT via system proxy failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "tls-over-connect-ok" {
		t.Fatalf("unexpected HTTPS CONNECT response: status=%d body=%q", resp.StatusCode, string(body))
	}
	if gotAuth, _ := connectAuthority.Load().(string); gotAuth != "downloads.example.invalid:443" {
		t.Fatalf("expected CONNECT authority downloads.example.invalid:443, got %q", gotAuth)
	}
}

func TestWithFallbackEnvEmptyShadowingSingleSchemeAndNoProxyMerge(t *testing.T) {
	activeSys := func() Config {
		return Config{
			Enabled:  true,
			Server:   "127.0.0.1:7897",
			Override: "localhost;127.*;10.0.0.0/8;*.corp.local;<local>",
		}
	}

	// Empty lowercase http_proxy= must NOT shadow non-empty HTTP_PROXY=.
	shadowEnv := []string{"http_proxy=", "HTTP_PROXY=http://127.0.0.1:19998"}
	if got := EnvValue(shadowEnv, "HTTP_PROXY"); got != "http://127.0.0.1:19998" {
		t.Fatalf("empty http_proxy= shadowed HTTP_PROXY: got %q", got)
	}
	// Single-scheme HTTP_PROXY present -> preserve HTTP_PROXY and still inject missing HTTPS_PROXY + merged NO_PROXY.
	merged := WithFallbackEnv(shadowEnv, "registry.npmjs.org", activeSys)
	if EnvValue(merged, "HTTP_PROXY") != "http://127.0.0.1:19998" {
		t.Fatalf("explicit HTTP_PROXY must be preserved, got %v", merged)
	}
	if EnvValue(merged, "HTTPS_PROXY") != "http://127.0.0.1:7897" {
		t.Fatalf("missing HTTPS_PROXY should fall back to system proxy, got %v", merged)
	}
	noProxy := EnvValue(merged, "NO_PROXY")
	for _, mustHave := range []string{"127.0.0.1", "localhost", "::1", "10.0.0.0/8", ".corp.local"} {
		if !strings.Contains(noProxy, mustHave) {
			t.Fatalf("expected merged NO_PROXY to contain %q, got %q", mustHave, noProxy)
		}
	}
	if strings.Contains(noProxy, "<local>") || strings.Contains(noProxy, "127.*") {
		t.Fatalf("merged NO_PROXY must omit WinINet-only tokens, got %q", noProxy)
	}

	// Domestic CDN & overridden hosts must not receive injected proxy vars.
	baseEnv := []string{"PATH=C:\\Windows\\System32"}
	if got := WithFallbackEnv(baseEnv, "registry.npmmirror.com", activeSys); EnvValue(got, "HTTPS_PROXY") != "" {
		t.Fatalf("domestic CDN must not receive system proxy: %v", got)
	}
	if got := WithFallbackEnv(baseEnv, "pkg.corp.local", activeSys); EnvValue(got, "HTTPS_PROXY") != "" {
		t.Fatalf("overridden host must not receive system proxy: %v", got)
	}
}
