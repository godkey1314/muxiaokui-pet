//go:build windows

package desktopshell

import (
	"math"
	"time"
)

const (
	dragSampleWindow      = 120 * time.Millisecond
	dragReleaseMaxIdle    = 75 * time.Millisecond
	dragMaxSamples        = 12
	dragThrowMinSpeedLog  = 380.0
	dragMaxThrowSpeedLog  = 2600.0
	dragMaxSwayDeg        = 16.0
	dragSwayVelDivisorLog = 95.0
	dragDirMinVelLogical  = 60.0
	airGravityLogical     = 1850.0
	airWallRestitution    = 0.55
	airWallMinEventVelLog = 80.0
	airCeilingRestitution = 0.35
	airFloorBounceMinLog  = 420.0
	airFloorBounceRestit  = 0.32
	airFloorBounceHDrag   = 0.65
	airHardCrashSpeedLog  = 950.0
	maxPhysicsStepDtSec   = 0.05
)

// ShellBehaviorsConfig controls optional desktop-presence habits.
type ShellBehaviorsConfig struct {
	FullscreenFadeEnabled bool
	ClickThroughLocked    bool
}

// DefaultShellBehaviorsConfig enables fullscreen auto-fade while keeping click-through lock
// opt-in so first-time users can immediately interact with the pet.
func DefaultShellBehaviorsConfig() ShellBehaviorsConfig {
	return ShellBehaviorsConfig{
		FullscreenFadeEnabled: true,
		ClickThroughLocked:    false,
	}
}

// PhysicsEvent carries discrete or throttled physical animation cues pushed to the Player stage.
type PhysicsEvent struct {
	Kind        string  `json:"kind"`
	TiltDeg     float64 `json:"tiltDeg,omitempty"`
	Dir         int     `json:"dir,omitempty"`
	Speed       float64 `json:"speed,omitempty"`
	Dist        float64 `json:"dist,omitempty"`
	CaughtCount int     `json:"caughtCount,omitempty"`
	SessionID   string  `json:"sessionId,omitempty"`
	Reason      string  `json:"reason,omitempty"`
	ScreenNormX float64 `json:"screenNormX"`
}

// ComputeScreenNormX maps a window's horizontal center within the monitor work area to [-1, 1]
// for spatial stereo sound panning.
func ComputeScreenNormX(winLeft, winW int32, work winRect) float64 {
	workW := float64(work.Right - work.Left)
	if workW <= 0 {
		return 0
	}
	centerX := float64(winLeft) + float64(winW)*0.5
	norm := ((centerX-float64(work.Left))/workW)*2.0 - 1.0
	if norm < -1 {
		return -1
	}
	if norm > 1 {
		return 1
	}
	return norm
}

type dragSample struct {
	x  int32
	y  int32
	at time.Time
}

// DragVelocityTracker estimates smoothed cursor velocity over a short sliding window during drag
// to drive inertial body sway and parabolic throw launches on release.
type DragVelocityTracker struct {
	samples      []dragSample
	smoothVX     float64
	hasLastMoved bool
	lastMovedX   int32
	lastMovedY   int32
	lastMovedAt  time.Time
}

func (d *DragVelocityTracker) Reset() {
	d.samples = d.samples[:0]
	d.smoothVX = 0
	d.hasLastMoved = false
	d.lastMovedX = 0
	d.lastMovedY = 0
	d.lastMovedAt = time.Time{}
}

func (d *DragVelocityTracker) prune(now time.Time) {
	cutoff := now.Add(-dragSampleWindow)
	keep := 0
	for _, s := range d.samples {
		if !s.at.Before(cutoff) && !s.at.After(now) {
			d.samples[keep] = s
			keep++
		}
	}
	d.samples = d.samples[:keep]
}

// Record appends a cursor position sample and returns smoothed inertial sway angle in degrees.
// Repeated identical coordinates (e.g. stationary cursor polled at 50Hz) dampen sway without
// refreshing lastMovedAt so brief pauses before drop reliably suppress accidental throws.
func (d *DragVelocityTracker) Record(x, y int32, now time.Time, dpiScale float64) (tiltDeg float64, dir int, speed float64) {
	scale := normalizeEdgeDpiScale(dpiScale)
	d.prune(now)
	moved := !d.hasLastMoved || x != d.lastMovedX || y != d.lastMovedY
	if moved {
		d.hasLastMoved = true
		d.lastMovedX = x
		d.lastMovedY = y
		d.lastMovedAt = now
	}
	if len(d.samples) >= dragMaxSamples {
		copy(d.samples, d.samples[1:])
		d.samples = d.samples[:dragMaxSamples-1]
	}
	d.samples = append(d.samples, dragSample{x: x, y: y, at: now})

	if len(d.samples) < 2 {
		d.smoothVX *= 0.65
		return 0, 0, 0
	}
	first := d.samples[0]
	last := d.samples[len(d.samples)-1]
	dt := last.at.Sub(first.at).Seconds()
	if dt <= 0.005 {
		return 0, 0, 0
	}
	vx := float64(last.x-first.x) / dt
	vy := float64(last.y-first.y) / dt
	if !moved {
		d.smoothVX *= 0.6
	} else {
		d.smoothVX = d.smoothVX*0.55 + vx*0.45
	}

	// Dragging right trails the lower body slightly left (negative tilt) and vice versa.
	rawTilt := -(d.smoothVX / (dragSwayVelDivisorLog * scale))
	if rawTilt > dragMaxSwayDeg {
		rawTilt = dragMaxSwayDeg
	} else if rawTilt < -dragMaxSwayDeg {
		rawTilt = -dragMaxSwayDeg
	}
	if math.Abs(rawTilt) < 0.4 {
		rawTilt = 0
	}
	if d.smoothVX > dragDirMinVelLogical*scale {
		dir = 1
	} else if d.smoothVX < -dragDirMinVelLogical*scale {
		dir = -1
	}
	return rawTilt, dir, math.Hypot(vx, vy) / scale
}

// ReleaseVelocity computes launch velocity at drag release and reports whether the user flicked
// briskly enough to launch parabolic flight.
func (d *DragVelocityTracker) ReleaseVelocity(now time.Time, dpiScale float64) (vx, vy float64, shouldThrow bool) {
	scale := normalizeEdgeDpiScale(dpiScale)
	d.prune(now)
	if len(d.samples) < 2 || !d.hasLastMoved {
		return 0, 0, false
	}
	// If cursor sat stationary for >dragReleaseMaxIdle before mouse-up (even under continuous 50Hz polling),
	// treat as gentle placement rather than throw.
	if now.Sub(d.lastMovedAt) > dragReleaseMaxIdle {
		return 0, 0, false
	}
	first := d.samples[0]
	last := d.samples[len(d.samples)-1]
	dt := last.at.Sub(first.at).Seconds()
	if dt <= 0.008 {
		return 0, 0, false
	}
	vx = float64(last.x-first.x) / dt
	vy = float64(last.y-first.y) / dt
	maxSpd := dragMaxThrowSpeedLog * scale
	spd := math.Hypot(vx, vy)
	if spd > maxSpd && spd > 0 {
		ratio := maxSpd / spd
		vx *= ratio
		vy *= ratio
		spd = maxSpd
	}
	return vx, vy, spd >= dragThrowMinSpeedLog*scale
}

// PetAirState tracks parabolic airborne motion under gravity with wall bounces
// and floor impact classification.
type PetAirState struct {
	Active  bool
	X       float64
	Y       float64
	VX      float64
	VY      float64
	Bounces int
}

func (a *PetAirState) Reset() {
	*a = PetAirState{}
}

func (a *PetAirState) Cancel(curX, winW int32, work winRect) *PhysicsEvent {
	if !a.Active {
		return nil
	}
	a.Reset()
	return &PhysicsEvent{
		Kind:        "air_end",
		Reason:      MoveReasonCancelled,
		ScreenNormX: ComputeScreenNormX(curX, winW, work),
	}
}

func (a *PetAirState) Launch(x, y int32, vx, vy float64) {
	a.Active = true
	a.X = float64(x)
	a.Y = float64(y)
	a.VX = vx
	a.VY = vy
	a.Bounces = 0
}

// Step advances airborne simulation by dtSec, returning new window coordinates, floor landing state,
// and emitted physics animation events.
func (a *PetAirState) Step(
	dtSec float64,
	winW, winH int32,
	work winRect,
	dpiScale float64,
) (nextX, nextY int32, landedFloor bool, events []PhysicsEvent) {
	curX := int32(math.Round(a.X))
	curY := int32(math.Round(a.Y))
	if !a.Active {
		return curX, curY, false, nil
	}
	if winW <= 0 || winH <= 0 || work.Right <= work.Left || work.Bottom <= work.Top {
		a.Reset()
		return curX, curY, false, []PhysicsEvent{{Kind: "air_end", Reason: MoveReasonCancelled}}
	}
	if math.IsNaN(dtSec) || math.IsInf(dtSec, 0) || dtSec <= 0 {
		return curX, curY, false, nil
	}
	if dtSec > maxPhysicsStepDtSec {
		dtSec = maxPhysicsStepDtSec
	}
	scale := normalizeEdgeDpiScale(dpiScale)
	a.VY += airGravityLogical * scale * dtSec
	a.X += a.VX * dtSec
	a.Y += a.VY * dtSec

	minX := float64(work.Left)
	maxX := float64(work.Right - winW)
	if maxX < minX {
		maxX = minX
	}
	hasHorizRoom := maxX > minX
	if a.X < minX {
		a.X = minX
		if a.VX < 0 {
			impactVX := math.Abs(a.VX)
			a.VX = -a.VX * airWallRestitution
			if hasHorizRoom && impactVX >= airWallMinEventVelLog*scale {
				events = append(events, PhysicsEvent{
					Kind:        "wall_bounce",
					Dir:         1,
					Speed:       math.Abs(a.VX) / scale,
					ScreenNormX: ComputeScreenNormX(int32(math.Round(a.X)), winW, work),
				})
			} else if !hasHorizRoom {
				a.VX = 0
			}
		}
	} else if a.X > maxX {
		a.X = maxX
		if a.VX > 0 {
			impactVX := math.Abs(a.VX)
			a.VX = -a.VX * airWallRestitution
			if hasHorizRoom && impactVX >= airWallMinEventVelLog*scale {
				events = append(events, PhysicsEvent{
					Kind:        "wall_bounce",
					Dir:         -1,
					Speed:       math.Abs(a.VX) / scale,
					ScreenNormX: ComputeScreenNormX(int32(math.Round(a.X)), winW, work),
				})
			} else if !hasHorizRoom {
				a.VX = 0
			}
		}
	}

	minY := float64(work.Top)
	// Clamp only upward motion hitting the monitor ceiling so a falling window never teleports downward.
	if a.Y < minY && a.VY < 0 {
		a.Y = minY
		a.VY = -a.VY * airCeilingRestitution
	}

	floorY := float64(work.Bottom - winH)
	if floorY < minY {
		floorY = minY
	}
	if a.Y >= floorY {
		impactSpeed := a.VY / scale
		a.Y = floorY
		finalX := int32(math.Round(a.X))
		finalY := int32(math.Round(floorY))
		normX := ComputeScreenNormX(finalX, winW, work)
		if impactSpeed >= airHardCrashSpeedLog {
			a.Reset()
			events = append(events, PhysicsEvent{Kind: "land_hard", Speed: impactSpeed, ScreenNormX: normX})
			return finalX, finalY, true, events
		}
		if impactSpeed >= airFloorBounceMinLog && a.Bounces < 1 {
			a.Bounces++
			a.VY = -a.VY * airFloorBounceRestit
			a.VX *= airFloorBounceHDrag
			events = append(events, PhysicsEvent{Kind: "land", Reason: "bounce", Speed: impactSpeed, ScreenNormX: normX})
			return finalX, finalY, false, events
		}
		a.Reset()
		events = append(events, PhysicsEvent{Kind: "land", Speed: impactSpeed, ScreenNormX: normX})
		return finalX, finalY, true, events
	}

	return int32(math.Round(a.X)), int32(math.Round(a.Y)), false, events
}
