package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
)

type wiringTestHarness struct {
	root                  string
	runtimeDir            string
	dshHome               string
	modelsDir             string
	store                 *store.Store
	logger                *slog.Logger
	detector              *envcheck.Detector
	petSyncHub            *transport.PetSyncHub
	publishCompanionState func()
	dshSupervisor         *dsh.Supervisor
	localLLMSup           *localllm.Supervisor
	voiceTTSSidecar       *voice.SidecarSupervisor
	voiceCPUSidecar       *voice.SidecarSupervisor
	chatSvc               *engine.ChatService
	sensorySvc            *sensory.Service
	mgr                   *modelmgr.Manager
	voiceTTSCoord         *sensory.VoiceLifecycleCoordinator
	voiceSTTCoord         *sensory.VoiceLifecycleCoordinator
}

func newWiringTestHarness(t *testing.T) *wiringTestHarness {
	t.Helper()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	runtimeDir := filepath.Join(root, ".runtime")
	dshHome := filepath.Join(root, ".dsh-home")
	modelsDir := filepath.Join(root, "models")
	if err := os.MkdirAll(modelsDir, 0o755); err != nil {
		t.Fatalf("mkdir modelsDir: %v", err)
	}

	st, err := store.Open(filepath.Join(dataDir, "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	detector := envcheck.NewDetector(runtimeDir, dshHome, nil, envcheck.WithBaseDir(root))
	petSyncHub := transport.NewPetSyncHub()
	publishCompanionState := func() {
		petSyncHub.Publish(protocol.PetSyncEvent{
			Type:        "companion_state_changed",
			TimestampMS: time.Now().UnixMilli(),
		})
	}

	dshSup := dsh.NewSupervisor(dsh.SupervisorConfig{
		RuntimeDir: runtimeDir,
		DSHHome:    dshHome,
		WorkDir:    filepath.Join(dshHome, "workspace"),
	}, logger.With("module", "dsh"))

	localSup := localllm.NewSupervisor(localllm.SupervisorConfig{
		RuntimeDir: runtimeDir,
	}, logger.With("module", "localllm"))

	voiceTTSSidecar := voice.NewSidecarSupervisor(voice.Config{
		BaseDir:    root,
		RuntimeDir: runtimeDir,
		Role:       "tts",
	}, logger.With("module", "voice-tts"))

	voiceCPUSidecar := voice.NewSidecarSupervisor(voice.Config{
		BaseDir:    root,
		RuntimeDir: runtimeDir,
		Role:       "cpu",
	}, logger.With("module", "voice-cpu"))

	chatSvc := engine.NewChatService(
		engine.SupervisorAdapter{Supervisor: dshSup},
		st,
		logger.With("module", "chat"),
	)

	h := &wiringTestHarness{
		root:                  root,
		runtimeDir:            runtimeDir,
		dshHome:               dshHome,
		modelsDir:             modelsDir,
		store:                 st,
		logger:                logger,
		detector:              detector,
		petSyncHub:            petSyncHub,
		publishCompanionState: publishCompanionState,
		dshSupervisor:         dshSup,
		localLLMSup:           localSup,
		voiceTTSSidecar:       voiceTTSSidecar,
		voiceCPUSidecar:       voiceCPUSidecar,
		chatSvc:               chatSvc,
	}

	// Wire model manager before coordinators exist to mirror main.go deferred closure binding.
	h.mgr = buildModelManager(modelManagerDeps{
		baseDir:               root,
		runtimeDir:            runtimeDir,
		dshHome:               dshHome,
		modelsDir:             modelsDir,
		store:                 st,
		logger:                logger,
		detector:              detector,
		petSyncHub:            petSyncHub,
		publishCompanionState: publishCompanionState,
		chatSvc:               chatSvc,
		dshSupervisor:         dshSup,
		localLLMSup:           localSup,
		voiceTTSSidecar:       voiceTTSSidecar,
		voiceCPUSidecar:       voiceCPUSidecar,
		voiceCoords: func() (*sensory.VoiceLifecycleCoordinator, *sensory.VoiceLifecycleCoordinator) {
			return h.voiceTTSCoord, h.voiceSTTCoord
		},
	})
	chatSvc.SetLocalLLM(localSup, h.mgr)

	h.sensorySvc = sensory.NewService(st, h.mgr, nil, logger.With("module", "sensory"))
	h.sensorySvc.SetSplitVoiceRuntimes(voiceTTSSidecar, voiceCPUSidecar)

	// Cleanup strictly mirrors main.go reverse dependency shutdown order.
	t.Cleanup(func() {
		petSyncHub.Close()
		dshSup.Shutdown()
		chatSvc.Shutdown()
		localSup.Shutdown()
		voiceTTSSidecar.Shutdown()
		voiceCPUSidecar.Shutdown()
		h.mgr.Shutdown()
		if closeErr := st.Close(); closeErr != nil {
			t.Errorf("close sqlite store: %v", closeErr)
		}
	})
	return h
}

func waitBootstrapIdle(t *testing.T, mgr *modelmgr.Manager) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !mgr.BootstrapStatus().Active {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for runtime bootstrap to become idle: %+v", mgr.BootstrapStatus())
}

func waitForEventTypes(t *testing.T, ch <-chan protocol.PetSyncEvent, required ...string) {
	t.Helper()
	want := make(map[string]bool, len(required))
	for _, typ := range required {
		want[typ] = false
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()

	for {
		allSeen := true
		for _, seen := range want {
			if !seen {
				allSeen = false
				break
			}
		}
		if allSeen {
			return
		}
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("petSyncHub closed before receiving required events: %+v", want)
			}
			if _, tracked := want[ev.Type]; tracked {
				want[ev.Type] = true
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for SSE events: %+v", want)
		}
	}
}

func drainEvents(ch <-chan protocol.PetSyncEvent) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func waitCoordinatorPhase(t *testing.T, coord *sensory.VoiceLifecycleCoordinator, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if coord.Phase() == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for coordinator phase %q, got %q", want, coord.Phase())
}

func boolPtr(v bool) *bool { return &v }

func TestBuildModelManager_DeferredVoiceCoordsAndRuntimeChangedEvents(t *testing.T) {
	// Route non-domestic official download URLs through a controlled local proxy so tests never touch the public internet.
	var (
		blockUV   atomic.Bool
		uvHitCh   = make(chan struct{}, 2)
		releaseUV = make(chan struct{})
		relOnce   sync.Once
	)
	releaseUVFn := func() { relOnce.Do(func() { close(releaseUV) }) }

	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if blockUV.Load() && strings.Contains(strings.ToLower(r.Host), "pythonhosted.org") {
			select {
			case uvHitCh <- struct{}{}:
			default:
			}
			select {
			case <-releaseUV:
			case <-r.Context().Done():
			}
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	// Register proxySrv.Close BEFORE harness and releaseUVFn so LIFO cleanup unblocks in-flight proxy handlers first.
	t.Cleanup(func() {
		proxySrv.CloseClientConnections()
		proxySrv.Close()
	})

	t.Setenv("HTTPS_PROXY", proxySrv.URL)
	t.Setenv("HTTP_PROXY", proxySrv.URL)
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	h := newWiringTestHarness(t)
	t.Cleanup(releaseUVFn)
	evCh, unsub := h.petSyncHub.Subscribe()
	if evCh == nil {
		t.Fatal("failed to subscribe to petSyncHub")
	}
	t.Cleanup(unsub)

	// 1. Trigger OnRuntimeChanged BEFORE voiceTTSCoord / voiceSTTCoord are assigned: must not panic and must publish SSE events.
	if err := h.mgr.StartRuntimeBootstrapWithScope(false, protocol.BootstrapScopeVoiceTts); err != nil {
		t.Fatalf("StartRuntimeBootstrapWithScope(voice-tts) before coord binding: %v", err)
	}
	waitBootstrapIdle(t, h.mgr)
	waitForEventTypes(t, evCh, "runtime_changed", "companion_state_changed")

	// 2. Late-bind real coordinators via buildVoiceCoordinators (same lifecycle as main.go) and enable both voice switches.
	initial := h.chatSvc.GetCompanionFeatures(context.Background())
	h.voiceTTSCoord, h.voiceSTTCoord = buildVoiceCoordinators(
		initial, h.chatSvc, h.sensorySvc, h.mgr, h.publishCompanionState, h.logger,
	)
	if _, err := h.chatSvc.UpdateCompanionFeatures(context.Background(), protocol.UpdateCompanionFeaturesRequest{
		VoiceSpeakEnabled: boolPtr(true),
		VoiceCallEnabled:  boolPtr(true),
	}); err != nil {
		t.Fatalf("enable voice features: %v", err)
	}
	drainEvents(evCh)

	// 3. While TTS voice env chain is actively installing, OnRuntimeChanged must suppress TTS warmup
	//    while waking the late-bound non-nil STT coordinator (and emitting both SSE events).
	blockUV.Store(true)
	if err := h.mgr.StartRuntimeBootstrapWithScope(false, protocol.BootstrapScopeVoiceTts); err != nil {
		t.Fatalf("StartRuntimeBootstrapWithScope(voice-tts) gated: %v", err)
	}
	select {
	case <-uvHitCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for voice-tts bootstrap chain to reach local proxy")
	}
	if !h.mgr.VoiceEnvInstalling("tts") {
		t.Fatal("expected VoiceEnvInstalling(\"tts\") to be true while voice-tts chain is blocked")
	}
	if h.mgr.VoiceEnvInstalling("stt") {
		t.Fatal("expected VoiceEnvInstalling(\"stt\") to be false while only voice-tts chain runs")
	}

	// Single-item runtime download fails immediately via proxy and fires OnRuntimeChanged while voice-tts is still installing.
	if err := h.mgr.StartDownload(context.Background(), modelmgr.KindRuntime, protocol.RuntimeIDFFmpeg, false); err != nil {
		t.Fatalf("StartDownload(ffmpeg) failed: %v", err)
	}
	waitForEventTypes(t, evCh, "runtime_changed", "companion_state_changed")
	// OnRuntimeChanged evaluates TTS before STT; waiting for STT ensures both branches have completed.
	waitCoordinatorPhase(t, h.voiceSTTCoord, "starting")

	if got := h.voiceTTSCoord.Phase(); got != "" {
		t.Fatalf("expected TTS coordinator warmup suppressed while VoiceEnvInstalling(tts)=true, got phase %q", got)
	}

	// 4. Release the blocked voice-tts chain: when it finishes, VoiceEnvInstalling(tts) clears and OnRuntimeChanged wakes TTS.
	drainEvents(evCh)
	releaseUVFn()
	waitBootstrapIdle(t, h.mgr)
	waitForEventTypes(t, evCh, "runtime_changed", "companion_state_changed")
	waitCoordinatorPhase(t, h.voiceTTSCoord, "starting")
}

func TestBuildModelManager_AfterModelsDirChangeAndBeforeModelDelete(t *testing.T) {
	h := newWiringTestHarness(t)
	ctx := context.Background()

	// Switch modelsDir to trigger AfterModelsDirChange (stops both voice sidecars safely without panic).
	switchedDir := filepath.Join(t.TempDir(), "switched-models")
	updatedDir, err := h.mgr.SetModelsDir(ctx, switchedDir)
	if err != nil {
		t.Fatalf("SetModelsDir failed: %v", err)
	}
	wantAbs, err := filepath.Abs(switchedDir)
	if err != nil {
		t.Fatalf("abs switchedDir: %v", err)
	}
	if updatedDir != wantAbs {
		t.Fatalf("SetModelsDir returned %q, want %q", updatedDir, wantAbs)
	}
	gotDir, err := h.mgr.GetModelsDir(ctx)
	if err != nil || gotDir != wantAbs {
		t.Fatalf("GetModelsDir() = (%q, %v), want (%q, nil)", gotDir, err, wantAbs)
	}

	// Seed real placeholder model files for TTS, STT, and LLM catalog entries to verify
	// BeforeModelDelete (all three slots) and AfterModelDelete (LLM) execute safely and remove files.
	targetIDs := []string{
		protocol.DefaultTTSModelID,
		protocol.DefaultSTTModelID,
		protocol.DefaultLLMModel4BID,
	}
	catalogByID := make(map[string]modelmgr.CatalogItem)
	for _, item := range modelmgr.DefaultModelCatalog() {
		catalogByID[item.ID] = item
	}
	for _, id := range targetIDs {
		item, ok := catalogByID[id]
		if !ok {
			t.Fatalf("catalog missing expected model %q", id)
		}
		modelPath := filepath.Join(updatedDir, filepath.FromSlash(item.RelPath))
		writeEmptyFile(t, modelPath)

		if err := h.mgr.DeleteModel(ctx, id); err != nil {
			t.Fatalf("DeleteModel(%q, slot=%s) failed: %v", id, item.Slot, err)
		}
		if _, statErr := os.Stat(modelPath); !os.IsNotExist(statErr) {
			t.Fatalf("expected deleted model file %q to be removed, stat err=%v", modelPath, statErr)
		}
	}
}

func TestBuildVoiceCoordinators_IndependentLifecycleAndCleanShutdown(t *testing.T) {
	h := newWiringTestHarness(t)
	ctx := context.Background()

	var phaseEvents atomic.Int32
	publishPhase := func() {
		phaseEvents.Add(1)
		h.publishCompanionState()
	}

	initial := h.chatSvc.GetCompanionFeatures(ctx)
	ttsCoord, sttCoord := buildVoiceCoordinators(
		initial, h.chatSvc, h.sensorySvc, h.mgr, publishPhase, h.logger,
	)
	if ttsCoord == nil || sttCoord == nil {
		t.Fatal("expected non-nil TTS and STT coordinators")
	}
	if ttsCoord == sttCoord {
		t.Fatal("expected physically isolated TTS and STT coordinator instances")
	}
	if ttsCoord.Phase() != "" || sttCoord.Phase() != "" {
		t.Fatalf("expected settled initial phases, got tts=%q stt=%q", ttsCoord.Phase(), sttCoord.Phase())
	}

	coordCtx, cancel := context.WithCancel(context.Background())
	ttsCoord.Start(coordCtx)
	sttCoord.Start(coordCtx)
	t.Cleanup(func() {
		cancel()
		ttsCoord.Wait()
		sttCoord.Wait()
	})

	// Enable only VoiceSpeakEnabled and notify both: TTS enters starting while STT stays idle.
	if _, err := h.chatSvc.UpdateCompanionFeatures(ctx, protocol.UpdateCompanionFeaturesRequest{
		VoiceSpeakEnabled: boolPtr(true),
		VoiceCallEnabled:  boolPtr(false),
	}); err != nil {
		t.Fatalf("enable VoiceSpeakEnabled: %v", err)
	}
	ttsCoord.Notify()
	sttCoord.Notify()

	if got := ttsCoord.Phase(); got != "starting" {
		t.Fatalf("expected TTS coordinator phase \"starting\", got %q", got)
	}
	if got := sttCoord.Phase(); got != "" {
		t.Fatalf("expected STT coordinator to remain idle when VoiceCallEnabled=false, got %q", got)
	}
	if phaseEvents.Load() == 0 {
		t.Fatal("expected OnPhaseChange callback to be invoked on TTS phase transition")
	}

	// Cancel context and verify both coordinators exit cleanly without hanging or leaking goroutines.
	cancel()
	waitDone := make(chan struct{})
	go func() {
		ttsCoord.Wait()
		sttCoord.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for TTS and STT coordinators to exit after cancel")
	}

	if ttsCoord.Phase() != "" || sttCoord.Phase() != "" {
		t.Fatalf("expected cleared phases after shutdown, got tts=%q stt=%q", ttsCoord.Phase(), sttCoord.Phase())
	}
}

func TestBuildMetricsCollector_ProbesAndClose(t *testing.T) {
	h := newWiringTestHarness(t)

	collector := buildMetricsCollector(
		h.detector,
		h.mgr,
		h.modelsDir,
		h.dshSupervisor,
		h.localLLMSup,
		h.voiceTTSSidecar,
		h.voiceCPUSidecar,
	)
	if collector == nil {
		t.Fatal("expected non-nil MetricsCollector")
	}
	t.Cleanup(collector.Close)

	snap := collector.Collect(context.Background())
	if snap.TimestampMS <= 0 {
		t.Fatalf("expected positive snapshot timestamp, got %d", snap.TimestampMS)
	}
	if snap.DiskFreeGB == nil || *snap.DiskFreeGB < 0 {
		t.Fatalf("expected non-negative DiskFreeGB resolved via modelsDir, got %v", snap.DiskFreeGB)
	}

	wantModules := []struct {
		id    string
		label string
		state string
	}{
		{id: "core", label: "桌宠主服务", state: "running"},
		{id: "brain", label: "对话大脑", state: "standby"},
		{id: "local_llm", label: "本地对话模型", state: "standby"},
		{id: "voice", label: "声音合成与识别", state: "standby"},
	}
	if len(snap.Modules) != len(wantModules) {
		t.Fatalf("expected %d modules, got %d: %+v", len(wantModules), len(snap.Modules), snap.Modules)
	}
	for i, want := range wantModules {
		got := snap.Modules[i]
		if got.ID != want.id || got.Label != want.label || got.State != want.state {
			t.Fatalf("module[%d] = %+v, want {ID:%q Label:%q State:%q}", i, got, want.id, want.label, want.state)
		}
	}

	// Verify Close is safe and idempotent.
	collector.Close()
	collector.Close()
}
