package petassets

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

// mergeImportedRules upserts the selected rules (by id) and state variables (by key) from the
// bundle into this character's rule bundle while holding rulesMu, so concurrent edits never lose
// updates and both the settings store and default-rules.json seed stay consistent.
func (m *Manager) mergeImportedRules(
	ctx context.Context,
	imported *ruleBundlePayload,
	sel protocol.BundleSelection,
) ([]string, []string, error) {
	ruleSel := lowerStringSet(sel.Rules)
	varSel := lowerStringSet(sel.StateVars)

	m.rulesMu.Lock()
	defer m.rulesMu.Unlock()

	cur, err := m.loadRulesLocked(ctx)
	if err != nil {
		return nil, nil, err
	}

	mergedRules := append([]protocol.PetInteractionRule(nil), cur.Rules...)
	var appliedRules []string
	for _, r := range imported.Rules {
		if !ruleSel[strings.ToLower(r.ID)] {
			continue
		}
		replaced := false
		for i := range mergedRules {
			if mergedRules[i].ID == r.ID {
				mergedRules[i] = r
				replaced = true
				break
			}
		}
		if !replaced {
			mergedRules = append(mergedRules, r)
		}
		appliedRules = append(appliedRules, r.ID)
	}

	mergedVars := append([]protocol.PetStateVarSpec(nil), cur.StateVars...)
	var appliedVars []string
	for _, v := range imported.StateVars {
		if !varSel[strings.ToLower(v.Key)] {
			continue
		}
		replaced := false
		for i := range mergedVars {
			if mergedVars[i].Key == v.Key {
				mergedVars[i] = v
				replaced = true
				break
			}
		}
		if !replaced {
			mergedVars = append(mergedVars, v)
		}
		appliedVars = append(appliedVars, v.Key)
	}
	if len(appliedRules) == 0 && len(appliedVars) == 0 {
		return nil, nil, nil
	}

	normVars, normRules, valErr := validateAndNormalizeRuleBundle(mergedVars, mergedRules)
	if valErr != nil {
		return appliedRules, appliedVars, valErr
	}
	encoded, mErr := json.Marshal(ruleBundlePayload{StateVars: normVars, Rules: normRules})
	if mErr != nil {
		return appliedRules, appliedVars, fmt.Errorf("marshal pet interaction rules: %w", mErr)
	}
	persisted := false
	if writer, ok := m.settings.(SettingWriter); ok && writer != nil {
		if sErr := writer.SetSetting(ctx, m.rulesSettingKey(), string(encoded)); sErr != nil {
			return appliedRules, appliedVars, fmt.Errorf("persist pet interaction rules: %w", sErr)
		}
		persisted = true
	}
	m.writeDefaultRulesSeedLocked(normVars, normRules)
	m.setRulesCacheLocked(normVars, normRules, persisted, seedFileStamp{})
	return appliedRules, appliedVars, nil
}

// writeDefaultRulesSeedLocked atomically replaces <rootDir>/default-rules.json; failures are logged
// so the already-persisted settings store stays authoritative.
func (m *Manager) writeDefaultRulesSeedLocked(stateVars []protocol.PetStateVarSpec, rules []protocol.PetInteractionRule) {
	raw, err := json.MarshalIndent(ruleBundlePayload{StateVars: stateVars, Rules: rules}, "", "  ")
	if err != nil {
		slog.Warn("marshal default-rules.json failed", "error", err)
		return
	}
	seedPath, err := safeJoin(m.rootDir, defaultRulesFileName)
	if err != nil {
		slog.Warn("pet default-rules.json path rejected", "error", err)
		return
	}
	tmpPath := filepath.Join(m.rootDir, "."+defaultRulesFileName+"."+randomHex(4)+".tmp")
	if wErr := os.WriteFile(tmpPath, append(raw, '\n'), 0o644); wErr != nil {
		slog.Warn("write default-rules.json temp failed", "error", wErr)
		return
	}
	if rErr := fsutil.RenameWithRetry(tmpPath, seedPath); rErr != nil {
		_ = os.Remove(tmpPath)
		slog.Warn("replace default-rules.json failed", "error", rErr)
	}
}
