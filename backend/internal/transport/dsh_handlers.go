package transport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"muxiaokui-companion/internal/engine"
	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/redact"
)

type dshHandlers struct {
	logger          *slog.Logger
	chat            *engine.ChatService
	onChatWSConnect func()
}

func (h *dshHandlers) handleGetCompanionFeatures(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, h.logger, http.StatusOK, h.chat.GetCompanionFeatures(r.Context()))
}

func (h *dshHandlers) handleUpdateCompanionFeatures(w http.ResponseWriter, r *http.Request) {
	var req protocol.UpdateCompanionFeaturesRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		h.writeJSONDecodeErr(w, err)
		return
	}
	ctx := engine.WithRequestID(r.Context(), requestIDFromContext(r.Context()))
	updated, err := h.chat.UpdateCompanionFeatures(ctx, req)
	if err != nil {
		if errors.Is(err, engine.ErrInvalidArgument) {
			writeCodedError(w, h.logger, errcode.InvalidArgument, err.Error())
			return
		}
		if errors.Is(err, engine.ErrFeatureResourceBusy) {
			writeCodedError(w, h.logger, errcode.FeatureResourceBusy, err.Error())
			return
		}
		h.logger.Error("update companion features failed", "requestId", requestIDFromContext(r.Context()), "error", err)
		writeCodedError(w, h.logger, errcode.CompanionFeaturesSaveFailed, "")
		return
	}
	writeJSON(w, h.logger, http.StatusOK, updated)
}

func (h *dshHandlers) handleStudioListDSHPersonas(w http.ResponseWriter, r *http.Request) {
	if h.chat == nil {
		writeJSON(w, h.logger, http.StatusOK, protocol.DSHPersonaListResponse{
			Cards: []protocol.DSHPersonaCardView{},
		})
		return
	}
	resp := h.chat.ListPersonas(r.Context())
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *dshHandlers) handleGetDSHStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, h.logger, http.StatusOK, h.chat.Status(r.Context()))
}

func (h *dshHandlers) handleRestartDSH(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 95*time.Second)
	defer cancel()
	if err := h.chat.RestartDSH(ctx); err != nil {
		h.writeDSHError(w, r, errcode.DSHRestartFailed, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, h.chat.Status(ctx))
}

func (h *dshHandlers) handleListDSHProviders(w http.ResponseWriter, r *http.Request) {
	resp, err := h.chat.GetProviders(r.Context())
	if err != nil {
		h.writeDSHError(w, r, errcode.DSHProvidersFailed, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *dshHandlers) handleUpdateDSHProvider(w http.ResponseWriter, r *http.Request) {
	providerID := strings.TrimSpace(r.PathValue("id"))
	if providerID == "" {
		writeCodedError(w, h.logger, errcode.InvalidProviderID, "")
		return
	}
	var req protocol.UpdateDSHProviderRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		h.writeJSONDecodeErr(w, err)
		return
	}
	if err := h.chat.SaveProvider(r.Context(), providerID, req); err != nil {
		h.writeDSHError(w, r, errcode.DSHProviderSaveFailed, err)
		return
	}
	resp, err := h.chat.GetProviders(r.Context())
	if err != nil {
		h.writeDSHError(w, r, errcode.DSHProvidersFailed, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *dshHandlers) handleDiscoverDSHModels(w http.ResponseWriter, r *http.Request) {
	var req protocol.DiscoverDSHModelsRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		h.writeJSONDecodeErr(w, err)
		return
	}
	models, err := h.chat.DiscoverModels(r.Context(), req)
	if err != nil {
		h.writeDSHError(w, r, errcode.DSHDiscoverModelsFailed, err)
		return
	}
	if models == nil {
		models = []protocol.DSHModelEntry{}
	}
	writeJSON(w, h.logger, http.StatusOK, protocol.DiscoverDSHModelsResponse{Models: models})
}

func (h *dshHandlers) handleSetDSHDefaultModel(w http.ResponseWriter, r *http.Request) {
	var req protocol.SetDSHDefaultModelRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		h.writeJSONDecodeErr(w, err)
		return
	}
	selected, err := h.chat.SetDefaultModel(r.Context(), req)
	if err != nil {
		h.writeDSHError(w, r, errcode.DSHSetModelFailed, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, selected)
}

func (h *dshHandlers) handleActivateLocalLLM(w http.ResponseWriter, r *http.Request) {
	var req protocol.ActivateLocalLLMRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		h.writeJSONDecodeErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 160*time.Second)
	defer cancel()
	status, err := h.chat.ActivateLocalModel(ctx, req)
	if err != nil {
		h.writeDSHError(w, r, errcode.LocalLLMActivateFailed, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, status)
}

func (h *dshHandlers) handleCancelLocalLLM(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, h.logger, http.StatusOK, protocol.CancelLocalLLMResponse{
		Cancelled: h.chat.CancelLocalActivation(),
	})
}

func (h *dshHandlers) handleTestBrain(w http.ResponseWriter, r *http.Request) {
	var req protocol.TestBrainRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		h.writeJSONDecodeErr(w, err)
		return
	}
	// Local cold model startup (up to 120s) + warmup (up to 30s) + benchmark (up to 60s) needs a 220s budget; cloud probes finish within 70s.
	timeout := 70 * time.Second
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "local" || strings.TrimSpace(req.Provider) == protocol.DSHLocalProviderID || mode == "" {
		timeout = 220 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	res, err := h.chat.TestBrain(ctx, req)
	if err != nil {
		h.writeDSHError(w, r, errcode.BrainTestFailed, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, res)
}

func (h *dshHandlers) handleGetBrainBenchmarks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, h.logger, http.StatusOK, h.chat.GetBrainBenchmarks(r.Context()))
}

func (h *dshHandlers) handleGetChatHistory(w http.ResponseWriter, r *http.Request) {
	limit := 60
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	resp, err := h.chat.GetHistory(r.Context(), limit)
	if err != nil {
		h.writeDSHError(w, r, errcode.ChatHistoryFailed, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *dshHandlers) handleChatSend(w http.ResponseWriter, r *http.Request) {
	var req protocol.ChatSendRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		h.writeJSONDecodeErr(w, err)
		return
	}
	ctx := engine.WithRequestID(r.Context(), requestIDFromContext(r.Context()))
	resp, err := h.chat.SendTextWithMeta(ctx, req)
	if err != nil {
		h.writeDSHError(w, r, errcode.ChatSendFailed, err)
		return
	}
	writeJSON(w, h.logger, http.StatusAccepted, resp)
}

func (h *dshHandlers) handleChatCancel(w http.ResponseWriter, r *http.Request) {
	var req protocol.ChatCancelRequest
	if err := decodeOptionalJSONBody(w, r, &req, maxJSONBytes); err != nil {
		h.writeJSONDecodeErr(w, err)
		return
	}
	ctx := engine.WithRequestID(r.Context(), requestIDFromContext(r.Context()))
	resp, err := h.chat.CancelActiveWithProgress(ctx, req)
	if err != nil {
		h.writeDSHError(w, r, errcode.ChatCancelFailed, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *dshHandlers) handleChatNewSession(w http.ResponseWriter, r *http.Request) {
	ctx := engine.WithRequestID(r.Context(), requestIDFromContext(r.Context()))
	sessionID, eventSeq, err := h.chat.NewSession(ctx)
	if err != nil {
		h.writeDSHError(w, r, errcode.ChatNewSessionFailed, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, protocol.ChatNewSessionResponse{
		SessionID: sessionID,
		EventSeq:  eventSeq,
	})
}

// ── Studio-only endpoints (mounted only when EnableStudio=true) ──────────────

// handleStudioDSHWebSession lets the Studio DSH console embed the DSH web app: it asks DSH for an
// independent v1 browser session cookie (via GET /?token= inside provider/dsh), clears stale dsh-auth-*
// cookies from earlier ephemeral DSH ports (preventing 16KiB HTTP 431 buildup), sets the fresh HttpOnly
// Strict session cookie on this response, and answers with only the loopback URL.
func (h *dshHandlers) handleStudioDSHWebSession(w http.ResponseWriter, r *http.Request) {
	baseURL, cookies, err := h.chat.WebSession(r.Context())
	if err != nil {
		h.writeDSHError(w, r, errcode.DSHWebSessionUnavail, err)
		return
	}
	// Cookies are host-only (RFC 6265): if Studio is opened via localhost/[::1] while DSH binds 127.0.0.1,
	// the cookie set here will never be sent to the iframe. Fail loudly instead of letting the iframe 401.
	if parsedTarget, parseErr := url.Parse(baseURL); parseErr == nil {
		reqHost := normalizeHostHeader(r.Host)
		targetHost := normalizeHostHeader(parsedTarget.Host)
		if reqHost != "" && targetHost != "" && reqHost != targetHost {
			writeCodedError(w, h.logger, errcode.DSHHostMismatch,
				fmt.Sprintf("DSH 控制台需要与 DSH 同主机访问，请改用 %s 打开 Studio", targetHost))
			return
		}
	}

	currentNames := make(map[string]struct{}, len(cookies))
	for _, ck := range cookies {
		currentNames[ck.Name] = struct{}{}
	}
	for _, old := range r.Cookies() {
		if strings.HasPrefix(old.Name, "dsh-auth-") {
			if _, keep := currentNames[old.Name]; !keep {
				http.SetCookie(w, &http.Cookie{
					Name:     old.Name,
					Value:    "",
					Path:     "/",
					MaxAge:   -1,
					HttpOnly: true,
					SameSite: http.SameSiteStrictMode,
				})
			}
		}
	}
	for _, ck := range cookies {
		// Omit MaxAge/Expires so ephemeral-port cookies expire with the browser session rather than accumulating.
		http.SetCookie(w, &http.Cookie{
			Name:     ck.Name,
			Value:    ck.Value,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
	}
	writeJSON(w, h.logger, http.StatusOK, protocol.DSHWebSessionResponse{URL: baseURL})
}

func (h *dshHandlers) writeJSONDecodeErr(w http.ResponseWriter, err error) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeCodedError(w, h.logger, errcode.BodyTooLarge, "")
		return
	}
	writeCodedError(w, h.logger, errcode.InvalidJSON, "")
}

func (h *dshHandlers) writeDSHError(w http.ResponseWriter, r *http.Request, code errcode.Code, err error) {
	if errors.Is(err, engine.ErrDSHStarting) {
		writeCodedError(w, h.logger, errcode.DSHStarting, err.Error())
		return
	}
	if errors.Is(err, engine.ErrDSHNotInstalled) {
		writeCodedError(w, h.logger, errcode.DSHNotInstalled, err.Error())
		return
	}
	if errors.Is(err, engine.ErrDSHNotReady) {
		writeCodedError(w, h.logger, errcode.DSHNotReady, err.Error())
		return
	}
	if errors.Is(err, engine.ErrEmptyMessage) || errors.Is(err, engine.ErrInvalidArgument) {
		writeCodedError(w, h.logger, errcode.InvalidArgument, err.Error())
		return
	}
	if errors.Is(err, engine.ErrUpstreamRejected) {
		writeCodedError(w, h.logger, code, err.Error())
		return
	}
	h.logger.Warn("dsh operation failed", "requestId", requestIDFromContext(r.Context()), "code", code, "error", redact.Text(err.Error()))
	writeCodedError(w, h.logger, code, "")
}
