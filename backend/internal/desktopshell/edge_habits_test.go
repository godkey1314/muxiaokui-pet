//go:build windows

package desktopshell

import (
	"math"
	"testing"
	"unsafe"
)

func TestComputeDropSnapPositionTaskbarBottomSnapAndDPI(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	cfg := DefaultEdgeHabitsConfig()

	// Within 36px at 100% DPI snaps cleanly to work.Bottom - winH.
	tx, ty, side, snapped := ComputeDropSnapPosition(700, 1040-620-36, 460, 620, work, 1.0, cfg)
	if !snapped || ty != 1040-620 || tx != 700 || side != "" {
		t.Fatalf("expected 100%% DPI bottom snap at exact threshold, got tx=%d ty=%d side=%q snapped=%v", tx, ty, side, snapped)
	}

	// Slightly overlapping taskbar within threshold also snaps cleanly up to taskbar top.
	tx, ty, side, snapped = ComputeDropSnapPosition(700, 1040-620+25, 460, 620, work, 1.0, cfg)
	if !snapped || ty != 1040-620 || tx != 700 || side != "" {
		t.Fatalf("expected slight taskbar overlap to snap cleanly, got tx=%d ty=%d side=%q snapped=%v", tx, ty, side, snapped)
	}

	// Outside 36px threshold at 100% DPI does NOT snap.
	tx, ty, side, snapped = ComputeDropSnapPosition(700, 1040-620-37, 460, 620, work, 1.0, cfg)
	if snapped || ty != 1040-620-37 || tx != 700 || side != "" {
		t.Fatalf("expected outside 36px threshold not to snap, got tx=%d ty=%d side=%q snapped=%v", tx, ty, side, snapped)
	}

	// High DPI (200%) scales snap threshold to 72px.
	work4K := winRect{Left: 0, Top: 0, Right: 3840, Bottom: 2100}
	tx, ty, side, snapped = ComputeDropSnapPosition(1200, 2100-1240-70, 920, 1240, work4K, 2.0, cfg)
	if !snapped || ty != 2100-1240 || tx != 1200 || side != "" {
		t.Fatalf("expected 200%% DPI bottom snap within 72px, got tx=%d ty=%d side=%q snapped=%v", tx, ty, side, snapped)
	}
	tx, ty, side, snapped = ComputeDropSnapPosition(1200, 2100-1240-80, 920, 1240, work4K, 2.0, cfg)
	if snapped || ty != 2100-1240-80 {
		t.Fatalf("expected 200%% DPI outside 72px not to snap, got tx=%d ty=%d side=%q snapped=%v", tx, ty, side, snapped)
	}

	// Above work.Top clamps window top back to work.Top.
	_, ty, _, snapped = ComputeDropSnapPosition(700, -120, 460, 620, work, 1.0, cfg)
	if ty != work.Top || snapped {
		t.Fatalf("expected above-top drop clamped to work.Top=%d, got ty=%d snapped=%v", work.Top, ty, snapped)
	}
}

func TestComputeDropSnapPositionLeftRightDockAndMultiMonitor(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	cfg := DefaultEdgeHabitsConfig()

	// Near left edge (<= 28px at 100% DPI) docks left.
	tx, ty, side, snapped := ComputeDropSnapPosition(28, 200, 460, 620, work, 1.0, cfg)
	if side != "left" || tx != 0 || ty != 200 || snapped {
		t.Fatalf("expected left dock at exact 28px threshold, got tx=%d ty=%d side=%q snapped=%v", tx, ty, side, snapped)
	}
	// Overshooting left edge still docks left cleanly.
	tx, _, side, _ = ComputeDropSnapPosition(-90, 200, 460, 620, work, 1.0, cfg)
	if side != "left" || tx != 0 {
		t.Fatalf("expected left overshoot to dock left at work.Left, got tx=%d side=%q", tx, side)
	}

	// Just outside left threshold stays undocked.
	tx, _, side, _ = ComputeDropSnapPosition(29, 200, 460, 620, work, 1.0, cfg)
	if side != "" || tx != 29 {
		t.Fatalf("expected 29px from left edge to stay undocked, got tx=%d side=%q", tx, side)
	}

	// Near right edge + bottom taskbar docks right AND snaps bottom together.
	tx, ty, side, snapped = ComputeDropSnapPosition(1920-460-20, 1040-620-18, 460, 620, work, 1.0, cfg)
	if side != "right" || tx != 1920-460 || !snapped || ty != 1040-620 {
		t.Fatalf("expected right dock + bottom snap, got tx=%d ty=%d side=%q snapped=%v", tx, ty, side, snapped)
	}

	// Secondary monitor with negative X coordinates (left of primary) at 150% DPI (edgeDist = 42px).
	leftMon := winRect{Left: -2560, Top: 0, Right: 0, Bottom: 1380}
	tx, _, side, _ = ComputeDropSnapPosition(-2560+40, 300, 690, 930, leftMon, 1.5, cfg)
	if side != "left" || tx != -2560 {
		t.Fatalf("expected negative-origin secondary monitor left dock, got tx=%d side=%q", tx, side)
	}
	tx, _, side, _ = ComputeDropSnapPosition(-690-40, 300, 690, 930, leftMon, 1.5, cfg)
	if side != "right" || tx != -690 {
		t.Fatalf("expected negative-origin secondary monitor right dock, got tx=%d side=%q", tx, side)
	}
}

func TestComputeDropSnapPositionNarrowWorkAreaAndIndependentToggles(t *testing.T) {
	cfg := DefaultEdgeHabitsConfig()

	// Narrow work area (width 490 <= winW 460 + 40) must NOT enter edge peek dock.
	narrowWork := winRect{Left: 0, Top: 0, Right: 490, Bottom: 800}
	tx, _, side, _ := ComputeDropSnapPosition(5, 100, 460, 620, narrowWork, 1.0, cfg)
	if side != "" || tx != 5 {
		t.Fatalf("expected narrow work area to skip edge peek docking, got tx=%d side=%q", tx, side)
	}

	// Off-screen drag on narrow work area clamps so at least 30% stays visible (never flies off-screen).
	tx, _, side, _ = ComputeDropSnapPosition(-420, 100, 460, 620, narrowWork, 1.0, cfg)
	minVisible := int32(math.Round(460 * 0.30))
	if side != "" || tx+460 < narrowWork.Left+minVisible {
		t.Fatalf("expected narrow work area left clamp preserving >=%dpx visible, got tx=%d side=%q", minVisible, tx, side)
	}

	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}

	// EdgeSnapEnabled=false disables bottom snapping while keeping edge peek intact.
	noSnap := EdgeHabitsConfig{EdgeSnapEnabled: false, EdgePeekEnabled: true}
	tx, ty, side, snapped := ComputeDropSnapPosition(15, 1040-620-12, 460, 620, work, 1.0, noSnap)
	if snapped || ty != 1040-620-12 {
		t.Fatalf("expected EdgeSnapEnabled=false not to snap bottom, got ty=%d snapped=%v", ty, snapped)
	}
	if side != "left" || tx != 0 {
		t.Fatalf("expected EdgePeekEnabled=true to still dock left when EdgeSnapEnabled=false, got tx=%d side=%q", tx, side)
	}

	// EdgePeekEnabled=false disables left/right dock while keeping bottom snap and 30% safe clamp intact.
	noPeek := EdgeHabitsConfig{EdgeSnapEnabled: true, EdgePeekEnabled: false}
	tx, ty, side, snapped = ComputeDropSnapPosition(10, 1040-620-12, 460, 620, work, 1.0, noPeek)
	if side != "" || tx != 10 {
		t.Fatalf("expected EdgePeekEnabled=false not to dock left, got tx=%d side=%q", tx, side)
	}
	if !snapped || ty != 1040-620 {
		t.Fatalf("expected EdgeSnapEnabled=true to still snap bottom when EdgePeekEnabled=false, got ty=%d snapped=%v", ty, snapped)
	}

	// Far off-screen drop with EdgePeekEnabled=false clamps to >=30% visible on both sides.
	tx, _, side, _ = ComputeDropSnapPosition(-450, 200, 460, 620, work, 1.0, noPeek)
	if side != "" || tx != -460+minVisible {
		t.Fatalf("expected off-screen left drop clamped to %d, got tx=%d side=%q", -460+minVisible, tx, side)
	}
	tx, _, side, _ = ComputeDropSnapPosition(1900, 200, 460, 620, work, 1.0, noPeek)
	if side != "" || tx != 1920-minVisible {
		t.Fatalf("expected off-screen right drop clamped to %d, got tx=%d side=%q", 1920-minVisible, tx, side)
	}
}

func TestComputePeekTargetXRetractAndExpand(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	const winW int32 = 460
	hidePx := int32(math.Round(float64(winW) * 0.62)) // 285px hidden, 175px (~38%) peeking

	if got := ComputePeekTargetX("left", false, winW, work); got != 0 {
		t.Fatalf("left expanded target: want 0, got %d", got)
	}
	if got := ComputePeekTargetX("left", true, winW, work); got != -hidePx {
		t.Fatalf("left peeking target: want %d, got %d", -hidePx, got)
	}
	if got := ComputePeekTargetX("right", false, winW, work); got != 1920-winW {
		t.Fatalf("right expanded target: want %d, got %d", 1920-winW, got)
	}
	if got := ComputePeekTargetX("right", true, winW, work); got != 1920-(winW-hidePx) {
		t.Fatalf("right peeking target: want %d, got %d", 1920-(winW-hidePx), got)
	}

	// Negative-origin monitor coordinates stay accurate.
	negWork := winRect{Left: -1920, Top: 0, Right: 0, Bottom: 1040}
	if got := ComputePeekTargetX("left", true, winW, negWork); got != -1920-hidePx {
		t.Fatalf("negative monitor left peek target: want %d, got %d", -1920-hidePx, got)
	}
	if got := ComputePeekTargetX("right", true, winW, negWork); got != -(winW - hidePx) {
		t.Fatalf("negative monitor right peek target: want %d, got %d", -(winW - hidePx), got)
	}
}

func TestStepSmoothInt32AlwaysConvergesWithoutJitter(t *testing.T) {
	for _, tc := range []struct {
		name   string
		start  int32
		target int32
		factor float64
	}{
		{"slide right", -285, 0, 0.28},
		{"slide left", 1460, 1745, 0.28},
		{"tiny factor still converges", 0, 20, 0.01},
		{"already within 2px snaps immediately", 100, 102, 0.28},
		{"negative distance within 2px snaps immediately", 102, 100, 0.28},
	} {
		cur := tc.start
		converged := false
		for step := 0; step < 200; step++ {
			next := StepSmoothInt32(cur, tc.target, tc.factor)
			// Verify monotonic approach with zero overshoot.
			if tc.start < tc.target && (next < cur || next > tc.target) {
				t.Fatalf("%s: non-monotonic/overshoot step cur=%d next=%d target=%d", tc.name, cur, next, tc.target)
			}
			if tc.start > tc.target && (next > cur || next < tc.target) {
				t.Fatalf("%s: non-monotonic/overshoot step cur=%d next=%d target=%d", tc.name, cur, next, tc.target)
			}
			cur = next
			if cur == tc.target {
				converged = true
				break
			}
		}
		if !converged {
			t.Fatalf("%s: failed to converge from %d to %d (stopped at %d)", tc.name, tc.start, tc.target, cur)
		}
	}

	// Degenerate factors behave deterministically.
	if got := StepSmoothInt32(10, 50, 0); got != 10 {
		t.Fatalf("zero factor should keep current=10, got %d", got)
	}
	if got := StepSmoothInt32(10, 50, math.NaN()); got != 10 {
		t.Fatalf("NaN factor should keep current=10, got %d", got)
	}
	if got := StepSmoothInt32(10, 50, 1.5); got != 50 {
		t.Fatalf("factor >= 1 should jump to target=50, got %d", got)
	}
}

func TestResolveEdgeDockState(t *testing.T) {
	if got := ResolveEdgeDockState("left", true, true); got != EdgeStatePeekLeft {
		t.Fatalf("want peek_left, got %q", got)
	}
	if got := ResolveEdgeDockState("right", true, false); got != EdgeStatePeekRight {
		t.Fatalf("want peek_right, got %q", got)
	}
	if got := ResolveEdgeDockState("right", false, true); got != EdgeStateSnappedBottom {
		t.Fatalf("want snapped_bottom, got %q", got)
	}
	if got := ResolveEdgeDockState("", false, false); got != EdgeStateNormal {
		t.Fatalf("want normal, got %q", got)
	}
}

func TestMonitorInfoABILayoutAndPointPacking(t *testing.T) {
	if got := unsafe.Sizeof(monitorInfo{}); got != 40 {
		t.Fatalf("Win32 MONITORINFO size must be 40 bytes, got %d", got)
	}
	if unsafe.Sizeof(uintptr(0)) == 8 {
		packed := packWinPointArg(-2, 500)
		if int32(uint32(packed)) != -2 || int32(uint32(packed>>32)) != 500 {
			t.Fatalf("unexpected packed POINT for (-2, 500): low=%d high=%d", int32(uint32(packed)), int32(uint32(packed>>32)))
		}
		packedNegY := packWinPointArg(1922, -10)
		if int32(uint32(packedNegY)) != 1922 || int32(uint32(packedNegY>>32)) != -10 {
			t.Fatalf("unexpected packed POINT for (1922, -10): low=%d high=%d", int32(uint32(packedNegY)), int32(uint32(packedNegY>>32)))
		}
	}
}

func TestFilterOuterDockSideBlocksSharedInnerMonitorEdges(t *testing.T) {
	if got := FilterOuterDockSide("left", true, false); got != "" {
		t.Fatalf("left shared inner edge must disable peek docking, got %q", got)
	}
	if got := FilterOuterDockSide("right", false, true); got != "" {
		t.Fatalf("right shared inner edge must disable peek docking, got %q", got)
	}
	if got := FilterOuterDockSide("left", false, true); got != "left" {
		t.Fatalf("left outer edge with adjacent monitor on right must stay dockable, got %q", got)
	}
	if got := FilterOuterDockSide("right", true, false); got != "right" {
		t.Fatalf("right outer edge with adjacent monitor on left must stay dockable, got %q", got)
	}
	if got := FilterOuterDockSide("", true, true); got != "" {
		t.Fatalf("undocked state must stay empty, got %q", got)
	}
}

func TestPointInPeekWakeBandPreservesTransparentHeadroom(t *testing.T) {
	// Body rect [y=200..600] + comic bubble [y=120..180] => vertical band [120..600].
	rects := []hitRect{
		{X: 110, Y: 200, W: 240, H: 400},
		{X: 80, Y: 120, W: 300, H: 60},
		{X: 0, Y: 0, W: 0, H: 50}, // invalid zero-width rect must be ignored
	}
	if pointInPeekWakeBand(50, 1.0, rects, 620) {
		t.Fatalf("transparent headroom above hit rects (y=50) must remain click-through")
	}
	if !pointInPeekWakeBand(150, 1.0, rects, 620) {
		t.Fatalf("cursor inside bubble band (y=150) should wake peeking pet")
	}
	if !pointInPeekWakeBand(420, 1.0, rects, 620) {
		t.Fatalf("cursor inside character body band (y=420) should wake peeking pet")
	}
	if pointInPeekWakeBand(615, 1.0, rects, 620) {
		t.Fatalf("cursor below hit rects (y=615) must remain click-through")
	}

	// 150% DPI scaling: CSS band [120..600] => physical [180..900].
	if pointInPeekWakeBand(150, 1.5, rects, 620) {
		t.Fatalf("150%% DPI physical y=150 (CSS 100) must stay click-through")
	}
	if !pointInPeekWakeBand(300, 1.5, rects, 620) {
		t.Fatalf("150%% DPI physical y=300 (CSS 200) should wake peeking pet")
	}

	// Empty / invalid rects fallback uses [0.28*logicalH, 0.98*logicalH].
	if pointInPeekWakeBand(100, 1.0, nil, 620) {
		t.Fatalf("empty rects fallback must keep top headroom (y=100 < 173.6) click-through")
	}
	if !pointInPeekWakeBand(300, 1.0, nil, 620) {
		t.Fatalf("empty rects fallback must capture body vertical band (y=300)")
	}
	if !pointInPeekWakeBand(300, 1.0, []hitRect{{X: 0, Y: 0, W: -10, H: 50}}, 0) {
		t.Fatalf("invalid rects and logicalH<=0 should fall back safely to default height 620")
	}
}

func TestComputeDropSnapPositionDegenerateInputsAndHighDPIMarginAndTieBreak(t *testing.T) {
	cfg := DefaultEdgeHabitsConfig()
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}

	// Degenerate window/work dimensions return input unchanged without panicking.
	tx, ty, side, snapped := ComputeDropSnapPosition(123, 456, 0, 620, work, 1.0, cfg)
	if tx != 123 || ty != 456 || side != "" || snapped {
		t.Fatalf("winW<=0 must return input unchanged, got tx=%d ty=%d side=%q snapped=%v", tx, ty, side, snapped)
	}
	tx, ty, side, snapped = ComputeDropSnapPosition(123, 456, 460, -10, work, 1.0, cfg)
	if tx != 123 || ty != 456 || side != "" || snapped {
		t.Fatalf("winH<=0 must return input unchanged, got tx=%d ty=%d side=%q snapped=%v", tx, ty, side, snapped)
	}
	tx, ty, side, snapped = ComputeDropSnapPosition(123, 456, 460, 620, winRect{Left: 100, Right: 100, Top: 0, Bottom: 500}, 1.0, cfg)
	if tx != 123 || ty != 456 || side != "" || snapped {
		t.Fatalf("empty work area must return input unchanged, got tx=%d ty=%d side=%q snapped=%v", tx, ty, side, snapped)
	}

	// Degenerate DPI scales (0, negative, NaN, Inf, >5) normalize cleanly to 1.0.
	for _, badScale := range []float64{0, -1.5, math.NaN(), math.Inf(1), 10.0} {
		tx, ty, side, snapped = ComputeDropSnapPosition(20, 1040-620-30, 460, 620, work, badScale, cfg)
		if side != "left" || tx != 0 || !snapped || ty != 1040-620 {
			t.Fatalf("dpiScale=%v should normalize to 1.0, got tx=%d ty=%d side=%q snapped=%v", badScale, tx, ty, side, snapped)
		}
	}

	// Short work area (workH <= winH) clamps top to work.Top and clears snappedBottom when bottom cannot align.
	shortWork := winRect{Left: 0, Top: 20, Right: 1920, Bottom: 520} // workH=500 < winH=620
	_, ty, _, snapped = ComputeDropSnapPosition(700, -100, 460, 620, shortWork, 1.0, cfg)
	if ty != shortWork.Top || snapped {
		t.Fatalf("workH < winH must clamp to work.Top=%d with snapped=false, got ty=%d snapped=%v", shortWork.Top, ty, snapped)
	}

	// High DPI (200%) scales edgePeekMinMarginLogical (40 * 2 = 80px).
	// Work width = winW(920) + 60 = 980 <= 920 + 80 => peek disabled.
	narrow200 := winRect{Left: 0, Top: 0, Right: 980, Bottom: 1600}
	_, _, side, _ = ComputeDropSnapPosition(10, 200, 920, 1240, narrow200, 2.0, cfg)
	if side != "" {
		t.Fatalf("200%% DPI workW=winW+60 must skip edge peek (scaled min margin=80), got side=%q", side)
	}
	// Work width = winW(920) + 90 = 1010 > 920 + 80 => peek enabled.
	// At 200% DPI edgeDist = 56px, so both edges overlap (90 <= 112): closer edge wins.
	tieWork := winRect{Left: 0, Top: 0, Right: 1010, Bottom: 1600}
	tx, _, side, _ = ComputeDropSnapPosition(30, 200, 920, 1240, tieWork, 2.0, cfg) // leftDist=30 <= 56, rightDist=60
	if side != "left" || tx != 0 {
		t.Fatalf("near left edge should pick left, got tx=%d side=%q", tx, side)
	}
	tx, _, side, _ = ComputeDropSnapPosition(40, 200, 920, 1240, tieWork, 2.0, cfg) // leftDist=40 <= 56, rightDist=50 <= 56
	if side != "left" || tx != 0 {
		t.Fatalf("both-edge overlap closer to left (40 vs 50) should pick left, got tx=%d side=%q", tx, side)
	}
	tx, _, side, _ = ComputeDropSnapPosition(50, 200, 920, 1240, tieWork, 2.0, cfg) // leftDist=50 <= 56, rightDist=40 <= 56
	if side != "right" || tx != 90 {
		t.Fatalf("both-edge overlap closer to right (50 vs 40) should pick right, got tx=%d side=%q", tx, side)
	}
}

func TestComputeDpiChangedRect(t *testing.T) {
	emptyBounds := winRect{}
	primaryWork := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1032}
	secondaryMon := winRect{Left: -2160, Top: -312, Right: 0, Bottom: 3528}

	// 1. Non-dragging 100% -> 150% inside work area keeps origin and scales dimensions cleanly.
	cur100 := winRect{Left: 500, Top: 200, Right: 960, Bottom: 820}
	x, y, w, h := ComputeDpiChangedRect(cur100, winPoint{X: 730, Y: 510}, false, 460, 620, 1.5, emptyBounds)
	if x != 500 || y != 200 || w != 690 || h != 930 {
		t.Fatalf("non-dragging 100%%->150%% mismatch: got (%d,%d,%d,%d)", x, y, w, h)
	}

	// 2. Non-dragging 100% -> 150% on bottom-right docked pet clamps inside work area instead of going off-screen.
	curBottomRight := winRect{Left: 1440, Top: 412, Right: 1900, Bottom: 1032}
	x, y, w, h = ComputeDpiChangedRect(curBottomRight, winPoint{X: 0, Y: 0}, false, 460, 620, 1.5, primaryWork)
	if w != 690 || h != 930 || x+w > primaryWork.Right || y+h > primaryWork.Bottom || x < primaryWork.Left || y < primaryWork.Top {
		t.Fatalf("non-dragging bottom-right clamp failed: got (%d,%d,%d,%d) work=%+v", x, y, w, h, primaryWork)
	}

	// 3. Non-dragging 150% -> 100% shrinks physical bounds cleanly back to logical size.
	cur150 := winRect{Left: -1400, Top: 400, Right: -710, Bottom: 1330}
	x, y, w, h = ComputeDpiChangedRect(cur150, winPoint{X: -1055, Y: 865}, false, 460, 620, 1.0, secondaryMon)
	if x != -1400 || y != 400 || w != 460 || h != 620 {
		t.Fatalf("non-dragging 150%%->100%% mismatch: got (%d,%d,%d,%d)", x, y, w, h)
	}

	// 4. Dragging from 100% -> 150% preserves center grab ratio (0.5, 0.5) under cursor inside target monitor.
	cursorCenter := winPoint{X: -800, Y: 510}
	curCrossing := winRect{Left: -1030, Top: 200, Right: -570, Bottom: 820}
	x, y, w, h = ComputeDpiChangedRect(curCrossing, cursorCenter, true, 460, 620, 1.5, secondaryMon)
	if w != 690 || h != 930 || x != cursorCenter.X-345 || y != cursorCenter.Y-465 {
		t.Fatalf("dragging center 100%%->150%% mismatch: got (%d,%d,%d,%d)", x, y, w, h)
	}

	// 5. Dragging from high DPI (150% left monitor) into low DPI (100% primary monitor) while gripping
	// trailing left half (relX=0.2) must NOT bounce the shrunk window center back into the left 150% monitor.
	curCrossTo100 := winRect{Left: -344, Top: 200, Right: 346, Bottom: 1130} // center X = +1 (just entered primary)
	trailingCursor := winPoint{X: -344 + int32(math.Round(690*0.20)), Y: 500}
	x, y, w, h = ComputeDpiChangedRect(curCrossTo100, trailingCursor, true, 460, 620, 1.0, primaryWork)
	newCenterX := x + w/2
	if w != 460 || h != 620 || newCenterX < primaryWork.Left+2 {
		t.Fatalf("150%%->100%% trailing grab bounced back to old monitor: got rect=(%d,%d,%d,%d) centerX=%d", x, y, w, h, newCenterX)
	}

	// 6. Dragging with extreme out-of-window cursor clamps grab ratio to [0.15, 0.85].
	extremeCursor := winPoint{X: -1500, Y: 1500}
	x, y, w, h = ComputeDpiChangedRect(cur150, extremeCursor, true, 460, 620, 1.0, emptyBounds)
	wantX := extremeCursor.X - int32(math.Round(0.15*460))
	wantY := extremeCursor.Y - int32(math.Round(0.85*620))
	if w != 460 || h != 620 || x != wantX || y != wantY {
		t.Fatalf("dragging extreme clamp mismatch: got (%d,%d,%d,%d), want (%d,%d,460,620)", x, y, w, h, wantX, wantY)
	}

	// 7. Degenerate DPI / logical dimensions fall back deterministically to 1.0 / 460x620.
	x, y, w, h = ComputeDpiChangedRect(cur100, cursorCenter, false, 0, -10, math.NaN(), emptyBounds)
	if x != 500 || y != 200 || w != 460 || h != 620 {
		t.Fatalf("degenerate input fallback mismatch: got (%d,%d,%d,%d)", x, y, w, h)
	}

	// 8. Enlarged dynamic stage (760x880) dragged onto smaller 150% DPI monitor clamps physical size inside target bounds.
	smallHighDpiMon := winRect{Left: 0, Top: 0, Right: 1000, Bottom: 900}
	x, y, w, h = ComputeDpiChangedRect(
		winRect{Left: 100, Top: 100, Right: 860, Bottom: 980},
		winPoint{X: 500, Y: 450},
		true,
		760,
		880,
		1.5,
		smallHighDpiMon,
	)
	if w > 1000 || h > 900 {
		t.Fatalf("enlarged stage must clamp inside smaller destination monitor: got w=%d h=%d bounds=%+v", w, h, smallHighDpiMon)
	}
	x2, y2, w2, h2 := ComputeDpiChangedRect(
		winRect{Left: 400, Top: 200, Right: 1160, Bottom: 1080},
		winPoint{},
		false,
		760,
		880,
		1.5,
		smallHighDpiMon,
	)
	if w2 != 1000 || h2 != 900 || x2 != 0 || y2 != 0 {
		t.Fatalf("non-dragging oversized stage must fit destination work area cleanly: got (%d,%d,%d,%d)", x2, y2, w2, h2)
	}
}

func TestComputeStageResizeRectPreservesCenterAndBottom(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}

	// 1. Growing centered pet from 460x620 -> 562x708 preserves horizontal center and bottom edge.
	curCentered := winRect{Left: 730, Top: 420, Right: 1190, Bottom: 1040} // centerX=960, bottom=1040
	p1 := ComputeStageResizeRect(curCentered, 562, 708, 1.0, work)
	if p1.TargetW != 562 || p1.TargetH != 708 || p1.TargetX != 960-281 || p1.TargetY != 1040-708 {
		t.Fatalf("centered stage growth mismatch: %+v", p1)
	}
	if p1.BaseLogicalW != 562 || p1.BaseLogicalH != 708 {
		t.Fatalf("base logical dimensions mismatch: %+v", p1)
	}

	// 2. Growing bottom-right pet clamps cleanly inside work.Right while preserving bottom alignment.
	curBottomRight := winRect{Left: 1440, Top: 420, Right: 1900, Bottom: 1040}
	p2 := ComputeStageResizeRect(curBottomRight, 652, 828, 1.0, work)
	if p2.TargetX+p2.TargetW > work.Right || p2.TargetY+p2.TargetH != work.Bottom || p2.TargetY < work.Top {
		t.Fatalf("bottom-right growth must stay clamped inside work area: %+v", p2)
	}

	// 3. Shrinking back to 460x620 restores compact base size cleanly.
	curLarge := winRect{Left: 679, Top: 332, Right: 1241, Bottom: 1040} // center=960
	p4 := ComputeStageResizeRect(curLarge, 460, 620, 1.0, work)
	if p4.TargetW != 460 || p4.TargetH != 620 || p4.TargetX != 960-230 || p4.TargetY != 1040-620 {
		t.Fatalf("shrinking back to 460x620 mismatch: %+v", p4)
	}

	// 4. High DPI (150%) on smaller work area caps physical stage height inside work area.
	smallWork := winRect{Left: 0, Top: 0, Right: 1280, Bottom: 960}
	p5 := ComputeStageResizeRect(winRect{Left: 200, Top: 100, Right: 890, Bottom: 960}, 760, 880, 1.5, smallWork)
	if p5.TargetW > 1280 || p5.TargetH > 960 || p5.TargetX < 0 || p5.TargetY < 0 {
		t.Fatalf("high DPI stage resize must cap inside small work area: %+v", p5)
	}

	// 5. Common 14-inch 1080p laptop at 175% DPI (workH=1032 => logical height 590 < 620):
	laptop175 := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1032}
	p6 := ComputeStageResizeRect(winRect{Left: 1000, Top: 0, Right: 1805, Bottom: 1032}, 460, 620, 1.75, laptop175)
	if p6.TargetH != 1032 || p6.BaseLogicalH != 590 {
		t.Fatalf("175%% laptop workH clamp mismatch: got TargetH=%d BaseLogicalH=%d", p6.TargetH, p6.BaseLogicalH)
	}
	appClamped := &petStageLayout{baseLogicalW: p6.BaseLogicalW, baseLogicalH: p6.BaseLogicalH}
	if appClamped.effectiveBaseLogicalH() != 590 {
		t.Fatalf("effectiveBaseLogicalH must preserve clamped 590 instead of resetting to 620, got %d", appClamped.effectiveBaseLogicalH())
	}

	// 6. ReconcileDpiClampedLogicalSize converges base dimensions cleanly when high DPI monitor clamps bounds.
	r1 := ReconcileDpiClampedLogicalSize(1000, 900, 760, 880, 1.5)
	if r1.BaseLogicalW != 667 || r1.BaseLogicalH != 600 {
		t.Fatalf("clamped DPI reconciliation mismatch: %+v", r1)
	}
}
