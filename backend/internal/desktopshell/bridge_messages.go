//go:build windows

package desktopshell

import (
	"encoding/json"
	"log/slog"
	"math"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

const (
	openPlayerDebounce = 1500 * time.Millisecond
	openLogsDebounce   = 800 * time.Millisecond
	maxPetHitRects     = 64
)

// isLoopbackHTTPURL strictly validates a non-empty http/https URL pointing to local loopback without userinfo.
func isLoopbackHTTPURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.User != nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// extractLoopbackOrigin returns canonical "scheme://host:port" for an http/https loopback URL.
func extractLoopbackOrigin(raw string) (string, bool) {
	if !isLoopbackHTTPURL(raw) {
		return "", false
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return scheme + "://" + net.JoinHostPort(host, port), true
}

// isLoopbackNavigationURI validates whether a WebView2 document URI belongs to local loopback.
func isLoopbackNavigationURI(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	if strings.EqualFold(trimmed, "about:blank") {
		return true
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "blob:") {
		return isLoopbackHTTPURL(trimmed[len("blob:"):])
	}
	return isLoopbackHTTPURL(trimmed)
}

func buildInitScript(spec modeSpec) string {
	if spec.AllowOpenPlayerBridge {
		return `(() => {
		Object.defineProperty(window, "__MUXIAOKUI_DESKTOP__", {
			value: Object.freeze({ runtime: "webview2", aec3: true, mode: "studio", transparent: false }),
			writable: false,
			configurable: false,
		});
		window.open = () => null;
		document.addEventListener("click", (ev) => {
			const el = ev.target && typeof ev.target.closest === "function" ? ev.target.closest("a[href]") : null;
			if (!el) return;
			try {
				const u = new URL(el.href, window.location.href);
				if (u.protocol === "blob:") {
					if (u.origin === window.location.origin && el.hasAttribute("download") && el.target !== "_blank") return;
					ev.preventDefault();
					return;
				}
				const okProto = u.protocol === "http:" || u.protocol === "https:";
				const okHost = u.hostname === "127.0.0.1" || u.hostname === "localhost" || u.hostname === "::1" || u.hostname === "[::1]";
				if (okProto && okHost && el.target === "_blank" && (u.pathname === "/" || u.pathname === "")) {
					ev.preventDefault();
					if (window.chrome?.webview?.postMessage) window.chrome.webview.postMessage("open-player");
					return;
				}
				if (!okProto || !okHost || el.target === "_blank") ev.preventDefault();
			} catch {
				ev.preventDefault();
			}
		}, true);
	})();`
	}
	return `(() => {
		Object.defineProperty(window, "__MUXIAOKUI_DESKTOP__", {
			value: Object.freeze({ runtime: "webview2", aec3: true, mode: "pet", transparent: true, topmost: true }),
			writable: false,
			configurable: false,
		});
		window.open = () => null;
		document.addEventListener("click", (ev) => {
			const el = ev.target && typeof ev.target.closest === "function" ? ev.target.closest("a[href]") : null;
			if (!el) return;
			try {
				const u = new URL(el.href, window.location.href);
				if (u.protocol === "blob:") {
					if (u.origin === window.location.origin && el.hasAttribute("download") && el.target !== "_blank") return;
					ev.preventDefault();
					return;
				}
				const okProto = u.protocol === "http:" || u.protocol === "https:";
				const okHost = u.hostname === "127.0.0.1" || u.hostname === "localhost" || u.hostname === "::1" || u.hostname === "[::1]";
				if (!okProto || !okHost || el.target === "_blank") ev.preventDefault();
			} catch {
				ev.preventDefault();
			}
		}, true);
	})();`
}

type hitRect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

type petBridgeMessage struct {
	Type                  string           `json:"type"`
	Rects                 []hitRect        `json:"rects,omitempty"`
	LockExpand            bool             `json:"lockExpand,omitempty"`
	VisualBounds          *PetVisualBounds `json:"visualBounds,omitempty"`
	Value                 *bool            `json:"value,omitempty"`
	EdgeSnap              *bool            `json:"edgeSnap,omitempty"`
	EdgePeek              *bool            `json:"edgePeek,omitempty"`
	PanelKind             string           `json:"panel,omitempty"`
	AnchorY               *int             `json:"anchorY,omitempty"`
	PreferSide            string           `json:"preferSide,omitempty"`
	PanelFocus            *bool            `json:"focus,omitempty"`
	ExpandDirection       string           `json:"direction,omitempty"`
	ExpandSeq             *int             `json:"seq,omitempty"`
	StageWidth            *int             `json:"width,omitempty"`
	StageHeight           *int             `json:"height,omitempty"`
	FullscreenFadeEnabled *bool            `json:"fullscreenFadeEnabled,omitempty"`
	ClickThroughLocked    *bool            `json:"clickThroughLocked,omitempty"`
	ChaseEnabled          *bool            `json:"enabled,omitempty"`
	SessionID             string           `json:"sessionId,omitempty"`
	ChaseSpeed            *float64         `json:"speed,omitempty"`
	CatchRadius           *float64         `json:"catchRadius,omitempty"`
	CursorImage           string           `json:"cursorImage,omitempty"`
	MoveID                string           `json:"moveId,omitempty"`
	MoveMode              string           `json:"mode,omitempty"`
	MoveMotionStyle       string           `json:"motionStyle,omitempty"`
	MoveDurationMS        *int             `json:"durationMs,omitempty"`
	MinDistance           *float64         `json:"minDistance,omitempty"`
	MaxDistance           *float64         `json:"maxDistance,omitempty"`
	URL                   string           `json:"url,omitempty"`
}

func isAllowedStudioBridgeMessage(mode LaunchMode, expectedBaseURL, sourceURI, message string) bool {
	if mode != ModeStudio || message != "open-player" {
		return false
	}
	expectedOrigin, okExp := extractLoopbackOrigin(expectedBaseURL)
	srcOrigin, okSrc := extractLoopbackOrigin(sourceURI)
	if !okExp || !okSrc || srcOrigin != expectedOrigin {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(sourceURI))
	if err != nil {
		return false
	}
	return u.Path == "/studio" || strings.HasPrefix(u.Path, "/studio/")
}

func parsePetBridgeMessage(mode LaunchMode, expectedBaseURL, sourceURI, raw string) (petBridgeMessage, bool) {
	if mode != ModePlayer {
		return petBridgeMessage{}, false
	}
	expectedOrigin, okExp := extractLoopbackOrigin(expectedBaseURL)
	srcOrigin, okSrc := extractLoopbackOrigin(sourceURI)
	if !okExp || !okSrc || srcOrigin != expectedOrigin {
		return petBridgeMessage{}, false
	}
	if srcURL, uErr := url.Parse(strings.TrimSpace(sourceURI)); uErr != nil || srcURL.Path == "/studio" || strings.HasPrefix(srcURL.Path, "/studio/") {
		return petBridgeMessage{}, false
	}
	if len(raw) == 0 || len(raw) > 16*1024 {
		return petBridgeMessage{}, false
	}
	var msg petBridgeMessage
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		return petBridgeMessage{}, false
	}
	switch msg.Type {
	case "pet-drag-start", "pet-quit", "pet-open-logs":
		return msg, true
	case "pet-open-url":
		return msg, isAllowedExternalURL(msg.URL)
	case "pet-set-topmost":
		return msg, msg.Value != nil
	case "pet-set-edge-habits":
		return msg, msg.EdgeSnap != nil || msg.EdgePeek != nil
	case "pet-set-shell-behaviors":
		return msg, msg.FullscreenFadeEnabled != nil || msg.ClickThroughLocked != nil
	case "pet-panel-open":
		if !isValidCompanionPanelKind(msg.PanelKind) || msg.StageWidth == nil || msg.StageHeight == nil {
			return petBridgeMessage{}, false
		}
		if *msg.StageWidth < minCompanionPanelLogicalW || *msg.StageWidth > maxCompanionPanelLogicalW ||
			*msg.StageHeight < minCompanionPanelLogicalH || *msg.StageHeight > maxCompanionPanelLogicalH {
			return petBridgeMessage{}, false
		}
		if !isValidPanelDirection(msg.ExpandDirection) || !isValidPanelPreferSide(msg.PreferSide) {
			return petBridgeMessage{}, false
		}
		if msg.AnchorY != nil && (*msg.AnchorY < minAnchorYLogical || *msg.AnchorY > maxAnchorYLogical) {
			return petBridgeMessage{}, false
		}
		if msg.VisualBounds != nil && !isValidPetVisualBounds(msg.VisualBounds) {
			return petBridgeMessage{}, false
		}
		if msg.ExpandSeq != nil && *msg.ExpandSeq < 0 {
			return petBridgeMessage{}, false
		}
		return msg, true
	case "pet-panel-resize":
		if msg.StageWidth == nil || msg.StageHeight == nil {
			return petBridgeMessage{}, false
		}
		if *msg.StageWidth < minCompanionPanelLogicalW || *msg.StageWidth > maxCompanionPanelLogicalW ||
			*msg.StageHeight < minCompanionPanelLogicalH || *msg.StageHeight > maxCompanionPanelLogicalH {
			return petBridgeMessage{}, false
		}
		return msg, msg.ExpandSeq == nil || *msg.ExpandSeq >= 0
	case "pet-panel-close":
		return msg, msg.ExpandSeq == nil || *msg.ExpandSeq >= 0
	case "pet-set-stage-size":
		if msg.StageWidth == nil || msg.StageHeight == nil {
			return petBridgeMessage{}, false
		}
		if *msg.StageWidth < minPetStageLogicalW || *msg.StageWidth > maxPetStageLogicalW ||
			*msg.StageHeight < minPetStageLogicalH || *msg.StageHeight > maxPetStageLogicalH {
			return petBridgeMessage{}, false
		}
		return msg, true
	case "pet-set-chase-mode":
		if msg.ChaseEnabled == nil {
			return petBridgeMessage{}, false
		}
		if msg.ChaseSpeed != nil && (math.IsNaN(*msg.ChaseSpeed) || math.IsInf(*msg.ChaseSpeed, 0) || *msg.ChaseSpeed < chaseMinSpeedLogical || *msg.ChaseSpeed > chaseMaxSpeedLogical) {
			return petBridgeMessage{}, false
		}
		if msg.CatchRadius != nil && (math.IsNaN(*msg.CatchRadius) || math.IsInf(*msg.CatchRadius, 0) || *msg.CatchRadius < chaseMinCatchRadiusLogical || *msg.CatchRadius > chaseMaxCatchRadiusLogical) {
			return petBridgeMessage{}, false
		}
		return msg, len(msg.SessionID) <= 96 && len(msg.CursorImage) <= 256
	case "pet-set-move-mode":
		return msg, isValidMoveBridgeMessage(msg)
	case "pet-hit-rects":
		if len(msg.Rects) > maxPetHitRects || (msg.VisualBounds != nil && !isValidPetVisualBounds(msg.VisualBounds)) {
			return petBridgeMessage{}, false
		}
		filtered := make([]hitRect, 0, len(msg.Rects))
		for _, r := range msg.Rects {
			if isFinitePositiveRect(r) {
				filtered = append(filtered, r)
			}
		}
		msg.Rects = filtered
		return msg, true
	default:
		return petBridgeMessage{}, false
	}
}

func isFinitePositiveRect(r hitRect) bool {
	return !math.IsNaN(r.X) && !math.IsInf(r.X, 0) &&
		!math.IsNaN(r.Y) && !math.IsInf(r.Y, 0) &&
		!math.IsNaN(r.W) && !math.IsInf(r.W, 0) &&
		!math.IsNaN(r.H) && !math.IsInf(r.H, 0) &&
		r.W > 0 && r.H > 0
}

type petBridgeHandler interface {
	setHitRects(rects []hitRect, lockExpand bool, vb *PetVisualBounds)
	startDrag()
	setTopmost(topmost bool)
	setEdgeHabits(edgeSnap, edgePeek *bool)
	setShellBehaviors(fullscreenFade, clickThroughLock *bool)
	openCompanionPanel(req PanelOpenRequest)
	resizeCompanionPanel(logicalW, logicalH, seq int)
	closeCompanionPanel(seq int)
	setStageSize(logicalW, logicalH int)
	setChaseMode(enabled bool, sessionID string, speedLogical, catchRadiusLogical float64, cursorImageRel string)
	setMoveMode(enabled bool, cfg PetMoveConfig)
	openLogs()
	openExternalURL(rawURL string)
	requestQuit()
}

func optInt(p *int, fallback int) int {
	if p != nil {
		return *p
	}
	return fallback
}

func optFloat(p *float64, fallback float64) float64 {
	if p != nil {
		return *p
	}
	return fallback
}

func dispatchPetBridgeMessage(parsed petBridgeMessage, h petBridgeHandler) {
	if h == nil {
		return
	}
	switch parsed.Type {
	case "pet-hit-rects":
		h.setHitRects(parsed.Rects, parsed.LockExpand, parsed.VisualBounds)
	case "pet-drag-start":
		h.startDrag()
	case "pet-set-topmost":
		h.setTopmost(*parsed.Value)
	case "pet-set-edge-habits":
		h.setEdgeHabits(parsed.EdgeSnap, parsed.EdgePeek)
	case "pet-set-shell-behaviors":
		h.setShellBehaviors(parsed.FullscreenFadeEnabled, parsed.ClickThroughLocked)
	case "pet-panel-open":
		focus := true
		if parsed.PanelFocus != nil {
			focus = *parsed.PanelFocus
		}
		h.openCompanionPanel(PanelOpenRequest{
			Panel:        parsed.PanelKind,
			Direction:    parsed.ExpandDirection,
			Width:        *parsed.StageWidth,
			Height:       *parsed.StageHeight,
			AnchorY:      parsed.AnchorY,
			PreferSide:   parsed.PreferSide,
			Focus:        focus,
			Seq:          optInt(parsed.ExpandSeq, -1),
			VisualBounds: parsed.VisualBounds,
		})
	case "pet-panel-resize":
		h.resizeCompanionPanel(*parsed.StageWidth, *parsed.StageHeight, optInt(parsed.ExpandSeq, -1))
	case "pet-panel-close":
		h.closeCompanionPanel(optInt(parsed.ExpandSeq, -1))
	case "pet-set-stage-size":
		h.setStageSize(*parsed.StageWidth, *parsed.StageHeight)
	case "pet-set-chase-mode":
		h.setChaseMode(
			*parsed.ChaseEnabled,
			parsed.SessionID,
			optFloat(parsed.ChaseSpeed, chaseDefaultSpeedLogical),
			optFloat(parsed.CatchRadius, chaseDefaultCatchRadiusLogical),
			parsed.CursorImage,
		)
	case "pet-set-move-mode":
		mode := parsed.MoveMode
		if mode == "" {
			mode = MoveModeHorizontal
		}
		dir := parsed.ExpandDirection
		if mode == MoveModePlane2D {
			dir = ""
		} else if dir == "" {
			dir = MoveDirectionRandom
		}
		durMS := moveDefaultDurationMS
		if parsed.MoveDurationMS != nil && *parsed.MoveDurationMS > 0 {
			durMS = *parsed.MoveDurationMS
		}
		h.setMoveMode(*parsed.ChaseEnabled, PetMoveConfig{
			MoveID:             parsed.MoveID,
			Mode:               mode,
			Direction:          dir,
			MotionStyle:        normalizeMoveMotionStyle(parsed.MoveMotionStyle),
			SpeedLogical:       optFloat(parsed.ChaseSpeed, moveDefaultSpeedLogical),
			DurationMS:         durMS,
			MinDistanceLogical: parsed.MinDistance,
			MaxDistanceLogical: parsed.MaxDistance,
		})
	case "pet-open-logs":
		h.openLogs()
	case "pet-open-url":
		h.openExternalURL(parsed.URL)
	case "pet-quit":
		h.requestQuit()
	}
}

func wireBridgeMessageCallback(
	cr *edge.Chromium,
	spec modeSpec,
	targetURL string,
	logger *slog.Logger,
	onOpenPlayer func(),
	handler petBridgeHandler,
) {
	if spec.AllowOpenPlayerBridge {
		var openMu sync.Mutex
		var lastOpen time.Time
		cr.MessageCallback = func(message string, _ *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
			if args == nil {
				logger.Warn("ignored webview bridge message with nil args", "mode", spec.Mode)
				return
			}
			src, sErr := args.GetSource()
			if sErr != nil || strings.TrimSpace(src) == "" {
				logger.Warn("ignored webview bridge message without verified source", "mode", spec.Mode, "error", sErr)
				return
			}
			if !isAllowedStudioBridgeMessage(spec.Mode, targetURL, src, message) {
				logger.Warn("ignored unauthorized webview bridge message", "mode", spec.Mode, "source", src)
				return
			}
			openMu.Lock()
			if time.Since(lastOpen) < openPlayerDebounce {
				openMu.Unlock()
				return
			}
			lastOpen = time.Now()
			openMu.Unlock()
			if onOpenPlayer != nil {
				onOpenPlayer()
			}
		}
		return
	}
	if spec.AllowPetBridge {
		cr.MessageCallback = func(message string, _ *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
			if args == nil {
				logger.Warn("ignored pet bridge message with nil args", "mode", spec.Mode)
				return
			}
			src, sErr := args.GetSource()
			if sErr != nil || strings.TrimSpace(src) == "" {
				logger.Warn("ignored pet bridge message without verified source", "mode", spec.Mode, "error", sErr)
				return
			}
			parsed, ok := parsePetBridgeMessage(spec.Mode, targetURL, src, message)
			if !ok {
				logger.Warn("ignored unauthorized pet bridge message", "source", src)
				return
			}
			dispatchPetBridgeMessage(parsed, handler)
		}
	}
}
