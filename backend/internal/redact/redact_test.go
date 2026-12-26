package redact

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestTextAndLineRedactAllLegacyPatterns(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		mustHave []string
		mustHide []string
	}{
		{
			name:     "url user and password",
			input:    "connect http://user:pass99@host.local:8080/api failed",
			mustHave: []string{"http://***:***@host.local:8080/api"},
			mustHide: []string{"user:", "pass99"},
		},
		{
			name:     "url single token userinfo",
			input:    "proxy https://tok-secret@h.local:443 refused",
			mustHave: []string{"https://***@h.local:443"},
			mustHide: []string{"tok-secret"},
		},
		{
			name:     "query secrets",
			input:    "wss://u:p@h/ws?api_key=k1&access_token=a2&refresh_token=r3&id_token=i4&client_secret=c5&pwd=p6&apikey=k7&authorization=raw8&ok=1",
			mustHave: []string{
				"wss://***:***@h/ws?",
				"api_key=[REDACTED]",
				"access_token=[REDACTED]",
				"refresh_token=[REDACTED]",
				"id_token=[REDACTED]",
				"client_secret=[REDACTED]",
				"pwd=[REDACTED]",
				"apikey=[REDACTED]",
				"authorization=[REDACTED]",
				"ok=1",
			},
			mustHide: []string{"k1", "a2", "r3", "i4", "c5", "p6", "k7", "raw8"},
		},
		{
			name:     "bearer basic and raw authorization",
			input:    "Bearer sk-abc123 | Authorization: Basic dXNlcjpwYXNz | Authorization: custom-raw-tok",
			mustHave: []string{"Bearer [REDACTED]", "Authorization: Basic [REDACTED]", "Authorization: [REDACTED]"},
			mustHide: []string{"sk-abc123", "dXNlcjpwYXNz", "custom-raw-tok"},
		},
		{
			name:     "json and escaped json secrets",
			input:    `{"api_key": "sk-json", "password": "pw1", "ok": 1} payload="{\"token\":\"esc-tok\",\"authorization\":\"Basic esc-basic\",\"pwd\":\"esc-pwd\"}"`,
			mustHave: []string{
				`"api_key": "[REDACTED]"`,
				`"password": "[REDACTED]"`,
				`"ok": 1`,
				`\"token\":\"[REDACTED]\"`,
				`\"authorization\":\"[REDACTED]\"`,
				`\"pwd\":\"[REDACTED]\"`,
			},
			mustHide: []string{"sk-json", "pw1", "esc-tok", "esc-basic", "esc-pwd"},
		},
		{
			name:     "kv secrets including pwd and apikey",
			input:    "token=t1 secret:s2 pwd=p3 apikey=a4 passwd=pw5 auth:x6 status=200",
			mustHave: []string{
				"token=[REDACTED]",
				"secret:[REDACTED]",
				"pwd=[REDACTED]",
				"apikey=[REDACTED]",
				"passwd=[REDACTED]",
				"auth:[REDACTED]",
				"status=200",
			},
			mustHide: []string{"t1", "s2", "p3", "a4", "pw5", "x6"},
		},
		{
			name:     "ansi csi and nul splitting key name",
			input:    "\x1b[31mt\x00o\x00k\x00e\x00n\x1b[0m=hidden-val\x07\tvisible=1",
			mustHave: []string{"token=[REDACTED]", "\tvisible=1"},
			mustHide: []string{"hidden-val", "\x1b[", "\x00", "\x07"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for label, fn := range map[string]func(string) string{
				"Text": Text,
				"Line": Line,
			} {
				got := fn(tc.input)
				for _, want := range tc.mustHave {
					if !strings.Contains(got, want) {
						t.Errorf("%s(%q) missing %q in %q", label, tc.input, want, got)
					}
				}
				for _, hidden := range tc.mustHide {
					if strings.Contains(got, hidden) {
						t.Errorf("%s(%q) leaked %q in %q", label, tc.input, hidden, got)
					}
				}
			}
		})
	}
}

func TestTextPreservesNewlinesWhileLineEscapesThem(t *testing.T) {
	if got := Text(""); got != "" {
		t.Fatalf("Text(\"\") = %q, want empty", got)
	}
	if got := Line(""); got != "" {
		t.Fatalf("Line(\"\") = %q, want empty", got)
	}

	raw := "line1 api_key=secret-1\r\nline2\tstatus=ok\nline3"
	gotText := Text(raw)
	if strings.Contains(gotText, "secret-1") {
		t.Fatalf("Text leaked secret: %q", gotText)
	}
	if gotText != "line1 api_key=[REDACTED]\r\nline2\tstatus=ok\nline3" {
		t.Fatalf("Text unexpected output: %q", gotText)
	}

	gotLine := Line(raw)
	if strings.ContainsAny(gotLine, "\r\n") {
		t.Fatalf("Line left raw CR/LF: %q", gotLine)
	}
	if gotLine != "line1 api_key=[REDACTED]\\r\\nline2\tstatus=ok\\nline3" {
		t.Fatalf("Line unexpected output: %q", gotLine)
	}
}

func TestIsSensitiveKey(t *testing.T) {
	sensitive := []string{
		"api_key", "API-Key", "apikey", "token", "access_token",
		"refresh-token", "id_token", "client_secret", "secret",
		"my_secret", "password", "db_password", "passwd", "pwd",
		"auth", "authorization", "x_api_key", "  Session_Token  ",
	}
	for _, k := range sensitive {
		if !IsSensitiveKey(k) {
			t.Errorf("IsSensitiveKey(%q) = false, want true", k)
		}
	}

	benign := []string{"", "username", "status", "model", "endpoint", "role", "gen"}
	for _, k := range benign {
		if IsSensitiveKey(k) {
			t.Errorf("IsSensitiveKey(%q) = true, want false", k)
		}
	}
}

func TestTextRedactsPrefixedKeysAndPartialURLAuth(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		wantGone  []string
		wantKept  []string
	}{
		{
			name:     "prefixed_env_and_kv",
			input:    "OPENAI_API_KEY=sk-123 DASHSCOPE_API_KEY=ds-456 x_api_key=xk-7 db_password=secret1 session_token=tok1 my_secret=sec1",
			wantGone: []string{"sk-123", "ds-456", "xk-7", "secret1", "tok1", "sec1"},
		},
		{
			name:     "prefixed_json_escaped_and_query",
			input:    `{"db_password":"secret1"} \"session_token\":\"tok1\" https://h/x?session_token=qtok1&ok=1`,
			wantGone: []string{"secret1", "tok1", "qtok1"},
			wantKept: []string{"&ok=1"},
		},
		{
			name:     "url_partial_auth",
			input:    "https://:pass123@host.local/api https://user:@host.local/api http://@host.local/ok",
			wantGone: []string{"pass123", "user:@"},
			wantKept: []string{"https://***:***@host.local/api", "http://@host.local/ok"},
		},
		{
			name:     "benign_words_untouched",
			input:    "author=alice authority=high monkey=1 tokenization=true",
			wantKept: []string{"author=alice", "authority=high", "monkey=1", "tokenization=true"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Text(tc.input)
			for _, g := range tc.wantGone {
				if strings.Contains(got, g) {
					t.Errorf("Text(%q) leaked %q in %q", tc.input, g, got)
				}
			}
			for _, k := range tc.wantKept {
				if !strings.Contains(got, k) {
					t.Errorf("Text(%q) missing expected %q in %q", tc.input, k, got)
				}
			}
		})
	}
}

func TestTailBufferBoundsAndConcurrency(t *testing.T) {
	for _, capBytes := range []int{0, -4} {
		tb := NewTailBuffer(capBytes)
		n, err := tb.Write([]byte("hello"))
		if err != nil || n != 5 {
			t.Fatalf("cap=%d Write returned (%d, %v), want (5, nil)", capBytes, n, err)
		}
		if got := tb.String(); got != "" {
			t.Fatalf("cap=%d String() = %q, want empty", capBytes, got)
		}
	}

	tb := NewTailBuffer(6)
	if n, err := tb.Write(nil); err != nil || n != 0 {
		t.Fatalf("empty Write returned (%d, %v), want (0, nil)", n, err)
	}
	if _, err := tb.Write([]byte("abcd")); err != nil {
		t.Fatalf("Write abcd failed: %v", err)
	}
	if got := tb.String(); got != "abcd" {
		t.Fatalf("got %q, want %q", got, "abcd")
	}
	if _, err := tb.Write([]byte("efgh")); err != nil {
		t.Fatalf("Write efgh failed: %v", err)
	}
	if got := tb.String(); got != "cdefgh" {
		t.Fatalf("got %q, want %q", got, "cdefgh")
	}
	if _, err := tb.Write([]byte("0123456789")); err != nil {
		t.Fatalf("Write overflow failed: %v", err)
	}
	if got := tb.String(); got != "456789" {
		t.Fatalf("got %q, want %q", got, "456789")
	}

	conc := NewTailBuffer(64)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			chunk := []byte(fmt.Sprintf("[g%d-payload-0123456789]", id))
			for range 100 {
				if _, err := conc.Write(chunk); err != nil {
					t.Errorf("concurrent Write failed: %v", err)
				}
				if len(conc.String()) > 64 {
					t.Errorf("concurrent String() exceeded maxBytes: %d", len(conc.String()))
				}
			}
		}(g)
	}
	wg.Wait()
	if got := conc.String(); len(got) != 64 {
		t.Fatalf("final concurrent tail length = %d, want 64", len(got))
	}
}
