package bundle

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

const (
	fishMemoryConfigFileName = "fish-memory-config.json"
	maxPluginPronounRunes    = 16
)

// ErrPluginConfigNotFound reports that no DSH plugin config file exists locally to export.
var ErrPluginConfigNotFound = errors.New("dsh plugin config not found")

// PluginConfigStore abstracts DSH companion plugin configuration under $DSH_HOME so bundle
// orchestration never touches provider/dsh files directly.
type PluginConfigStore interface {
	// ExportPluginConfig returns the portable plugin configuration; found is false when the
	// local plugin config file has not been created yet.
	ExportPluginConfig(ctx context.Context) (cfg protocol.BundlePluginConfig, found bool, err error)
	// ApplyPluginConfig merges the portable configuration into the local DSH plugin config.
	ApplyPluginConfig(ctx context.Context, cfg protocol.BundlePluginConfig) error
}

func invalidPluginConfig(format string, args ...any) error {
	return fmt.Errorf("%w: dsh-plugins/%s %s", ErrInvalidBundle, fishMemoryConfigFileName, fmt.Sprintf(format, args...))
}

func isJSONNull(raw json.RawMessage) bool {
	return string(bytes.TrimSpace(raw)) == "null"
}

// readPluginConfigFromDir reads and strictly validates the dsh-plugins/ folder of an extracted bundle.
func readPluginConfigFromDir(dir string) (protocol.BundlePluginConfig, error) {
	path := filepath.Join(dir, fishMemoryConfigFileName)
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return protocol.BundlePluginConfig{}, fmt.Errorf("%w: dsh-plugins 目录缺少 %s", ErrInvalidBundle, fishMemoryConfigFileName)
		}
		return protocol.BundlePluginConfig{}, fmt.Errorf("check dsh-plugins/%s: %w", fishMemoryConfigFileName, err)
	}
	if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return protocol.BundlePluginConfig{}, fmt.Errorf("%w: dsh-plugins/%s 文件类型非法", ErrInvalidBundle, fishMemoryConfigFileName)
	}
	if info.Size() > maxBundleJSONBytes {
		return protocol.BundlePluginConfig{}, fmt.Errorf("%w: dsh-plugins/%s 超出体积上限", ErrBundleTooLarge, fishMemoryConfigFileName)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return protocol.BundlePluginConfig{}, fmt.Errorf("read dsh-plugins/%s: %w", fishMemoryConfigFileName, err)
	}
	fm, err := parseFishMemoryConfig(raw)
	if err != nil {
		return protocol.BundlePluginConfig{}, err
	}
	return protocol.BundlePluginConfig{FishMemory: fm}, nil
}

// parseFishMemoryConfig fails closed on unknown fields, wrong types, out-of-vocabulary modes and
// non-whitelisted or non-numeric policy entries so a malformed payload never reaches $DSH_HOME.
func parseFishMemoryConfig(raw []byte) (*protocol.BundleFishMemoryConfig, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil || top == nil {
		return nil, invalidPluginConfig("不是有效的 JSON 对象")
	}
	out := &protocol.BundleFishMemoryConfig{}
	seen := false
	for key, val := range top {
		switch key {
		case "全局开关":
			var b bool
			if isJSONNull(val) || json.Unmarshal(val, &b) != nil {
				return nil, invalidPluginConfig("全局开关 必须为布尔值")
			}
			out.GlobalSwitch = &b
			seen = true
		case "模式":
			var s string
			if json.Unmarshal(val, &s) != nil || (s != "workspace" && s != "session") {
				return nil, invalidPluginConfig("模式 仅支持 workspace 或 session")
			}
			out.Mode = s
			seen = true
		case "userPronoun", "selfPronoun":
			var s string
			if json.Unmarshal(val, &s) != nil {
				return nil, invalidPluginConfig("%s 必须为字符串", key)
			}
			s = strings.TrimSpace(s)
			if s == "" || utf8.RuneCountInString(s) > maxPluginPronounRunes {
				return nil, invalidPluginConfig("%s 需为 1~%d 个字符", key, maxPluginPronounRunes)
			}
			if key == "userPronoun" {
				out.UserPronoun = s
			} else {
				out.SelfPronoun = s
			}
			seen = true
		case "policy":
			var rawPolicy map[string]json.RawMessage
			if json.Unmarshal(val, &rawPolicy) != nil || rawPolicy == nil {
				return nil, invalidPluginConfig("policy 必须为非空对象")
			}
			if len(rawPolicy) == 0 {
				return nil, invalidPluginConfig("policy 不能为空对象")
			}
			policy := make(map[string]float64, len(rawPolicy))
			for pk, pv := range rawPolicy {
				if !protocol.IsBundleFishMemoryPolicyKey(pk) {
					return nil, invalidPluginConfig("policy 包含未知参数 %q", pk)
				}
				var num float64
				if isJSONNull(pv) || json.Unmarshal(pv, &num) != nil || math.IsNaN(num) || math.IsInf(num, 0) {
					return nil, invalidPluginConfig("policy.%s 必须为数值", pk)
				}
				policy[pk] = num
			}
			out.Policy = policy
			seen = true
		default:
			return nil, invalidPluginConfig("包含未知字段 %q", key)
		}
	}
	if !seen {
		return nil, invalidPluginConfig("配置为空")
	}
	return out, nil
}

// writePluginConfigToZip writes the portable fish-memory plugin config into the bundle archive.
func writePluginConfigToZip(zw *zip.Writer, cfg protocol.BundlePluginConfig) error {
	if cfg.FishMemory == nil {
		return fmt.Errorf("%w: 插件配置为空", ErrInvalidBundle)
	}
	raw, err := json.MarshalIndent(cfg.FishMemory, "", "  ")
	if err != nil {
		return err
	}
	return writeZipBytes(zw, protocol.BundleFolderDSHPlugins+"/"+fishMemoryConfigFileName, append(raw, '\n'))
}

// fishMemoryConfigChanged reports whether applying remote would change any effective local value.
// Only fields present in remote are compared; effective local defaults mirror the plugin:
// 全局开关 !== false → true, 模式 falls back to session, userPronoun "ta", selfPronoun "我".
func fishMemoryConfigChanged(local, remote *protocol.BundleFishMemoryConfig) bool {
	if remote == nil {
		return false
	}
	if remote.GlobalSwitch != nil {
		localGlobal := true
		if local != nil && local.GlobalSwitch != nil {
			localGlobal = *local.GlobalSwitch
		}
		if localGlobal != *remote.GlobalSwitch {
			return true
		}
	}
	if remote.Mode != "" {
		localMode := "session"
		if local != nil && local.Mode != "" {
			localMode = local.Mode
		}
		if localMode != remote.Mode {
			return true
		}
	}
	if remote.UserPronoun != "" {
		localPronoun := "ta"
		if local != nil && local.UserPronoun != "" {
			localPronoun = local.UserPronoun
		}
		if localPronoun != remote.UserPronoun {
			return true
		}
	}
	if remote.SelfPronoun != "" {
		localSelf := "我"
		if local != nil && local.SelfPronoun != "" {
			localSelf = local.SelfPronoun
		}
		if localSelf != remote.SelfPronoun {
			return true
		}
	}
	for key, want := range remote.Policy {
		if local == nil || local.Policy == nil {
			return true
		}
		got, ok := local.Policy[key]
		if !ok || got != want {
			return true
		}
	}
	return false
}
