package dsh

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/runtimebin"
)

func (p *ProfileManager) seedDefaultPluginConfigs() error {
	// dsh-fish-memory reads the Chinese key `"模式"` ("workspace" | "session"); ensure workspace-shared
	// memory is enabled on fresh setups and self-heal older configs that erroneously wrote `"scope"`.
	fishPath := filepath.Join(p.dshHome, "fish-memory-config.json")
	rawExisting, readErr := os.ReadFile(fishPath)
	if errors.Is(readErr, os.ErrNotExist) {
		fishCfg := map[string]any{
			"enabled": true,
			"模式":      "workspace",
		}
		raw, mErr := json.MarshalIndent(fishCfg, "", "  ")
		if mErr != nil {
			return fmt.Errorf("marshal fish-memory-config.json: %w", mErr)
		}
		if wErr := writeFileAtomic(fishPath, append(raw, '\n'), 0o644); wErr != nil {
			return fmt.Errorf("write fish-memory-config.json: %w", wErr)
		}
		return nil
	}
	if readErr != nil {
		return fmt.Errorf("read fish-memory-config.json: %w", readErr)
	}

	var existing map[string]any
	if uErr := json.Unmarshal(rawExisting, &existing); uErr != nil || existing == nil {
		return nil
	}
	changed := false
	if _, hasLegacyScope := existing["scope"]; hasLegacyScope {
		delete(existing, "scope")
		changed = true
	}
	if curMode, ok := existing["模式"].(string); !ok || strings.TrimSpace(curMode) == "" {
		existing["模式"] = "workspace"
		changed = true
	}
	if _, hasEnabled := existing["enabled"]; !hasEnabled {
		existing["enabled"] = true
		changed = true
	}
	if !changed {
		return nil
	}
	raw, mErr := json.MarshalIndent(existing, "", "  ")
	if mErr != nil {
		return fmt.Errorf("marshal fish-memory-config.json: %w", mErr)
	}
	if wErr := writeFileAtomic(fishPath, append(raw, '\n'), 0o644); wErr != nil {
		return fmt.Errorf("write fish-memory-config.json: %w", wErr)
	}
	return nil
}

func BuildIsolatedDSHEnv(absRuntime, absDshHome string) []string {
	pathParts := []string{
		filepath.Join(absRuntime, "node"),
		filepath.Join(absRuntime, "node", "bin"),
		filepath.Join(absRuntime, "uv"),
		filepath.Join(absRuntime, "bin"),
	}
	if runtime.GOOS == "windows" {
		sysRoot := os.Getenv("SystemRoot")
		if sysRoot == "" {
			sysRoot = `C:\Windows`
		}
		pathParts = append(pathParts, filepath.Join(sysRoot, "System32"))
	} else {
		pathParts = append(pathParts, "/usr/bin", "/bin")
	}

	env := make([]string, 0, 18)
	for _, kv := range os.Environ() {
		upper := strings.ToUpper(kv)
		if strings.HasPrefix(upper, "SYSTEMROOT=") ||
			strings.HasPrefix(upper, "COMSPEC=") ||
			strings.HasPrefix(upper, "TEMP=") ||
			strings.HasPrefix(upper, "TMP=") ||
			strings.HasPrefix(upper, "HTTP_PROXY=") ||
			strings.HasPrefix(upper, "HTTPS_PROXY=") ||
			strings.HasPrefix(upper, "NO_PROXY=") {
			env = append(env, kv)
		}
	}
	env = append(env,
		"PATH="+strings.Join(pathParts, string(os.PathListSeparator)),
		"DSH_HOME="+absDshHome,
		"HOME="+absDshHome,
		"DSH_TELEMETRY_DISABLED=1",
		"HF_ENDPOINT=https://hf-mirror.com",
		"npm_config_cache="+filepath.Join(absRuntime, "npm-cache"),
		"npm_config_prefix="+filepath.Join(absRuntime, "dsh"),
		"NODE_COMPILE_CACHE="+filepath.Join(absRuntime, "node-compile-cache"),
		"XDG_CACHE_HOME="+filepath.Join(absRuntime, "xdg-cache"),
		"XDG_DATA_HOME="+filepath.Join(absRuntime, "xdg-data"),
	)
	if runtime.GOOS == "windows" {
		env = append(env,
			"USERPROFILE="+absDshHome,
			"APPDATA="+filepath.Join(absRuntime, "appdata"),
			"LOCALAPPDATA="+filepath.Join(absRuntime, "localappdata"),
			"PATHEXT=.COM;.EXE;.BAT;.CMD",
		)
	}
	return env
}

func withEnvVar(base []string, key, value string) []string {
	prefix := strings.ToUpper(key) + "="
	out := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if strings.HasPrefix(strings.ToUpper(kv), prefix) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, key+"="+value)
}

func FindPortableNodeBin(rtDir string) string {
	return runtimebin.FindPortableNodeBin(rtDir)
}

func FindPortableNpmCLI(rtDir string) string {
	for _, cand := range []string{
		filepath.Join(rtDir, "node", "node_modules", "npm", "bin", "npm-cli.js"),
		filepath.Join(rtDir, "node", "lib", "node_modules", "npm", "bin", "npm-cli.js"),
	} {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return ""
}

// FindDSHEntryScript delegates to runtimebin for unified, traversal-safe JS entry resolution.
func FindDSHEntryScript(rtDir string) string {
	return runtimebin.FindDSHEntryScript(rtDir)
}

func FindDSHBin(rtDir string) string {
	return runtimebin.FindDSHBin(rtDir)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	return fsutil.WriteFileAtomic(path, data, perm)
}

func summarizeOutput(out []byte) string {
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" {
		return "no output"
	}
	lines := strings.Split(trimmed, "\n")
	chosen := ""
	fallback := ""
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if fallback == "" {
			fallback = line
		}
		lower := strings.ToLower(line)
		if lower == "npm error" ||
			lower == "npm err!" ||
			strings.Contains(lower, "a complete log of this run can be found in:") ||
			strings.HasPrefix(lower, "npm notice") ||
			strings.HasPrefix(lower, "npm warn cleanup") {
			continue
		}
		chosen = line
		break
	}
	if chosen == "" {
		chosen = fallback
	}
	if chosen == "" {
		return "no output"
	}
	return truncateRunes(SanitizeSensitiveText(chosen), 180)
}

// CleanStaleLocks removes orphan `*.lock` files left behind in DSH home or companion profile root
// (e.g. `.credentials.yaml.lock` after a hard kill / power loss) before launching a fresh DSH process.
func (p *ProfileManager) CleanStaleLocks() []string {
	var removed []string
	dirs := []string{p.dshHome, p.ProfileDir()}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if !strings.HasSuffix(strings.ToLower(name), ".lock") {
				continue
			}
			full := filepath.Join(dir, name)
			if err := os.Remove(full); err == nil {
				removed = append(removed, full)
			}
		}
	}
	return removed
}
