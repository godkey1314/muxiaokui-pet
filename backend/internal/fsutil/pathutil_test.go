package fsutil

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSafeJoinRejectsUnsafeAndAllowsValidSubpaths(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "base")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("mkdir root: %v", err)
	}

	rejected := []struct {
		name string
		rel  string
	}{
		{name: "nul_byte", rel: "a\x00b"},
		{name: "empty", rel: ""},
		{name: "whitespace", rel: "   \t\n "},
		{name: "dot", rel: "."},
		{name: "drive_abs", rel: `C:\a`},
		{name: "drive_relative", rel: `C:a`},
		{name: "leading_slash", rel: "/a"},
		{name: "leading_backslash", rel: `\a`},
		{name: "parent_dotdot", rel: ".."},
		{name: "parent_escape", rel: "../x"},
		{name: "nested_escape", rel: "sub/../../x"},
		{name: "sibling_prefix", rel: "../base-sibling/file.txt"},
	}

	for _, tc := range rejected {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			got, err := SafeJoin(root, tc.rel)
			if !errors.Is(err, ErrPathEscapesRoot) {
				t.Fatalf("SafeJoin(%q, %q) = (%q, %v), want ErrPathEscapesRoot", root, tc.rel, got, err)
			}
		})
	}

	valid := []struct {
		name string
		rel  string
		want string
	}{
		{name: "single_file", rel: "manifest.json", want: filepath.Join(root, "manifest.json")},
		{name: "nested_slash", rel: "assets/img/hero.png", want: filepath.Join(root, "assets", "img", "hero.png")},
		{name: "cleaned_inner_dotdot", rel: "assets/../assets/hero.png", want: filepath.Join(root, "assets", "hero.png")},
		{name: "trimmed_whitespace", rel: "  sub/data.json  ", want: filepath.Join(root, "sub", "data.json")},
	}

	for _, tc := range valid {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			got, err := SafeJoin(root, tc.rel)
			if err != nil {
				t.Fatalf("SafeJoin(%q, %q) unexpected error: %v", root, tc.rel, err)
			}
			if got != tc.want {
				t.Fatalf("SafeJoin(%q, %q) = %q, want %q", root, tc.rel, got, tc.want)
			}
		})
	}
}

func TestIsSubpath(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "base")
	sibling := filepath.Join(parent, "base-sibling")

	cases := []struct {
		name   string
		target string
		want   bool
	}{
		{name: "same_dir", target: root, want: false},
		{name: "direct_child", target: filepath.Join(root, "file.txt"), want: true},
		{name: "deep_child", target: filepath.Join(root, "a", "b", "file.txt"), want: true},
		{name: "parent_dir", target: parent, want: false},
		{name: "sibling_dir", target: sibling, want: false},
		{name: "sibling_child", target: filepath.Join(sibling, "file.txt"), want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsSubpath(root, tc.target); got != tc.want {
				t.Fatalf("IsSubpath(%q, %q) = %v, want %v", root, tc.target, got, tc.want)
			}
		})
	}
}

func TestIsWindowsReservedName(t *testing.T) {
	reserved := []string{
		"CON", "con", "PRN.txt", "Aux.png", "nul", " nul ",
		"COM1", "com3.json", "COM9", "LPT1", "lpt4.wav", "LPT9",
	}
	for _, seg := range reserved {
		if !IsWindowsReservedName(seg) {
			t.Fatalf("IsWindowsReservedName(%q) = false, want true", seg)
		}
	}

	allowed := []string{
		"", "COM0", "COM10", "LPT0", "LPT10", "console", "my-nul.txt", "normal.json",
	}
	for _, seg := range allowed {
		if IsWindowsReservedName(seg) {
			t.Fatalf("IsWindowsReservedName(%q) = true, want false", seg)
		}
	}
}

func TestWriteFileAtomicCreatesDirsOverwritesPermsAndLeavesNoTempFiles(t *testing.T) {
	root := t.TempDir()
	dst := filepath.Join(root, "nested", "dir", "config.json")

	first := []byte(`{"v":1}`)
	if err := WriteFileAtomic(dst, first, 0o600); err != nil {
		t.Fatalf("initial WriteFileAtomic: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read after initial write: %v", err)
	}
	if !bytes.Equal(got, first) {
		t.Fatalf("got %q, want %q", got, first)
	}
	assertNoTempFiles(t, filepath.Dir(dst))

	info, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("stat after initial write: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("got perm %o, want 0600", perm)
		}
	} else if info.Mode().Perm()&0o600 != 0o600 {
		t.Fatalf("expected owner read/write bits on Windows, got perm %o", info.Mode().Perm())
	}

	// Overwrite with new payload and verify read-only permission bit is applied cleanly.
	second := []byte(`{"v":2,"updated":true}`)
	roDst := filepath.Join(root, "nested", "dir", "readonly.txt")
	if err := WriteFileAtomic(dst, second, 0o644); err != nil {
		t.Fatalf("overwrite WriteFileAtomic: %v", err)
	}
	got, err = os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read after overwrite: %v", err)
	}
	if !bytes.Equal(got, second) {
		t.Fatalf("got %q, want %q", got, second)
	}
	if runtime.GOOS != "windows" {
		info, err = os.Stat(dst)
		if err != nil {
			t.Fatalf("stat after overwrite: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o644 {
			t.Fatalf("got perm %o, want 0644", perm)
		}
	}
	if err := WriteFileAtomic(roDst, []byte("ro"), 0o444); err != nil {
		t.Fatalf("readonly WriteFileAtomic: %v", err)
	}
	roInfo, err := os.Stat(roDst)
	if err != nil {
		t.Fatalf("stat readonly file: %v", err)
	}
	if roInfo.Mode().Perm()&0o222 != 0 {
		t.Fatalf("expected write bits cleared for 0444 file, got perm %o", roInfo.Mode().Perm())
	}
	t.Cleanup(func() {
		_ = os.Chmod(roDst, 0o644)
	})

	assertNoTempFiles(t, filepath.Dir(dst))
}

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir %s: %v", dir, err)
	}
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), ".tmp-") {
			t.Fatalf("leftover temp file %q in %s", ent.Name(), dir)
		}
	}
}
