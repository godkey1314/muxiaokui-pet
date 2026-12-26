package dsh

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/sysproxy"
)

type stubProfileRunner struct {
	calls [][]string
	fn    func(ctx context.Context, env []string, dir, name string, args ...string) ([]byte, error)
}

func (r *stubProfileRunner) RunWithEnv(ctx context.Context, env []string, dir, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	if r.fn != nil {
		return r.fn(ctx, env, dir, name, args...)
	}
	return []byte("ok"), nil
}

func TestProfileManagerEnsureInitializedIdempotentAndZeroExemption(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	dshHome := filepath.Join(root, ".dsh-home")
	workDir := filepath.Join(dshHome, "workspace")

	// Place dummy portable node + npm-cli.js.
	for _, rel := range []string{"node/node.exe", "node/node_modules/npm/bin/npm-cli.js"} {
		p := filepath.Join(rtDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	// Pre-plant a stray compatibility.json to verify EnsureInitialized purges all exemptions.
	profileDir := filepath.Join(dshHome, "profiles", protocol.DSHCompanionProfileName)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatalf("mkdir profileDir: %v", err)
	}
	compatFile := filepath.Join(profileDir, "compatibility.json")
	if err := os.WriteFile(compatFile, []byte(`{"exempt":true}`), 0o644); err != nil {
		t.Fatalf("write stray compat file: %v", err)
	}

	runner := &stubProfileRunner{
		fn: func(_ context.Context, env []string, dir, _ string, args ...string) ([]byte, error) {
			// Verify domestic mirror flag and isolated DSH_HOME env.
			joinedArgs := strings.Join(args, " ")
			if !strings.Contains(joinedArgs, "--registry="+npmMirrorRegistry) {
				t.Errorf("expected npmmirror registry flag, got args=%v", args)
			}
			hasIsolatedHome := false
			for _, kv := range env {
				if kv == "DSH_HOME="+dshHome {
					hasIsolatedHome = true
				}
			}
			if !hasIsolatedHome {
				t.Errorf("expected DSH_HOME=%s in isolated env", dshHome)
			}
			// Materialize the 5 pinned plugin package.json files inside profileDir/node_modules.
			for _, spec := range protocol.DefaultDSHPlugins() {
				pkgPath := filepath.Join(dir, "node_modules", filepath.FromSlash(spec.Package), "package.json")
				if err := os.MkdirAll(filepath.Dir(pkgPath), 0o755); err != nil {
					return nil, err
				}
				if err := os.WriteFile(pkgPath, []byte(`{"name":"`+spec.Package+`","version":"`+spec.Version+`"}`), 0o644); err != nil {
					return nil, err
				}
			}
			return []byte("added 5 packages"), nil
		},
	}

	pm := NewProfileManager(rtDir, dshHome, workDir, runner, false)
	pm.SetSystemProxyLookup(func() sysproxy.Config { return sysproxy.Config{} })
	if pm.IsReady() {
		t.Fatalf("expected profile not ready before initialization")
	}

	if err := pm.EnsureInitialized(context.Background(), true, nil); err != nil {
		t.Fatalf("EnsureInitialized failed: %v", err)
	}
	if !pm.IsReady() {
		t.Fatalf("expected profile ready after initialization")
	}
	if _, err := os.Stat(compatFile); !os.IsNotExist(err) {
		t.Fatalf("expected compatibility.json removed (zero exemptions), stat err=%v", err)
	}

	// Verify package.json declares exact ordered bundles (dsh-base, dsh-web-app, 2 plugins).
	pkgBytes, err := os.ReadFile(filepath.Join(profileDir, "package.json"))
	if err != nil {
		t.Fatalf("read companion package.json: %v", err)
	}
	var pkgDoc struct {
		DSH struct {
			Profile struct {
				Bundles []string `json:"bundles"`
			} `json:"profile"`
		} `json:"dsh"`
	}
	if err := json.Unmarshal(pkgBytes, &pkgDoc); err != nil {
		t.Fatalf("unmarshal companion package.json: %v", err)
	}
	if len(pkgDoc.DSH.Profile.Bundles) != 4 ||
		pkgDoc.DSH.Profile.Bundles[0] != "@deepseek-ai/dsh-base" ||
		pkgDoc.DSH.Profile.Bundles[1] != "@deepseek-ai/dsh-web-app" ||
		pkgDoc.DSH.Profile.Bundles[2] != "dsh-fish-memory" ||
		pkgDoc.DSH.Profile.Bundles[3] != "dsh-soul-md" {
		t.Fatalf("unexpected companion bundles: %v", pkgDoc.DSH.Profile.Bundles)
	}

	// Verify cordis.patch.yml disables UI/modules/dangerous tools and omits retired engram/heartbeat overlays.
	patchBytes, err := os.ReadFile(filepath.Join(profileDir, "cordis.patch.yml"))
	if err != nil {
		t.Fatalf("read cordis.patch.yml: %v", err)
	}
	patch := string(patchBytes)
	for _, mustContain := range []string{
		"openBrowser: false",
		"- id: modules\n  disabled: true",
		"- id: ui-chat\n  disabled: true",
		"- id: agent-preset-registry\n  config:\n    default: chat",
		"- id: preset-chat\n  config:\n    id: chat",
	} {
		if !strings.Contains(patch, mustContain) {
			t.Fatalf("cordis.patch.yml missing expected clause:\n%s", mustContain)
		}
	}
	for _, mustNotContain := range []string{"tool-bash", "tool-pwsh", "tool-fs", "tool-registry-native", "- id: dsh-engram", "- id: heartbeat"} {
		if strings.Contains(patch, mustNotContain) {
			t.Fatalf("companion preset must not expose %q", mustNotContain)
		}
	}

	// Verify freshly seeded fish-memory-config.json uses the Chinese key `"模式": "workspace"`.
	fishCfgPath := filepath.Join(dshHome, "fish-memory-config.json")
	seededFishRaw, err := os.ReadFile(fishCfgPath)
	if err != nil {
		t.Fatalf("read seeded fish-memory-config.json: %v", err)
	}
	var seededFish map[string]any
	if err := json.Unmarshal(seededFishRaw, &seededFish); err != nil {
		t.Fatalf("unmarshal seeded fish-memory-config.json: %v", err)
	}
	if seededFish["模式"] != "workspace" || seededFish["enabled"] != true {
		t.Fatalf("expected seeded fish-memory-config.json to set 模式=workspace & enabled=true, got %+v", seededFish)
	}
	if _, hasLegacyScope := seededFish["scope"]; hasLegacyScope {
		t.Fatalf("seeded fish-memory-config.json must not write invalid English scope key: %+v", seededFish)
	}

	// Verify legacy `"scope": "workspace"` config self-heals to `"模式": "workspace"` while preserving user sessions.
	if err := os.WriteFile(fishCfgPath, []byte(`{"enabled":true,"scope":"workspace","sessions":{"s1":true},"switchMigrated":true}`), 0o644); err != nil {
		t.Fatalf("write legacy fish config: %v", err)
	}
	prevCalls := len(runner.calls)
	if err := pm.EnsureInitialized(context.Background(), true, nil); err != nil {
		t.Fatalf("second EnsureInitialized failed: %v", err)
	}
	if len(runner.calls) != prevCalls {
		t.Fatalf("expected zero npm calls on idempotent re-run, got %d new calls", len(runner.calls)-prevCalls)
	}
	var healedFish map[string]any
	healedRaw, _ := os.ReadFile(fishCfgPath)
	if err := json.Unmarshal(healedRaw, &healedFish); err != nil {
		t.Fatalf("unmarshal healed fish config: %v", err)
	}
	if healedFish["模式"] != "workspace" {
		t.Fatalf("expected legacy scope config to heal into 模式=workspace, got %+v", healedFish)
	}
	if _, hasScope := healedFish["scope"]; hasScope {
		t.Fatalf("expected legacy scope key to be removed, got %+v", healedFish)
	}
	if sessions, ok := healedFish["sessions"].(map[string]any); !ok || sessions["s1"] != true {
		t.Fatalf("healing fish config must preserve existing user sessions map, got %+v", healedFish)
	}

	// Verify explicit user override `"模式": "session"` is preserved untouched.
	if err := os.WriteFile(fishCfgPath, []byte(`{"enabled":true,"模式":"session","custom":true}`), 0o644); err != nil {
		t.Fatalf("write explicit session-mode fish config: %v", err)
	}
	if err := pm.SyncManagedProfile(); err != nil {
		t.Fatalf("SyncManagedProfile failed: %v", err)
	}
	gotFish, _ := os.ReadFile(fishCfgPath)
	if string(gotFish) != `{"enabled":true,"模式":"session","custom":true}` {
		t.Fatalf("SyncManagedProfile overwrote explicit user fish-memory mode: %q", string(gotFish))
	}

	// Verify cordis.patch.yml includes local-llm compaction modelPolicies and SyncCordisPatch upgrades stale files.
	if !strings.Contains(patch, "provider: local-llm") || !strings.Contains(patch, "headroomTokens: 4096") || !strings.Contains(patch, "maxTokens: 2048") {
		t.Fatalf("expected compaction-basic local-llm modelPolicies in cordis.patch.yml, got:\n%s", patch)
	}
	patchFile := filepath.Join(pm.ProfileDir(), "cordis.patch.yml")
	if err := os.WriteFile(patchFile, []byte("- id: stale\n  disabled: true\n"), 0o644); err != nil {
		t.Fatalf("write stale patch: %v", err)
	}
	if err := pm.SyncCordisPatch(); err != nil {
		t.Fatalf("SyncCordisPatch: %v", err)
	}
	refreshed, _ := os.ReadFile(patchFile)
	if !strings.Contains(string(refreshed), "provider: local-llm") {
		t.Fatalf("expected SyncCordisPatch to refresh stale cordis.patch.yml, got:\n%s", string(refreshed))
	}
}

func disabledIDs(patch string) map[string]bool {
	out := map[string]bool{}
	lines := strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n")
	for i := 0; i+1 < len(lines); i++ {
		if id, ok := strings.CutPrefix(lines[i], "- id: "); ok && strings.TrimSpace(lines[i+1]) == "disabled: true" {
			out[strings.TrimSpace(id)] = true
		}
	}
	return out
}

func TestCompanionCordisPatchWebUIModeOpensOnlyTheBrowserClientGroup(t *testing.T) {
	headless := disabledIDs(buildCompanionCordisPatchYAML(false))
	studio := disabledIDs(buildCompanionCordisPatchYAML(true))

	browserClient := []string{"modules", "client-hmr", "script-realm", "script-realm-iframe", "cordis-client-runner",
		"api-remotes", "locale", "shortcuts",
		"ui-chat", "ui-sidebar", "ui-settings-models", "ui-agent-preset", "ui-plugin-manager", "client-ui-action-cards"}
	for _, id := range browserClient {
		if !headless[id] {
			t.Fatalf("release profile must keep %q disabled", id)
		}
		if studio[id] {
			t.Fatalf("studio profile must enable browser client row %q", id)
		}
	}

	// Host-facing, dev-prompt and telemetry rows stay off in both modes, including UI fronts of disabled services.
	alwaysOff := []string{"harness-dev-context", "desktop-product-telemetry", "product-analytics", "session-telemetry-otel",
		"terminal-controller", "workspace-files", "device-hub", "remote-connection", "cua-runtime", "ui-cua",
		"ui-deliverables", "ui-open-in-app", "directory-picker", "open-in-app"}
	for _, id := range alwaysOff {
		if !headless[id] || !studio[id] {
			t.Fatalf("%q must stay disabled in both modes (headless=%v studio=%v)", id, headless[id], studio[id])
		}
	}

	// Studio mode only ever removes rows; it never disables something the release profile leaves enabled.
	for id := range studio {
		if !headless[id] {
			t.Fatalf("studio mode must not disable %q that release keeps enabled", id)
		}
	}
	if len(studio) >= len(headless) {
		t.Fatalf("studio mode must enable the browser client group (headless=%d studio=%d)", len(headless), len(studio))
	}
}

func TestSyncCordisPatchRewritesWhenWebUIModeChanges(t *testing.T) {
	root := t.TempDir()
	dshHome := filepath.Join(root, "dsh-home")
	profileDir := filepath.Join(dshHome, "profiles", protocol.DSHCompanionProfileName)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(`{"name":"dsh-profile-companion"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	patchPath := filepath.Join(profileDir, "cordis.patch.yml")

	release := NewProfileManager(filepath.Join(root, "rt"), dshHome, filepath.Join(root, "work"), nil, false)
	if err := release.SyncCordisPatch(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(patchPath)
	if !strings.Contains(string(before), "- id: ui-chat\n  disabled: true") {
		t.Fatalf("release patch must disable ui-chat:\n%s", string(before))
	}

	studio := NewProfileManager(filepath.Join(root, "rt"), dshHome, filepath.Join(root, "work"), nil, true)
	if err := studio.SyncCordisPatch(); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(patchPath)
	if strings.Contains(string(after), "- id: ui-chat\n  disabled: true") || !strings.Contains(string(after), "- id: ui-cua\n  disabled: true") {
		t.Fatalf("switching to Studio layout must refresh the patch (ui-chat enabled, ui-cua still disabled):\n%s", string(after))
	}
}

func TestSyncCordisPatchPreservesUserBlocksAcrossWebUIModeToggles(t *testing.T) {
	root := t.TempDir()
	dshHome := filepath.Join(root, "dsh-home")
	profileDir := filepath.Join(dshHome, "profiles", protocol.DSHCompanionProfileName)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(`{"name":"dsh-profile-companion"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	patchPath := filepath.Join(profileDir, "cordis.patch.yml")

	// Seed existing DSH-written user/runtime settings blocks alongside a stale managed block.
	userExisting := strings.Join([]string{
		"- id: modules",
		"  disabled: true",
		"- id: soul-md",
		"  config:",
		"    active: custom-card",
		"    cards:",
		"      custom-card: |",
		"        用户自定义人设内容",
		"- id: llm-pi-ai",
		"  config:",
		"    providers:",
		"      local-llm:",
		"        baseURL: http://127.0.0.1:8081/v1",
		"- id: heartbeat",
		"  config:",
		"    dataDir: 'C:/stale-heartbeat'",
		"",
	}, "\n")
	if err := os.WriteFile(patchPath, []byte(userExisting), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Headless mode sync: keeps soul-md & llm-pi-ai intact, strips retired heartbeat block & disables ui-chat.
	release := NewProfileManager(filepath.Join(root, "rt"), dshHome, filepath.Join(root, "work"), nil, false)
	if err := release.SyncCordisPatch(); err != nil {
		t.Fatalf("release SyncCordisPatch: %v", err)
	}
	headlessBytes, err := os.ReadFile(patchPath)
	if err != nil {
		t.Fatal(err)
	}
	headlessStr := string(headlessBytes)
	for _, want := range []string{
		"- id: soul-md",
		"用户自定义人设内容",
		"- id: llm-pi-ai",
		"baseURL: http://127.0.0.1:8081/v1",
		"- id: ui-chat\n  disabled: true",
	} {
		if !strings.Contains(headlessStr, want) {
			t.Fatalf("headless SyncCordisPatch missing %q in:\n%s", want, headlessStr)
		}
	}
	if strings.Contains(headlessStr, "C:/stale-heartbeat") || strings.Contains(headlessStr, "- id: heartbeat") {
		t.Fatalf("retired heartbeat block was not stripped:\n%s", headlessStr)
	}

	// 2. Toggle to Studio mode: removes managed browser UI disabled rows while STILL preserving soul-md & llm-pi-ai.
	studio := NewProfileManager(filepath.Join(root, "rt"), dshHome, filepath.Join(root, "work"), nil, true)
	if err := studio.SyncCordisPatch(); err != nil {
		t.Fatalf("studio SyncCordisPatch: %v", err)
	}
	studioBytes, err := os.ReadFile(patchPath)
	if err != nil {
		t.Fatal(err)
	}
	studioStr := string(studioBytes)
	if strings.Contains(studioStr, "- id: ui-chat\n  disabled: true") || strings.Contains(studioStr, "- id: modules\n  disabled: true") {
		t.Fatalf("studio SyncCordisPatch left stale browser UI disabled rows behind:\n%s", studioStr)
	}
	for _, want := range []string{
		"- id: soul-md",
		"用户自定义人设内容",
		"- id: llm-pi-ai",
		"- id: ui-cua\n  disabled: true",
	} {
		if !strings.Contains(studioStr, want) {
			t.Fatalf("studio SyncCordisPatch lost %q in:\n%s", want, studioStr)
		}
	}
}

func TestEnsureInitializedPreservesUserCordisBlocksAndHandlesYAMLCommentVariants(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	dshHome := filepath.Join(root, ".dsh-home")
	workDir := filepath.Join(dshHome, "workspace")

	for _, rel := range []string{"node/node.exe", "node/node_modules/npm/bin/npm-cli.js"} {
		p := filepath.Join(rtDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	profileDir := filepath.Join(dshHome, "profiles", protocol.DSHCompanionProfileName)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profileDir, "package.json"), []byte(`{"name":"dsh-profile-companion"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, spec := range protocol.DefaultDSHPlugins() {
		pkgPath := filepath.Join(profileDir, "node_modules", filepath.FromSlash(spec.Package), "package.json")
		if err := os.MkdirAll(filepath.Dir(pkgPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pkgPath, []byte(`{"name":"`+spec.Package+`","version":"`+spec.Version+`"}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Pre-populate cordis.patch.yml with user soul-md/llm-pi-ai blocks + managed block using inline YAML comment & multi-line dash form.
	patchPath := filepath.Join(profileDir, "cordis.patch.yml")
	existing := strings.Join([]string{
		"- id: heartbeat # inline comment must not duplicate managed block",
		"  config:",
		"    dataDir: 'C:/old-hb'",
		"-",
		"    id: 'modules'",
		"    disabled: true",
		"- id: soul-md",
		"  config:",
		"    active: user-custom",
		"    cards:",
		"      user-custom: |",
		"        绝不可被环境补齐覆盖的人设",
		"- id: llm-pi-ai",
		"  config:",
		"    providers:",
		"      my-gw:",
		"        baseURL: https://gw.example.com/v1",
		"- name: custom-nested",
		"  config:",
		"    id: modules",
		"    note: nested-id-must-not-match-managed",
		"",
	}, "\n")
	if err := os.WriteFile(patchPath, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}

	pm := NewProfileManager(rtDir, dshHome, workDir, &stubProfileRunner{}, false)
	if err := pm.EnsureInitialized(context.Background(), true, nil); err != nil {
		t.Fatalf("EnsureInitialized failed: %v", err)
	}

	afterBytes, err := os.ReadFile(patchPath)
	if err != nil {
		t.Fatal(err)
	}
	after := string(afterBytes)
	for _, want := range []string{"绝不可被环境补齐覆盖的人设", "https://gw.example.com/v1", "nested-id-must-not-match-managed"} {
		if !strings.Contains(after, want) {
			t.Fatalf("EnsureInitialized wiped user cordis block (%q):\n%s", want, after)
		}
	}
	if strings.Contains(after, "C:/old-hb") {
		t.Fatalf("EnsureInitialized failed to replace managed heartbeat block with inline comment:\n%s", after)
	}
	if strings.Count(after, "- id: modules") != 1 {
		t.Fatalf("expected exactly 1 top-level managed modules block, got:\n%s", after)
	}
}

func TestProfileManagerInstallPluginsSystemProxyFallback(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	dshHome := filepath.Join(root, ".dsh-home")
	workDir := filepath.Join(dshHome, "workspace")

	for _, rel := range []string{"node/node.exe", "node/node_modules/npm/bin/npm-cli.js"} {
		p := filepath.Join(rtDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	attempt := 0
	runner := &stubProfileRunner{
		fn: func(_ context.Context, env []string, dir, _ string, args ...string) ([]byte, error) {
			attempt++
			if attempt == 1 {
				if sysproxy.EnvValue(env, "HTTPS_PROXY") != "" || sysproxy.EnvValue(env, "HTTP_PROXY") != "" {
					t.Errorf("domestic npmmirror plugin install must not inject system proxy, env=%v", env)
				}
				return []byte("npmmirror timeout"), errors.New("exit status 1")
			}
			for _, a := range args {
				if strings.HasPrefix(a, "--registry=") {
					t.Errorf("official fallback attempt must not pass --registry=, args=%v", args)
				}
			}
			if sysproxy.EnvValue(env, "HTTPS_PROXY") != "http://127.0.0.1:7897" ||
				sysproxy.EnvValue(env, "HTTP_PROXY") != "http://127.0.0.1:7897" {
				t.Errorf("official plugin install fallback must inject Windows system proxy, env=%v", env)
			}
			if np := sysproxy.EnvValue(env, "NO_PROXY"); !strings.Contains(np, "::1") || !strings.Contains(np, "10.0.0.0/8") || !strings.Contains(np, ".corp.local") {
				t.Errorf("expected merged NO_PROXY with ::1 and ProxyOverride, got %q", np)
			}
			for _, spec := range protocol.DefaultDSHPlugins() {
				pkgPath := filepath.Join(dir, "node_modules", filepath.FromSlash(spec.Package), "package.json")
				if err := os.MkdirAll(filepath.Dir(pkgPath), 0o755); err != nil {
					return nil, err
				}
				if err := os.WriteFile(pkgPath, []byte(`{"name":"`+spec.Package+`","version":"`+spec.Version+`"}`), 0o644); err != nil {
					return nil, err
				}
			}
			return []byte("added 5 packages"), nil
		},
	}

	pm := NewProfileManager(rtDir, dshHome, workDir, runner, false)
	pm.SetSystemProxyLookup(func() sysproxy.Config {
		return sysproxy.Config{
			Enabled:  true,
			Server:   "127.0.0.1:7897",
			Override: "localhost;10.0.0.0/8;*.corp.local;<local>",
		}
	})

	if err := pm.EnsureInitialized(context.Background(), true, nil); err != nil {
		t.Fatalf("EnsureInitialized fallback failed: %v", err)
	}
	if attempt != 2 {
		t.Fatalf("expected 2 npm attempts (mirror then official fallback), got %d", attempt)
	}
	if !pm.IsReady() {
		t.Fatalf("expected profile ready after fallback install")
	}
}

func TestCleanStaleLocksRemovesOrphanLocksOnly(t *testing.T) {
	root := t.TempDir()
	dshHome := filepath.Join(root, "dsh-home")
	profileDir := filepath.Join(dshHome, "profiles", protocol.DSHCompanionProfileName)
	if err := os.MkdirAll(profileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	staleCredLock := filepath.Join(dshHome, ".credentials.yaml.lock")
	staleProfLock := filepath.Join(profileDir, "settings.yaml.lock")
	keepCred := filepath.Join(dshHome, ".credentials.yaml")
	keepPkgLock := filepath.Join(profileDir, "package-lock.json")
	for _, f := range []string{staleCredLock, staleProfLock, keepCred, keepPkgLock} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	pm := NewProfileManager(filepath.Join(root, "rt"), dshHome, filepath.Join(root, "work"), nil, false)
	removed := pm.CleanStaleLocks()
	if len(removed) != 2 {
		t.Fatalf("expected 2 stale locks removed, got %d: %v", len(removed), removed)
	}
	for _, gone := range []string{staleCredLock, staleProfLock} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed", gone)
		}
	}
	for _, kept := range []string{keepCred, keepPkgLock} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("expected %s to be preserved: %v", kept, err)
		}
	}
}
