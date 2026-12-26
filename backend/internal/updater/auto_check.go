package updater

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"muxiaokui-companion/internal/redact"
)

const (
	defaultAutoCheckDelay    = 5 * time.Second
	defaultAutoCheckInterval = 7 * time.Hour
)

// autoCheckScheduler runs a single cancellable background timer loop that silently triggers
// an update check after an initial startup delay and periodically thereafter whenever
// autoCheck is enabled, at least one valid online source is configured, and the updater is idle.
type autoCheckScheduler struct {
	delay      time.Duration
	interval   time.Duration
	stateStore *StateStore
	isIdle     func() bool
	runCheck   func(context.Context) error
	logger     *slog.Logger

	mu      sync.Mutex
	started bool
	stopped bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func newAutoCheckScheduler(
	delay, interval time.Duration,
	stateStore *StateStore,
	isIdle func() bool,
	runCheck func(context.Context) error,
	logger *slog.Logger,
) *autoCheckScheduler {
	if delay <= 0 {
		delay = defaultAutoCheckDelay
	}
	if interval <= 0 {
		interval = defaultAutoCheckInterval
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &autoCheckScheduler{
		delay:      delay,
		interval:   interval,
		stateStore: stateStore,
		isIdle:     isIdle,
		runCheck:   runCheck,
		logger:     logger,
	}
}

// Start launches the scheduler goroutine at most once; subsequent calls or calls after Stop are no-ops.
func (a *autoCheckScheduler) Start(ctx context.Context) {
	if a == nil || a.runCheck == nil {
		return
	}
	a.mu.Lock()
	if a.started || a.stopped {
		a.mu.Unlock()
		return
	}
	a.started = true
	loopCtx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	a.wg.Add(1)
	a.mu.Unlock()

	go func() {
		defer a.wg.Done()
		defer cancel()
		timer := time.NewTimer(a.delay)
		defer timer.Stop()
		for {
			select {
			case <-loopCtx.Done():
				return
			case <-timer.C:
			}
			a.tryCheck(loopCtx)
			timer.Reset(a.interval)
		}
	}()
}

func (a *autoCheckScheduler) tryCheck(ctx context.Context) {
	if a.stateStore == nil || !a.stateStore.LoadConfig(ctx).AutoCheck {
		return
	}
	urls, err := a.stateStore.ResolveManifestURLs(ctx, "")
	if err != nil || len(urls) == 0 {
		return
	}
	if a.isIdle != nil && !a.isIdle() {
		return
	}
	if err := a.runCheck(ctx); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrBusy) {
		a.logger.Info("background auto update check skipped", "error", redact.Text(err.Error()))
	}
}

// Stop cancels any active loop and waits until the goroutine has fully exited.
func (a *autoCheckScheduler) Stop() {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.stopped = true
	cancel := a.cancel
	a.cancel = nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.wg.Wait()
}
