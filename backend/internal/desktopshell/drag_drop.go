//go:build windows

package desktopshell

import (
	"math"
	"time"
	"unsafe"
)

func (a *desktopApp) startDrag() {
	if !a.transparentPet || a.hwnd == 0 {
		return
	}
	if a.isCompanionPanelOpen() {
		a.closeCompanionPanel("drag")
	}
	var pt winPoint
	var rc winRect
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
		return
	}
	if r, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return
	}
	a.edge.resetTransient()
	a.stopAir(true)
	a.stopChase(true)
	a.stopMove(true, false)
	now := time.Now()
	a.motion.dragTracker.Reset()
	a.motion.lastDragTiltSent = 0
	a.motion.lastDragSwayAt = time.Time{}
	a.motion.dragTracker.Record(pt.X, pt.Y, now, queryEffectiveScale(a.hwnd, a.controller3))
	a.edge.lastInteractAt = now
	a.syncEdgeState()
	a.setClickThrough(false)
	a.motion.dragAnchorCursor = pt
	a.motion.dragAnchorWin = winPoint{X: rc.Left, Y: rc.Top}
	a.layout.dpiChangedDuringDrag = false
	a.motion.dragging = true
}

func (a *desktopApp) stepActiveDrag(now time.Time, cursor winPoint) (stillDragging, dragFinished bool) {
	if !a.motion.dragging {
		return false, false
	}
	btnState, _, _ := procGetAsyncKeyState.Call(primaryMouseButtonVK())
	if (btnState & 0x8000) == 0 {
		a.motion.dragging = false
		return false, true
	}
	dx := cursor.X - a.motion.dragAnchorCursor.X
	dy := cursor.Y - a.motion.dragAnchorCursor.Y
	nextWinX := a.motion.dragAnchorWin.X + dx
	nextWinY := a.motion.dragAnchorWin.Y + dy
	_, _, _ = procSetWindowPos.Call(
		a.hwnd,
		0,
		uintptr(nextWinX),
		uintptr(nextWinY),
		0,
		0,
		swpNoSize|swpNoZOrder|swpNoActivate,
	)
	dpiScale := queryEffectiveScale(a.hwnd, a.controller3)
	tiltDeg, dir, spd := a.motion.dragTracker.Record(cursor.X, cursor.Y, now, dpiScale)
	if now.Sub(a.motion.lastDragSwayAt) >= petGazeMinInterval && math.Abs(tiltDeg-a.motion.lastDragTiltSent) > 0.45 {
		a.motion.lastDragTiltSent = tiltDeg
		a.motion.lastDragSwayAt = now
		work := queryWindowWorkArea(a.hwnd)
		var rc winRect
		winW := int32(math.Round(float64(a.layout.baseLogicalW) * dpiScale))
		if r, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc))); r != 0 {
			winW = rc.Right - rc.Left
		}
		a.emitPhysicsEvent(PhysicsEvent{
			Kind:        "drag_sway",
			TiltDeg:     tiltDeg,
			Dir:         dir,
			Speed:       spd,
			ScreenNormX: ComputeScreenNormX(nextWinX, winW, work),
		})
	}
	return true, false
}

func (a *desktopApp) finishDragDrop(
	now time.Time,
	rc *winRect,
	winW, winH *int32,
	curMon uintptr,
	monRect, work winRect,
	dpiScale float64,
) {
	dpiCrossed := a.layout.dpiChangedDuringDrag
	a.layout.dpiChangedDuringDrag = false
	// Apply any deferred stage resize, work-area clamp, same-DPI large-monitor restoration, or
	// physical-vs-window-DPI reconciliation BEFORE evaluating drop physics/snap.
	stageResized := a.reconcileStageOnDragFinish(*winW, *winH, work)
	if dpiCrossed {
		if a.layout.dpiSyncTicks < 15 {
			a.layout.dpiSyncTicks = 15
		}
		if !stageResized {
			if a.chromium != nil {
				a.chromium.Resize()
			}
			a.syncViewportMetrics()
		}
	}
	if r, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(rc))); r != 0 {
		*winW = rc.Right - rc.Left
		*winH = rc.Bottom - rc.Top
	}
	if a.motion.lastDragTiltSent != 0 {
		a.motion.lastDragTiltSent = 0
		a.emitPhysicsEvent(PhysicsEvent{
			Kind:        "drag_sway",
			TiltDeg:     0,
			ScreenNormX: ComputeScreenNormX(rc.Left, *winW, work),
		})
	}
	vx, vy, shouldThrow := a.motion.dragTracker.ReleaseVelocity(now, dpiScale)
	a.motion.dragTracker.Reset()
	a.edge.lastInteractAt = now
	if shouldThrow && !a.isCompanionPanelOpen() {
		a.edge.resetTransient()
		a.motion.air.Launch(rc.Left, rc.Top, vx, vy)
		a.emitPhysicsEvent(PhysicsEvent{
			Kind:        "throw_start",
			Speed:       math.Hypot(vx, vy) / normalizeEdgeDpiScale(dpiScale),
			ScreenNormX: ComputeScreenNormX(rc.Left, *winW, work),
		})
		return
	}
	cfg := EdgeHabitsConfig{
		EdgeSnapEnabled: a.edge.edgeSnapEnabled,
		EdgePeekEnabled: a.edge.edgePeekEnabled,
	}
	tx, ty, dockSide, snappedBottom := ComputeDropSnapPosition(rc.Left, rc.Top, *winW, *winH, work, dpiScale, cfg)
	if dockSide != edgeDockNone {
		hasAdjLeft, hasAdjRight := queryAdjacentMonitorSides(rc.Top, *winH, curMon, monRect, work)
		filtered := FilterOuterDockSide(dockSide, hasAdjLeft, hasAdjRight)
		if filtered == edgeDockNone {
			// Shared inner edge between adjacent monitors: disable edge peek docking and recompute safe drop coordinates.
			tx, ty, _, snappedBottom = ComputeDropSnapPosition(
				rc.Left,
				rc.Top,
				*winW,
				*winH,
				work,
				dpiScale,
				EdgeHabitsConfig{EdgeSnapEnabled: a.edge.edgeSnapEnabled, EdgePeekEnabled: false},
			)
			dockSide = edgeDockNone
		}
	}
	a.edge.dockSide = dockSide
	if dockSide != edgeDockNone {
		a.edge.dockWork = work
	} else {
		a.edge.dockWork = winRect{}
	}
	a.edge.snappedBottom = snappedBottom
	a.edge.peeking = false
	if tx != rc.Left || ty != rc.Top {
		a.edge.setAnimTarget(tx, ty)
	} else {
		a.edge.hasAnimTarget = false
	}
}
