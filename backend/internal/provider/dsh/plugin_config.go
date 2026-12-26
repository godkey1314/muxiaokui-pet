package dsh

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

const (
	fishMemoryConfigFileName = "fish-memory-config.json"
	fishMemoryStoreDirName   = "fish-memory"
	maxPluginPronounRunes    = 16
)

// ExportPluginConfig reads $DSH_HOME/fish-memory-config.json and returns the portable subset of the
// dsh-fish-memory plugin configuration (global switch, mode, pronouns and tuning policy). found is
// false when the config file has not been created yet. Per-session switches, per-workspace display
// names and memory stores are machine-local and intentionally excluded.
func (p *ProfileManager) ExportPluginConfig(ctx context.Context) (protocol.BundlePluginConfig, bool, error) {
	if err := ctx.Err(); err != nil {
		return protocol.BundlePluginConfig{}, false, err
	}
	cfgPath := filepath.Join(p.dshHome, fishMemoryConfigFileName)
	raw, err := os.ReadFile(cfgPath)
	if errors.Is(err, os.ErrNotExist) {
		return protocol.BundlePluginConfig{}, false, nil
	}
	if err != nil {
		return protocol.BundlePluginConfig{}, false, fmt.Errorf("read %s: %w", fishMemoryConfigFileName, err)
	}
	raw = normalizeJSONBytes(raw)
	var root map[string]json.RawMessage
	if uErr := json.Unmarshal(raw, &root); uErr != nil || root == nil {
		return protocol.BundlePluginConfig{}, false, fmt.Errorf("%s 不是有效的 JSON 对象", fishMemoryConfigFileName)
	}

	// Effective values mirror the plugin's own resolution rules: 全局开关 !== false (JSON null counts as
	// not-false), 读模式() compares the raw string to "workspace", userPronoun defaults to "ta" and
	// selfPronoun defaults to "我".
	globalSwitch := true
	if v, ok := root["全局开关"]; ok && !isJSONNullRaw(v) {
		var b bool
		if json.Unmarshal(v, &b) == nil {
			globalSwitch = b
		}
	}
	mode := "session"
	if v, ok := root["模式"]; ok {
		var s string
		if json.Unmarshal(v, &s) == nil && s == "workspace" {
			mode = "workspace"
		}
	}
	userPronoun := "ta"
	if v, ok := root["userPronoun"]; ok {
		var s string
		if json.Unmarshal(v, &s) == nil && validPortablePronoun(s) {
			userPronoun = strings.TrimSpace(s)
		}
	}
	selfPronoun := "我"
	if v, ok := root["selfPronoun"]; ok {
		var s string
		if json.Unmarshal(v, &s) == nil && validPortablePronoun(s) {
			selfPronoun = strings.TrimSpace(s)
		}
	}
	var policy map[string]float64
	if v, ok := root["policy"]; ok {
		var rawPolicy map[string]json.RawMessage
		if json.Unmarshal(v, &rawPolicy) == nil {
			for key, rawVal := range rawPolicy {
				if !protocol.IsBundleFishMemoryPolicyKey(key) || isJSONNullRaw(rawVal) {
					continue
				}
				var num float64
				if json.Unmarshal(rawVal, &num) == nil && !math.IsNaN(num) && !math.IsInf(num, 0) {
					if policy == nil {
						policy = make(map[string]float64, len(rawPolicy))
					}
					policy[key] = num
				}
			}
		}
	}

	fm := &protocol.BundleFishMemoryConfig{
		GlobalSwitch: &globalSwitch,
		Mode:         mode,
		UserPronoun:  userPronoun,
		SelfPronoun:  selfPronoun,
		Policy:       policy,
	}
	return protocol.BundlePluginConfig{FishMemory: fm}, true, nil
}

// validPortablePronoun keeps exported pronouns inside the bundle contract (1..16 runes after trim)
// so a config exported from this machine can always be imported by another machine.
func validPortablePronoun(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	return trimmed != "" && utf8.RuneCountInString(trimmed) <= maxPluginPronounRunes
}

// isJSONNullRaw reports whether raw JSON is the literal null. Go's json.Unmarshal treats null as a
// no-op for scalars, which would silently turn null into false/0 while the plugin keeps its default.
func isJSONNullRaw(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}

// normalizeJSONBytes mirrors the plugin's own config reader (读配置文本): UTF-16LE (PowerShell 5.1
// Out-File), UTF-16BE and UTF-8 with or without BOM are all accepted; BOM bytes are stripped so
// json.Unmarshal sees the JSON text.
func normalizeJSONBytes(raw []byte) []byte {
	switch {
	case len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE:
		return utf16BytesToUTF8(raw[2:], binary.LittleEndian)
	case len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF:
		return utf16BytesToUTF8(raw[2:], binary.BigEndian)
	default:
		return bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	}
}

func utf16BytesToUTF8(raw []byte, order binary.ByteOrder) []byte {
	units := make([]uint16, 0, len(raw)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		units = append(units, order.Uint16(raw[i:i+2]))
	}
	return []byte(string(utf16.Decode(units)))
}

// ApplyPluginConfig merges the portable fish-memory configuration into $DSH_HOME/fish-memory-config.json,
// preserving local machine keys (sessions/selfNames/switchMigrated/...). Only fields present in cfg are
// overwritten. When cfg carries a policy, the same keys are merged into every existing fish-memory store
// file's policy (mirroring the plugin's own /policy route) so existing workspaces pick up the new tuning.
func (p *ProfileManager) ApplyPluginConfig(ctx context.Context, cfg protocol.BundlePluginConfig) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fm := cfg.FishMemory
	if fm == nil {
		return errors.New("fish-memory 插件配置为空")
	}
	cfgPath := filepath.Join(p.dshHome, fishMemoryConfigFileName)
	existing := map[string]any{}
	raw, err := os.ReadFile(cfgPath)
	switch {
	case err == nil:
		if uErr := json.Unmarshal(normalizeJSONBytes(raw), &existing); uErr != nil || existing == nil {
			return fmt.Errorf("%s 不是有效的 JSON 对象", fishMemoryConfigFileName)
		}
	case errors.Is(err, os.ErrNotExist):
		existing["enabled"] = true
	default:
		return fmt.Errorf("read %s: %w", fishMemoryConfigFileName, err)
	}

	if fm.GlobalSwitch != nil {
		existing["全局开关"] = *fm.GlobalSwitch
	}
	if fm.Mode != "" {
		existing["模式"] = fm.Mode
	}
	if fm.UserPronoun != "" {
		existing["userPronoun"] = fm.UserPronoun
	}
	if fm.SelfPronoun != "" {
		existing["selfPronoun"] = fm.SelfPronoun
	}
	if len(fm.Policy) > 0 {
		merged := map[string]any{}
		if cur, ok := existing["policy"].(map[string]any); ok {
			for k, v := range cur {
				merged[k] = v
			}
		}
		for k, v := range fm.Policy {
			merged[k] = v
		}
		existing["policy"] = merged
	}

	storeUpdates, err := prepareFishMemoryStoreUpdates(p.dshHome, fm.Policy)
	if err != nil {
		return err
	}
	cfgBytes, err := marshalIndentedNoEscape(existing)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", fishMemoryConfigFileName, err)
	}
	for _, upd := range storeUpdates {
		if wErr := writeFileAtomic(upd.path, upd.data, 0o644); wErr != nil {
			return fmt.Errorf("更新记忆库 %s 失败: %w", filepath.Base(upd.path), wErr)
		}
	}
	if wErr := writeFileAtomic(cfgPath, cfgBytes, 0o644); wErr != nil {
		return fmt.Errorf("write %s: %w", fishMemoryConfigFileName, wErr)
	}
	return nil
}

type fishMemoryStoreUpdate struct {
	path string
	data []byte
}

// prepareFishMemoryStoreUpdates computes the rewritten bytes of every existing fish-memory store with
// patch merged into its policy map. All files are parsed before any write so corrupt stores abort the
// apply before anything on disk changes.
func prepareFishMemoryStoreUpdates(dshHome string, patch map[string]float64) ([]fishMemoryStoreUpdate, error) {
	if len(patch) == 0 {
		return nil, nil
	}
	dir := filepath.Join(dshHome, fishMemoryStoreDirName)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", fishMemoryStoreDirName, err)
	}
	names := make([]string, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		names = append(names, ent.Name())
	}
	sort.Strings(names)
	updates := make([]fishMemoryStoreUpdate, 0, len(names))
	for _, name := range names {
		path := filepath.Join(dir, name)
		raw, rErr := os.ReadFile(path)
		if rErr != nil {
			return nil, fmt.Errorf("read 记忆库 %s: %w", name, rErr)
		}
		var root map[string]json.RawMessage
		if uErr := json.Unmarshal(normalizeJSONBytes(raw), &root); uErr != nil || root == nil {
			return nil, fmt.Errorf("记忆库 %s 不是有效的 JSON 对象，未应用插件配置", name)
		}
		policy := map[string]float64{}
		if curRaw, ok := root["policy"]; ok {
			if uErr := json.Unmarshal(curRaw, &policy); uErr != nil {
				return nil, fmt.Errorf("记忆库 %s 的 policy 格式无效，未应用插件配置", name)
			}
			if policy == nil {
				policy = map[string]float64{}
			}
		}
		for k, v := range patch {
			policy[k] = v
		}
		policyBytes, mErr := json.Marshal(policy)
		if mErr != nil {
			return nil, fmt.Errorf("marshal 记忆库 %s policy: %w", name, mErr)
		}
		root["policy"] = policyBytes
		out, mErr := marshalIndentedNoEscape(root)
		if mErr != nil {
			return nil, fmt.Errorf("marshal 记忆库 %s: %w", name, mErr)
		}
		updates = append(updates, fishMemoryStoreUpdate{path: path, data: out})
	}
	return updates, nil
}

// marshalIndentedNoEscape encodes v as 2-space indented UTF-8 JSON without HTML escaping so existing
// memory texts containing <, >, & keep their original bytes.
func marshalIndentedNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
