package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"muxiaokui-companion/internal/buildinfo"
	"muxiaokui-companion/internal/bundle"
	"muxiaokui-companion/internal/diaglog"
	"muxiaokui-companion/internal/engine"
	"muxiaokui-companion/internal/envcheck"
	"muxiaokui-companion/internal/lifecycle"
	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/minigame"
	"muxiaokui-companion/internal/modelmgr"
	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/petassets"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/dsh"
	"muxiaokui-companion/internal/provider/localllm"
	"muxiaokui-companion/internal/provider/stt"
	"muxiaokui-companion/internal/provider/tts"
	"muxiaokui-companion/internal/provider/voice"
	"muxiaokui-companion/internal/sensory"
	"muxiaokui-companion/internal/store"
	"muxiaokui-companion/internal/transport"
)

const defaultServerAddr = "127.0.0.1:18080"

const (
	// leaseIdleGrace absorbs close-then-reopen of a desktop frontend before the shared backend exits.
	leaseIdleGrace = 8 * time.Second
	// leaseFirstAttachWait bounds how long a freshly spawned backend waits for its first frontend.
	leaseFirstAttachWait = 30 * time.Second
)

func main() {
	showVersion := flag.Bool("version", false, "print build version information and exit")
	genUpdateKey := flag.Bool("gen-update-key", false, "generate an Ed25519 keypair for release manifest signing and exit")
	signManifest := flag.String("sign-manifest", "", "sign a release latest.json with MUXIAOKUI_UPDATE_PRIVKEY and exit")
	applyUpdatePlan := flag.String("apply-update", "", "apply a staged update plan JSON, run health check with rollback, and exit")
	standalone := flag.Bool("standalone", false, "run HTTP server directly without delegating to the desktop pet launcher")
	exportSeedPath := flag.String("export-seed", "", "export a clean default character seed zip (zero chat history or credentials) and exit")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if handled, code := dispatchUpdateCLIMode(*showVersion, *genUpdateKey, *signManifest, *applyUpdatePlan, logger); handled {
		if code != 0 {
			os.Exit(code)
		}
		return
	}
	if err := run(logger, *standalone, strings.TrimSpace(*exportSeedPath)); err != nil {
		logger.Error("server terminated with error", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, standalone bool, exportSeedPath string) error {
	leaseMode := os.Getenv(lifecycle.EnvLeaseMode) == "1"
	standaloneMode := standalone || os.Getenv("MUXIAOKUI_STANDALONE") == "1"

	// Foolproof protection: if an end user double-clicks muxiaokui-server.exe directly in a release bundle
	// (neither spawned by desktop/studio in lease mode nor explicitly invoked with --standalone / --export-seed),
	// transparently launch the sibling/parent desktop pet executable and exit cleanly.
	if exportSeedPath == "" && !leaseMode && !standaloneMode {
		if desktopExe := findSiblingDesktopLauncher(); desktopExe != "" {
			if err := launchDesktopLauncher(desktopExe); err != nil {
				logger.Warn("failed to delegate direct server click to desktop launcher", "exe", desktopExe, "error", err)
			} else {
				logger.Info("delegated direct server invocation to desktop launcher", "exe", desktopExe)
				return nil
			}
		}
	}

	baseDir := resolveProjectBaseDir()
	if err := loadDotEnvIfPresent(filepath.Join(baseDir, ".env")); err != nil {
		logger.Warn("failed to read .env file", "error", err)
	}

	// Desktop frontends share one backend whose lifetime is governed by frontend leases. Bind first so
	// every child process spawned below (DSH, voice sidecar, llama-server) dies with this process.
	if leaseMode {
		if bindErr := lifecycle.BindChildProcessesToSelf(); bindErr != nil {
			logger.Warn("child process job binding unavailable", "error", bindErr)
		}
	}

	addr := envOrDefault("SERVER_ADDR", defaultServerAddr)
	dataDir := resolveDir(baseDir, envOrDefault("DATA_DIR", "./data"))
	runtimeDir := resolveDir(baseDir, envOrDefault("RUNTIME_DIR", "./.runtime"))
	dshHome := resolveDir(baseDir, envOrDefault("DSH_HOME", "./.dsh-home"))
	modelsDir := resolveDir(baseDir, envOrDefault("MODELS_DIR", "./models"))
	packsDir := resolveDir(baseDir, envOrDefault("PACKS_DIR", "./packs"))
	live2dDir := resolveDir(baseDir, envOrDefault("LIVE2D_DIR", "./live2d"))
	petAssetsDir := resolveDir(baseDir, envOrDefault("PET_ASSETS_DIR", "./pet-assets"))
	minigamesDir := resolveDir(baseDir, envOrDefault("MINIGAMES_DIR", "./minigames"))
	playerDistDir := resolvePlayerDistDir(baseDir, os.Getenv("PLAYER_DIST_DIR"))
	enableStudio, err := strconv.ParseBool(envOrDefault("ENABLE_STUDIO", "true"))
	if err != nil {
		return fmt.Errorf("invalid ENABLE_STUDIO value: %w", err)
	}
	studioDistDir := ""
	if enableStudio {
		studioDistDir = resolveStudioDistDir(baseDir, os.Getenv("STUDIO_DIST_DIR"))
	}

	st, err := store.Open(filepath.Join(dataDir, "app.db"))
	if err != nil {
		return fmt.Errorf("open sqlite store: %w", err)
	}
	defer func() {
		if closeErr := st.Close(); closeErr != nil {
			logger.Error("failed to close sqlite store", "error", closeErr)
		}
	}()

	diagSvc := diaglog.NewService(filepath.Join(runtimeDir, "logs"))
	defer func() {
		if closeErr := diagSvc.Close(); closeErr != nil {
			logger.Warn("failed to close diagnostics log service", "error", closeErr)
		}
	}()

	localLLMSup := localllm.NewSupervisor(localllm.SupervisorConfig{
		RuntimeDir: runtimeDir,
	}, logger.With("module", "localllm"))

	petSyncHub := transport.NewPetSyncHub()
	publishCompanionState := func() {
		petSyncHub.Publish(protocol.PetSyncEvent{
			Type:        "companion_state_changed",
			TimestampMS: time.Now().UnixMilli(),
		})
	}

	var mgr *modelmgr.Manager
	allowedVoiceRoots := func() []string {
		roots := []string{packsDir, modelsDir}
		if mgr != nil {
			if cur, err := mgr.GetModelsDir(context.Background()); err == nil && cur != "" {
				roots = append(roots, cur)
			}
		}
		return roots
	}
	voiceTTSSidecar := voice.NewSidecarSupervisor(voice.Config{
		BaseDir:              baseDir,
		RuntimeDir:           runtimeDir,
		Role:                 "tts",
		LogWriter:            diagSvc.VoiceSidecarWriter(),
		AllowedRootsProvider: allowedVoiceRoots,
	}, logger.With("module", "voice-tts-sidecar"))
	voiceTTSSidecar.SetOnStateChange(publishCompanionState)

	voiceCPUSidecar := voice.NewSidecarSupervisor(voice.Config{
		BaseDir:              baseDir,
		RuntimeDir:           runtimeDir,
		Role:                 "cpu",
		LogWriter:            diagSvc.VoiceSidecarWriter(),
		AllowedRootsProvider: allowedVoiceRoots,
	}, logger.With("module", "voice-cpu-sidecar"))
	voiceCPUSidecar.SetOnStateChange(publishCompanionState)

	dshSupervisor := dsh.NewSupervisor(dsh.SupervisorConfig{
		RuntimeDir:  runtimeDir,
		DSHHome:     dshHome,
		WorkDir:     filepath.Join(dshHome, "workspace"),
		EnableWebUI: enableStudio,
	}, logger.With("module", "dsh"))

	chatSvc := engine.NewChatService(
		engine.SupervisorAdapter{Supervisor: dshSupervisor},
		st,
		logger.With("module", "chat"),
	)
	chatSvc.SetOnStateChange(publishCompanionState)
	dshSupervisor.SetCallbacks(
		func(readyCtx context.Context, _ *dsh.Client) { chatSvc.OnDSHReady(readyCtx) },
		func(state, errMsg string) { chatSvc.OnDSHStateChange(state, errMsg) },
	)

	var (
		voiceTTSCoord *sensory.VoiceLifecycleCoordinator
		voiceSTTCoord *sensory.VoiceLifecycleCoordinator
	)
	detector := envcheck.NewDetector(runtimeDir, dshHome, nil, envcheck.WithBaseDir(baseDir))
	mgr = buildModelManager(modelManagerDeps{
		baseDir:               baseDir,
		runtimeDir:            runtimeDir,
		dshHome:               dshHome,
		modelsDir:             modelsDir,
		store:                 st,
		logger:                logger,
		detector:              detector,
		petSyncHub:            petSyncHub,
		publishCompanionState: publishCompanionState,
		chatSvc:               chatSvc,
		dshSupervisor:         dshSupervisor,
		localLLMSup:           localLLMSup,
		voiceTTSSidecar:       voiceTTSSidecar,
		voiceCPUSidecar:       voiceCPUSidecar,
		voiceCoords: func() (*sensory.VoiceLifecycleCoordinator, *sensory.VoiceLifecycleCoordinator) {
			return voiceTTSCoord, voiceSTTCoord
		},
	})
	chatSvc.SetLocalLLM(localLLMSup, mgr)
	localLLMSup.SetOnState(chatSvc.OnLocalLLMStateChange)

	packLoader := pack.NewLoader(packsDir, st)
	packLoader.SetRuntimeDir(runtimeDir)
	live2dMgr := live2d.NewManager(live2dDir, st)
	petAssetsMgr := petassets.NewManager(petAssetsDir)
	petAssetsMgr.SetSettingsStore(st)
	minigameMgr := minigame.NewManager(minigamesDir, st)
	bundleSvc := bundle.NewService(live2dMgr, petAssetsMgr, packLoader, minigameMgr, chatSvc, dshSupervisor.Profile(), st, logger.With("module", "bundle"))

	if exportSeedPath != "" {
		manifest, err := bundleSvc.ExportFactorySeed(context.Background(), exportSeedPath, protocol.DSHDefaultPersonaName, dsh.DefaultMuXiaokuiPersonaMD)
		if err != nil {
			return fmt.Errorf("export factory seed: %w", err)
		}
		logger.Info("exported clean factory seed bundle", "path", exportSeedPath, "includes", strings.Join(manifest.Includes, ","))
		return nil
	}

	defaultsDir := resolveDir(baseDir, envOrDefault("DEFAULTS_DIR", "./defaults"))
	if _, seedErr := bundleSvc.EnsureFactorySeedApplied(context.Background(), filepath.Join(defaultsDir, "default-bundle.zip")); seedErr != nil {
		logger.Warn("apply factory seed bundle failed", "error", seedErr)
	}

	sensorySvc := sensory.NewService(st, mgr, nil, logger.With("module", "sensory"))
	sensorySvc.SetVoiceRuntime(
		packLoader,
		stt.NewLocalProvider(voiceCPUSidecar),
		stt.NewOpenAIProvider(nil),
		tts.NewLocalProvider(voiceTTSSidecar),
		tts.NewOpenAIProvider(nil),
	)
	sensorySvc.SetTurnRuntime(runtimeDir, voiceCPUSidecar)
	sensorySvc.SetSplitVoiceRuntimes(voiceTTSSidecar, voiceCPUSidecar)
	sensorySvc.SetFeatureStateProvider(func() protocol.CompanionFeatures {
		return chatSvc.GetCompanionFeatures(context.Background())
	})
	sensorySvc.SetOnStateChange(publishCompanionState)
	voiceTTSSidecar.SetAllowLiveStart(func() error {
		if !chatSvc.GetCompanionFeatures(context.Background()).VoiceSpeakEnabled || !sensorySvc.IsSlotLocalCached("tts") {
			return sensory.ErrVoiceFeatureDisabled
		}
		return nil
	})
	voiceCPUSidecar.SetAllowLiveStart(func() error {
		if !chatSvc.GetCompanionFeatures(context.Background()).VoiceCallEnabled || !sensorySvc.IsSlotLocalCached("stt") {
			return sensory.ErrVoiceFeatureDisabled
		}
		return nil
	})
	voicePipeline := engine.NewVoicePipeline(sensorySvc, logger.With("module", "voice"))
	chatSvc.SetVoiceInterrupter(voicePipeline)

	defer func() {
		// Single idempotent shutdown path in strict reverse dependency order:
		// DSH Supervisor -> ChatService -> VoicePipeline -> LocalLLM -> VoiceSidecars -> ModelMgr -> SQLite (outer defer).
		dshSupervisor.Shutdown()
		chatSvc.Shutdown()
		voicePipeline.Shutdown()
		localLLMSup.Shutdown()
		voiceTTSSidecar.Shutdown()
		voiceCPUSidecar.Shutdown()
		mgr.Shutdown()
	}()

	// Respect persisted progressive-enhancement toggles: pure desktop-pet default starts zero heavy engines.
	initialFeatures := chatSvc.GetCompanionFeatures(context.Background())
	if initialFeatures.AIChatEnabled && dshSupervisor.Profile().IsReady() {
		if startErr := dshSupervisor.StartAsync(); startErr != nil {
			logger.Info("dsh silent auto-start deferred until runtime upgrade", "reason", startErr.Error())
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	warmupCtx, warmupCancel := context.WithCancel(ctx)
	voiceTTSCoord, voiceSTTCoord = buildVoiceCoordinators(
		initialFeatures, chatSvc, sensorySvc, mgr, publishCompanionState, logger,
	)
	var envWarmupWG sync.WaitGroup
	defer func() {
		warmupCancel()
		voiceTTSCoord.Wait()
		voiceSTTCoord.Wait()
		envWarmupWG.Wait()
	}()
	voiceTTSCoord.Start(warmupCtx)
	voiceSTTCoord.Start(warmupCtx)
	sensorySvc.SetSplitLifecyclePhaseProviders(voiceTTSCoord.Phase, voiceSTTCoord.Phase)
	mgr.EnsureRuntimeForFeatures(initialFeatures)
	sensorySvc.SetOnConfigChange(func(slot, _ string) {
		if slot == "tts" {
			voiceTTSCoord.Notify()
		} else if slot == "stt" {
			voiceSTTCoord.Notify()
		}
		mgr.EnsureRuntimeForFeatures(chatSvc.GetCompanionFeatures(context.Background()))
	})
	chatSvc.SetVoiceStatusProvider(sensorySvc.VoiceRuntimeStatus)
	chatSvc.SetSplitVoiceTransitionMarkers(
		func(enabled bool) {
			if !enabled || sensorySvc.IsSlotLocalCached("tts") {
				voiceTTSCoord.MarkTransition(enabled)
			}
		},
		func(enabled bool) {
			if !enabled || sensorySvc.IsSlotLocalCached("stt") {
				voiceSTTCoord.MarkTransition(enabled)
			}
		},
	)
	chatSvc.SetOnFeaturesChange(func(f protocol.CompanionFeatures) {
		mgr.EnsureRuntimeForFeatures(f)
		if !mgr.VoiceEnvInstalling("tts") {
			voiceTTSCoord.Notify()
		}
		if !mgr.VoiceEnvInstalling("stt") {
			voiceSTTCoord.Notify()
		}
	})

	var leases *lifecycle.LeaseTracker
	var leaseHandler http.Handler
	if leaseMode {
		leases = lifecycle.NewLeaseTracker(lifecycle.GraceFromEnv(leaseIdleGrace), leaseFirstAttachWait, func() {
			logger.Info("no desktop frontend attached, initiating graceful server shutdown")
			stop()
		})
		defer leases.Stop()
		leases.SetOnAttach(func() {
			voiceTTSCoord.Notify()
			voiceSTTCoord.Notify()
		})
		leaseHandler = leases
	}

	metricsCollector := buildMetricsCollector(
		detector, mgr, modelsDir, dshSupervisor, localLLMSup, voiceTTSSidecar, voiceCPUSidecar,
	)
	defer metricsCollector.Close()

	currentBuild := buildinfo.Current()
	updaterSvc := buildUpdaterService(
		baseDir, runtimeDir, dataDir,
		envOrDefault("MUXIAOKUI_UPDATE_MANIFEST_URL", currentBuild.UpdatePrimaryURL),
		envOrDefault("MUXIAOKUI_UPDATE_FALLBACK_URL", currentBuild.UpdateFallbackURL),
		envOrDefault("MUXIAOKUI_UPDATE_PUBKEY", currentBuild.UpdatePubKey),
		st, petSyncHub, stop, logger,
	)
	defer updaterSvc.Shutdown()

	handler := transport.NewMux(transport.RouterConfig{
		Logger:        logger.With("module", "transport"),
		EnableStudio:  enableStudio,
		PlayerDistDir: playerDistDir,
		StudioDistDir: studioDistDir,
		Env:           detector,
		Metrics:       metricsCollector,
		DiagLog:       diagSvc,
		Models:        mgr,
		Sensory:       sensorySvc,
		Chat:          chatSvc,
		Voice:         voicePipeline,
		Packs:         packLoader,
		Live2D:        live2dMgr,
		PetAssets:     petAssetsMgr,
		Minigames:     minigameMgr,
		Bundle:        bundleSvc,
		Updater:       updaterSvc,
		PetSync:       petSyncHub,
		Lease:         leaseHandler,
	})

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("tcp listen failed on %s: %w", addr, err)
	}
	lnOwned := true
	defer func() {
		if lnOwned {
			_ = ln.Close()
		}
	}()
	actualAddr := ln.Addr().String()
	readyURL := "http://" + actualAddr

	srv := &http.Server{
		Addr:              actualAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	registrationPath := filepath.Join(runtimeDir, lifecycle.RegistrationFileName)
	if leaseMode {
		reg := lifecycle.Registration{URL: readyURL, PID: os.Getpid(), EnableStudio: enableStudio}
		if regErr := lifecycle.WriteRegistration(registrationPath, reg); regErr != nil {
			return fmt.Errorf("publish server registration: %w", regErr)
		}
	}

	lnOwned = false
	serverErrCh := make(chan error, 1)
	info := buildinfo.Current()
	go func() {
		logger.Info("server starting", "version", info.Version, "commit", info.Commit, "addr", actualAddr, "readyUrl", readyURL, "enableStudio", enableStudio, "runtimeDir", runtimeDir, "leaseMode", leaseMode)
		if listenErr := srv.Serve(ln); listenErr != nil && !errors.Is(listenErr, http.ErrServerClosed) {
			serverErrCh <- listenErr
		}
		close(serverErrCh)
	}()

	// On-demand background warmup: only preheat local voice sidecar / hardware cache when user opted into AI or voice features.
	updaterSvc.StartAutoCheck(warmupCtx)
	if initialFeatures.VoiceSpeakEnabled {
		voiceTTSCoord.Notify()
	}
	if initialFeatures.VoiceCallEnabled {
		voiceSTTCoord.Notify()
	}
	if initialFeatures.AIChatEnabled || initialFeatures.VoiceSpeakEnabled || initialFeatures.VoiceCallEnabled {
		envWarmupWG.Add(1)
		go func() {
			defer envWarmupWG.Done()
			timer := time.NewTimer(startupWarmupDebounce)
			defer timer.Stop()
			select {
			case <-warmupCtx.Done():
				return
			case <-timer.C:
			}
			eCtx, cancel := context.WithTimeout(warmupCtx, 30*time.Second)
			defer cancel()
			_, _ = detector.Detect(eCtx, modelsDir, false)
		}()
	}

	var runErr error
	select {
	case <-ctx.Done():
	case listenErr := <-serverErrCh:
		runErr = fmt.Errorf("http listen failed: %w", listenErr)
	}

	warmupCancel()
	petSyncHub.Close()

	// Withdraw the registration first so a new frontend never attaches to a server that is going away,
	// then release held leases so HTTP shutdown is not blocked by long-lived lease connections.
	if leaseMode {
		lifecycle.RemoveRegistration(registrationPath, os.Getpid())
		leases.Stop()
	}

	// Strict shutdown order: stop accepting HTTP requests and drain background warmups first, then drain DSH/Chat/Voice via defer.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if shutdownErr := srv.Shutdown(shutdownCtx); shutdownErr != nil {
		if runErr == nil {
			runErr = fmt.Errorf("graceful http shutdown failed: %w", shutdownErr)
		}
	}
	voiceTTSCoord.Wait()
	voiceSTTCoord.Wait()
	envWarmupWG.Wait()
	logger.Info("server stopped")
	return runErr
}
