//go:build windows

package desktopshell

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unsafe"
)

const petGazeMinInterval = 33 * time.Millisecond

type petShellStatusPayload struct {
	FullscreenFade     bool    `json:"fullscreenFade"`
	ClickThroughLocked bool    `json:"clickThroughLocked"`
	CtrlOverride       bool    `json:"ctrlOverride"`
	ScreenNormX        float64 `json:"screenNormX"`
}

type petPresenceState struct {
	hitMu                 sync.RWMutex
	hitRects              []hitRect
	lockExpand            bool
	clickThrough          bool
	fullscreenFadeEnabled bool
	clickThroughLocked    bool
	fullscreenFaded       bool
	lastFullscreenCheckAt time.Time
	shellStatusSynced     bool
	lastShellStatus       petShellStatusPayload
	lastGazeX             float64
	lastGazeY             float64
	lastGazeSent          time.Time
	hasLastGaze           bool
}

func newPetPresenceState(fullscreenFade, clickThroughLock bool) petPresenceState {
	return petPresenceState{
		fullscreenFadeEnabled: fullscreenFade,
		clickThroughLocked:    clickThroughLock,
	}
}

func (p *petPresenceState) updateHitRects(rects []hitRect, lockExpand bool) {
	copied := make([]hitRect, len(rects))
	copy(copied, rects)
	p.hitMu.Lock()
	p.hitRects = copied
	p.lockExpand = lockExpand
	p.hitMu.Unlock()
}

func (p *petPresenceState) snapshotHitRects() ([]hitRect, bool) {
	p.hitMu.RLock()
	rects := p.hitRects
	lockExpand := p.lockExpand
	p.hitMu.RUnlock()
	return rects, lockExpand
}

func (p *petPresenceState) evaluateInteract(
	insideWin bool,
	clientPt winPoint,
	hasClientPt bool,
	winW, winH int32,
	dpiScale float64,
	peeking bool,
	rightCtrlHeld bool,
) (effectiveInteract, ctrlOverride bool) {
	rects, _ := p.snapshotHitRects()
	shouldInteract := false
	if insideWin && hasClientPt {
		logicalW := float64(winW) / dpiScale
		logicalH := float64(winH) / dpiScale
		if peeking {
			shouldInteract = pointInPeekWakeBand(clientPt.Y, dpiScale, rects, logicalH)
		} else {
			shouldInteract = pointInHitRects(clientPt.X, clientPt.Y, dpiScale, rects, logicalW, logicalH)
		}
	}
	ctrlOverride = p.clickThroughLocked && rightCtrlHeld
	effectiveInteract = shouldInteract && (!p.clickThroughLocked || ctrlOverride)
	return effectiveInteract, ctrlOverride
}

func (p *petPresenceState) invalidateShellStatus() {
	p.shellStatusSynced = false
}

func (p *petPresenceState) nextShellStatusPayload(work, stageRC winRect, ctrlOverride bool) (petShellStatusPayload, bool) {
	stageL, stageW := stageRC.Left, stageRC.Right-stageRC.Left
	next := petShellStatusPayload{
		FullscreenFade:     p.fullscreenFaded,
		ClickThroughLocked: p.clickThroughLocked,
		CtrlOverride:       ctrlOverride,
		ScreenNormX:        ComputeScreenNormX(stageL, stageW, work),
	}
	if p.shellStatusSynced &&
		next.FullscreenFade == p.lastShellStatus.FullscreenFade &&
		next.ClickThroughLocked == p.lastShellStatus.ClickThroughLocked &&
		next.CtrlOverride == p.lastShellStatus.CtrlOverride {
		return petShellStatusPayload{}, false
	}
	p.shellStatusSynced = true
	p.lastShellStatus = next
	return next, true
}

func (p *petPresenceState) nextGazeUpdate(now time.Time, cursor winPoint, stageRC winRect) (nx, ny float64, send bool) {
	if !p.lastGazeSent.IsZero() && now.Sub(p.lastGazeSent) < petGazeMinInterval {
		return 0, 0, false
	}
	nx, ny, ok := computeNormalizedGaze(cursor.X, cursor.Y, stageRC)
	if !ok {
		return 0, 0, false
	}
	if p.hasLastGaze && math.Abs(nx-p.lastGazeX) <= 0.015 && math.Abs(ny-p.lastGazeY) <= 0.015 {
		return 0, 0, false
	}
	p.lastGazeX = nx
	p.lastGazeY = ny
	p.lastGazeSent = now
	p.hasLastGaze = true
	return nx, ny, true
}

// pointInHitRects maps physical client pixels back to logical CSS coordinates using dpiScale
// and returns true if the cursor hits any interactive pet region (body, bubble, menu, modal).
func pointInHitRects(clientX, clientY int32, dpiScale float64, rects []hitRect, logicalW, logicalH float64) bool {
	scale := normalizeEdgeDpiScale(dpiScale)
	cssX := float64(clientX) / scale
	cssY := float64(clientY) / scale
	if len(rects) == 0 {
		// Safe fallback zone over the lower-center character body while Live2D is still booting.
		w := logicalW
		if w <= 0 {
			w = 460
		}
		h := logicalH
		if h <= 0 {
			h = 620
		}
		return cssX >= w*0.22 && cssX <= w*0.78 && cssY >= h*0.30 && cssY <= h*0.97
	}
	for _, r := range rects {
		if cssX >= r.X && cssX <= r.X+r.W && cssY >= r.Y && cssY <= r.Y+r.H {
			return true
		}
	}
	return false
}

func computeNormalizedGaze(cursorX, cursorY int32, rect winRect) (nx, ny float64, valid bool) {
	w := float64(rect.Right - rect.Left)
	h := float64(rect.Bottom - rect.Top)
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}
	centerX := float64(rect.Left) + w*0.5
	centerY := float64(rect.Top) + h*0.52
	radius := math.Max(w, h) * 1.4
	dx := (float64(cursorX) - centerX) / radius
	dy := (float64(cursorY) - centerY) / radius
	if dx < -1 {
		dx = -1
	} else if dx > 1 {
		dx = 1
	}
	if dy < -1 {
		dy = -1
	} else if dy > 1 {
		dy = 1
	}
	return dx, dy, true
}

func isShellWindowClass(className string) bool {
	switch strings.TrimSpace(className) {
	case "Progman",
		"WorkerW",
		"Shell_TrayWnd",
		"Shell_SecondaryTrayWnd",
		"NotifyIconOverflowWindow",
		"TopLevelWindowForOverflowXamlIsland",
		"XamlExplorerHostIslandWindow",
		"Windows.UI.Input.InputSite.WindowClass",
		"Shell_InputSwitchTopLevelWindow",
		"Windows.UI.Core.CoreWindow":
		return true
	default:
		return false
	}
}

// IsRectFullscreen reports whether a foreground window rectangle covers essentially the entire
// monitor bounds (e.g., borderless/exclusive fullscreen video or game), ignoring the desktop shell,
// the pet window itself, and ordinary maximized titled desktop windows (even with auto-hide taskbar).
func IsRectFullscreen(rc, monRect winRect, className string, isOwnWindow, isMaximizedTitled bool) bool {
	if isOwnWindow || isMaximizedTitled || isShellWindowClass(className) {
		return false
	}
	monW := monRect.Right - monRect.Left
	monH := monRect.Bottom - monRect.Top
	if monW <= 0 || monH <= 0 || rc.Right <= rc.Left || rc.Bottom <= rc.Top {
		return false
	}
	return rc.Left <= monRect.Left+2 &&
		rc.Top <= monRect.Top+2 &&
		rc.Right >= monRect.Right-2 &&
		rc.Bottom >= monRect.Bottom-2
}

func (a *desktopApp) setHitRects(rects []hitRect, lockExpand bool, vb *PetVisualBounds) {
	a.presence.updateHitRects(rects, lockExpand)
	if lockExpand && a.edge.dockSide != edgeDockNone && (a.edge.peeking || a.edge.hasAnimTarget) {
		a.edge.lastInteractAt = time.Now()
		a.restoreFromPeek(false)
		a.syncEdgeState()
	}
	if a.layout.updateVisualBounds(vb) && a.isCompanionPanelOpen() {
		a.reanchorCompanionPanelToPet()
	}
}

func (a *desktopApp) setClickThrough(next bool) {
	if !a.transparentPet || a.hwnd == 0 || a.presence.clickThrough == next {
		return
	}
	ex, _, _ := procGetWindowLongPtrW.Call(a.hwnd, gwlExStyle)
	if next {
		ex |= wsExTransparent | wsExLayered
	} else {
		ex = (ex &^ wsExTransparent) | wsExLayered
	}
	// Avoid SWP_FRAMECHANGED here: SetWindowLongPtrW(GWL_EXSTYLE) updates WS_EX_TRANSPARENT
	// hit-testing immediately on Win10/11 without forcing DWM non-client frame recalculation flashes.
	_, _, _ = procSetWindowLongPtrW.Call(a.hwnd, gwlExStyle, ex)
	a.presence.clickThrough = next
	if next {
		a.evalNonFatal("window.__muxiaokuiPetHover&&window.__muxiaokuiPetHover(false);")
	}
}

func (a *desktopApp) stepClickThrough(cursor winPoint, rc winRect, winW, winH int32, dpiScale float64) (effectiveInteract, ctrlOverride bool) {
	insideWin := cursor.X >= rc.Left && cursor.X < rc.Right && cursor.Y >= rc.Top && cursor.Y < rc.Bottom
	clientPt := cursor
	hasClientPt := false
	if insideWin {
		if r, _, _ := procScreenToClient.Call(a.hwnd, uintptr(unsafe.Pointer(&clientPt))); r != 0 {
			hasClientPt = true
		}
	}
	rightCtrlHeld := a.presence.clickThroughLocked && isRightCtrlHeld()
	effectiveInteract, ctrlOverride = a.presence.evaluateInteract(
		insideWin,
		clientPt,
		hasClientPt,
		winW,
		winH,
		dpiScale,
		a.edge.peeking,
		rightCtrlHeld,
	)
	a.setClickThrough(!effectiveInteract)
	return effectiveInteract, ctrlOverride
}

func (a *desktopApp) stepFullscreenFade(now time.Time, monRect winRect) {
	if a.presence.fullscreenFadeEnabled {
		if now.Sub(a.presence.lastFullscreenCheckAt) >= 400*time.Millisecond {
			a.presence.lastFullscreenCheckAt = now
			a.presence.fullscreenFaded = isForegroundFullscreen(a.hwnd, monRect)
		}
	} else {
		a.presence.fullscreenFaded = false
	}
}

func (a *desktopApp) syncShellStatus(work, rc winRect, ctrlOverride bool) {
	if !a.navReady || a.webview == nil {
		return
	}
	next, shouldSend := a.presence.nextShellStatusPayload(work, rc, ctrlOverride)
	if !shouldSend {
		return
	}
	raw, err := json.Marshal(next)
	if err != nil {
		// Roll back synced flag so a transient failure retries on the next tick.
		a.presence.invalidateShellStatus()
		return
	}
	a.evalNonFatal("window.__muxiaokuiPetShellStatus&&window.__muxiaokuiPetShellStatus(" + string(raw) + ");")
}

func (a *desktopApp) stepCrossScreenGaze(cursor winPoint, rc winRect) {
	if !a.navReady || a.webview == nil {
		return
	}
	if nx, ny, send := a.presence.nextGazeUpdate(time.Now(), cursor, rc); send {
		a.evalNonFatal(fmt.Sprintf("window.__muxiaokuiPetGaze&&window.__muxiaokuiPetGaze(%.4f,%.4f);", nx, ny))
	}
}
