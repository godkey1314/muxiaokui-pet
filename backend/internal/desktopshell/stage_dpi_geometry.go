//go:build windows

package desktopshell

import "math"

const (
	minPetStageLogicalW     = 460
	maxPetStageLogicalW     = 760
	minPetStageLogicalH     = 620
	maxPetStageLogicalH     = 880
	minClampedStageLogicalW = 260
	minClampedStageLogicalH = 340
)

// DpiReconcileResult holds reconciled base logical stage dimensions after a DPI/monitor clamp.
type DpiReconcileResult struct {
	BaseLogicalW int
	BaseLogicalH int
}

func reconcileSingleAxisBaseLogical(
	actualPhys int32,
	desiredBase int,
	minClamped int,
	maxBase int,
	scale float64,
) int {
	totalLog := int(math.Round(float64(actualPhys) / scale))
	if totalLog < 1 {
		totalLog = minClamped
	}
	baseLogical := desiredBase
	if totalLog < baseLogical {
		baseLogical = totalLog
	}
	if baseLogical < minClamped {
		baseLogical = minClamped
	} else if baseLogical > maxBase {
		baseLogical = maxBase
	}
	return baseLogical
}

// ReconcileDpiClampedLogicalSize maps a DPI-clamped physical window size back into consistent
// base logical stage dimensions so the stage viewport never overflows the destination monitor.
func ReconcileDpiClampedLogicalSize(
	actualPhysW, actualPhysH int32,
	desiredBaseW, desiredBaseH int,
	dpiScale float64,
) DpiReconcileResult {
	scale := normalizeEdgeDpiScale(dpiScale)
	return DpiReconcileResult{
		BaseLogicalW: reconcileSingleAxisBaseLogical(actualPhysW, desiredBaseW, minClampedStageLogicalW, maxPetStageLogicalW, scale),
		BaseLogicalH: reconcileSingleAxisBaseLogical(actualPhysH, desiredBaseH, minClampedStageLogicalH, maxPetStageLogicalH, scale),
	}
}

// StageResizePlan describes the physical window adjustment when the desktop pet's logical base
// stage expands or shrinks for larger/smaller Live2D scales while preserving the character's
// horizontal center and bottom anchor inside the monitor work area.
type StageResizePlan struct {
	TargetX      int32
	TargetY      int32
	TargetW      int32
	TargetH      int32
	BaseLogicalW int
	BaseLogicalH int
}

// ComputeStageResizeRect recalculates window coordinates when the base logical stage size changes
// (for example scaling the pet from 0.35x -> 1.25x and back), anchoring the character's horizontal
// center and bottom edge inside work.
func ComputeStageResizeRect(
	curRect winRect,
	newBaseLogicalW, newBaseLogicalH int,
	dpiScale float64,
	work winRect,
) StageResizePlan {
	scale := normalizeEdgeDpiScale(dpiScale)
	baseLogW := newBaseLogicalW
	if baseLogW < minPetStageLogicalW {
		baseLogW = minPetStageLogicalW
	} else if baseLogW > maxPetStageLogicalW {
		baseLogW = maxPetStageLogicalW
	}
	baseLogH := newBaseLogicalH
	if baseLogH < minPetStageLogicalH {
		baseLogH = minPetStageLogicalH
	} else if baseLogH > maxPetStageLogicalH {
		baseLogH = maxPetStageLogicalH
	}

	curBaseW := curRect.Right - curRect.Left
	baseCenterX := curRect.Left + curBaseW/2
	baseBottom := curRect.Bottom

	newBasePhysW := int32(math.Round(float64(baseLogW) * scale))
	newBasePhysH := int32(math.Round(float64(baseLogH) * scale))
	if newBasePhysW < 1 {
		newBasePhysW = 1
	}
	if newBasePhysH < 1 {
		newBasePhysH = 1
	}

	hasWork := work.Right > work.Left && work.Bottom > work.Top
	if hasWork {
		workW := work.Right - work.Left
		workH := work.Bottom - work.Top
		if newBasePhysW > workW {
			newBasePhysW = workW
			baseLogW = int(math.Round(float64(newBasePhysW) / scale))
			if baseLogW < minClampedStageLogicalW {
				baseLogW = minClampedStageLogicalW
			}
		}
		if newBasePhysH > workH {
			newBasePhysH = workH
			baseLogH = int(math.Round(float64(newBasePhysH) / scale))
			if baseLogH < minClampedStageLogicalH {
				baseLogH = minClampedStageLogicalH
			}
		}
	}

	baseX := baseCenterX - newBasePhysW/2
	baseY := baseBottom - newBasePhysH
	if hasWork {
		if baseX+newBasePhysW > work.Right {
			baseX = work.Right - newBasePhysW
		}
		if baseX < work.Left {
			baseX = work.Left
		}
		if baseY+newBasePhysH > work.Bottom {
			baseY = work.Bottom - newBasePhysH
		}
		if baseY < work.Top {
			baseY = work.Top
		}
	}

	return StageResizePlan{
		TargetX:      baseX,
		TargetY:      baseY,
		TargetW:      newBasePhysW,
		TargetH:      newBasePhysH,
		BaseLogicalW: baseLogW,
		BaseLogicalH: baseLogH,
	}
}

// ComputeDpiChangedRect calculates the target physical window bounds when a transparent pet window
// moves to a monitor with a different DPI scale or when system DPI changes.
func ComputeDpiChangedRect(
	curRect winRect,
	cursor winPoint,
	dragging bool,
	logicalW, logicalH int,
	newScale float64,
	targetBounds winRect,
) (targetX, targetY, targetW, targetH int32) {
	scale := normalizeEdgeDpiScale(newScale)
	if logicalW <= 0 {
		logicalW = minPetStageLogicalW
	}
	if logicalH <= 0 {
		logicalH = minPetStageLogicalH
	}
	targetW = int32(math.Round(float64(logicalW) * scale))
	targetH = int32(math.Round(float64(logicalH) * scale))
	if targetW < 1 {
		targetW = 1
	}
	if targetH < 1 {
		targetH = 1
	}

	targetX = curRect.Left
	targetY = curRect.Top
	oldW := curRect.Right - curRect.Left
	oldH := curRect.Bottom - curRect.Top
	hasTargetBounds := targetBounds.Right > targetBounds.Left && targetBounds.Bottom > targetBounds.Top
	if hasTargetBounds {
		boundsW := targetBounds.Right - targetBounds.Left
		boundsH := targetBounds.Bottom - targetBounds.Top
		if targetW > boundsW {
			targetW = boundsW
		}
		if targetH > boundsH {
			targetH = boundsH
		}
	}

	if dragging && oldW > 0 && oldH > 0 {
		relX := float64(cursor.X-curRect.Left) / float64(oldW)
		relY := float64(cursor.Y-curRect.Top) / float64(oldH)
		if relX < 0.15 {
			relX = 0.15
		} else if relX > 0.85 {
			relX = 0.85
		}
		if relY < 0.15 {
			relY = 0.15
		} else if relY > 0.85 {
			relY = 0.85
		}
		targetX = cursor.X - int32(math.Round(relX*float64(targetW)))
		targetY = cursor.Y - int32(math.Round(relY*float64(targetH)))

		if hasTargetBounds {
			const centerMargin int32 = 2
			minCX := targetBounds.Left + centerMargin
			maxCX := targetBounds.Right - centerMargin
			if minCX > maxCX {
				minCX = (targetBounds.Left + targetBounds.Right) / 2
				maxCX = minCX
			}
			cx := targetX + targetW/2
			if cx < minCX {
				targetX = minCX - targetW/2
			} else if cx > maxCX {
				targetX = maxCX - targetW/2
			}

			minCY := targetBounds.Top + centerMargin
			maxCY := targetBounds.Bottom - centerMargin
			if minCY > maxCY {
				minCY = (targetBounds.Top + targetBounds.Bottom) / 2
				maxCY = minCY
			}
			cy := targetY + targetH/2
			if cy < minCY {
				targetY = minCY - targetH/2
			} else if cy > maxCY {
				targetY = maxCY - targetH/2
			}
		}
	} else if !dragging && hasTargetBounds {
		if targetX+targetW > targetBounds.Right {
			targetX = targetBounds.Right - targetW
		}
		if targetX < targetBounds.Left {
			targetX = targetBounds.Left
		}
		if targetY+targetH > targetBounds.Bottom {
			targetY = targetBounds.Bottom - targetH
		}
		if targetY < targetBounds.Top {
			targetY = targetBounds.Top
		}
	}
	return targetX, targetY, targetW, targetH
}
