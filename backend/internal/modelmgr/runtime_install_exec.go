package modelmgr

import (
	"context"

	"muxiaokui-companion/internal/protocol"
)

// Runtime install chain execution: runs one independent chain to completion, persists step state
// under m.mu, and finalizes cancellation/failure with any pending resume or relaunch.

func (m *Manager) runRuntimeChain(ctx context.Context, st *bootstrapState, key string, ids []string, useMirror bool) {
	var chainErr error
	cancelled := false
	for _, id := range ids {
		idx := runtimeStepIndex(id)
		if idx < 0 {
			continue
		}
		if ctx.Err() != nil {
			cancelled = true
			break
		}
		release, err := m.acquireRuntimeStepLock(ctx, id)
		if err != nil {
			cancelled = true
			break
		}
		if m.runtimeStepCompletedInBatchByOther(st, key, id) {
			release()
			continue
		}
		m.markBootstrapStep(st, idx, "running", 0, "准备中...", "")
		if err := m.waitForActiveRuntimeDownload(ctx, id); err != nil {
			release()
			m.markBootstrapStep(st, idx, "cancelled", -1, m.cancelledStepDetail(st, key), "")
			cancelled = true
			break
		}
		installErr := m.installRuntimeComponent(ctx, st, idx, id, useMirror)
		release()
		if installErr != nil {
			if ctx.Err() != nil {
				m.markBootstrapStep(st, idx, "cancelled", -1, m.cancelledStepDetail(st, key), "")
				cancelled = true
			} else {
				m.markBootstrapStep(st, idx, "failed", -1, "", sanitizeErrorString(installErr.Error()))
				chainErr = installErr
			}
			break
		}
		m.markRuntimeStepCompletedInBatch(st, key, id)
		// Invalidate cached env probes and notify SSE clients as soon as a step actually modifies
		// disk runtimes; skip already-ready "skipped" steps to avoid cache-invalidation bursts.
		if status, ok := m.bootstrapStepStatus(st, idx); ok && status != "skipped" && m.onRuntimeChanged != nil {
			m.onRuntimeChanged()
		}
	}
	m.finishRuntimeChain(st, key, cancelled, chainErr)
}

func (m *Manager) bootstrapStepStatus(st *bootstrapState, idx int) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.bootstrap != st || idx < 0 || idx >= len(st.status.Steps) {
		return "", false
	}
	return st.status.Steps[idx].Status, true
}

// cancelledStepDetail explains why a chain step was cancelled: a scope turning off or a manual
// takeover reads differently from an explicit user cancel.
func (m *Manager) cancelledStepDetail(st *bootstrapState, key string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if st.manualResume[key] {
		return "已切换为手动补齐，重新开始"
	}
	if st.offCancelled[key] {
		return "已关闭对应功能，停止自动安装"
	}
	return "用户已取消"
}

func (m *Manager) finishRuntimeChain(st *bootstrapState, key string, cancelled bool, chainErr error) {
	m.mu.Lock()
	delete(st.running, key)
	auto := st.auto[key]
	delete(st.auto, key)
	silent := st.offCancelled[key]
	delete(st.offCancelled, key)
	manualResume := st.manualResume[key]
	delete(st.manualResume, key)
	if cancelled && !silent {
		st.cancelled = true
	}
	if chainErr != nil && st.firstError == "" {
		st.firstError = sanitizeErrorString(chainErr.Error())
	}
	if auto && (chainErr != nil || (cancelled && !silent)) {
		st.failedAuto[key] = true
	}
	var relaunch *runtimeChainLaunch
	useMirror := st.lastMirror
	if manualResume {
		useMirror = st.manualResumeMirror
	}
	if (silent || manualResume) && !m.shuttingDown {
		if chain, ok := runtimeChainByKey(key); ok {
			// Resume when an explicit manual bootstrap took over, or when the scope was turned back on
			// while this cancelled chain was still winding down.
			if manualResume || (runtimeChainNeeded(chain, st.needChat) && !runtimeChainVerifiedLocked(st, chain)) {
				if manualResume {
					st.cancelled = false
				}
				launch := m.launchRuntimeChainLocked(st, chain, !manualResume)
				relaunch = &launch
			}
		}
	}
	idle := len(st.running) == 0
	if idle {
		if scope := derivedScopeForChainKeys(st.batchChains); scope != "" {
			st.status.Scope = scope
		}
	} else {
		st.status.Scope = derivedBootstrapScopeLocked(st)
	}
	firstErr := st.firstError
	logCancelled := st.cancelled
	stoppedByScopeOff := cancelled && silent && !st.cancelled
	m.mu.Unlock()

	if chainErr != nil {
		m.logger.Warn("runtime install chain failed", "chain", key, "error", sanitizeErrorString(chainErr.Error()))
	}
	if relaunch != nil {
		m.dispatchRuntimeChains(st, []runtimeChainLaunch{*relaunch}, useMirror)
		return
	}
	if !idle {
		return
	}
	if firstErr != "" {
		m.logger.Warn("runtime bootstrap failed", "error", firstErr)
	} else if logCancelled {
		m.logger.Info("runtime bootstrap cancelled")
	} else if stoppedByScopeOff {
		m.logger.Info("runtime bootstrap stopped (scope off)")
	} else {
		m.logger.Info("runtime bootstrap completed")
	}
	if m.onRuntimeChanged != nil {
		m.onRuntimeChanged()
	}
}

func (m *Manager) markBootstrapStep(st *bootstrapState, idx int, status string, percent int, detail, errMsg string) {
	m.mu.Lock()
	if m.bootstrap == st && idx >= 0 && idx < len(st.status.Steps) {
		st.status.Steps[idx].Status = status
		if percent >= 0 {
			st.status.Steps[idx].Percent = percent
		}
		st.status.Steps[idx].Detail = detail
		st.status.Steps[idx].Error = errMsg
	}
	m.mu.Unlock()
}

// runtimeStepCompletedInBatchByOther reports whether another chain already completed this shared
// step in the current batch, so the second chain does not overwrite its status with a re-probe.
func (m *Manager) runtimeStepCompletedInBatchByOther(st *bootstrapState, chainKey, id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.bootstrap != st {
		return false
	}
	owner, ok := st.stepDoneInBatch[id]
	return ok && owner != chainKey
}

func (m *Manager) markRuntimeStepCompletedInBatch(st *bootstrapState, chainKey, id string) {
	m.mu.Lock()
	if m.bootstrap == st {
		st.stepDoneInBatch[id] = chainKey
	}
	m.mu.Unlock()
}

// acquireRuntimeStepLock serializes a component step across chains (e.g. uv/python shared by the
// STT and TTS environment chains) while staying cancellable with the chain context.
func (m *Manager) acquireRuntimeStepLock(ctx context.Context, id string) (func(), error) {
	m.mu.Lock()
	ch := m.bootstrap.stepLocks[id]
	if ch == nil {
		ch = make(chan struct{}, 1)
		m.bootstrap.stepLocks[id] = ch
	}
	m.mu.Unlock()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// waitForActiveRuntimeDownload blocks a chain step while a Studio single-component download of the
// same component is still running, so the two never write the same runtime files concurrently.
func (m *Manager) waitForActiveRuntimeDownload(ctx context.Context, id string) error {
	done := m.downloads.ActiveDoneChan(taskKey{kind: KindRuntime, id: id})
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// VoiceEnvInstalling reports whether the role's local voice environment install chain is running.
func (m *Manager) VoiceEnvInstalling(role string) bool {
	var id string
	switch role {
	case "tts":
		id = protocol.RuntimeIDVoiceTtsEnv
	case "stt":
		id = protocol.RuntimeIDVoiceSttEnv
	default:
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.runtimeComponentInstallingLocked(id)
}

// runtimeComponentInstallingLocked reports whether the component currently has an active install
// chain. Callers must hold m.mu.
func (m *Manager) runtimeComponentInstallingLocked(id string) bool {
	st := m.bootstrap
	if len(st.running) == 0 {
		return false
	}
	for _, chain := range runtimeBootstrapChains {
		if _, running := st.running[chain.key]; !running {
			continue
		}
		for _, cid := range chain.ids {
			if cid == id {
				return true
			}
		}
	}
	return false
}
