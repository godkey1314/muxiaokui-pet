package transport

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/minigame"
	"muxiaokui-companion/internal/protocol"
)

// buildSandboxDocumentCSP builds a strict HTTP-level sandbox CSP for minigame HTML documents.
// Including `sandbox allow-scripts` forces opaque-origin ("null") isolation even if a document is opened
// directly in a top-level tab, preventing same-origin storage/window.opener/API access.
func buildSandboxDocumentCSP(r *http.Request, gameID string) string {
	origin := sanitizedLoopbackOrigin(r)
	gamePrefix := origin + "/minigames/" + url.PathEscape(gameID) + "/"
	sdkURL := origin + minigame.SDKScriptRoute
	return fmt.Sprintf(
		"sandbox allow-scripts; default-src 'none'; script-src %s %s 'unsafe-inline'; style-src %s 'unsafe-inline'; img-src %s data: blob:; media-src %s data: blob:; font-src %s data:; connect-src 'none'; form-action 'none'; object-src 'none'; base-uri 'none'; frame-ancestors 'self' http://127.0.0.1:* http://localhost:* http://[::1]:*",
		sdkURL, gamePrefix, gamePrefix, gamePrefix, gamePrefix, gamePrefix,
	)
}

// buildSandboxAssetCSP denies script execution on standalone non-HTML minigame assets if navigated directly.
func buildSandboxAssetCSP() string {
	return "sandbox; default-src 'none'; frame-ancestors 'self' http://127.0.0.1:* http://localhost:* http://[::1]:*"
}

func sanitizedLoopbackOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := strings.TrimSpace(r.Host)
	h, p, err := net.SplitHostPort(host)
	if err == nil {
		lower := strings.ToLower(strings.TrimSpace(h))
		if (lower == "localhost" || lower == "127.0.0.1" || lower == "::1") && isValidPortString(p) {
			return scheme + "://" + net.JoinHostPort(lower, p)
		}
	}
	lower := strings.ToLower(strings.Trim(host, "[]"))
	if lower == "localhost" || lower == "127.0.0.1" {
		return scheme + "://" + lower
	}
	if lower == "::1" {
		return scheme + "://[::1]"
	}
	return "http://127.0.0.1"
}

func isValidPortString(p string) bool {
	if len(p) == 0 || len(p) > 5 {
		return false
	}
	for _, r := range p {
		if r < '0' || r > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535
}

func applyMinigameSandboxHeaders(w http.ResponseWriter, r *http.Request, gameID string, isHTML bool) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	// Opaque-origin sandboxed iframes ("null") are cross-site to loopback assets; override CORP strictly for /minigames/*.
	w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
	w.Header().Add("Vary", "Origin")
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin == "null" {
		// Allow ES modules (.mjs) and @font-face (.woff2) loaded via CORS from opaque-origin sandboxed iframes,
		// while refusing generic fetch/XHR (Sec-Fetch-Dest: empty) from untrusted external sandboxed srcdoc pages.
		if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest")), "empty") {
			w.Header().Set("Access-Control-Allow-Origin", "null")
		}
	} else if origin != "" && isLoopbackOrigin(origin) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
	}
	if isHTML && gameID != "" {
		w.Header().Set("Content-Security-Policy", buildSandboxDocumentCSP(r, gameID))
	} else {
		w.Header().Set("Content-Security-Policy", buildSandboxAssetCSP())
	}
}

func (h *minigameHandlers) handleServeSDK(w http.ResponseWriter, r *http.Request) {
	applyMinigameSandboxHeaders(w, r, "", false)
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(h.minigames.SDKScript())
}

func (h *minigameHandlers) handleServeStaticFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	vTag := r.PathValue("vTag")
	relPath := r.PathValue("path")
	if !isSafeVersionTag(vTag) {
		writeCodedError(w, h.logger, errcode.InvalidFilePath, "非法的资源版本标识")
		return
	}
	resolved, err := h.minigames.ResolveStaticFile(id, relPath)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	isHTML := strings.HasPrefix(strings.ToLower(resolved.MimeType), "text/html")
	applyMinigameSandboxHeaders(w, r, resolved.GameID, isHTML)
	cacheControl := versionedCacheControl(vTag == resolved.VersionTag)
	serveStaticMediaFile(w, r, h.logger, resolved.Path, resolved.MimeType, cacheControl, errcode.MinigameFileNotFound, "小游戏静态资源")
}

func (h *minigameHandlers) handleServeCover(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	resolved, err := h.minigames.ResolveCoverOverride(id)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	applyMinigameSandboxHeaders(w, r, resolved.GameID, false)
	reqV := strings.TrimSpace(r.URL.Query().Get("v"))
	cacheControl := versionedCacheControl(reqV != "" && reqV == resolved.VersionTag)
	serveStaticMediaFile(w, r, h.logger, resolved.Path, resolved.MimeType, cacheControl, errcode.MinigameCoverNotFound, "小游戏封面图标")
}

func (h *minigameHandlers) handleServeOverrideAsset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	slotKey := r.PathValue("slotKey")
	resolved, err := h.minigames.ResolveOverrideAsset(id, slotKey)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	applyMinigameSandboxHeaders(w, r, resolved.GameID, false)
	reqV := strings.TrimSpace(r.URL.Query().Get("v"))
	cacheControl := versionedCacheControl(reqV != "" && reqV == resolved.VersionTag)
	serveStaticMediaFile(w, r, h.logger, resolved.Path, resolved.MimeType, cacheControl, errcode.MinigameOverrideNotFound, "小游戏素材槽位")
}

func (h *minigameHandlers) handlePublicListMinigames(w http.ResponseWriter, r *http.Request) {
	modelID := h.resolveModelScope(r)
	resp, err := h.minigames.ListGames(r.Context(), modelID, false)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *minigameHandlers) handleReportScore(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req protocol.ReportMinigameScoreRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	resp, err := h.minigames.ReportScore(r.Context(), id, req)
	if err != nil {
		h.writeMinigameError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "minigames_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, resp)
}
