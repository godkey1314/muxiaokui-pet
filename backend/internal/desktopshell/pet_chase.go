//go:build windows

package desktopshell

import "math"

const (
	chaseDefaultSpeedLogical       = 240.0
	chaseMinSpeedLogical           = 80.0
	chaseMaxSpeedLogical           = 520.0
	chaseDefaultCatchRadiusLogical = 72.0
	chaseMinCatchRadiusLogical     = 24.0
	chaseMaxCatchRadiusLogical     = 220.0
	chaseAccelFactor               = 7.5
	chaseBrakeFactor               = 12.0
	chaseStepEventIntervalSec      = 0.065
	chaseCatchCooldownSec          = 1.15
	chaseInitialCooldownSec        = 0.25
	chaseAnchorCenterXRatio        = 0.5
	chaseAnchorCenterYRatio        = 0.68
	chaseArmDistanceMultiplier     = 1.25
)

// PetChaseState is a zero-Win32 state machine driving 2D full-screen cursor chasing
// within the active monitor work area with smooth acceleration, crisp turn-around braking,
// and Euclidean catch-radius detection with cooldown.
type PetChaseState struct {
	Active             bool
	SessionID          string
	SpeedLogical       float64
	CatchRadiusLogical float64
	CurX               float64
	CurY               float64
	VelX               float64
	VelY               float64
	Dir                int
	CaughtCount        int
	CatchCooldown      float64
	Armed              bool
	StepAccum          float64
	LastEmittedDir     int
}

func (c *PetChaseState) Start(sessionID string, curX, curY int32, speedLogical, catchRadiusLogical float64) {
	spd := speedLogical
	if math.IsNaN(spd) || math.IsInf(spd, 0) || spd <= 0 {
		spd = chaseDefaultSpeedLogical
	}
	if spd < chaseMinSpeedLogical {
		spd = chaseMinSpeedLogical
	} else if spd > chaseMaxSpeedLogical {
		spd = chaseMaxSpeedLogical
	}
	rad := catchRadiusLogical
	if math.IsNaN(rad) || math.IsInf(rad, 0) || rad <= 0 {
		rad = chaseDefaultCatchRadiusLogical
	}
	if rad < chaseMinCatchRadiusLogical {
		rad = chaseMinCatchRadiusLogical
	} else if rad > chaseMaxCatchRadiusLogical {
		rad = chaseMaxCatchRadiusLogical
	}
	c.Active = true
	c.SessionID = sessionID
	c.SpeedLogical = spd
	c.CatchRadiusLogical = rad
	c.CurX = float64(curX)
	c.CurY = float64(curY)
	c.VelX = 0
	c.VelY = 0
	c.Dir = 1
	c.CaughtCount = 0
	c.CatchCooldown = chaseInitialCooldownSec
	c.Armed = false
	c.StepAccum = 0
	c.LastEmittedDir = 0
}

func (c *PetChaseState) Cancel(curX, winW int32, work winRect) (ev *PhysicsEvent) {
	if !c.Active {
		return nil
	}
	sid := c.SessionID
	dir := c.Dir
	caught := c.CaughtCount
	c.Active = false
	c.SessionID = ""
	c.VelX = 0
	c.VelY = 0
	c.Armed = false
	c.StepAccum = 0
	return &PhysicsEvent{
		Kind:        "chase_end",
		SessionID:   sid,
		Dir:         dir,
		CaughtCount: caught,
		ScreenNormX: ComputeScreenNormX(curX, winW, work),
	}
}

func (c *PetChaseState) Step(
	dtSec float64,
	curX, curY, minX, maxX, minY, maxY, winW, winH, cursorX, cursorY int32,
	work winRect,
	dpiScale float64,
) (nextX, nextY int32, moved bool, events []PhysicsEvent) {
	if !c.Active {
		return curX, curY, false, nil
	}
	if math.IsNaN(dtSec) || math.IsInf(dtSec, 0) || dtSec <= 0 {
		return curX, curY, false, nil
	}
	if dtSec > maxPhysicsStepDtSec {
		dtSec = maxPhysicsStepDtSec
	}
	scale := normalizeEdgeDpiScale(dpiScale)
	if c.CatchCooldown > 0 {
		c.CatchCooldown = math.Max(0, c.CatchCooldown-dtSec)
	}

	// Anchor pet body/hands toward the 2D cursor position.
	petCenterX := c.CurX + float64(winW)*chaseAnchorCenterXRatio
	petCenterY := c.CurY + float64(winH)*chaseAnchorCenterYRatio
	dx := float64(cursorX) - petCenterX
	dy := float64(cursorY) - petCenterY
	distPhys := math.Hypot(dx, dy)
	distLogical := distPhys / scale

	catchRadPhys := c.CatchRadiusLogical * scale
	deadZonePhys := math.Max(14.0*scale, catchRadPhys*0.35)
	maxSpeedPhys := c.SpeedLogical * scale

	var targetVelX, targetVelY float64
	if distPhys > deadZonePhys {
		// Scale speed gently along the unit vector so diagonal speed never exceeds SpeedLogical.
		ramp := math.Min(1.0, (distPhys-deadZonePhys)/(120.0*scale)+0.35)
		targetSpeed := maxSpeedPhys * ramp
		targetVelX = (dx / distPhys) * targetSpeed
		targetVelY = (dy / distPhys) * targetSpeed
	}

	targetZero := targetVelX == 0 && targetVelY == 0
	curSpeedSq := c.VelX*c.VelX + c.VelY*c.VelY
	rate := chaseAccelFactor
	if (targetZero && curSpeedSq > 0) || (targetVelX*c.VelX+targetVelY*c.VelY < 0) {
		rate = chaseBrakeFactor
	}
	alpha := 1.0 - math.Exp(-rate*dtSec)
	c.VelX += (targetVelX - c.VelX) * alpha
	c.VelY += (targetVelY - c.VelY) * alpha
	if targetZero && math.Hypot(c.VelX, c.VelY) < 3.0*scale {
		c.VelX = 0
		c.VelY = 0
	}

	c.CurX += c.VelX * dtSec
	c.CurY += c.VelY * dtSec
	minXF := float64(minX)
	maxXF := float64(maxX)
	if maxXF < minXF {
		maxXF = minXF
	}
	if c.CurX < minXF {
		c.CurX = minXF
		if c.VelX < 0 {
			c.VelX = 0
		}
	} else if c.CurX > maxXF {
		c.CurX = maxXF
		if c.VelX > 0 {
			c.VelX = 0
		}
	}
	minYF := float64(minY)
	maxYF := float64(maxY)
	if maxYF < minYF {
		maxYF = minYF
	}
	if c.CurY < minYF {
		c.CurY = minYF
		if c.VelY < 0 {
			c.VelY = 0
		}
	} else if c.CurY > maxYF {
		c.CurY = maxYF
		if c.VelY > 0 {
			c.VelY = 0
		}
	}

	if math.Abs(dx) > 6.0*scale {
		if dx > 0 {
			c.Dir = 1
		} else {
			c.Dir = -1
		}
	}

	nx := int32(math.Round(c.CurX))
	ny := int32(math.Round(c.CurY))
	speedLogical := math.Hypot(c.VelX, c.VelY) / scale
	normX := ComputeScreenNormX(nx, winW, work)

	// Require the cursor to leave the 2D catch zone once before arming the first catch,
	// so dropping a toy onto the pet's body never registers an accidental instant catch.
	if !c.Armed && distPhys > catchRadPhys*chaseArmDistanceMultiplier {
		c.Armed = true
	}

	// 2D Euclidean catch check when armed and cursor is inside catch radius.
	if c.Armed && c.CatchCooldown <= 0 && distPhys <= catchRadPhys {
		c.CaughtCount++
		c.CatchCooldown = chaseCatchCooldownSec
		events = append(events, PhysicsEvent{
			Kind:        "chase_caught",
			SessionID:   c.SessionID,
			Dir:         c.Dir,
			Speed:       speedLogical,
			Dist:        distLogical,
			CaughtCount: c.CaughtCount,
			ScreenNormX: normX,
		})
	}

	c.StepAccum += dtSec
	if c.StepAccum >= chaseStepEventIntervalSec || c.Dir != c.LastEmittedDir {
		c.StepAccum = 0
		c.LastEmittedDir = c.Dir
		events = append(events, PhysicsEvent{
			Kind:        "chase_step",
			SessionID:   c.SessionID,
			Dir:         c.Dir,
			Speed:       speedLogical,
			Dist:        distLogical,
			CaughtCount: c.CaughtCount,
			ScreenNormX: normX,
		})
	}

	return nx, ny, nx != curX || ny != curY, events
}
