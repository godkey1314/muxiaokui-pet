package sensory

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// VoiceLifecycleConfig configures the single-goroutine level-triggered VoiceLifecycleCoordinator.
type VoiceLifecycleConfig struct {
	Debounce       time.Duration
	InitialEnabled bool
	IsEnabled      func() bool
	Warmup         func(context.Context)
	Stop           func()
	OnPhaseChange  func()
	Logger         *slog.Logger
}

// VoiceLifecycleCoordinator reconciles desired voice feature toggles against local voice warmup/stop
// on a single serial goroutine so Warmup and Stop can never overlap or lose rapid toggle transitions.
type VoiceLifecycleCoordinator struct {
	cfg      VoiceLifecycleConfig
	notifyCh chan struct{}
	startMu  sync.Mutex
	started  bool
	wg       sync.WaitGroup

	phaseMu sync.RWMutex
	phase   string // "" | "starting" | "stopping"
	active  bool
	gen     uint64
}

func NewVoiceLifecycleCoordinator(cfg VoiceLifecycleConfig) *VoiceLifecycleCoordinator {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &VoiceLifecycleCoordinator{
		cfg:      cfg,
		notifyCh: make(chan struct{}, 1),
		active:   cfg.InitialEnabled,
	}
}

// Phase returns the current transition phase ("starting", "stopping", or "" when settled).
func (c *VoiceLifecycleCoordinator) Phase() string {
	c.phaseMu.RLock()
	defer c.phaseMu.RUnlock()
	return c.phase
}

func (c *VoiceLifecycleCoordinator) setPhase(phase string, active *bool) {
	c.phaseMu.Lock()
	prevPhase := c.phase
	prevActive := c.active
	changed := prevPhase != phase
	c.gen++
	gen := c.gen
	c.phase = phase
	if active != nil {
		c.active = *active
	}
	curActive := c.active
	c.phaseMu.Unlock()
	if changed || prevActive != curActive {
		c.cfg.Logger.Info("voice lifecycle phase updated",
			"fromPhase", prevPhase,
			"toPhase", phase,
			"active", curActive,
			"gen", gen,
		)
	}
	if changed && c.cfg.OnPhaseChange != nil {
		c.cfg.OnPhaseChange()
	}
}

// MarkTransition synchronously records an authoritative feature-switch intent ("starting" or "stopping")
// without invoking IsEnabled() or external callbacks (leaf phaseMu only, safe under ChatService.featuresMu).
func (c *VoiceLifecycleCoordinator) MarkTransition(enabled bool) {
	c.phaseMu.Lock()
	prevPhase := c.phase
	c.gen++
	gen := c.gen
	if !enabled && c.active {
		c.phase = "stopping"
	} else if enabled && !c.active {
		c.phase = "starting"
	} else if enabled && c.phase == "stopping" {
		c.phase = "starting"
	}
	curPhase := c.phase
	curActive := c.active
	c.phaseMu.Unlock()
	if curPhase != prevPhase {
		c.cfg.Logger.Info("voice lifecycle transition marked",
			"fromPhase", prevPhase,
			"toPhase", curPhase,
			"active", curActive,
			"gen", gen,
			"enabled", enabled,
		)
	}
}

// Notify wakes the reconciler non-blockingly to converge toward the latest IsEnabled() state.
func (c *VoiceLifecycleCoordinator) Notify() {
	// Capture generation before reading IsEnabled outside phaseMu so a stale goroutine can never
	// overwrite a newer MarkTransition/reconcile phase (prevents TOCTOU wedging phase="stopping").
	c.phaseMu.RLock()
	genBefore := c.gen
	c.phaseMu.RUnlock()

	enabled := false
	if c.cfg.IsEnabled != nil {
		enabled = c.cfg.IsEnabled()
	}

	c.phaseMu.Lock()
	prev := c.phase
	if c.gen == genBefore {
		if !enabled && c.active {
			c.phase = "stopping"
		} else if enabled && !c.active {
			c.phase = "starting"
		}
	}
	curPhase := c.phase
	curActive := c.active
	gen := c.gen
	changed := curPhase != prev
	c.phaseMu.Unlock()
	if changed {
		c.cfg.Logger.Info("voice lifecycle notify phase updated",
			"fromPhase", prev,
			"toPhase", curPhase,
			"active", curActive,
			"gen", gen,
			"enabled", enabled,
		)
		if c.cfg.OnPhaseChange != nil {
			c.cfg.OnPhaseChange()
		}
	}

	select {
	case c.notifyCh <- struct{}{}:
	default:
	}
}

// Start launches the single reconciler goroutine bound to ctx (idempotent).
func (c *VoiceLifecycleCoordinator) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	c.startMu.Lock()
	if c.started {
		c.startMu.Unlock()
		return
	}
	c.started = true
	c.wg.Add(1)
	c.startMu.Unlock()

	go func() {
		defer c.wg.Done()
		c.run(ctx)
	}()
}

// Wait blocks until the reconciler and any in-flight warmup goroutine have exited cleanly.
func (c *VoiceLifecycleCoordinator) Wait() {
	c.wg.Wait()
}

func (c *VoiceLifecycleCoordinator) run(ctx context.Context) {
	startedAt := time.Now()
	wasActive := c.cfg.InitialEnabled

	var (
		warmupCancel context.CancelFunc
		warmupDone   chan struct{}
	)

	isEnabled := func() bool {
		if c.cfg.IsEnabled == nil {
			return false
		}
		return c.cfg.IsEnabled()
	}

	stopActiveWarmup := func(reason string) {
		if warmupCancel != nil {
			c.cfg.Logger.Info("voice lifecycle warmup cancelled", "reason", reason)
			warmupCancel()
			warmupCancel = nil
		}
		if warmupDone != nil {
			<-warmupDone
			warmupDone = nil
		}
	}

	defer func() {
		stopActiveWarmup("shutdown")
		inactive := false
		c.setPhase("", &inactive)
	}()

	reconcile := func() bool {
		for {
			if ctx.Err() != nil {
				return false
			}
			if isEnabled() {
				if warmupDone != nil {
					// Repair any stale "stopping" phase while desired=true and warmup is active.
					c.phaseMu.Lock()
					prevPhase := c.phase
					repaired := false
					var gen uint64
					var curActive bool
					if c.phase == "stopping" {
						c.gen++
						c.phase = "starting"
						repaired = true
						gen = c.gen
						curActive = c.active
					}
					c.phaseMu.Unlock()
					if repaired {
						c.cfg.Logger.Info("voice lifecycle phase repaired",
							"fromPhase", prevPhase,
							"toPhase", "starting",
							"active", curActive,
							"gen", gen,
							"enabled", true,
						)
					}
					return true
				}
				waitDur := time.Duration(0)
				if c.cfg.Debounce > 0 {
					if !wasActive {
						waitDur = c.cfg.Debounce
					} else if rem := c.cfg.Debounce - time.Since(startedAt); rem > 0 {
						waitDur = rem
					}
				}
				if waitDur > 0 {
					timer := time.NewTimer(waitDur)
					doneWait := false
					for !doneWait {
						select {
						case <-ctx.Done():
							timer.Stop()
							return false
						case <-c.notifyCh:
							if !isEnabled() {
								timer.Stop()
								doneWait = true
							}
						case <-timer.C:
							doneWait = true
						}
					}
					if ctx.Err() != nil {
						return false
					}
					if !isEnabled() {
						if !wasActive {
							inactive := false
							c.setPhase("", &inactive)
						}
						continue
					}
				}

				if c.cfg.Warmup == nil {
					wasActive = true
					active := true
					c.setPhase("", &active)
					return true
				}

				freshActivation := !wasActive
				wasActive = true
				active := true
				if freshActivation {
					c.setPhase("starting", &active)
				} else {
					c.setPhase("", &active)
				}
				wCtx, wCancel := context.WithCancel(ctx)
				done := make(chan struct{})
				warmupCancel = wCancel
				warmupDone = done
				go func() {
					defer close(done)
					defer wCancel()
					defer func() {
						c.phaseMu.Lock()
						prevPhase := c.phase
						cleared := false
						var gen uint64
						var curActive bool
						if c.phase == "starting" {
							c.gen++
							c.phase = ""
							cleared = true
							gen = c.gen
							curActive = c.active
						}
						c.phaseMu.Unlock()
						if cleared {
							c.cfg.Logger.Info("voice lifecycle warmup settled",
								"fromPhase", prevPhase,
								"toPhase", "",
								"active", curActive,
								"gen", gen,
							)
							if c.cfg.OnPhaseChange != nil {
								c.cfg.OnPhaseChange()
							}
						}
					}()
					c.cfg.Warmup(wCtx)
				}()
				return true
			}

			// Desired state is disabled: cancel and join any in-flight warmup strictly before Stop().
			if wasActive || warmupDone != nil {
				c.setPhase("stopping", nil)
			}
			stopActiveWarmup("disabled")
			if wasActive {
				wasActive = false
				if c.cfg.Stop != nil {
					c.cfg.Stop()
				}
				// Re-check latest state immediately in case user flipped back on while Stop() ran.
				if ctx.Err() == nil && isEnabled() {
					inactive := false
					c.setPhase("starting", &inactive)
					continue
				}
			}
			inactive := false
			c.setPhase("", &inactive)
			return true
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-warmupDone:
			if warmupCancel != nil {
				warmupCancel()
				warmupCancel = nil
			}
			warmupDone = nil
			if !isEnabled() && wasActive {
				if !reconcile() {
					return
				}
			}
		case <-c.notifyCh:
			if !reconcile() {
				return
			}
		}
	}
}
