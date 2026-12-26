package transport

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync/atomic"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/protocol"
)

type requestIDCtxKey struct{}

func requestIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDCtxKey{}).(string); ok {
		return v
	}
	return ""
}

// newMountedSPAHandler serves a standalone SPA build safely under mountPrefix ("" for Player root, "/studio" for Studio)
// while ensuring /api/* and /ws/* never fall back to index.html and symlinks cannot escape distDir.
func newMountedSPAHandler(mountPrefix, distDir string, logger *slog.Logger) http.Handler {
	prefix := strings.TrimRight(strings.TrimSpace(mountPrefix), "/")
	absRoot, err := filepath.Abs(filepath.Clean(distDir))
	if err != nil {
		return nil
	}
	evalRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil
	}
	indexCandidate := filepath.Join(evalRoot, "index.html")
	indexPath, err := filepath.EvalSymlinks(indexCandidate)
	if err != nil {
		return nil
	}
	if idxRel, relErr := filepath.Rel(evalRoot, indexPath); relErr != nil || idxRel == ".." || strings.HasPrefix(idxRel, ".."+string(os.PathSeparator)) {
		return nil
	}
	info, err := os.Stat(indexPath)
	if err != nil || info.IsDir() {
		return nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawPath := r.URL.Path
		if prefix == "" {
			if rawPath == "/api" || strings.HasPrefix(rawPath, "/api/") ||
				rawPath == "/ws" || strings.HasPrefix(rawPath, "/ws/") ||
				rawPath == "/studio" || strings.HasPrefix(rawPath, "/studio/") ||
				rawPath == "/minigames" || strings.HasPrefix(rawPath, "/minigames/") {
				http.NotFound(w, r)
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeCodedError(w, logger, errcode.MethodNotAllowed, "")
			return
		}

		subPath := rawPath
		if prefix != "" {
			if rawPath == prefix {
				target := prefix + "/"
				if r.URL.RawQuery != "" {
					target += "?" + r.URL.RawQuery
				}
				http.Redirect(w, r, target, http.StatusFound)
				return
			}
			if !strings.HasPrefix(rawPath, prefix+"/") {
				http.NotFound(w, r)
				return
			}
			subPath = strings.TrimPrefix(rawPath, prefix)
		}

		if strings.Contains(subPath, "\\") || hasRawParentSegment(subPath) {
			writeCodedError(w, logger, errcode.InvalidPath, "")
			return
		}
		cleaned := path.Clean("/" + subPath)
		rel := strings.TrimPrefix(cleaned, "/")
		if rel != "" && !hasRawParentSegment(rel) {
			candidate := filepath.Join(evalRoot, filepath.FromSlash(rel))
			if resolved, evalErr := filepath.EvalSymlinks(candidate); evalErr == nil {
				if relCheck, relErr := filepath.Rel(evalRoot, resolved); relErr == nil && relCheck != ".." && !strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) {
					if st, stErr := os.Stat(resolved); stErr == nil && !st.IsDir() {
						w.Header().Set("X-Content-Type-Options", "nosniff")
						if strings.HasPrefix(cleaned, "/assets/") {
							w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
						} else if strings.HasPrefix(cleaned, "/vendor/") {
							w.Header().Set("Cache-Control", "public, max-age=86400")
						}
						http.ServeFile(w, r, resolved)
						return
					}
				}
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, indexPath)
	})
}

func hasRawParentSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

type statusTrackingWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *statusTrackingWriter) WriteHeader(code int) {
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusTrackingWriter) Write(p []byte) (int, error) {
	w.wroteHeader = true
	return w.ResponseWriter.Write(p)
}

func (w *statusTrackingWriter) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

func (w *statusTrackingWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func localSecurityMiddleware(logger *slog.Logger, next http.Handler) http.Handler {
	var reqCounter atomic.Uint64
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := sanitizeRequestID(r.Header.Get("X-Request-Id"))
		if reqID == "" {
			reqID = formatRequestID(reqCounter.Add(1))
		}
		w.Header().Set("X-Request-Id", reqID)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-site")

		tw := &statusTrackingWriter{ResponseWriter: w}
		r = r.WithContext(context.WithValue(r.Context(), requestIDCtxKey{}, reqID))

		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("panic recovered in http handler", "requestId", reqID, "path", r.URL.Path, "panic", rec, "stack", string(debug.Stack()))
				if !tw.wroteHeader {
					writeCodedError(tw, logger, errcode.InternalError, "")
				}
			}
		}()

		if !isLoopbackHostHeader(r.Host) {
			logger.Warn("rejected non-loopback host header", "requestId", reqID, "host", r.Host)
			writeCodedError(tw, logger, errcode.ForbiddenHost, "")
			return
		}

		// Reject non-loopback non-null Origin on /minigames/* read-only routes to block external sites from probing/loading local assets.
		isMinigameRoute := r.URL.Path == "/minigames" || strings.HasPrefix(r.URL.Path, "/minigames/")
		if isMinigameRoute {
			if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && origin != "null" && !isLoopbackOrigin(origin) {
				logger.Warn("rejected external origin on minigame asset", "requestId", reqID, "origin", origin, "path", r.URL.Path)
				writeCodedError(tw, logger, errcode.ForbiddenOrigin, "拒绝外部来源访问本地小游戏资源")
				return
			}
		}

		// Block cross-site browser requests on all API/WS and write endpoints; allow top-level GET/HEAD document navigation to SPA pages
		// (excluding /minigames/*) and read-only non-document GET/HEAD subresource fetches under /minigames/* from opaque-origin sandboxed iframes.
		if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
			isAPIRoute := r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/ws" || strings.HasPrefix(r.URL.Path, "/ws/")
			isTopLevelNav := !isMinigameRoute && (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.EqualFold(r.Header.Get("Sec-Fetch-Mode"), "navigate")
			fetchDest := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest")))
			isMinigameSubresource := isMinigameRoute &&
				(r.Method == http.MethodGet || r.Method == http.MethodHead) &&
				fetchDest != "document" &&
				fetchDest != "empty"
			if isMinigameSubresource {
				if referer := strings.TrimSpace(r.Header.Get("Referer")); referer != "" && !isLoopbackOrigin(referer) {
					logger.Warn("rejected cross-site minigame static fetch with external referer", "requestId", reqID, "path", r.URL.Path)
					writeCodedError(tw, logger, errcode.CSRFBlocked, "")
					return
				}
			}
			if isAPIRoute || (!isTopLevelNav && !isMinigameSubresource) {
				logger.Warn("rejected cross-site fetch", "requestId", reqID, "method", r.Method, "path", r.URL.Path)
				writeCodedError(tw, logger, errcode.CSRFBlocked, "")
				return
			}
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
				if !isLoopbackOrigin(origin) {
					logger.Warn("rejected non-loopback origin", "requestId", reqID, "origin", origin)
					writeCodedError(tw, logger, errcode.ForbiddenOrigin, "拒绝非本机来源的写请求")
					return
				}
			} else if referer := strings.TrimSpace(r.Header.Get("Referer")); referer != "" && !isLoopbackOrigin(referer) {
				logger.Warn("rejected non-loopback referer", "requestId", reqID)
				writeCodedError(tw, logger, errcode.ForbiddenReferer, "")
				return
			}
		}

		next.ServeHTTP(tw, r)
	})
}

func sanitizeRequestID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 64 {
		return ""
	}
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			continue
		}
		return ""
	}
	return trimmed
}

func normalizeHostHeader(hostHeader string) string {
	if hostHeader == "" {
		return ""
	}
	host := hostHeader
	if h, _, err := net.SplitHostPort(hostHeader); err == nil {
		host = h
	} else {
		host = strings.Trim(hostHeader, "[]")
	}
	return strings.ToLower(strings.TrimSpace(host))
}

func isLoopbackHostHeader(hostHeader string) bool {
	lower := normalizeHostHeader(hostHeader)
	return lower == "localhost" || lower == "127.0.0.1" || lower == "::1"
}

func isLoopbackOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
		return false
	}
	return isLoopbackHostHeader(parsed.Host)
}

func formatRequestID(n uint64) string {
	const digits = "0123456789abcdef"
	var buf [20]byte
	i := len(buf)
	if n == 0 {
		return "req-0"
	}
	for n > 0 {
		i--
		buf[i] = digits[n&0xf]
		n >>= 4
	}
	return "req-" + string(buf[i:])
}

func writeJSON(w http.ResponseWriter, logger *slog.Logger, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		logger.Error("failed to encode json response", "error", err)
	}
}

func writeCodedError(w http.ResponseWriter, logger *slog.Logger, code errcode.Code, msgOverride string) {
	def := errcode.MustLookup(code)
	msg := def.DefaultMessage
	if msgOverride != "" {
		msg = msgOverride
	}
	writeError(w, logger, def.HTTPStatus, string(def.Code), msg)
}

func writeCodedErrorWithStatus(w http.ResponseWriter, logger *slog.Logger, status int, code errcode.Code, msgOverride string) {
	def := errcode.MustLookup(code)
	if status < 400 || status > 599 {
		status = def.HTTPStatus
	}
	msg := def.DefaultMessage
	if msgOverride != "" {
		msg = msgOverride
	}
	writeError(w, logger, status, string(def.Code), msg)
}

func writeError(w http.ResponseWriter, logger *slog.Logger, status int, code, msg string) {
	writeJSON(w, logger, status, protocol.ErrorResponse{
		Error: protocol.ErrorBody{
			Code:    code,
			Message: msg,
		},
	})
}
