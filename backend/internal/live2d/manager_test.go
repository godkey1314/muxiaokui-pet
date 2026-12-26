package live2d

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

func createMinimalLive2DDir(t *testing.T, dir, prefix string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "textures"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "expressions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "motions"), 0o755); err != nil {
		t.Fatal(err)
	}
	modelJSON := `{
  "Version": 3,
  "FileReferences": {
    "Moc": "` + prefix + `.moc3",
    "Textures": ["textures/tex_00.png"],
    "Expressions": [
      {"Name": "smile", "File": "expressions/smile.exp3.json"}
    ],
    "Motions": {
      "Idle": [{"File": "motions/idle_01.motion3.json"}],
      "TapHead": [{"File": "motions/tap_01.motion3.json"}]
    }
  },
  "Groups": [
    {"Target": "Parameter", "Name": "LipSync", "Ids": ["ParamA", "ParamMouthOpenY"]}
  ]
}`
	files := map[string][]byte{
		prefix + ".model3.json":        []byte(modelJSON),
		prefix + ".moc3":               []byte("MOC3fakebinarypayload"),
		"textures/tex_00.png":          []byte("\x89PNG\r\n\x1a\nfake"),
		"expressions/smile.exp3.json":  []byte(`{"Type":"Live2D Expression"}`),
		"motions/idle_01.motion3.json": []byte(`{"Version":3}`),
		"motions/tap_01.motion3.json":  []byte(`{"Version":3}`),
	}
	for rel, data := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func buildTestZip(t *testing.T, entries map[string][]byte) string {
	t.Helper()
	zipPath := filepath.Join(t.TempDir(), "model.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return zipPath
}

func TestManagerLifecycleAndSQLitePersistence(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	rootDir := filepath.Join(tmp, "live2d")
	createMinimalLive2DDir(t, filepath.Join(rootDir, DefaultModelID), "muxiaokui_sit")

	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer st.Close()

	mgr := NewManager(rootDir, st)

	list, err := mgr.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if list.ActiveModelID != DefaultModelID || len(list.Items) != 1 {
		t.Fatalf("unexpected initial list: active=%q len=%d", list.ActiveModelID, len(list.Items))
	}
	builtin := list.Items[0]
	if !builtin.Builtin || !builtin.Active || builtin.EntryFile != "muxiaokui_sit.model3.json" {
		t.Fatalf("unexpected builtin muxiaokui metadata: %+v", builtin)
	}
	if len(builtin.Expressions) != 1 || builtin.Expressions[0] != "smile" {
		t.Fatalf("unexpected expressions: %v", builtin.Expressions)
	}
	if len(builtin.MotionGroups) != 2 || builtin.MotionGroups[0] != "Idle" || builtin.MotionGroups[1] != "TapHead" {
		t.Fatalf("unexpected motion groups: %v", builtin.MotionGroups)
	}
	if len(builtin.LipSyncParams) != 2 || builtin.LipSyncParams[0] != "ParamA" {
		t.Fatalf("unexpected lipSync params: %v", builtin.LipSyncParams)
	}

	// Built-in model allows updating display prefs (persisted in SQLite) but forbids renaming or deleting.
	disp := protocol.Live2DDisplayConfig{Scale: 1.35, OffsetX: -0.12, OffsetY: 0.08}
	updatedBuiltin, err := mgr.UpdateModel(ctx, DefaultModelID, protocol.UpdateLive2DModelRequest{Display: &disp})
	if err != nil {
		t.Fatalf("UpdateModel display on builtin: %v", err)
	}
	if updatedBuiltin.Display.Scale != 1.35 || updatedBuiltin.Display.OffsetX != -0.12 {
		t.Fatalf("display pref not persisted: %+v", updatedBuiltin.Display)
	}
	badName := "Hack"
	if _, err := mgr.UpdateModel(ctx, DefaultModelID, protocol.UpdateLive2DModelRequest{Name: &badName}); !errors.Is(err, ErrBuiltinReadOnly) {
		t.Fatalf("expected ErrBuiltinReadOnly renaming builtin, got %v", err)
	}
	if _, err := mgr.DeleteModel(ctx, DefaultModelID); !errors.Is(err, ErrBuiltinReadOnly) {
		t.Fatalf("expected ErrBuiltinReadOnly deleting builtin, got %v", err)
	}

	// Import a wrapped-folder Live2D zip (plus macOS junk entries) and activate it.
	zipPath := buildTestZip(t, map[string][]byte{
		"__MACOSX/._junk":                 []byte("junk"),
		"KoiPack/Koi.model3.json":         []byte(`{"Version":3,"FileReferences":{"Moc":"Koi.moc3","Textures":["Koi.2048/texture_00.png"]},"Groups":[{"Target":"Parameter","Name":"LipSync","Ids":["ParamMouthOpenY"]}]}`),
		"KoiPack/Koi.moc3":                []byte("MOC3koi"),
		"KoiPack/Koi.2048/texture_00.png": []byte("\x89PNG\r\n\x1a\nkoi"),
	})
	imported, err := mgr.ImportModelZip(ctx, zipPath, "", "沐小葵测试模", "自定义立绘模型")
	if err != nil {
		t.Fatalf("ImportModelZip: %v", err)
	}
	if imported.Builtin || imported.ID != "local-koi" || imported.Name != "沐小葵测试模" || imported.EntryFile != "Koi.model3.json" {
		t.Fatalf("unexpected imported model: %+v", imported)
	}
	if imported.ModelURL != "" {
		t.Fatalf("inactive model must omit public ModelURL, got %q", imported.ModelURL)
	}
	if !strings.Contains(imported.PreviewModelURL, "/api/studio/live2d/local-koi/") {
		t.Fatalf("unexpected PreviewModelURL: %q", imported.PreviewModelURL)
	}

	// Duplicate requested ID must return ErrModelAlreadyExists.
	if _, err := mgr.ImportModelZip(ctx, zipPath, imported.ID, "", ""); !errors.Is(err, ErrModelAlreadyExists) {
		t.Fatalf("expected ErrModelAlreadyExists on duplicate import ID, got %v", err)
	}

	// Custom model supports renaming and updating description persistently.
	newName := "沐小葵·新装"
	newDesc := "更新后的简介"
	renamed, err := mgr.UpdateModel(ctx, imported.ID, protocol.UpdateLive2DModelRequest{Name: &newName, Description: &newDesc})
	if err != nil || renamed.Name != newName || renamed.Description != newDesc {
		t.Fatalf("UpdateModel custom metadata failed: %+v err=%v", renamed, err)
	}

	// Invalid display parameters (NaN / Inf / out-of-range) must fail with ErrInvalidDisplayParam.
	for _, badDisp := range []protocol.Live2DDisplayConfig{
		{Scale: math.NaN(), OffsetX: 0, OffsetY: 0},
		{Scale: math.Inf(1), OffsetX: 0, OffsetY: 0},
		{Scale: 0.1, OffsetX: 0, OffsetY: 0},
		{Scale: 1.0, OffsetX: 1.5, OffsetY: 0},
		{Scale: 1.0, OffsetX: 0, OffsetY: -1.5},
	} {
		d := badDisp
		if _, err := mgr.UpdateModel(ctx, imported.ID, protocol.UpdateLive2DModelRequest{Display: &d}); !errors.Is(err, ErrInvalidDisplayParam) {
			t.Fatalf("expected ErrInvalidDisplayParam for %+v, got %v", badDisp, err)
		}
	}

	// Activate imported model and verify version-isolated active file resolution.
	if _, err := mgr.SetActiveModel(ctx, imported.ID); err != nil {
		t.Fatalf("SetActiveModel: %v", err)
	}
	active, err := mgr.GetActiveModelView(ctx)
	if err != nil {
		t.Fatalf("GetActiveModelView: %v", err)
	}
	if active.ID != imported.ID || active.EntryFile != "Koi.model3.json" || !strings.Contains(active.ModelURL, "/api/live2d/active/"+imported.ID+"/") {
		t.Fatalf("unexpected active view: %+v", active)
	}
	resolved, err := mgr.ResolveActiveModelFile(ctx, imported.ID, "Koi.2048/texture_00.png")
	if err != nil || resolved.MimeType != "image/png" {
		t.Fatalf("ResolveActiveModelFile failed: %+v err=%v", resolved, err)
	}
	// Public active file route must reject non-active model ID.
	if _, err := mgr.ResolveActiveModelFile(ctx, DefaultModelID, "muxiaokui_sit.moc3"); !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("expected ErrModelNotFound for non-active model via active route, got %v", err)
	}

	// Path traversal & metadata file access must fail closed.
	if _, err := mgr.ResolveActiveModelFile(ctx, imported.ID, "../muxiaokui/muxiaokui_sit.moc3"); !errors.Is(err, ErrInvalidFilePath) {
		t.Fatalf("expected ErrInvalidFilePath for traversal, got %v", err)
	}
	if _, err := mgr.ResolveActiveModelFile(ctx, imported.ID, metaFileName); !errors.Is(err, ErrInvalidFilePath) {
		t.Fatalf("expected ErrInvalidFilePath for meta file, got %v", err)
	}

	// Deleting active custom model falls back to built-in muxiaokui automatically.
	delResp, err := mgr.DeleteModel(ctx, imported.ID)
	if err != nil {
		t.Fatalf("DeleteModel: %v", err)
	}
	if delResp.ActiveModelID != DefaultModelID {
		t.Fatalf("expected fallback to %s, got %s", DefaultModelID, delResp.ActiveModelID)
	}
}

func TestManagerImportSecurityGuards(t *testing.T) {
	ctx := context.Background()
	rootDir := filepath.Join(t.TempDir(), "live2d")
	mgr := NewManager(rootDir, nil)

	cases := []struct {
		name    string
		entries map[string][]byte
	}{
		{
			name: "zip-slip path",
			entries: map[string][]byte{
				"../escape.json": []byte("{}"),
			},
		},
		{
			name: "disallowed executable script",
			entries: map[string][]byte{
				"m.model3.json": []byte(`{"Version":3,"FileReferences":{"Moc":"m.moc3","Textures":["t.png"]}}`),
				"m.moc3":        []byte("MOC3"),
				"t.png":         []byte("png"),
				"evil.js":       []byte("alert(1)"),
			},
		},
		{
			name: "missing referenced moc3",
			entries: map[string][]byte{
				"m.model3.json": []byte(`{"Version":3,"FileReferences":{"Moc":"missing.moc3","Textures":["t.png"]}}`),
				"t.png":         []byte("png"),
			},
		},
		{
			name: "missing referenced texture",
			entries: map[string][]byte{
				"m.model3.json": []byte(`{"Version":3,"FileReferences":{"Moc":"m.moc3","Textures":["missing.png"]}}`),
				"m.moc3":        []byte("MOC3"),
			},
		},
		{
			name: "missing model3.json",
			entries: map[string][]byte{
				"m.moc3": []byte("MOC3"),
				"t.png":  []byte("\x89PNG\r\n\x1a\npng"),
			},
		},
		{
			name: "invalid moc3 magic header",
			entries: map[string][]byte{
				"m.model3.json": []byte(`{"Version":3,"FileReferences":{"Moc":"m.moc3","Textures":["t.png"]}}`),
				"m.moc3":        []byte("NOT_MOC3"),
				"t.png":         []byte("\x89PNG\r\n\x1a\npng"),
			},
		},
		{
			name: "invalid png magic header",
			entries: map[string][]byte{
				"m.model3.json": []byte(`{"Version":3,"FileReferences":{"Moc":"m.moc3","Textures":["t.png"]}}`),
				"m.moc3":        []byte("MOC3valid"),
				"t.png":         []byte("fake-text-not-png"),
			},
		},
		{
			name: "case-colliding files",
			entries: map[string][]byte{
				"m.model3.json": []byte(`{"Version":3,"FileReferences":{"Moc":"m.moc3","Textures":["t.png"]}}`),
				"m.moc3":        []byte("MOC3valid"),
				"t.png":         []byte("\x89PNG\r\n\x1a\npng"),
				"T.PNG":         []byte("\x89PNG\r\n\x1a\npng2"),
			},
		},
		{
			name: "mixed-case top dir must not silently mismatch",
			entries: map[string][]byte{
				"Pack/m.model3.json": []byte(`{"Version":3,"FileReferences":{"Moc":"m.moc3","Textures":["t.png"]}}`),
				"pack/m.moc3":        []byte("MOC3valid"),
				"pack/t.png":         []byte("\x89PNG\r\n\x1a\npng"),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			zipPath := buildTestZip(t, tc.entries)
			if _, err := mgr.ImportModelZip(ctx, zipPath, "", "", ""); !errors.Is(err, ErrInvalidArchive) {
				t.Fatalf("case %s: expected ErrInvalidArchive, got %v", tc.name, err)
			}
		})
	}

	// Symlink entry inside zip must be rejected.
	t.Run("zip symlink entry rejected", func(t *testing.T) {
		zipPath := filepath.Join(t.TempDir(), "symlink.zip")
		f, err := os.Create(zipPath)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		hdr := &zip.FileHeader{Name: "evil_link"}
		hdr.SetMode(os.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("/etc/passwd"))
		_ = zw.Close()
		_ = f.Close()
		if _, err := mgr.ImportModelZip(ctx, zipPath, "", "", ""); !errors.Is(err, ErrInvalidArchive) {
			t.Fatalf("expected ErrInvalidArchive for zip symlink, got %v", err)
		}
	})

	// Excessive raw directory entries must be rejected to prevent DoS.
	t.Run("excessive raw zip entries rejected", func(t *testing.T) {
		zipPath := filepath.Join(t.TempDir(), "many_dirs.zip")
		f, err := os.Create(zipPath)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		for i := 0; i < maxImportRawZipEntries+5; i++ {
			_, err := zw.Create(filepath.ToSlash(filepath.Join("d", strings.Repeat("a", 1)+string(rune('0'+(i%10))), "x")) + "/")
			if err != nil {
				t.Fatal(err)
			}
		}
		_ = zw.Close()
		_ = f.Close()
		if _, err := mgr.ImportModelZip(ctx, zipPath, "", "", ""); !errors.Is(err, ErrInvalidArchive) {
			t.Fatalf("expected ErrInvalidArchive for excessive entries, got %v", err)
		}
	})
}

func TestRepositoryBuiltinMuxiaokuiModelContract(t *testing.T) {
	// Self-contained builtin fixture so open-source repos without bundled live2d/muxiaokui/ assets still verify
	// the exact builtin model contract (read-only protection, active resolution, LipSync detection, cache concurrency).
	root := t.TempDir()
	modelDir := filepath.Join(root, DefaultModelID)
	texDir := filepath.Join(modelDir, "muxiaokui_sit.2048")
	if err := os.MkdirAll(texDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite := func(path, content string) {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(filepath.Join(modelDir, metaFileName), `{"id":"muxiaokui","name":"沐小葵（默认模型）","entryFile":"muxiaokui_sit.model3.json"}`)
	mustWrite(filepath.Join(modelDir, "muxiaokui_sit.moc3"), "MOC3\x00\x00\x00\x04fixture")
	mustWrite(filepath.Join(texDir, "texture_00.png"), "\x89PNG\r\n\x1a\nfixture")
	mustWrite(filepath.Join(modelDir, "muxiaokui_sit.model3.json"), `{
		"Version": 3,
		"FileReferences": {
			"Moc": "muxiaokui_sit.moc3",
			"Textures": ["muxiaokui_sit.2048/texture_00.png"]
		},
		"Groups": [{"Target":"Parameter","Name":"LipSync","Ids":["ParamMouthOpenY"]}]
	}`)

	mgr := NewManager(root, nil)
	active, err := mgr.GetActiveModelView(context.Background())
	if err != nil {
		t.Fatalf("builtin live2d/muxiaokui GetActiveModelView failed: %v", err)
	}
	if active.ID != DefaultModelID || !active.Builtin || active.EntryFile != "muxiaokui_sit.model3.json" {
		t.Fatalf("unexpected builtin muxiaokui active view: %+v", active)
	}
	if !strings.Contains(active.Name, "沐小葵") {
		t.Fatalf("expected builtin default name to mention 沐小葵, got %q", active.Name)
	}
	hasMouthOpen := false
	for _, p := range active.LipSyncParams {
		if p == "ParamMouthOpenY" {
			hasMouthOpen = true
			break
		}
	}
	if !hasMouthOpen {
		t.Fatalf("builtin muxiaokui missing ParamMouthOpenY in LipSyncParams: %+v", active.LipSyncParams)
	}
	if _, err := mgr.ResolveActiveModelFile(context.Background(), DefaultModelID, "muxiaokui_sit.moc3"); err != nil {
		t.Fatalf("resolve builtin muxiaokui_sit.moc3 failed: %v", err)
	}
	if _, err := mgr.ResolveActiveModelFile(context.Background(), DefaultModelID, "muxiaokui_sit.2048/texture_00.png"); err != nil {
		t.Fatalf("resolve builtin muxiaokui texture failed: %v", err)
	}
	if _, err := mgr.ResolveActiveModelFile(context.Background(), "local-other", "muxiaokui_sit.moc3"); !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("expected ErrModelNotFound for non-active model id, got %v", err)
	}

	// Verify 20 concurrent active file resolutions succeed cleanly against the inspection cache.
	var wg sync.WaitGroup
	errCh := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rel := "muxiaokui_sit.moc3"
			if idx%2 == 1 {
				rel = "muxiaokui_sit.2048/texture_00.png"
			}
			if _, rErr := mgr.ResolveActiveModelFile(context.Background(), DefaultModelID, rel); rErr != nil {
				errCh <- rErr
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for rErr := range errCh {
		t.Fatalf("concurrent ResolveActiveModelFile failed: %v", rErr)
	}
}

func TestMinimalIncompleteThirdPartyModelImportAndActivate(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	rootDir := filepath.Join(tmp, "live2d")
	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer st.Close()

	mgr := NewManager(rootDir, st)

	// Minimal third-party model with zero Expressions, zero Motions, zero LipSync groups, and no Physics.
	zipPath := buildTestZip(t, map[string][]byte{
		"BareModel/bare.model3.json": []byte(`{
			"Version": 3,
			"FileReferences": {
				"Moc": "bare.moc3",
				"Textures": ["tex.png"]
			}
		}`),
		"BareModel/bare.moc3": []byte("MOC3minimalpayload"),
		"BareModel/tex.png":   []byte("\x89PNG\r\n\x1a\nbare"),
	})

	imported, err := mgr.ImportModelZip(ctx, zipPath, "local-bare", "极简第三方模型", "无表情/无动作/无口型/无物理")
	if err != nil {
		t.Fatalf("ImportModelZip incomplete third-party model failed: %v", err)
	}
	if imported.ID != "local-bare" || imported.EntryFile != "bare.model3.json" {
		t.Fatalf("unexpected imported bare view: %+v", imported)
	}
	if imported.Expressions == nil || len(imported.Expressions) != 0 ||
		imported.MotionGroups == nil || len(imported.MotionGroups) != 0 ||
		imported.LipSyncParams == nil || len(imported.LipSyncParams) != 0 {
		t.Fatalf("expected non-nil empty capability slices for incomplete model, got exp=%#v mot=%#v lip=%#v",
			imported.Expressions, imported.MotionGroups, imported.LipSyncParams)
	}

	list, err := mgr.ListModels(ctx)
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != "local-bare" {
		t.Fatalf("ListModels failed for incomplete model: list=%+v err=%v", list, err)
	}

	if _, err := mgr.SetActiveModel(ctx, "local-bare"); err != nil {
		t.Fatalf("SetActiveModel failed for incomplete model: %v", err)
	}
	active, err := mgr.GetActiveModelView(ctx)
	if err != nil || active.ID != "local-bare" {
		t.Fatalf("GetActiveModelView failed for incomplete model: active=%+v err=%v", active, err)
	}
	if _, err := mgr.ResolveActiveModelFile(ctx, "local-bare", "bare.moc3"); err != nil {
		t.Fatalf("ResolveActiveModelFile bare.moc3 failed: %v", err)
	}
	if _, err := mgr.ResolveActiveModelFile(ctx, "local-bare", "tex.png"); err != nil {
		t.Fatalf("ResolveActiveModelFile tex.png failed: %v", err)
	}
}

type blockingLive2DSettings struct {
	data             map[string]string
	failOnFallbackTo string
	blockModelDir    string
}

func (s *blockingLive2DSettings) GetSetting(_ context.Context, key string) (string, bool, error) {
	v, ok := s.data[key]
	return v, ok, nil
}

func (s *blockingLive2DSettings) SetSetting(_ context.Context, key, value string) error {
	if key == settingActiveLive2DID && value == s.failOnFallbackTo {
		// Occupy original modelDir with a non-empty directory so DeleteModel's rollback rename fails on disk.
		if err := os.MkdirAll(s.blockModelDir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(s.blockModelDir, "blocker.txt"), []byte("busy"), 0o644); err != nil {
			return err
		}
		return errors.New("simulated sqlite write failure")
	}
	s.data[key] = value
	return nil
}

func TestDeleteModelRollbackFailurePreservesBackupAndSentinel(t *testing.T) {
	ctx := context.Background()
	rootDir := filepath.Join(t.TempDir(), "live2d")
	createMinimalLive2DDir(t, filepath.Join(rootDir, DefaultModelID), "default")

	targetModelDir := filepath.Join(rootDir, "local-del-fail")
	settings := &blockingLive2DSettings{
		data:             map[string]string{},
		failOnFallbackTo: DefaultModelID,
		blockModelDir:    targetModelDir,
	}
	mgr := NewManager(rootDir, settings)

	zipPath := buildTestZip(t, map[string][]byte{
		"Hero/hero.model3.json": []byte(`{"Version":3,"FileReferences":{"Moc":"hero.moc3","Textures":["tex.png"]}}`),
		"Hero/hero.moc3":        []byte("MOC3preciousbackup"),
		"Hero/tex.png":          []byte("\x89PNG\r\n\x1a\nhero"),
	})
	if _, err := mgr.ImportModelZip(ctx, zipPath, "local-del-fail", "回滚测试角色", ""); err != nil {
		t.Fatalf("ImportModelZip: %v", err)
	}
	if _, err := mgr.SetActiveModel(ctx, "local-del-fail"); err != nil {
		t.Fatalf("SetActiveModel: %v", err)
	}

	// Public DeleteModel triggers SetSetting failure + blocked rollback -> must preserve backup with sentinel.
	if _, err := mgr.DeleteModel(ctx, "local-del-fail"); err == nil || !strings.Contains(err.Error(), "backup preserved") {
		t.Fatalf("expected rollback failure error mentioning backup preserved, got %v", err)
	}

	stageRoot := filepath.Join(rootDir, ".staging")
	entries, err := os.ReadDir(stageRoot)
	if err != nil {
		t.Fatalf("read .staging: %v", err)
	}
	var preservedDir string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "preserved-delete-local-del-fail-") {
			preservedDir = filepath.Join(stageRoot, e.Name())
			break
		}
	}
	if preservedDir == "" {
		t.Fatalf("expected backup preserved under .staging/preserved-delete-local-del-fail-*, got %v", entries)
	}
	if !fsutil.IsDirPreserved(preservedDir) {
		t.Fatalf("expected preserve sentinel file inside %s", preservedDir)
	}
	mocBytes, err := os.ReadFile(filepath.Join(preservedDir, "hero.moc3"))
	if err != nil || string(mocBytes) != "MOC3preciousbackup" {
		t.Fatalf("preserved model payload missing or corrupted: got=%q err=%v", string(mocBytes), err)
	}

	// Age an unmarked stale import-* dir, the preserved-* dir, and an unrenamed delete-* dir carrying a sentinel.
	staleImport := filepath.Join(stageRoot, "import-stale-1")
	stuckDelete := filepath.Join(stageRoot, "delete-stuck-1")
	for _, d := range []string{staleImport, stuckDelete} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
		if err := os.WriteFile(filepath.Join(d, "marker.txt"), []byte("keep"), 0o644); err != nil {
			t.Fatalf("write marker in %s: %v", d, err)
		}
	}
	if err := fsutil.MarkDirPreserved(stuckDelete); err != nil {
		t.Fatalf("MarkDirPreserved: %v", err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	for _, d := range []string{staleImport, stuckDelete, preservedDir} {
		if err := os.Chtimes(d, oldTime, oldTime); err != nil {
			t.Fatalf("chtimes %s: %v", d, err)
		}
	}

	// Public CreateStagingDir triggers pruning: unmarked import-stale-1 is pruned, preserved + sentinel survive.
	freshStage, err := mgr.CreateStagingDir("import-")
	if err != nil {
		t.Fatalf("CreateStagingDir: %v", err)
	}
	defer os.RemoveAll(freshStage)

	if _, err := os.Stat(staleImport); !os.IsNotExist(err) {
		t.Fatalf("expected stale import-* dir pruned, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(preservedDir, "hero.moc3")); err != nil {
		t.Fatalf("aged preserved-* backup must survive pruning: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stuckDelete, "marker.txt")); err != nil {
		t.Fatalf("aged unrenamed staging dir with preserve sentinel must survive pruning: %v", err)
	}
}

func TestModelLabelsCRUDValidationAndCleanup(t *testing.T) {
	ctx := context.Background()
	rootDir := t.TempDir()
	createMinimalLive2DDir(t, filepath.Join(rootDir, DefaultModelID), "muxiaokui")
	createMinimalLive2DDir(t, filepath.Join(rootDir, "local-alpha"), "alpha")

	st, err := store.Open(filepath.Join(t.TempDir(), "labels.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mgr := NewManager(rootDir, st)

	// Initial views must have non-nil empty label maps.
	active, err := mgr.GetActiveModelView(ctx)
	if err != nil {
		t.Fatalf("GetActiveModelView: %v", err)
	}
	if active.Labels.Expressions == nil || active.Labels.MotionGroups == nil {
		t.Fatalf("expected non-nil empty label maps on initial active view, got %+v", active.Labels)
	}

	// Builtin muxiaokui labels are editable and persisted independently.
	builtinView, err := mgr.UpdateModelLabels(ctx, DefaultModelID, protocol.UpdateLive2DLabelsRequest{
		Expressions: map[string]string{
			"happy": "开心微笑",
			"blank": "   ", // empty/blank value must be stripped
		},
		MotionGroups: map[string]string{
			"Idle": "待机呼吸",
		},
	})
	if err != nil {
		t.Fatalf("UpdateModelLabels(builtin): %v", err)
	}
	if got := builtinView.Labels.Expressions["happy"]; got != "开心微笑" {
		t.Fatalf("expected builtin happy label, got %q", got)
	}
	if _, exists := builtinView.Labels.Expressions["blank"]; exists {
		t.Fatalf("expected blank value entry to be stripped, got %+v", builtinView.Labels.Expressions)
	}
	if got := builtinView.Labels.MotionGroups["Idle"]; got != "待机呼吸" {
		t.Fatalf("expected builtin Idle label, got %q", got)
	}

	// Custom model labels are isolated from builtin model.
	alphaView, err := mgr.UpdateModelLabels(ctx, "local-alpha", protocol.UpdateLive2DLabelsRequest{
		Expressions:  map[string]string{"happy": "阿尔法开心"},
		MotionGroups: map[string]string{"Tap": "轻拍"},
	})
	if err != nil {
		t.Fatalf("UpdateModelLabels(local-alpha): %v", err)
	}
	if alphaView.Labels.Expressions["happy"] != "阿尔法开心" {
		t.Fatalf("unexpected alpha labels: %+v", alphaView.Labels)
	}

	// Verify ActiveLive2DResponse reflects builtin labels without cross-talk.
	activeAfter, err := mgr.GetActiveModelView(ctx)
	if err != nil {
		t.Fatalf("GetActiveModelView after update: %v", err)
	}
	if activeAfter.Labels.Expressions["happy"] != "开心微笑" {
		t.Fatalf("active view labels mismatch: %+v", activeAfter.Labels)
	}

	// Validation: empty key, >128 rune key, >64 rune value, >128 entries, unknown model.
	if _, err := mgr.UpdateModelLabels(ctx, DefaultModelID, protocol.UpdateLive2DLabelsRequest{
		Expressions: map[string]string{"   ": "无效"},
	}); !errors.Is(err, ErrInvalidDisplayParam) {
		t.Fatalf("expected ErrInvalidDisplayParam for empty key, got %v", err)
	}
	if _, err := mgr.UpdateModelLabels(ctx, DefaultModelID, protocol.UpdateLive2DLabelsRequest{
		Expressions: map[string]string{strings.Repeat("k", 129): "超长键"},
	}); !errors.Is(err, ErrInvalidDisplayParam) {
		t.Fatalf("expected ErrInvalidDisplayParam for >128 rune key, got %v", err)
	}
	if _, err := mgr.UpdateModelLabels(ctx, DefaultModelID, protocol.UpdateLive2DLabelsRequest{
		Expressions: map[string]string{"happy": strings.Repeat("字", 65)},
	}); !errors.Is(err, ErrInvalidDisplayParam) {
		t.Fatalf("expected ErrInvalidDisplayParam for >64 rune value, got %v", err)
	}
	tooMany := make(map[string]string, 129)
	for i := range 129 {
		tooMany[fmt.Sprintf("expr_%03d", i)] = "ok"
	}
	if _, err := mgr.UpdateModelLabels(ctx, DefaultModelID, protocol.UpdateLive2DLabelsRequest{
		Expressions: tooMany,
	}); !errors.Is(err, ErrInvalidDisplayParam) {
		t.Fatalf("expected ErrInvalidDisplayParam for >128 entries, got %v", err)
	}
	if _, err := mgr.UpdateModelLabels(ctx, "local-missing", protocol.UpdateLive2DLabelsRequest{
		Expressions: map[string]string{"happy": "x"},
	}); !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("expected ErrModelNotFound for unknown model, got %v", err)
	}

	// DeleteModel must clean up local-alpha labels while preserving builtin labels.
	if _, err := mgr.DeleteModel(ctx, "local-alpha"); err != nil {
		t.Fatalf("DeleteModel(local-alpha): %v", err)
	}
	rawPrefs, ok, err := st.GetSetting(ctx, settingLabelsPrefsKey)
	if err != nil || !ok {
		t.Fatalf("expected labels prefs setting to remain for builtin: ok=%v err=%v", ok, err)
	}
	if strings.Contains(rawPrefs, "local-alpha") {
		t.Fatalf("expected deleted model local-alpha labels to be cleaned up, got %s", rawPrefs)
	}
	if !strings.Contains(rawPrefs, DefaultModelID) {
		t.Fatalf("expected builtin labels to remain after deleting local-alpha, got %s", rawPrefs)
	}
}
