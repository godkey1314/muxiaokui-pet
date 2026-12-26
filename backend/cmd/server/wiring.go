package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"time"

	"muxiaokui-companion/internal/buildinfo"
	"muxiaokui-companion/internal/engine"
	"muxiaokui-companion/internal/envcheck"
	"muxiaokui-companion/internal/modelmgr"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/dsh"
	"muxiaokui-companion/internal/provider/localllm"
	"muxiaokui-companion/internal/provider/voice"
	"muxiaokui-companion/internal/sensory"
	"muxiaokui-companion/internal/store"
	"muxiaokui-companion/internal/transport"
	"muxiaokui-companion/internal/updater"
)

const startupWarmupDebounce = 400 * time.Millisecond

type modelManagerDeps struct {
	baseDir               string
	runtimeDir            string
	dshHome               string
	modelsDir             string
	store                 *store.Store
	logger                *slog.Logger
	detector              *envcheck.Detector
	petSyncHub            *transport.PetSyncHub
	publishCompanionState func()
	chatSvc               *engine.ChatService
	dshSupervisor         *dsh.Supervisor
	localLLMSup           *localllm.Supervisor
	voiceTTSSidecar       *voice.SidecarSupervisor
	voiceCPUSidecar       *voice.SidecarSupervisor
	voiceCoords           func() (*sensory.VoiceLifecycleCoordinator, *sensory.VoiceLifecycleCoordinator)
}

func buildModelManager(deps modelManagerDeps) *modelmgr.Manager {
	var mgr *modelmgr.Manager
	mgr = modelmgr.NewManager(modelmgr.Config{
		BaseDir:          deps.baseDir,
		RuntimeDir:       deps.runtimeDir,
		DSHHome:          deps.dshHome,
		DefaultModelsDir: deps.modelsDir,
		DiskFreeGB:       envcheck.DiskFreeGB,
		OnRuntimeChanged: func() {
			deps.detector.InvalidateRuntimeCache()
			deps.petSyncHub.Publish(protocol.PetSyncEvent{
				Type:        "runtime_changed",
				TimestampMS: time.Now().UnixMilli(),
			})
			deps.publishCompanionState()
			// Auto-trigger voice warmup once local voice runtimes become ready while switches are already ON.
			// Skip while the matching voice env install chain is still running so a half-built venv is never spawned.
			ttsCoord, sttCoord := deps.voiceCoords()
			f := deps.chatSvc.GetCompanionFeatures(context.Background())
			if f.VoiceSpeakEnabled && ttsCoord != nil && !mgr.VoiceEnvInstalling("tts") {
				ttsCoord.Notify()
			}
			if f.VoiceCallEnabled && sttCoord != nil && !mgr.VoiceEnvInstalling("stt") {
				sttCoord.Notify()
			}
		},
		OnModelChanged: func(slot, _ string) {
			deps.publishCompanionState()
			ttsCoord, sttCoord := deps.voiceCoords()
			f := deps.chatSvc.GetCompanionFeatures(context.Background())
			if slot == "tts" && f.VoiceSpeakEnabled && ttsCoord != nil {
				ttsCoord.Notify()
			} else if slot == "stt" && f.VoiceCallEnabled && sttCoord != nil {
				sttCoord.Notify()
			}
		},
		BeforeNodeUpgrade: func() {
			deps.dshSupervisor.StopProcess()
		},
		BeforeDSHRepair: func() {
			deps.dshSupervisor.StopProcess()
		},
		BeforeVoiceEnvRepair: func() {
			deps.voiceTTSSidecar.Stop()
			deps.voiceCPUSidecar.Stop()
		},
		DetectPrimaryGPU: deps.detector.PrimaryGPU,
		BeforeModelDelete: func(slot, modelID string) {
			// Strict lock hierarchy: dirMu -> chatSvc.mu (non-blocking cancel) / localllm.opMu / voiceSidecar.opMu only
			// (never acquire chatSvc.brainOpMu under dirMu).
			if slot == "tts" {
				deps.voiceTTSSidecar.Stop()
				return
			}
			if slot == "stt" {
				deps.voiceCPUSidecar.Stop()
				return
			}
			deps.chatSvc.CancelLocalActivationForModel(modelID)
			deps.localLLMSup.StopIfModel(modelID)
		},
		AfterModelDelete: func(delCtx context.Context, modelID string) {
			// Invoked strictly after modelmgr releases dirMu.
			opCtx, cancel := context.WithTimeout(delCtx, 5*time.Second)
			defer cancel()
			deps.chatSvc.OnLocalModelDeleted(opCtx, modelID)
		},
		AfterModelsDirChange: func(_ string) {
			// Restart voice sidecars lazily on next call so --allowed-root tracks the new modelsDir.
			deps.voiceTTSSidecar.Stop()
			deps.voiceCPUSidecar.Stop()
		},
		CheckDSHProfileReady: func() bool {
			return deps.dshSupervisor.Profile().IsReady()
		},
		AfterDSHBootstrap: func(ctx context.Context, useMirror bool, report func(percent int, detail string)) error {
			if err := deps.dshSupervisor.Profile().EnsureInitialized(ctx, useMirror, report); err != nil {
				return err
			}
			if deps.chatSvc.GetCompanionFeatures(ctx).AIChatEnabled {
				if report != nil {
					report(96, "正在静默拉起隔离 DSH 大脑服务...")
				}
				if err := deps.dshSupervisor.StartAsync(); err != nil {
					deps.logger.Warn("auto-start dsh after bootstrap deferred", "error", err)
				}
			}
			return nil
		},
	}, deps.store, deps.logger.With("module", "modelmgr"))
	return mgr
}

// buildVoiceCoordinators creates physically isolated voice lifecycle coordinators:
//   - voiceTTSCoord manages GPU Qwen3-TTS (disabling voiceSpeak or switching TTS away from local
//     cancels any in-flight warmup, terminates voiceTTSSidecar, and releases 100% VRAM).
//   - voiceSTTCoord manages pure-CPU SenseVoice + SmartTurn (0 MB VRAM, independent of voiceSpeak).
func buildVoiceCoordinators(
	initialFeatures protocol.CompanionFeatures,
	chatSvc *engine.ChatService,
	sensorySvc *sensory.Service,
	mgr *modelmgr.Manager,
	publishCompanionState func(),
	logger *slog.Logger,
) (*sensory.VoiceLifecycleCoordinator, *sensory.VoiceLifecycleCoordinator) {
	voiceTTSCoord := sensory.NewVoiceLifecycleCoordinator(sensory.VoiceLifecycleConfig{
		Debounce:       startupWarmupDebounce,
		InitialEnabled: initialFeatures.VoiceSpeakEnabled && sensorySvc.IsSlotLocal(context.Background(), "tts"),
		IsEnabled: func() bool {
			return chatSvc.GetCompanionFeatures(context.Background()).VoiceSpeakEnabled &&
				sensorySvc.IsSlotLocal(context.Background(), "tts")
		},
		Warmup: func(wCtx context.Context) {
			if mgr.VoiceEnvInstalling("tts") {
				return
			}
			runCtx, cancel := context.WithTimeout(wCtx, 2*time.Minute)
			defer cancel()
			sensorySvc.WarmupLocalTTS(runCtx)
		},
		Stop:          sensorySvc.StopLocalTTS,
		OnPhaseChange: publishCompanionState,
		Logger:        logger.With("module", "voice-tts-lifecycle"),
	})
	voiceSTTCoord := sensory.NewVoiceLifecycleCoordinator(sensory.VoiceLifecycleConfig{
		Debounce:       startupWarmupDebounce,
		InitialEnabled: initialFeatures.VoiceCallEnabled && sensorySvc.IsSlotLocal(context.Background(), "stt"),
		IsEnabled: func() bool {
			return chatSvc.GetCompanionFeatures(context.Background()).VoiceCallEnabled &&
				sensorySvc.IsSlotLocal(context.Background(), "stt")
		},
		Warmup: func(wCtx context.Context) {
			if mgr.VoiceEnvInstalling("stt") {
				return
			}
			runCtx, cancel := context.WithTimeout(wCtx, 2*time.Minute)
			defer cancel()
			sensorySvc.WarmupLocalSTT(runCtx)
		},
		Stop:          sensorySvc.StopLocalSTT,
		OnPhaseChange: publishCompanionState,
		Logger:        logger.With("module", "voice-stt-lifecycle"),
	})
	return voiceTTSCoord, voiceSTTCoord
}

func buildMetricsCollector(
	detector *envcheck.Detector,
	mgr *modelmgr.Manager,
	defaultModelsDir string,
	dshSupervisor *dsh.Supervisor,
	localLLMSup *localllm.Supervisor,
	voiceTTSSidecar *voice.SidecarSupervisor,
	voiceCPUSidecar *voice.SidecarSupervisor,
) *envcheck.MetricsCollector {
	return envcheck.NewMetricsCollector(
		detector,
		func(mCtx context.Context) string {
			if dir, dErr := mgr.GetModelsDir(mCtx); dErr == nil && strings.TrimSpace(dir) != "" {
				return dir
			}
			return defaultModelsDir
		},
		[]envcheck.ModuleProbe{
			{
				ID:          "brain",
				Label:       "对话大脑",
				IncludeTree: true,
				Snapshot:    dshSupervisor.ProcessSnapshot,
			},
			{
				ID:          "local_llm",
				Label:       "本地对话模型",
				IncludeTree: true,
				Snapshot:    localLLMSup.ProcessSnapshot,
			},
			{
				ID:          "voice",
				Label:       "声音合成与识别",
				IncludeTree: true,
				SnapshotMulti: func() []envcheck.ProcessSnapshotEntry {
					ttsPID, ttsState := voiceTTSSidecar.ProcessSnapshot()
					cpuPID, cpuState := voiceCPUSidecar.ProcessSnapshot()
					return []envcheck.ProcessSnapshotEntry{
						{PID: ttsPID, State: ttsState},
						{PID: cpuPID, State: cpuState},
					}
				},
			},
		},
	)
}

func buildUpdaterService(
	baseDir, runtimeDir, dataDir, defaultManifestURL, fallbackManifestURL, pubKeyBase64 string,
	st *store.Store,
	petSyncHub *transport.PetSyncHub,
	requestShutdown func(),
	logger *slog.Logger,
) *updater.Service {
	return updater.NewService(updater.Config{
		BaseDir:             baseDir,
		RuntimeDir:          runtimeDir,
		DataDir:             dataDir,
		DefaultManifestURL:  defaultManifestURL,
		FallbackManifestURL: fallbackManifestURL,
		PublicKeyBase64:     pubKeyBase64,
		Settings:           st,
		BackupDB:           st.BackupTo,
		RequestShutdown:    requestShutdown,
		OnStatusChange: func() {
			petSyncHub.Publish(protocol.PetSyncEvent{
				Type:        "app_update_changed",
				TimestampMS: time.Now().UnixMilli(),
			})
		},
		Logger: logger.With("module", "updater"),
	})
}

func dispatchUpdateCLIMode(showVersion, genUpdateKey bool, signManifest, applyUpdatePlan string, logger *slog.Logger) (bool, int) {
	if showVersion {
		_, _ = os.Stdout.WriteString(buildinfo.Current().String() + "\n")
		return true, 0
	}
	if genUpdateKey {
		pub, priv, err := updater.GenerateEd25519KeyPair()
		if err != nil {
			logger.Error("generate update ed25519 keypair failed", "error", err)
			return true, 1
		}
		payload, err := json.MarshalIndent(map[string]string{
			"publicKey":  pub,
			"privateKey": priv,
		}, "", "  ")
		if err != nil {
			logger.Error("encode keypair json failed", "error", err)
			return true, 1
		}
		_, _ = os.Stdout.Write(append(payload, '\n'))
		return true, 0
	}
	if manifestPath := strings.TrimSpace(signManifest); manifestPath != "" {
		priv := strings.TrimSpace(os.Getenv("MUXIAOKUI_UPDATE_PRIVKEY"))
		if priv == "" {
			logger.Error("MUXIAOKUI_UPDATE_PRIVKEY environment variable is required for --sign-manifest")
			return true, 1
		}
		sigPath, err := updater.SignManifestFile(manifestPath, priv)
		if err != nil {
			logger.Error("sign update manifest failed", "manifest", manifestPath, "error", err)
			return true, 1
		}
		logger.Info("signed update manifest", "manifest", manifestPath, "sigPath", sigPath)
		return true, 0
	}
	if planPath := strings.TrimSpace(applyUpdatePlan); planPath != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		if err := updater.ApplyPlan(ctx, planPath, updater.ApplyOptions{Logger: logger}); err != nil {
			logger.Error("apply update failed", "plan", planPath, "error", err)
			return true, 1
		}
		return true, 0
	}
	return false, 0
}
