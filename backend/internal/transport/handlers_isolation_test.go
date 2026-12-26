package transport

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/protocol"
)

func TestNarrowHandlerStructsOperateIndependentlyWithoutGodStruct(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Run("opsHandlers metrics unavailable", func(t *testing.T) {
		h := &opsHandlers{logger: logger}
		rec := httptest.NewRecorder()
		h.handleGetStudioMetrics(rec, httptest.NewRequest(http.MethodGet, "/api/studio/metrics", nil))
		assertCodedErrorResponse(t, rec, http.StatusServiceUnavailable, errcode.MetricsUnavailable)
	})

	t.Run("packHandlers active pack unavailable", func(t *testing.T) {
		h := &packHandlers{logger: logger}
		rec := httptest.NewRecorder()
		h.handleGetActivePack(rec, httptest.NewRequest(http.MethodGet, "/api/pack/active", nil))
		assertCodedErrorResponse(t, rec, http.StatusNotFound, errcode.PackNotFound)
	})

	t.Run("live2dHandlers active model unavailable", func(t *testing.T) {
		h := &live2dHandlers{logger: logger}
		rec := httptest.NewRecorder()
		h.handleGetActiveLive2D(rec, httptest.NewRequest(http.MethodGet, "/api/live2d/active", nil))
		assertCodedErrorResponse(t, rec, http.StatusNotFound, errcode.Live2DNotFound)
	})

	t.Run("voicePackHandlers active voice pack unavailable", func(t *testing.T) {
		h := &voicePackHandlers{logger: logger}
		rec := httptest.NewRecorder()
		h.handleGetActiveVoicePack(rec, httptest.NewRequest(http.MethodGet, "/api/pack/active/voice-pack", nil))
		assertCodedErrorResponse(t, rec, http.StatusNotFound, errcode.PackNotFound)
	})

	t.Run("petHandlers scoped assets unavailable", func(t *testing.T) {
		h := &petHandlers{logger: logger}
		rec := httptest.NewRecorder()
		if _, _, ok := h.resolveScopedPetAssets(rec, httptest.NewRequest(http.MethodGet, "/api/pet/items", nil)); ok {
			t.Fatalf("expected resolveScopedPetAssets to fail when petAssets is nil")
		}
		assertCodedErrorResponse(t, rec, http.StatusServiceUnavailable, errcode.PetAssetUnavailable)
	})

	t.Run("bundleHandlers export unavailable", func(t *testing.T) {
		h := &bundleHandlers{logger: logger}
		rec := httptest.NewRecorder()
		h.handleStudioExportBundle(rec, httptest.NewRequest(http.MethodPost, "/api/studio/bundle/export", nil))
		assertCodedErrorResponse(t, rec, http.StatusServiceUnavailable, errcode.BundleUnavailable)
	})

	t.Run("updateHandlers updater unavailable", func(t *testing.T) {
		h := &updateHandlers{logger: logger}
		rec := httptest.NewRecorder()
		h.handleGetUpdateStatus(rec, httptest.NewRequest(http.MethodGet, "/api/app/update/status", nil))
		assertCodedErrorResponse(t, rec, http.StatusServiceUnavailable, errcode.UpdaterUnavailable)
	})

	t.Run("safeUpdateErrorDetail strips Windows filesystem paths and preserves https hint", func(t *testing.T) {
		sentinel := errors.New("update apply failed")
		leaked := errors.New(`update apply failed: open C:\Users\secret\plan.json: access denied`)
		if got := safeUpdateErrorDetail(leaked, sentinel, "启动原地更新替换失败"); got != "启动原地更新替换失败" {
			t.Fatalf("expected backslash path stripped to fallback, got %q", got)
		}
		leakedSlash := errors.New(`update apply failed: open D:/secret/plan.json: access denied`)
		if got := safeUpdateErrorDetail(leakedSlash, sentinel, "启动原地更新替换失败"); got != "启动原地更新替换失败" {
			t.Fatalf("expected forward-slash drive path stripped to fallback, got %q", got)
		}
		cfgSentinel := errors.New("invalid update config")
		httpsMsg := errors.New("invalid update config: 仅支持 https:// 更新地址")
		if got := safeUpdateErrorDetail(httpsMsg, cfgSentinel, "更新源配置无效"); got != "仅支持 https:// 更新地址" {
			t.Fatalf("expected https:// hint preserved, got %q", got)
		}
	})

	t.Run("dshHandlers list personas with nil chat", func(t *testing.T) {
		h := &dshHandlers{logger: logger}
		rec := httptest.NewRecorder()
		h.handleStudioListDSHPersonas(rec, httptest.NewRequest(http.MethodGet, "/api/studio/dsh/personas", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP status = %d, want 200", rec.Code)
		}
	})

	t.Run("sensoryVoiceHandlers voice status stopped when sensory nil", func(t *testing.T) {
		h := &sensoryVoiceHandlers{logger: logger}
		rec := httptest.NewRecorder()
		h.handleGetVoiceStatus(rec, httptest.NewRequest(http.MethodGet, "/api/voice/status", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stopped"`) {
			t.Fatalf("unexpected voice status response: code=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("modelRuntimeHandlers invalid json decode without god struct", func(t *testing.T) {
		h := &modelRuntimeHandlers{logger: logger}
		rec := httptest.NewRecorder()
		h.handleSetModelsDir(rec, httptest.NewRequest(http.MethodPut, "/api/models/dir", strings.NewReader("{bad")))
		assertCodedErrorResponse(t, rec, http.StatusBadRequest, errcode.InvalidJSON)
	})

	t.Run("minigameHandlers download template zip independently", func(t *testing.T) {
		h := &minigameHandlers{logger: logger}
		rec := httptest.NewRecorder()
		h.handleStudioDownloadTemplateZip(rec, httptest.NewRequest(http.MethodGet, "/api/studio/minigames/template.zip", nil))
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" || rec.Body.Len() == 0 {
			t.Fatalf("unexpected template zip response: code=%d ct=%q len=%d", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
		}
	})

	t.Run("writeCodedErrorWithStatus preserves custom status and guards invalid status", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeCodedErrorWithStatus(rec, logger, http.StatusConflict, errcode.DSHNotInstalled, "插件配置缺失")
		assertCodedErrorResponse(t, rec, http.StatusConflict, errcode.DSHNotInstalled)

		recFallback := httptest.NewRecorder()
		writeCodedErrorWithStatus(recFallback, logger, 200, errcode.DSHNotInstalled, "")
		assertCodedErrorResponse(t, recFallback, http.StatusServiceUnavailable, errcode.DSHNotInstalled)
	})

	t.Run("writeDSHError redacts credentials in structured log", func(t *testing.T) {
		var buf bytes.Buffer
		capLogger := slog.New(slog.NewTextHandler(&buf, nil))
		h := &dshHandlers{logger: capLogger}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/chat/send", nil)
		h.writeDSHError(rec, req, errcode.ChatSendFailed, errors.New("upstream failed Authorization: Bearer sk-secret-xyz https://u:pass99@host/api?api_key=k999"))
		assertCodedErrorResponse(t, rec, http.StatusBadGateway, errcode.ChatSendFailed)
		logged := buf.String()
		for _, secret := range []string{"sk-secret-xyz", "pass99", "k999"} {
			if strings.Contains(logged, secret) {
				t.Fatalf("writeDSHError log leaked secret %q: %s", secret, logged)
			}
		}
		if !strings.Contains(logged, "[REDACTED]") {
			t.Fatalf("expected redacted marker in log output: %s", logged)
		}
	})
}

func assertCodedErrorResponse(t *testing.T, rec *httptest.ResponseRecorder, wantStatus int, wantCode errcode.Code) {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("HTTP status = %d, want %d (body=%s)", rec.Code, wantStatus, rec.Body.String())
	}
	var resp protocol.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode ErrorResponse failed: %v (body=%s)", err, rec.Body.String())
	}
	if resp.Error.Code != string(wantCode) {
		t.Fatalf("error.code = %q, want %q", resp.Error.Code, wantCode)
	}
	if resp.Error.Message == "" {
		t.Fatalf("expected non-empty error.message for code %q", wantCode)
	}
}
