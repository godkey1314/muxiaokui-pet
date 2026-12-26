package localllm

import (
	"context"
	"time"
)

// Stop terminates the running local llama-server process if active.
func (s *Supervisor) Stop() {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.stopLocked(true)
}

// StopIfModel terminates llama-server only if it currently holds the specified model ID open.
func (s *Supervisor) StopIfModel(modelID string) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.lifecycle.MatchesModel(modelID) {
		s.stopLocked(true)
	}
}

// ArmIdleStop schedules an automatic Stop after ttl when a model was temporarily started
// for benchmarking while inactive, allowing instant activation if the user enables it shortly after.
func (s *Supervisor) ArmIdleStop(modelID string, ttl time.Duration) {
	if ttl <= 0 {
		ttl = defaultIdleKeepAlive
	}
	gen, ok := s.lifecycle.ReadyModelGen(modelID)
	if !ok {
		return
	}
	seq := s.idle.Arm(ttl, func(firedSeq uint64) {
		if !s.lifecycle.TryAddWGForActiveModel(&s.wg, modelID, gen) {
			return
		}
		go func() {
			defer s.wg.Done()
			s.stopIfIdleSeq(firedSeq, modelID, gen)
		}()
	})
	if seq != 0 && !s.lifecycle.MatchesActiveModelGen(modelID, gen) {
		s.idle.CancelIfSeq(seq)
	}
}

// CancelIdleStop disarms any pending temporary benchmark idle-release timer.
func (s *Supervisor) CancelIdleStop() {
	s.idle.Cancel()
}

func (s *Supervisor) stopIfIdleSeq(seq uint64, modelID string, gen uint64) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.idle.IsCurrent(seq) && s.lifecycle.MatchesActiveModelGen(modelID, gen) {
		s.logger.Info("releasing idle benchmark local llama-server", "modelId", modelID)
		s.stopLocked(true)
	}
}

// Shutdown permanently stops llama-server and waits for process monitor goroutines to exit.
func (s *Supervisor) Shutdown() {
	s.shutOnce.Do(func() {
		s.lifecycle.MarkShuttingDown()
		s.idle.Shutdown()
		s.baseCancel()
		s.Stop()
		s.wg.Wait()
	})
}

func (s *Supervisor) stopLocked(notify bool) {
	tr := s.lifecycle.BeginStop()
	s.idle.Cancel()

	if tr.hasProc && notify && tr.prevState != "stopping" {
		s.notifyState()
	}
	if tr.procGroup != nil {
		tr.procGroup.TerminateAndWait(context.Background(), 8*time.Second)
	}
	if tr.kill != nil {
		tr.kill()
	}
	if tr.done != nil {
		<-tr.done
	}
	if tr.hasProc {
		s.lifecycle.FinishStop(tr.stoppingPID)
	}
	if notify && tr.prevState != "stopped" {
		s.notifyState()
	}
}

func (s *Supervisor) setErrorState(msg string) {
	s.lifecycle.SetError(msg)
	s.idle.Cancel()
	s.notifyState()
}

func (s *Supervisor) notifyState() {
	s.lifecycle.NotifyState()
}
