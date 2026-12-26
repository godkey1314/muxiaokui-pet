package minigame

import (
	"path"
	"strings"

	"muxiaokui-companion/internal/fsutil"
)

var allowedStaticMimeByExt = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "application/javascript; charset=utf-8",
	".mjs":   "application/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".png":   "image/png",
	".webp":  "image/webp",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".gif":   "image/gif",
	".wav":   "audio/wav",
	".mp3":   "audio/mpeg",
	".ogg":   "audio/ogg",
	".woff2": "font/woff2",
}

var allowedManifestImageExts = map[string]struct{}{
	".png":  {},
	".webp": {},
	".jpg":  {},
	".jpeg": {},
	".gif":  {},
}

func isValidGameID(id string) bool {
	if len(id) < 1 || len(id) > 64 {
		return false
	}
	if isWindowsReservedName(id) {
		return false
	}
	for i, r := range id {
		if i == 0 && !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return false
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func isValidPrivateGameID(id string) bool {
	return strings.HasPrefix(id, PrivateGamePrefix) && len(id) > len(PrivateGamePrefix) && isValidGameID(id)
}

func isValidEventKey(key string) bool {
	if len(key) < 1 || len(key) > 64 || strings.Contains(key, "..") {
		return false
	}
	for i, r := range key {
		if i == 0 && !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return false
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return !strings.HasSuffix(key, ".")
}

func isValidSlotKey(key string) bool {
	if len(key) < 1 || len(key) > 48 || isWindowsReservedName(key) {
		return false
	}
	for i, r := range key {
		if i == 0 && !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return false
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func isValidModelScopeID(id string) bool {
	if id == "" || len(id) > 64 || isWindowsReservedName(id) {
		return false
	}
	for i, r := range id {
		if i == 0 && !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return false
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func normalizeRelativePath(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\\\x00\r\n") || strings.HasPrefix(trimmed, "/") {
		return "", false
	}
	if len(trimmed) >= 2 && trimmed[1] == ':' {
		return "", false
	}
	parts := strings.Split(trimmed, "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." || isWindowsReservedName(seg) {
			return "", false
		}
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return "", false
		}
		out = append(out, seg)
	}
	if len(out) == 0 {
		return "", false
	}
	return strings.Join(out, "/"), true
}

// isValidMinigameRelPath enforces strict lowercase ASCII directory and file naming
// inside minigame packages: segments may contain only [a-z0-9._-], cannot start or end
// with a dot, and cannot be Windows reserved device names.
func isValidMinigameRelPath(relPath string) bool {
	if relPath == "" {
		return false
	}
	parts := strings.Split(relPath, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") || strings.HasSuffix(seg, ".") {
			return false
		}
		if isWindowsReservedName(seg) {
			return false
		}
		for _, r := range seg {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
				continue
			}
			return false
		}
	}
	return true
}

func isAllowedStaticFile(relPath string) (string, bool) {
	ext := strings.ToLower(path.Ext(relPath))
	mimeType, ok := allowedStaticMimeByExt[ext]
	return mimeType, ok
}

func isAllowedManifestImageExt(relPath string) bool {
	_, ok := allowedManifestImageExts[strings.ToLower(path.Ext(relPath))]
	return ok
}

func isWindowsReservedName(seg string) bool {
	return fsutil.IsWindowsReservedName(seg)
}

func slugifyGameID(raw string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	res := strings.Trim(b.String(), "-")
	if len(res) > 48 {
		res = strings.TrimRight(res[:48], "-")
	}
	if res == "" || isWindowsReservedName(res) {
		return "game"
	}
	return res
}
