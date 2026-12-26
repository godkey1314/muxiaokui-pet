package transport

import (
	"log/slog"
	"net/http"
	"strings"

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
	"muxiaokui-companion/internal/sensory"
	"muxiaokui-companion/internal/updater"
)

const (
	serviceName  = "muxiaokui-companion"
	maxJSONBytes = 1 << 20
)

type RouterConfig struct {
	Logger        *slog.Logger
	EnableStudio  bool
	PlayerDistDir string
	StudioDistDir string
	Env           *envcheck.Detector
	Metrics       *envcheck.MetricsCollector
	DiagLog       *diaglog.Service
	Models        *modelmgr.Manager
	Sensory       *sensory.Service
	Chat          *engine.ChatService
	Voice         *engine.VoicePipeline
	Packs         *pack.Loader
	Live2D        *live2d.Manager
	PetAssets     *petassets.Manager
	Minigames     *minigame.Manager
	Bundle        *bundle.Service
	Updater       *updater.Service
	PetSync       *PetSyncHub
	// Lease, when set, mounts the frontend lifetime lease endpoint (desktop-hosted shared backend only).
	Lease http.Handler
	// OnChatWSConnect, when set, is invoked non-blockingly after a /ws/chat client completes handshake.
	OnChatWSConnect func()
}

func NewMux(cfg RouterConfig) http.Handler {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	petSync := cfg.PetSync
	if petSync == nil {
		petSync = NewPetSyncHub()
	}

	ops := &opsHandlers{
		logger:  logger,
		env:     cfg.Env,
		metrics: cfg.Metrics,
		diaglog: cfg.DiagLog,
		models:  cfg.Models,
		petSync: petSync,
	}
	dh := &dshHandlers{
		logger:          logger,
		chat:            cfg.Chat,
		onChatWSConnect: cfg.OnChatWSConnect,
	}
	mr := &modelRuntimeHandlers{
		logger:  logger,
		models:  cfg.Models,
		petSync: petSync,
	}
	sv := &sensoryVoiceHandlers{
		logger:  logger,
		sensory: cfg.Sensory,
		voice:   cfg.Voice,
	}
	pk := &packHandlers{
		logger:  logger,
		packs:   cfg.Packs,
		petSync: petSync,
	}
	l2d := &live2dHandlers{
		logger:    logger,
		live2d:    cfg.Live2D,
		petAssets: cfg.PetAssets,
		minigames: cfg.Minigames,
		petSync:   petSync,
	}
	bh := &bundleHandlers{
		logger:  logger,
		bundle:  cfg.Bundle,
		petSync: petSync,
	}
	ph := &petHandlers{
		logger:    logger,
		petAssets: cfg.PetAssets,
		live2d:    cfg.Live2D,
		petSync:   petSync,
	}
	vp := &voicePackHandlers{
		logger:  logger,
		packs:   cfg.Packs,
		sensory: cfg.Sensory,
		petSync: petSync,
	}
	mh := &minigameHandlers{
		logger:    logger,
		minigames: cfg.Minigames,
		live2d:    cfg.Live2D,
		petSync:   petSync,
	}
	uh := &updateHandlers{
		logger:  logger,
		updater: cfg.Updater,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, logger, http.StatusOK, protocol.HealthResponse{
			Status:  "ok",
			Service: serviceName,
			Version: buildinfo.Current().Version,
		})
	})
	mux.HandleFunc("GET /api/app/version", func(w http.ResponseWriter, _ *http.Request) {
		info := buildinfo.Current()
		writeJSON(w, logger, http.StatusOK, protocol.AppVersionResponse{
			Service:   serviceName,
			Version:   info.Version,
			Commit:    info.Commit,
			BuildTime: info.BuildTime,
			Channel:   info.Channel,
			OS:        info.OS,
			Arch:      info.Arch,
		})
	})
	if cfg.Updater != nil {
		mux.HandleFunc("GET /api/app/update/status", uh.handleGetUpdateStatus)
		mux.HandleFunc("PUT /api/app/update/config", uh.handleSaveUpdateConfig)
		mux.HandleFunc("POST /api/app/update/check", uh.handleCheckUpdate)
		mux.HandleFunc("POST /api/app/update/download", uh.handleStartUpdateDownload)
		mux.HandleFunc("POST /api/app/update/cancel", uh.handleCancelUpdateDownload)
		mux.HandleFunc("POST /api/app/update/stage-local", uh.handleStageLocalUpdate)
		mux.HandleFunc("POST /api/app/update/apply", uh.handleApplyUpdate)
	}

	if cfg.Env != nil && cfg.Models != nil {
		mux.HandleFunc("GET /api/env", ops.handleGetEnv)
	}
	if cfg.EnableStudio && cfg.Metrics != nil {
		mux.HandleFunc("GET /api/studio/metrics", ops.handleGetStudioMetrics)
	}
	if cfg.DiagLog != nil {
		mux.HandleFunc("POST /api/diagnostics/events", ops.handleRecordClientDiagnostics)
		if cfg.EnableStudio {
			mux.HandleFunc("GET /api/studio/logs", ops.handleGetStudioLogs)
			mux.HandleFunc("GET /api/studio/logs/export", ops.handleExportStudioLogs)
		}
	}
	mux.HandleFunc("GET /api/pet/events", ops.handlePetEventsSSE)
	if cfg.Models != nil {
		mux.HandleFunc("GET /api/models", mr.handleListModels)
		mux.HandleFunc("PUT /api/models/dir", mr.handleSetModelsDir)
		mux.HandleFunc("POST /api/models/{id}/download", mr.handleDownloadModel)
		mux.HandleFunc("POST /api/models/{id}/cancel", mr.handleCancelModelDownload)
		mux.HandleFunc("DELETE /api/models/{id}", mr.handleDeleteModel)

		// Runtime inspection and dependency-ordered auto-bootstrap are available to both Player and Studio
		// so release builds (EnableStudio=false) can still self-check and repair portable runtimes.
		mux.HandleFunc("GET /api/runtime", mr.handleListRuntime)
		mux.HandleFunc("POST /api/runtime/bootstrap", mr.handleBootstrapRuntime)
		mux.HandleFunc("POST /api/runtime/bootstrap/cancel", mr.handleCancelBootstrapRuntime)
		if cfg.EnableStudio {
			mux.HandleFunc("POST /api/studio/models/import", mr.handleStudioImportLocalModel)
			mux.HandleFunc("POST /api/studio/runtime/{id}/install", mr.handleInstallRuntime)
			mux.HandleFunc("POST /api/studio/runtime/{id}/cancel", mr.handleCancelRuntimeDownload)
		}
	}
	if cfg.Sensory != nil {
		mux.HandleFunc("GET /api/sensory", sv.handleListSensory)
		mux.HandleFunc("PUT /api/sensory/{slot}", sv.handleUpdateSensory)
		mux.HandleFunc("POST /api/sensory/{slot}/test", sv.handleTestSensory)
		mux.HandleFunc("GET /api/voice/status", sv.handleGetVoiceStatus)
		mux.HandleFunc("POST /api/voice/transcribe", sv.handleVoiceTranscribe)
		mux.HandleFunc("POST /api/voice/turn-check", sv.handleVoiceTurnCheck)
		mux.HandleFunc("POST /api/voice/synthesize", sv.handleVoiceSynthesize)
		mux.HandleFunc("POST /api/voice/synthesize/stream", sv.handleVoiceSynthesizeStream)
	}
	if cfg.Packs != nil {
		mux.HandleFunc("GET /api/pack/active", pk.handleGetActivePack)
		mux.HandleFunc("GET /api/pack/active/media/backdrop", pk.handleActivePackBackdropMedia)
		mux.HandleFunc("POST /api/voice/reference-audio", pk.handleUploadVoiceReferenceAudio)
		mux.HandleFunc("DELETE /api/voice/reference-audio", pk.handleClearVoiceReferenceAudio)
		mux.HandleFunc("GET /api/pack/active/voice-pack", vp.handleGetActiveVoicePack)
		mux.HandleFunc("GET /api/pack/active/voice-pack/audio/{lineId}", vp.handleGetActiveVoicePackAudio)

		if cfg.EnableStudio {
			mux.HandleFunc("GET /api/studio/packs", pk.handleStudioListPacks)
			mux.HandleFunc("POST /api/studio/packs", pk.handleStudioCreatePack)
			mux.HandleFunc("PUT /api/studio/packs/active", pk.handleStudioSetActivePack)
			mux.HandleFunc("POST /api/studio/packs/import", pk.handleStudioImportPack)
			mux.HandleFunc("PUT /api/studio/packs/{id}", pk.handleStudioUpdatePack)
			mux.HandleFunc("DELETE /api/studio/packs/{id}", pk.handleStudioDeletePack)
			mux.HandleFunc("GET /api/studio/packs/{id}/export", pk.handleStudioExportPack)
			mux.HandleFunc("GET /api/studio/packs/{id}/media/{slot}", pk.handleStudioGetPackMedia)
			mux.HandleFunc("POST /api/studio/packs/{id}/media/{slot}", pk.handleStudioUploadPackMedia)
			mux.HandleFunc("DELETE /api/studio/packs/{id}/media/{slot}", pk.handleStudioDeletePackMedia)
			mux.HandleFunc("GET /api/studio/packs/{id}/voice-pack", vp.handleStudioGetVoicePack)
			mux.HandleFunc("PUT /api/studio/packs/{id}/voice-pack", vp.handleStudioUpdateVoicePack)
			mux.HandleFunc("POST /api/studio/packs/{id}/voice-pack/synthesize", vp.handleStudioSynthesizeVoicePack)
			mux.HandleFunc("POST /api/studio/packs/{id}/voice-pack/lines/{lineId}/audio", vp.handleStudioUploadVoicePackLineAudio)
			mux.HandleFunc("DELETE /api/studio/packs/{id}/voice-pack/lines/{lineId}/audio", vp.handleStudioDeleteVoicePackLineAudio)
			mux.HandleFunc("GET /api/studio/packs/{id}/voice-pack/audio/{lineId}", vp.handleStudioGetVoicePackAudio)
		}
	}
	if cfg.PetAssets != nil {
		mux.HandleFunc("GET /api/pet/items", ph.handleListPetItems)
		mux.HandleFunc("GET /api/pet/items/{id}/{vTag}/{filename}", ph.handleGetPetItemFrame)
		mux.HandleFunc("GET /api/pet/animations", ph.handleListPetAnimations)
		mux.HandleFunc("GET /api/pet/animations/{id}/{vTag}/{filename}", ph.handleGetPetAnimationFrame)
		mux.HandleFunc("GET /api/pet/rules", ph.handleListPetRules)

		if cfg.EnableStudio {
			mux.HandleFunc("POST /api/studio/pet/items", ph.handleStudioCreatePetItem)
			mux.HandleFunc("PUT /api/studio/pet/item-categories", ph.handleStudioUpdatePetItemCategories)
			mux.HandleFunc("PUT /api/studio/pet/items/{id}", ph.handleStudioUpdatePetItem)
			mux.HandleFunc("PUT /api/studio/pet/items/{id}/frames", ph.handleStudioReplacePetItemFrames)
			mux.HandleFunc("DELETE /api/studio/pet/items/{id}", ph.handleStudioDeletePetItem)
			mux.HandleFunc("POST /api/studio/pet/animations", ph.handleStudioCreatePetAnimation)
			mux.HandleFunc("PUT /api/studio/pet/animations/{id}", ph.handleStudioUpdatePetAnimation)
			mux.HandleFunc("PUT /api/studio/pet/animations/{id}/frames", ph.handleStudioReplacePetAnimationFrames)
			mux.HandleFunc("DELETE /api/studio/pet/animations/{id}", ph.handleStudioDeletePetAnimation)
			mux.HandleFunc("PUT /api/studio/pet/rules", ph.handleStudioUpdatePetRules)
			mux.HandleFunc("POST /api/studio/pet/rules/reset", ph.handleStudioResetPetRules)
		}
	}
	if cfg.Live2D != nil {
		registerLive2DRoutes(mux, l2d, cfg.EnableStudio)
	}
	if cfg.Minigames != nil {
		registerMinigameRoutes(mux, mh, cfg.EnableStudio)
	}
	if cfg.Voice != nil || cfg.Sensory != nil {
		mux.HandleFunc("POST /api/voice/interrupt", sv.handleVoiceInterrupt)
	}
	if cfg.Lease != nil {
		mux.Handle("GET "+lifecycle.LeaseRoute, cfg.Lease)
	}
	if cfg.Chat != nil {
		// DSH status, feature toggles, provider/key management, mood, and live chat are available to both Player and Studio
		// so release builds (EnableStudio=false) keep full chat & model settings functionality.
		mux.HandleFunc("GET /api/companion/features", dh.handleGetCompanionFeatures)
		mux.HandleFunc("PUT /api/companion/features", dh.handleUpdateCompanionFeatures)
		if cfg.Sensory == nil {
			mux.HandleFunc("GET /api/voice/status", sv.handleGetVoiceStatus)
		}
		mux.HandleFunc("GET /api/dsh/status", dh.handleGetDSHStatus)
		mux.HandleFunc("POST /api/dsh/restart", dh.handleRestartDSH)
		mux.HandleFunc("GET /api/dsh/providers", dh.handleListDSHProviders)
		mux.HandleFunc("PUT /api/dsh/providers/{id}", dh.handleUpdateDSHProvider)
		mux.HandleFunc("POST /api/dsh/models/discover", dh.handleDiscoverDSHModels)
		mux.HandleFunc("PUT /api/dsh/default-model", dh.handleSetDSHDefaultModel)
		mux.HandleFunc("POST /api/dsh/local/activate", dh.handleActivateLocalLLM)
		mux.HandleFunc("POST /api/dsh/local/cancel", dh.handleCancelLocalLLM)
		mux.HandleFunc("POST /api/dsh/test", dh.handleTestBrain)
		mux.HandleFunc("GET /api/dsh/benchmarks", dh.handleGetBrainBenchmarks)
		mux.HandleFunc("GET /api/chat/history", dh.handleGetChatHistory)
		mux.HandleFunc("POST /api/chat/send", dh.handleChatSend)
		mux.HandleFunc("POST /api/chat/cancel", dh.handleChatCancel)
		mux.HandleFunc("POST /api/chat/new-session", dh.handleChatNewSession)
		mux.HandleFunc("GET /ws/chat", dh.handleChatWS)

		if cfg.EnableStudio {
			mux.HandleFunc("GET /api/studio/dsh/web-session", dh.handleStudioDSHWebSession)
		}
	}
	if cfg.EnableStudio && (cfg.Chat != nil || cfg.Bundle != nil) {
		mux.HandleFunc("GET /api/studio/dsh/personas", dh.handleStudioListDSHPersonas)
	}
	if cfg.EnableStudio && cfg.Bundle != nil {
		mux.HandleFunc("POST /api/studio/bundle/export", bh.handleStudioExportBundle)
		mux.HandleFunc("POST /api/studio/bundle/import", bh.handleStudioImportBundle)
		mux.HandleFunc("POST /api/studio/bundle/preview", bh.handleStudioPreviewBundle)
	}

	studioMounted := false
	if cfg.EnableStudio {
		if studioDir := strings.TrimSpace(cfg.StudioDistDir); studioDir != "" {
			if spa := newMountedSPAHandler("/studio", studioDir, logger); spa != nil {
				mux.Handle("/studio", spa)
				mux.Handle("/studio/", spa)
				studioMounted = true
			}
		}
	}
	if !studioMounted {
		// Fail closed: /studio and /studio/* return 404 whenever Studio is disabled or static assets are unavailable.
		mux.HandleFunc("/studio", http.NotFound)
		mux.HandleFunc("/studio/", http.NotFound)
	}

	if distDir := strings.TrimSpace(cfg.PlayerDistDir); distDir != "" {
		if spa := newMountedSPAHandler("", distDir, logger); spa != nil {
			mux.Handle("/", spa)
		}
	}

	return localSecurityMiddleware(logger, mux)
}
