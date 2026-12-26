//go:build windows

package desktopshell

import (
	"math"
	"unsafe"
)

type petStageLayout struct {
	baseLogicalW         int
	baseLogicalH         int
	desiredBaseLogicalW  int
	desiredBaseLogicalH  int
	pendingStageW        int
	pendingStageH        int
	dpiSyncTicks         int
	lastSyncedScale      float64
	dpiChangedDuringDrag bool
	inDpiChanged         bool
	visualBounds         *PetVisualBounds
}

func newPetStageLayout(defaultW, defaultH int) petStageLayout {
	return petStageLayout{
		baseLogicalW:        defaultW,
		baseLogicalH:        defaultH,
		desiredBaseLogicalW: defaultW,
		desiredBaseLogicalH: defaultH,
	}
}

func (l *petStageLayout) updateVisualBounds(vb *PetVisualBounds) bool {
	if !isValidPetVisualBounds(vb) {
		return false
	}
	if l.visualBounds != nil &&
		math.Abs(l.visualBounds.LeftEdgeX-vb.LeftEdgeX) < 0.5 &&
		math.Abs(l.visualBounds.RightEdgeX-vb.RightEdgeX) < 0.5 &&
		math.Abs(l.visualBounds.TopEdgeY-vb.TopEdgeY) < 0.5 &&
		math.Abs(l.visualBounds.BottomEdgeY-vb.BottomEdgeY) < 0.5 &&
		math.Abs(l.visualBounds.CenterY-vb.CenterY) < 0.5 {
		return false
	}
	copied := *vb
	l.visualBounds = &copied
	return true
}

func (l *petStageLayout) effectiveBaseLogicalW() int {
	if l.baseLogicalW >= minClampedStageLogicalW && l.baseLogicalW <= maxPetStageLogicalW {
		return l.baseLogicalW
	}
	return minPetStageLogicalW
}

func (l *petStageLayout) effectiveBaseLogicalH() int {
	if l.baseLogicalH >= minClampedStageLogicalH && l.baseLogicalH <= maxPetStageLogicalH {
		return l.baseLogicalH
	}
	return minPetStageLogicalH
}

func (l *petStageLayout) effectiveDesiredBaseLogicalW() int {
	if l.desiredBaseLogicalW >= minPetStageLogicalW && l.desiredBaseLogicalW <= maxPetStageLogicalW {
		return l.desiredBaseLogicalW
	}
	return minPetStageLogicalW
}

func (l *petStageLayout) effectiveDesiredBaseLogicalH() int {
	if l.desiredBaseLogicalH >= minPetStageLogicalH && l.desiredBaseLogicalH <= maxPetStageLogicalH {
		return l.desiredBaseLogicalH
	}
	return minPetStageLogicalH
}

func (a *desktopApp) syncViewportMetrics() {
	if !a.navReady || a.webview == nil {
		return
	}
	a.evalNonFatal("window.__muxiaokuiPetViewportSync&&window.__muxiaokuiPetViewportSync();")
}

func (a *desktopApp) setStageSize(logicalW, logicalH int) {
	if !a.transparentPet || a.hwnd == 0 {
		return
	}
	if logicalW < minPetStageLogicalW || logicalW > maxPetStageLogicalW ||
		logicalH < minPetStageLogicalH || logicalH > maxPetStageLogicalH {
		return
	}
	a.layout.desiredBaseLogicalW = logicalW
	a.layout.desiredBaseLogicalH = logicalH
	if a.motion.dragging {
		a.layout.pendingStageW = logicalW
		a.layout.pendingStageH = logicalH
		return
	}
	a.layout.pendingStageW = 0
	a.layout.pendingStageH = 0

	// Settle in-flight physics and edge-peek retraction BEFORE reading rc
	// so ComputeStageResizeRect anchors on the true grounded resting rectangle instead of retracted coords.
	a.stopAir(true)
	a.stopMove(true, true)
	var rc winRect
	if r, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return
	}
	if a.edge.peeking || a.edge.hasAnimTarget {
		curW := rc.Right - rc.Left
		if a.edge.dockSide != edgeDockNone {
			unpeekX := ComputePeekTargetX(a.edge.dockSide, false, curW, a.effectiveDockWork())
			rc.Left = unpeekX
			rc.Right = unpeekX + curW
		}
		a.edge.peeking = false
		a.edge.hasAnimTarget = false
		a.syncEdgeState()
	}

	dpiScale := queryWindowDpiScale(a.hwnd)
	work := queryWindowWorkArea(a.hwnd)
	plan := ComputeStageResizeRect(rc, logicalW, logicalH, dpiScale, work)
	a.layout.baseLogicalW = plan.BaseLogicalW
	a.layout.baseLogicalH = plan.BaseLogicalH

	curW := rc.Right - rc.Left
	curH := rc.Bottom - rc.Top
	if plan.TargetX != rc.Left || plan.TargetY != rc.Top || plan.TargetW != curW || plan.TargetH != curH {
		_, _, _ = procSetWindowPos.Call(
			a.hwnd,
			0,
			uintptr(plan.TargetX),
			uintptr(plan.TargetY),
			uintptr(plan.TargetW),
			uintptr(plan.TargetH),
			swpNoZOrder|swpNoActivate,
		)
		if a.chromium != nil {
			a.chromium.Resize()
		}
	}

	newStage := winRect{
		Left:   plan.TargetX,
		Top:    plan.TargetY,
		Right:  plan.TargetX + plan.TargetW,
		Bottom: plan.TargetY + plan.TargetH,
	}
	if work.Bottom > work.Top && absInt32(newStage.Bottom-work.Bottom) > 2 {
		a.edge.snappedBottom = false
	}
	if a.edge.dockSide == edgeDockLeft && newStage.Left > work.Left+2 {
		a.edge.clearDock()
	} else if a.edge.dockSide == edgeDockRight && newStage.Right < work.Right-2 {
		a.edge.clearDock()
	}
	a.syncEdgeState()
	a.syncViewportMetrics()
	if a.isCompanionPanelOpen() {
		a.reanchorCompanionPanelToPet()
	}
}
