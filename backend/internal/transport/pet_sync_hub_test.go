package transport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"muxiaokui-companion/internal/envcheck"
	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

func TestPetSyncHubPublishSubscribeAndClose(t *testing.T) {
	hub := NewPetSyncHub()
	ch1, unsub1 := hub.Subscribe()
	ch2, unsub2 := hub.Subscribe()
	if ch1 == nil || ch2 == nil {
		t.Fatal("expected valid subscriber channels")
	}

	disp := protocol.Live2DDisplayConfig{Scale: 0.55, OffsetX: 0.1, OffsetY: -0.05}
	hub.Publish(protocol.PetSyncEvent{
		Type:    "live2d_display_preview",
		ModelID: "muxiaokui",
		Display: &disp,
	})

	for idx, ch := range []<-chan protocol.PetSyncEvent{ch1, ch2} {
		select {
		case got := <-ch:
			if got.Type != "live2d_display_preview" || got.ModelID != "muxiaokui" || got.Display == nil || got.Display.Scale != 0.55 {
				t.Fatalf("subscriber %d received unexpected event: %+v", idx, got)
			}
			if got.TimestampMS <= 0 {
				t.Fatalf("expected timestamp populated, got %d", got.TimestampMS)
			}
		case <-time.After(time.Second):
			t.Fatalf("subscriber %d timed out waiting for event", idx)
		}
	}

	// Unsubscribe is idempotent and closes the channel.
	unsub1()
	unsub1()
	if _, open := <-ch1; open {
		t.Fatal("expected unsubscribed channel to be closed")
	}

	// Flooding a slow subscriber must never block Publish and keeps the latest event.
	for i := 0; i < petSyncClientBuffer+10; i++ {
		d := protocol.Live2DDisplayConfig{Scale: 0.5 + float64(i)*0.01}
		hub.Publish(protocol.PetSyncEvent{Type: "live2d_display_preview", ModelID: "muxiaokui", Display: &d})
	}
	var last protocol.PetSyncEvent
	for {
		select {
		case ev := <-ch2:
			last = ev
		default:
			goto drained
		}
	}
drained:
	if last.Display == nil || last.Display.Scale < 0.85 {
		t.Fatalf("expected latest event retained under backpressure, got %+v", last)
	}

	hub.Close()
	unsub2()
	if ch3, _ := hub.Subscribe(); ch3 != nil {
		t.Fatal("expected Subscribe after Close to return nil")
	}
}

func seedMinimalLive2DDir(t *testing.T, rootDir, modelID string) {
	t.Helper()
	dir := filepath.Join(rootDir, modelID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "model.moc3"), []byte("MOC3testpayload"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Minimal 1x1 valid PNG magic header + payload.
	pngBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0}
	if err := os.WriteFile(filepath.Join(dir, "tex.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	modelJSON := `{"Version":3,"FileReferences":{"Moc":"model.moc3","Textures":["tex.png"]}}`
	if err := os.WriteFile(filepath.Join(dir, "demo.model3.json"), []byte(modelJSON), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStudioMetricsAndLive2DPreviewSSEEndToEnd(t *testing.T) {
	live2dDir := t.TempDir()
	seedMinimalLive2DDir(t, live2dDir, "muxiaokui")
	seedMinimalLive2DDir(t, live2dDir, "local-alt")

	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	l2dMgr := live2d.NewManager(live2dDir, st)
	if _, err := l2dMgr.SetActiveModel(context.Background(), "muxiaokui"); err != nil {
		t.Fatalf("SetActiveModel(muxiaokui): %v", err)
	}
	det := envcheck.NewDetector(t.TempDir(), t.TempDir(), nil)
	metrics := envcheck.NewMetricsCollector(det, func(context.Context) string { return t.TempDir() }, nil)
	defer metrics.Close()
	hub := NewPetSyncHub()
	defer hub.Close()

	// Release mode (EnableStudio=false) must hide /api/studio/metrics and /api/studio/live2d/{id}/preview with 404.
	releaseMux := NewMux(RouterConfig{
		EnableStudio: false,
		Metrics:      metrics,
		Live2D:       l2dMgr,
		PetSync:      hub,
	})
	reqRelease := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18080/api/studio/metrics", nil)
	recRelease := httptest.NewRecorder()
	releaseMux.ServeHTTP(recRelease, reqRelease)
	if recRelease.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for /api/studio/metrics in release mode, got %d", recRelease.Code)
	}

	reqReleasePreview := httptest.NewRequest(
		http.MethodPost,
		"http://127.0.0.1:18080/api/studio/live2d/muxiaokui/preview",
		bytes.NewBufferString(`{"display":{"scale":0.5,"offsetX":0,"offsetY":0}}`),
	)
	recReleasePreview := httptest.NewRecorder()
	releaseMux.ServeHTTP(recReleasePreview, reqReleasePreview)
	if recReleasePreview.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for /api/studio/live2d/{id}/preview in release mode, got %d", recReleasePreview.Code)
	}

	// Studio mode: verify /api/studio/metrics returns valid live metrics JSON.
	studioMux := NewMux(RouterConfig{
		EnableStudio: true,
		Metrics:      metrics,
		Live2D:       l2dMgr,
		PetSync:      hub,
	})
	ts := httptest.NewServer(studioMux)
	defer ts.Close()

	mRes, err := http.Get(ts.URL + "/api/studio/metrics")
	if err != nil {
		t.Fatalf("GET /api/studio/metrics failed: %v", err)
	}
	defer mRes.Body.Close()
	if mRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /api/studio/metrics, got %d", mRes.StatusCode)
	}
	var snap protocol.SystemMetricsSnapshot
	if err := json.NewDecoder(mRes.Body).Decode(&snap); err != nil {
		t.Fatalf("decode metrics snapshot: %v", err)
	}
	if snap.TimestampMS <= 0 || len(snap.Modules) == 0 || snap.Modules[0].MemoryMB <= 0 {
		t.Fatalf("unexpected metrics snapshot: %+v", snap)
	}

	// Open SSE stream on /api/pet/events and verify live preview push for active model.
	sseCtx, sseCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer sseCancel()
	sseReq, err := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/pet/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseRes, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("connect /api/pet/events: %v", err)
	}
	defer sseRes.Body.Close()
	if sseRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /api/pet/events, got %d", sseRes.StatusCode)
	}

	reader := bufio.NewReader(sseRes.Body)
	firstLine, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(firstLine, ": connected") {
		t.Fatalf("expected SSE connected handshake, got %q err=%v", firstLine, err)
	}

	// Preview on inactive model returns synced=false and does not emit to player.
	inactBody := `{"display":{"scale":0.7,"offsetX":0,"offsetY":0}}`
	inactRes, err := http.Post(ts.URL+"/api/studio/live2d/local-alt/preview", "application/json", bytes.NewBufferString(inactBody))
	if err != nil {
		t.Fatal(err)
	}
	defer inactRes.Body.Close()
	if inactRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for inactive preview, got %d", inactRes.StatusCode)
	}
	var inactResp struct {
		Synced  bool                         `json:"synced"`
		Display protocol.Live2DDisplayConfig `json:"display"`
	}
	if err := json.NewDecoder(inactRes.Body).Decode(&inactResp); err != nil {
		t.Fatalf("decode inactive preview response: %v", err)
	}
	if inactResp.Synced {
		t.Fatalf("expected synced=false for inactive model preview, got %+v", inactResp)
	}

	// Invalid out-of-range scale returns 400.
	badRes, err := http.Post(ts.URL+"/api/studio/live2d/muxiaokui/preview", "application/json", bytes.NewBufferString(`{"display":{"scale":9.9,"offsetX":0,"offsetY":0}}`))
	if err != nil {
		t.Fatal(err)
	}
	defer badRes.Body.Close()
	if badRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid preview scale, got %d", badRes.StatusCode)
	}

	// Active model preview broadcasts immediately to SSE subscriber.
	actBody := `{"display":{"scale":0.45,"offsetX":0.12,"offsetY":-0.08}}`
	actRes, err := http.Post(ts.URL+"/api/studio/live2d/muxiaokui/preview", "application/json", bytes.NewBufferString(actBody))
	if err != nil {
		t.Fatal(err)
	}
	defer actRes.Body.Close()
	if actRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for active preview, got %d", actRes.StatusCode)
	}

	var received protocol.PetSyncEvent
	for {
		line, readErr := reader.ReadString('\n')
		if readErr != nil {
			t.Fatalf("read SSE event failed: %v", readErr)
		}
		if strings.HasPrefix(line, "data: ") {
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data: "))
			if err := json.Unmarshal([]byte(payload), &received); err != nil {
				t.Fatalf("unmarshal SSE event %q: %v", payload, err)
			}
			break
		}
	}
	if received.Type != "live2d_display_preview" || received.ModelID != "muxiaokui" || received.Display == nil || received.Display.Scale != 0.45 {
		t.Fatalf("unexpected SSE preview event: %+v", received)
	}
}
