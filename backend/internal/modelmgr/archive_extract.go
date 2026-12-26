package modelmgr

import (
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"muxiaokui-companion/internal/fsutil"
)

const (
	maxZipEntries      = 15000
	maxZipTotalBytes   = int64(2) << 30 // 2 GiB safety limit against zip bombs
	maxGzipOutputBytes = int64(256) << 20
)

func extractZipSafe(ctx context.Context, zipPath, destDir string, stripTopFolder bool, onlyPrefix, verifyRelPath string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	defer r.Close()

	if len(r.File) > maxZipEntries {
		return fmt.Errorf("%w: entry count %d > %d", ErrZipLimitExceeded, len(r.File), maxZipEntries)
	}

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return fmt.Errorf("resolve dest dir: %w", err)
	}
	parentDir := filepath.Dir(absDest)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return fmt.Errorf("create extract parent dir: %w", err)
	}

	// Extract into a sibling staging directory so cancellation/error never leaves a broken runtime at absDest.
	stagingDir, err := os.MkdirTemp(parentDir, ".staging-"+filepath.Base(absDest)+"-*")
	if err != nil {
		return fmt.Errorf("create staging dir: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(stagingDir)
		}
	}()

	var totalExtracted int64
	for _, entry := range r.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Mode()&os.ModeSymlink != 0 {
			continue
		}
		relName := filepath.ToSlash(entry.Name)
		if stripTopFolder {
			parts := strings.SplitN(relName, "/", 2)
			if len(parts) < 2 || parts[1] == "" {
				continue
			}
			relName = parts[1]
		}
		if onlyPrefix != "" {
			if !strings.HasPrefix(relName, onlyPrefix) {
				continue
			}
			relName = strings.TrimPrefix(relName, onlyPrefix)
		}
		if relName == "" || relName == "/" {
			continue
		}

		targetPath, err := safeJoin(stagingDir, relName)
		if err != nil {
			return fmt.Errorf("unsafe zip entry %q: %w", entry.Name, err)
		}

		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return fmt.Errorf("mkdir zip dir: %w", err)
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return fmt.Errorf("mkdir zip parent: %w", err)
		}
		remaining := maxZipTotalBytes - totalExtracted
		if remaining <= 0 {
			return fmt.Errorf("%w: exceeded %d bytes", ErrZipLimitExceeded, maxZipTotalBytes)
		}
		written, err := copyZipEntry(ctx, entry, targetPath, remaining)
		if err != nil {
			return err
		}
		totalExtracted += written
	}

	if verifyRelPath != "" {
		verifyFull, joinErr := safeJoin(stagingDir, verifyRelPath)
		if joinErr != nil {
			return fmt.Errorf("%w: %w", ErrMissingVerifyBin, joinErr)
		}
		info, statErr := os.Stat(verifyFull)
		if statErr != nil || info.IsDir() {
			return fmt.Errorf("%w: %s", ErrMissingVerifyBin, verifyRelPath)
		}
	}

	var backupDir string
	if _, statErr := os.Stat(absDest); statErr == nil {
		backupDir = absDest + ".bak-" + filepath.Base(stagingDir)
		if err := os.Rename(absDest, backupDir); err != nil {
			return fmt.Errorf("backup existing runtime dir: %w", err)
		}
	}
	if err := os.Rename(stagingDir, absDest); err != nil {
		if backupDir != "" {
			_ = os.Rename(backupDir, absDest)
		}
		return fmt.Errorf("commit extracted runtime dir: %w", err)
	}
	committed = true
	if backupDir != "" {
		_ = os.RemoveAll(backupDir)
	}
	return nil
}

func copyZipEntry(ctx context.Context, entry *zip.File, targetPath string, maxBytes int64) (int64, error) {
	rc, err := entry.Open()
	if err != nil {
		return 0, fmt.Errorf("open zip entry %q: %w", entry.Name, err)
	}
	defer rc.Close()

	mode := normalizedExtractPerm(targetPath, entry.Mode().Perm())
	out, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return 0, fmt.Errorf("create extracted file %q: %w", targetPath, err)
	}

	limited := io.LimitReader(rc, maxBytes+1)
	buf := make([]byte, 32*1024)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			_ = out.Close()
			_ = os.Remove(targetPath)
			return written, err
		}
		n, readErr := limited.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxBytes {
				_ = out.Close()
				_ = os.Remove(targetPath)
				return written, fmt.Errorf("%w: entry %q exceeded limit", ErrZipLimitExceeded, entry.Name)
			}
			if _, wErr := out.Write(buf[:n]); wErr != nil {
				_ = out.Close()
				_ = os.Remove(targetPath)
				return written, fmt.Errorf("extract zip entry %q: %w", entry.Name, wErr)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			_ = out.Close()
			_ = os.Remove(targetPath)
			return written, fmt.Errorf("read zip entry %q: %w", entry.Name, readErr)
		}
	}

	if err := out.Close(); err != nil {
		_ = os.Remove(targetPath)
		return written, fmt.Errorf("close extracted file %q: %w", targetPath, err)
	}
	return written, nil
}

func extractRuntimeArchiveSafe(ctx context.Context, archivePath, runtimeDir string, item CatalogItem) error {
	if strings.HasSuffix(strings.ToLower(archivePath), ".gz") {
		if item.VerifyRelBin == "" {
			return fmt.Errorf("%w: missing verify target for gzip archive", ErrMissingVerifyBin)
		}
		targetBin, err := safeJoin(runtimeDir, item.VerifyRelBin)
		if err != nil {
			return fmt.Errorf("resolve gzip target path: %w", err)
		}
		return extractGzipSingleFileSafe(ctx, archivePath, targetBin, maxGzipOutputBytes)
	}
	if item.ExtractSubdir == "" {
		return nil
	}
	extractDir, err := safeJoin(runtimeDir, item.ExtractSubdir)
	if err != nil {
		return err
	}
	verifyRel := ""
	if item.VerifyRelBin != "" {
		if rel, rErr := filepath.Rel(filepath.FromSlash(item.ExtractSubdir), filepath.FromSlash(item.VerifyRelBin)); rErr == nil && !strings.HasPrefix(rel, "..") && rel != "." {
			verifyRel = filepath.ToSlash(rel)
		}
	}
	return extractZipSafe(ctx, archivePath, extractDir, item.StripTopFolder, item.ExtractOnlyPrefix, verifyRel)
}

func extractGzipSingleFileSafe(ctx context.Context, gzPath, destBinPath string, maxBytes int64) error {
	src, err := os.Open(gzPath)
	if err != nil {
		return fmt.Errorf("open gzip archive: %w", err)
	}
	defer src.Close()

	gzr, err := gzip.NewReader(src)
	if err != nil {
		return fmt.Errorf("init gzip reader: %w", err)
	}
	defer gzr.Close()

	parentDir := filepath.Dir(destBinPath)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return fmt.Errorf("create gzip target dir: %w", err)
	}

	tmp, err := os.CreateTemp(parentDir, ".staging-gz-*")
	if err != nil {
		return fmt.Errorf("create gzip staging file: %w", err)
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	limited := io.LimitReader(gzr, maxBytes+1)
	buf := make([]byte, 32*1024)
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			_ = tmp.Close()
			return err
		}
		n, readErr := limited.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxBytes {
				_ = tmp.Close()
				return fmt.Errorf("%w: gzip payload exceeded %d bytes", ErrZipLimitExceeded, maxBytes)
			}
			if _, wErr := tmp.Write(buf[:n]); wErr != nil {
				_ = tmp.Close()
				return fmt.Errorf("write gzip staging file: %w", wErr)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			_ = tmp.Close()
			return fmt.Errorf("read gzip stream: %w", readErr)
		}
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync gzip staging file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close gzip staging file: %w", err)
	}
	if err := os.Chmod(tmpPath, normalizedExtractPerm(destBinPath, 0o755)); err != nil {
		return fmt.Errorf("chmod gzip staging file: %w", err)
	}
	if err := os.Rename(tmpPath, destBinPath); err != nil {
		return fmt.Errorf("commit gzip target file: %w", err)
	}
	committed = true
	return nil
}

// normalizedExtractPerm uses strict whitelist modes (0644 or 0755) and never propagates group/world write bits.
func normalizedExtractPerm(targetPath string, rawPerm os.FileMode) os.FileMode {
	ext := strings.ToLower(filepath.Ext(targetPath))
	if ext == ".exe" || ext == ".cmd" || ext == ".bat" || ext == ".sh" || rawPerm&0o111 != 0 {
		return 0o755
	}
	return 0o644
}

func safeJoin(baseDir, relPath string) (string, error) {
	return fsutil.SafeJoin(baseDir, relPath)
}
