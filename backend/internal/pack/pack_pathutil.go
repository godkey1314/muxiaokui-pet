package pack

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/fsutil"
)

func parseSafeZipPathParts(raw string) ([]string, bool, bool) {
	if raw == "" || strings.ContainsRune(raw, '\x00') {
		return nil, false, false
	}
	// Normalize backslashes only for security validation; still reject drive letters, leading slashes, and .. segments.
	slashed := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(slashed, "/") || strings.Contains(slashed, ":") {
		return nil, false, false
	}
	isDir := strings.HasSuffix(slashed, "/")
	trimmed := strings.TrimSuffix(slashed, "/")
	if trimmed == "" {
		return nil, true, false
	}
	parts := strings.Split(trimmed, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") || strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return nil, false, false
		}
		if isWindowsReservedDeviceName(seg) {
			return nil, false, false
		}
		for _, r := range seg {
			if r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"|?*`, r) {
				return nil, false, false
			}
		}
	}
	return parts, isDir, true
}

func isWindowsReservedDeviceName(seg string) bool {
	return fsutil.IsWindowsReservedName(seg)
}

func normalizeZipRelPath(raw string) (string, bool) {
	parts, isDir, ok := parseSafeZipPathParts(raw)
	if !ok || isDir || len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, "/"), true
}

func allowedImportFileLimit(rel string) (int64, bool) {
	lower := strings.ToLower(rel)
	if lower == "manifest.json" {
		return maxManifestBytes, true
	}
	if lower == voicePackDirName+"/"+voicePackScriptsFilename {
		return maxImportVoiceScriptsBytes, true
	}
	if strings.HasPrefix(lower, voicePackDirName+"/"+voicePackAudioDirName+"/") {
		audioRel := lower[len(voicePackDirName+"/"+voicePackAudioDirName+"/"):]
		if audioRel != "" && !strings.Contains(audioRel, "/") {
			if _, ok := allowedVoicePackAudioMime(audioRel); ok {
				return MaxVoicePackAudioBytes, true
			}
		}
		return 0, false
	}
	ext := strings.ToLower(filepath.Ext(lower))
	switch ext {
	case ".mp4", ".webm":
		return MaxBackdropVideoBytes, true
	case ".wav":
		return MaxRefAudioBytes, true
	case ".jpg", ".jpeg", ".png", ".webp":
		return MaxBackdropImageBytes, true
	default:
		return 0, false
	}
}

// resolveContainedFile enforces fail-closed lexical and symlink containment:
// real(packDir) must stay within real(packsDir) and real(target) must stay within real(packDir).
func resolveContainedFile(packsDir, packDir, rel string) (string, error) {
	target, err := safeJoin(packDir, rel)
	if err != nil {
		return "", err
	}
	realPacksDir, err := filepath.EvalSymlinks(packsDir)
	if err != nil {
		return "", err
	}
	realPackDir, err := filepath.EvalSymlinks(packDir)
	if err != nil {
		return "", err
	}
	if !isSubpath(realPacksDir, realPackDir) {
		return "", errors.New("pack directory symlink escapes packs root")
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	if !isSubpath(realPackDir, realTarget) {
		return "", errors.New("file symlink escapes pack root")
	}
	return realTarget, nil
}

func isSubpath(root, target string) bool {
	return fsutil.IsSubpath(root, target)
}

func allowedVideoMime(rel string) (string, bool) {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(rel))) {
	case ".mp4":
		return "video/mp4", true
	case ".webm":
		return "video/webm", true
	default:
		return "", false
	}
}

func allowedImageMime(rel string) (string, bool) {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(rel))) {
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".png":
		return "image/png", true
	case ".webp":
		return "image/webp", true
	default:
		return "", false
	}
}

func allowedBackdropSpec(rel string) (mimeType, kind string, maxBytes int64, ok bool) {
	if m, imgOk := allowedImageMime(rel); imgOk {
		return m, "image", MaxBackdropImageBytes, true
	}
	if m, vidOk := allowedVideoMime(rel); vidOk {
		return m, "video", MaxBackdropVideoBytes, true
	}
	return "", "", 0, false
}

func isAllowedUploadAudioExt(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".wav", ".mp3", ".m4a", ".mp4", ".aac", ".ogg", ".opus", ".flac", ".webm":
		return true
	default:
		return false
	}
}

func isAllowedUploadVideoExt(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".mp4", ".webm", ".mov", ".mkv":
		return true
	default:
		return false
	}
}

func isValidPackID(id string) bool {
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

func isValidPrivatePackID(id string) bool {
	if !strings.HasPrefix(id, PrivatePackPrefix) || len(id) <= len(PrivatePackPrefix) || len(id) > 64 {
		return false
	}
	rest := id[len(PrivatePackPrefix):]
	first := rest[0]
	if !((first >= 'a' && first <= 'z') || (first >= '0' && first <= '9')) {
		return false
	}
	return isValidPackID(id)
}

func validateManifestTextFields(name, desc, prompt, refText string) error {
	if utf8.RuneCountInString(strings.TrimSpace(name)) > maxNameRunes {
		return fmt.Errorf("%w: 名称不能超过 %d 字符", ErrInvalidMedia, maxNameRunes)
	}
	if utf8.RuneCountInString(strings.TrimSpace(desc)) > maxDescriptionRunes {
		return fmt.Errorf("%w: 简介不能超过 %d 字符", ErrInvalidMedia, maxDescriptionRunes)
	}
	if utf8.RuneCountInString(strings.TrimSpace(prompt)) > maxPromptRunes {
		return fmt.Errorf("%w: 系统提示词不能超过 %d 字符", ErrInvalidMedia, maxPromptRunes)
	}
	if utf8.RuneCountInString(strings.TrimSpace(refText)) > maxRefTextRunes {
		return fmt.Errorf("%w: 参考文案不能超过 %d 字符", ErrInvalidMedia, maxRefTextRunes)
	}
	return nil
}

func sanitizeSlug(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' || r == '.' {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	return out
}

func fallbackName(name, id string) string {
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		return trimmed
	}
	return id
}

func fallbackVersion(v string) string {
	if trimmed := strings.TrimSpace(v); trimmed != "" {
		return trimmed
	}
	return "0.1.0"
}

func fileVersionTag(info os.FileInfo) string {
	return fmt.Sprintf("%d-%d", info.ModTime().UnixNano(), info.Size())
}

func round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}

func randomHex(numBytes int) string {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(buf)
}

func safeJoin(root, rel string) (string, error) {
	joined, err := fsutil.SafeJoin(root, rel)
	if err != nil {
		if errors.Is(err, fsutil.ErrPathEscapesRoot) {
			return "", fmt.Errorf("path escapes pack root: %w", err)
		}
		return "", err
	}
	return joined, nil
}
