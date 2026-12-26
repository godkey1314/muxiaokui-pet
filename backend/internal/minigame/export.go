package minigame

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

// listGameFiles returns slash-separated relative paths of every regular file under dir in lexical order.
func listGameFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, rErr := filepath.Rel(dir, p)
		if rErr != nil {
			return rErr
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// FingerprintGameDir computes a cross-machine content fingerprint over every regular file in dir:
// sha256 over sorted "rel\0sha256(file)\n" records, independent of mtime and size metadata.
func FingerprintGameDir(dir string) (string, error) {
	files, err := listGameFiles(dir)
	if err != nil {
		return "", fmt.Errorf("walk minigame dir: %w", err)
	}
	h := sha256.New()
	for _, rel := range files {
		data, rErr := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if rErr != nil {
			return "", fmt.Errorf("read minigame file %s: %w", rel, rErr)
		}
		sum := sha256.Sum256(data)
		_, _ = io.WriteString(h, rel)
		_, _ = h.Write([]byte{0})
		_, _ = io.WriteString(h, hex.EncodeToString(sum[:]))
		_, _ = h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// InspectGameDir validates an extracted minigame package directory's game.json and returns the
// normalized manifest together with its content fingerprint (used by bundle preview).
func InspectGameDir(dir string) (protocol.MinigameManifest, string, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return protocol.MinigameManifest{}, "", fmt.Errorf("%w: 小游戏目录无效", ErrInvalidFilePath)
	}
	manifestPath, jErr := safeJoinUnder(dir, ManifestFileName)
	if jErr != nil {
		return protocol.MinigameManifest{}, "", fmt.Errorf("%w: 缺少 game.json", ErrInvalidManifest)
	}
	mInfo, sErr := os.Lstat(manifestPath)
	if sErr != nil || mInfo.IsDir() || mInfo.Mode()&os.ModeSymlink != 0 {
		return protocol.MinigameManifest{}, "", fmt.Errorf("%w: 缺少 game.json", ErrInvalidManifest)
	}
	if mInfo.Size() <= 0 || mInfo.Size() > MaxManifestBytes {
		return protocol.MinigameManifest{}, "", fmt.Errorf("%w: game.json 体积无效", ErrInvalidManifest)
	}
	raw, rErr := os.ReadFile(manifestPath)
	if rErr != nil {
		return protocol.MinigameManifest{}, "", fmt.Errorf("%w: 读取 game.json 失败", ErrInvalidManifest)
	}
	manifest, _, err := ParseAndValidateManifest(raw, func(rel string) bool {
		if !isValidMinigameRelPath(rel) {
			return false
		}
		p, pErr := safeJoinUnder(dir, rel)
		if pErr != nil {
			return false
		}
		fi, stErr := os.Lstat(p)
		return stErr == nil && !fi.IsDir() && fi.Mode()&os.ModeSymlink == 0
	})
	if err != nil {
		return protocol.MinigameManifest{}, "", err
	}
	fp, err := FingerprintGameDir(dir)
	if err != nil {
		return protocol.MinigameManifest{}, "", err
	}
	return manifest, fp, nil
}

// ValidateGameDirFiles applies the same per-file relative-path, file-count and allowed-extension
// rules as ImportZip so bundle previews reject archives that ImportZip would refuse to install.
func ValidateGameDirFiles(dir string) error {
	var issues []protocol.MinigameDiagnosticIssue
	hasSecurityErr := false
	fileCount := 0
	walkErr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: 检测到符号链接 %q", ErrInvalidArchive, p)
		}
		if d.IsDir() {
			return nil
		}
		fileCount++
		if fileCount > MaxImportZipFiles {
			return fmt.Errorf("%w: 解压文件数量超出 %d 个上限", ErrArchiveTooLarge, MaxImportZipFiles)
		}
		rel, rErr := filepath.Rel(dir, p)
		if rErr != nil {
			return rErr
		}
		rel = filepath.ToSlash(rel)
		if !isValidMinigameRelPath(rel) {
			issues = append(issues, protocol.MinigameDiagnosticIssue{
				Level:   "error",
				Field:   "files:" + rel,
				Message: "目录与文件名仅允许小写字母 a-z、数字 0-9、点 .、短横线 -、下划线 _（禁止中文、空格、大写字母或以点开头）",
			})
			if rel != "readme.txt" && rel != "readme.md" {
				if _, allowed := isAllowedStaticFile(strings.ToLower(rel)); !allowed {
					hasSecurityErr = true
					issues = append(issues, protocol.MinigameDiagnosticIssue{
						Level:   "error",
						Field:   "files:" + rel,
						Message: "不允许的文件类型（仅允许 .html/.js/.mjs/.css/.json/.png/.webp/.jpg/.jpeg/.gif/.wav/.mp3/.ogg/.woff2，禁止 .svg 与 .wasm）",
					})
				}
			}
			return nil
		}
		if rel != "readme.txt" && rel != "readme.md" {
			if _, allowed := isAllowedStaticFile(rel); !allowed {
				hasSecurityErr = true
				issues = append(issues, protocol.MinigameDiagnosticIssue{
					Level:   "error",
					Field:   "files:" + rel,
					Message: "不允许的文件类型（仅允许 .html/.js/.mjs/.css/.json/.png/.webp/.jpg/.jpeg/.gif/.wav/.mp3/.ogg/.woff2，禁止 .svg 与 .wasm）",
				})
			}
		}
		return nil
	})
	if walkErr != nil {
		return walkErr
	}
	if len(issues) > 0 {
		base := ErrInvalidManifest
		if hasSecurityErr {
			base = ErrInvalidArchive
		}
		return &ValidationError{Base: base, Issues: issues}
	}
	return nil
}

// DescribeLocalGame returns the validated manifest and content fingerprint of a local minigame.
// exists is false (with nil error) when no such game directory is installed.
func (m *Manager) DescribeLocalGame(ctx context.Context, gameID string) (protocol.MinigameManifest, string, bool, error) {
	if err := ctx.Err(); err != nil {
		return protocol.MinigameManifest{}, "", false, err
	}
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return protocol.MinigameManifest{}, "", false, fmt.Errorf("%w: %q", ErrInvalidGameID, gameID)
	}
	m.mu.RLock()
	g, err := m.loadGameLocked(id)
	m.mu.RUnlock()
	if err != nil {
		if errors.Is(err, ErrGameNotFound) {
			return protocol.MinigameManifest{}, "", false, nil
		}
		return protocol.MinigameManifest{}, "", false, err
	}
	fp, err := FingerprintGameDir(g.dir)
	if err != nil {
		return protocol.MinigameManifest{}, "", false, err
	}
	return g.manifest, fp, true, nil
}

func writeGameZipEntry(zw *zip.Writer, name string, data []byte) error {
	hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
	dst, err := zw.CreateHeader(hdr)
	if err != nil {
		return fmt.Errorf("create zip entry %s: %w", name, err)
	}
	if _, err := dst.Write(data); err != nil {
		return fmt.Errorf("write zip entry %s: %w", name, err)
	}
	return nil
}

// WriteGameToZipLayer writes a private local-* minigame's directory files into an existing zip writer
// under prefix (empty means archive root). Built-in games are read-only and rejected.
func (m *Manager) WriteGameToZipLayer(ctx context.Context, gameID string, zw *zip.Writer, prefix string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := strings.TrimSpace(gameID)
	if !isValidPrivateGameID(id) {
		if isValidGameID(id) {
			return fmt.Errorf("%w: 内置小游戏 %q 受保护不可导出", ErrBuiltinReadOnly, id)
		}
		return fmt.Errorf("%w: %q", ErrInvalidGameID, gameID)
	}
	m.mu.RLock()
	dir, err := m.resolveGameDirLocked(id)
	m.mu.RUnlock()
	if err != nil {
		return err
	}
	files, err := listGameFiles(dir)
	if err != nil {
		return fmt.Errorf("list minigame files: %w", err)
	}
	cleanPrefix := strings.Trim(strings.TrimSpace(prefix), "/")
	for _, rel := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, rErr := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if rErr != nil {
			return fmt.Errorf("read minigame file %s: %w", rel, rErr)
		}
		name := rel
		if cleanPrefix != "" {
			name = cleanPrefix + "/" + rel
		}
		if err := writeGameZipEntry(zw, name, data); err != nil {
			return err
		}
	}
	return nil
}

// ExportGameZip packages a private local-* minigame directory as a standalone zip (game.json at root,
// excluding .overrides skins/texts and score records).
func (m *Manager) ExportGameZip(ctx context.Context, gameID string) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if err := m.WriteGameToZipLayer(ctx, gameID, zw, ""); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("finalize minigame zip: %w", err)
	}
	return buf.Bytes(), nil
}
