package runtimebin

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	// VoiceVenvsSubdir isolates local Python voice virtual environments under .runtime/
	// so in-place app/ upgrades never wipe multi-gigabyte PyTorch environments.
	VoiceVenvsSubdir = "voice-venvs"
	VoiceSttVenvName = ".venv-stt"
	VoiceTtsVenvName = ".venv-tts"
)

// ResolveVoiceSidecarDir locates the directory containing the local voice sidecar server.py.
func ResolveVoiceSidecarDir(baseDir string) string {
	trimmed := strings.TrimSpace(baseDir)
	if trimmed == "" {
		return ""
	}
	for _, dir := range []string{
		filepath.Join(trimmed, "sidecars", "voice"),
		filepath.Join(trimmed, "app", "sidecars", "voice"),
	} {
		if info, err := os.Stat(filepath.Join(dir, "server.py")); err == nil && !info.IsDir() {
			return dir
		}
	}
	return ""
}

// VoiceVenvTargetDir returns the canonical isolated virtualenv directory under runtimeDir.
func VoiceVenvTargetDir(runtimeDir, venvName string) string {
	rt := strings.TrimSpace(runtimeDir)
	name := strings.TrimSpace(venvName)
	if rt == "" || name == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(rt), VoiceVenvsSubdir, name)
}

// VoiceVenvPythonInDir returns the platform Python interpreter candidates inside a single venv root.
func VoiceVenvPythonInDir(venvDir string) []string {
	trimmed := strings.TrimSpace(venvDir)
	if trimmed == "" {
		return nil
	}
	clean := filepath.Clean(trimmed)
	return []string{
		filepath.Join(clean, "Scripts", "python.exe"),
		filepath.Join(clean, "bin", "python"),
		filepath.Join(clean, "bin", "python3"),
	}
}

// VoiceVenvPythonCandidates returns ordered interpreter candidates for a role venv and the resolved
// voice sidecar script directory (empty if server.py is absent). The isolated .runtime/voice-venvs/
// path always takes priority, with read-only fallback to legacy <sidecarDir>/.venv-* locations.
func VoiceVenvPythonCandidates(runtimeDir, baseDir, venvName string) ([]string, string) {
	dirs, sidecarDir := voiceVenvSearchDirs(runtimeDir, baseDir, venvName)
	cands := make([]string, 0, len(dirs)*3)
	for _, dir := range dirs {
		cands = append(cands, VoiceVenvPythonInDir(dir)...)
	}
	return cands, sidecarDir
}

// FindVoiceVenvPython returns the first existing Python interpreter and its enclosing venv root
// directory, preferring the isolated .runtime/voice-venvs/ location before legacy sidecar locations.
func FindVoiceVenvPython(runtimeDir, baseDir, venvName string) (string, string) {
	dirs, _ := voiceVenvSearchDirs(runtimeDir, baseDir, venvName)
	for _, dir := range dirs {
		if py := firstExistingFile(VoiceVenvPythonInDir(dir)); py != "" {
			return py, dir
		}
	}
	return "", ""
}

// ResolveVoiceVenvDir returns the active venv directory for constructing sidecar PATH:
// prefers an existing isolated .runtime/voice-venvs/<venv>, falls back to an existing legacy
// <sidecarDir>/<venv>, and otherwise defaults to the isolated target under runtimeDir.
func ResolveVoiceVenvDir(runtimeDir, sidecarDir, venvName string) string {
	name := strings.TrimSpace(venvName)
	if name == "" {
		return ""
	}
	rt := strings.TrimSpace(runtimeDir)
	if rt != "" {
		isolated := VoiceVenvTargetDir(rt, name)
		if firstExistingFile(VoiceVenvPythonInDir(isolated)) != "" {
			return isolated
		}
	}
	sc := strings.TrimSpace(sidecarDir)
	if sc != "" {
		legacy := filepath.Join(filepath.Clean(sc), name)
		if firstExistingFile(VoiceVenvPythonInDir(legacy)) != "" {
			return legacy
		}
	}
	if rt != "" {
		return VoiceVenvTargetDir(rt, name)
	}
	if sc != "" {
		return filepath.Join(filepath.Clean(sc), name)
	}
	return name
}

func voiceVenvSearchDirs(runtimeDir, baseDir, venvName string) ([]string, string) {
	name := strings.TrimSpace(venvName)
	sidecarDir := ResolveVoiceSidecarDir(baseDir)
	if name == "" {
		return nil, sidecarDir
	}
	var dirs []string
	if isolated := VoiceVenvTargetDir(runtimeDir, name); isolated != "" {
		dirs = append(dirs, isolated)
	}
	if sidecarDir != "" {
		dirs = append(dirs, filepath.Join(sidecarDir, name))
	} else if base := strings.TrimSpace(baseDir); base != "" {
		cleanBase := filepath.Clean(base)
		dirs = append(dirs,
			filepath.Join(cleanBase, "sidecars", "voice", name),
			filepath.Join(cleanBase, "app", "sidecars", "voice", name),
		)
	}
	return dirs, sidecarDir
}
