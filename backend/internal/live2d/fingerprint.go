package live2d

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	var (
		rels           []string
		metaRel        string
		entryRel       string
		entryRelDepth  = 999
	)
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
		if isIgnoredArchiveEntry(normRel) {
			return nil
		}
		isMeta := strings.EqualFold(normRel, metaFileName)
		if !isAllowedLive2DImportFile(normRel) && !isMeta {
			return nil
		}
		realFile, evalErr := filepath.EvalSymlinks(p)
		if evalErr != nil || !isSubpath(realRoot, realFile) {
			return nil
		}
		if isMeta {
			if metaRel == "" || normRel == metaFileName || (metaRel != metaFileName && normRel < metaRel) {
				metaRel = normRel
			}
			return nil
		}
		if strings.HasSuffix(strings.ToLower(normRel), ".model3.json") {
			depth := strings.Count(normRel, "/")
			if depth < entryRelDepth || (depth == entryRelDepth && (entryRel == "" || normRel < entryRel)) {
				entryRel = normRel
				entryRelDepth = depth
			}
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
	var rawMeta []byte
	if metaRel != "" {
		metaFull := filepath.Join(dir, filepath.FromSlash(metaRel))
		if mInfo, sErr := os.Lstat(metaFull); sErr == nil && !mInfo.IsDir() && mInfo.Mode()&os.ModeSymlink == 0 && mInfo.Size() <= maxMetaJSONBytes {
			data, rErr := os.ReadFile(metaFull)
			if rErr != nil {
				return "", fmt.Errorf("read live2d file %s: %w", metaRel, rErr)
			}
			rawMeta = data
		}
	}
	metaDigest := sha256.Sum256(canonicalizeMetaForFingerprint(rawMeta, entryRel))
	_, _ = io.WriteString(h, metaFileName)
	_, _ = h.Write([]byte{0})
	_, _ = io.WriteString(h, hex.EncodeToString(metaDigest[:]))
	_, _ = h.Write([]byte{'\n'})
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

// canonicalizeMetaForFingerprint normalizes live2d-meta.json to its effective content metadata
// (stripping the slot-bound ID field and JSON whitespace/CRLF formatting, filling omitted
// entryFile/name with the same fallback rules used by ImportModelFromDir, and synthesizing
// equivalent defaults when live2d-meta.json is absent).
func canonicalizeMetaForFingerprint(raw []byte, discoveredEntry string) []byte {
	var meta modelMeta
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &meta); err != nil {
			return raw
		}
	}
	entry := strings.TrimSpace(discoveredEntry)
	if entry == "" {
		entry = strings.ReplaceAll(strings.TrimSpace(meta.EntryFile), "\\", "/")
	}
	name := strings.TrimSpace(meta.Name)
	if name == "" && entry != "" {
		name = inferNameFromEntry(entry, "")
	}
	normalized := modelMeta{
		Name:        name,
		Description: strings.TrimSpace(meta.Description),
		EntryFile:   entry,
	}
	out, err := json.Marshal(normalized)
	if err != nil {
		return raw
	}
	return out
}
