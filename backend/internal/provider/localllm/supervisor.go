package localllm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/procgroup"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/redact"
)

const (
	defaultContextWindow = 16384
	defaultMaxTokens     = 2048
	defaultStartupWait   = 120 * time.Second
	defaultWarmupWait    = 30 * time.Second
	defaultIdleKeepAlive = 90 * time.Second
	shutdownWaitDelay    = 4 * time.Second
	maxStderrTailBytes   = 8 * 1024
)

var (
	ErrBinaryNotFound = errors.New("未检测到便携 llama.cpp 推理引擎，请先在设置中完成运行环境一键补齐")
	ErrModelNotReady  = errors.New("所选本地模型尚未下载就绪")
	ErrServerStopped  = errors.New("本地模型推理服务尚未启动")
)

// StartSpec describes one local GGUF model launch configuration.
type StartSpec struct {
	ModelID       string
	ModelName     string
	ModelPath     string
	ContextWindow int
	MaxTokens     int
}

// ActiveInstance describes a running local llama-server endpoint ready for DSH routing.
type ActiveInstance struct {
	ModelID       string
	ModelName     string
	ModelPath     string
	BaseURL       string // http://127.0.0.1:<port>/v1
	APIKey        string
	ContextWindow int
	MaxTokens     int
}

// CommandFactory constructs the child process command for a local model instance.
// Production defaults to resolving ./.runtime/llama/llama-server with isolated environment variables.
type CommandFactory func(ctx context.Context, spec StartSpec, host string, port int, apiKey string) (*exec.Cmd, error)

type SupervisorConfig struct {
	RuntimeDir     string
	HTTPClient     *http.Client
	CommandFactory CommandFactory
	OnState        func(protocol.LocalLLMStatusView)
}

// Supervisor manages at most one portable `llama-server.exe` child process on loopback
// and provides streaming inference benchmarks + hardware suitability ratings.
type Supervisor struct {
	runtimeDir     string
	httpClient     *http.Client
	logger         *slog.Logger
	commandFactory CommandFactory

	baseCtx    context.Context
	baseCancel context.CancelFunc
	wg         sync.WaitGroup
	shutOnce   sync.Once
	opMu       sync.Mutex // serializes EnsureModel / BenchmarkActive / Stop / StopIfModel

	lifecycle *lifecycleState
	idle      *idleReleaser
}

// ProcessSnapshot returns the current managed child OS PID (0 if not running) and lifecycle state.
func (s *Supervisor) ProcessSnapshot() (int, string) {
	return s.lifecycle.ProcessSnapshot()
}

func NewSupervisor(cfg SupervisorConfig, logger *slog.Logger) *Supervisor {
	if logger == nil {
		logger = slog.Default()
	}
	absRuntime := strings.TrimSpace(cfg.RuntimeDir)
	if absRuntime != "" {
		if resolved, err := filepath.Abs(absRuntime); err == nil {
			absRuntime = resolved
		}
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{
			Transport: &http.Transport{
				Proxy: nil, // Loopback only: bypass any system proxy.
			},
			Timeout: 0,
		}
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	s := &Supervisor{
		runtimeDir: absRuntime,
		httpClient: client,
		logger:     logger,
		baseCtx:    baseCtx,
		baseCancel: baseCancel,
		lifecycle:  newLifecycleState("vulkan", cfg.OnState),
		idle:       newIdleReleaser(),
	}
	if cfg.CommandFactory != nil {
		s.commandFactory = cfg.CommandFactory
	} else {
		s.commandFactory = s.buildDefaultCommand
	}
	return s
}

// SetOnState registers a callback invoked outside internal locks whenever the local LLM lifecycle state changes.
func (s *Supervisor) SetOnState(fn func(protocol.LocalLLMStatusView)) {
	s.lifecycle.SetOnState(fn)
}

// Status returns a safe snapshot of the local llama-server lifecycle (never exposes the API key).
func (s *Supervisor) Status() protocol.LocalLLMStatusView {
	return s.lifecycle.Status()
}

// EnsureModel ensures llama-server is running and healthy for the requested model.
// If the exact same model and file path are already loaded and healthy, it returns immediately.
func (s *Supervisor) EnsureModel(ctx context.Context, spec StartSpec) (ActiveInstance, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	if err := ctx.Err(); err != nil {
		return ActiveInstance{}, err
	}
	s.idle.Cancel()
	stopping, cur, hasCur, curState, curReqCtx, curGen := s.lifecycle.EnsureCheck()
	if stopping {
		return ActiveInstance{}, ErrServerStopped
	}

	if strings.TrimSpace(spec.ModelID) == "" || strings.TrimSpace(spec.ModelPath) == "" {
		return ActiveInstance{}, ErrModelNotReady
	}
	if info, err := os.Stat(spec.ModelPath); err != nil || info.IsDir() || info.Size() <= 0 {
		return ActiveInstance{}, ErrModelNotReady
	}
	if spec.ContextWindow <= 0 {
		spec.ContextWindow = defaultContextWindow
	}
	if spec.MaxTokens <= 0 {
		spec.MaxTokens = defaultMaxTokens
	}

	if hasCur && curState == "ready" &&
		cur.ModelID == spec.ModelID &&
		cur.ModelPath == spec.ModelPath &&
		(curReqCtx == spec.ContextWindow || cur.ContextWindow == spec.ContextWindow) {
		if s.probeHealth(ctx, cur.BaseURL) {
			if curReqCtx != spec.ContextWindow {
				s.lifecycle.UpdateRequestedCtx(curGen, spec.ContextWindow)
			}
			return cur, nil
		}
	}

	port, err := reserveLoopbackPort()
	if err != nil {
		s.setErrorState("分配本地推理端口失败")
		return ActiveInstance{}, fmt.Errorf("reserve loopback port: %w", err)
	}
	apiKey := randomToken()
	baseURL := fmt.Sprintf("http://127.0.0.1:%d/v1", port)
	procCtx, procCancel := context.WithCancel(s.baseCtx)
	cmd, buildErr := s.commandFactory(procCtx, spec, "127.0.0.1", port, apiKey)
	if buildErr != nil {
		procCancel()
		if s.lifecycle.IsStopping() {
			return ActiveInstance{}, ErrServerStopped
		}
		s.setErrorState(sanitizeText(buildErr.Error()))
		return ActiveInstance{}, buildErr
	}

	// Cleanly stop any prior model process before allocating VRAM for the next model.
	s.stopLocked(true)

	stderrTail := redact.NewTailBuffer(maxStderrTailBytes)
	cmd.Stdout = io.Discard
	cmd.Stderr = stderrTail

	if startErr := cmd.Start(); startErr != nil {
		procCancel()
		if s.lifecycle.IsStopping() {
			return ActiveInstance{}, ErrServerStopped
		}
		msg := sanitizeText(fmt.Sprintf("启动本地 llama-server 失败: %v", startErr))
		s.setErrorState(msg)
		return ActiveInstance{}, fmt.Errorf("start llama-server: %w", startErr)
	}

	done := make(chan struct{})
	exitErrCh := make(chan error, 1)
	var procGroup *procgroup.ProcessGroup
	if cmd.Process != nil && cmd.Process.Pid > 0 {
		procGroup = procgroup.AttachProcessTree(cmd.Process.Pid)
	}
	inst := &ActiveInstance{
		ModelID:       spec.ModelID,
		ModelName:     spec.ModelName,
		ModelPath:     spec.ModelPath,
		BaseURL:       baseURL,
		APIKey:        apiKey,
		ContextWindow: spec.ContextWindow,
		MaxTokens:     spec.MaxTokens,
	}

	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}
	gen, started := s.lifecycle.BeginStart(inst, spec.ContextWindow, procCancel, done, procGroup, pid, &s.wg)
	if !started {
		if procGroup != nil {
			procGroup.TerminateAndWait(context.Background(), 8*time.Second)
		}
		procCancel()
		_ = cmd.Wait()
		return ActiveInstance{}, ErrServerStopped
	}
	s.notifyState()

	go func() {
		defer s.wg.Done()
		waitErr := cmd.Wait()
		exitErrCh <- waitErr

		crashed, orphanGroup, exitPID, exitErrMsg := s.lifecycle.HandleProcessExit(done, func() string {
			if tail := summarizeTail(stderrTail.String()); tail != "" {
				return "本地模型进程已退出：" + tail
			}
			if waitErr != nil {
				return "本地模型进程异常退出：" + sanitizeText(waitErr.Error())
			}
			return "本地模型进程已退出"
		})
		if crashed {
			s.idle.Cancel()
			s.logger.Warn("local llama-server exited unexpectedly", "modelId", spec.ModelID, "pid", exitPID, "detail", exitErrMsg)
		}
		if orphanGroup != nil {
			orphanGroup.TerminateAndWait(context.Background(), 8*time.Second)
		}
		close(done)
		if crashed {
			s.notifyState()
		}
	}()

	s.logger.Info("starting local llama-server", "modelId", spec.ModelID, "port", port, "ctx", spec.ContextWindow)

	waitCtx, waitCancel := context.WithTimeout(ctx, defaultStartupWait)
	defer waitCancel()
	if err := s.waitUntilHealthy(waitCtx, baseURL, done, exitErrCh, stderrTail); err != nil {
		if ctx.Err() != nil {
			s.stopLocked(true)
			return ActiveInstance{}, ctx.Err()
		}
		if s.lifecycle.IsStopping() {
			s.stopLocked(false)
			return ActiveInstance{}, ErrServerStopped
		}
		s.stopLocked(false)
		s.setErrorState(sanitizeText(err.Error()))
		return ActiveInstance{}, err
	}

	// Read actual n_ctx fitted by `--fit on` via /props so DSH stays 100% aligned with VRAM-fitted context.
	if fittedCtx := s.probeEffectiveContextWindow(waitCtx, baseURL, apiKey); fittedCtx > 0 && fittedCtx != spec.ContextWindow {
		s.logger.Info("aligned local context window with llama-server /props", "modelId", spec.ModelID, "requested", spec.ContextWindow, "effective", fittedCtx)
		s.lifecycle.UpdateEffectiveCtx(gen, fittedCtx)
	}

	// Run a tiny 4-token warmup pass before marking ready so first Vulkan decode shader JIT compilation
	// happens during startup rather than skewing the first user message or benchmark reading.
	if ok, errMsg := s.lifecycle.MarkWarming(done); !ok {
		if s.lifecycle.IsStopping() {
			s.stopLocked(false)
			return ActiveInstance{}, ErrServerStopped
		}
		if errMsg == "" {
			errMsg = "本地模型进程在预热前意外退出"
		}
		return ActiveInstance{}, errors.New(errMsg)
	}
	s.notifyState()

	warmCtx, warmCancel := context.WithTimeout(ctx, defaultWarmupWait)
	defer warmCancel()
	if err := s.warmupActive(warmCtx, baseURL, apiKey, spec.ModelID, done, exitErrCh, stderrTail); err != nil {
		if ctx.Err() != nil {
			s.stopLocked(true)
			return ActiveInstance{}, ctx.Err()
		}
		if s.lifecycle.IsStopping() {
			s.stopLocked(false)
			return ActiveInstance{}, ErrServerStopped
		}
		s.stopLocked(false)
		s.setErrorState(sanitizeText(err.Error()))
		return ActiveInstance{}, err
	}

	readyInst, ok, errMsg := s.lifecycle.MarkReady(done)
	if !ok {
		if s.lifecycle.IsStopping() {
			s.stopLocked(false)
			return ActiveInstance{}, ErrServerStopped
		}
		if errMsg == "" {
			errMsg = "本地模型进程在就绪后意外退出"
		}
		return ActiveInstance{}, errors.New(errMsg)
	}
	s.notifyState()

	s.logger.Info("local llama-server ready", "modelId", spec.ModelID, "endpoint", baseURL, "effectiveCtx", readyInst.ContextWindow)
	return readyInst, nil
}
