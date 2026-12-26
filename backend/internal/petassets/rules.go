package petassets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
)

type ruleBundlePayload struct {
	StateVars []protocol.PetStateVarSpec    `json:"stateVars"`
	Rules     []protocol.PetInteractionRule `json:"rules"`
}

type seedFileStamp struct {
	exists  bool
	modTime time.Time
	size    int64
}

func (m *Manager) statDefaultSeedFile() seedFileStamp {
	seedPath, err := safeJoin(m.rootDir, defaultRulesFileName)
	if err != nil {
		return seedFileStamp{}
	}
	info, err := os.Lstat(seedPath)
	if err != nil {
		return seedFileStamp{}
	}
	return seedFileStamp{
		exists:  true,
		modTime: info.ModTime(),
		size:    info.Size(),
	}
}

func (m *Manager) matchRulesCacheLocked() (protocol.PetRuleListResponse, bool) {
	if !m.cachedRulesLoaded {
		return protocol.PetRuleListResponse{}, false
	}
	if !m.cachedRulesFromStore {
		cur := m.statDefaultSeedFile()
		if cur.exists != m.cachedSeedExists || cur.size != m.cachedSeedSize || !cur.modTime.Equal(m.cachedSeedModTime) {
			return protocol.PetRuleListResponse{}, false
		}
	}
	return protocol.PetRuleListResponse{
		VersionTag: m.cachedRulesVersionTag,
		StateVars:  cloneStateVars(m.cachedStateVars),
		Rules:      cloneRules(m.cachedRules),
	}, true
}

func (m *Manager) setRulesCacheLocked(
	stateVars []protocol.PetStateVarSpec,
	rules []protocol.PetInteractionRule,
	fromStore bool,
	stamp seedFileStamp,
) protocol.PetRuleListResponse {
	if stateVars == nil {
		stateVars = []protocol.PetStateVarSpec{}
	}
	if rules == nil {
		rules = []protocol.PetInteractionRule{}
	}
	vTag := computeRulesVersionTag(stateVars, rules)
	m.cachedRulesLoaded = true
	m.cachedRulesFromStore = fromStore
	m.cachedRulesVersionTag = vTag
	m.cachedStateVars = cloneStateVars(stateVars)
	m.cachedRules = cloneRules(rules)
	m.cachedSeedExists = stamp.exists
	m.cachedSeedModTime = stamp.modTime
	m.cachedSeedSize = stamp.size
	return protocol.PetRuleListResponse{
		VersionTag: vTag,
		StateVars:  cloneStateVars(stateVars),
		Rules:      cloneRules(rules),
	}
}

func (m *Manager) rulesSettingKey() string {
	if strings.TrimSpace(m.characterID) == "" {
		return settingKeyPetInteractionRules
	}
	return settingKeyPetInteractionRules + ":" + m.characterID
}

// ListRules returns the persisted rule bundle (stateVars + rules) from SQLite app_settings when present,
// serving a deep-copied in-memory snapshot on hot paths and falling back read-only to
// <rootDir>/default-rules.json on cold start or schema mismatch.
func (m *Manager) ListRules(ctx context.Context) (protocol.PetRuleListResponse, error) {
	if err := ctx.Err(); err != nil {
		return protocol.PetRuleListResponse{}, err
	}

	m.rulesMu.RLock()
	if resp, ok := m.matchRulesCacheLocked(); ok {
		m.rulesMu.RUnlock()
		return resp, nil
	}
	m.rulesMu.RUnlock()

	m.rulesMu.Lock()
	defer m.rulesMu.Unlock()
	return m.loadRulesLocked(ctx)
}

func (m *Manager) loadRulesLocked(ctx context.Context) (protocol.PetRuleListResponse, error) {
	if resp, ok := m.matchRulesCacheLocked(); ok {
		return resp, nil
	}

	if m.settings != nil {
		raw, ok, err := m.settings.GetSetting(ctx, m.rulesSettingKey())
		if err != nil {
			return protocol.PetRuleListResponse{}, fmt.Errorf("read pet interaction rules: %w", err)
		}
		if ok && strings.TrimSpace(raw) != "" {
			parsed, parseErr := parseRuleBundlePayload([]byte(raw))
			if parseErr != nil {
				slog.Warn("pet interaction rules json in store is corrupted, falling back to default seed", "error", parseErr)
				seedBundle, curStamp, seedOK := m.loadDefaultSeedBundle()
				if seedOK {
					return m.setRulesCacheLocked(seedBundle.StateVars, seedBundle.Rules, false, curStamp), nil
				}
				return m.setRulesCacheLocked([]protocol.PetStateVarSpec{}, []protocol.PetInteractionRule{}, false, curStamp), nil
			}
			normVars, normRules, valErr := validateAndNormalizeRuleBundle(
				parsed.StateVars,
				parsed.Rules,
			)
			if valErr != nil {
				slog.Warn("pet interaction rules in store failed validation, falling back to default seed", "error", valErr)
				seedBundle, curStamp, seedOK := m.loadDefaultSeedBundle()
				if seedOK {
					return m.setRulesCacheLocked(seedBundle.StateVars, seedBundle.Rules, false, curStamp), nil
				}
				return m.setRulesCacheLocked([]protocol.PetStateVarSpec{}, []protocol.PetInteractionRule{}, false, curStamp), nil
			}
			return m.setRulesCacheLocked(normVars, normRules, true, seedFileStamp{}), nil
		}
	}

	seedBundle, curStamp, ok := m.loadDefaultSeedBundle()
	if ok {
		return m.setRulesCacheLocked(seedBundle.StateVars, seedBundle.Rules, false, curStamp), nil
	}
	return m.setRulesCacheLocked([]protocol.PetStateVarSpec{}, []protocol.PetInteractionRule{}, false, curStamp), nil
}

// SaveRules strictly validates stateVars and rules, persists them atomically into SQLite app_settings,
// and refreshes the in-memory snapshot cache.
func (m *Manager) SaveRules(ctx context.Context, req protocol.UpdatePetRulesRequest) (protocol.PetRuleListResponse, error) {
	if err := ctx.Err(); err != nil {
		return protocol.PetRuleListResponse{}, err
	}

	normVars, normRules, err := validateAndNormalizeRuleBundle(req.StateVars, req.Rules)
	if err != nil {
		return protocol.PetRuleListResponse{}, err
	}

	encoded, err := json.Marshal(ruleBundlePayload{
		StateVars: normVars,
		Rules:     normRules,
	})
	if err != nil {
		return protocol.PetRuleListResponse{}, fmt.Errorf("marshal pet interaction rules: %w", err)
	}

	m.rulesMu.Lock()
	defer m.rulesMu.Unlock()

	if m.retired.Load() {
		return protocol.PetRuleListResponse{}, fmt.Errorf("%w: 角色作用域已删除", ErrAssetNotFound)
	}

	writer, ok := m.settings.(SettingWriter)
	if !ok || writer == nil {
		return protocol.PetRuleListResponse{}, ErrRulesStoreUnavailable
	}
	if err := writer.SetSetting(ctx, m.rulesSettingKey(), string(encoded)); err != nil {
		return protocol.PetRuleListResponse{}, fmt.Errorf("persist pet interaction rules: %w", err)
	}
	return m.setRulesCacheLocked(normVars, normRules, true, seedFileStamp{}), nil
}

// ResetRules restores the persisted rule bundle from <rootDir>/default-rules.json.
func (m *Manager) ResetRules(ctx context.Context) (protocol.PetRuleListResponse, error) {
	if err := ctx.Err(); err != nil {
		return protocol.PetRuleListResponse{}, err
	}

	m.rulesMu.Lock()
	defer m.rulesMu.Unlock()

	if m.retired.Load() {
		return protocol.PetRuleListResponse{}, fmt.Errorf("%w: 角色作用域已删除", ErrAssetNotFound)
	}

	writer, ok := m.settings.(SettingWriter)
	if !ok || writer == nil {
		return protocol.PetRuleListResponse{}, ErrRulesStoreUnavailable
	}
	seedBundle, _, seedOK := m.loadDefaultSeedBundle()
	if !seedOK {
		return protocol.PetRuleListResponse{}, fmt.Errorf("%w: 默认规则模板 default-rules.json 不存在或无效", ErrAssetNotFound)
	}
	encoded, err := json.Marshal(seedBundle)
	if err != nil {
		return protocol.PetRuleListResponse{}, fmt.Errorf("marshal default pet interaction rules: %w", err)
	}
	if err := writer.SetSetting(ctx, m.rulesSettingKey(), string(encoded)); err != nil {
		return protocol.PetRuleListResponse{}, fmt.Errorf("persist reset pet interaction rules: %w", err)
	}
	return m.setRulesCacheLocked(seedBundle.StateVars, seedBundle.Rules, true, seedFileStamp{}), nil
}

func (m *Manager) loadDefaultSeedBundle() (ruleBundlePayload, seedFileStamp, bool) {
	seedPath, err := safeJoin(m.rootDir, defaultRulesFileName)
	if err != nil {
		slog.Warn("pet default-rules.json path rejected", "file", defaultRulesFileName, "error", err)
		return ruleBundlePayload{}, seedFileStamp{}, false
	}
	info, err := os.Lstat(seedPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("stat pet default-rules.json failed, ignoring seed", "file", defaultRulesFileName, "error", err)
		}
		return ruleBundlePayload{}, seedFileStamp{}, false
	}
	stamp := seedFileStamp{
		exists:  true,
		modTime: info.ModTime(),
		size:    info.Size(),
	}
	if info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Size() <= 0 || info.Size() > maxDefaultRulesBytes {
		slog.Warn("pet default-rules.json rejected by file guard, ignoring seed", "file", defaultRulesFileName, "size", info.Size())
		return ruleBundlePayload{}, stamp, false
	}
	realRoot, err := filepath.EvalSymlinks(m.rootDir)
	if err != nil {
		slog.Warn("resolve pet assets root for default-rules.json failed, ignoring seed", "error", err)
		return ruleBundlePayload{}, stamp, false
	}
	realSeed, err := filepath.EvalSymlinks(seedPath)
	if err != nil || !isSubpath(realRoot, realSeed) {
		slog.Warn("pet default-rules.json escaped root directory, ignoring seed", "file", defaultRulesFileName)
		return ruleBundlePayload{}, stamp, false
	}
	raw, err := os.ReadFile(realSeed)
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		if err != nil {
			slog.Warn("read pet default-rules.json failed, ignoring seed", "file", defaultRulesFileName, "error", err)
		}
		return ruleBundlePayload{}, stamp, false
	}
	parsed, err := parseRuleBundlePayload(raw)
	if err != nil {
		slog.Warn("pet default-rules.json is corrupted, ignoring seed", "file", defaultRulesFileName, "error", err)
		return ruleBundlePayload{}, stamp, false
	}
	normVars, normRules, err := validateAndNormalizeRuleBundle(parsed.StateVars, parsed.Rules)
	if err != nil {
		slog.Warn("pet default-rules.json failed validation, ignoring seed", "file", defaultRulesFileName, "error", err)
		return ruleBundlePayload{}, stamp, false
	}
	return ruleBundlePayload{
		StateVars: normVars,
		Rules:     normRules,
	}, stamp, true
}

func cloneStateVars(src []protocol.PetStateVarSpec) []protocol.PetStateVarSpec {
	if len(src) == 0 {
		return []protocol.PetStateVarSpec{}
	}
	out := make([]protocol.PetStateVarSpec, len(src))
	for i, sv := range src {
		cp := sv
		if sv.Min != nil {
			v := *sv.Min
			cp.Min = &v
		}
		if sv.Max != nil {
			v := *sv.Max
			cp.Max = &v
		}
		if sv.Hud != nil {
			h := *sv.Hud
			cp.Hud = &h
		}
		out[i] = cp
	}
	return out
}

func cloneFloat64Ptr(src *float64) *float64 {
	if src == nil {
		return nil
	}
	v := *src
	return &v
}

func newFloat64Ptr(v float64) *float64 {
	return &v
}

func cloneRuleSteps(src []protocol.PetRuleStep) []protocol.PetRuleStep {
	if len(src) == 0 {
		return nil
	}
	out := make([]protocol.PetRuleStep, len(src))
	for i, st := range src {
		stp := st
		if st.EquipItemIDs != nil {
			stp.EquipItemIDs = append([]string(nil), st.EquipItemIDs...)
		}
		if st.QuickAction != nil {
			qa := *st.QuickAction
			stp.QuickAction = &qa
		}
		if st.Interactive != nil {
			ic := *st.Interactive
			ic.BaseFPS = cloneFloat64Ptr(st.Interactive.BaseFPS)
			ic.MaxFPS = cloneFloat64Ptr(st.Interactive.MaxFPS)
			ic.TapBoost = cloneFloat64Ptr(st.Interactive.TapBoost)
			ic.DecayPerSec = cloneFloat64Ptr(st.Interactive.DecayPerSec)
			ic.ChaseSpeedPx = cloneFloat64Ptr(st.Interactive.ChaseSpeedPx)
			ic.CatchRadiusPx = cloneFloat64Ptr(st.Interactive.CatchRadiusPx)
			if st.Interactive.ExitConditions != nil {
				ic.ExitConditions = append([]protocol.PetInteractiveExitCondition(nil), st.Interactive.ExitConditions...)
			}
			stp.Interactive = &ic
		}
		stp.Move = cloneMoveStepConfig(st.Move)
		out[i] = stp
	}
	return out
}

func cloneRules(src []protocol.PetInteractionRule) []protocol.PetInteractionRule {
	if len(src) == 0 {
		return []protocol.PetInteractionRule{}
	}
	out := make([]protocol.PetInteractionRule, len(src))
	for i, r := range src {
		cp := r
		if r.Triggers != nil {
			cp.Triggers = make([]protocol.PetRuleTrigger, len(r.Triggers))
			for j, tr := range r.Triggers {
				t := tr
				if tr.Times != nil {
					t.Times = append([]string(nil), tr.Times...)
				}
				cp.Triggers[j] = t
			}
		}
		if r.Conditions != nil {
			cp.Conditions = append([]protocol.PetRuleCondition(nil), r.Conditions...)
		}
		cp.Steps = cloneRuleSteps(r.Steps)
		if r.AfterEffects != nil {
			cp.AfterEffects = make([]protocol.PetRuleEffect, len(r.AfterEffects))
			for j, eff := range r.AfterEffects {
				ef := eff
				if eff.Delta != nil {
					d := *eff.Delta
					ef.Delta = &d
				}
				cp.AfterEffects[j] = ef
			}
		}
		cp.AfterSteps = cloneRuleSteps(r.AfterSteps)
		out[i] = cp
	}
	return out
}

func parseRuleBundlePayload(raw []byte) (ruleBundlePayload, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ruleBundlePayload{
			StateVars: []protocol.PetStateVarSpec{},
			Rules:     []protocol.PetInteractionRule{},
		}, nil
	}
	if trimmed[0] == '[' {
		var list []protocol.PetInteractionRule
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return ruleBundlePayload{}, err
		}
		if list == nil {
			list = []protocol.PetInteractionRule{}
		}
		return ruleBundlePayload{
			StateVars: []protocol.PetStateVarSpec{},
			Rules:     list,
		}, nil
	}
	var wrapped ruleBundlePayload
	if err := json.Unmarshal(trimmed, &wrapped); err != nil {
		return ruleBundlePayload{}, err
	}
	if wrapped.Rules == nil {
		return ruleBundlePayload{}, fmt.Errorf("missing rules array")
	}
	if wrapped.StateVars == nil {
		wrapped.StateVars = []protocol.PetStateVarSpec{}
	}
	return wrapped, nil
}

func computeRulesVersionTag(
	stateVars []protocol.PetStateVarSpec,
	rules []protocol.PetInteractionRule,
) string {
	encoded, err := json.Marshal(ruleBundlePayload{
		StateVars: stateVars,
		Rules:     rules,
	})
	if err != nil {
		return "rules-empty"
	}
	sum := sha256.Sum256(encoded)
	return "rules-" + hex.EncodeToString(sum[:8])
}
