package modelmgr

import (
	"context"
	"fmt"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

// Runtime components install along six dependency-ordered chains. Chains are independent of each
// other, so enabling another feature or manual scope starts its missing chains immediately without
// waiting for any in-flight chain (no queueing, no global single-flight rejection).
type runtimeBootstrapChain struct {
	key   string
	scope string // protocol.BootstrapScopeChat | protocol.BootstrapScopeVoice | protocol.BootstrapScopeVoiceStt | protocol.BootstrapScopeVoiceTts
	ids   []string
}

var runtimeBootstrapChains = []runtimeBootstrapChain{
	{key: "chat-node-dsh", scope: protocol.BootstrapScopeChat, ids: []string{protocol.RuntimeIDNode, protocol.RuntimeIDDSH}},
	{key: "chat-llama", scope: protocol.BootstrapScopeChat, ids: []string{protocol.RuntimeIDLlama}},
	{key: "voice-stt-env", scope: protocol.BootstrapScopeVoiceStt, ids: []string{protocol.RuntimeIDUV, protocol.RuntimeIDPython, protocol.RuntimeIDVoiceSttEnv}},
	{key: "voice-tts-env", scope: protocol.BootstrapScopeVoiceTts, ids: []string{protocol.RuntimeIDUV, protocol.RuntimeIDPython, protocol.RuntimeIDVoiceTtsEnv}},
	{key: "voice-ffmpeg", scope: protocol.BootstrapScopeVoice, ids: []string{protocol.RuntimeIDFFmpeg}},
	{key: "voice-turn", scope: protocol.BootstrapScopeVoice, ids: []string{protocol.RuntimeIDSmartTurn}},
}

// runtimeStepDefs fixes the step order exposed by BootstrapStepView slices (index-based references).
var runtimeStepDefs = []struct {
	id   string
	name string
}{
	{protocol.RuntimeIDNode, "Node.js 便携隔离版"},
	{protocol.RuntimeIDDSH, "DSH 项目隔离版"},
	{protocol.RuntimeIDUV, "uv 便携包管理器"},
	{protocol.RuntimeIDPython, "Python 3.12 便携隔离版"},
	{protocol.RuntimeIDFFmpeg, "FFmpeg 便携版"},
	{protocol.RuntimeIDLlama, "llama.cpp 便携推理引擎"},
	{protocol.RuntimeIDSmartTurn, "Smart Turn v3.2 语义轮次组件"},
	{protocol.RuntimeIDVoiceSttEnv, "本地语音识别环境（CPU 轻量版）"},
	{protocol.RuntimeIDVoiceTtsEnv, "本地语音合成环境（GPU 加速）"},
}

// bootstrapState aggregates the per-component step views with the set of currently running chains.
type bootstrapState struct {
	status             protocol.RuntimeBootstrapStatus
	running            map[string]context.CancelFunc
	auto               map[string]bool // chains started by feature-driven ensure (cancelled when their scope turns off)
	failedAuto         map[string]bool // auto chains that failed or were cancelled; retried only after their scope is re-enabled or manually started
	offCancelled       map[string]bool // auto chains being cancelled because their scope turned off (a silent, non-error cancellation)
	manualResume       map[string]bool // off-cancelled chains that an explicit manual bootstrap asked to resume as manual chains
	manualResumeMirror bool            // mirror flag of the manual takeover request (used when resuming)
	needChat           bool            // last feature-driven scope requirements (used to resume a chain re-enabled mid-cancel)
	lastMirror         bool
	firstError         string
	cancelled          bool
	stepLocks          map[string]chan struct{} // per-step semaphore so chains sharing uv/python never run it concurrently
	batchChains        map[string]bool          // chains launched in the current batch (used for the terminal scope summary)
	stepDoneInBatch    map[string]string        // step id -> chain key that already completed it in the current batch
}

func newBootstrapState() *bootstrapState {
	return &bootstrapState{
		status:          protocol.RuntimeBootstrapStatus{Steps: defaultBootstrapSteps()},
		running:         make(map[string]context.CancelFunc),
		auto:            make(map[string]bool),
		failedAuto:      make(map[string]bool),
		offCancelled:    make(map[string]bool),
		manualResume:    make(map[string]bool),
		stepLocks:       make(map[string]chan struct{}),
		batchChains:     make(map[string]bool),
		stepDoneInBatch: make(map[string]string),
	}
}

func defaultBootstrapSteps() []protocol.BootstrapStepView {
	steps := make([]protocol.BootstrapStepView, len(runtimeStepDefs))
	for i, def := range runtimeStepDefs {
		steps[i] = protocol.BootstrapStepView{ID: def.id, Name: def.name, Status: "pending"}
	}
	return steps
}

func runtimeStepIndex(id string) int {
	for i, def := range runtimeStepDefs {
		if def.id == id {
			return i
		}
	}
	return -1
}

func runtimeChainByKey(key string) (runtimeBootstrapChain, bool) {
	for _, chain := range runtimeBootstrapChains {
		if chain.key == key {
			return chain, true
		}
	}
	return runtimeBootstrapChain{}, false
}

func cloneBootstrapStatus(src protocol.RuntimeBootstrapStatus) protocol.RuntimeBootstrapStatus {
	out := src
	if len(src.Steps) > 0 {
		out.Steps = append([]protocol.BootstrapStepView(nil), src.Steps...)
	} else {
		out.Steps = defaultBootstrapSteps()
	}
	return out
}

// NormalizeBootstrapScope normalizes and validates an optional runtime bootstrap scope.
func NormalizeBootstrapScope(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", protocol.BootstrapScopeAll:
		return protocol.BootstrapScopeAll, true
	case protocol.BootstrapScopeChat:
		return protocol.BootstrapScopeChat, true
	case protocol.BootstrapScopeVoice:
		return protocol.BootstrapScopeVoice, true
	case protocol.BootstrapScopeVoiceStt:
		return protocol.BootstrapScopeVoiceStt, true
	case protocol.BootstrapScopeVoiceTts:
		return protocol.BootstrapScopeVoiceTts, true
	default:
		return "", false
	}
}

// chainMatchesScope reports whether a chain belongs to the requested bootstrap scope. The coarse
// "voice" scope covers both role-specific environments plus the auxiliary voice components.
func chainMatchesScope(chain runtimeBootstrapChain, normalized string) bool {
	switch normalized {
	case protocol.BootstrapScopeAll:
		return true
	case protocol.BootstrapScopeVoice:
		return chain.scope == protocol.BootstrapScopeVoice ||
			chain.scope == protocol.BootstrapScopeVoiceStt ||
			chain.scope == protocol.BootstrapScopeVoiceTts
	default:
		return chain.scope == normalized
	}
}

// StartRuntimeBootstrap runs dependency-ordered automated setup for all portable runtime components.
func (m *Manager) StartRuntimeBootstrap(useMirror bool) error {
	return m.StartRuntimeBootstrapWithScope(useMirror, protocol.BootstrapScopeAll)
}

// StartRuntimeBootstrapWithScope starts the chains required by the scope that are not running yet.
// Chains already in flight keep running untouched, so overlapping scopes never queue or fail with a
// busy error; re-requesting a running scope is an idempotent no-op.
func (m *Manager) StartRuntimeBootstrapWithScope(useMirror bool, scope string) error {
	normalized, ok := NormalizeBootstrapScope(scope)
	if !ok {
		return fmt.Errorf("%w: unsupported bootstrap scope %q", ErrInvalidBootstrapScope, scope)
	}
	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		return ErrShuttingDown
	}
	st := m.bootstrap
	freshBatch := activeChainCountLocked(st) == 0
	if freshBatch {
		resetRuntimeBatchLocked(st)
	}
	var launches []runtimeChainLaunch
	for _, chain := range runtimeBootstrapChains {
		if !chainMatchesScope(chain, normalized) {
			continue
		}
		if _, running := st.running[chain.key]; running {
			if st.offCancelled[chain.key] {
				// Explicit manual bootstrap supersedes a pending scope-off cancel: resume as a manual chain.
				delete(st.offCancelled, chain.key)
				delete(st.auto, chain.key)
				delete(st.failedAuto, chain.key)
				st.manualResume[chain.key] = true
				st.manualResumeMirror = useMirror
			}
			continue
		}
		launches = append(launches, m.launchRuntimeChainLocked(st, chain, false))
	}
	prepareRuntimeLaunchesLocked(st, launches, freshBatch)
	m.mu.Unlock()
	m.dispatchRuntimeChains(st, launches, useMirror)
	return nil
}

// EnsureRuntimeForFeatures starts installs for the chat runtime components required by the enabled
// feature switches so missing chat environments are prepared automatically whenever a switch turns
// on (and on startup for persisted switches), without waiting for a manual bubble click. Local
// voice environments are decoupled from the switches: they are installed only through the explicit
// "模型与环境" panel entry (scopes voice-stt / voice-tts / voice / all). Verified chains and
// auto-started chains whose last attempt failed or was cancelled are not restarted on unrelated
// feature toggles. Auto chains are cancelled once their scope is turned off; a chain re-enabled
// while still winding down is resumed, and an explicit manual bootstrap takes over any pending
// off-cancel as a manual chain.
func (m *Manager) EnsureRuntimeForFeatures(flags protocol.CompanionFeatures) {
	// Only "AI 对话" owns the chat runtime chain (Node/DSH/llama); "语音通话" is an independent
	// voice-input switch and never auto-installs or auto-starts DSH.
	needChat := flags.AIChatEnabled

	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		return
	}
	st := m.bootstrap
	st.needChat = needChat
	st.lastMirror = true
	var cancels []context.CancelFunc
	for _, chain := range runtimeBootstrapChains {
		if runtimeChainNeeded(chain, needChat) {
			continue
		}
		// Scope turned off: drop the retry latch and quietly cancel chains auto-started for it.
		delete(st.failedAuto, chain.key)
		if st.auto[chain.key] {
			delete(st.auto, chain.key)
			if cancel, running := st.running[chain.key]; running {
				st.offCancelled[chain.key] = true
				cancels = append(cancels, cancel)
			}
		}
	}
	freshBatch := activeChainCountLocked(st) == 0
	if freshBatch {
		resetRuntimeBatchLocked(st)
	}
	var launches []runtimeChainLaunch
	for _, chain := range runtimeBootstrapChains {
		if !runtimeChainNeeded(chain, needChat) {
			continue
		}
		if _, running := st.running[chain.key]; running {
			continue
		}
		if st.failedAuto[chain.key] || runtimeChainVerifiedLocked(st, chain) {
			continue
		}
		launches = append(launches, m.launchRuntimeChainLocked(st, chain, true))
	}
	prepareRuntimeLaunchesLocked(st, launches, freshBatch)
	m.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	m.dispatchRuntimeChains(st, launches, true)
}

// runtimeChainNeeded reports whether a chain is required by feature-driven ensure. Only chat
// chains are ever started automatically; voice chains are explicit manual installs.
func runtimeChainNeeded(chain runtimeBootstrapChain, needChat bool) bool {
	return chain.scope == protocol.BootstrapScopeChat && needChat
}

// activeChainCountLocked counts running chains excluding ones already being cancelled because their
// scope was turned off, so a replacement batch still resets the terminal summary. Callers must hold m.mu.
func activeChainCountLocked(st *bootstrapState) int {
	n := 0
	for key := range st.running {
		if !st.offCancelled[key] {
			n++
		}
	}
	return n
}

// runtimeChainVerifiedLocked reports whether every component of the chain was already confirmed
// ready ("done" installed or "skipped" already present) in the current aggregation state.
func runtimeChainVerifiedLocked(st *bootstrapState, chain runtimeBootstrapChain) bool {
	for _, id := range chain.ids {
		idx := runtimeStepIndex(id)
		if idx < 0 || idx >= len(st.status.Steps) {
			return false
		}
		switch st.status.Steps[idx].Status {
		case "done", "skipped":
		default:
			return false
		}
	}
	return true
}

// resetRuntimeBatchLocked clears per-batch bookkeeping when a brand-new batch starts with no
// other active chain. Callers must hold m.mu.
func resetRuntimeBatchLocked(st *bootstrapState) {
	st.batchChains = make(map[string]bool)
	st.stepDoneInBatch = make(map[string]string)
}

// runtimeStepUsedByOtherRunningChainLocked reports whether another running chain contains id.
func runtimeStepUsedByOtherRunningChainLocked(st *bootstrapState, chainKey, id string) bool {
	for _, chain := range runtimeBootstrapChains {
		if chain.key == chainKey {
			continue
		}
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

type runtimeChainLaunch struct {
	key    string
	ctx    context.Context
	cancel context.CancelFunc
	ids    []string
}

// launchRuntimeChainLocked registers a chain as running and resets its steps to pending.
func (m *Manager) launchRuntimeChainLocked(st *bootstrapState, chain runtimeBootstrapChain, auto bool) runtimeChainLaunch {
	chainCtx, cancel := context.WithCancel(m.baseCtx)
	st.running[chain.key] = cancel
	st.auto[chain.key] = auto
	st.batchChains[chain.key] = true
	delete(st.failedAuto, chain.key)
	for _, id := range chain.ids {
		if idx := runtimeStepIndex(id); idx >= 0 {
			// Shared steps (uv/python) may already belong to another running chain in this batch.
			if runtimeStepUsedByOtherRunningChainLocked(st, chain.key, id) {
				continue
			}
			st.status.Steps[idx] = protocol.BootstrapStepView{ID: id, Name: runtimeStepDefs[idx].name, Status: "pending"}
		}
	}
	m.wg.Add(1)
	return runtimeChainLaunch{key: chain.key, ctx: chainCtx, cancel: cancel, ids: chain.ids}
}

// prepareRuntimeLaunchesLocked refreshes the batch summary and derived scope after new launches.
// A fresh batch (no other chain active) clears the previous terminal error; launching new work
// clears a stale cancelled marker.
func prepareRuntimeLaunchesLocked(st *bootstrapState, launches []runtimeChainLaunch, freshBatch bool) {
	if len(launches) == 0 {
		return
	}
	if freshBatch {
		st.firstError = ""
		resetRuntimeBatchLocked(st)
		for _, l := range launches {
			st.batchChains[l.key] = true
		}
	}
	st.cancelled = false
	st.status.Scope = derivedBootstrapScopeLocked(st)
}

// derivedScopeForChainKeys classifies a set of chain keys into a protocol bootstrap scope value.
func derivedScopeForChainKeys(keys map[string]bool) string {
	hasChat, hasStt, hasTts, hasOtherVoice := false, false, false, false
	for _, chain := range runtimeBootstrapChains {
		if !keys[chain.key] {
			continue
		}
		switch chain.scope {
		case protocol.BootstrapScopeChat:
			hasChat = true
		case protocol.BootstrapScopeVoiceStt:
			hasStt = true
		case protocol.BootstrapScopeVoiceTts:
			hasTts = true
		default:
			hasOtherVoice = true
		}
	}
	hasVoice := hasStt || hasTts || hasOtherVoice
	switch {
	case hasChat && hasVoice:
		return protocol.BootstrapScopeAll
	case hasChat:
		return protocol.BootstrapScopeChat
	case hasStt && !hasTts && !hasOtherVoice:
		return protocol.BootstrapScopeVoiceStt
	case hasTts && !hasStt && !hasOtherVoice:
		return protocol.BootstrapScopeVoiceTts
	case hasVoice:
		return protocol.BootstrapScopeVoice
	default:
		return ""
	}
}

func (m *Manager) dispatchRuntimeChains(st *bootstrapState, launches []runtimeChainLaunch, useMirror bool) {
	for _, launch := range launches {
		m.logger.Info("runtime install chain started", "chain", launch.key)
		go func(l runtimeChainLaunch) {
			defer m.wg.Done()
			defer l.cancel()
			m.runRuntimeChain(l.ctx, st, l.key, l.ids, useMirror)
		}(launch)
	}
}

// derivedBootstrapScopeLocked derives the active scope from the chains actually running, falling
// back to the last batch scope when idle.
func derivedBootstrapScopeLocked(st *bootstrapState) string {
	if len(st.running) == 0 {
		return st.status.Scope
	}
	running := make(map[string]bool, len(st.running))
	for key := range st.running {
		running[key] = true
	}
	if scope := derivedScopeForChainKeys(running); scope != "" {
		return scope
	}
	return st.status.Scope
}

// CancelRuntimeBootstrap cancels every running install chain and reports whether anything was active.
// An explicit cancel supersedes pending scope-off cancels and manual takeovers: every running chain
// ends as an explicit user cancel and stays latched until its scope is re-enabled or manually retried.
func (m *Manager) CancelRuntimeBootstrap() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.bootstrap
	if len(st.running) == 0 {
		return false
	}
	for key, cancel := range st.running {
		delete(st.offCancelled, key)
		delete(st.manualResume, key)
		st.failedAuto[key] = true
		cancel()
	}
	return true
}

func (m *Manager) BootstrapStatus() protocol.RuntimeBootstrapStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	st := m.bootstrap
	out := cloneBootstrapStatus(st.status)
	out.Active = len(st.running) > 0
	out.Error = st.firstError
	out.CurrentStep = ""
	out.Cancelled = !out.Active && st.cancelled && out.Error == ""
	if out.Active {
		out.Scope = derivedBootstrapScopeLocked(st)
		for _, s := range out.Steps {
			if s.Status == "running" {
				out.CurrentStep = s.ID
				break
			}
		}
	}
	return out
}
