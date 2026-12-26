//go:build windows

package desktopshell

import (
	"fmt"
	"time"
	"unsafe"
)

const (
	petPeekIdleDelay    = 900 * time.Millisecond
	petSmoothMoveFactor = 0.28
)

type petEdgeState struct {
	edgeSnapEnabled bool
	edgePeekEnabled bool
	dockSide        string
	dockWork        winRect
	snappedBottom   bool
	peeking         bool
	lastInteractAt  time.Time
	hasAnimTarget   bool
	animTargetX     int32
	animTargetY     int32
	edgeStateSent   EdgeDockState
}

func newPetEdgeState(edgeSnap, edgePeek, snappedBottom bool, now time.Time) petEdgeState {
	return petEdgeState{
		edgeSnapEnabled: edgeSnap,
		edgePeekEnabled: edgePeek,
		snappedBottom:   snappedBottom,
		lastInteractAt:  now,
		edgeStateSent:   EdgeStateNormal,
	}
}

func (e *petEdgeState) clearDock() {
	e.dockSide = edgeDockNone
	e.dockWork = winRect{}
}

func (e *petEdgeState) resetTransient() {
	e.clearDock()
	e.snappedBottom = false
	e.peeking = false
	e.hasAnimTarget = false
}

func (e *petEdgeState) invalidateSync() {
	e.edgeStateSent = ""
}

func (e *petEdgeState) nextEdgeStateSync() (EdgeDockState, bool) {
	next := ResolveEdgeDockState(e.dockSide, e.peeking, e.snappedBottom)
	if next == e.edgeStateSent {
		return "", false
	}
	e.edgeStateSent = next
	return next, true
}

func (e *petEdgeState) setAnimTarget(x, y int32) {
	e.animTargetX = x
	e.animTargetY = y
	e.hasAnimTarget = true
}

type petMotionState struct {
	dragging         bool
	dragAnchorCursor winPoint
	dragAnchorWin    winPoint
	lastTickAt       time.Time
	dragTracker      DragVelocityTracker
	lastDragTiltSent float64
	lastDragSwayAt   time.Time
	air              PetAirState
	chase            PetChaseState
	move             PetMoveState
	toyCursor        *toyCursorOverlay
}

func newPetMotionState(transparentPet bool) petMotionState {
	s := petMotionState{}
	if transparentPet {
		s.toyCursor = newToyCursorOverlay()
	}
	return s
}

func (a *desktopApp) syncEdgeState() {
	if !a.navReady || a.webview == nil {
		return
	}
	next, send := a.edge.nextEdgeStateSync()
	if !send {
		return
	}
	a.evalNonFatal(fmt.Sprintf("window.__muxiaokuiPetEdgeState&&window.__muxiaokuiPetEdgeState(%q);", string(next)))
}

func (a *desktopApp) effectiveDockWork() winRect {
	if a.edge.dockWork.Right > a.edge.dockWork.Left && a.edge.dockWork.Bottom > a.edge.dockWork.Top {
		return a.edge.dockWork
	}
	return queryWindowWorkArea(a.hwnd)
}

func (a *desktopApp) restoreFromPeek(clearDock bool) {
	prevDock := a.edge.dockSide
	work := a.effectiveDockWork()
	a.edge.peeking = false
	if clearDock {
		a.edge.clearDock()
	}
	if a.hwnd == 0 {
		return
	}
	var rc winRect
	if r, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return
	}
	winW := rc.Right - rc.Left
	tx := rc.Left
	if prevDock != edgeDockNone {
		tx = ComputePeekTargetX(prevDock, false, winW, work)
	} else if rc.Left < work.Left {
		tx = work.Left
	} else if rc.Right > work.Right {
		tx = work.Right - winW
	}
	if tx != rc.Left {
		a.edge.animTargetX = tx
		if !a.edge.hasAnimTarget {
			a.edge.animTargetY = rc.Top
		}
		a.edge.hasAnimTarget = true
	} else if a.edge.hasAnimTarget {
		a.edge.animTargetX = tx
		if a.edge.animTargetY == rc.Top {
			a.edge.hasAnimTarget = false
		}
	}
}

// revealPetWindow 从通知栏图标或外部唤起恢复桌宠：退出隐藏态并重启轮询计时器，收回贴边探头，恢复最小化后显示置前。
func (a *desktopApp) revealPetWindow() {
	if a.hwnd == 0 {
		return
	}
	if a.hidden {
		a.hidden = false
		if r, _, _ := procSetTimer.Call(a.hwnd, petPollTimerID, petPollIntervalMs, 0); r == 0 && a.logger != nil {
			a.logger.Warn("failed to restart pet poll timer on reveal", "hwnd", a.hwnd)
		}
	}
	a.restoreFromPeek(false)
	if iconic, _, _ := procIsIconic.Call(a.hwnd); iconic != 0 {
		_, _, _ = procShowWindow.Call(a.hwnd, swRestore)
	}
	_, _, _ = procShowWindow.Call(a.hwnd, swShow)
	_, _, _ = procSetForegroundWindow.Call(a.hwnd)
}

// hidePetWindow 把桌宠收进通知栏：补发在途物理行为的结束事件、关闭伴随面板、停轮询计时器并隐藏主窗，托盘图标保留。
func (a *desktopApp) hidePetWindow() {
	if a.hwnd == 0 || a.hidden {
		return
	}
	a.hidden = true
	a.stopChase(true)
	a.stopMove(true, true)
	a.stopAir(true)
	a.closeCompanionPanel("tray_hide")
	_, _, _ = procKillTimer.Call(a.hwnd, petPollTimerID)
	_, _, _ = procShowWindow.Call(a.hwnd, swHide)
}

func (a *desktopApp) isPetHidden() bool {
	return a.hidden
}

// resumePetAfterExternalShow 处理外部 ShowWindow/Restore（如再次双击桌宠 exe 或管理端唤起），与托盘唤回走同一恢复路径。
func (a *desktopApp) resumePetAfterExternalShow() {
	if a.hidden {
		a.revealPetWindow()
	}
}

func (a *desktopApp) setEdgeHabits(edgeSnap, edgePeek *bool) {
	if edgeSnap != nil {
		a.edge.edgeSnapEnabled = *edgeSnap
		if !a.edge.edgeSnapEnabled {
			a.edge.snappedBottom = false
		}
	}
	if edgePeek != nil {
		a.edge.edgePeekEnabled = *edgePeek
		if !a.edge.edgePeekEnabled {
			if a.edge.peeking || a.edge.dockSide != edgeDockNone {
				a.restoreFromPeek(true)
			} else {
				a.edge.clearDock()
			}
		}
	}
	// Force re-push of the latest edge state to resolve page-reload registration races.
	a.edge.invalidateSync()
	a.syncEdgeState()
}

func (a *desktopApp) setShellBehaviors(fullscreenFade, clickThroughLock *bool) {
	if fullscreenFade != nil {
		a.presence.fullscreenFadeEnabled = *fullscreenFade
		if !a.presence.fullscreenFadeEnabled {
			a.presence.fullscreenFaded = false
		}
	}
	if clickThroughLock != nil {
		a.presence.clickThroughLocked = *clickThroughLock
	}
	a.presence.invalidateShellStatus()
}

func (a *desktopApp) setChaseMode(enabled bool, sessionID string, speedLogical, catchRadiusLogical float64, cursorImageRel string) {
	if !a.transparentPet || a.hwnd == 0 {
		return
	}
	if !enabled {
		a.stopChase(true)
		return
	}
	a.stopAir(true)
	a.stopMove(true, true)
	if a.edge.peeking || a.edge.dockSide != edgeDockNone {
		a.restoreFromPeek(true)
		a.syncEdgeState()
	}
	// Cancel any pending snap/peek slide so chase owns window coordinates cleanly.
	a.edge.hasAnimTarget = false
	if a.isCompanionPanelOpen() {
		a.closeCompanionPanel("chase")
	}
	var rc winRect
	if r, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return
	}
	var cursor winPoint
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
	work := queryWindowWorkArea(a.hwnd)
	dpiScale := queryEffectiveScale(a.hwnd, a.controller3)
	winH := rc.Bottom - rc.Top
	winW := rc.Right - rc.Left
	startX := rc.Left
	maxLeft := work.Right - winW
	if maxLeft >= work.Left {
		if startX < work.Left {
			startX = work.Left
		} else if startX > maxLeft {
			startX = maxLeft
		}
	}
	startY := rc.Top
	maxTop := work.Bottom - winH
	if maxTop >= work.Top {
		if startY < work.Top {
			startY = work.Top
		} else if startY > maxTop {
			startY = maxTop
		}
	}
	a.motion.chase.Start(sessionID, startX, startY, speedLogical, catchRadiusLogical)
	if float64(cursor.X) < float64(startX)+float64(winW)*0.5 {
		a.motion.chase.Dir = -1
	}

	imgAbs := ""
	if cursorImageRel != "" && a.baseDir != "" {
		if resolved, ok := resolveSafeToyCursorImagePath(a.baseDir, cursorImageRel); ok {
			imgAbs = resolved
		}
	}
	if a.motion.toyCursor != nil {
		a.motion.toyCursor.Show(imgAbs, cursor.X, cursor.Y, dpiScale)
	}
	a.emitPhysicsEvent(PhysicsEvent{
		Kind:        "chase_start",
		SessionID:   sessionID,
		Dir:         a.motion.chase.Dir,
		Speed:       a.motion.chase.SpeedLogical,
		ScreenNormX: ComputeScreenNormX(startX, winW, work),
	})
}

func isWindowAtBottomEdge(rc, work winRect) bool {
	if work.Bottom <= work.Top || rc.Bottom <= rc.Top {
		return false
	}
	return absInt32(rc.Bottom-work.Bottom) <= 2
}

func (a *desktopApp) stopChase(emitEvent bool) {
	if a.motion.toyCursor != nil {
		a.motion.toyCursor.Hide()
	}
	if !a.motion.chase.Active {
		return
	}
	var curX, winW int32
	var rc, work winRect
	var hasRect bool
	if a.hwnd != 0 {
		if r, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc))); r != 0 {
			hasRect = true
			curX = rc.Left
			winW = rc.Right - rc.Left
			work = queryWindowWorkArea(a.hwnd)
		}
	}
	ev := a.motion.chase.Cancel(curX, winW, work)
	if hasRect {
		if !a.edge.edgeSnapEnabled || !isWindowAtBottomEdge(rc, work) {
			a.edge.snappedBottom = false
		}
	} else {
		a.edge.snappedBottom = false
	}
	a.syncEdgeState()
	if emitEvent && ev != nil {
		a.emitPhysicsEvent(*ev)
	}
}

func (a *desktopApp) setMoveMode(enabled bool, cfg PetMoveConfig) {
	if !a.transparentPet || a.hwnd == 0 {
		return
	}
	if !enabled {
		if a.motion.move.Active && (cfg.MoveID == "" || a.motion.move.MoveID == "" || a.motion.move.MoveID == cfg.MoveID) {
			a.stopMove(true, true)
		}
		return
	}
	if a.motion.move.Active {
		a.stopMove(true, true)
	}
	var rc winRect
	hasRect := false
	var work winRect
	if r, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc))); r != 0 {
		hasRect = true
		work = queryWindowWorkArea(a.hwnd)
	}
	normX := 0.0
	if hasRect {
		normX = ComputeScreenNormX(rc.Left, rc.Right-rc.Left, work)
	}
	if !hasRect || a.edge.peeking || a.motion.dragging || a.presence.fullscreenFaded || a.isCompanionPanelOpen() || a.motion.chase.Active {
		a.emitPhysicsEvent(PhysicsEvent{
			Kind:        "move_end",
			SessionID:   cfg.MoveID,
			Reason:      MoveReasonCancelled,
			ScreenNormX: normX,
		})
		return
	}
	a.stopAir(true)
	a.edge.hasAnimTarget = false
	if a.edge.dockSide != edgeDockNone {
		a.edge.clearDock()
		a.syncEdgeState()
	}
	dpiScale := queryEffectiveScale(a.hwnd, a.controller3)
	winW := rc.Right - rc.Left
	winH := rc.Bottom - rc.Top
	started, startEv := a.motion.move.Start(cfg, rc.Left, rc.Top, winW, winH, work, dpiScale)
	if !started {
		a.emitPhysicsEvent(PhysicsEvent{
			Kind:        "move_end",
			SessionID:   cfg.MoveID,
			Reason:      MoveReasonCancelled,
			ScreenNormX: normX,
		})
		return
	}
	if startEv != nil {
		a.emitPhysicsEvent(*startEv)
	}
}

func (a *desktopApp) stopMove(emitEvent bool, restoreHopBaseline bool) {
	if !a.motion.move.Active {
		return
	}
	var curX, winW int32
	var rc, work winRect
	hasRect := false
	if a.hwnd != 0 {
		if r, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc))); r != 0 {
			hasRect = true
			curX = rc.Left
			winW = rc.Right - rc.Left
			work = queryWindowWorkArea(a.hwnd)
		}
	}
	if hasRect && restoreHopBaseline {
		if baselineY, ok := a.motion.move.HopBaselineY(rc.Bottom-rc.Top, work); ok && rc.Top != baselineY {
			a.moveWindowAndUpdateRect(&rc, rc.Left, baselineY)
		}
	}
	ev := a.motion.move.Cancel(curX, winW, work)
	if hasRect && a.edge.edgeSnapEnabled && isWindowAtBottomEdge(rc, work) {
		a.edge.snappedBottom = true
	} else {
		a.edge.snappedBottom = false
	}
	a.syncEdgeState()
	if emitEvent && ev != nil {
		a.emitPhysicsEvent(*ev)
	}
}

func (a *desktopApp) stopAir(emitEvent bool) {
	if !a.motion.air.Active {
		return
	}
	var curX, winW int32
	var rc, work winRect
	if a.hwnd != 0 {
		if r, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc))); r != 0 {
			curX = rc.Left
			winW = rc.Right - rc.Left
			work = queryWindowWorkArea(a.hwnd)
		}
	}
	ev := a.motion.air.Cancel(curX, winW, work)
	if emitEvent && ev != nil {
		a.emitPhysicsEvent(*ev)
	}
}
