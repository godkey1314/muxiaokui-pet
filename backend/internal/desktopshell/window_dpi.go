//go:build windows

package desktopshell

import (
	"math"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

func queryEffectiveScale(hwnd uintptr, controller3 *edge.ICoreWebView2Controller3) float64 {
	if controller3 != nil {
		if scale, err := controller3.GetRasterizationScale(); err == nil && scale >= 0.5 && scale <= 5.0 && !math.IsNaN(scale) {
			return scale
		}
	}
	return queryWindowDpiScale(hwnd)
}

// evaluateDpiSyncTick watches live WebView2 RasterizationScale drift continuously across monitors
// (including idle OS display scaling changes) and defers settle-tick countdown until dragging ends
// so long cross-monitor drags never exhaust post-crossing viewport sync before mouse release.
func evaluateDpiSyncTick(
	curScale, lastSyncedScale float64,
	pendingTicks int,
	dragging bool,
) (nextSyncedScale float64, nextTicks int, shouldSync bool) {
	scale := normalizeEdgeDpiScale(curScale)
	if lastSyncedScale <= 0 {
		nextSyncedScale = scale
	} else if math.Abs(scale-lastSyncedScale) > 0.005 {
		return scale, 15, true
	} else {
		nextSyncedScale = lastSyncedScale
	}
	if pendingTicks <= 0 {
		return nextSyncedScale, 0, false
	}
	if dragging {
		return nextSyncedScale, pendingTicks, false
	}
	nextTicks = pendingTicks - 1
	shouldSync = nextTicks == 10 || nextTicks == 4 || nextTicks == 0
	return nextSyncedScale, nextTicks, shouldSync
}

// shouldReconcileDragFinishStageSize reports whether the resting window after a drag release
// must re-run setStageSize: overflowing the destination work area, restoring a previously clamped
// logical stage size on a roomier monitor, or self-healing any physical-to-DPI dimension drift.
func shouldReconcileDragFinishStageSize(
	winW, winH int32,
	work winRect,
	baseLogW, baseLogH, desiredLogW, desiredLogH int,
	winDpiScale float64,
) bool {
	hasWork := work.Right > work.Left && work.Bottom > work.Top
	workW := work.Right - work.Left
	workH := work.Bottom - work.Top
	if hasWork && (winW > workW || winH > workH) {
		return true
	}
	if baseLogW != desiredLogW || baseLogH != desiredLogH {
		return true
	}
	scale := normalizeEdgeDpiScale(winDpiScale)
	expW := int32(math.Round(float64(desiredLogW) * scale))
	expH := int32(math.Round(float64(desiredLogH) * scale))
	if hasWork {
		if expW > workW {
			expW = workW
		}
		if expH > workH {
			expH = workH
		}
	}
	return absInt32(winW-expW) > 2 || absInt32(winH-expH) > 2
}

func (l *petStageLayout) tickDpiSync(curScale float64, dragging bool) bool {
	nextScale, nextTicks, shouldSync := evaluateDpiSyncTick(curScale, l.lastSyncedScale, l.dpiSyncTicks, dragging)
	l.lastSyncedScale = nextScale
	l.dpiSyncTicks = nextTicks
	return shouldSync
}

func (l *petStageLayout) shouldReconcileOnDragFinish(winW, winH int32, work winRect, winDpiScale float64) bool {
	return shouldReconcileDragFinishStageSize(
		winW,
		winH,
		work,
		l.effectiveBaseLogicalW(),
		l.effectiveBaseLogicalH(),
		l.effectiveDesiredBaseLogicalW(),
		l.effectiveDesiredBaseLogicalH(),
		winDpiScale,
	)
}

func (l *petStageLayout) reconcileDpiClamped(
	finalW, finalH int32,
	desiredW, desiredH int,
	scale float64,
) DpiReconcileResult {
	rec := ReconcileDpiClampedLogicalSize(finalW, finalH, desiredW, desiredH, scale)
	l.baseLogicalW = rec.BaseLogicalW
	l.baseLogicalH = rec.BaseLogicalH
	return rec
}

func (a *desktopApp) tickPendingDpiSync() {
	scale := queryEffectiveScale(a.hwnd, a.controller3)
	if a.layout.tickDpiSync(scale, a.motion.dragging) {
		if a.chromium != nil {
			a.chromium.Resize()
		}
		a.syncViewportMetrics()
	}
}

func (a *desktopApp) reconcileStageOnDragFinish(winW, winH int32, work winRect) bool {
	winDpiScale := queryWindowDpiScale(a.hwnd)
	needStageReconcile := a.layout.shouldReconcileOnDragFinish(winW, winH, work, winDpiScale)
	if a.layout.pendingStageW > 0 && a.layout.pendingStageH > 0 {
		pw, ph := a.layout.pendingStageW, a.layout.pendingStageH
		a.setStageSize(pw, ph)
		return true
	}
	if needStageReconcile {
		a.setStageSize(a.layout.effectiveDesiredBaseLogicalW(), a.layout.effectiveDesiredBaseLogicalH())
		return true
	}
	return false
}

// handleDpiChanged handles WM_DPICHANGED for the transparent pet window.
// It returns handledEarly=true when re-entrant so wndProc returns 0 without calling DefWindowProcW.
func (a *desktopApp) handleDpiChanged(hwnd, wParam, lParam uintptr) (handledEarly bool) {
	if a.layout.inDpiChanged {
		return true
	}
	a.layout.inDpiChanged = true
	defer func() {
		a.layout.inDpiChanged = false
	}()
	if a.isCompanionPanelOpen() {
		a.closeCompanionPanel("dpi_changed")
	}
	a.edge.resetTransient()
	a.stopAir(true)
	a.stopChase(true)
	a.stopMove(true, true)
	a.motion.dragTracker.Reset()
	a.syncEdgeState()
	newDPI := wParam & 0xFFFF
	if newDPI < 96 || newDPI > 480 {
		return false
	}
	scale := float64(newDPI) / 96.0
	desiredW := a.layout.effectiveDesiredBaseLogicalW()
	desiredH := a.layout.effectiveDesiredBaseLogicalH()
	var curRC winRect
	var curPt winPoint
	hasRC, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&curRC)))
	hasPt, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&curPt)))
	dragWithCursor := a.motion.dragging && hasPt != 0

	var targetMon, targetWork winRect
	hasTarget := false
	if mon, work, ok := queryMonitorInfoFromRectPtr(lParam); ok {
		targetMon = mon
		targetWork = work
		hasTarget = true
	}
	if !hasTarget {
		_, targetMon, targetWork, hasTarget = queryWindowMonitorInfo(hwnd)
	}
	if !hasTarget && hasRC != 0 {
		cx := curRC.Left + (curRC.Right-curRC.Left)/2
		cy := curRC.Top + (curRC.Bottom-curRC.Top)/2
		if mon, work, ok := queryMonitorInfoFromPoint(cx, cy); ok {
			targetMon = mon
			targetWork = work
		}
	}
	targetBounds := targetWork
	if dragWithCursor && targetMon.Right > targetMon.Left && targetMon.Bottom > targetMon.Top {
		targetBounds = targetMon
	}

	var finalW, finalH int32
	if hasRC != 0 {
		newX, newY, newW, newH := ComputeDpiChangedRect(
			curRC,
			curPt,
			dragWithCursor,
			desiredW,
			desiredH,
			scale,
			targetBounds,
		)
		finalW, finalH = newW, newH
		if dragWithCursor {
			a.motion.dragAnchorCursor = curPt
			a.motion.dragAnchorWin = winPoint{X: newX, Y: newY}
		}
		_, _, _ = procSetWindowPos.Call(
			hwnd,
			0,
			uintptr(newX),
			uintptr(newY),
			uintptr(newW),
			uintptr(newH),
			swpNoZOrder|swpNoActivate,
		)
	} else {
		finalW = int32(math.Round(float64(desiredW) * scale))
		finalH = int32(math.Round(float64(desiredH) * scale))
		_, _, _ = procSetWindowPos.Call(hwnd, 0, 0, 0, uintptr(finalW), uintptr(finalH), swpNoMove|swpNoZOrder|swpNoActivate)
	}
	a.layout.reconcileDpiClamped(finalW, finalH, desiredW, desiredH, scale)
	if a.motion.dragging {
		a.layout.dpiChangedDuringDrag = true
	}
	a.layout.dpiSyncTicks = 15
	return false
}
