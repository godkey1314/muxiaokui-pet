//go:build windows

package desktopshell

import "math"

const (
	PanelKindMenu        = "menu"
	PanelKindInteraction = "interaction"
	PanelKindHub         = "hub"
	PanelKindMinigame    = "minigame"

	PanelDirectionHorizontal = "horizontal"
	PanelDirectionVertical   = "vertical"

	minCompanionPanelLogicalW       = 160
	maxCompanionPanelLogicalW       = 760
	minCompanionPanelLogicalH       = 80
	maxCompanionPanelLogicalH       = 720
	companionPanelGapLogical        = 12
	companionPanelWorkMarginLogical = 8
	minAnchorYLogical               = -400
	maxAnchorYLogical               = 2000
	minVisualBoundCoordLogical      = -600
	maxVisualBoundCoordLogical      = 2400
)

// PetVisualBounds describes the actual visible silhouette bounds of the Live2D character
// (plus its adjacent orb control rail) in petHwnd stage-local logical CSS pixels.
// Docking against PetVisualBounds instead of the outer 460x620 petRC eliminates empty
// transparent air gaps when the character is scaled down (e.g. 0.35x or 1.00x).
type PetVisualBounds struct {
	LeftEdgeX   float64 `json:"leftEdgeX"`
	RightEdgeX  float64 `json:"rightEdgeX"`
	TopEdgeY    float64 `json:"topEdgeY"`
	BottomEdgeY float64 `json:"bottomEdgeY"`
	CenterY     float64 `json:"centerY"`
}

// PanelOpenRequest describes a request to position and display the independent companion
// panel HWND next to the pet's visible silhouette.
type PanelOpenRequest struct {
	Panel        string           // "menu" | "interaction" | "hub" | "minigame"
	Direction    string           // "" | "horizontal" | "vertical"
	Width        int              // logical CSS pixels
	Height       int              // logical CSS pixels
	AnchorY      *int             // optional stage-local logical Y anchor
	PreferSide   string           // "" | "auto" | "left" | "right" | "top" | "bottom"
	Focus        bool             // whether to activate foreground focus on the companion panel HWND
	Seq          int              // monotonic sequence token (-1 if omitted)
	VisualBounds *PetVisualBounds // optional stage-local character + rail silhouette bounds
}

// CompanionPanelPlacement holds the chosen dock side and physical desktop rectangle for panelHwnd.
type CompanionPanelPlacement struct {
	Side string
	Rect winRect
}

type petVisualAnchor struct {
	left    int32
	right   int32
	top     int32
	bottom  int32
	centerX int32
	centerY int32
}

func isFiniteCoord(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) &&
		v >= minVisualBoundCoordLogical && v <= maxVisualBoundCoordLogical
}

func isValidPetVisualBounds(vb *PetVisualBounds) bool {
	if vb == nil {
		return false
	}
	if !isFiniteCoord(vb.LeftEdgeX) || !isFiniteCoord(vb.RightEdgeX) ||
		!isFiniteCoord(vb.TopEdgeY) || !isFiniteCoord(vb.BottomEdgeY) ||
		!isFiniteCoord(vb.CenterY) {
		return false
	}
	return vb.RightEdgeX > vb.LeftEdgeX && vb.BottomEdgeY > vb.TopEdgeY
}

func resolvePetVisualAnchor(petRC winRect, vb *PetVisualBounds, scale float64) petVisualAnchor {
	if isValidPetVisualBounds(vb) {
		left := petRC.Left + int32(math.Round(vb.LeftEdgeX*scale))
		right := petRC.Left + int32(math.Round(vb.RightEdgeX*scale))
		top := petRC.Top + int32(math.Round(vb.TopEdgeY*scale))
		bottom := petRC.Top + int32(math.Round(vb.BottomEdgeY*scale))
		centerY := petRC.Top + int32(math.Round(vb.CenterY*scale))
		return petVisualAnchor{
			left:    left,
			right:   right,
			top:     top,
			bottom:  bottom,
			centerX: (left + right) / 2,
			centerY: centerY,
		}
	}
	petW := petRC.Right - petRC.Left
	petH := petRC.Bottom - petRC.Top
	return petVisualAnchor{
		left:    petRC.Left,
		right:   petRC.Right,
		top:     petRC.Top,
		bottom:  petRC.Bottom,
		centerX: petRC.Left + petW/2,
		centerY: petRC.Top + petH/2,
	}
}

func isValidCompanionPanelKind(kind string) bool {
	switch kind {
	case PanelKindMenu, PanelKindInteraction, PanelKindHub, PanelKindMinigame:
		return true
	default:
		return false
	}
}

func isTransientCompanionPanelKind(kind string) bool {
	return kind == PanelKindMenu || kind == PanelKindInteraction
}

func isValidPanelDirection(dir string) bool {
	return dir == "" || dir == PanelDirectionHorizontal || dir == PanelDirectionVertical
}

func isValidPanelPreferSide(side string) bool {
	switch side {
	case "", "auto", "left", "right", "top", "bottom":
		return true
	default:
		return false
	}
}

func clampPanelLogicalDims(logicalW, logicalH int) (w, h int) {
	w = logicalW
	if w < minCompanionPanelLogicalW {
		w = minCompanionPanelLogicalW
	} else if w > maxCompanionPanelLogicalW {
		w = maxCompanionPanelLogicalW
	}
	h = logicalH
	if h < minCompanionPanelLogicalH {
		h = minCompanionPanelLogicalH
	} else if h > maxCompanionPanelLogicalH {
		h = maxCompanionPanelLogicalH
	}
	return w, h
}

func clampAxisIntoWork(pos, size, workMin, workMax, margin int32) (clampedPos, clampedSize int32) {
	clampedSize = size
	if clampedSize < 1 {
		clampedSize = 1
	}
	if workMax <= workMin {
		return pos, clampedSize
	}
	lo := workMin + margin
	hi := workMax - margin
	if hi <= lo {
		lo = workMin
		hi = workMax
	}
	avail := hi - lo
	if avail > 0 && clampedSize > avail {
		clampedSize = avail
	}
	clampedPos = pos
	if clampedPos+clampedSize > hi {
		clampedPos = hi - clampedSize
	}
	if clampedPos < lo {
		clampedPos = lo
	}
	return clampedPos, clampedSize
}

// ComputeCompanionPanelRect calculates the physical screen coordinates for the independent
// companion panel HWND around the pet's visible silhouette without moving or resizing petRC.
func ComputeCompanionPanelRect(
	petRC, workRC winRect,
	req PanelOpenRequest,
	dpiScale float64,
) CompanionPanelPlacement {
	scale := normalizeEdgeDpiScale(dpiScale)
	logW, logH := clampPanelLogicalDims(req.Width, req.Height)
	panelW := int32(math.Round(float64(logW) * scale))
	panelH := int32(math.Round(float64(logH) * scale))
	gap := int32(math.Round(float64(companionPanelGapLogical) * scale))
	margin := int32(math.Round(float64(companionPanelWorkMarginLogical) * scale))

	hasWorkX := workRC.Right > workRC.Left
	hasWorkY := workRC.Bottom > workRC.Top
	if hasWorkX {
		_, panelW = clampAxisIntoWork(workRC.Left, panelW, workRC.Left, workRC.Right, margin)
	}
	if hasWorkY {
		_, panelH = clampAxisIntoWork(workRC.Top, panelH, workRC.Top, workRC.Bottom, margin)
	}

	anchor := resolvePetVisualAnchor(petRC, req.VisualBounds, scale)

	if req.Direction == PanelDirectionVertical || req.PreferSide == "top" || req.PreferSide == "bottom" {
		side := "top"
		if hasWorkY {
			topAvail := (anchor.top - gap) - (workRC.Top + margin)
			bottomAvail := (workRC.Bottom - margin) - (anchor.bottom + gap)
			switch {
			case req.PreferSide == "bottom" && bottomAvail >= panelH:
				side = "bottom"
			case req.PreferSide == "top" && topAvail >= panelH:
				side = "top"
			case topAvail >= panelH:
				side = "top"
			case bottomAvail >= panelH:
				side = "bottom"
			case topAvail >= bottomAvail:
				side = "top"
			default:
				side = "bottom"
			}
		} else if req.PreferSide == "bottom" {
			side = "bottom"
		}

		rawY := anchor.top - gap - panelH
		if side == "bottom" {
			rawY = anchor.bottom + gap
		}
		rawX := anchor.centerX - panelW/2
		finalX, finalW := clampAxisIntoWork(rawX, panelW, workRC.Left, workRC.Right, margin)
		finalY, finalH := clampAxisIntoWork(rawY, panelH, workRC.Top, workRC.Bottom, margin)
		return CompanionPanelPlacement{
			Side: side,
			Rect: winRect{
				Left:   finalX,
				Top:    finalY,
				Right:  finalX + finalW,
				Bottom: finalY + finalH,
			},
		}
	}

	side := "left"
	if hasWorkX {
		leftAvail := (anchor.left - gap) - (workRC.Left + margin)
		rightAvail := (workRC.Right - margin) - (anchor.right + gap)
		switch {
		case req.PreferSide == "right" && rightAvail >= panelW:
			side = "right"
		case req.PreferSide == "left" && leftAvail >= panelW:
			side = "left"
		case leftAvail >= panelW:
			side = "left"
		case rightAvail >= panelW:
			side = "right"
		case leftAvail >= rightAvail:
			side = "left"
		default:
			side = "right"
		}
	} else if req.PreferSide == "right" {
		side = "right"
	}

	rawX := anchor.left - gap - panelW
	if side == "right" {
		rawX = anchor.right + gap
	}
	rawY := anchor.centerY - panelH/2
	if req.AnchorY != nil {
		rawY = petRC.Top + int32(math.Round(float64(*req.AnchorY)*scale))
	}
	finalX, finalW := clampAxisIntoWork(rawX, panelW, workRC.Left, workRC.Right, margin)
	finalY, finalH := clampAxisIntoWork(rawY, panelH, workRC.Top, workRC.Bottom, margin)
	return CompanionPanelPlacement{
		Side: side,
		Rect: winRect{
			Left:   finalX,
			Top:    finalY,
			Right:  finalX + finalW,
			Bottom: finalY + finalH,
		},
	}
}

// ComputeCompanionPanelResizeRect updates an already-visible companion panel's dimensions while
// preserving its active dock side and keeping the edge facing the pet silhouette anchored.
func ComputeCompanionPanelResizeRect(
	curPanelRC, petRC, workRC winRect,
	activeSide string,
	anchorY *int,
	vb *PetVisualBounds,
	newLogicalW, newLogicalH int,
	dpiScale float64,
) winRect {
	scale := normalizeEdgeDpiScale(dpiScale)
	logW, logH := clampPanelLogicalDims(newLogicalW, newLogicalH)
	panelW := int32(math.Round(float64(logW) * scale))
	panelH := int32(math.Round(float64(logH) * scale))
	gap := int32(math.Round(float64(companionPanelGapLogical) * scale))
	margin := int32(math.Round(float64(companionPanelWorkMarginLogical) * scale))

	if workRC.Right > workRC.Left {
		_, panelW = clampAxisIntoWork(workRC.Left, panelW, workRC.Left, workRC.Right, margin)
	}
	if workRC.Bottom > workRC.Top {
		_, panelH = clampAxisIntoWork(workRC.Top, panelH, workRC.Top, workRC.Bottom, margin)
	}

	anchor := resolvePetVisualAnchor(petRC, vb, scale)
	rawX := curPanelRC.Left
	rawY := curPanelRC.Top
	switch activeSide {
	case "left":
		rawX = anchor.left - gap - panelW
		if anchorY == nil {
			rawY = anchor.centerY - panelH/2
		}
	case "right":
		rawX = anchor.right + gap
		if anchorY == nil {
			rawY = anchor.centerY - panelH/2
		}
	case "top":
		rawX = anchor.centerX - panelW/2
		rawY = anchor.top - gap - panelH
	case "bottom":
		rawX = anchor.centerX - panelW/2
		rawY = anchor.bottom + gap
	}

	finalX, finalW := clampAxisIntoWork(rawX, panelW, workRC.Left, workRC.Right, margin)
	finalY, finalH := clampAxisIntoWork(rawY, panelH, workRC.Top, workRC.Bottom, margin)
	return winRect{
		Left:   finalX,
		Top:    finalY,
		Right:  finalX + finalW,
		Bottom: finalY + finalH,
	}
}
