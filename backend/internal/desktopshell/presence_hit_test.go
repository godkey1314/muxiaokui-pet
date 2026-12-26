//go:build windows

package desktopshell

import (
	"testing"
	"time"
)

func TestPetPresenceStateDefensiveCopyAndInteractRules(t *testing.T) {
	p := newPetPresenceState(true, false)
	src := []hitRect{{X: 100, Y: 100, W: 200, H: 300}}
	p.updateHitRects(src, true)
	// Mutating caller slice must not affect internal hit rects.
	src[0].X = 9999

	snap, lock := p.snapshotHitRects()
	if !lock || len(snap) != 1 || snap[0].X != 100 {
		t.Fatalf("expected defensive copy with X=100 and lock=true, got lock=%v snap=%+v", lock, snap)
	}

	// Outside window or missing client point never interacts.
	if inter, ctrl := p.evaluateInteract(false, winPoint{X: 150, Y: 150}, true, 460, 620, 1.0, false, false); inter || ctrl {
		t.Fatalf("outside window must not interact, got inter=%v ctrl=%v", inter, ctrl)
	}
	if inter, ctrl := p.evaluateInteract(true, winPoint{X: 150, Y: 150}, false, 460, 620, 1.0, false, false); inter || ctrl {
		t.Fatalf("missing client point must not interact, got inter=%v ctrl=%v", inter, ctrl)
	}
	// Normal hit inside rect succeeds; peek wake band captures same vertical span even outside X.
	if inter, _ := p.evaluateInteract(true, winPoint{X: 150, Y: 150}, true, 460, 620, 1.0, false, false); !inter {
		t.Fatal("expected hit inside rect to interact")
	}
	if inter, _ := p.evaluateInteract(true, winPoint{X: 5, Y: 200}, true, 460, 620, 1.0, true, false); !inter {
		t.Fatal("expected cursor inside peek wake band Y to interact")
	}
	if inter, _ := p.evaluateInteract(true, winPoint{X: 150, Y: 50}, true, 460, 620, 1.0, true, false); inter {
		t.Fatal("expected cursor above peek wake band Y not to interact")
	}

	// Click-through lock suppresses interaction unless Right-Ctrl is held.
	p.clickThroughLocked = true
	if inter, ctrl := p.evaluateInteract(true, winPoint{X: 150, Y: 150}, true, 460, 620, 1.0, false, false); inter || ctrl {
		t.Fatalf("click-through lock without ctrl must suppress interaction, got inter=%v ctrl=%v", inter, ctrl)
	}
	if inter, ctrl := p.evaluateInteract(true, winPoint{X: 150, Y: 150}, true, 460, 620, 1.0, false, true); !inter || !ctrl {
		t.Fatalf("click-through lock with Right-Ctrl must restore interaction, got inter=%v ctrl=%v", inter, ctrl)
	}
}

func TestPetPresenceStateShellStatusDedupeAndInvalidate(t *testing.T) {
	p := newPetPresenceState(true, false)
	work := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
	stage := winRect{Left: 1400, Top: 400, Right: 1860, Bottom: 1020}

	payload, send := p.nextShellStatusPayload(work, stage, false)
	if !send || payload.FullscreenFade || payload.ClickThroughLocked || payload.CtrlOverride {
		t.Fatalf("expected initial shell status sent, got send=%v payload=%+v", send, payload)
	}
	// Identical flags (even if window moved slightly) are deduplicated.
	movedStage := winRect{Left: 100, Top: 400, Right: 560, Bottom: 1020}
	if _, send := p.nextShellStatusPayload(work, movedStage, false); send {
		t.Fatal("expected identical shell status deduplicated")
	}
	// Changing any status flag or calling invalidateShellStatus forces resend.
	p.fullscreenFaded = true
	payload2, send := p.nextShellStatusPayload(work, movedStage, false)
	if !send || !payload2.FullscreenFade {
		t.Fatalf("expected changed fullscreenFade status sent, got send=%v payload=%+v", send, payload2)
	}
	p.invalidateShellStatus()
	if _, send := p.nextShellStatusPayload(work, movedStage, false); !send {
		t.Fatal("expected resend after invalidateShellStatus")
	}
}

func TestPetPresenceStateGazeThrottleAndDeadzone(t *testing.T) {
	p := newPetPresenceState(true, false)
	stage := winRect{Left: 1000, Top: 300, Right: 1460, Bottom: 920}
	t0 := time.Unix(1000, 0)

	nx1, ny1, send := p.nextGazeUpdate(t0, winPoint{X: 1000, Y: 300}, stage)
	if !send {
		t.Fatal("expected initial gaze update sent")
	}
	// Within 33ms throttle window must drop even for large cursor jumps.
	if _, _, send := p.nextGazeUpdate(t0.Add(10*time.Millisecond), winPoint{X: 0, Y: 0}, stage); send {
		t.Fatal("expected gaze update within 33ms throttled")
	}
	// After 33ms but within 0.015 deadzone must drop.
	if _, _, send := p.nextGazeUpdate(t0.Add(40*time.Millisecond), winPoint{X: 1002, Y: 301}, stage); send {
		t.Fatal("expected tiny cursor jitter within deadzone dropped")
	}
	// After 33ms and outside deadzone must emit updated coordinates.
	nx2, ny2, send := p.nextGazeUpdate(t0.Add(40*time.Millisecond), winPoint{X: 1800, Y: 900}, stage)
	if !send || nx2 <= nx1 || ny2 <= ny1 {
		t.Fatalf("expected updated gaze outside deadzone, got send=%v (%v,%v) vs (%v,%v)", send, nx2, ny2, nx1, ny1)
	}
}

func TestIsRectFullscreen(t *testing.T) {
	mon := winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}

	if !IsRectFullscreen(winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}, mon, "SDL_app", false, false) {
		t.Fatalf("expected borderless fullscreen app to match")
	}
	if !IsRectFullscreen(winRect{Left: -1, Top: 0, Right: 1920, Bottom: 1081}, mon, "Chrome_WidgetWin_1", false, false) {
		t.Fatalf("expected video fullscreen within 2px tolerance to match")
	}
	if IsRectFullscreen(winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}, mon, "Chrome_WidgetWin_1", false, true) {
		t.Fatalf("ordinary maximized titled window (auto-hide taskbar) must NOT trigger fullscreen fade")
	}
	if IsRectFullscreen(winRect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}, mon, "Chrome_WidgetWin_1", false, false) {
		t.Fatalf("maximized window above taskbar (1040 < 1080) must NOT trigger fullscreen fade")
	}
	if IsRectFullscreen(mon, mon, "Progman", false, false) {
		t.Fatalf("desktop Progman must NOT trigger fullscreen fade")
	}
	if IsRectFullscreen(mon, mon, "WorkerW", false, false) {
		t.Fatalf("desktop WorkerW must NOT trigger fullscreen fade")
	}
	if IsRectFullscreen(mon, mon, "XamlExplorerHostIslandWindow", false, false) {
		t.Fatalf("Win11 taskbar/start-menu XamlExplorerHostIslandWindow must NOT trigger fullscreen fade")
	}
	if IsRectFullscreen(mon, mon, "AnyClass", true, false) {
		t.Fatalf("own window must NOT trigger fullscreen fade")
	}
}
