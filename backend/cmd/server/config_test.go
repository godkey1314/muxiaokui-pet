package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeEmptyFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("<!doctype html>"), 0o644); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
}

func chdirForTest(t *testing.T, dir string) string {
	t.Helper()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	t.Cleanup(func() {
		if chErr := os.Chdir(origWD); chErr != nil {
			t.Errorf("restore wd %q: %v", origWD, chErr)
		}
	})
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir %q: %v", dir, err)
	}
	resolved, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd after chdir: %v", err)
	}
	return resolved
}

func TestResolveDir(t *testing.T) {
	baseDir := filepath.Join(t.TempDir(), "workspace")
	absTarget := filepath.Join(t.TempDir(), "external", "models")

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "relative dot slash cleaned",
			raw:  "./data",
			want: filepath.Join(baseDir, "data"),
		},
		{
			name: "nested relative path cleaned",
			raw:  "sub/../assets/./packs",
			want: filepath.Join(baseDir, "assets", "packs"),
		},
		{
			name: "dot resolves to baseDir",
			raw:  ".",
			want: filepath.Clean(baseDir),
		},
		{
			name: "absolute path returned cleaned without joining baseDir",
			raw:  filepath.Join(absTarget, ".", "sub", ".."),
			want: filepath.Clean(absTarget),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveDir(baseDir, tc.raw); got != tc.want {
				t.Fatalf("resolveDir(%q, %q) = %q, want %q", baseDir, tc.raw, got, tc.want)
			}
		})
	}
}

func TestResolvePlayerAndStudioDistDir(t *testing.T) {
	targets := []struct {
		name           string
		resolveFn      func(baseDir, explicit string) string
		candidateRels  [][]string
		explicitSubdir string
	}{
		{
			name:      "player",
			resolveFn: resolvePlayerDistDir,
			candidateRels: [][]string{
				{"app", "player-dist"},
				{"player-dist"},
				{"web", "player"},
				{"frontend", "apps", "player", "dist"},
			},
			explicitSubdir: "custom-player",
		},
		{
			name:      "studio",
			resolveFn: resolveStudioDistDir,
			candidateRels: [][]string{
				{"app", "studio-dist"},
				{"studio-dist"},
				{"web", "studio"},
				{"frontend", "apps", "studio", "dist"},
			},
			explicitSubdir: "custom-studio",
		},
	}

	for _, target := range targets {
		t.Run(target.name, func(t *testing.T) {
			baseDir := t.TempDir()

			// All missing -> empty string.
			if got := target.resolveFn(baseDir, ""); got != "" {
				t.Fatalf("expected empty string when all candidates missing, got %q", got)
			}
			// Whitespace-only explicit parameter falls through to candidate discovery.
			if got := target.resolveFn(baseDir, "   \t "); got != "" {
				t.Fatalf("expected empty string for whitespace-only explicit arg with no candidates, got %q", got)
			}

			// Explicit relative and absolute paths take precedence even before index.html exists.
			wantRel := filepath.Join(baseDir, target.explicitSubdir)
			if got := target.resolveFn(baseDir, "  ./"+target.explicitSubdir+"  "); got != wantRel {
				t.Fatalf("explicit relative path = %q, want %q", got, wantRel)
			}
			absExplicit := filepath.Join(t.TempDir(), target.explicitSubdir)
			if got := target.resolveFn(baseDir, " "+absExplicit+" "); got != absExplicit {
				t.Fatalf("explicit absolute path = %q, want %q", got, absExplicit)
			}

			// Empty candidate directories or a directory named index.html must be skipped.
			firstDir := filepath.Join(append([]string{baseDir}, target.candidateRels[0]...)...)
			if err := os.MkdirAll(firstDir, 0o755); err != nil {
				t.Fatalf("mkdir empty candidate: %v", err)
			}
			secondDir := filepath.Join(append([]string{baseDir}, target.candidateRels[1]...)...)
			if err := os.MkdirAll(filepath.Join(secondDir, "index.html"), 0o755); err != nil {
				t.Fatalf("mkdir index.html-as-dir: %v", err)
			}
			if got := target.resolveFn(baseDir, ""); got != "" {
				t.Fatalf("expected dirs without index.html file to be skipped, got %q", got)
			}
			if err := os.RemoveAll(filepath.Join(secondDir, "index.html")); err != nil {
				t.Fatalf("remove index.html dir: %v", err)
			}

			// Populate all four candidate directories and verify strict priority order by peeling top candidates one by one.
			candidateDirs := make([]string, len(target.candidateRels))
			for i, rel := range target.candidateRels {
				dir := filepath.Join(append([]string{baseDir}, rel...)...)
				candidateDirs[i] = dir
				writeEmptyFile(t, filepath.Join(dir, "index.html"))
			}

			for i, wantDir := range candidateDirs {
				if got := target.resolveFn(baseDir, ""); got != wantDir {
					t.Fatalf("priority step %d: got %q, want %q", i, got, wantDir)
				}
				// Explicit path still overrides discovered candidates.
				if got := target.resolveFn(baseDir, absExplicit); got != absExplicit {
					t.Fatalf("priority step %d explicit override: got %q, want %q", i, got, absExplicit)
				}
				if err := os.Remove(filepath.Join(wantDir, "index.html")); err != nil {
					t.Fatalf("remove index.html for step %d: %v", i, err)
				}
			}

			// Remaining empty directories without index.html must return empty string.
			if got := target.resolveFn(baseDir, ""); got != "" {
				t.Fatalf("expected empty string after all index.html removed, got %q", got)
			}
		})
	}
}

func TestEnvOrDefault(t *testing.T) {
	const key = "MUXIAOKUI_TEST_ENV_OR_DEFAULT"

	// Ensure key is unset while letting t.Setenv restore original state on cleanup.
	t.Setenv(key, "")
	if err := os.Unsetenv(key); err != nil {
		t.Fatalf("unset %s: %v", key, err)
	}
	if got := envOrDefault(key, "fallback"); got != "fallback" {
		t.Fatalf("missing env = %q, want %q", got, "fallback")
	}

	t.Setenv(key, "")
	if got := envOrDefault(key, "fallback"); got != "fallback" {
		t.Fatalf("empty env = %q, want %q", got, "fallback")
	}

	t.Setenv(key, "  \t \n ")
	if got := envOrDefault(key, "fallback"); got != "fallback" {
		t.Fatalf("whitespace env = %q, want %q", got, "fallback")
	}

	t.Setenv(key, "  127.0.0.1:19090 \t")
	if got := envOrDefault(key, "fallback"); got != "127.0.0.1:19090" {
		t.Fatalf("trimmed env = %q, want %q", got, "127.0.0.1:19090")
	}
}

func TestLoadDotEnvIfPresent(t *testing.T) {
	dir := t.TempDir()

	// Missing file returns nil without error.
	if err := loadDotEnvIfPresent(filepath.Join(dir, "nonexistent.env")); err != nil {
		t.Fatalf("missing .env returned error: %v", err)
	}

	// Register all test keys with t.Setenv so cleanup always restores the process environment.
	unsetKeys := []string{
		"MUXIAOKUI_TEST_PLAIN",
		"MUXIAOKUI_TEST_DOUBLE_QUOTED",
		"MUXIAOKUI_TEST_SINGLE_QUOTED",
		"MUXIAOKUI_TEST_WITH_EQUALS",
		"MUXIAOKUI_TEST_TRIMMED_KEY",
		"MUXIAOKUI_TEST_EMPTY_VAL",
	}
	for _, k := range unsetKeys {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatalf("unset %s: %v", k, err)
		}
	}

	const (
		existingKey      = "MUXIAOKUI_TEST_EXISTING"
		existingEmptyKey = "MUXIAOKUI_TEST_EXISTING_EMPTY"
	)
	t.Setenv(existingKey, "keep-me")
	t.Setenv(existingEmptyKey, "")

	content := "" +
		"\n" +
		"   # full-line comment\n" +
		"#COMMENT_KEY=ignored\n" +
		"MALFORMED_LINE_WITHOUT_EQUALS\n" +
		"   =empty-key-ignored\n" +
		"MUXIAOKUI_TEST_PLAIN=hello\n" +
		`MUXIAOKUI_TEST_DOUBLE_QUOTED = "quoted value"` + "\n" +
		`MUXIAOKUI_TEST_SINGLE_QUOTED = 'single quoted'` + "\n" +
		`MUXIAOKUI_TEST_WITH_EQUALS = a=1&b=2=3` + "\n" +
		"  MUXIAOKUI_TEST_TRIMMED_KEY  =   trimmed  \n" +
		"MUXIAOKUI_TEST_EMPTY_VAL=\n" +
		existingKey + "=should-not-override\n" +
		existingEmptyKey + "=should-not-override-empty\n"

	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	if err := loadDotEnvIfPresent(envPath); err != nil {
		t.Fatalf("loadDotEnvIfPresent failed: %v", err)
	}

	expectations := map[string]string{
		"MUXIAOKUI_TEST_PLAIN":         "hello",
		"MUXIAOKUI_TEST_DOUBLE_QUOTED": "quoted value",
		"MUXIAOKUI_TEST_SINGLE_QUOTED": "single quoted",
		"MUXIAOKUI_TEST_WITH_EQUALS":   "a=1&b=2=3",
		"MUXIAOKUI_TEST_TRIMMED_KEY":   "trimmed",
		"MUXIAOKUI_TEST_EMPTY_VAL":     "",
		existingKey:                    "keep-me",
		existingEmptyKey:               "",
	}
	for k, want := range expectations {
		got, ok := os.LookupEnv(k)
		if !ok {
			t.Fatalf("expected env %s to be set", k)
		}
		if got != want {
			t.Fatalf("env %s = %q, want %q", k, got, want)
		}
	}
	if _, ok := os.LookupEnv("COMMENT_KEY"); ok {
		t.Fatal("commented key must not be loaded into env")
	}
}

func TestResolveProjectBaseDir(t *testing.T) {
	t.Run("backend subdir falls back to parent when doc dir exists", func(t *testing.T) {
		root := t.TempDir()
		backendDir := filepath.Join(root, "backend")
		if err := os.MkdirAll(backendDir, 0o755); err != nil {
			t.Fatalf("mkdir backend: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(root, "doc"), 0o755); err != nil {
			t.Fatalf("mkdir doc: %v", err)
		}
		resolvedBackend := chdirForTest(t, backendDir)
		wantParent := filepath.Dir(resolvedBackend)

		if got := resolveProjectBaseDir(); got != wantParent {
			t.Fatalf("resolveProjectBaseDir() = %q, want parent %q", got, wantParent)
		}
	})

	t.Run("backend subdir stays in wd without doc marker", func(t *testing.T) {
		root := t.TempDir()
		backendDir := filepath.Join(root, "backend")
		if err := os.MkdirAll(backendDir, 0o755); err != nil {
			t.Fatalf("mkdir backend: %v", err)
		}
		resolvedBackend := chdirForTest(t, backendDir)

		if got := resolveProjectBaseDir(); got != resolvedBackend {
			t.Fatalf("resolveProjectBaseDir() = %q, want current wd %q", got, resolvedBackend)
		}
	})

	appMarkers := []struct {
		name      string
		appFolder string
		marker    string
		isDir     bool
	}{
		{name: "Chinese desktop launcher", appFolder: "app", marker: "沐小葵桌宠.exe"},
		{name: "English desktop launcher", appFolder: "App", marker: "muxiaokui-desktop.exe"},
		{name: "defaults dir", appFolder: "app", marker: "defaults", isDir: true},
	}
	for _, tc := range appMarkers {
		t.Run("app subdir falls back to parent on "+tc.name, func(t *testing.T) {
			root := t.TempDir()
			appDir := filepath.Join(root, tc.appFolder)
			if err := os.MkdirAll(appDir, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", tc.appFolder, err)
			}
			markerPath := filepath.Join(root, tc.marker)
			if tc.isDir {
				if err := os.MkdirAll(markerPath, 0o755); err != nil {
					t.Fatalf("mkdir marker: %v", err)
				}
			} else {
				writeEmptyFile(t, markerPath)
			}

			resolvedApp := chdirForTest(t, appDir)
			wantParent := filepath.Dir(resolvedApp)
			if got := resolveProjectBaseDir(); got != wantParent {
				t.Fatalf("resolveProjectBaseDir() = %q, want parent %q", got, wantParent)
			}
		})
	}

	t.Run("app subdir stays in wd without release markers", func(t *testing.T) {
		root := t.TempDir()
		appDir := filepath.Join(root, "app")
		if err := os.MkdirAll(appDir, 0o755); err != nil {
			t.Fatalf("mkdir app: %v", err)
		}
		resolvedApp := chdirForTest(t, appDir)

		if got := resolveProjectBaseDir(); got != resolvedApp {
			t.Fatalf("resolveProjectBaseDir() = %q, want current wd %q", got, resolvedApp)
		}
	})

	t.Run("regular directory returns wd unchanged", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "custom-root")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir custom-root: %v", err)
		}
		resolvedDir := chdirForTest(t, dir)

		if got := resolveProjectBaseDir(); got != resolvedDir {
			t.Fatalf("resolveProjectBaseDir() = %q, want %q", got, resolvedDir)
		}
	})
}
