//go:build windows

package desktopshell

import (
	"time"
	"unsafe"
)

const (
	petPollTimerID    = 1001
	petPollIntervalMs = 20
)

func (a *desktopApp) onPetPollTick() {
	if !a.transparentPet || a.hwnd == 0 {
		return
	}
	now := time.Now()
	dtSec := 0.02
	if !a.motion.lastTickAt.IsZero() {
		dtSec = now.Sub(a.motion.lastTickAt).Seconds()
		if dtSec < 0.005 {
			dtSec = 0.005
		} else if dtSec > 0.05 {
			dtSec = 0.05
		}
	}
	a.motion.lastTickAt = now

	a.tickPendingDpiSync()
	var cursor winPoint
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor))); r == 0 {
		return
	}
	stillDragging, dragFinished := a.stepActiveDrag(now, cursor)
	if stillDragging {
		return
	}

	if iconic, _, _ := procIsIconic.Call(a.hwnd); iconic != 0 {
		if dragFinished {
			a.layout.dpiChangedDuringDrag = false
			a.motion.dragTracker.Reset()
			if a.motion.lastDragTiltSent != 0 {
				a.motion.lastDragTiltSent = 0
				a.emitPhysicsEvent(PhysicsEvent{Kind: "drag_sway", TiltDeg: 0})
			}
		}
		return
	}

	var rc winRect
	if r, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return
	}

	winW := rc.Right - rc.Left
	winH := rc.Bottom - rc.Top
	dpiScale := queryEffectiveScale(a.hwnd, a.controller3)
	curMon, monRect, work, _ := queryWindowMonitorInfo(a.hwnd)

	if dragFinished {
		a.finishDragDrop(now, &rc, &winW, &winH, curMon, monRect, work, dpiScale)
	}

	a.stepAirborneMotion(dtSec, &rc, winW, winH, work, dpiScale)

	_, lockExpand := a.presence.snapshotHitRects()
	effectiveInteract, ctrlOverride := a.stepClickThrough(cursor, rc, winW, winH, dpiScale)
	a.stepEdgePeekAndSlide(now, &rc, winW, dpiScale, lockExpand, effectiveInteract)
	a.stepFullscreenFade(now, monRect)
	a.stepCursorChase(dtSec, cursor, &rc, winW, winH, work, dpiScale)
	a.stepRuleMove(dtSec, &rc, winW, winH, work, dpiScale)

	a.syncEdgeState()
	a.syncShellStatus(work, rc, ctrlOverride)
	a.stepCrossScreenGaze(cursor, rc)
}

func (a *desktopApp) stepAirborneMotion(
	dtSec float64,
	rc *winRect,
	winW, winH int32,
	work winRect,
	dpiScale float64,
) {
	if !a.motion.air.Active {
		return
	}
	nx, ny, landedFloor, airEvents := a.motion.air.Step(dtSec, winW, winH, work, dpiScale)
	a.moveWindowAndUpdateRect(rc, nx, ny)
	for _, ev := range airEvents {
		a.emitPhysicsEvent(ev)
	}
	if landedFloor {
		a.edge.snappedBottom = true
	}
}

func (a *desktopApp) stepEdgePeekAndSlide(
	now time.Time,
	rc *winRect,
	winW int32,
	dpiScale float64,
	lockExpand, effectiveInteract bool,
) {
	if a.isCompanionPanelOpen() {
		a.edge.lastInteractAt = now
	} else if a.edge.edgePeekEnabled && a.edge.dockSide != edgeDockNone {
		if lockExpand {
			a.edge.lastInteractAt = now
			expandX := ComputePeekTargetX(a.edge.dockSide, false, winW, a.effectiveDockWork())
			if a.edge.peeking || rc.Left != expandX || (a.edge.hasAnimTarget && a.edge.animTargetX != expandX) {
				a.restoreFromPeek(false)
			}
		} else if effectiveInteract {
			a.edge.lastInteractAt = now
			if a.edge.peeking {
				a.restoreFromPeek(false)
			}
		} else if !a.edge.peeking && now.Sub(a.edge.lastInteractAt) >= petPeekIdleDelay {
			dockWork := a.effectiveDockWork()
			if canEdgePeekInWorkArea(dockWork, winW, dpiScale) {
				a.edge.peeking = true
				a.edge.animTargetX = ComputePeekTargetX(a.edge.dockSide, true, winW, dockWork)
				if !a.edge.hasAnimTarget {
					a.edge.animTargetY = rc.Top
				}
				a.edge.hasAnimTarget = true
			} else {
				a.edge.clearDock()
			}
		}
	} else if a.edge.peeking {
		a.restoreFromPeek(true)
	}

	// Smoothly advance window toward snap/peek target without spawning extra goroutines.
	if a.edge.hasAnimTarget {
		nextX := StepSmoothInt32(rc.Left, a.edge.animTargetX, petSmoothMoveFactor)
		nextY := StepSmoothInt32(rc.Top, a.edge.animTargetY, petSmoothMoveFactor)
		a.moveWindowAndUpdateRect(rc, nextX, nextY)
		if nextX == a.edge.animTargetX && nextY == a.edge.animTargetY {
			a.edge.hasAnimTarget = false
		}
	}
}

func (a *desktopApp) stepCursorChase(
	dtSec float64,
	cursor winPoint,
	rc *winRect,
	winW, winH int32,
	work winRect,
	dpiScale float64,
) {
	if !a.motion.chase.Active {
		return
	}
	if isEscapeHeld() || a.motion.dragging || a.presence.fullscreenFaded || a.isCompanionPanelOpen() {
		a.stopChase(true)
		return
	}
	if a.motion.toyCursor != nil {
		a.motion.toyCursor.Move(cursor.X, cursor.Y)
	}
	minX := work.Left
	maxX := work.Right - winW
	if maxX < minX {
		minX = rc.Left
		maxX = rc.Left
	}
	minY := work.Top
	maxY := work.Bottom - winH
	if maxY < minY {
		minY = rc.Top
		maxY = rc.Top
	}
	cx, cy, moved, chaseEvents := a.motion.chase.Step(
		dtSec,
		rc.Left, rc.Top,
		minX, maxX, minY, maxY,
		winW, winH,
		cursor.X, cursor.Y,
		work, dpiScale,
	)
	if moved {
		a.moveWindowAndUpdateRect(rc, cx, cy)
		if a.edge.snappedBottom && !isWindowAtBottomEdge(*rc, work) {
			a.edge.snappedBottom = false
			a.syncEdgeState()
		}
	}
	for _, ev := range chaseEvents {
		a.emitPhysicsEvent(ev)
	}
}

func (a *desktopApp) stepRuleMove(
	dtSec float64,
	rc *winRect,
	winW, winH int32,
	work winRect,
	dpiScale float64,
) {
	if !a.motion.move.Active {
		return
	}
	if isEscapeHeld() || a.motion.dragging || a.presence.fullscreenFaded || a.isCompanionPanelOpen() || a.edge.peeking || a.motion.chase.Active {
		a.stopMove(true, !a.motion.dragging)
		return
	}
	mode := a.motion.move.Mode
	mx, my, moved, done, moveEvents := a.motion.move.Step(
		dtSec,
		rc.Left, rc.Top,
		winW, winH,
		work, dpiScale,
	)
	if moved {
		a.moveWindowAndUpdateRect(rc, mx, my)
		if mode == MoveModePlane2D && a.edge.snappedBottom && !isWindowAtBottomEdge(*rc, work) {
			a.edge.snappedBottom = false
			a.syncEdgeState()
		}
	}
	if done {
		if a.edge.edgeSnapEnabled && isWindowAtBottomEdge(*rc, work) {
			a.edge.snappedBottom = true
		} else {
			a.edge.snappedBottom = false
		}
		a.syncEdgeState()
	}
	for _, ev := range moveEvents {
		a.emitPhysicsEvent(ev)
	}
}
