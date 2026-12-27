package runtimebin

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func createTestDirJunctionOrSymlink(t *testing.T, targetDir, linkDir string) {
	t.Helper()
	if err := os.Symlink(targetDir, linkDir); err == nil {
		return
	} else if runtime.GOOS != "windows" {
		t.Fatalf("os.Symlink(%q, %q) failed: %v", targetDir, linkDir, err)
	}
	out, err := exec.Command("cmd", "/c", "mklink", "/J", linkDir, targetDir).CombinedOutput()
	if err != nil {
		t.Fatalf("mklink /J %q %q failed: %v (%s)", linkDir, targetDir, err, strings.TrimSpace(string(out)))
	}
}

func TestPortablePythonCandidatesPrefersPhysicalPatchDirAndPrunesJunction(t *testing.T) {
	rtDir := filepath.Join(t.TempDir(), ".runtime")
	pyRoot := filepath.Join(rtDir, "python")
	realOld := filepath.Join(pyRoot, "cpython-3.12.9-windows-x86_64-none")
	realNew := filepath.Join(pyRoot, "cpython-3.12.16-windows-x86_64-none")
	junctionAlias := filepath.Join(pyRoot, "cpython-3.12-windows-x86_64-none")

	for _, dir := range []string{realOld, realNew, filepath.Join(pyRoot, ".temp")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	oldExe := filepath.Join(realOld, "python.exe")
	newExe := filepath.Join(realNew, "python.exe")
	for _, exe := range []string{oldExe, newExe} {
		if err := os.WriteFile(exe, []byte("stub"), 0o755); err != nil {
			t.Fatalf("write %s: %v", exe, err)
		}
	}
	if err := os.WriteFile(filepath.Join(pyRoot, ".lock"), nil, 0o644); err != nil {
		t.Fatalf("write .lock: %v", err)
	}
	createTestDirJunctionOrSymlink(t, realNew, junctionAlias)

	// Even before pruning, PortablePythonCandidates must place physical patch dirs ahead of the junction,
	// and newer patch 3.12.16 ahead of 3.12.9.
	cands := PortablePythonCandidates(rtDir)
	idxNew, idxOld, idxAlias := -1, -1, -1
	aliasExe := filepath.Join(junctionAlias, "python.exe")
	for i, c := range cands {
		switch c {
		case newExe:
			idxNew = i
		case oldExe:
			idxOld = i
		case aliasExe:
			idxAlias = i
		}
	}
	if idxNew < 0 || idxOld < 0 || idxAlias < 0 {
		t.Fatalf("missing expected candidates: idxNew=%d idxOld=%d idxAlias=%d cands=%v", idxNew, idxOld, idxAlias, cands)
	}
	if !(idxNew < idxOld && idxOld < idxAlias) {
		t.Fatalf("expected physical 3.12.16 < physical 3.12.9 < junction 3.12, got idxNew=%d idxOld=%d idxAlias=%d", idxNew, idxOld, idxAlias)
	}

	// FindPortablePythonBin prunes the junction without touching the physical target or .lock/.temp.
	gotBin := FindPortablePythonBin(rtDir)
	if gotBin != newExe {
		t.Fatalf("FindPortablePythonBin = %q, want %q", gotBin, newExe)
	}
	if _, err := os.Lstat(junctionAlias); !os.IsNotExist(err) {
		t.Fatalf("expected junction %q to be pruned, lstat err=%v", junctionAlias, err)
	}
	if _, err := os.Stat(newExe); err != nil {
		t.Fatalf("physical python target must remain intact after junction prune: %v", err)
	}
	if _, err := os.Stat(filepath.Join(pyRoot, ".lock")); err != nil {
		t.Fatalf("expected .lock file untouched: %v", err)
	}
}

func TestPrunePortablePythonJunctionsPreservesSoleSymlinkWhenNoPhysicalDir(t *testing.T) {
	tmp := t.TempDir()
	extPyDir := filepath.Join(tmp, "external-py")
	if err := os.MkdirAll(extPyDir, 0o755); err != nil {
		t.Fatalf("mkdir ext: %v", err)
	}
	extExe := filepath.Join(extPyDir, "python.exe")
	if err := os.WriteFile(extExe, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write ext python: %v", err)
	}

	rtDir := filepath.Join(tmp, ".runtime")
	pyRoot := filepath.Join(rtDir, "python")
	if err := os.MkdirAll(pyRoot, 0o755); err != nil {
		t.Fatalf("mkdir pyRoot: %v", err)
	}
	soleLink := filepath.Join(pyRoot, "cpython-3.12-custom")
	createTestDirJunctionOrSymlink(t, extPyDir, soleLink)

	if removed := PrunePortablePythonJunctions(rtDir); removed != 0 {
		t.Fatalf("must not prune sole link when no physical dir exists, removed=%d", removed)
	}
	if _, err := os.Lstat(soleLink); err != nil {
		t.Fatalf("expected sole link preserved: %v", err)
	}
}

func TestHealVoiceVenvPyvenvCfgRewritesPrunedJunctionHome(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	realDir := filepath.Join(rtDir, "python", "cpython-3.12.16-windows-x86_64-none")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatalf("mkdir realDir: %v", err)
	}
	realExe := filepath.Join(realDir, "python.exe")
	if err := os.WriteFile(realExe, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write realExe: %v", err)
	}
	prunedJunction := filepath.Join(rtDir, "python", "cpython-3.12-windows-x86_64-none")

	venvDir := VoiceVenvTargetDir(rtDir, VoiceTtsVenvName)
	if err := os.MkdirAll(venvDir, 0o755); err != nil {
		t.Fatalf("mkdir venvDir: %v", err)
	}
	cfgPath := filepath.Join(venvDir, "pyvenv.cfg")
	orig := "home = " + prunedJunction + "\r\nimplementation = CPython\r\nversion_info = 3.12.16\r\n"
	if err := os.WriteFile(cfgPath, []byte(orig), 0o644); err != nil {
		t.Fatalf("write pyvenv.cfg: %v", err)
	}

	HealVoiceVenvPyvenvCfg(rtDir, root, VoiceTtsVenvName, realExe)

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read healed pyvenv.cfg: %v", err)
	}
	wantLine := "home = " + realDir + "\r\n"
	if !strings.Contains(string(raw), wantLine) {
		t.Fatalf("expected pyvenv.cfg rewritten to physical home %q, got:\n%s", wantLine, string(raw))
	}
}
