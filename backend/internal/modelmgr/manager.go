package modelmgr

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
	"muxiaokui-companion/internal/sysproxy"
)

const (
	settingKeyModelsDir    = "models_dir"
	maxConcurrentDownloads = 2
	minModelsDirFreeGB     = 0.5
)

var (
	ErrUnknownItem        = errors.New("unknown model or runtime item")
	ErrAlreadyDownloading = errors.New("download already in progress")
	ErrTooManyDownloads   = errors.New("maximum concurrent downloads reached")
	ErrModelDeleting      = errors.New("model deletion already in progress")
	ErrDownloadsInFlight  = errors.New("cannot switch models directory while model downloads are active")
	ErrInvalidModelsDir   = errors.New("invalid models directory")
	ErrShuttingDown       = errors.New("manager is shutting down")
)

type Config struct {
	BaseDir              string
	RuntimeDir           string
	DSHHome              string
	DefaultModelsDir     string
	ModelCatalog         []CatalogItem
	RuntimeCatalog       []CatalogItem
	HTTPClient           *http.Client
	SystemProxyLookup    sysproxy.LookupFunc
	DiskFreeGB           func(dir string) *float64
	CommandRunner        CommandRunner
	BeforeNodeUpgrade    func()
	BeforeDSHRepair      func()
	BeforeVoiceEnvRepair func()
	DetectPrimaryGPU     func(ctx context.Context) *protocol.GPUInfo
	BeforeModelDelete    func(slot, modelID string)
	AfterModelDelete     func(ctx context.Context, modelID string)
	AfterModelsDirChange func(newDir string)
	CheckDSHProfileReady func() bool
	AfterDSHBootstrap    func(ctx context.Context, useMirror bool, report func(percent int, detail string)) error
	OnRuntimeChanged     func()
	OnModelChanged       func(slot, modelID string)
	// VoiceEnvProgressInterval controls how often voice env installs poll byte progress.
	// When <= 0, defaultVoiceEnvProgressInterval is used.
	VoiceEnvProgressInterval time.Duration
}

type Manager struct {
	baseDir              string
	runtimeDir           string
	dshHome              string
	defaultModelsDir     string
	modelCatalog         []CatalogItem
	runtimeCatalog       []CatalogItem
	store                *store.Store
	client               *http.Client
	lookupSystemProxy    sysproxy.LookupFunc
	diskFreeGB           func(dir string) *float64
	runner               CommandRunner
	beforeNodeUpgrade    func()
	beforeDSHRepair      func()
	beforeVoiceEnvRepair func()
	detectPrimaryGPU     func(ctx context.Context) *protocol.GPUInfo
	beforeModelDelete    func(slot, modelID string)
	afterModelDelete     func(ctx context.Context, modelID string)
	afterModelsDirChange func(newDir string)
	checkDSHProfileReady func() bool
	afterDSHBootstrap    func(ctx context.Context, useMirror bool, report func(percent int, detail string)) error
	onRuntimeChanged     func()
	onModelChanged       func(slot, modelID string)
	// voiceEnvProgressInterval controls how often voice env installs report byte progress.
	voiceEnvProgressInterval time.Duration
	logger                   *slog.Logger

	baseCtx    context.Context
	baseCancel context.CancelFunc
	wg         sync.WaitGroup

	// Lock ordering DAG: importMu -> dirMu -> mu -> downloads.mu
	// and importMu -> dirMu -> localTTS.mu.
	// downloads and localTTS are leaf locks that never reference Manager.
	dirMu sync.RWMutex

	// importMu serializes local TTS model imports; acquired before dirMu.
	importMu sync.Mutex

	mu           sync.RWMutex
	shuttingDown bool
	bootstrap    *bootstrapState

	downloads *downloadRegistry
	localTTS  *localTTSCache
}

func newDownloadHTTPClient(lookupEnv func(string) string, lookupSysProxy sysproxy.LookupFunc) *http.Client {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	// Resolve proxy dynamically per request so desktop users toggling system proxy do not need to restart.
	// Domestic China CDNs and loopback hosts always connect directly without routing through any proxy.
	tr.Proxy = sysproxy.NewProxyFunc(lookupEnv, lookupSysProxy)
	tr.MaxConnsPerHost = 24
	tr.MaxIdleConnsPerHost = 24
	tr.ResponseHeaderTimeout = 30 * time.Second
	tr.IdleConnTimeout = 90 * time.Second
	return &http.Client{
		Transport: tr,
		Timeout:   0,
	}
}

func defaultDownloadHTTPClient() *http.Client {
	return newDownloadHTTPClient(os.Getenv, sysproxy.Read)
}

func NewManager(cfg Config, st *store.Store, logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	lookupSysProxy := cfg.SystemProxyLookup
	if lookupSysProxy == nil {
		lookupSysProxy = sysproxy.Read
	}
	client := cfg.HTTPClient
	if client == nil {
		client = newDownloadHTTPClient(os.Getenv, lookupSysProxy)
	}
	modelCat := cfg.ModelCatalog
	if modelCat == nil {
		modelCat = DefaultModelCatalog()
	}
	runtimeCat := cfg.RuntimeCatalog
	if runtimeCat == nil {
		runtimeCat = DefaultRuntimeCatalog()
	}
	baseDir := cfg.BaseDir
	if baseDir == "" {
		if wd, err := os.Getwd(); err == nil {
			baseDir = wd
		} else {
			baseDir = "."
		}
	}
	dshHome := strings.TrimSpace(cfg.DSHHome)
	if dshHome == "" {
		dshHome = filepath.Join(baseDir, ".dsh-home")
	}
	runner := cfg.CommandRunner
	if runner == nil {
		runner = execCommandRunner{}
	}
	voiceEnvProgressInterval := cfg.VoiceEnvProgressInterval
	if voiceEnvProgressInterval <= 0 {
		voiceEnvProgressInterval = defaultVoiceEnvProgressInterval
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())

	return &Manager{
		baseDir:                  filepath.Clean(baseDir),
		runtimeDir:               filepath.Clean(cfg.RuntimeDir),
		dshHome:                  filepath.Clean(dshHome),
		defaultModelsDir:         filepath.Clean(cfg.DefaultModelsDir),
		modelCatalog:             modelCat,
		runtimeCatalog:           runtimeCat,
		store:                    st,
		client:                   client,
		lookupSystemProxy:        lookupSysProxy,
		diskFreeGB:               cfg.DiskFreeGB,
		runner:                   runner,
		beforeNodeUpgrade:        cfg.BeforeNodeUpgrade,
		beforeDSHRepair:          cfg.BeforeDSHRepair,
		beforeVoiceEnvRepair:     cfg.BeforeVoiceEnvRepair,
		detectPrimaryGPU:         cfg.DetectPrimaryGPU,
		beforeModelDelete:        cfg.BeforeModelDelete,
		afterModelDelete:         cfg.AfterModelDelete,
		afterModelsDirChange:     cfg.AfterModelsDirChange,
		checkDSHProfileReady:     cfg.CheckDSHProfileReady,
		afterDSHBootstrap:        cfg.AfterDSHBootstrap,
		onRuntimeChanged:         cfg.OnRuntimeChanged,
		onModelChanged:           cfg.OnModelChanged,
		voiceEnvProgressInterval: voiceEnvProgressInterval,
		logger:                   logger,
		baseCtx:                  baseCtx,
		baseCancel:               baseCancel,
		bootstrap:                newBootstrapState(),
		downloads:                newDownloadRegistry(maxConcurrentDownloads),
		localTTS:                 newLocalTTSCache(localTTSCacheTTL),
	}
}

func (m *Manager) Shutdown() {
	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		m.wg.Wait()
		return
	}
	m.shuttingDown = true
	m.downloads.MarkShuttingDown()
	m.baseCancel()
	m.mu.Unlock()

	m.wg.Wait()
}

func (m *Manager) RuntimeDir() string {
	abs, err := filepath.Abs(m.runtimeDir)
	if err != nil {
		return m.runtimeDir
	}
	return abs
}

func (m *Manager) DSHHome() string {
	abs, err := filepath.Abs(m.dshHome)
	if err != nil {
		return m.dshHome
	}
	return abs
}

func (m *Manager) GetModelsDir(ctx context.Context) (string, error) {
	val, ok, err := m.store.GetSetting(ctx, settingKeyModelsDir)
	if err != nil {
		return "", err
	}
	target := m.defaultModelsDir
	if ok && strings.TrimSpace(val) != "" {
		target = val
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(m.baseDir, target)
	}
	return filepath.Abs(filepath.Clean(target))
}

func (m *Manager) SetModelsDir(ctx context.Context, rawPath string) (string, error) {
	// Exclusive dirMu prevents TOCTOU races with concurrent StartDownload(KindModel) or DeleteModel.
	m.dirMu.Lock()
	if m.downloads.HasActiveKind(KindModel) {
		m.dirMu.Unlock()
		return "", ErrDownloadsInFlight
	}
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" || strings.ContainsRune(trimmed, '\x00') {
		m.dirMu.Unlock()
		return "", fmt.Errorf("%w: path is empty or contains null byte", ErrInvalidModelsDir)
	}
	resolved := filepath.Clean(trimmed)
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(m.baseDir, resolved)
	}
	absPath, err := filepath.Abs(resolved)
	if err != nil {
		m.dirMu.Unlock()
		return "", fmt.Errorf("%w: %w", ErrInvalidModelsDir, err)
	}

	if err := os.MkdirAll(absPath, 0o755); err != nil {
		m.dirMu.Unlock()
		return "", fmt.Errorf("%w: cannot create directory: %w", ErrInvalidModelsDir, err)
	}
	if err := verifyDirWritable(absPath); err != nil {
		m.dirMu.Unlock()
		return "", fmt.Errorf("%w: directory is not writable: %w", ErrInvalidModelsDir, err)
	}
	if m.diskFreeGB != nil {
		if free := m.diskFreeGB(absPath); free != nil && *free < minModelsDirFreeGB {
			m.dirMu.Unlock()
			return "", fmt.Errorf("%w: insufficient disk space (%.1f GB free, requires >= %.1f GB)", ErrInvalidModelsDir, *free, minModelsDirFreeGB)
		}
	}

	if err := m.store.SetSetting(ctx, settingKeyModelsDir, absPath); err != nil {
		m.dirMu.Unlock()
		return "", err
	}
	if err := m.scanExistingModels(ctx, absPath); err != nil {
		m.logger.Warn("scan models after dir switch failed", "dir", absPath, "error", err)
	}
	m.localTTS.Invalidate()
	cb := m.afterModelsDirChange
	m.dirMu.Unlock()

	if cb != nil {
		cb(absPath)
	}
	return absPath, nil
}

func verifyDirWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".muxiaokui-write-probe-*")
	if err != nil {
		return err
	}
	name := f.Name()
	if closeErr := f.Close(); closeErr != nil {
		_ = os.Remove(name)
		return closeErr
	}
	return os.Remove(name)
}

func (m *Manager) findCatalogItem(kind ItemKind, id string) (CatalogItem, bool) {
	list := m.modelCatalog
	if kind == KindRuntime {
		list = m.runtimeCatalog
	}
	for _, item := range list {
		if item.ID == id {
			return item, true
		}
	}
	return CatalogItem{}, false
}
