package runtimebin

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// FindPortablePythonBin returns the first existing portable Python executable under <rtDir>/python,
// pruning uv minor-version junctions first when a physical patch directory exists alongside them.
func FindPortablePythonBin(rtDir string) string {
	PrunePortablePythonJunctions(rtDir)
	return firstExistingFile(PortablePythonCandidates(rtDir))
}

// PortablePythonCandidates returns ordered portable Python interpreter candidates under <rtDir>/python.
// Real physical installation directories (e.g. cpython-3.12.16-windows-x86_64-none) always precede any
// symlink/junction aliases (e.g. cpython-3.12-windows-x86_64-none) so Windows RedirectionGuard never
// trips over non-elevated NTFS mount points (os error 448).
func PortablePythonCandidates(rtDir string) []string {
	trimmed := strings.TrimSpace(rtDir)
	if trimmed == "" {
		return nil
	}
	pyDir := filepath.Join(filepath.Clean(trimmed), "python")
	cands := pythonExeInInstallDir(pyDir)
	entries, err := os.ReadDir(pyDir)
	if err != nil {
		return cands
	}
	var realDirs []string
	var linkDirs []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		fullPath := filepath.Join(pyDir, name)
		if isSymlinkOrReparseEntry(pyDir, entry) {
			linkDirs = append(linkDirs, fullPath)
			continue
		}
		if entry.IsDir() {
			realDirs = append(realDirs, fullPath)
		}
	}
	sortPythonInstallDirs(realDirs)
	sortPythonInstallDirs(linkDirs)
	for _, dir := range realDirs {
		cands = append(cands, pythonExeInInstallDir(dir)...)
	}
	for _, dir := range linkDirs {
		cands = append(cands, pythonExeInInstallDir(dir)...)
	}
	return cands
}

// PrunePortablePythonJunctions removes uv-created minor-version directory junctions or symlinks
// (such as cpython-3.12-windows-x86_64-none) under <rtDir>/python once at least one real physical
// Python installation directory exists alongside them. Removing the non-admin NTFS junction prevents
// Windows 11 RedirectionGuard from failing uv scans of UV_PYTHON_INSTALL_DIR with os error 448.
func PrunePortablePythonJunctions(rtDir string) int {
	trimmed := strings.TrimSpace(rtDir)
	if trimmed == "" {
		return 0
	}
	pyDir := filepath.Join(filepath.Clean(trimmed), "python")
	entries, err := os.ReadDir(pyDir)
	if err != nil {
		return 0
	}
	hasRealPython := false
	var reparsePaths []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		fullPath := filepath.Join(pyDir, name)
		if isSymlinkOrReparseEntry(pyDir, entry) {
			reparsePaths = append(reparsePaths, fullPath)
			continue
		}
		if entry.IsDir() && firstExistingFile(pythonExeInInstallDir(fullPath)) != "" {
			hasRealPython = true
		}
	}
	if !hasRealPython || len(reparsePaths) == 0 {
		return 0
	}
	removed := 0
	for _, p := range reparsePaths {
		if os.Remove(p) == nil {
			removed++
		}
	}
	return removed
}

// HealVoiceVenvPyvenvCfg updates pyvenv.cfg inside role voice virtual environments if its `home`
// key points to a pruned or untrusted junction under <rtDir>/python, redirecting it to filepath.Dir(realPyBin).
func HealVoiceVenvPyvenvCfg(rtDir, baseDir, venvName, realPyBin string) {
	if strings.TrimSpace(rtDir) == "" || strings.TrimSpace(realPyBin) == "" {
		return
	}
	absPyDir, err := filepath.Abs(filepath.Join(filepath.Clean(rtDir), "python"))
	if err != nil {
		return
	}
	absRealPy, err := filepath.Abs(realPyBin)
	if err != nil {
		return
	}
	realHome := filepath.Dir(absRealPy)
	pyDirPrefix := strings.ToLower(absPyDir + string(filepath.Separator))

	dirs, _ := voiceVenvSearchDirs(rtDir, baseDir, venvName)
	for _, venvDir := range dirs {
		cfgPath := filepath.Join(venvDir, "pyvenv.cfg")
		raw, readErr := os.ReadFile(cfgPath)
		if readErr != nil {
			continue
		}
		lines := strings.Split(string(raw), "\n")
		changed := false
		for i, line := range lines {
			key, val, ok := strings.Cut(line, "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(key), "home") {
				continue
			}
			oldHome := filepath.Clean(strings.TrimSpace(strings.TrimRight(val, "\r")))
			if oldHome == "" || strings.EqualFold(oldHome, realHome) {
				continue
			}
			if !strings.HasPrefix(strings.ToLower(oldHome), pyDirPrefix) {
				continue
			}
			info, lstatErr := os.Lstat(oldHome)
			if lstatErr == nil && info.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
				continue
			}
			suffix := ""
			if strings.HasSuffix(line, "\r") {
				suffix = "\r"
			}
			lines[i] = "home = " + realHome + suffix
			changed = true
		}
		if changed {
			_ = os.WriteFile(cfgPath, []byte(strings.Join(lines, "\n")), 0o644)
		}
	}
}

func pythonExeInInstallDir(dir string) []string {
	return []string{
		filepath.Join(dir, "python.exe"),
		filepath.Join(dir, "bin", "python3"),
		filepath.Join(dir, "bin", "python"),
	}
}

func isSymlinkOrReparseEntry(parentDir string, entry fs.DirEntry) bool {
	if entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return true
	}
	info, err := os.Lstat(filepath.Join(parentDir, entry.Name()))
	if err != nil {
		return false
	}
	return info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0
}

func sortPythonInstallDirs(dirs []string) {
	sort.Slice(dirs, func(i, j int) bool {
		bi := filepath.Base(dirs[i])
		bj := filepath.Base(dirs[j])
		vi := parsePythonDirVersion(bi)
		vj := parsePythonDirVersion(bj)
		if len(vi) != len(vj) {
			return len(vi) > len(vj)
		}
		for k := 0; k < len(vi); k++ {
			if vi[k] != vj[k] {
				return vi[k] > vj[k]
			}
		}
		return bi > bj
	})
}

func parsePythonDirVersion(base string) []int {
	rest := base
	if idx := strings.IndexByte(rest, '-'); idx >= 0 {
		rest = rest[idx+1:]
	}
	if idx := strings.IndexByte(rest, '-'); idx >= 0 {
		rest = rest[:idx]
	}
	parts := strings.Split(rest, ".")
	nums := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		nums = append(nums, n)
	}
	return nums
}
