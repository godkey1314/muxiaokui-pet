package bundle

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"muxiaokui-companion/internal/protocol"
)

type stubPluginConfigStore struct {
	mu        sync.Mutex
	cfg       protocol.BundlePluginConfig
	found     bool
	exportErr error
	applyErr  error
	applied   []protocol.BundlePluginConfig
}

func (s *stubPluginConfigStore) ExportPluginConfig(_ context.Context) (protocol.BundlePluginConfig, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exportErr != nil {
		return protocol.BundlePluginConfig{}, false, s.exportErr
	}
	return s.cfg, s.found, nil
}

func (s *stubPluginConfigStore) ApplyPluginConfig(_ context.Context, cfg protocol.BundlePluginConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.applyErr != nil {
		return s.applyErr
	}
	s.applied = append(s.applied, cfg)
	return nil
}

func (s *stubPluginConfigStore) set(cfg protocol.BundlePluginConfig, found bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = cfg
	s.found = found
}

func (s *stubPluginConfigStore) appliedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.applied)
}

func (s *stubPluginConfigStore) lastApplied() protocol.BundlePluginConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.applied) == 0 {
		return protocol.BundlePluginConfig{}
	}
	return s.applied[len(s.applied)-1]
}

func newPluginBundleEnv(t *testing.T, plugins PluginConfigStore) *testBundleEnv {
	t.Helper()
	env := newTestBundleEnv(t, true, true)
	env.svc = NewService(env.live2d, env.petAssets, env.packs, env.minigames, env.personas, plugins, env.store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return env
}

func fpBool(v bool) *bool { return &v }

func writeTestZip(t *testing.T, name string, entries map[string][]byte) string {
	t.Helper()
	zipPath := filepath.Join(t.TempDir(), name)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for entryName, data := range entries {
		if err := writeZipBytes(zw, entryName, data); err != nil {
			t.Fatalf("write zip entry %s: %v", entryName, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write zip file: %v", err)
	}
	return zipPath
}

func pluginOnlyZip(t *testing.T, fishConfig string) string {
	t.Helper()
	manifest := protocol.BundleManifest{SchemaVersion: protocol.BundleSchemaVersion, Includes: []string{protocol.BundleFolderDSHPlugins}}
	manifestRaw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return writeTestZip(t, "plugin-only.zip", map[string][]byte{
		manifestFileName: append(manifestRaw, '\n'),
		protocol.BundleFolderDSHPlugins + "/" + fishMemoryConfigFileName: []byte(fishConfig),
	})
}

func copyZipWithEntries(t *testing.T, srcZip string, extra map[string][]byte) string {
	t.Helper()
	zr, err := zip.OpenReader(srcZip)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if err := copySingleZipEntry(zw, f, f.Name); err != nil {
			t.Fatalf("copy %s: %v", f.Name, err)
		}
	}
	for name, data := range extra {
		if err := writeZipBytes(zw, name, data); err != nil {
			t.Fatalf("write extra %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "rewritten.zip")
	if err := os.WriteFile(out, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestParseFishMemoryConfigValidation(t *testing.T) {
	valid := `{
		"全局开关": false,
		"模式": "workspace",
		"userPronoun": " 她 ",
		"selfPronoun": "本小姐",
		"policy": {"threshold": 0.25, "maxItems": 8, "补上文": 1}
	}`
	fm, err := parseFishMemoryConfig([]byte(valid))
	if err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if fm.GlobalSwitch == nil || *fm.GlobalSwitch || fm.Mode != "workspace" || fm.UserPronoun != "她" || fm.SelfPronoun != "本小姐" {
		t.Fatalf("unexpected parsed fields: %+v", fm)
	}
	wantPolicy := map[string]float64{"threshold": 0.25, "maxItems": 8, "补上文": 1}
	if !reflect.DeepEqual(fm.Policy, wantPolicy) {
		t.Fatalf("policy = %v, want %v", fm.Policy, wantPolicy)
	}

	maxRunes := "一二三四五六七八九十一二三四五六"
	if fm, err := parseFishMemoryConfig([]byte(`{"selfPronoun":"` + maxRunes + `"}`)); err != nil || fm.SelfPronoun != maxRunes {
		t.Fatalf("16-rune pronoun must be accepted, got fm=%+v err=%v", fm, err)
	}

	invalid := map[string]string{
		"empty object":        `{}`,
		"array":               `[]`,
		"null":                `null`,
		"not json":            `{oops`,
		"unknown field":       `{"modle":"workspace"}`,
		"switch null":         `{"全局开关": null}`,
		"switch string":       `{"全局开关": "true"}`,
		"switch number":       `{"全局开关": 1}`,
		"mode bad value":      `{"模式": "global"}`,
		"mode null":           `{"模式": null}`,
		"mode number":         `{"模式": 1}`,
		"user pronoun empty":  `{"userPronoun": "   "}`,
		"self pronoun number": `{"selfPronoun": 123}`,
		"pronoun too long":    `{"selfPronoun": "一二三四五六七八九十一二三四五六七"}`,
		"policy null":         `{"policy": null}`,
		"policy array":        `{"policy": []}`,
		"policy empty":        `{"policy": {}}`,
		"policy unknown key":  `{"policy": {"unknownKey": 1}}`,
		"policy null value":   `{"policy": {"threshold": null}}`,
		"policy string value": `{"policy": {"threshold": "0.3"}}`,
		"policy bool value":   `{"policy": {"threshold": true}}`,
	}
	for name, raw := range invalid {
		if _, err := parseFishMemoryConfig([]byte(raw)); !errors.Is(err, ErrInvalidBundle) {
			t.Errorf("%s: expected ErrInvalidBundle, got %v", name, err)
		} else if !strings.Contains(err.Error(), "dsh-plugins/"+fishMemoryConfigFileName) {
			t.Errorf("%s: error should name dsh-plugins/%s, got %v", name, fishMemoryConfigFileName, err)
		}
	}
}

func TestReadPluginConfigFromDir(t *testing.T) {
	t.Run("missing dir", func(t *testing.T) {
		if _, err := readPluginConfigFromDir(filepath.Join(t.TempDir(), "absent")); !errors.Is(err, ErrInvalidBundle) {
			t.Fatalf("expected ErrInvalidBundle, got %v", err)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		if _, err := readPluginConfigFromDir(t.TempDir()); !errors.Is(err, ErrInvalidBundle) {
			t.Fatalf("expected ErrInvalidBundle, got %v", err)
		}
	})
	t.Run("file is directory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, fishMemoryConfigFileName), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := readPluginConfigFromDir(dir); !errors.Is(err, ErrInvalidBundle) {
			t.Fatalf("expected ErrInvalidBundle, got %v", err)
		}
	})
	t.Run("valid", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, fishMemoryConfigFileName), []byte(`{"模式":"workspace","policy":{"threshold":0.2}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := readPluginConfigFromDir(dir)
		if err != nil || cfg.FishMemory == nil || cfg.FishMemory.Mode != "workspace" || cfg.FishMemory.Policy["threshold"] != 0.2 {
			t.Fatalf("unexpected cfg=%+v err=%v", cfg, err)
		}
	})
}

func TestFishMemoryConfigChanged(t *testing.T) {
	cases := []struct {
		name   string
		local  *protocol.BundleFishMemoryConfig
		remote *protocol.BundleFishMemoryConfig
		want   bool
	}{
		{name: "nil remote", local: nil, remote: nil, want: false},
		{name: "empty remote", local: nil, remote: &protocol.BundleFishMemoryConfig{}, want: false},
		{
			name:   "effective defaults match empty local",
			local:  nil,
			remote: &protocol.BundleFishMemoryConfig{GlobalSwitch: fpBool(true), Mode: "session", UserPronoun: "ta", SelfPronoun: "我"},
			want:   false,
		},
		{name: "switch differs", local: nil, remote: &protocol.BundleFishMemoryConfig{GlobalSwitch: fpBool(false)}, want: true},
		{name: "mode differs from default", local: nil, remote: &protocol.BundleFishMemoryConfig{Mode: "workspace"}, want: true},
		{name: "user pronoun differs from default", local: nil, remote: &protocol.BundleFishMemoryConfig{UserPronoun: "她"}, want: true},
		{name: "self pronoun differs from default", local: nil, remote: &protocol.BundleFishMemoryConfig{SelfPronoun: "本小姐"}, want: true},
		{
			name:   "same mode",
			local:  &protocol.BundleFishMemoryConfig{Mode: "workspace"},
			remote: &protocol.BundleFishMemoryConfig{Mode: "workspace"},
			want:   false,
		},
		{
			name:   "mode mismatch",
			local:  &protocol.BundleFishMemoryConfig{Mode: "workspace"},
			remote: &protocol.BundleFishMemoryConfig{Mode: "session"},
			want:   true,
		},
		{
			name:   "policy subset equal",
			local:  &protocol.BundleFishMemoryConfig{Policy: map[string]float64{"threshold": 0.3, "maxItems": 6}},
			remote: &protocol.BundleFishMemoryConfig{Policy: map[string]float64{"threshold": 0.3}},
			want:   false,
		},
		{
			name:   "policy value mismatch",
			local:  &protocol.BundleFishMemoryConfig{Policy: map[string]float64{"threshold": 0.3}},
			remote: &protocol.BundleFishMemoryConfig{Policy: map[string]float64{"threshold": 0.25}},
			want:   true,
		},
		{
			name:   "policy missing locally",
			local:  &protocol.BundleFishMemoryConfig{Policy: map[string]float64{"threshold": 0.3}},
			remote: &protocol.BundleFishMemoryConfig{Policy: map[string]float64{"threshold": 0.3, "maxItems": 8}},
			want:   true,
		},
		{
			name:   "local policy nil",
			local:  &protocol.BundleFishMemoryConfig{},
			remote: &protocol.BundleFishMemoryConfig{Policy: map[string]float64{"threshold": 0.3}},
			want:   true,
		},
	}
	for _, tc := range cases {
		if got := fishMemoryConfigChanged(tc.local, tc.remote); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestExportBundlePluginConfig(t *testing.T) {
	ctx := context.Background()

	t.Run("empty selection lists plugin config", func(t *testing.T) {
		env := newPluginBundleEnv(t, &stubPluginConfigStore{found: true})
		_, err := env.svc.ExportBundle(ctx, protocol.BundleExportRequest{}, io.Discard)
		if !errors.Is(err, ErrEmptyExportSelection) || !strings.Contains(err.Error(), "插件配置") {
			t.Fatalf("expected ErrEmptyExportSelection mentioning 插件配置, got %v", err)
		}
	})

	t.Run("nil store", func(t *testing.T) {
		env := newTestBundleEnv(t, true, true)
		_, err := env.svc.ExportBundle(ctx, protocol.BundleExportRequest{IncludePluginConfig: true}, io.Discard)
		if !errors.Is(err, ErrDSHNotInstalled) {
			t.Fatalf("expected ErrDSHNotInstalled, got %v", err)
		}
	})

	t.Run("not found", func(t *testing.T) {
		env := newPluginBundleEnv(t, &stubPluginConfigStore{found: false})
		_, err := env.svc.ExportBundle(ctx, protocol.BundleExportRequest{IncludePluginConfig: true}, io.Discard)
		if !errors.Is(err, ErrPluginConfigNotFound) || !strings.Contains(err.Error(), "fish-memory-config.json") {
			t.Fatalf("expected ErrPluginConfigNotFound naming config file, got %v", err)
		}
	})

	t.Run("store error propagates", func(t *testing.T) {
		boom := errors.New("boom")
		env := newPluginBundleEnv(t, &stubPluginConfigStore{found: true, exportErr: boom})
		if _, err := env.svc.ExportBundle(ctx, protocol.BundleExportRequest{IncludePluginConfig: true}, io.Discard); !errors.Is(err, boom) {
			t.Fatalf("expected store error, got %v", err)
		}
	})

	t.Run("writes dsh-plugins folder", func(t *testing.T) {
		store := &stubPluginConfigStore{found: true, cfg: protocol.BundlePluginConfig{FishMemory: &protocol.BundleFishMemoryConfig{
			GlobalSwitch: fpBool(false),
			Mode:         "workspace",
			UserPronoun:  "ta",
			SelfPronoun:  "我",
			Policy:       map[string]float64{"threshold": 0.25, "maxItems": 8},
		}}}
		env := newPluginBundleEnv(t, store)
		zipPath := filepath.Join(t.TempDir(), "plugin.zip")
		f, err := os.Create(zipPath)
		if err != nil {
			t.Fatal(err)
		}
		manifest, err := env.svc.ExportBundle(ctx, protocol.BundleExportRequest{IncludePluginConfig: true}, f)
		_ = f.Close()
		if err != nil {
			t.Fatalf("ExportBundle: %v", err)
		}
		if !reflect.DeepEqual(manifest.Includes, []string{protocol.BundleFolderDSHPlugins}) || manifest.Name != "companion-bundle" {
			t.Fatalf("unexpected manifest: %+v", manifest)
		}
		zr, err := zip.OpenReader(zipPath)
		if err != nil {
			t.Fatal(err)
		}
		defer zr.Close()
		var entry *zip.File
		for _, zf := range zr.File {
			if zf.Name == protocol.BundleFolderDSHPlugins+"/"+fishMemoryConfigFileName {
				entry = zf
			}
		}
		if entry == nil {
			t.Fatal("zip missing dsh-plugins/fish-memory-config.json")
		}
		rc, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasSuffix(raw, []byte("\n")) {
			t.Fatalf("config entry should end with newline: %q", raw)
		}
		var parsed protocol.BundleFishMemoryConfig
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("unmarshal exported config: %v (%s)", err, raw)
		}
		if parsed.GlobalSwitch == nil || *parsed.GlobalSwitch || parsed.Mode != "workspace" || parsed.UserPronoun != "ta" || parsed.SelfPronoun != "我" {
			t.Fatalf("unexpected exported config: %+v", parsed)
		}
		if !reflect.DeepEqual(parsed.Policy, map[string]float64{"threshold": 0.25, "maxItems": 8}) {
			t.Fatalf("unexpected exported policy: %v", parsed.Policy)
		}
		if strings.Contains(string(raw), "sessions") || strings.Contains(string(raw), "selfNames") || strings.Contains(string(raw), "ownerNames") {
			t.Fatalf("portable config must not contain machine-local keys: %s", raw)
		}
	})
}

func TestImportBundlePluginConfigFolder(t *testing.T) {
	ctx := context.Background()
	fishCfg := `{"全局开关": true, "模式": "workspace", "userPronoun": "ta", "selfPronoun": "我", "policy": {"threshold": 0.25, "maxItems": 8}}`

	t.Run("applies into store", func(t *testing.T) {
		store := &stubPluginConfigStore{}
		env := newPluginBundleEnv(t, store)
		res, err := env.svc.ImportBundle(ctx, pluginOnlyZip(t, fishCfg), ImportOptions{})
		if err != nil {
			t.Fatalf("ImportBundle: %v", err)
		}
		if res.DetectedFormat != "bundle" || !reflect.DeepEqual(res.Includes, []string{protocol.BundleFolderDSHPlugins}) {
			t.Fatalf("unexpected result: %+v", res)
		}
		if len(res.Warnings) != 0 {
			t.Fatalf("unexpected warnings: %v", res.Warnings)
		}
		if store.appliedCount() != 1 {
			t.Fatalf("expected 1 apply call, got %d", store.appliedCount())
		}
		got := store.lastApplied().FishMemory
		if got == nil || got.GlobalSwitch == nil || !*got.GlobalSwitch || got.Mode != "workspace" || got.UserPronoun != "ta" || got.SelfPronoun != "我" {
			t.Fatalf("unexpected applied config: %+v", got)
		}
		if !reflect.DeepEqual(got.Policy, map[string]float64{"threshold": 0.25, "maxItems": 8}) {
			t.Fatalf("unexpected applied policy: %v", got.Policy)
		}
	})

	t.Run("nil store warns and skips", func(t *testing.T) {
		env := newTestBundleEnv(t, true, true)
		res, err := env.svc.ImportBundle(ctx, pluginOnlyZip(t, fishCfg), ImportOptions{})
		if err != nil {
			t.Fatalf("ImportBundle: %v", err)
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "插件配置服务") {
			t.Fatalf("expected skipped warning, got %v", res.Warnings)
		}
		if !reflect.DeepEqual(res.Includes, []string{protocol.BundleFolderDSHPlugins}) {
			t.Fatalf("unexpected includes: %v", res.Includes)
		}
	})

	t.Run("invalid config rejected before any apply", func(t *testing.T) {
		store := &stubPluginConfigStore{}
		env := newPluginBundleEnv(t, store)
		bad := pluginOnlyZip(t, `{"模式":"workspace","policy":{"evilKey":1}}`)
		if _, err := env.svc.ImportBundle(ctx, bad, ImportOptions{}); !errors.Is(err, ErrInvalidBundle) {
			t.Fatalf("expected ErrInvalidBundle, got %v", err)
		}
		if store.appliedCount() != 0 {
			t.Fatalf("invalid config must not reach store, got %d applies", store.appliedCount())
		}
	})

	t.Run("apply failure rolls back new live2d", func(t *testing.T) {
		src := newTestBundleEnv(t, true, true)
		seedMinimalLive2DModel(t, filepath.Join(src.root, "live2d"), "local-rb", "回滚模型")
		baseZip := filepath.Join(t.TempDir(), "base.zip")
		f, err := os.Create(baseZip)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := src.svc.ExportBundle(ctx, protocol.BundleExportRequest{Live2DModelID: "local-rb"}, f); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
		fullZip := copyZipWithEntries(t, baseZip, map[string][]byte{
			protocol.BundleFolderDSHPlugins + "/" + fishMemoryConfigFileName: []byte(fishCfg),
		})
		store := &stubPluginConfigStore{applyErr: errors.New("plugin apply failed")}
		dst := newPluginBundleEnv(t, store)
		_, err = dst.svc.ImportBundle(ctx, fullZip, ImportOptions{})
		if err == nil || !strings.Contains(err.Error(), "plugin apply failed") {
			t.Fatalf("expected plugin apply failure, got %v", err)
		}
		if _, gErr := dst.live2d.GetModelView(ctx, "local-rb"); gErr == nil {
			t.Fatal("newly imported live2d model should be rolled back after plugin apply failure")
		}
	})
}

func TestIncrementalPluginConfigPreviewAndApply(t *testing.T) {
	ctx := context.Background()
	zipPath := pluginOnlyZip(t, `{"模式":"workspace","userPronoun":"ta","selfPronoun":"我","policy":{"threshold":0.25}}`)

	t.Run("preview changed flag and warnings", func(t *testing.T) {
		store := &stubPluginConfigStore{found: true, cfg: protocol.BundlePluginConfig{FishMemory: &protocol.BundleFishMemoryConfig{
			GlobalSwitch: fpBool(true), Mode: "workspace", UserPronoun: "ta", SelfPronoun: "我",
			Policy: map[string]float64{"threshold": 0.3},
		}}}
		env := newPluginBundleEnv(t, store)
		pv, err := env.svc.PreviewBundle(ctx, zipPath)
		if err != nil {
			t.Fatalf("PreviewBundle: %v", err)
		}
		if pv.Plugins == nil || pv.Plugins.FishMemory == nil || !pv.Plugins.FishMemory.Changed {
			t.Fatalf("expected changed plugin config, got %+v", pv.Plugins)
		}
		if len(pv.Warnings) != 0 {
			t.Fatalf("unexpected warnings: %v", pv.Warnings)
		}

		store.set(protocol.BundlePluginConfig{FishMemory: &protocol.BundleFishMemoryConfig{
			GlobalSwitch: fpBool(true), Mode: "workspace", UserPronoun: "ta", SelfPronoun: "我",
			Policy: map[string]float64{"threshold": 0.25, "maxItems": 6},
		}}, true)
		pv, err = env.svc.PreviewBundle(ctx, zipPath)
		if err != nil {
			t.Fatalf("PreviewBundle unchanged: %v", err)
		}
		if pv.Plugins == nil || pv.Plugins.FishMemory == nil || pv.Plugins.FishMemory.Changed {
			t.Fatalf("expected unchanged plugin config, got %+v", pv.Plugins)
		}

		store.set(protocol.BundlePluginConfig{}, false)
		pv, err = env.svc.PreviewBundle(ctx, zipPath)
		if err != nil {
			t.Fatalf("PreviewBundle not found: %v", err)
		}
		if pv.Plugins == nil || pv.Plugins.FishMemory == nil || !pv.Plugins.FishMemory.Changed {
			t.Fatalf("missing local config must be reported as changed, got %+v", pv.Plugins)
		}
	})

	t.Run("preview nil store warns", func(t *testing.T) {
		env := newTestBundleEnv(t, true, true)
		pv, err := env.svc.PreviewBundle(ctx, zipPath)
		if err != nil {
			t.Fatalf("PreviewBundle: %v", err)
		}
		if pv.Plugins == nil || pv.Plugins.FishMemory == nil || pv.Plugins.FishMemory.Changed {
			t.Fatalf("nil store should leave Changed false, got %+v", pv.Plugins)
		}
		if len(pv.Warnings) != 1 || !strings.Contains(pv.Warnings[0], "插件配置") {
			t.Fatalf("expected nil-store warning, got %v", pv.Warnings)
		}
	})

	t.Run("invalid plugin payload fails preview", func(t *testing.T) {
		env := newPluginBundleEnv(t, &stubPluginConfigStore{})
		bad := pluginOnlyZip(t, `{"模式":"nope"}`)
		if _, err := env.svc.PreviewBundle(ctx, bad); !errors.Is(err, ErrInvalidBundle) {
			t.Fatalf("expected ErrInvalidBundle, got %v", err)
		}
	})

	t.Run("selection helpers", func(t *testing.T) {
		if selectionEmpty(protocol.BundleSelection{Plugins: true}) {
			t.Fatal("plugins selection must not be considered empty")
		}
		if !selectionEmpty(protocol.BundleSelection{}) {
			t.Fatal("empty selection should stay empty")
		}
		if sel := defaultSelectionFromPreview(protocol.BundlePreviewResponse{Plugins: &protocol.BundlePreviewPlugins{FishMemory: &protocol.BundlePreviewPluginConfig{Changed: true}}}); !sel.Plugins {
			t.Fatal("changed plugin config must be selected by default")
		}
		if sel := defaultSelectionFromPreview(protocol.BundlePreviewResponse{Plugins: &protocol.BundlePreviewPlugins{FishMemory: &protocol.BundlePreviewPluginConfig{Changed: false}}}); sel.Plugins {
			t.Fatal("unchanged plugin config must not be selected by default")
		}
		if sel := defaultSelectionFromPreview(protocol.BundlePreviewResponse{Plugins: &protocol.BundlePreviewPlugins{}}); sel.Plugins {
			t.Fatal("preview without fish-memory must not select plugins")
		}
		if sel := defaultSelectionFromPreview(protocol.BundlePreviewResponse{}); sel.Plugins {
			t.Fatal("preview without plugins must not select plugins")
		}
		dst := protocol.BundleAppliedSummary{}
		mergeAppliedSummary(&dst, protocol.BundleAppliedSummary{PluginsApplied: true})
		if !dst.PluginsApplied {
			t.Fatal("mergeAppliedSummary must carry PluginsApplied")
		}
	})

	t.Run("default selection applies when selection nil", func(t *testing.T) {
		store := &stubPluginConfigStore{found: true, cfg: protocol.BundlePluginConfig{FishMemory: &protocol.BundleFishMemoryConfig{
			GlobalSwitch: fpBool(true), Mode: "session", UserPronoun: "ta", SelfPronoun: "我",
		}}}
		env := newPluginBundleEnv(t, store)
		res, err := env.svc.ImportBundleIncremental(ctx, zipPath, IncrementalImportOptions{})
		if err != nil {
			t.Fatalf("ImportBundleIncremental: %v", err)
		}
		if res.Applied == nil || !res.Applied.PluginsApplied {
			t.Fatalf("expected PluginsApplied=true, got %+v", res.Applied)
		}
		if store.appliedCount() != 1 {
			t.Fatalf("expected 1 apply, got %d", store.appliedCount())
		}
		if !reflect.DeepEqual(res.Includes, []string{protocol.BundleFolderDSHPlugins}) {
			t.Fatalf("unexpected includes: %v", res.Includes)
		}
	})

	t.Run("explicit selection only applies plugins", func(t *testing.T) {
		store := &stubPluginConfigStore{found: true, cfg: protocol.BundlePluginConfig{}}
		env := newPluginBundleEnv(t, store)
		res, err := env.svc.ImportBundleIncremental(ctx, zipPath, IncrementalImportOptions{Selection: &protocol.BundleSelection{Persona: true}})
		if err != nil {
			t.Fatalf("ImportBundleIncremental: %v", err)
		}
		if store.appliedCount() != 0 || res.Applied == nil || res.Applied.PluginsApplied || len(res.Includes) != 0 {
			t.Fatalf("plugins must not apply when not selected: res=%+v applies=%d", res, store.appliedCount())
		}
		if _, err := env.svc.ImportBundleIncremental(ctx, zipPath, IncrementalImportOptions{Selection: &protocol.BundleSelection{}}); !errors.Is(err, ErrInvalidBundle) {
			t.Fatalf("expected ErrInvalidBundle for empty selection, got %v", err)
		}
		if _, err := env.svc.ImportBundleIncremental(ctx, zipPath, IncrementalImportOptions{Selection: &protocol.BundleSelection{Plugins: true}}); err != nil {
			t.Fatalf("explicit plugins selection: %v", err)
		}
		if store.appliedCount() != 1 {
			t.Fatalf("expected 1 apply after explicit selection, got %d", store.appliedCount())
		}
	})

	t.Run("nil store warns in incremental", func(t *testing.T) {
		env := newTestBundleEnv(t, true, true)
		res, err := env.svc.ImportBundleIncremental(ctx, zipPath, IncrementalImportOptions{Selection: &protocol.BundleSelection{Plugins: true}})
		if err != nil {
			t.Fatalf("ImportBundleIncremental: %v", err)
		}
		if res.Applied == nil || res.Applied.PluginsApplied {
			t.Fatalf("nil store must not report PluginsApplied, got %+v", res.Applied)
		}
		if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "插件配置服务") {
			t.Fatalf("expected skipped warning, got %v", res.Warnings)
		}
		if !reflect.DeepEqual(res.Includes, []string{protocol.BundleFolderDSHPlugins}) {
			t.Fatalf("unexpected includes: %v", res.Includes)
		}
	})
}

func TestPluginOnlyZipWithoutManifestRootPreserved(t *testing.T) {
	ctx := context.Background()
	store := &stubPluginConfigStore{}
	env := newPluginBundleEnv(t, store)
	zipPath := writeTestZip(t, "plugins-folder.zip", map[string][]byte{
		protocol.BundleFolderDSHPlugins + "/" + fishMemoryConfigFileName: []byte(`{"全局开关": false, "模式": "workspace"}`),
	})
	pv, err := env.svc.PreviewBundle(ctx, zipPath)
	if err != nil {
		t.Fatalf("PreviewBundle: %v", err)
	}
	if pv.Plugins == nil || pv.Plugins.FishMemory == nil || !pv.Plugins.FishMemory.Changed {
		t.Fatalf("dsh-plugins root must be preserved and previewed as changed, got %+v", pv.Plugins)
	}
	res, err := env.svc.ImportBundle(ctx, zipPath, ImportOptions{})
	if err != nil {
		t.Fatalf("ImportBundle: %v", err)
	}
	if store.appliedCount() != 1 || !reflect.DeepEqual(res.Includes, []string{protocol.BundleFolderDSHPlugins}) {
		t.Fatalf("expected plugin config applied, applies=%d includes=%v", store.appliedCount(), res.Includes)
	}
	last := store.lastApplied()
	if last.FishMemory == nil || last.FishMemory.GlobalSwitch == nil || *last.FishMemory.GlobalSwitch || last.FishMemory.Mode != "workspace" {
		t.Fatalf("unexpected applied config: %+v", last.FishMemory)
	}
}
