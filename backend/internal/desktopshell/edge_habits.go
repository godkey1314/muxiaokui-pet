//go:build windows

package desktopshell

import "math"

// EdgeDockState describes the desktop pet's current screen-edge habit state
// reported to the Player frontend for visual feedback.
type EdgeDockState string

const (
	EdgeStateNormal        EdgeDockState = "normal"
	EdgeStateSnappedBottom EdgeDockState = "snapped_bottom"
	EdgeStatePeekLeft      EdgeDockState = "peek_left"
	EdgeStatePeekRight     EdgeDockState = "peek_right"

	edgeDockNone  = ""
	edgeDockLeft  = "left"
	edgeDockRight = "right"

	edgeSnapThresholdLogical = 36.0
	edgePeekThresholdLogical = 28.0
	edgePeekMinMarginLogical = 40.0
	edgePeekHideRatio        = 0.62
	edgeSafeVisibleRatio     = 0.30
	peekDefaultWakeBandMin   = 0.28
	peekDefaultWakeBandMax   = 0.98
)

// EdgeHabitsConfig controls the two independent desktop edge habits.
type EdgeHabitsConfig struct {
	EdgeSnapEnabled bool
	EdgePeekEnabled bool
}

// DefaultEdgeHabitsConfig returns the default enabled configuration for both edge habits.
func DefaultEdgeHabitsConfig() EdgeHabitsConfig {
	return EdgeHabitsConfig{
		EdgeSnapEnabled: true,
		EdgePeekEnabled: true,
	}
}

func normalizeEdgeDpiScale(dpiScale float64) float64 {
	if dpiScale < 0.5 || dpiScale > 5.0 || math.IsNaN(dpiScale) || math.IsInf(dpiScale, 0) {
		return 1.0
	}
	return dpiScale
}

func absInt32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func canEdgePeekInWorkArea(work winRect, winW int32, dpiScale float64) bool {
	if winW <= 0 || work.Right <= work.Left {
		return false
	}
	scale := normalizeEdgeDpiScale(dpiScale)
	minMargin := int32(math.Round(edgePeekMinMarginLogical * scale))
	return work.Right-work.Left > winW+minMargin
}

// FilterOuterDockSide rejects edge-peek docking on shared inner edges between adjacent monitors
// so retracting a window never slides it across onto the neighboring display.
func FilterOuterDockSide(dockSide string, hasAdjacentLeft, hasAdjacentRight bool) string {
	if dockSide == edgeDockLeft && hasAdjacentLeft {
		return edgeDockNone
	}
	if dockSide == edgeDockRight && hasAdjacentRight {
		return edgeDockNone
	}
	return dockSide
}

// pointInPeekWakeBand reports whether a physical client Y coordinate falls inside the vertical
// interactive band of the pet while peeking at a screen edge. This keeps the exposed strip over
// the character body/bubbles wakeable while preserving click-through over transparent headroom.
func pointInPeekWakeBand(clientY int32, dpiScale float64, rects []hitRect, logicalH float64) bool {
	scale := normalizeEdgeDpiScale(dpiScale)
	cssY := float64(clientY) / scale

	hasValid := false
	var minY, maxY float64
	for _, r := range rects {
		if !isFinitePositiveRect(r) {
			continue
		}
		top := r.Y
		bottom := r.Y + r.H
		if !hasValid {
			minY = top
			maxY = bottom
			hasValid = true
		} else {
			if top < minY {
				minY = top
			}
			if bottom > maxY {
				maxY = bottom
			}
		}
	}

	if !hasValid {
		h := logicalH
		if h <= 0 || math.IsNaN(h) || math.IsInf(h, 0) {
			h = minPetStageLogicalH
		}
		minY = h * peekDefaultWakeBandMin
		maxY = h * peekDefaultWakeBandMax
	}

	return cssY >= minY && cssY <= maxY
}

// ComputeDropSnapPosition resolves the post-drag resting coordinates, left/right dock side,
// and bottom taskbar snap state for a window dropped inside the monitor work area.
func ComputeDropSnapPosition(
	winX, winY, winW, winH int32,
	work winRect,
	dpiScale float64,
	cfg EdgeHabitsConfig,
) (targetX, targetY int32, dockSide string, snappedBottom bool) {
	if winW <= 0 || winH <= 0 || work.Right <= work.Left || work.Bottom <= work.Top {
		return winX, winY, edgeDockNone, false
	}

	scale := normalizeEdgeDpiScale(dpiScale)
	workW := work.Right - work.Left
	workH := work.Bottom - work.Top

	// Vertical axis: taskbar bottom snap + safe clamping so the title/head never escapes above work.Top.
	targetY = winY
	snapDist := int32(math.Round(edgeSnapThresholdLogical * scale))
	if cfg.EdgeSnapEnabled && absInt32((winY+winH)-work.Bottom) <= snapDist {
		targetY = work.Bottom - winH
		snappedBottom = true
	}

	if workH <= winH {
		targetY = work.Top
		if targetY != work.Bottom-winH {
			snappedBottom = false
		}
	} else {
		if targetY < work.Top {
			targetY = work.Top
		}
		minVisibleH := int32(math.Round(float64(winH) * edgeSafeVisibleRatio))
		if minVisibleH < 1 {
			minVisibleH = 1
		}
		maxY := work.Bottom - minVisibleH
		if maxY < work.Top {
			maxY = work.Top
		}
		if targetY > maxY {
			targetY = maxY
		}
	}

	// Horizontal axis: left/right edge dock for peeking, or safe visibility clamp.
	targetX = winX
	edgeDist := int32(math.Round(edgePeekThresholdLogical * scale))
	if cfg.EdgePeekEnabled && canEdgePeekInWorkArea(work, winW, scale) {
		nearLeft := winX <= work.Left+edgeDist
		nearRight := winX+winW >= work.Right-edgeDist
		switch {
		case nearLeft && !nearRight:
			dockSide = edgeDockLeft
			targetX = work.Left
		case nearRight && !nearLeft:
			dockSide = edgeDockRight
			targetX = work.Right - winW
		case nearLeft && nearRight:
			if absInt32(winX-work.Left) <= absInt32((winX+winW)-work.Right) {
				dockSide = edgeDockLeft
				targetX = work.Left
			} else {
				dockSide = edgeDockRight
				targetX = work.Right - winW
			}
		}
	}

	if dockSide == edgeDockNone {
		minVisibleW := int32(math.Round(float64(winW) * edgeSafeVisibleRatio))
		if minVisibleW < 1 {
			minVisibleW = 1
		}
		if minVisibleW > workW {
			minVisibleW = workW
		}
		minX := work.Left - winW + minVisibleW
		maxX := work.Right - minVisibleW
		if targetX < minX {
			targetX = minX
		} else if targetX > maxX {
			targetX = maxX
		}
	}

	return targetX, targetY, dockSide, snappedBottom
}

// ComputePeekTargetX calculates the horizontal target X coordinate for a docked pet window
// in either retracted peeking mode (~38% visible) or fully expanded docked mode.
func ComputePeekTargetX(dockSide string, peeking bool, winW int32, work winRect) int32 {
	if winW <= 0 || work.Right <= work.Left {
		return work.Left
	}
	hidePx := int32(math.Round(float64(winW) * edgePeekHideRatio))
	if hidePx >= winW {
		hidePx = winW - 1
	}
	if hidePx < 0 {
		hidePx = 0
	}
	switch dockSide {
	case edgeDockLeft:
		if peeking {
			return work.Left - hidePx
		}
		return work.Left
	case edgeDockRight:
		if peeking {
			return work.Right - (winW - hidePx)
		}
		return work.Right - winW
	default:
		return work.Left
	}
}

// StepSmoothInt32 advances current toward target by factor and snaps cleanly to target
// once within 2px so smooth window slides always converge without jitter.
func StepSmoothInt32(current, target int32, factor float64) int32 {
	diff := target - current
	if diff == 0 {
		return target
	}
	if absInt32(diff) <= 2 {
		return target
	}
	if factor <= 0 || math.IsNaN(factor) || math.IsInf(factor, 0) {
		return current
	}
	if factor >= 1 {
		return target
	}
	step := int32(math.Round(float64(diff) * factor))
	if step == 0 {
		if diff > 0 {
			step = 1
		} else {
			step = -1
		}
	}
	next := current + step
	if (diff > 0 && next > target) || (diff < 0 && next < target) {
		return target
	}
	return next
}

// ResolveEdgeDockState maps internal dock/peek/snap flags to the canonical frontend EdgeDockState.
func ResolveEdgeDockState(dockSide string, peeking bool, snappedBottom bool) EdgeDockState {
	if peeking {
		switch dockSide {
		case edgeDockLeft:
			return EdgeStatePeekLeft
		case edgeDockRight:
			return EdgeStatePeekRight
		}
	}
	if snappedBottom {
		return EdgeStateSnappedBottom
	}
	return EdgeStateNormal
}
