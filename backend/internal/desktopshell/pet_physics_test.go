//go:build windows

package desktopshell

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"
)

func TestDragVelocityTrackerSwayAndThrowThreshold(t *testing.T) {
	var tracker DragVelocityTracker
	t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	// Brisk horizontal drag to the right produces negative trailing tilt and triggers throw on release.
	var lastTilt float64
	var lastDir int
	for i := 0; i < 6; i++ {
		lastTilt, lastDir, _ = tracker.Record(int32(300+i*35), 400, t0.Add(time.Duration(i*16)*time.Millisecond), 1.0)
	}
	if lastDir != 1 || lastTilt >= 0 || lastTilt < -dragMaxSwayDeg {
		t.Fatalf("expected rightward drag to yield dir=1 and tilt in [-16, 0), got dir=%d tilt=%.2f", lastDir, lastTilt)
	}
	vx, vy, shouldThrow := tracker.ReleaseVelocity(t0.Add(90*time.Millisecond), 1.0)
	if !shouldThrow || vx <= 1000 || math.Abs(vy) > 10 {
		t.Fatalf("expected brisk release to throw right, got vx=%.1f vy=%.1f throw=%v", vx, vy, shouldThrow)
	}

	// Under realistic 50Hz polling where identical coordinates keep arriving while the user pauses
	// for 100ms before releasing, ReleaseVelocity must STILL suppress throw (gentle drop).
	pauseStart := t0.Add(96 * time.Millisecond)
	for i := 0; i < 6; i++ {
		tracker.Record(475, 400, pauseStart.Add(time.Duration(i*20)*time.Millisecond), 1.0)
	}
	if _, _, throwAfter50HzPause := tracker.ReleaseVelocity(pauseStart.Add(100*time.Millisecond), 1.0); throwAfter50HzPause {
		t.Fatalf("expected 100ms stationary pause under continuous 50Hz polling to suppress throw")
	}

	// Slow drag stays below throw threshold.
	tracker.Reset()
	for i := 0; i < 5; i++ {
		tracker.Record(int32(100+i*2), 200, t0.Add(time.Duration(i*20)*time.Millisecond), 1.0)
	}
	_, _, shouldThrow = tracker.ReleaseVelocity(t0.Add(85*time.Millisecond), 1.0)
	if shouldThrow {
		t.Fatalf("expected gentle drag below threshold not to throw")
	}
}

func TestPetAirStateBounceAndHardCrash(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	const winW, winH int32 = 460, 620
	wantFloorY := work.Bottom - winH

	// 1. High-speed throw into right wall bounces back and crashes hard onto floor with exact non-zero landing coords.
	var air PetAirState
	air.Launch(1420, 40, 1200, 120)
	sawWallBounce := false
	sawHardCrash := false
	var landX, landY int32
	for step := 0; step < 200 && air.Active; step++ {
		nx, ny, landedFloor, evs := air.Step(0.02, winW, winH, work, 1.0)
		for _, ev := range evs {
			if ev.Kind == "wall_bounce" {
				sawWallBounce = true
			}
			if ev.Kind == "land_hard" {
				sawHardCrash = true
			}
		}
		if landedFloor {
			landX, landY = nx, ny
			if !sawHardCrash {
				t.Fatalf("expected high drop from y=40 to trigger land_hard")
			}
		}
	}
	if !sawWallBounce || !sawHardCrash || air.Active {
		t.Fatalf("expected wall_bounce=%v hard_crash=%v settled=%v", sawWallBounce, sawHardCrash, !air.Active)
	}
	if landY != wantFloorY || landX <= 500 || landX > work.Right-winW {
		t.Fatalf("hard crash must return exact floor coordinates (want y=%d x>500), got (%d, %d)", wantFloorY, landX, landY)
	}

	// 2. Medium-speed drop bounces once on the floor (landedFloor=false) and settles on second contact with exact coords.
	air.Launch(600, 220, 80, 150)
	landCount := 0
	var settledX, settledY int32
	for step := 0; step < 200 && air.Active; step++ {
		nx, ny, landedFloor, evs := air.Step(0.02, winW, winH, work, 1.0)
		for _, ev := range evs {
			if ev.Kind == "land" {
				landCount++
			}
		}
		if landedFloor {
			settledX, settledY = nx, ny
		}
	}
	if landCount != 2 || settledY != wantFloorY || settledX < 600 {
		t.Fatalf("expected 1 floor bounce + 1 final settle at y=%d x>=600, got lands=%d pos=(%d,%d)", wantFloorY, landCount, settledX, settledY)
	}

	// 3. Narrow monitor where maxX == minX must not spam wall_bounce events.
	narrowWork := winRect{Left: 0, Top: 0, Right: 460, Bottom: 1040}
	air.Launch(0, 100, 500, 0)
	wallBounces := 0
	for step := 0; step < 30 && air.Active; step++ {
		_, _, _, evs := air.Step(0.02, winW, winH, narrowWork, 1.0)
		for _, ev := range evs {
			if ev.Kind == "wall_bounce" {
				wallBounces++
			}
		}
	}
	if wallBounces != 0 {
		t.Fatalf("narrow work area with maxX==minX must not emit wall_bounce spam, got %d", wallBounces)
	}
}

func TestPetAirStateCancel(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	var air PetAirState

	if ev := air.Cancel(500, 460, work); ev != nil {
		t.Fatalf("expected nil cancel event when inactive, got %+v", ev)
	}

	air.Launch(600, 200, 320, -180)
	ev := air.Cancel(600, 460, work)
	if ev == nil {
		t.Fatalf("expected air_end cancel event when active")
	}
	if ev.Kind != "air_end" || ev.Reason != MoveReasonCancelled {
		t.Fatalf("expected air_end with reason %q, got %+v", MoveReasonCancelled, ev)
	}
	if air.Active {
		t.Fatalf("expected air.Active to be reset to false after Cancel")
	}
	if ev2 := air.Cancel(600, 460, work); ev2 != nil {
		t.Fatalf("expected second Cancel to return nil, got %+v", ev2)
	}
}

func TestPetAirStateBounceReasonAndDegenerateGeometry(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	const winW, winH int32 = 460, 620

	var air PetAirState
	air.Launch(600, 220, 80, 150)
	sawBounce := false
	sawFinalLand := false
	for step := 0; step < 200 && air.Active; step++ {
		_, _, landedFloor, evs := air.Step(0.02, winW, winH, work, 1.0)
		for _, ev := range evs {
			if ev.Kind != "land" {
				continue
			}
			if !landedFloor {
				if ev.Reason != "bounce" {
					t.Fatalf("expected intermediate floor bounce land to have Reason=%q, got %+v", "bounce", ev)
				}
				if !air.Active {
					t.Fatalf("expected air.Active to remain true on intermediate floor bounce")
				}
				sawBounce = true
			} else {
				if ev.Reason != "" {
					t.Fatalf("expected final settling land to have empty Reason, got %+v", ev)
				}
				if air.Active {
					t.Fatalf("expected air.Active to be false on final settling land")
				}
				sawFinalLand = true
			}
		}
	}
	if !sawBounce || !sawFinalLand {
		t.Fatalf("expected both intermediate bounce (%v) and final land (%v)", sawBounce, sawFinalLand)
	}

	// Degenerate geometry while active must reset and emit air_end cancelled.
	air.Launch(600, 200, 120, -50)
	_, _, landedFloor, evs := air.Step(0.02, 0, winH, work, 1.0)
	if landedFloor || air.Active {
		t.Fatalf("expected degenerate geometry to stop air without landing, landed=%v active=%v", landedFloor, air.Active)
	}
	if len(evs) != 1 || evs[0].Kind != "air_end" || evs[0].Reason != MoveReasonCancelled {
		t.Fatalf("expected single air_end cancelled event on degenerate geometry, got %+v", evs)
	}
}

func TestShellBehaviorsConfigAndMoveMotionStyle(t *testing.T) {
	def := DefaultShellBehaviorsConfig()
	if !def.FullscreenFadeEnabled || def.ClickThroughLocked {
		t.Fatalf("unexpected default shell behaviors: %+v", def)
	}
	if normalizeMoveMotionStyle(MoveMotionStyleGlide) != MoveMotionStyleGlide {
		t.Fatalf("expected %q preserved", MoveMotionStyleGlide)
	}
	if normalizeMoveMotionStyle(MoveMotionStyleHop) != MoveMotionStyleHop {
		t.Fatalf("expected %q preserved", MoveMotionStyleHop)
	}
	if normalizeMoveMotionStyle("") != MoveMotionStyleGlide {
		t.Fatalf("expected empty motion style to fall back to %q", MoveMotionStyleGlide)
	}
	if normalizeMoveMotionStyle("fly") != MoveMotionStyleGlide {
		t.Fatalf("expected unknown motion style to fall back to %q", MoveMotionStyleGlide)
	}

	app := newDesktopApp(desktopConfig{Spec: specForMode(ModePlayer)}, nil)
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	stage := winRect{Left: 1400, Top: 400, Right: 1860, Bottom: 1020}
	app.presence.fullscreenFaded = true
	if _, sent := app.presence.nextShellStatusPayload(work, stage, false); !sent {
		t.Fatalf("expected initial shell status payload to be consumed before setShellBehaviors")
	}

	fadeOff := false
	lockOn := true
	app.setShellBehaviors(&fadeOff, &lockOn)
	if app.presence.fullscreenFadeEnabled || app.presence.fullscreenFaded || !app.presence.clickThroughLocked {
		t.Fatalf("setShellBehaviors did not apply fields/side effects: fadeEnabled=%v faded=%v lock=%v",
			app.presence.fullscreenFadeEnabled, app.presence.fullscreenFaded, app.presence.clickThroughLocked)
	}
	payload, send := app.presence.nextShellStatusPayload(work, stage, false)
	if !send || payload.FullscreenFade || !payload.ClickThroughLocked {
		t.Fatalf("expected invalidated shell status push with FullscreenFade=false and ClickThroughLocked=true, got send=%v payload=%+v", send, payload)
	}
}

func TestPetChaseStateAccelerateTurnCatchAndCancel(t *testing.T) {
	var chase PetChaseState
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	chase.Start("toy_kite_chase", 400, 420, 260, 72)
	if !chase.Active || chase.SessionID != "toy_kite_chase" {
		t.Fatalf("expected active chase state, got %+v", chase)
	}

	x, y := int32(400), int32(420)
	caughtSeen := false
	dirFlipped := false
	// Chase cursor diagonally right and upward (1400, 620).
	for range 60 {
		nx, ny, _, evs := chase.Step(0.02, x, y, 0, 1460, 0, 420, 460, 620, 1400, 620, work, 1.0)
		x, y = nx, ny
		for _, ev := range evs {
			if ev.Kind == "chase_caught" {
				caughtSeen = true
			}
		}
	}
	if x <= 550 || y >= 400 {
		t.Fatalf("expected pet to move diagonally right and up toward cursor, pos=(%d,%d)", x, y)
	}

	// Swing cursor to the left (180, 760) and verify crisp direction reversal and catch arrival.
	for range 240 {
		nx, ny, _, evs := chase.Step(0.02, x, y, 0, 1460, 0, 420, 460, 620, 180, 760, work, 1.0)
		x, y = nx, ny
		for _, ev := range evs {
			if ev.Kind == "chase_step" && ev.Dir < 0 {
				dirFlipped = true
			}
			if ev.Kind == "chase_caught" {
				caughtSeen = true
			}
		}
	}
	if !dirFlipped {
		t.Fatalf("expected chase dir to flip left when cursor swung left")
	}
	if !caughtSeen || chase.CaughtCount < 1 {
		t.Fatalf("expected chase_caught when approaching cursor, count=%d", chase.CaughtCount)
	}

	// Cancel must emit chase_end and reset active flag and both velocity axes.
	endEv := chase.Cancel(x, 460, work)
	if chase.Active || chase.VelX != 0 || chase.VelY != 0 || endEv == nil || endEv.Kind != "chase_end" || endEv.SessionID != "toy_kite_chase" {
		t.Fatalf("expected clean chase_end on Cancel, active=%v vx=%.2f vy=%.2f ev=%+v", chase.Active, chase.VelX, chase.VelY, endEv)
	}

	// Security check: resolveSafeToyCursorImagePath rejects path traversal and non-image extensions.
	if _, ok := resolveSafeToyCursorImagePath(t.TempDir(), "../secret.png"); ok {
		t.Fatalf("traversal cursor image path must be rejected")
	}
	if _, ok := resolveSafeToyCursorImagePath(t.TempDir(), "items/toy_kite/evil.svg"); ok {
		t.Fatalf("svg cursor image path must be rejected")
	}
}

func TestPetChaseState2DDiagonalSpeedCapAndPureVerticalFacing(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 2880, Bottom: 1560}
	const (
		winW, winH int32 = 460, 620
		minX, maxX int32 = 0, 2420
		minY, maxY int32 = 0, 940
		dpiScale         = 1.5
		speedLog         = 300.0
	)

	// 1. Diagonal upward-left chase converges and never exceeds SpeedLogical.
	var chase PetChaseState
	chase.Start("diag_up", 1600, 820, speedLog, 72)
	x, y := int32(1600), int32(820)
	targetCX, targetCY := int32(600), int32(500)
	for range 320 {
		nx, ny, _, _ := chase.Step(0.02, x, y, minX, maxX, minY, maxY, winW, winH, targetCX, targetCY, work, dpiScale)
		x, y = nx, ny
		curSpeedLog := math.Hypot(chase.VelX, chase.VelY) / dpiScale
		if curSpeedLog > chase.SpeedLogical+1e-6 {
			t.Fatalf("2D diagonal upward speed exceeded SpeedLogical: got %.3f > %.3f", curSpeedLog, chase.SpeedLogical)
		}
	}
	anchorX := float64(x) + float64(winW)*0.5
	anchorY := float64(y) + float64(winH)*0.68
	if math.Hypot(float64(targetCX)-anchorX, float64(targetCY)-anchorY) > 72*dpiScale {
		t.Fatalf("expected diagonal upward convergence near (%d,%d), anchor=(%.1f,%.1f)", targetCX, targetCY, anchorX, anchorY)
	}

	// 2. Diagonal downward-right chase converges and never exceeds SpeedLogical.
	targetCX, targetCY = 1900, 1280
	for range 360 {
		nx, ny, _, _ := chase.Step(0.02, x, y, minX, maxX, minY, maxY, winW, winH, targetCX, targetCY, work, dpiScale)
		x, y = nx, ny
		curSpeedLog := math.Hypot(chase.VelX, chase.VelY) / dpiScale
		if curSpeedLog > chase.SpeedLogical+1e-6 {
			t.Fatalf("2D diagonal downward speed exceeded SpeedLogical: got %.3f > %.3f", curSpeedLog, chase.SpeedLogical)
		}
	}
	anchorX = float64(x) + float64(winW)*0.5
	anchorY = float64(y) + float64(winH)*0.68
	if math.Hypot(float64(targetCX)-anchorX, float64(targetCY)-anchorY) > 72*dpiScale {
		t.Fatalf("expected diagonal downward convergence near (%d,%d), anchor=(%.1f,%.1f)", targetCX, targetCY, anchorX, anchorY)
	}

	// 3. Pure vertical chase (dx == 0) moves along Y while preserving previous Dir without jitter.
	chase.Start("pure_vertical", 700, 600, 260, 72)
	chase.Dir = -1
	x, y = 700, 600
	exactCenterX := x + winW/2
	for i := range 60 {
		nx, ny, _, _ := chase.Step(0.02, x, y, minX, maxX, minY, maxY, winW, winH, exactCenterX, 500, work, 1.0)
		x, y = nx, ny
		if chase.Dir != -1 {
			t.Fatalf("pure vertical upward chase must preserve Dir=-1, got %d at step %d", chase.Dir, i)
		}
	}
	if y >= 500 {
		t.Fatalf("expected pure vertical chase to move upward, y=%d", y)
	}
	chase.Dir = 1
	for i := range 60 {
		nx, ny, _, _ := chase.Step(0.02, x, y, minX, maxX, minY, maxY, winW, winH, exactCenterX, 1300, work, 1.0)
		x, y = nx, ny
		if chase.Dir != 1 {
			t.Fatalf("pure vertical downward chase must preserve Dir=1, got %d at step %d", chase.Dir, i)
		}
	}
	if y <= 500 {
		t.Fatalf("expected pure vertical chase to move downward, y=%d", y)
	}
}

func TestPetChaseStateClampsAllFourWorkEdges(t *testing.T) {
	work := winRect{Left: 100, Top: 50, Right: 1700, Bottom: 1050}
	const (
		winW, winH int32 = 400, 500
		minX, maxX int32 = 100, 1300
		minY, maxY int32 = 50, 550
	)
	cases := []struct {
		name             string
		startX, startY   int32
		cursorX, cursorY int32
		wantX, wantY     int32
		checkVX, checkVY bool
	}{
		{"left", 140, 250, -400, 590, minX, 250, true, false},
		{"right", 1260, 250, 2400, 590, maxX, 250, true, false},
		{"top", 600, 90, 800, -400, 600, minY, false, true},
		{"bottom", 600, 510, 800, 1800, 600, maxY, false, true},
	}
	for _, tc := range cases {
		var chase PetChaseState
		chase.Start("clamp_"+tc.name, tc.startX, tc.startY, 320, 72)
		x, y := tc.startX, tc.startY
		for range 80 {
			nx, ny, _, _ := chase.Step(0.02, x, y, minX, maxX, minY, maxY, winW, winH, tc.cursorX, tc.cursorY, work, 1.0)
			x, y = nx, ny
			if x < minX || x > maxX || y < minY || y > maxY {
				t.Fatalf("%s: escaped work bounds [%d..%d, %d..%d], got (%d,%d)", tc.name, minX, maxX, minY, maxY, x, y)
			}
		}
		if tc.checkVX && (x != tc.wantX || chase.VelX != 0) {
			t.Fatalf("%s: expected clamped x=%d with VelX=0, got x=%d VelX=%.3f", tc.name, tc.wantX, x, chase.VelX)
		}
		if tc.checkVY && (y != tc.wantY || chase.VelY != 0) {
			t.Fatalf("%s: expected clamped y=%d with VelY=0, got y=%d VelY=%.3f", tc.name, tc.wantY, y, chase.VelY)
		}
	}
}

func TestPetChaseStateRequiresLeavingZoneBeforeFirstCatch(t *testing.T) {
	var chase PetChaseState
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	const (
		winW, winH int32 = 460, 620
		catchRad         = 72.0
	)
	chase.Start("toy_kite_arm_guard", 400, 420, 260, catchRad)

	// Cursor remains right on top of the pet body after drop (anchor 630, 841.6) for 1.5s -> must NOT arm or catch.
	x, y := int32(400), int32(420)
	for range 75 {
		nx, ny, _, evs := chase.Step(0.02, x, y, 0, 1460, 0, 420, winW, winH, 630, 842, work, 1.0)
		x, y = nx, ny
		for _, ev := range evs {
			if ev.Kind == "chase_caught" {
				t.Fatalf("cursor resting on pet immediately after start must not register catch before leaving arm zone")
			}
		}
	}
	if chase.Armed || chase.CaughtCount != 0 {
		t.Fatalf("expected unarmed with 0 catches while cursor stayed on body, armed=%v count=%d", chase.Armed, chase.CaughtCount)
	}

	// Diagonal offset (60, 60) has hypot=84.85 <= 1.25*72=90 -> must still remain unarmed.
	x, y, _, _ = chase.Step(0.02, x, y, 0, 1460, 0, 420, winW, winH, 690, 902, work, 1.0)
	if chase.Armed {
		t.Fatalf("expected dist=84.85 <= 1.25*r (90) not to arm")
	}

	// Pull cursor outside 2D Euclidean arm radius (hypot(66, -66)=93.3 > 90) -> must arm.
	anchorX := int32(math.Round(chase.CurX + float64(winW)*0.5))
	anchorY := int32(math.Round(chase.CurY + float64(winH)*0.68))
	x, y, _, _ = chase.Step(0.02, x, y, 0, 1460, 0, 420, winW, winH, anchorX+66, anchorY-66, work, 1.0)
	if !chase.Armed {
		t.Fatalf("expected chase to arm once 2D Euclidean distance exceeds 1.25*catchRadius")
	}

	// Inside axis-aligned square (|dx|=56 <= 72, |dy|=56 <= 72) but outside Euclidean circle (hypot=79.2 > 72): must NOT catch.
	if chase.CatchCooldown != 0 {
		t.Fatalf("expected initial catch cooldown to expire naturally after 75 steps, got %.3f", chase.CatchCooldown)
	}
	anchorX = int32(math.Round(chase.CurX + float64(winW)*0.5))
	anchorY = int32(math.Round(chase.CurY + float64(winH)*0.68))
	x, y, _, evs := chase.Step(0.02, x, y, 0, 1460, 0, 420, winW, winH, anchorX+56, anchorY-56, work, 1.0)
	for _, ev := range evs {
		if ev.Kind == "chase_caught" {
			t.Fatalf("corner outside Euclidean circle (hypot=79.2 > 72) must not trigger catch")
		}
	}

	// Re-enter inside Euclidean circle (hypot(40, -40)=56.6 <= 72) -> must register exactly 1 catch.
	anchorX = int32(math.Round(chase.CurX + float64(winW)*0.5))
	anchorY = int32(math.Round(chase.CurY + float64(winH)*0.68))
	x, y, _, evs = chase.Step(0.02, x, y, 0, 1460, 0, 420, winW, winH, anchorX+40, anchorY-40, work, 1.0)
	caught := false
	for _, ev := range evs {
		if ev.Kind == "chase_caught" {
			caught = true
		}
	}
	if !caught || chase.CaughtCount != 1 {
		t.Fatalf("expected exactly 1 catch inside 2D Euclidean catch radius, caught=%v count=%d", caught, chase.CaughtCount)
	}

	// Cancel during active diagonal velocity clears both VelX and VelY.
	if chase.VelX == 0 || chase.VelY == 0 {
		t.Fatalf("expected non-zero 2D velocity before Cancel, got vx=%.2f vy=%.2f", chase.VelX, chase.VelY)
	}
	if ev := chase.Cancel(x, winW, work); ev == nil || ev.Kind != "chase_end" || chase.VelX != 0 || chase.VelY != 0 {
		t.Fatalf("expected Cancel to emit chase_end and zero VelX/VelY, got ev=%+v vx=%.2f vy=%.2f", ev, chase.VelX, chase.VelY)
	}
}

func TestIsWindowAtBottomEdge(t *testing.T) {
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	if !isWindowAtBottomEdge(winRect{Left: 200, Top: 420, Right: 660, Bottom: 1040}, work) {
		t.Fatalf("expected window flush with work.Bottom to be at bottom edge")
	}
	if !isWindowAtBottomEdge(winRect{Left: 200, Top: 418, Right: 660, Bottom: 1038}, work) {
		t.Fatalf("expected window within 2px tolerance of work.Bottom to be at bottom edge")
	}
	if isWindowAtBottomEdge(winRect{Left: 200, Top: 417, Right: 660, Bottom: 1037}, work) {
		t.Fatalf("expected window 3px above work.Bottom not to be at bottom edge")
	}
	if isWindowAtBottomEdge(winRect{Left: 200, Top: 405, Right: 660, Bottom: 1025}, work) {
		t.Fatalf("expected window hovering 15px above work.Bottom not to be at bottom edge")
	}
	if isWindowAtBottomEdge(winRect{Left: 200, Top: 420, Right: 660, Bottom: 1040}, winRect{}) {
		t.Fatalf("expected invalid work rect not to be at bottom edge")
	}
}

func TestToyCursorBilinearScalingAndTiltFrames(t *testing.T) {
	// Create a crisp 200x200 opaque red square centered inside a 256x256 transparent canvas.
	src := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := 28; y < 228; y++ {
		for x := 28; x < 228; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 220, G: 60, B: 40, A: 255})
		}
	}
	premul, sw, sh := extractPremultipliedRGBA(src)
	for _, angle := range toyCursorTiltAngles {
		bgra := renderRotatedScaledPremultipliedBGRA(premul, sw, sh, 84, 84, angle)
		if len(bgra) != 84*84*4 {
			t.Fatalf("unexpected bgra len for angle %.1f: %d", angle, len(bgra))
		}
		semiTransparentCount := 0
		opaqueCount := 0
		for i := 0; i < len(bgra); i += 4 {
			b, g, r, a := bgra[i], bgra[i+1], bgra[i+2], bgra[i+3]
			if b > a || g > a || r > a {
				t.Fatalf("premultiplied alpha invariant violated at angle %.1f: BGRA=(%d,%d,%d,%d)", angle, b, g, r, a)
			}
			if a > 0 && a < 255 {
				semiTransparentCount++
			} else if a == 255 {
				opaqueCount++
			}
		}
		if opaqueCount < 1200 {
			t.Fatalf("expected solid body pixels at angle %.1f, got %d", angle, opaqueCount)
		}
		if semiTransparentCount == 0 {
			t.Fatalf("expected smooth anti-aliased edge pixels at angle %.1f, got 0", angle)
		}
	}
	if quantizeTiltIndex(-15) != 0 || quantizeTiltIndex(-6) != 1 || quantizeTiltIndex(0) != 2 || quantizeTiltIndex(6) != 3 || quantizeTiltIndex(15) != 4 {
		t.Fatalf("unexpected tilt quantization mapping")
	}
}
