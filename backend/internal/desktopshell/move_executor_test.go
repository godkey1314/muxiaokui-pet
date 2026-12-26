//go:build windows

package desktopshell

import (
	"math"
	"testing"
)

func TestPetMoveStateHorizontalWalkAndHop(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	const winW, winH int32 = 400, 560
	const startX, startY int32 = 760, 480

	// Glide style (default): starts immediately without lead-in, constant Y, throttled walk_step, completed move_end.
	var walk PetMoveState
	walk.SetSeed(42)
	started, startEv := walk.Start(PetMoveConfig{
		MoveID:             "mv_walk_1",
		Mode:               MoveModeHorizontal,
		Direction:          MoveDirectionRight,
		MotionStyle:        MoveMotionStyleGlide,
		SpeedLogical:       150,
		DurationMS:         4000,
		MinDistanceLogical: new(float64(180)),
		MaxDistanceLogical: new(float64(260)),
	}, startX, startY, winW, winH, work, 1.0)
	if !started || startEv == nil {
		t.Fatalf("expected walk move to start, got started=%v ev=%+v", started, startEv)
	}
	if startEv.Kind != "roam_start" || startEv.SessionID != "mv_walk_1" || startEv.Dir != 1 {
		t.Fatalf("unexpected start event: %+v", startEv)
	}

	curX, curY := startX, startY
	// Glide must move immediately on the first step (no stand-up lead-in delay).
	nx0, ny0, moved0, done0, _ := walk.Step(0.02, curX, curY, winW, winH, work, 1.0)
	if !moved0 || done0 || nx0 <= startX || ny0 != startY {
		t.Fatalf("expected immediate horizontal glide movement, got nx=%d ny=%d moved=%v done=%v", nx0, ny0, moved0, done0)
	}
	curX, curY = nx0, ny0

	walkSteps := 0
	var endEv *PhysicsEvent
	for range 300 {
		nx, ny, _, done, evs := walk.Step(0.02, curX, curY, winW, winH, work, 1.0)
		if ny != startY {
			t.Fatalf("horizontal walk must keep Y=%d, got %d", startY, ny)
		}
		if nx < work.Left || nx > work.Right-winW {
			t.Fatalf("horizontal walk out of bounds: nx=%d", nx)
		}
		curX, curY = nx, ny
		for i := range evs {
			ev := evs[i]
			switch ev.Kind {
			case "walk_step":
				walkSteps++
				if ev.SessionID != "mv_walk_1" || ev.Dir != 1 {
					t.Fatalf("unexpected walk_step: %+v", ev)
				}
			case "move_end":
				cp := ev
				endEv = &cp
			}
		}
		if done {
			break
		}
	}
	if walk.Active || endEv == nil || endEv.Reason != MoveReasonCompleted || endEv.SessionID != "mv_walk_1" {
		t.Fatalf("expected completed move_end, active=%v endEv=%+v", walk.Active, endEv)
	}
	if walkSteps < 5 {
		t.Fatalf("expected throttled walk_step events, got %d", walkSteps)
	}
	traveled := curX - startX
	if traveled < 179 || traveled > 261 {
		t.Fatalf("expected traveled distance in [180,260], got %d", traveled)
	}

	// Hop style: lifts upward mid-flight and returns strictly to startY on arrival.
	var hop PetMoveState
	hop.SetSeed(7)
	started, _ = hop.Start(PetMoveConfig{
		MoveID:             "mv_hop_1",
		Mode:               MoveModeHorizontal,
		Direction:          MoveDirectionLeft,
		MotionStyle:        MoveMotionStyleHop,
		SpeedLogical:       160,
		DurationMS:         4000,
		MinDistanceLogical: new(float64(200)),
		MaxDistanceLogical: new(float64(240)),
	}, startX, startY, winW, winH, work, 1.0)
	if !started {
		t.Fatal("expected hop move to start")
	}
	curX, curY = startX, startY
	sawHopLift := false
	finished := false
	for range 300 {
		nx, ny, _, done, _ := hop.Step(0.02, curX, curY, winW, winH, work, 1.0)
		if ny < startY {
			sawHopLift = true
		}
		if ny < work.Top || ny > work.Bottom-winH {
			t.Fatalf("hop Y out of bounds: ny=%d", ny)
		}
		curX, curY = nx, ny
		if done {
			finished = true
			break
		}
	}
	if !finished {
		t.Fatal("expected hop move to finish")
	}
	if !sawHopLift {
		t.Fatal("expected hop move to produce upward arc")
	}
	if curY != startY {
		t.Fatalf("expected hop move to land back at startY=%d, got %d", startY, curY)
	}
	if curX >= startX {
		t.Fatalf("expected leftward hop to move left of %d, got %d", startX, curX)
	}
}

func TestPetMoveStateHorizontalEdgeFlipAndTooNarrow(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	const winW, winH int32 = 400, 560

	// Near left edge (< 24px clearance) asking to go left must flip right cleanly.
	var m PetMoveState
	m.SetSeed(1)
	started, ev := m.Start(PetMoveConfig{
		MoveID:       "edge_left",
		Mode:         MoveModeHorizontal,
		Direction:    MoveDirectionLeft,
		SpeedLogical: 120,
		DurationMS:   2500,
	}, 10, 480, winW, winH, work, 1.0)
	if !started || ev == nil || ev.Dir != 1 || m.TargetX <= 10 {
		t.Fatalf("expected left-edge flip to right, started=%v ev=%+v targetX=%v", started, ev, m.TargetX)
	}

	// Near right edge (< 24px clearance) asking to go right must flip left cleanly.
	started, ev = m.Start(PetMoveConfig{
		MoveID:       "edge_right",
		Mode:         MoveModeHorizontal,
		Direction:    MoveDirectionRight,
		SpeedLogical: 120,
		DurationMS:   2500,
	}, work.Right-winW-8, 480, winW, winH, work, 1.0)
	if !started || ev == nil || ev.Dir != -1 || m.TargetX >= float64(work.Right-winW-8) {
		t.Fatalf("expected right-edge flip to left, started=%v ev=%+v targetX=%v", started, ev, m.TargetX)
	}

	// Work area too narrow (< 24px room on both sides) must return started=false.
	narrowWork := winRect{Left: 0, Top: 0, Right: 420, Bottom: 1040}
	started, ev = m.Start(PetMoveConfig{
		MoveID:       "too_narrow",
		Mode:         MoveModeHorizontal,
		Direction:    MoveDirectionRandom,
		SpeedLogical: 120,
		DurationMS:   2500,
	}, 10, 480, winW, winH, narrowWork, 1.0)
	if started || ev != nil || m.Active {
		t.Fatalf("expected narrow work area to refuse move, started=%v ev=%+v active=%v", started, ev, m.Active)
	}
}

func TestPetMoveStatePlane2DBoundsAndDiagonalSpeedCap(t *testing.T) {
	work := winRect{Left: 100, Top: 50, Right: 2020, Bottom: 1130}
	const winW, winH int32 = 450, 600
	const dpiScale = 1.5
	const speedLogical = 180.0

	starts := [][2]int32{
		{900, 300},
		{100, 50},
		{1570, 530},
		{105, 520},
	}

	for idx, pt := range starts {
		var m PetMoveState
		m.SetSeed(int64(100 + idx))
		started, ev := m.Start(PetMoveConfig{
			MoveID:             "plane_test",
			Mode:               MoveModePlane2D,
			SpeedLogical:       speedLogical,
			DurationMS:         5000,
			MinDistanceLogical: new(float64(120)),
			MaxDistanceLogical: new(float64(360)),
		}, pt[0], pt[1], winW, winH, work, dpiScale)
		if !started || ev == nil || ev.Kind != "roam_start" {
			t.Fatalf("start[%d] failed: started=%v ev=%+v", idx, started, ev)
		}

		curX, curY := pt[0], pt[1]
		prevFloatX, prevFloatY := m.CurX, m.CurY
		finished := false
		maxStepSpeedLogical := 0.0

		for range 400 {
			nx, ny, _, done, evs := m.Step(0.02, curX, curY, winW, winH, work, dpiScale)
			if nx < work.Left || nx > work.Right-winW || ny < work.Top || ny > work.Bottom-winH {
				t.Fatalf("start[%d] stepped outside work area: (%d,%d)", idx, nx, ny)
			}
			stepDist := math.Hypot(m.CurX-prevFloatX, m.CurY-prevFloatY)
			stepSpeedLogical := stepDist / (0.02 * dpiScale)
			if stepSpeedLogical > maxStepSpeedLogical {
				maxStepSpeedLogical = stepSpeedLogical
			}
			prevFloatX, prevFloatY = m.CurX, m.CurY
			curX, curY = nx, ny
			if done {
				if len(evs) == 0 || evs[len(evs)-1].Kind != "move_end" || evs[len(evs)-1].Reason != MoveReasonCompleted {
					t.Fatalf("start[%d] expected completed move_end, got %+v", idx, evs)
				}
				finished = true
				break
			}
		}
		if !finished {
			t.Fatalf("start[%d] did not finish within budget", idx)
		}
		if maxStepSpeedLogical > speedLogical+0.5 {
			t.Fatalf("start[%d] diagonal speed %.2f exceeded cap %.2f", idx, maxStepSpeedLogical, speedLogical)
		}
		totalDistLogical := math.Hypot(float64(curX-pt[0]), float64(curY-pt[1])) / dpiScale
		if totalDistLogical < 24 || totalDistLogical > 362 {
			t.Fatalf("start[%d] unexpected 2D distance %.1f", idx, totalDistLogical)
		}
	}
}

func TestPetMoveStateCancelAndDurationTimeout(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	const winW, winH int32 = 400, 560

	var m PetMoveState
	m.SetSeed(99)
	started, _ := m.Start(PetMoveConfig{
		MoveID:             "mv_cancel",
		Mode:               MoveModeHorizontal,
		Direction:          MoveDirectionRight,
		SpeedLogical:       100,
		DurationMS:         5000,
		MinDistanceLogical: new(float64(300)),
		MaxDistanceLogical: new(float64(400)),
	}, 200, 480, winW, winH, work, 1.0)
	if !started {
		t.Fatal("expected move to start")
	}
	nx, ny, _, done, _ := m.Step(0.05, 200, 480, winW, winH, work, 1.0)
	if done {
		t.Fatal("did not expect immediate completion")
	}
	cancelEv := m.Cancel(nx, winW, work)
	if cancelEv == nil || cancelEv.Kind != "move_end" || cancelEv.Reason != MoveReasonCancelled || cancelEv.SessionID != "mv_cancel" {
		t.Fatalf("unexpected cancel event: %+v", cancelEv)
	}
	if m.Active {
		t.Fatal("expected inactive state after Cancel")
	}
	if second := m.Cancel(nx, winW, work); second != nil {
		t.Fatalf("expected nil on second Cancel, got %+v", second)
	}

	// Stepping after cancel is a clean no-op.
	nx2, ny2, moved, done2, evs := m.Step(0.02, nx, ny, winW, winH, work, 1.0)
	if moved || done2 || len(evs) != 0 || nx2 != nx || ny2 != ny {
		t.Fatalf("expected no-op after cancel, got nx=%d ny=%d moved=%v done=%v evs=%+v", nx2, ny2, moved, done2, evs)
	}

	// Minimum duration cap finishes cleanly on time even if target is right at the reach limit.
	var timed PetMoveState
	timed.SetSeed(12)
	started, _ = timed.Start(PetMoveConfig{
		MoveID:             "mv_timeout",
		Mode:               MoveModeHorizontal,
		Direction:          MoveDirectionRight,
		SpeedLogical:       100,
		DurationMS:         1000,
		MinDistanceLogical: new(float64(400)),
		MaxDistanceLogical: new(float64(500)),
	}, 200, 480, winW, winH, work, 1.0)
	if !started {
		t.Fatal("expected timed move to start")
	}
	cx, cy := int32(200), int32(480)
	finished := false
	for range 60 {
		var evs []PhysicsEvent
		cx, cy, _, finished, evs = timed.Step(0.02, cx, cy, winW, winH, work, 1.0)
		if finished {
			if len(evs) == 0 || evs[len(evs)-1].Reason != MoveReasonCompleted {
				t.Fatalf("expected completed reason on duration end, got %+v", evs)
			}
			break
		}
	}
	if !finished {
		t.Fatal("expected 1000ms move to complete within 1.2s")
	}
}

func TestPetMoveStateHopCancelRestoresBaselineY(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	const winW, winH int32 = 400, 560
	const startX, startY int32 = 760, 480 // flush on taskbar: 480 + 560 == 1040

	var hop PetMoveState
	hop.SetSeed(17)
	started, _ := hop.Start(PetMoveConfig{
		MoveID:             "mv_hop_cancel",
		Mode:               MoveModeHorizontal,
		Direction:          MoveDirectionRight,
		MotionStyle:        MoveMotionStyleHop,
		SpeedLogical:       140,
		DurationMS:         4000,
		MinDistanceLogical: new(float64(240)),
		MaxDistanceLogical: new(float64(320)),
	}, startX, startY, winW, winH, work, 1.0)
	if !started {
		t.Fatal("expected hop move to start")
	}

	// Advance until the window is visibly lifted mid-hop above startY.
	curX, curY := startX, startY
	lifted := false
	for range 20 {
		nx, ny, _, done, _ := hop.Step(0.02, curX, curY, winW, winH, work, 1.0)
		if done {
			t.Fatal("hop finished unexpectedly early before mid-arc cancel")
		}
		curX, curY = nx, ny
		if curY < startY-5 {
			lifted = true
			break
		}
	}
	if !lifted {
		t.Fatalf("expected hop to lift above startY=%d, got curY=%d", startY, curY)
	}

	// Non-drag cancel must resolve the exact taskbar baseline Y so the window lands flush on the floor.
	baselineY, ok := hop.HopBaselineY(winH, work)
	if !ok || baselineY != startY {
		t.Fatalf("expected HopBaselineY=%d (ok=true), got %d (ok=%v)", startY, baselineY, ok)
	}
	restoredRect := winRect{Left: curX, Top: baselineY, Right: curX + winW, Bottom: baselineY + winH}
	if !isWindowAtBottomEdge(restoredRect, work) {
		t.Fatalf("expected restored rect %+v flush at bottom edge %d", restoredRect, work.Bottom)
	}

	ev := hop.Cancel(curX, winW, work)
	if ev == nil || ev.Kind != "move_end" || ev.Reason != MoveReasonCancelled || ev.SessionID != "mv_hop_cancel" {
		t.Fatalf("unexpected cancel event: %+v", ev)
	}
	if _, ok := hop.HopBaselineY(winH, work); ok {
		t.Fatal("expected HopBaselineY false after cancel")
	}

	// Glide style has no vertical hop offset and must report ok=false.
	var walk PetMoveState
	walk.SetSeed(17)
	started, _ = walk.Start(PetMoveConfig{
		MoveID:       "mv_walk_no_hop",
		Mode:         MoveModeHorizontal,
		Direction:    MoveDirectionRight,
		SpeedLogical: 140,
		DurationMS:   4000,
	}, startX, startY, winW, winH, work, 1.0)
	if !started {
		t.Fatal("expected glide move to start")
	}
	if _, ok := walk.HopBaselineY(winH, work); ok {
		t.Fatal("expected HopBaselineY false for MoveMotionStyleGlide")
	}
}
