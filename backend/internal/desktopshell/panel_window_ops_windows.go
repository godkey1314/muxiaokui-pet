//go:build windows

package desktopshell

import (
	"fmt"
	"unsafe"
)

func (a *desktopApp) openCompanionPanel(req PanelOpenRequest) {
	if !a.transparentPet || a.hwnd == 0 || a.panel == nil || a.panel.hwnd == 0 || a.motion.dragging || a.hidden {
		return
	}
	if !isValidCompanionPanelKind(req.Panel) {
		return
	}
	if isValidPetVisualBounds(req.VisualBounds) {
		a.layout.updateVisualBounds(req.VisualBounds)
	} else {
		req.VisualBounds = a.layout.visualBounds
	}
	a.stopAir(true)
	a.stopChase(true)
	a.stopMove(true, true)

	var petRC winRect
	if r, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&petRC))); r == 0 {
		return
	}
	if a.edge.dockSide != edgeDockNone && (a.edge.peeking || a.edge.hasAnimTarget) {
		petW := petRC.Right - petRC.Left
		unpeekX := ComputePeekTargetX(a.edge.dockSide, false, petW, a.effectiveDockWork())
		if unpeekX != petRC.Left {
			_, _, _ = procSetWindowPos.Call(a.hwnd, 0, uintptr(unpeekX), uintptr(petRC.Top), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
			petRC.Left = unpeekX
			petRC.Right = unpeekX + petW
		}
		a.edge.peeking = false
		a.edge.hasAnimTarget = false
		a.syncEdgeState()
	}

	dpiScale := queryWindowDpiScale(a.hwnd)
	work := queryWindowWorkArea(a.hwnd)
	placement := ComputeCompanionPanelRect(petRC, work, req, dpiScale)

	logW, logH := clampPanelLogicalDims(req.Width, req.Height)
	var copiedAnchor *int
	if req.AnchorY != nil {
		v := *req.AnchorY
		copiedAnchor = &v
	}
	a.panel.activeKind = req.Panel
	a.panel.activeDir = req.Direction
	a.panel.activeSide = placement.Side
	a.panel.preferSide = req.PreferSide
	a.panel.anchorY = copiedAnchor
	a.panel.logicalW = logW
	a.panel.logicalH = logH
	if req.Seq >= 0 {
		a.panel.seq = req.Seq
	}
	a.panel.visible = true

	targetW := placement.Rect.Right - placement.Rect.Left
	targetH := placement.Rect.Bottom - placement.Rect.Top
	_, _, _ = procSetWindowPos.Call(
		a.panel.hwnd,
		0,
		uintptr(placement.Rect.Left),
		uintptr(placement.Rect.Top),
		uintptr(targetW),
		uintptr(targetH),
		swpNoZOrder|swpNoActivate,
	)
	if a.panel.chromium != nil {
		a.panel.chromium.Resize()
	}

	a.panel.inShow = true
	defer func() {
		a.panel.inShow = false
	}()
	if req.Focus {
		_, _, _ = procShowWindow.Call(a.panel.hwnd, swShow)
		_, _, _ = procSetForegroundWindow.Call(a.panel.hwnd)
		if a.panel.chromium != nil {
			a.panel.chromium.Focus()
		}
	} else {
		_, _, _ = procShowWindow.Call(a.panel.hwnd, swShowNoActivate)
	}
}

func (a *desktopApp) resizeCompanionPanel(logicalW, logicalH, seq int) {
	if !a.isCompanionPanelOpen() {
		return
	}
	if seq > 0 && a.panel.seq > 0 && seq < a.panel.seq {
		return
	}
	var curPanelRC, petRC winRect
	if r1, _, _ := procGetWindowRect.Call(a.panel.hwnd, uintptr(unsafe.Pointer(&curPanelRC))); r1 == 0 {
		return
	}
	if r2, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&petRC))); r2 == 0 {
		return
	}
	dpiScale := queryWindowDpiScale(a.hwnd)
	work := queryWindowWorkArea(a.hwnd)
	nextRC := ComputeCompanionPanelResizeRect(
		curPanelRC,
		petRC,
		work,
		a.panel.activeSide,
		a.panel.anchorY,
		a.layout.visualBounds,
		logicalW,
		logicalH,
		dpiScale,
	)
	a.panel.logicalW, a.panel.logicalH = clampPanelLogicalDims(logicalW, logicalH)
	if seq > 0 {
		a.panel.seq = seq
	}
	nextW := nextRC.Right - nextRC.Left
	nextH := nextRC.Bottom - nextRC.Top
	if nextRC != curPanelRC {
		_, _, _ = procSetWindowPos.Call(
			a.panel.hwnd,
			0,
			uintptr(nextRC.Left),
			uintptr(nextRC.Top),
			uintptr(nextW),
			uintptr(nextH),
			swpNoZOrder|swpNoActivate,
		)
		if a.panel.chromium != nil {
			a.panel.chromium.Resize()
		}
	}
}

func (a *desktopApp) reanchorCompanionPanelToPet() {
	if !a.isCompanionPanelOpen() || a.hwnd == 0 {
		return
	}
	var petRC, curPanelRC winRect
	if r, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&petRC))); r == 0 {
		return
	}
	_, _, _ = procGetWindowRect.Call(a.panel.hwnd, uintptr(unsafe.Pointer(&curPanelRC)))
	dpiScale := queryWindowDpiScale(a.hwnd)
	work := queryWindowWorkArea(a.hwnd)
	placement := ComputeCompanionPanelRect(petRC, work, PanelOpenRequest{
		Panel:        a.panel.activeKind,
		Direction:    a.panel.activeDir,
		Width:        a.panel.logicalW,
		Height:       a.panel.logicalH,
		AnchorY:      a.panel.anchorY,
		PreferSide:   a.panel.preferSide,
		VisualBounds: a.layout.visualBounds,
	}, dpiScale)
	a.panel.activeSide = placement.Side
	if placement.Rect != curPanelRC {
		_, _, _ = procSetWindowPos.Call(
			a.panel.hwnd,
			0,
			uintptr(placement.Rect.Left),
			uintptr(placement.Rect.Top),
			uintptr(placement.Rect.Right-placement.Rect.Left),
			uintptr(placement.Rect.Bottom-placement.Rect.Top),
			swpNoZOrder|swpNoActivate,
		)
		if a.panel.chromium != nil {
			a.panel.chromium.Resize()
		}
	}
}

func (a *desktopApp) closeCompanionPanelFromBridge(seq int) {
	if a.panel == nil {
		return
	}
	if seq > 0 && a.panel.seq > 0 && seq < a.panel.seq {
		return
	}
	a.closeCompanionPanel("bridge")
}

func (a *desktopApp) closeCompanionPanel(reason string) {
	if a.panel == nil {
		return
	}
	wasVisible := a.panel.visible
	a.panel.visible = false
	a.panel.activeKind = ""
	if a.panel.hwnd != 0 && wasVisible {
		_, _, _ = procShowWindow.Call(a.panel.hwnd, swHide)
	}
	if wasVisible && reason != "bridge" {
		a.evalNonFatal(fmt.Sprintf("window.__muxiaokuiPetPanelClosed&&window.__muxiaokuiPetPanelClosed(%q);", reason))
		a.evalPanelNonFatal(fmt.Sprintf("window.__muxiaokuiPanelHostClosed&&window.__muxiaokuiPanelHostClosed(%q);", reason))
	}
}
