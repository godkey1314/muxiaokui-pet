package runtimebin

import (
	"os"
	"path/filepath"
	"testing"
)

func writeStubFile(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", p, err)
	}
	if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func TestResolveVoiceSidecarDir(t *testing.T) {
	root := t.TempDir()
	if got := ResolveVoiceSidecarDir(root); got != "" {
		t.Fatalf("expected empty when server.py absent, got %q", got)
	}

	appSidecar := filepath.Join(root, "app", "sidecars", "voice")
	writeStubFile(t, filepath.Join(appSidecar, "server.py"))
	if got := ResolveVoiceSidecarDir(root); got != appSidecar {
		t.Fatalf("expected app sidecar %q, got %q", appSidecar, got)
	}

	devSidecar := filepath.Join(root, "sidecars", "voice")
	writeStubFile(t, filepath.Join(devSidecar, "server.py"))
	if got := ResolveVoiceSidecarDir(root); got != devSidecar {
		t.Fatalf("expected root sidecars/voice %q preferred over app/, got %q", devSidecar, got)
	}
}

func TestVoiceVenvIsolatedPriorityAndLegacyFallback(t *testing.T) {
	root := t.TempDir()
	rtDir := filepath.Join(root, ".runtime")
	appSidecar := filepath.Join(root, "app", "sidecars", "voice")
	writeStubFile(t, filepath.Join(appSidecar, "server.py"))

	// Neither isolated nor legacy exists.
	if py, dir := FindVoiceVenvPython(rtDir, root, VoiceSttVenvName); py != "" || dir != "" {
		t.Fatalf("expected empty when no venv exists, got py=%q dir=%q", py, dir)
	}
	wantIsolatedDir := VoiceVenvTargetDir(rtDir, VoiceSttVenvName)
	if got := ResolveVoiceVenvDir(rtDir, appSidecar, VoiceSttVenvName); got != wantIsolatedDir {
		t.Fatalf("default venv dir should target isolated .runtime path %q, got %q", wantIsolatedDir, got)
	}

	// Only legacy exists -> read-only fallback finds it.
	legacyDir := filepath.Join(appSidecar, VoiceSttVenvName)
	legacyPy := filepath.Join(legacyDir, "Scripts", "python.exe")
	writeStubFile(t, legacyPy)

	if py, dir := FindVoiceVenvPython(rtDir, root, VoiceSttVenvName); py != legacyPy || dir != legacyDir {
		t.Fatalf("expected legacy fallback (%q, %q), got (%q, %q)", legacyPy, legacyDir, py, dir)
	}
	if got := ResolveVoiceVenvDir(rtDir, appSidecar, VoiceSttVenvName); got != legacyDir {
		t.Fatalf("expected ResolveVoiceVenvDir fallback %q, got %q", legacyDir, got)
	}

	// Both isolated and legacy exist -> isolated .runtime/voice-venvs/ must win.
	isolatedPy := filepath.Join(wantIsolatedDir, "Scripts", "python.exe")
	writeStubFile(t, isolatedPy)

	if py, dir := FindVoiceVenvPython(rtDir, root, VoiceSttVenvName); py != isolatedPy || dir != wantIsolatedDir {
		t.Fatalf("expected isolated venv (%q, %q), got (%q, %q)", isolatedPy, wantIsolatedDir, py, dir)
	}
	if got := ResolveVoiceVenvDir(rtDir, appSidecar, VoiceSttVenvName); got != wantIsolatedDir {
		t.Fatalf("expected ResolveVoiceVenvDir isolated %q, got %q", wantIsolatedDir, got)
	}

	cands, sidecarDir := VoiceVenvPythonCandidates(rtDir, root, VoiceSttVenvName)
	if sidecarDir != appSidecar {
		t.Fatalf("expected sidecarDir %q, got %q", appSidecar, sidecarDir)
	}
	if len(cands) == 0 || cands[0] != isolatedPy {
		t.Fatalf("expected first candidate to be isolated python %q, got %v", isolatedPy, cands)
	}
}

func TestVoiceVenvEmptyAndWhitespaceInputs(t *testing.T) {
	if got := VoiceVenvTargetDir("", VoiceSttVenvName); got != "" {
		t.Fatalf("expected empty target for blank runtimeDir, got %q", got)
	}
	if got := VoiceVenvTargetDir("   ", VoiceSttVenvName); got != "" {
		t.Fatalf("expected empty target for whitespace runtimeDir, got %q", got)
	}
	if got := VoiceVenvTargetDir("/rt", "   "); got != "" {
		t.Fatalf("expected empty target for whitespace venvName, got %q", got)
	}
	if got := VoiceVenvPythonInDir("   "); got != nil {
		t.Fatalf("expected nil candidates for whitespace venvDir, got %v", got)
	}
	if got := ResolveVoiceVenvDir("/rt", "/sc", "  "); got != "" {
		t.Fatalf("expected empty venv dir for whitespace venvName, got %q", got)
	}
}
