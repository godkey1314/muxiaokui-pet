package live2d

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/fsutil"
)

func allowedServeMime(rel string) (string, bool) {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(rel))) {
	case ".json":
		return "application/json; charset=utf-8", true
	case ".moc3":
		return "application/octet-stream", true
	case ".png":
		return "image/png", true
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".webp":
		return "image/webp", true
	case ".wav":
		return "audio/wav", true
	case ".mp3":
		return "audio/mpeg", true
	case ".ogg":
		return "audio/ogg", true
	default:
		return "", false
	}
}

func isAllowedLive2DImportFile(rel string) bool {
	if strings.EqualFold(rel, metaFileName) {
		return false
	}
	if _, ok := allowedServeMime(rel); ok {
		return true
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(rel)))
	return ext == ".txt" || ext == ".md"
}

func isIgnoredArchiveEntry(normRel string) bool {
	parts := strings.Split(normRel, "/")
	for _, seg := range parts {
		if strings.EqualFold(seg, "__MACOSX") || strings.EqualFold(seg, ".DS_Store") || strings.EqualFold(seg, "Thumbs.db") || strings.HasPrefix(seg, "._") {
			return true
		}
	}
	return false
}

func findCommonSingleRootDir(get func(int) string, n int) string {
	if n == 0 {
		return ""
	}
	var root string
	for i := 0; i < n; i++ {
		rel := get(i)
		slashIdx := strings.IndexByte(rel, '/')
		if slashIdx <= 0 {
			return ""
		}
		top := rel[:slashIdx]
		if root == "" {
			root = top
		} else if root != top {
			return ""
		}
	}
	return root
}

func normalizeZipRelPath(raw string) (string, bool) {
	cleaned := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	cleaned = strings.TrimPrefix(cleaned, "./")
	if cleaned == "" || strings.HasPrefix(cleaned, "/") || strings.Contains(cleaned, "\x00") || strings.Contains(cleaned, ":") {
		return "", false
	}
	parts := strings.Split(cleaned, "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") || isWindowsReservedName(seg) {
			return "", false
		}
		out = append(out, seg)
	}
	if len(out) == 0 {
		return "", false
	}
	return strings.Join(out, "/"), true
}

func isWindowsReservedName(seg string) bool {
	return fsutil.IsWindowsReservedName(seg)
}

func safeJoin(root, rel string) (string, error) {
	return fsutil.SafeJoin(root, rel)
}

func resolveContainedFile(rootDir, modelDir, rel string) (string, error) {
	target, err := safeJoin(modelDir, rel)
	if err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(rootDir)
	if err != nil {
		return "", err
	}
	realModelDir, err := filepath.EvalSymlinks(modelDir)
	if err != nil {
		return "", err
	}
	if !isSubpath(realRoot, realModelDir) {
		return "", errors.New("model directory symlink escapes live2d root")
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	if !isSubpath(realModelDir, realTarget) {
		return "", errors.New("file symlink escapes model root")
	}
	return realTarget, nil
}

func isSubpath(root, target string) bool {
	return fsutil.IsSubpath(root, target)
}

func isValidModelID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func isValidPrivateModelID(id string) bool {
	if !strings.HasPrefix(id, PrivateModelPrefix) || len(id) <= len(PrivateModelPrefix) || len(id) > 64 {
		return false
	}
	first := id[len(PrivateModelPrefix)]
	if !((first >= 'a' && first <= 'z') || (first >= '0' && first <= '9')) {
		return false
	}
	return isValidModelID(id)
}

func slugifyForID(raw string) string {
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
	return strings.Trim(b.String(), "-")
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}
