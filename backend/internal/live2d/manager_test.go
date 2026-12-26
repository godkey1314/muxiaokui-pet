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
	createMinimalLive2DDir(t, filepath.Join(rootDir, "muxiaokui"), "muxiaokui_sit")

	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer st.Close()

	mgr := NewManager(rootDir, st)

	// ValidateModelID accepts normal lowercase IDs (including muxiaokui) and rejects reserved/malformed IDs.
	for _, okID := range []string{"muxiaokui", "local-ok", "model_01"} {
		if err := mgr.ValidateModelID(okID); err != nil {
			t.Fatalf("expected valid model ID %q, got %v", okID, err)
		}
	}
	for _, badID := range []string{"", "-bad", "_bad", "local-BAD!ID", "con", "aux", "../escape"} {
		if err := mgr.ValidateModelID(badID); !errors.Is(err, ErrInvalidModelID) {
			t.Fatalf("expected ErrInvalidModelID for %q, got %v", badID, err)
		}
	}

	list, err := mgr.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels: %v", err)
	}
	if list.ActiveModelID != "muxiaokui" || len(list.Items) != 1 {
		t.Fatalf("unexpected initial list: active=%q len=%d", list.ActiveModelID, len(list.Items))
	}
	firstModel := list.Items[0]
	if firstModel.Builtin || !firstModel.Active || firstModel.EntryFile != "muxiaokui_sit.model3.json" {
		t.Fatalf("unexpected muxiaokui metadata: %+v", firstModel)
	}
	if len(firstModel.Expressions) != 1 || firstModel.Expressions[0] != "smile" {
		t.Fatalf("unexpected expressions: %v", firstModel.Expressions)
	}
	if len(firstModel.MotionGroups) != 2 || firstModel.MotionGroups[0] != "Idle" || firstModel.MotionGroups[1] != "TapHead" {
		t.Fatalf("unexpected motion groups: %v", firstModel.MotionGroups)
	}
	if len(firstModel.LipSyncParams) != 2 || firstModel.LipSyncParams[0] != "ParamA" {
		t.Fatalf("unexpected lipSync params: %v", firstModel.LipSyncParams)
	}

	// All models (including muxiaokui) allow updating display prefs, name, and description.
	disp := protocol.Live2DDisplayConfig{Scale: 1.35, OffsetX: -0.12, OffsetY: 0.08}
	renamedFirst := "沐小葵·自定义名称"
	updatedFirst, err := mgr.UpdateModel(ctx, "muxiaokui", protocol.UpdateLive2DModelRequest{
		Name:    &renamedFirst,
		Display: &disp,
	})
	if err != nil {
		t.Fatalf("UpdateModel display+name on muxiaokui: %v", err)
	}
	if updatedFirst.Display.Scale != 1.35 || updatedFirst.Display.OffsetX != -0.12 || updatedFirst.Name != renamedFirst {
		t.Fatalf("update not persisted: %+v", updatedFirst)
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
	if _, err := mgr.ResolveActiveModelFile(ctx, "muxiaokui", "muxiaokui_sit.moc3"); !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("expected ErrModelNotFound for non-active model via active route, got %v", err)
	}

	// Path traversal & metadata file access must fail closed.
	if _, err := mgr.ResolveActiveModelFile(ctx, imported.ID, "../muxiaokui/muxiaokui_sit.moc3"); !errors.Is(err, ErrInvalidFilePath) {
		t.Fatalf("expected ErrInvalidFilePath for traversal, got %v", err)
	}
	if _, err := mgr.ResolveActiveModelFile(ctx, imported.ID, metaFileName); !errors.Is(err, ErrInvalidFilePath) {
		t.Fatalf("expected ErrInvalidFilePath for meta file, got %v", err)
	}

	// Deleting active model falls back to the remaining model automatically, and muxiaokui itself can also be deleted.
	delResp, err := mgr.DeleteModel(ctx, imported.ID)
	if err != nil {
		t.Fatalf("DeleteModel: %v", err)
	}
	if delResp.ActiveModelID != "muxiaokui" {
		t.Fatalf("expected fallback to muxiaokui, got %s", delResp.ActiveModelID)
	}
	delLastResp, err := mgr.DeleteModel(ctx, "muxiaokui")
	if err != nil {
		t.Fatalf("DeleteModel(muxiaokui): %v", err)
	}
	if delLastResp.ActiveModelID != "" {
		t.Fatalf("expected empty active model ID after deleting last model, got %q", delLastResp.ActiveModelID)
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

func TestRepositoryMuxiaokuiModelContract(t *testing.T) {
	// Self-contained fixture verifying model inspection, active resolution, LipSync detection, and cache concurrency.
	root := t.TempDir()
	modelDir := filepath.Join(root, "muxiaokui")
	texDir := filepath.Join(modelDir, "muxiaokui_sit.2048")
	if err := os.MkdirAll(texDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite := func(path, content string) {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(filepath.Join(modelDir, metaFileName), `{"id":"muxiaokui","name":"沐小葵","entryFile":"muxiaokui_sit.model3.json"}`)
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
		t.Fatalf("live2d/muxiaokui GetActiveModelView failed: %v", err)
	}
	if active.ID != "muxiaokui" || active.Builtin || active.EntryFile != "muxiaokui_sit.model3.json" {
		t.Fatalf("unexpected muxiaokui active view: %+v", active)
	}
	if !strings.Contains(active.Name, "沐小葵") {
		t.Fatalf("expected model name from live2d-meta.json to mention 沐小葵, got %q", active.Name)
	}
	hasMouthOpen := false
	for _, p := range active.LipSyncParams {
		if p == "ParamMouthOpenY" {
			hasMouthOpen = true
			break
		}
	}
	if !hasMouthOpen {
		t.Fatalf("muxiaokui missing ParamMouthOpenY in LipSyncParams: %+v", active.LipSyncParams)
	}
	if _, err := mgr.ResolveActiveModelFile(context.Background(), "muxiaokui", "muxiaokui_sit.moc3"); err != nil {
		t.Fatalf("resolve muxiaokui_sit.moc3 failed: %v", err)
	}
	if _, err := mgr.ResolveActiveModelFile(context.Background(), "muxiaokui", "muxiaokui_sit.2048/texture_00.png"); err != nil {
		t.Fatalf("resolve muxiaokui texture failed: %v", err)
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
			if _, rErr := mgr.ResolveActiveModelFile(context.Background(), "muxiaokui", rel); rErr != nil {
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
	createMinimalLive2DDir(t, filepath.Join(rootDir, "muxiaokui"), "default")

	targetModelDir := filepath.Join(rootDir, "local-del-fail")
	settings := &blockingLive2DSettings{
		data:             map[string]string{},
		failOnFallbackTo: "muxiaokui",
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
	createMinimalLive2DDir(t, filepath.Join(rootDir, "muxiaokui"), "muxiaokui")
	createMinimalLive2DDir(t, filepath.Join(rootDir, "local-alpha"), "alpha")

	st, err := store.Open(filepath.Join(t.TempDir(), "labels.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mgr := NewManager(rootDir, st)
	if _, err := mgr.SetActiveModel(ctx, "muxiaokui"); err != nil {
		t.Fatalf("SetActiveModel(muxiaokui): %v", err)
	}

	// Initial views must have non-nil empty label maps.
	active, err := mgr.GetActiveModelView(ctx)
	if err != nil {
		t.Fatalf("GetActiveModelView: %v", err)
	}
	if active.Labels.Expressions == nil || active.Labels.MotionGroups == nil {
		t.Fatalf("expected non-nil empty label maps on initial active view, got %+v", active.Labels)
	}

	// Model labels are editable and persisted independently.
	primaryView, err := mgr.UpdateModelLabels(ctx, "muxiaokui", protocol.UpdateLive2DLabelsRequest{
		Expressions: map[string]string{
			"happy": "开心微笑",
			"blank": "   ", // empty/blank value must be stripped
		},
		MotionGroups: map[string]string{
			"Idle": "待机呼吸",
		},
	})
	if err != nil {
		t.Fatalf("UpdateModelLabels(muxiaokui): %v", err)
	}
	if got := primaryView.Labels.Expressions["happy"]; got != "开心微笑" {
		t.Fatalf("expected muxiaokui happy label, got %q", got)
	}
	if _, exists := primaryView.Labels.Expressions["blank"]; exists {
		t.Fatalf("expected blank value entry to be stripped, got %+v", primaryView.Labels.Expressions)
	}
	if got := primaryView.Labels.MotionGroups["Idle"]; got != "待机呼吸" {
		t.Fatalf("expected muxiaokui Idle label, got %q", got)
	}

	// Secondary model labels are isolated from muxiaokui.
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

	// Verify ActiveLive2DResponse reflects active model labels without cross-talk.
	activeAfter, err := mgr.GetActiveModelView(ctx)
	if err != nil {
		t.Fatalf("GetActiveModelView after update: %v", err)
	}
	if activeAfter.Labels.Expressions["happy"] != "开心微笑" {
		t.Fatalf("active view labels mismatch: %+v", activeAfter.Labels)
	}

	// Validation: empty key, >128 rune key, >64 rune value, >128 entries, unknown model.
	if _, err := mgr.UpdateModelLabels(ctx, "muxiaokui", protocol.UpdateLive2DLabelsRequest{
		Expressions: map[string]string{"   ": "无效"},
	}); !errors.Is(err, ErrInvalidDisplayParam) {
		t.Fatalf("expected ErrInvalidDisplayParam for empty key, got %v", err)
	}
	if _, err := mgr.UpdateModelLabels(ctx, "muxiaokui", protocol.UpdateLive2DLabelsRequest{
		Expressions: map[string]string{strings.Repeat("k", 129): "超长键"},
	}); !errors.Is(err, ErrInvalidDisplayParam) {
		t.Fatalf("expected ErrInvalidDisplayParam for >128 rune key, got %v", err)
	}
	if _, err := mgr.UpdateModelLabels(ctx, "muxiaokui", protocol.UpdateLive2DLabelsRequest{
		Expressions: map[string]string{"happy": strings.Repeat("字", 65)},
	}); !errors.Is(err, ErrInvalidDisplayParam) {
		t.Fatalf("expected ErrInvalidDisplayParam for >64 rune value, got %v", err)
	}
	tooMany := make(map[string]string, 129)
	for i := range 129 {
		tooMany[fmt.Sprintf("expr_%03d", i)] = "ok"
	}
	if _, err := mgr.UpdateModelLabels(ctx, "muxiaokui", protocol.UpdateLive2DLabelsRequest{
		Expressions: tooMany,
	}); !errors.Is(err, ErrInvalidDisplayParam) {
		t.Fatalf("expected ErrInvalidDisplayParam for >128 entries, got %v", err)
	}
	if _, err := mgr.UpdateModelLabels(ctx, "local-missing", protocol.UpdateLive2DLabelsRequest{
		Expressions: map[string]string{"happy": "x"},
	}); !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("expected ErrModelNotFound for unknown model, got %v", err)
	}

	// DeleteModel must clean up local-alpha labels while preserving muxiaokui labels.
	if _, err := mgr.DeleteModel(ctx, "local-alpha"); err != nil {
		t.Fatalf("DeleteModel(local-alpha): %v", err)
	}
	rawPrefs, ok, err := st.GetSetting(ctx, settingLabelsPrefsKey)
	if err != nil || !ok {
		t.Fatalf("expected labels prefs setting to remain for muxiaokui: ok=%v err=%v", ok, err)
	}
	if strings.Contains(rawPrefs, "local-alpha") {
		t.Fatalf("expected deleted model local-alpha labels to be cleaned up, got %s", rawPrefs)
	}
	if !strings.Contains(rawPrefs, "muxiaokui") {
		t.Fatalf("expected muxiaokui labels to remain after deleting local-alpha, got %s", rawPrefs)
	}
}

func TestFingerprintModelDirIgnoresSlotIDAndFormattingButDetectsContentChanges(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "muxiaokui")
	dirB := filepath.Join(t.TempDir(), "local-muxiaokui")
	createMinimalLive2DDir(t, dirA, "char")
	createMinimalLive2DDir(t, dirB, "char")

	metaA := "{\r\n  \"id\": \"muxiaokui\",\r\n  \"name\": \"沐小葵\",\r\n  \"description\": \"测试描述\",\r\n  \"entryFile\": \"char.model3.json\"\r\n}\r\n"
	metaB := "{\n  \"id\": \"local-muxiaokui\",\n  \"name\": \"沐小葵\",\n  \"description\": \"测试描述\",\n  \"entryFile\": \"char.model3.json\"\n}\n"
	if err := os.WriteFile(filepath.Join(dirA, metaFileName), []byte(metaA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, metaFileName), []byte(metaB), 0o644); err != nil {
		t.Fatal(err)
	}

	fpA, err := FingerprintModelDir(dirA)
	if err != nil {
		t.Fatalf("FingerprintModelDir A: %v", err)
	}
	fpB, err := FingerprintModelDir(dirB)
	if err != nil {
		t.Fatalf("FingerprintModelDir B: %v", err)
	}
	if fpA != fpB {
		t.Fatalf("fingerprint should ignore slot id and CRLF/LF formatting: A=%s B=%s", fpA, fpB)
	}

	// Changing description must invalidate the fingerprint.
	metaChanged := "{\n  \"id\": \"local-muxiaokui\",\n  \"name\": \"沐小葵\",\n  \"description\": \"新版描述\",\n  \"entryFile\": \"char.model3.json\"\n}\n"
	if err := os.WriteFile(filepath.Join(dirB, metaFileName), []byte(metaChanged), 0o644); err != nil {
		t.Fatal(err)
	}
	fpChanged, err := FingerprintModelDir(dirB)
	if err != nil {
		t.Fatalf("FingerprintModelDir changed: %v", err)
	}
	if fpChanged == fpA {
		t.Fatalf("fingerprint must detect description change")
	}

	// Omitted id/entryFile and uppercase LIVE2D-META.JSON must match canonical lowercase live2d-meta.json.
	dirC := filepath.Join(t.TempDir(), "upper-minimal")
	createMinimalLive2DDir(t, dirC, "char")
	if err := os.WriteFile(filepath.Join(dirC, "LIVE2D-META.JSON"), []byte(`{"name":"沐小葵","description":"测试描述"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	fpC, err := FingerprintModelDir(dirC)
	if err != nil {
		t.Fatalf("FingerprintModelDir C: %v", err)
	}
	if fpC != fpA {
		t.Fatalf("fingerprint should normalize uppercase LIVE2D-META.JSON and omitted id/entryFile: A=%s C=%s", fpA, fpC)
	}

	// Directory without live2d-meta.json must match an imported directory with inferred default metadata.
	dirNoMeta := filepath.Join(t.TempDir(), "no-meta")
	dirInferred := filepath.Join(t.TempDir(), "inferred-meta")
	createMinimalLive2DDir(t, dirNoMeta, "char")
	createMinimalLive2DDir(t, dirInferred, "char")
	inferredMeta := `{"id":"local-char","name":"char","entryFile":"char.model3.json"}`
	if err := os.WriteFile(filepath.Join(dirInferred, metaFileName), []byte(inferredMeta), 0o644); err != nil {
		t.Fatal(err)
	}
	fpNoMeta, err := FingerprintModelDir(dirNoMeta)
	if err != nil {
		t.Fatalf("FingerprintModelDir no-meta: %v", err)
	}
	fpInferred, err := FingerprintModelDir(dirInferred)
	if err != nil {
		t.Fatalf("FingerprintModelDir inferred: %v", err)
	}
	if fpNoMeta != fpInferred {
		t.Fatalf("fingerprint of dir without live2d-meta.json should match inferred meta: noMeta=%s inferred=%s", fpNoMeta, fpInferred)
	}
}

func TestImportPreservesExistingEffectiveActiveModel(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	rootDir := filepath.Join(tmp, "live2d")
	createMinimalLive2DDir(t, filepath.Join(rootDir, "zebra"), "zebra")

	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer st.Close()
	mgr := NewManager(rootDir, st)

	// Without persisted active_live2d_id, zebra is the effective active model.
	if got := mgr.EffectiveActiveModelID(ctx); got != "zebra" {
		t.Fatalf("expected initial effective active zebra, got %q", got)
	}

	// Importing a lexicographically smaller model ("alpha") must NOT hijack zebra.
	srcDir := filepath.Join(tmp, "src-alpha")
	createMinimalLive2DDir(t, srcDir, "alpha")
	imported, err := mgr.ImportModelFromDir(ctx, srcDir, "alpha", "Alpha", "", false)
	if err != nil {
		t.Fatalf("ImportModelFromDir(alpha): %v", err)
	}
	if imported.Active || imported.ModelURL != "" {
		t.Fatalf("newly imported alpha must not hijack active zebra: %+v", imported)
	}
	if got := mgr.EffectiveActiveModelID(ctx); got != "zebra" {
		t.Fatalf("expected zebra to stay active after importing alpha, got %q", got)
	}

	// Stale/dangling persisted active_live2d_id must also preserve effective active zebra on ImportModelZip.
	if err := st.SetSetting(ctx, settingActiveLive2DID, "old-removed"); err != nil {
		t.Fatalf("seed dangling active_live2d_id: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(rootDir, "alpha")); err != nil {
		t.Fatal(err)
	}
	zipPath := buildTestZip(t, map[string][]byte{
		"a.model3.json": []byte(`{"Version":3,"FileReferences":{"Moc":"a.moc3","Textures":["t.png"]}}`),
		"a.moc3":        []byte("MOC3alpha"),
		"t.png":         []byte("\x89PNG\r\n\x1a\nalpha"),
	})
	zipImported, err := mgr.ImportModelZip(ctx, zipPath, "aardvark", "Aardvark", "")
	if err != nil {
		t.Fatalf("ImportModelZip(aardvark): %v", err)
	}
	if zipImported.Active || zipImported.ModelURL != "" {
		t.Fatalf("ImportModelZip with dangling active ID must not hijack zebra: %+v", zipImported)
	}
	if got := mgr.EffectiveActiveModelID(ctx); got != "zebra" {
		t.Fatalf("expected zebra pinned after ImportModelZip with dangling ID, got %q", got)
	}

	// Uppercase LIVE2D-META.JSON + Windows backslash entryFile: ImportModelFromDir normalizes to lowercase live2d-meta.json
	// without leaving duplicate uppercase file, and FingerprintModelDir matches the source directory.
	upperSrc := filepath.Join(tmp, "src-upper")
	createMinimalLive2DDir(t, upperSrc, "char")
	if err := os.Remove(filepath.Join(upperSrc, metaFileName)); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	upperMeta := `{"id":"old-slot","name":"大写元文件","description":"跨平台一致","entryFile":"char.model3.json"}`
	if err := os.WriteFile(filepath.Join(upperSrc, "LIVE2D-META.JSON"), []byte(upperMeta), 0o644); err != nil {
		t.Fatal(err)
	}
	upperImported, err := mgr.ImportModelFromDir(ctx, upperSrc, "local-upper", "", "", false)
	if err != nil {
		t.Fatalf("ImportModelFromDir(upper): %v", err)
	}
	if upperImported.Name != "大写元文件" || upperImported.Description != "跨平台一致" {
		t.Fatalf("expected uppercase LIVE2D-META.JSON metadata preserved, got %+v", upperImported)
	}
	fpSrc, err := FingerprintModelDir(upperSrc)
	if err != nil {
		t.Fatalf("FingerprintModelDir(upperSrc): %v", err)
	}
	fpDst, ok, err := mgr.ModelFingerprint(ctx, "local-upper")
	if err != nil || !ok || fpDst != fpSrc {
		t.Fatalf("expected identical fingerprint after uppercase meta import: src=%s dst=%s ok=%v err=%v", fpSrc, fpDst, ok, err)
	}
}
