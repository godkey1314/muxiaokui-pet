package live2d

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FingerprintModelDir computes a cross-machine content fingerprint over the exportable files of a
// Live2D model directory (same filter as ExportModelToZip: allowed model files + live2d-meta.json,
// hidden directories and symlinks skipped, independent of mtime and size metadata).
func FingerprintModelDir(dir string) (string, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: 模型目录无效", ErrInvalidFilePath)
	}
	realRoot, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("resolve model dir: %w", err)
	}
	var rels []string
	walkErr := filepath.WalkDir(dir, func(p string, d os.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && p != dir {
				return filepath.SkipDir
			}
			return nil
		}
		rel, rErr := filepath.Rel(dir, p)
		if rErr != nil {
			return rErr
		}
		normRel := filepath.ToSlash(rel)
		if !isAllowedLive2DImportFile(normRel) && !strings.EqualFold(normRel, metaFileName) {
			return nil
		}
		realFile, evalErr := filepath.EvalSymlinks(p)
		if evalErr != nil || !isSubpath(realRoot, realFile) {
			return nil
		}
		rels = append(rels, normRel)
		return nil
	})
	if walkErr != nil {
		return "", fmt.Errorf("scan live2d model dir: %w", walkErr)
	}
	sort.Strings(rels)
	h := sha256.New()
	for _, rel := range rels {
		data, rErr := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if rErr != nil {
			return "", fmt.Errorf("read live2d file %s: %w", rel, rErr)
		}
		sum := sha256.Sum256(data)
		_, _ = io.WriteString(h, rel)
		_, _ = h.Write([]byte{0})
		_, _ = io.WriteString(h, hex.EncodeToString(sum[:]))
		_, _ = h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ModelFingerprint returns the content fingerprint and existence of a local Live2D model.
func (m *Manager) ModelFingerprint(ctx context.Context, modelID string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	id := strings.TrimSpace(modelID)
	if err := m.ValidateModelID(id); err != nil {
		return "", false, err
	}
	m.mu.RLock()
	modelDir, err := m.resolveValidModelDirLocked(id)
	m.mu.RUnlock()
	if err != nil {
		if errors.Is(err, ErrModelNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	fp, err := FingerprintModelDir(modelDir)
	if err != nil {
		return "", false, err
	}
	return fp, true, nil
}
