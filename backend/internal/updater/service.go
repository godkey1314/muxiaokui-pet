package updater

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/buildinfo"
	"muxiaokui-companion/internal/protocol"
)

const (
	downloadHTTPTimeout   = 10 * time.Minute
	perSourceCheckTimeout = 8 * time.Second
	shutdownGraceDelay    = 300 * time.Millisecond
)

// Config configures updater.Service via explicit dependency injection.
type Config struct {
	BaseDir             string
	RuntimeDir          string
	DataDir             string
	DefaultManifestURL  string
	FallbackManifestURL string
	PublicKeyBase64     string
	AutoCheckDelay      time.Duration
	AutoCheckInterval   time.Duration
	CurrentInfo         *buildinfo.Info
	Settings            SettingsStore
	BackupDB            func(ctx context.Context, dstPath string) error
	RequestShutdown     func()
	OnStatusChange      func()
	HTTPClient          *http.Client
	StartUpdater        func(exePath string, args []string, workDir string) error
	Logger              *slog.Logger
}

// Service coordinates exclusive updater state transitions across StateStore, PackageDownloader,
// ApplyLauncher, and autoCheckScheduler.
type Service struct {
	baseDir         string
	pubKeyBase64    string
	currentInfo     buildinfo.Info
	stateStore      *StateStore
	downloader      *PackageDownloader
	launcher        *ApplyLauncher
	autoChecker     *autoCheckScheduler
	requestShutdown func()
	onStatusChange  func()

	mu             sync.Mutex
	opGen          uint64
	state          string
	lastCheckedAt  string
	lastErr        string
	manifest       *protocol.UpdateManifest
	available      *protocol.UpdateAvailableInfo
	selectedPkgs   []protocol.UpdatePackage
	progress       *protocol.UpdateDownloadProgress
	staged         *protocol.UpdateStagedInfo
	stagedPlan     *ApplyPlanSpec
	downloadCancel context.CancelFunc
	shutdownTimer  *time.Timer
	shuttingDown   bool
	wg             sync.WaitGroup
}

func NewService(cfg Config) *Service {
	info := buildinfo.Current()
	if cfg.CurrentInfo != nil {
		info = *cfg.CurrentInfo
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	baseDir := mustAbsClean(cfg.BaseDir)
	runtimeDir := mustAbsClean(cfg.RuntimeDir)
	stateStore := NewStateStore(runtimeDir, cfg.DefaultManifestURL, cfg.FallbackManifestURL, cfg.Settings, logger)
	svc := &Service{
		baseDir:         baseDir,
		pubKeyBase64:    strings.TrimSpace(cfg.PublicKeyBase64),
		currentInfo:     info,
		stateStore:      stateStore,
		downloader:      NewPackageDownloader(cfg.HTTPClient, logger),
		launcher:        NewApplyLauncher(baseDir, runtimeDir, cfg.DataDir, stateStore, cfg.BackupDB, cfg.StartUpdater, logger),
		requestShutdown: cfg.RequestShutdown,
		onStatusChange:  cfg.OnStatusChange,
		state:           protocol.UpdateStateIdle,
	}
	svc.autoChecker = newAutoCheckScheduler(cfg.AutoCheckDelay, cfg.AutoCheckInterval, stateStore, svc.isIdle, func(ctx context.Context) error {
		_, err := svc.check(ctx, "", true)
		return err
	}, logger)
	return svc
}

// StartAutoCheck starts background silent update checks respecting the user's autoCheck preference.
func (s *Service) StartAutoCheck(ctx context.Context) { s.autoChecker.Start(ctx) }

// TempUploadDir returns the runtime-scoped directory for staging uploaded offline patches.
func (s *Service) TempUploadDir() string { return s.stateStore.TempUploadDir() }

// Shutdown cancels any in-flight download, auto-check loop, or pending shutdown timer and waits for workers.
func (s *Service) Shutdown() {
	s.mu.Lock()
	s.shuttingDown = true
	cancel := s.downloadCancel
	timer := s.shutdownTimer
	s.shutdownTimer = nil
	s.mu.Unlock()
	if timer != nil {
		timer.Stop()
	}
	if cancel != nil {
		cancel()
	}
	s.autoChecker.Stop()
	s.wg.Wait()
}

// Status returns a consistent snapshot of the updater state, config, staged plan, and last outcome.
func (s *Service) Status(ctx context.Context) protocol.UpdateStatus {
	cfg := s.stateStore.LoadConfig(ctx)
	urls, _ := s.stateStore.ResolveManifestURLs(ctx, "")
	hasSource := len(urls) > 0
	lastRes := s.stateStore.LoadLastResult()
	effectiveVer := s.stateStore.EffectiveCurrentVersion(s.currentInfo.Version)

	s.mu.Lock()
	defer s.mu.Unlock()

	out := protocol.UpdateStatus{
		CurrentVersion:  effectiveVer,
		BinaryVersion:   s.currentInfo.Version,
		CurrentCommit:   s.currentInfo.Commit,
		CurrentChannel:  s.currentInfo.Channel,
		State:           s.state,
		Config:          cfg,
		HasUpdateSource: hasSource,
		HasUpdate:       s.available != nil,
		LastCheckedAt:  s.lastCheckedAt,
		LastResult:     lastRes,
		Error:          s.lastErr,
	}
	if s.available != nil {
		cp := *s.available
		cp.RequiredPackageIDs = append([]string(nil), s.available.RequiredPackageIDs...)
		out.Available = &cp
	}
	if s.progress != nil {
		cp := *s.progress
		out.Progress = &cp
	}
	if s.staged != nil {
		cp := *s.staged
		cp.Components = append([]string(nil), s.staged.Components...)
		out.Staged = &cp
	}
	return out
}

// SaveConfig validates and persists a full update config payload.
func (s *Service) SaveConfig(ctx context.Context, cfg protocol.UpdateConfig) (protocol.UpdateConfig, error) {
	return s.PatchConfig(ctx, protocol.UpdateConfigPatch{ManifestURL: &cfg.ManifestURL, Channel: &cfg.Channel, AutoCheck: &cfg.AutoCheck})
}

// PatchConfig validates and persists only the explicitly provided update config fields.
func (s *Service) PatchConfig(ctx context.Context, patch protocol.UpdateConfigPatch) (protocol.UpdateConfig, error) {
	saved, err := s.stateStore.PatchConfig(ctx, patch)
	if err != nil {
		return protocol.UpdateConfig{}, err
	}
	s.notifyStatusChange()
	return saved, nil
}

// Check fetches and validates latest.json (and latest.json.sig when a public key is configured),
// then computes the incremental packages required relative to the effective installed version.
func (s *Service) Check(ctx context.Context, overrideManifestURL string) (protocol.UpdateStatus, error) {
	return s.check(ctx, overrideManifestURL, false)
}

func (s *Service) check(ctx context.Context, overrideManifestURL string, silent bool) (protocol.UpdateStatus, error) {
	urls, err := s.stateStore.ResolveManifestURLs(ctx, overrideManifestURL)
	if err != nil {
		return s.Status(ctx), err
	}
	if len(urls) == 0 {
		return s.Status(ctx), fmt.Errorf("%w: 当前版本未内置在线更新源，可导入本地更新包升级", ErrInvalidConfig)
	}

	gen, ok := s.beginExclusiveState(protocol.UpdateStateChecking)
	if !ok {
		return s.Status(ctx), ErrBusy
	}

	manifest, sigVerified, err := s.downloader.FetchAndVerifyManifestFromSources(ctx, urls, s.pubKeyBase64, perSourceCheckTimeout)
	if err != nil {
		s.finishFailure(ctx, gen, silent, "检查更新失败", err)
		return s.Status(ctx), err
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	installed := s.stateStore.LoadInstalledState()
	effectiveVer := s.stateStore.EffectiveCurrentVersion(s.currentInfo.Version)
	avail, selected := EvaluateAvailableUpdate(manifest, installed, s.currentInfo.Version, effectiveVer, s.baseDir, sigVerified)

	s.mu.Lock()
	if s.opGen == gen && !s.shuttingDown {
		s.lastCheckedAt = nowStr
		s.manifest = &manifest
		s.available = avail
		s.selectedPkgs = selected
		s.lastErr = ""
		if s.staged != nil && (avail == nil || s.staged.TargetVersion == manifest.Version) {
			s.state = protocol.UpdateStateStaged
		} else if avail != nil {
			s.state = protocol.UpdateStateAvailable
		} else {
			s.state = protocol.UpdateStateIdle
		}
	}
	s.mu.Unlock()
	s.notifyStatusChange()
	return s.Status(ctx), nil
}

func (s *Service) isIdle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.shuttingDown && s.state == protocol.UpdateStateIdle
}

// StartDownload launches asynchronous resumable download, SHA-256 verification, and allowlisted staging.
// Fails closed unless the discovered manifest passed Ed25519 signature verification.
func (s *Service) StartDownload() error {
	manifest, avail, pkgs, gen, dlCtx, cancel, err := s.beginDownloadLocked()
	if err != nil {
		return err
	}
	s.notifyStatusChange()
	go func() {
		defer s.wg.Done()
		defer cancel()
		s.runOnlineDownload(dlCtx, gen, manifest, avail, pkgs)
	}()
	return nil
}

func (s *Service) beginDownloadLocked() (protocol.UpdateManifest, protocol.UpdateAvailableInfo, []protocol.UpdatePackage, uint64, context.Context, context.CancelFunc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shuttingDown || isBusyState(s.state) {
		return protocol.UpdateManifest{}, protocol.UpdateAvailableInfo{}, nil, 0, nil, nil, ErrBusy
	}
	if s.manifest == nil || s.available == nil || len(s.selectedPkgs) == 0 {
		return protocol.UpdateManifest{}, protocol.UpdateAvailableInfo{}, nil, 0, nil, nil, fmt.Errorf("%w: 请先检查并发现可安装的新版本", ErrCheckFailed)
	}
	if s.available.RequiresManualReinst {
		return protocol.UpdateManifest{}, protocol.UpdateAvailableInfo{}, nil, 0, nil, nil, fmt.Errorf("%w: %s", ErrInvalidManifest, s.available.IncompatibleReason)
	}
	if !s.available.SignatureVerified || !s.available.CanAutoDownload {
		return protocol.UpdateManifest{}, protocol.UpdateAvailableInfo{}, nil, 0, nil, nil, fmt.Errorf("%w: 当前构建未完成发布数字签名校验，禁止自动下载，请通过官方页面下载本地更新包手动导入", ErrInvalidSignature)
	}
	pkgs := append([]protocol.UpdatePackage(nil), s.selectedPkgs...)
	var totalBytes int64
	for _, p := range pkgs {
		totalBytes += p.SizeBytes
	}
	s.opGen++
	dlCtx, cancel := context.WithTimeout(context.Background(), downloadHTTPTimeout)
	s.downloadCancel, s.state, s.lastErr = cancel, protocol.UpdateStateDownloading, ""
	s.progress = &protocol.UpdateDownloadProgress{TotalFiles: len(pkgs), TotalBytes: totalBytes, Detail: "正在准备下载更新包..."}
	s.wg.Add(1)
	return *s.manifest, *s.available, pkgs, s.opGen, dlCtx, cancel, nil
}

// CancelDownload aborts an active online download.
// Invoking cancel under s.mu linearizes cancellation against commitStaged so a cancelled download
// can never race past extraction and commit as UpdateStateStaged.
func (s *Service) CancelDownload() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != protocol.UpdateStateDownloading || s.downloadCancel == nil {
		return false
	}
	s.downloadCancel()
	return true
}

// StageLocalPatch validates and unpacks a user-provided .zip or .mkupdate patch archive into staging.
func (s *Service) StageLocalPatch(ctx context.Context, archivePath string) (protocol.UpdateStatus, error) {
	if err := ctx.Err(); err != nil {
		return s.Status(ctx), err
	}
	gen, ok := s.beginExclusiveState(protocol.UpdateStateStaging)
	if !ok {
		return s.Status(ctx), ErrBusy
	}

	fromVer := s.stateStore.EffectiveCurrentVersion(s.currentInfo.Version)
	stageDir, info, plan, err := s.launcher.StageLocalArchive(archivePath, fromVer)
	if err != nil {
		s.finishFailure(ctx, gen, false, "本地更新包校验未通过", err)
		return s.Status(ctx), err
	}
	s.commitStaged(ctx, gen, stageDir, info, plan)
	return s.Status(ctx), nil
}

// Apply backs up SQLite via VACUUM INTO, spawns the detached updater helper, and schedules shutdown.
func (s *Service) Apply(ctx context.Context, req protocol.UpdateApplyRequest) (protocol.UpdateStatus, error) {
	mode, err := ValidateRelaunchMode(req.RelaunchMode)
	if err != nil {
		return s.Status(ctx), err
	}

	s.mu.Lock()
	if s.shuttingDown || isBusyState(s.state) {
		s.mu.Unlock()
		return s.Status(ctx), ErrBusy
	}
	if s.staged == nil || s.stagedPlan == nil {
		s.mu.Unlock()
		return s.Status(ctx), ErrNotStaged
	}
	s.opGen++
	gen := s.opGen
	plan := *s.stagedPlan
	plan.Components = append([]string(nil), s.stagedPlan.Components...)
	s.state = protocol.UpdateStateApplying
	s.lastErr = ""
	s.mu.Unlock()
	s.notifyStatusChange()

	fromVer := s.stateStore.EffectiveCurrentVersion(s.currentInfo.Version)
	if err := s.launcher.Launch(ctx, plan, fromVer, mode); err != nil {
		s.mu.Lock()
		if s.opGen == gen && !s.shuttingDown {
			if s.staged != nil {
				s.state = protocol.UpdateStateStaged
			} else {
				s.state = protocol.UpdateStateError
			}
			s.lastErr = safeErrorSummary(err, "启动原地更新失败")
		}
		s.mu.Unlock()
		s.notifyStatusChange()
		return s.Status(ctx), err
	}

	s.scheduleGracefulShutdown()
	return s.Status(ctx), nil
}

func (s *Service) runOnlineDownload(ctx context.Context, gen uint64, manifest protocol.UpdateManifest, avail protocol.UpdateAvailableInfo, pkgs []protocol.UpdatePackage) {
	defer func() {
		s.mu.Lock()
		if s.opGen == gen {
			s.downloadCancel = nil
		}
		s.mu.Unlock()
	}()

	fromVer := s.stateStore.EffectiveCurrentVersion(s.currentInfo.Version)
	stageDir, info, plan, err := s.launcher.StageOnlinePackages(ctx, s.downloader, manifest.Version, fromVer, avail.VoiceDepsChanged, pkgs, func(p *protocol.UpdateDownloadProgress) {
		s.mu.Lock()
		if s.opGen == gen && !s.shuttingDown && s.state == protocol.UpdateStateDownloading {
			s.progress = p
		}
		s.mu.Unlock()
		s.notifyStatusChange()
	})
	if err != nil {
		s.finishFailure(ctx, gen, false, "下载或校验更新包失败", err)
		return
	}
	if !s.commitStaged(ctx, gen, stageDir, info, plan) && ctx.Err() != nil {
		s.finishFailure(ctx, gen, false, "下载或校验更新包失败", ctx.Err())
	}
}

func (s *Service) scheduleGracefulShutdown() {
	if s.requestShutdown == nil {
		return
	}
	s.mu.Lock()
	if !s.shuttingDown {
		s.shutdownTimer = time.AfterFunc(shutdownGraceDelay, func() {
			s.mu.Lock()
			stop := s.shuttingDown
			s.shutdownTimer = nil
			s.mu.Unlock()
			if !stop {
				s.requestShutdown()
			}
		})
	}
	s.mu.Unlock()
}

func (s *Service) beginExclusiveState(nextState string) (uint64, bool) {
	s.mu.Lock()
	if s.shuttingDown || isBusyState(s.state) {
		s.mu.Unlock()
		return 0, false
	}
	s.opGen++
	gen := s.opGen
	s.state = nextState
	s.lastErr = ""
	s.mu.Unlock()
	s.notifyStatusChange()
	return gen, true
}

func (s *Service) commitStaged(ctx context.Context, gen uint64, newStageDir string, info *protocol.UpdateStagedInfo, plan *ApplyPlanSpec) bool {
	var prevStageDir string
	committed := false
	s.mu.Lock()
	if s.opGen == gen && !s.shuttingDown && (ctx == nil || ctx.Err() == nil) {
		if s.stagedPlan != nil && s.stagedPlan.StagedDir != newStageDir {
			prevStageDir = s.stagedPlan.StagedDir
		}
		s.state, s.progress, s.lastErr, s.downloadCancel = protocol.UpdateStateStaged, nil, "", nil
		s.staged, s.stagedPlan, committed = info, plan, true
	}
	s.mu.Unlock()
	if !committed {
		_ = os.RemoveAll(newStageDir)
		return false
	}
	if prevStageDir != "" {
		_ = os.RemoveAll(prevStageDir)
	}
	s.notifyStatusChange()
	return true
}

func (s *Service) finishFailure(ctx context.Context, gen uint64, silent bool, fallbackMsg string, err error) {
	s.mu.Lock()
	if s.opGen == gen && !s.shuttingDown {
		s.progress = nil
		if silent || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
			s.lastErr = ""
			s.restoreNonBusyStateLocked()
		} else {
			s.state = protocol.UpdateStateError
			s.lastErr = safeErrorSummary(err, fallbackMsg)
		}
	}
	s.mu.Unlock()
	s.notifyStatusChange()
}

func (s *Service) restoreNonBusyStateLocked() {
	switch {
	case s.staged != nil:
		s.state = protocol.UpdateStateStaged
	case s.available != nil:
		s.state = protocol.UpdateStateAvailable
	default:
		s.state = protocol.UpdateStateIdle
	}
}

func (s *Service) notifyStatusChange() {
	if s.onStatusChange != nil {
		s.onStatusChange()
	}
}

func isBusyState(state string) bool {
	switch state {
	case protocol.UpdateStateChecking, protocol.UpdateStateStaging, protocol.UpdateStateDownloading, protocol.UpdateStateApplying:
		return true
	default:
		return false
	}
}
