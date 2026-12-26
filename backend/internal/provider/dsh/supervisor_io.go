package dsh

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	reWebLaunchURL = regexp.MustCompile(`https?://127\.0\.0\.1:\d+/\?token=[A-Za-z0-9._~-]+`)
)

func extractLaunchURL(line string) (baseURL, token string, ok bool) {
	match := reWebLaunchURL.FindString(line)
	if match == "" {
		return "", "", false
	}
	u, err := url.Parse(match)
	if err != nil || u.Host == "" {
		return "", "", false
	}
	tok := strings.TrimSpace(u.Query().Get("token"))
	if tok == "" {
		return "", "", false
	}
	return u.Scheme + "://" + u.Host, tok, true
}

func redactSensitiveURL(s string) string {
	return SanitizeSensitiveText(s)
}

func readDSHPackageVersion(rtDir string) string {
	pkgPath := filepath.Join(rtDir, "dsh", "node_modules", "@deepseek-ai", "dsh", "package.json")
	raw, err := os.ReadFile(pkgPath)
	if err != nil {
		return ""
	}
	var meta struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(raw, &meta) != nil {
		return ""
	}
	return strings.TrimSpace(meta.Version)
}

type lineCallbackWriter struct {
	mu     sync.Mutex
	buf    []byte
	onLine func(string)
}

func newLineCallbackWriter(onLine func(string)) *lineCallbackWriter {
	return &lineCallbackWriter{onLine: onLine}
}

func (w *lineCallbackWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	total := len(p)
	for len(p) > 0 {
		if nl := bytes.IndexByte(p, '\n'); nl >= 0 {
			w.appendBoundedLocked(p[:nl])
			w.emitLocked()
			p = p[nl+1:]
			continue
		}
		w.appendBoundedLocked(p)
		break
	}
	return total, nil
}

func (w *lineCallbackWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.emitLocked()
	}
}

func (w *lineCallbackWriter) appendBoundedLocked(chunk []byte) {
	if len(w.buf) >= maxOutputLineBytes {
		return
	}
	remain := maxOutputLineBytes - len(w.buf)
	if len(chunk) > remain {
		chunk = chunk[:remain]
	}
	w.buf = append(w.buf, chunk...)
}

func (w *lineCallbackWriter) emitLocked() {
	line := string(bytes.TrimSuffix(w.buf, []byte{'\r'}))
	w.buf = w.buf[:0]
	if w.onLine != nil {
		w.onLine(line)
	}
}

func buildDefaultDSHCommand(ctx context.Context, env []string, workDir, nodeBin, entryScript, dshBin string, dshArgs []string) *exec.Cmd {
	var cmd *exec.Cmd
	if entryScript != "" {
		cmd = exec.CommandContext(ctx, nodeBin, append([]string{entryScript}, dshArgs...)...)
	} else {
		cmd = exec.CommandContext(ctx, dshBin, dshArgs...)
	}
	cmd.Dir = workDir
	cmd.Env = env
	return cmd
}

func (s *Supervisor) probeVersionQuick(ctx context.Context, env []string, bin string, args ...string) (string, bool) {
	pCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if s.versionRunner != nil {
		out, err := s.versionRunner.RunWithEnv(pCtx, env, s.profile.WorkDir(), bin, args...)
		if err != nil {
			return "", false
		}
		firstLine := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
		return strings.TrimSpace(firstLine), true
	}
	cmd := exec.CommandContext(pCtx, bin, args...)
	cmd.Env = env
	cmd.WaitDelay = 2 * time.Second
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return "", false
	}
	firstLine := strings.SplitN(strings.TrimSpace(stdout.String()), "\n", 2)[0]
	return strings.TrimSpace(firstLine), true
}
