package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ErrPathEscapesRoot indicates a relative path attempted to escape its confined root directory.
var ErrPathEscapesRoot = errors.New("path escapes root")

// SafeJoin confines rel strictly beneath root, rejecting NUL bytes, blanks, absolute or
// drive-relative paths, leading separators, parent traversals, and escapes after cleaning.
func SafeJoin(root, rel string) (string, error) {
	if strings.ContainsRune(rel, '\x00') {
		return "", ErrPathEscapesRoot
	}
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "\\") {
		return "", ErrPathEscapesRoot
	}
	normalized := filepath.FromSlash(trimmed)
	if filepath.IsAbs(normalized) || filepath.VolumeName(normalized) != "" {
		return "", ErrPathEscapesRoot
	}
	if strings.HasPrefix(normalized, "/") || strings.HasPrefix(normalized, "\\") {
		return "", ErrPathEscapesRoot
	}
	cleaned := filepath.Clean(normalized)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(os.PathSeparator)) {
		return "", ErrPathEscapesRoot
	}
	absRoot, err := filepath.Abs(filepath.Clean(root))
	if err != nil {
		return "", err
	}
	joined := filepath.Join(absRoot, cleaned)
	if !IsSubpath(absRoot, joined) {
		return "", ErrPathEscapesRoot
	}
	return joined, nil
}

// IsSubpath reports whether target resides strictly beneath root (excluding root itself).
func IsSubpath(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	return !filepath.IsAbs(rel) && !strings.HasPrefix(rel, "/") && !strings.HasPrefix(rel, "\\")
}

// IsWindowsReservedName reports whether seg matches a Windows reserved device name (with or without extension).
func IsWindowsReservedName(seg string) bool {
	base := seg
	if dot := strings.IndexByte(base, '.'); dot >= 0 {
		base = base[:dot]
	}
	switch strings.ToUpper(strings.TrimSpace(base)) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}

// WriteFileAtomic ensures parent directories exist, writes data to a sibling temp file,
// applies perm, closes it, and atomically replaces dstPath using RenameWithRetry.
func WriteFileAtomic(dstPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := RenameWithRetry(tmpPath, dstPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}
