//go:build windows

package desktopshell

import (
	"math"
	"math/rand/v2"
	"strings"
)

const (
	MoveModeHorizontal      = "horizontal"
	MoveModePlane2D         = "plane_2d"
	MoveDirectionRandom     = "random"
	MoveDirectionLeft       = "left"
	MoveDirectionRight      = "right"
	MoveMotionStyleGlide    = "glide"
	MoveMotionStyleHop      = "hop"
	MoveReasonCompleted     = "completed"
	MoveReasonCancelled     = "cancelled"
	moveDefaultSpeedLogical = 115.0
	moveMinSpeedLogical     = 40.0
	moveMaxSpeedLogical     = 420.0
	moveDefaultDurationMS   = 3600
	moveMinDurationMS       = 1000
	moveMaxDurationMS       = 30000
	moveMinDistanceLogical  = 40.0
	moveMaxDistanceLogical  = 2000.0
	moveMinClearanceLogical = 24.0
	moveWalkStepIntervalSec = 0.10
	moveHopPeriodSec        = 0.42
	moveHopAmplitudeLogical = 18.0
)

// PetMoveConfig describes one rule-driven desktop movement command from the Player rule engine.
type PetMoveConfig struct {
	MoveID, Mode, Direction, MotionStyle   string
	SpeedLogical                           float64
	DurationMS                             int
	MinDistanceLogical, MaxDistanceLogical *float64
}

// PetMoveState is a pure-kinematics, zero-Win32 state machine driving one rule-initiated desktop move
// strictly clamped within the active monitor work area.
type PetMoveState struct {
	Active                                       bool
	MoveID, Mode, Style                          string
	SpeedLogical, MaxDuration, Elapsed           float64
	HopPhase, StepAccum                          float64
	StartX, StartY, CurX, CurY, TargetX, TargetY float64
	Dir                                          int
	rng                                          *rand.Rand
}

func normalizeMoveMotionStyle(style string) string {
	if style == MoveMotionStyleHop {
		return MoveMotionStyleHop
	}
	return MoveMotionStyleGlide
}

// SetSeed configures a deterministic RNG stream for repeatable unit testing.
func (m *PetMoveState) SetSeed(seed int64) {
	s := uint64(seed)
	m.rng = rand.New(rand.NewPCG(s, s^0x9e3779b97f4a7c15))
}

func (m *PetMoveState) nextFloat64() float64 {
	if m.rng != nil {
		return m.rng.Float64()
	}
	return rand.Float64()
}

func (m *PetMoveState) finishEvent(reason string, x, winW int32, work winRect) PhysicsEvent {
	sid, dir := m.MoveID, m.Dir
	m.Active, m.MoveID, m.StepAccum = false, "", 0
	return PhysicsEvent{Kind: "move_end", SessionID: sid, Reason: reason, Dir: dir, ScreenNormX: ComputeScreenNormX(x, winW, work)}
}

// Start plans a reachable movement target clamped strictly inside work and initializes motion state.
// Returns started=false when the available work area cannot accommodate movement.
func (m *PetMoveState) Start(
	cfg PetMoveConfig, curX, curY, winW, winH int32, work winRect, dpiScale float64,
) (started bool, startEv *PhysicsEvent) {
	if work.Right <= work.Left || work.Bottom <= work.Top {
		m.Active = false
		return false, nil
	}
	scale := normalizeEdgeDpiScale(dpiScale)
	mode := MoveModeHorizontal
	if cfg.Mode == MoveModePlane2D {
		mode = MoveModePlane2D
	}
	spd := cfg.SpeedLogical
	if math.IsNaN(spd) || math.IsInf(spd, 0) || spd <= 0 {
		spd = moveDefaultSpeedLogical
	}
	spd = clampMoveFloat(spd, moveMinSpeedLogical, moveMaxSpeedLogical)
	durMS := cfg.DurationMS
	if durMS <= 0 {
		durMS = moveDefaultDurationMS
	}
	maxDurSec := float64(min(max(durMS, moveMinDurationMS), moveMaxDurationMS)) / 1000.0
	normStyle := normalizeMoveMotionStyle(cfg.MotionStyle)
	durDistPhys := spd * scale * math.Max(0.2, maxDurSec)
	loDistPhys, hiDistPhys := resolveMoveDistanceBounds(cfg.MinDistanceLogical, cfg.MaxDistanceLogical, durDistPhys, scale)
	minX, maxX, minY, maxY := computeWorkBounds(work, winW, winH, float64(work.Left), float64(work.Top))
	startX, startY, clearancePhys := clampMoveFloat(float64(curX), minX, maxX), clampMoveFloat(float64(curY), minY, maxY), moveMinClearanceLogical*scale
	var targetX, targetY float64
	var dir int
	if mode == MoveModeHorizontal {
		targetX, dir, started = m.planHorizontalTarget(cfg.Direction, startX, minX, maxX, loDistPhys, hiDistPhys, durDistPhys, clearancePhys)
		targetY = startY
	} else {
		targetX, targetY, dir, started = m.planPlane2DTarget(startX, startY, minX, maxX, minY, maxY, loDistPhys, hiDistPhys, durDistPhys, clearancePhys)
	}
	if !started {
		m.Active = false
		return false, nil
	}

	m.Active, m.MoveID, m.Mode, m.Style = true, cfg.MoveID, mode, normStyle
	m.SpeedLogical, m.MaxDuration, m.Elapsed, m.HopPhase, m.StepAccum = spd, maxDurSec, 0, 0, 0
	m.StartX, m.StartY, m.CurX, m.CurY, m.TargetX, m.TargetY, m.Dir = startX, startY, startX, startY, targetX, targetY, dir
	return true, &PhysicsEvent{Kind: "roam_start", SessionID: m.MoveID, Dir: m.Dir, Speed: m.SpeedLogical, ScreenNormX: ComputeScreenNormX(int32(math.Round(startX)), winW, work)}
}

func (m *PetMoveState) planHorizontalTarget(
	dirPref string, startX, minX, maxX, loDist, hiDist, durDist, clearance float64,
) (float64, int, bool) {
	leftAvail, rightAvail := startX-minX, maxX-startX
	canLeft, canRight := leftAvail >= clearance, rightAvail >= clearance
	if !canLeft && !canRight {
		return startX, 0, false
	}
	goLeft := (dirPref == MoveDirectionLeft && canLeft) ||
		(dirPref == MoveDirectionRight && !canRight) ||
		(dirPref != MoveDirectionLeft && dirPref != MoveDirectionRight && ((canLeft && !canRight) || (canLeft && canRight && m.nextFloat64() < 0.5)))
	dir := 1
	if goLeft {
		dir = -1
	}
	avail := rightAvail
	if dir < 0 {
		avail = leftAvail
	}
	dMin, dMax, ok := clampMoveSpan(loDist, hiDist, durDist, avail, clearance)
	if !ok {
		return startX, 0, false
	}
	dist := dMin + m.nextFloat64()*(dMax-dMin)
	return clampMoveFloat(startX+float64(dir)*dist, minX, maxX), dir, true
}

func (m *PetMoveState) planPlane2DTarget(
	startX, startY, minX, maxX, minY, maxY, loDist, hiDist, durDist, clearance float64,
) (float64, float64, int, bool) {
	maxAvail := math.Hypot(math.Max(startX-minX, maxX-startX), math.Max(startY-minY, maxY-startY))
	if maxAvail < clearance {
		return startX, startY, 0, false
	}
	dMin, dMax, ok := clampMoveSpan(loDist, hiDist, durDist, maxAvail, clearance)
	if !ok {
		return startX, startY, 0, false
	}
	bestX, bestY, bestDist := startX, startY, 0.0
	acceptDist := math.Max(clearance, dMin*0.85)
	found := false
	for range 24 {
		angle := m.nextFloat64() * 2.0 * math.Pi
		dist := dMin + m.nextFloat64()*(dMax-dMin)
		cx := clampMoveFloat(startX+math.Cos(angle)*dist, minX, maxX)
		cy := clampMoveFloat(startY+math.Sin(angle)*dist, minY, maxY)
		actual := math.Hypot(cx-startX, cy-startY)
		if actual >= acceptDist && actual <= dMax+1.0 {
			bestX, bestY, bestDist, found = cx, cy, actual, true
			break
		}
		if actual > bestDist {
			bestX, bestY, bestDist = cx, cy, actual
		}
	}
	if !found && bestDist < clearance {
		cornerX, cornerY := minX, minY
		if maxX-startX > startX-minX {
			cornerX = maxX
		}
		if maxY-startY > startY-minY {
			cornerY = maxY
		}
		dx, dy := cornerX-startX, cornerY-startY
		if norm := math.Hypot(dx, dy); norm > 0 {
			dist := math.Min(norm, dMin+m.nextFloat64()*(dMax-dMin))
			bestX = clampMoveFloat(startX+(dx/norm)*dist, minX, maxX)
			bestY = clampMoveFloat(startY+(dy/norm)*dist, minY, maxY)
		}
	}
	if math.Hypot(bestX-startX, bestY-startY) < 1.0 {
		return startX, startY, 0, false
	}
	dir := 1
	if bestX < startX-1.0 {
		dir = -1
	}
	return bestX, bestY, dir, true
}

// Step advances active movement by dtSec, returning clamped coordinates, completion state,
// and emitted throttled walk_step or terminal move_end events.
func (m *PetMoveState) Step(
	dtSec float64, curX, curY, winW, winH int32, work winRect, dpiScale float64,
) (nextX, nextY int32, moved bool, done bool, events []PhysicsEvent) {
	if !m.Active || math.IsNaN(dtSec) || math.IsInf(dtSec, 0) || dtSec <= 0 {
		return curX, curY, false, false, nil
	}
	dtSec = math.Min(dtSec, 0.05)
	scale := normalizeEdgeDpiScale(dpiScale)
	minX, maxX, minY, maxY := computeWorkBounds(work, winW, winH, float64(curX), float64(curY))
	m.TargetX = clampMoveFloat(m.TargetX, minX, maxX)
	m.TargetY = clampMoveFloat(m.TargetY, minY, maxY)
	m.CurX = clampMoveFloat(m.CurX, minX, maxX)
	m.CurY = clampMoveFloat(m.CurY, minY, maxY)

	m.Elapsed += dtSec
	moveDt := dtSec

	dx, dy := m.TargetX-m.CurX, m.TargetY-m.CurY
	remDist := math.Hypot(dx, dy)
	stepDist := m.SpeedLogical * scale * moveDt
	arrived := remDist <= stepDist || remDist <= 0.5
	if arrived {
		m.CurX, m.CurY, remDist = m.TargetX, m.TargetY, 0
	} else {
		m.CurX = clampMoveFloat(m.CurX+(dx/remDist)*stepDist, minX, maxX)
		m.CurY = clampMoveFloat(m.CurY+(dy/remDist)*stepDist, minY, maxY)
		remDist = math.Hypot(m.TargetX-m.CurX, m.TargetY-m.CurY)
	}
	if dx > 0.5 {
		m.Dir = 1
	} else if dx < -0.5 {
		m.Dir = -1
	}

	finished := arrived || m.Elapsed >= m.MaxDuration
	renderY := m.CurY
	if m.Style == MoveMotionStyleHop && !finished {
		m.HopPhase += moveDt
		phase := math.Mod(m.HopPhase, moveHopPeriodSec) / moveHopPeriodSec
		hopAmp := moveHopAmplitudeLogical * scale
		if taper := 24.0 * scale; remDist < taper && taper > 0 {
			hopAmp *= math.Max(0, remDist/taper)
		}
		renderY = clampMoveFloat(m.CurY-math.Sin(phase*math.Pi)*hopAmp, minY, maxY)
	}

	nx := int32(math.Round(clampMoveFloat(m.CurX, minX, maxX)))
	ny := int32(math.Round(clampMoveFloat(renderY, minY, maxY)))
	moved = nx != curX || ny != curY
	if finished {
		return nx, ny, moved, true, []PhysicsEvent{m.finishEvent(MoveReasonCompleted, nx, winW, work)}
	}
	m.StepAccum += moveDt
	if m.StepAccum >= moveWalkStepIntervalSec {
		m.StepAccum = 0
		events = append(events, PhysicsEvent{Kind: "walk_step", SessionID: m.MoveID, Dir: m.Dir, Speed: m.SpeedLogical, ScreenNormX: ComputeScreenNormX(nx, winW, work)})
	}
	return nx, ny, moved, false, events
}

// HopBaselineY returns the grounded trajectory Y for an active hop-style move, clamped inside work,
// so non-drag cancellations land flush on the baseline instead of leaving the window floating mid-arc.
func (m *PetMoveState) HopBaselineY(winH int32, work winRect) (int32, bool) {
	if !m.Active || m.Style != MoveMotionStyleHop {
		return 0, false
	}
	y := m.CurY
	if work.Bottom > work.Top {
		_, _, minY, maxY := computeWorkBounds(work, 0, winH, 0, float64(work.Top))
		y = clampMoveFloat(y, minY, maxY)
	}
	return int32(math.Round(y)), true
}

// Cancel immediately stops an active move and emits a cancelled move_end event.
func (m *PetMoveState) Cancel(curX, winW int32, work winRect) *PhysicsEvent {
	if !m.Active {
		return nil
	}
	ev := m.finishEvent(MoveReasonCancelled, curX, winW, work)
	return &ev
}

func computeWorkBounds(work winRect, winW, winH int32, fbX, fbY float64) (minX, maxX, minY, maxY float64) {
	minX, maxX = float64(work.Left), float64(work.Right-winW)
	if maxX < minX {
		minX, maxX = fbX, fbX
	}
	minY, maxY = float64(work.Top), float64(work.Bottom-winH)
	if maxY < minY {
		minY, maxY = fbY, fbY
	}
	return minX, maxX, minY, maxY
}

func resolveMoveDistanceBounds(minPtr, maxPtr *float64, durDistPhys, scale float64) (float64, float64) {
	hi := math.Min(moveMaxDistanceLogical*scale, durDistPhys)
	if maxPtr != nil && !math.IsNaN(*maxPtr) && !math.IsInf(*maxPtr, 0) {
		hi = math.Min(clampMoveFloat(*maxPtr, moveMinDistanceLogical, moveMaxDistanceLogical)*scale, durDistPhys)
	}
	lo := math.Min(hi, math.Max(moveMinDistanceLogical*scale, hi*0.45))
	if minPtr != nil && !math.IsNaN(*minPtr) && !math.IsInf(*minPtr, 0) {
		lo = math.Min(clampMoveFloat(*minPtr, moveMinDistanceLogical, moveMaxDistanceLogical)*scale, hi)
	}
	return lo, hi
}

func clampMoveSpan(loDist, hiDist, durDist, avail, clearance float64) (float64, float64, bool) {
	dMax := math.Min(hiDist, avail)
	if dMax < clearance {
		dMax = math.Min(avail, durDist)
	}
	return math.Min(loDist, dMax), dMax, dMax >= 1.0
}

func clampMoveFloat(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func isValidOptionalRange(v *float64, lo, hi float64) bool {
	return v == nil || (!math.IsNaN(*v) && !math.IsInf(*v, 0) && *v >= lo && *v <= hi)
}

func isValidMoveBridgeMessage(msg petBridgeMessage) bool {
	if msg.ChaseEnabled == nil || len(msg.MoveID) > 96 {
		return false
	}
	if !*msg.ChaseEnabled {
		return true
	}
	if strings.TrimSpace(msg.MoveID) == "" {
		return false
	}
	mode, dir := msg.MoveMode, msg.ExpandDirection
	if mode != "" && mode != MoveModeHorizontal && mode != MoveModePlane2D {
		return false
	}
	if (mode == MoveModePlane2D && dir != "" && dir != MoveDirectionRandom) ||
		(mode != MoveModePlane2D && dir != "" && dir != MoveDirectionRandom && dir != MoveDirectionLeft && dir != MoveDirectionRight) {
		return false
	}
	if msg.MoveMotionStyle != "" && msg.MoveMotionStyle != MoveMotionStyleGlide && msg.MoveMotionStyle != MoveMotionStyleHop {
		return false
	}
	if !isValidOptionalRange(msg.ChaseSpeed, moveMinSpeedLogical, moveMaxSpeedLogical) ||
		!isValidOptionalRange(msg.MinDistance, moveMinDistanceLogical, moveMaxDistanceLogical) ||
		!isValidOptionalRange(msg.MaxDistance, moveMinDistanceLogical, moveMaxDistanceLogical) {
		return false
	}
	if msg.MoveDurationMS != nil && *msg.MoveDurationMS != 0 && (*msg.MoveDurationMS < moveMinDurationMS || *msg.MoveDurationMS > moveMaxDurationMS) {
		return false
	}
	return msg.MinDistance == nil || msg.MaxDistance == nil || *msg.MinDistance <= *msg.MaxDistance
}
