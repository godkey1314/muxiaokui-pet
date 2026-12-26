package pack

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

type exportEntry struct {
	relPath  string
	realPath string
	compress bool
}

// ExportPackZip writes a clean self-contained zip archive containing only manifest.json and validated pack media.
func (l *Loader) ExportPackZip(ctx context.Context, packID string, w io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	id := strings.TrimSpace(packID)
	if !isValidPackID(id) {
		return fmt.Errorf("%w: %q", ErrInvalidPackID, packID)
	}

	l.mu.RLock()
	m, packDir, err := l.loadManifestLocked(id)
	if err != nil {
		l.mu.RUnlock()
		if errors.Is(err, ErrManifestMissing) {
			return fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return err
	}
	manifestReal, err := resolveContainedFile(l.packsDir, packDir, "manifest.json")
	if err != nil {
		l.mu.RUnlock()
		return fmt.Errorf("resolve manifest for export: %w", err)
	}

	entries := []exportEntry{{relPath: "manifest.json", realPath: manifestReal, compress: true}}
	seen := map[string]struct{}{"manifest.json": {}}

	addMedia := func(rel string, compress bool) {
		trimmed := strings.TrimSpace(rel)
		if trimmed == "" {
			return
		}
		normRel, ok := normalizeZipRelPath(trimmed)
		if !ok {
			return
		}
		lowerKey := strings.ToLower(normRel)
		if _, dup := seen[lowerKey]; dup {
			return
		}
		realPath, rErr := resolveContainedFile(l.packsDir, packDir, normRel)
		if rErr != nil {
			return
		}
		info, sErr := os.Stat(realPath)
		if sErr != nil || info.IsDir() || info.Size() <= 0 {
			return
		}
		seen[lowerKey] = struct{}{}
		entries = append(entries, exportEntry{relPath: normRel, realPath: realPath, compress: compress})
	}

	addMedia(m.Media.Backdrop, false)
	addMedia(m.Voice.RefAudio, true)
	for _, vpEnt := range l.collectVoicePackExportEntriesLocked(packDir) {
		lowerKey := strings.ToLower(vpEnt.relPath)
		if _, dup := seen[lowerKey]; dup {
			continue
		}
		seen[lowerKey] = struct{}{}
		entries = append(entries, vpEnt)
	}
	l.mu.RUnlock()

	zw := zip.NewWriter(w)
	for _, ent := range entries {
		if err := ctx.Err(); err != nil {
			_ = zw.Close()
			return err
		}
		f, openErr := os.Open(ent.realPath)
		if openErr != nil {
			_ = zw.Close()
			return fmt.Errorf("open export entry %s: %w", ent.relPath, openErr)
		}
		info, statErr := f.Stat()
		if statErr != nil || info.IsDir() {
			_ = f.Close()
			_ = zw.Close()
			return fmt.Errorf("stat export entry %s: invalid file", ent.relPath)
		}
		hdr, hdrErr := zip.FileInfoHeader(info)
		if hdrErr != nil {
			_ = f.Close()
			_ = zw.Close()
			return fmt.Errorf("build zip header %s: %w", ent.relPath, hdrErr)
		}
		hdr.Name = ent.relPath
		if ent.compress {
			hdr.Method = zip.Deflate
		} else {
			hdr.Method = zip.Store
		}
		dst, createErr := zw.CreateHeader(hdr)
		if createErr != nil {
			_ = f.Close()
			_ = zw.Close()
			return fmt.Errorf("create zip entry %s: %w", ent.relPath, createErr)
		}
		if _, copyErr := io.Copy(dst, f); copyErr != nil {
			_ = f.Close()
			_ = zw.Close()
			return fmt.Errorf("write zip entry %s: %w", ent.relPath, copyErr)
		}
		_ = f.Close()
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("finalize zip archive: %w", err)
	}
	return nil
}
