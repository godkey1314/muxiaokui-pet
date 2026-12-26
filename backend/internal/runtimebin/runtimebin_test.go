package runtimebin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindDSHEntryScriptResolvesPackageBinAndRejectsTraversal(t *testing.T) {
	ampRoot := filepath.Join(t.TempDir(), "0205_AI_&_Modeling", ".runtime")
	pkgDir := filepath.Join(ampRoot, "dsh", "node_modules", "@deepseek-ai", "dsh")
	outside := filepath.Join(ampRoot, "outside.js")
	if err := os.MkdirAll(filepath.Join(pkgDir, "lib"), 0o755); err != nil {
		t.Fatalf("mkdir pkgDir: %v", err)
	}
	if err := os.WriteFile(outside, []byte("evil"), 0o644); err != nil {
		t.Fatalf("write outside: %v", err)
	}

	// Traversal path in package.json must be rejected (never return outside.js).
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"bin":{"dsh":"../../../../outside.js"}}`), 0o644); err != nil {
		t.Fatalf("write traversal package.json: %v", err)
	}
	if got := FindDSHEntryScript(ampRoot); got != "" {
		t.Fatalf("expected traversal bin path rejected when no fallback exists, got %q", got)
	}

	// Absolute path in package.json must also be rejected.
	absJSON := `{"bin":"` + filepath.ToSlash(outside) + `"}`
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(absJSON), 0o644); err != nil {
		t.Fatalf("write abs package.json: %v", err)
	}
	if got := FindDSHEntryScript(ampRoot); got != "" {
		t.Fatalf("expected absolute bin path rejected, got %q", got)
	}

	// Valid contained map bin path must resolve cleanly under '&' directory.
	entry := filepath.Join(pkgDir, "lib", "custom-bin.js")
	if err := os.WriteFile(entry, []byte("ok"), 0o644); err != nil {
		t.Fatalf("write valid entry: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"bin":{"dsh":"./lib/custom-bin.js"}}`), 0o644); err != nil {
		t.Fatalf("write valid package.json: %v", err)
	}
	if got := FindDSHEntryScript(ampRoot); got != entry {
		t.Fatalf("expected valid map entry %q, got %q", entry, got)
	}

	// Valid string bin form must also resolve cleanly.
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"bin":"lib/custom-bin.js"}`), 0o644); err != nil {
		t.Fatalf("write string bin package.json: %v", err)
	}
	if got := FindDSHEntryScript(ampRoot); got != entry {
		t.Fatalf("expected valid string entry %q, got %q", entry, got)
	}

	// Fallback to standard lib/bin.js when package.json has no bin field.
	fallbackEntry := filepath.Join(pkgDir, "lib", "bin.js")
	if err := os.WriteFile(fallbackEntry, []byte("fallback"), 0o644); err != nil {
		t.Fatalf("write fallback entry: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"name":"@deepseek-ai/dsh"}`), 0o644); err != nil {
		t.Fatalf("write no-bin package.json: %v", err)
	}
	if got := FindDSHEntryScript(ampRoot); got != fallbackEntry {
		t.Fatalf("expected fallback entry %q, got %q", fallbackEntry, got)
	}
}

func TestFindPortableNodeAndDSHBinUnderAmpersandPath(t *testing.T) {
	ampRoot := filepath.Join(t.TempDir(), "AI_&_Modeling", ".runtime")
	nodeBin := filepath.Join(ampRoot, "node", "node.exe")
	dshBin := filepath.Join(ampRoot, "dsh", "node_modules", ".bin", "dsh.cmd")
	for _, p := range []string{nodeBin, dshBin} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	if got := FindPortableNodeBin(ampRoot); got != nodeBin {
		t.Fatalf("FindPortableNodeBin = %q, want %q", got, nodeBin)
	}
	if got := FindDSHBin(ampRoot); got != dshBin {
		t.Fatalf("FindDSHBin = %q, want %q", got, dshBin)
	}
}
