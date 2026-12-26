//go:build windows

package desktopshell

import "testing"

func TestComputeCompanionPanelRectFourWayAndDpiScaling(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}

	// 1. Bottom-right pet opens horizontal Hub (544x364) cleanly to the left without touching petRC.
	petRight := winRect{Left: 1440, Top: 420, Right: 1900, Bottom: 1040}
	pLeft := ComputeCompanionPanelRect(petRight, work, PanelOpenRequest{
		Panel:  PanelKindHub,
		Width:  544,
		Height: 364,
	}, 1.0)
	if pLeft.Side != "left" {
		t.Fatalf("expected left dock for bottom-right pet, got %q", pLeft.Side)
	}
	if pLeft.Rect.Right != petRight.Left-companionPanelGapLogical || pLeft.Rect.Right-pLeft.Rect.Left != 544 || pLeft.Rect.Bottom-pLeft.Rect.Top != 364 {
		t.Fatalf("unexpected left dock rect: %+v", pLeft.Rect)
	}
	if pLeft.Rect.Left < work.Left || pLeft.Rect.Top < work.Top || pLeft.Rect.Bottom > work.Bottom {
		t.Fatalf("panel overflowed work area: %+v", pLeft.Rect)
	}

	// 2. Bottom-left pet automatically flips to right dock.
	petLeft := winRect{Left: 24, Top: 420, Right: 484, Bottom: 1040}
	anchorY := 520 // near bottom -> must clamp cleanly above work.Bottom - margin
	pRight := ComputeCompanionPanelRect(petLeft, work, PanelOpenRequest{
		Panel:   PanelKindMenu,
		Width:   240,
		Height:  330,
		AnchorY: &anchorY,
	}, 1.0)
	if pRight.Side != "right" || pRight.Rect.Left != petLeft.Right+companionPanelGapLogical {
		t.Fatalf("expected right dock next to left pet, got %+v", pRight)
	}
	if pRight.Rect.Bottom > work.Bottom-companionPanelWorkMarginLogical {
		t.Fatalf("expected anchorY clamped above taskbar margin, got %+v", pRight.Rect)
	}

	// 3. Landscape minigame (vertical direction) docks above bottom-anchored pet and clamps X inside work.Right.
	pTop := ComputeCompanionPanelRect(petRight, work, PanelOpenRequest{
		Panel:     PanelKindMinigame,
		Direction: PanelDirectionVertical,
		Width:     620,
		Height:    380,
	}, 1.0)
	if pTop.Side != "top" || pTop.Rect.Bottom != petRight.Top-companionPanelGapLogical {
		t.Fatalf("expected top dock above pet for landscape minigame, got %+v", pTop)
	}
	if pTop.Rect.Right > work.Right-companionPanelWorkMarginLogical || pTop.Rect.Left < work.Left+companionPanelWorkMarginLogical {
		t.Fatalf("expected horizontal X clamped within work margins, got %+v", pTop.Rect)
	}

	// 4. Landscape minigame flips to bottom when pet sits near top of screen.
	petTop := winRect{Left: 700, Top: 16, Right: 1160, Bottom: 636}
	pBottom := ComputeCompanionPanelRect(petTop, work, PanelOpenRequest{
		Panel:     PanelKindMinigame,
		Direction: PanelDirectionVertical,
		Width:     600,
		Height:    360,
	}, 1.0)
	if pBottom.Side != "bottom" || pBottom.Rect.Top != petTop.Bottom+companionPanelGapLogical {
		t.Fatalf("expected bottom dock when pet sits near screen top, got %+v", pBottom)
	}

	// 5. 150% DPI scales gap, dimensions, and anchor cleanly.
	work150 := winRect{Left: 0, Top: 0, Right: 2880, Bottom: 1560}
	pet150 := winRect{Left: 2100, Top: 630, Right: 2790, Bottom: 1560}
	p150 := ComputeCompanionPanelRect(pet150, work150, PanelOpenRequest{
		Panel:  PanelKindInteraction,
		Width:  268,
		Height: 280,
	}, 1.5)
	// 268*1.5 = 402, 280*1.5 = 420, gap = 12*1.5 = 18
	if p150.Side != "left" || p150.Rect.Right != pet150.Left-18 || p150.Rect.Right-p150.Rect.Left != 402 || p150.Rect.Bottom-p150.Rect.Top != 420 {
		t.Fatalf("unexpected 150%% DPI placement: %+v", p150)
	}
}

func TestComputeCompanionPanelRectHugsVisualBoundsAcrossScales(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	petWin := winRect{Left: 1300, Top: 400, Right: 1760, Bottom: 1020} // 460x620 outer window

	// Small 0.35x character sits inside x=175..335, centerY=455 inside the 460x620 window.
	vbSmall := &PetVisualBounds{
		LeftEdgeX:   175,
		RightEdgeX:  335,
		TopEdgeY:    340,
		BottomEdgeY: 570,
		CenterY:     455,
	}
	placed := ComputeCompanionPanelRect(petWin, work, PanelOpenRequest{
		Panel:        PanelKindHub,
		Width:        550,
		Height:       374,
		VisualBounds: vbSmall,
	}, 1.0)
	// Expected Right = 1300 + 175 - 12 = 1463 (extending smoothly into petWin's empty left margin!)
	if placed.Side != "left" || placed.Rect.Right != 1463 {
		t.Fatalf("expected panel Right=1463 hugging 0.35x visual bounds, got %+v", placed)
	}
	// Expected vertical center = 400 + 455 = 855 -> Top = 855 - 187 = 668 (clamped inside 1032) -> 1032 - 374 = 658
	if placed.Rect.Bottom != work.Bottom-companionPanelWorkMarginLogical {
		t.Fatalf("expected vertical center clamped cleanly above taskbar, got %+v", placed.Rect)
	}
}

func TestComputeCompanionPanelResizeRectPreservesFacingAnchor(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	petRight := winRect{Left: 1440, Top: 420, Right: 1900, Bottom: 1040}
	vb := &PetVisualBounds{
		LeftEdgeX:   80,
		RightEdgeX:  410,
		TopEdgeY:    180,
		BottomEdgeY: 590,
		CenterY:     385,
	}
	curLeft := winRect{Left: 1268, Top: 685, Right: 1508, Bottom: 925} // Right = 1440 + 80 - 12 = 1508

	// Growing taller from 240 -> 340 keeps Right anchored at 1508 (12px from visual leftEdgeX).
	resized := ComputeCompanionPanelResizeRect(curLeft, petRight, work, "left", nil, vb, 240, 340, 1.0)
	if resized.Right != 1508 || resized.Right-resized.Left != 240 || resized.Bottom-resized.Top != 340 {
		t.Fatalf("expected facing right edge anchored at 1508 with 240x340, got %+v", resized)
	}
	if resized.Bottom > work.Bottom-companionPanelWorkMarginLogical {
		t.Fatalf("resized panel overflowed bottom work margin: %+v", resized)
	}
}
