package runtimebin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// FindPortableNodeBin locates the project-isolated Node.js executable under ./.runtime/node.
func FindPortableNodeBin(rtDir string) string {
	return firstExistingFile([]string{
		filepath.Join(rtDir, "node", "node.exe"),
		filepath.Join(rtDir, "node", "bin", "node"),
	})
}

// FindDSHBin locates the npm-generated DSH wrapper binary under ./.runtime/dsh/node_modules/.bin.
func FindDSHBin(rtDir string) string {
	return firstExistingFile([]string{
		filepath.Join(rtDir, "dsh", "node_modules", ".bin", "dsh.cmd"),
		filepath.Join(rtDir, "dsh", "node_modules", ".bin", "dsh"),
	})
}

// FindDSHEntryScript resolves the JavaScript CLI entrypoint of @deepseek-ai/dsh under ./.runtime/dsh
// so callers can run it directly with portable node.exe (avoiding Windows cmd.exe '&' parsing bugs).
// Relative paths declared in package.json `bin` are strictly confined inside the @deepseek-ai/dsh package root.
func FindDSHEntryScript(rtDir string) string {
	absRtDir, err := filepath.Abs(rtDir)
	if err != nil {
		return ""
	}
	evalRtDir, err := filepath.EvalSymlinks(absRtDir)
	if err != nil {
		return ""
	}
	pkgDir := filepath.Join(absRtDir, "dsh", "node_modules", "@deepseek-ai", "dsh")
	absPkgDir, err := filepath.Abs(pkgDir)
	if err != nil {
		return ""
	}
	evalPkgDir, err := filepath.EvalSymlinks(absPkgDir)
	if err != nil || !isStrictlyInside(evalRtDir, evalPkgDir) {
		return ""
	}
	pkgJSONPath := filepath.Join(absPkgDir, "package.json")
	if raw, err := os.ReadFile(pkgJSONPath); err == nil {
		var meta struct {
			Bin any `json:"bin"`
		}
		if json.Unmarshal(raw, &meta) == nil {
			switch v := meta.Bin.(type) {
			case string:
				if p := resolveContainedFile(absPkgDir, evalPkgDir, v); p != "" {
					return p
				}
			case map[string]any:
				if rawBin, ok := v["dsh"].(string); ok {
					if p := resolveContainedFile(absPkgDir, evalPkgDir, rawBin); p != "" {
						return p
					}
				}
			}
		}
	}
	for _, rel := range []string{"bin/dsh.js", "lib/bin.js", "dist/bin.js"} {
		if p := resolveContainedFile(absPkgDir, evalPkgDir, rel); p != "" {
			return p
		}
	}
	return ""
}

func resolveContainedFile(absRoot, evalRoot, rawRel string) string {
	trimmed := strings.TrimSpace(rawRel)
	if trimmed == "" {
		return ""
	}
	nativeRel := filepath.FromSlash(trimmed)
	if filepath.IsAbs(nativeRel) {
		return ""
	}
	candidate := filepath.Clean(filepath.Join(absRoot, nativeRel))
	if !isStrictlyInside(absRoot, candidate) {
		return ""
	}
	info, err := os.Stat(candidate)
	if err != nil || info.IsDir() {
		return ""
	}
	// Fail-closed dual EvalSymlinks check matching pack/live2d confinement policy.
	evalCand, errCand := filepath.EvalSymlinks(candidate)
	if errCand != nil || !isStrictlyInside(evalRoot, evalCand) {
		return ""
	}
	return candidate
}

func isStrictlyInside(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func firstExistingFile(candidates []string) string {
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}
