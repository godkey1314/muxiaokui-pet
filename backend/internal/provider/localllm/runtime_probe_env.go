package localllm

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"muxiaokui-companion/internal/redact"
)

func (s *Supervisor) buildDefaultCommand(ctx context.Context, spec StartSpec, host string, port int, apiKey string) (*exec.Cmd, error) {
	binPath := FindLlamaServerBin(s.runtimeDir)
	if binPath == "" {
		return nil, ErrBinaryNotFound
	}
	args := BuildServerArgs(spec, host, port, apiKey)
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = filepath.Dir(binPath)
	cmd.Env = buildLlamaEnv(s.runtimeDir)
	cmd.WaitDelay = shutdownWaitDelay
	return cmd, nil
}

// FindLlamaServerBin locates the project-isolated llama-server binary under ./.runtime/llama/.
func FindLlamaServerBin(runtimeDir string) string {
	candidates := []string{
		filepath.Join(runtimeDir, "llama", "llama-server.exe"),
		filepath.Join(runtimeDir, "llama", "llama-server"),
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// BuildServerArgs constructs deterministic llama-server b13385 flags optimized for local Qwen3.5/Qwen4 companion chat.
func BuildServerArgs(spec StartSpec, host string, port int, apiKey string) []string {
	ctxWin := spec.ContextWindow
	if ctxWin <= 0 {
		ctxWin = defaultContextWindow
	}
	args := []string{
		"-m", spec.ModelPath,
		"--alias", spec.ModelID,
		"--host", host,
		"--port", strconv.Itoa(port),
		"-c", strconv.Itoa(ctxWin),
		"--fit", "on",
		"--fit-target", "2048",
		"-fa", "on",
		"-ctk", "q8_0",
		"-ctv", "q8_0",
		"--parallel", "1",
		"--reasoning", "off",
		"--temp", "0.7",
		"--top-p", "0.8",
		"--top-k", "20",
		"--repeat-penalty", "1.05",
		"--no-webui",
	}
	if strings.TrimSpace(apiKey) != "" {
		args = append(args, "--api-key", apiKey)
	}
	return args
}

func (s *Supervisor) probeHealth(ctx context.Context, baseURL string) bool {
	healthURL := strings.TrimSuffix(baseURL, "/v1") + "/health"
	pCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(pCtx, http.MethodGet, healthURL, nil)
	if err != nil {
		return false
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (s *Supervisor) probeEffectiveContextWindow(ctx context.Context, baseURL, apiKey string) int {
	propsURL := strings.TrimSuffix(baseURL, "/v1") + "/props"
	pCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(pCtx, http.MethodGet, propsURL, nil)
	if err != nil {
		return 0
	}
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return 0
	}
	var payload struct {
		DefaultGenerationSettings struct {
			NCtx int `json:"n_ctx"`
		} `json:"default_generation_settings"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&payload); err != nil {
		return 0
	}
	if payload.DefaultGenerationSettings.NCtx > 0 {
		return payload.DefaultGenerationSettings.NCtx
	}
	return 0
}

func (s *Supervisor) warmupActive(
	ctx context.Context,
	baseURL, apiKey, modelID string,
	done <-chan struct{},
	exitErrCh <-chan error,
	stderrTail *redact.TailBuffer,
) error {
	bodyObj := map[string]any{
		"model":       modelID,
		"stream":      false,
		"max_tokens":  4,
		"temperature": 0,
		"messages": []map[string]string{
			{"role": "user", "content": "你好"},
		},
	}
	rawBody, err := json.Marshal(bodyObj)
	if err != nil {
		return fmt.Errorf("marshal warmup payload: %w", err)
	}
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Abort warmup HTTP request immediately if llama-server exits mid-warmup.
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		select {
		case <-done:
			cancel()
		case <-stopWatch:
		}
	}()

	endpoint := strings.TrimRight(baseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return fmt.Errorf("build warmup request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		select {
		case <-done:
			var waitErr error
			select {
			case waitErr = <-exitErrCh:
			default:
			}
			if tail := summarizeTail(stderrTail.String()); tail != "" {
				return fmt.Errorf("本地模型预热时异常退出：%s", tail)
			}
			if waitErr != nil {
				return fmt.Errorf("本地模型预热时退出：%w", waitErr)
			}
			return errors.New("本地模型预热时进程提前退出")
		default:
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("本地模型预热失败：%s", sanitizeText(err.Error()))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("本地模型预热返回 HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *Supervisor) waitUntilHealthy(
	ctx context.Context,
	baseURL string,
	done <-chan struct{},
	exitErrCh <-chan error,
	stderrTail *redact.TailBuffer,
) error {
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()

	for {
		if s.probeHealth(ctx, baseURL) {
			return nil
		}
		select {
		case <-done:
			var waitErr error
			select {
			case waitErr = <-exitErrCh:
			default:
			}
			if tail := summarizeTail(stderrTail.String()); tail != "" {
				return fmt.Errorf("本地模型加载失败：%s", tail)
			}
			if waitErr != nil {
				return fmt.Errorf("本地模型进程启动后退出：%w", waitErr)
			}
			return errors.New("本地模型进程提前退出")
		case <-ctx.Done():
			return fmt.Errorf("等待本地模型加载就绪超时（可能模型体积过大或显存不足）: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func reserveLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("unexpected non-TCP listener address")
	}
	return addr.Port, nil
}

func randomToken() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("local-%d", time.Now().UnixNano())
	}
	return "local-" + hex.EncodeToString(buf[:])
}

// buildLlamaEnv strictly isolates llama-server from host PATH, proxy vars, .env secrets, and user AppData
// while preserving only the OS system roots required for Windows Vulkan ICD driver loading.
func buildLlamaEnv(runtimeDir string) []string {
	llamaDir := filepath.Join(runtimeDir, "llama")
	appDataDir := filepath.Join(runtimeDir, "appdata")
	localAppDataDir := filepath.Join(runtimeDir, "localappdata")
	_ = os.MkdirAll(appDataDir, 0o755)
	_ = os.MkdirAll(localAppDataDir, 0o755)

	pathParts := []string{llamaDir}
	if runtime.GOOS == "windows" {
		sysRoot := os.Getenv("SystemRoot")
		if sysRoot == "" {
			sysRoot = `C:\Windows`
		}
		pathParts = append(pathParts, filepath.Join(sysRoot, "System32"))
	} else {
		pathParts = append(pathParts, "/usr/bin", "/bin")
	}

	env := make([]string, 0, 14)
	for _, kv := range os.Environ() {
		upper := strings.ToUpper(kv)
		if strings.HasPrefix(upper, "SYSTEMROOT=") ||
			strings.HasPrefix(upper, "WINDIR=") ||
			strings.HasPrefix(upper, "COMSPEC=") ||
			strings.HasPrefix(upper, "TEMP=") ||
			strings.HasPrefix(upper, "TMP=") ||
			strings.HasPrefix(upper, "PROGRAMDATA=") ||
			strings.HasPrefix(upper, "PROCESSOR_ARCHITECTURE=") ||
			strings.HasPrefix(upper, "NUMBER_OF_PROCESSORS=") {
			env = append(env, kv)
		}
	}
	env = append(env,
		"PATH="+strings.Join(pathParts, string(os.PathListSeparator)),
		"HOME="+appDataDir,
		"XDG_CACHE_HOME="+filepath.Join(runtimeDir, "xdg-cache"),
	)
	if runtime.GOOS == "windows" {
		env = append(env,
			"USERPROFILE="+appDataDir,
			"APPDATA="+appDataDir,
			"LOCALAPPDATA="+localAppDataDir,
			"PATHEXT=.COM;.EXE;.BAT;.CMD",
		)
	}
	return env
}

func sanitizeText(s string) string {
	return strings.TrimSpace(redact.Text(s))
}

func summarizeTail(raw string) string {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		ln := strings.TrimSpace(lines[i])
		if ln != "" {
			return TruncatePreview(sanitizeText(ln), 180)
		}
	}
	return ""
}
