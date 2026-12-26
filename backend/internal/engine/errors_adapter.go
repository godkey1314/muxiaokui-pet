package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/dsh"
	"muxiaokui-companion/internal/provider/localllm"
)

var (
	ErrDSHStarting         = errors.New("DSH 正在启动中，正在加载记忆与插件，请稍候")
	ErrDSHNotInstalled     = errors.New("尚未安装 DSH 运行环境，请先完成运行环境一键补齐")
	ErrDSHNotReady         = errors.New("DSH 服务当前未就绪，请稍候重试")
	ErrEmptyMessage        = errors.New("消息内容不能为空")
	ErrInvalidArgument     = errors.New("参数校验失败")
	ErrUpstreamRejected    = errors.New("大脑引擎拒绝了该请求")
	ErrFeatureResourceBusy = errors.New("功能资源正在启动或释放中，请稍候完成后再切换")
)

// DomainError carries a safe, user-facing Chinese error message classified by engine
// so transport never needs to import provider/dsh or leak raw upstream errors.
type DomainError struct {
	Sentinel error
	Message  string
	Cause    error
}

func (e *DomainError) Error() string {
	return e.Message
}

func (e *DomainError) Unwrap() error {
	return e.Sentinel
}

func classifyDSHError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, dsh.ErrNotConnected) || errors.Is(err, ErrDSHNotReady) {
		return ErrDSHNotReady
	}
	if errors.Is(err, dsh.ErrInvalidInput) {
		msg := strings.TrimSpace(strings.TrimPrefix(err.Error(), dsh.ErrInvalidInput.Error()+":"))
		if msg == "" {
			msg = "请求参数格式无效"
		}
		return &DomainError{Sentinel: ErrInvalidArgument, Message: dsh.SanitizeSensitiveText(msg), Cause: err}
	}
	var rpcErr *dsh.RPCError
	if errors.As(err, &rpcErr) {
		msg := dsh.SanitizeSensitiveText(strings.TrimSpace(rpcErr.Message))
		if msg == "" {
			msg = "大脑服务请求被拒绝"
		}
		if strings.HasPrefix(rpcErr.Code, "settings/") ||
			strings.HasPrefix(rpcErr.Code, "credential/") ||
			strings.HasPrefix(rpcErr.Code, "gateway/bad-request") ||
			strings.HasPrefix(rpcErr.Code, "llm/model-discovery-rejected") ||
			strings.HasPrefix(rpcErr.Code, "session/model-unavailable") {
			return &DomainError{Sentinel: ErrInvalidArgument, Message: msg, Cause: err}
		}
		return &DomainError{Sentinel: ErrUpstreamRejected, Message: msg, Cause: err}
	}
	return fmt.Errorf("dsh upstream error: %s", dsh.SanitizeSensitiveText(err.Error()))
}

// SessionPointerStore stores only the lightweight active DSH session ID pointer in SQLite.
// Transcripts, personas, keys, and memories live exclusively in $DSH_HOME.
type SessionPointerStore interface {
	GetSetting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
}

// DSHClient defines the narrow protocol surface ChatService needs from a live DSH client.
type DSHClient interface {
	ListSessions(ctx context.Context) ([]dsh.SessionSummary, error)
	CreateSession(ctx context.Context, cwd string) (string, error)
	SelectModel(ctx context.Context, sessionID string, sel protocol.DSHModelSelection) (protocol.DSHModelSelection, error)
	PromptSession(ctx context.Context, sessionID, requestID, text string) error
	CancelSession(ctx context.Context, sessionID string) error
	SessionEvents(ctx context.Context, sessionID string, maxMessages int) (dsh.SessionEventsPage, error)
	FollowSession(ctx context.Context, sessionID string) (*dsh.StreamHandle, error)
	GetProvidersSnapshot(ctx context.Context) (protocol.DSHProvidersResponse, error)
	SaveProvider(ctx context.Context, providerID string, req protocol.UpdateDSHProviderRequest) error
	DiscoverModels(ctx context.Context, req protocol.DiscoverDSHModelsRequest) ([]protocol.DSHModelEntry, error)
	// WebSession exchanges the launch token for a browser-scoped DSH login session for Studio.
	WebSession(ctx context.Context) (baseURL string, cookies []*http.Cookie, err error)
}

// DSHHost defines the narrow supervisor surface needed by ChatService and handlers.
type DSHHost interface {
	Client() DSHClient
	WorkDir() string
	Status(ctx context.Context, activeSessionID string) protocol.DSHStatusResponse
	Restart(ctx context.Context) error
}

// DSHLifecycleController is an optional narrow interface implemented by SupervisorAdapter
// to support on-demand lazy startup without breaking existing DSHHost stubs.
type DSHLifecycleController interface {
	StartAsync() error
}

// dshPersonaClient is an optional narrow capability implemented by *dsh.Client to list/upsert soul-md persona cards.
type dshPersonaClient interface {
	ListPersonas(ctx context.Context) (active string, cards []protocol.DSHPersonaCardView, err error)
	UpsertPersona(ctx context.Context, name, content string, activate bool) error
}

// dshQueueRemover is an optional narrow capability implemented by *dsh.Client to purge pending inbox items on cancel.
type dshQueueRemover interface {
	RemoveQueueItem(ctx context.Context, sessionID, itemID string) error
}

// LocalLLMHost defines the narrow local llama-server supervisor surface needed by ChatService.
type LocalLLMHost interface {
	EnsureModel(ctx context.Context, spec localllm.StartSpec) (localllm.ActiveInstance, error)
	BenchmarkActive(ctx context.Context) protocol.BrainBenchmarkResult
	Status() protocol.LocalLLMStatusView
	ArmIdleStop(modelID string, ttl time.Duration)
	CancelIdleStop()
	Stop()
	StopIfModel(modelID string)
}

// LocalModelFinder looks up downloaded local model metadata without importing modelmgr.
type LocalModelFinder interface {
	FindModelByID(ctx context.Context, modelID string) (protocol.ModelView, bool, error)
}

// SupervisorAdapter wraps *dsh.Supervisor to satisfy DSHHost without coupling provider/dsh to engine.
type SupervisorAdapter struct {
	Supervisor *dsh.Supervisor
}

func (a SupervisorAdapter) Client() DSHClient {
	if a.Supervisor == nil {
		return nil
	}
	c := a.Supervisor.Client()
	if c == nil {
		return nil
	}
	return c
}

func (a SupervisorAdapter) WorkDir() string {
	if a.Supervisor == nil {
		return ""
	}
	return a.Supervisor.Profile().WorkDir()
}

func (a SupervisorAdapter) Status(ctx context.Context, activeSessionID string) protocol.DSHStatusResponse {
	if a.Supervisor == nil {
		return protocol.DSHStatusResponse{
			State:          "stopped",
			Profile:        protocol.DSHCompanionProfileName,
			RuntimeMissing: true,
			Plugins:        []protocol.DSHPluginStatusView{},
		}
	}
	return a.Supervisor.Status(ctx, activeSessionID)
}

func (a SupervisorAdapter) Restart(ctx context.Context) error {
	if a.Supervisor == nil {
		return ErrDSHNotReady
	}
	return a.Supervisor.Restart(ctx)
}

func (a SupervisorAdapter) StartAsync() error {
	if a.Supervisor == nil {
		return ErrDSHNotReady
	}
	return a.Supervisor.StartAsync()
}

func (s *ChatService) dshUnavailableError(ctx context.Context) error {
	if s.host == nil {
		return ErrDSHNotReady
	}
	st := s.host.Status(ctx, "")
	switch {
	case st.State == "starting":
		return ErrDSHStarting
	case st.RuntimeMissing || !st.ProfileReady:
		if msg := strings.TrimSpace(st.Error); msg != "" {
			return &DomainError{Sentinel: ErrDSHNotInstalled, Message: msg}
		}
		return ErrDSHNotInstalled
	case st.State == "error":
		if msg := strings.TrimSpace(st.Error); msg != "" {
			return &DomainError{Sentinel: ErrDSHNotReady, Message: msg}
		}
		return &DomainError{Sentinel: ErrDSHNotReady, Message: "DSH 启动异常，请稍候重试或检查运行环境状态"}
	default:
		return ErrDSHNotReady
	}
}

func (s *ChatService) classifyError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, dsh.ErrNotConnected) || errors.Is(err, ErrDSHNotReady) {
		return s.dshUnavailableError(ctx)
	}
	if errors.Is(err, dsh.ErrInvalidInput) || errors.Is(err, context.Canceled) {
		return classifyDSHError(err)
	}
	var rpcErr *dsh.RPCError
	if errors.As(err, &rpcErr) {
		return classifyDSHError(err)
	}
	if s.host != nil && s.host.Client() == nil {
		return s.dshUnavailableError(ctx)
	}
	return classifyDSHError(err)
}

func (s *ChatService) requireClient(ctx context.Context) (DSHClient, error) {
	if s.host == nil {
		return nil, ErrDSHNotReady
	}
	c := s.host.Client()
	if c == nil {
		err := s.dshUnavailableError(ctx)
		if c = s.host.Client(); c != nil {
			return c, nil
		}
		return nil, err
	}
	return c, nil
}

// requireClientOrStart lazily starts a stopped DSH host whose runtime is ready before returning ErrDSHStarting.
func (s *ChatService) requireClientOrStart(ctx context.Context) (DSHClient, error) {
	c, err := s.requireClient(ctx)
	if err == nil {
		return c, nil
	}
	if s.host == nil {
		return nil, err
	}
	st := s.host.Status(ctx, "")
	if st.State == "stopped" && !st.RuntimeMissing && st.ProfileReady {
		if startErr := s.EnsureDSHStarted(); startErr == nil {
			if live := s.host.Client(); live != nil {
				return live, nil
			}
			return nil, ErrDSHStarting
		}
	}
	return nil, err
}
