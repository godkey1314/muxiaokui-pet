package bundle

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

type zipPlanEntry struct {
	file    *zip.File
	normRel string
}

// bundleZipPlan is the validated, normalized entry plan of a bundle archive shared by
// ImportBundle, PreviewBundle and ImportBundleIncremental.
type bundleZipPlan struct {
	closer              io.Closer
	plans               []zipPlanEntry
	hasManifest         bool
	hasLive2DFolder     bool
	hasPersonaFolder    bool
	hasPluginsFolder    bool
	hasVoicePackFolder  bool
	hasMinigamesFolder  bool
	hasRootModel3       bool
	hasRootPackManifest bool
}

func (p *bundleZipPlan) Close() error {
	if p == nil || p.closer == nil {
		return nil
	}
	return p.closer.Close()
}

func planBundleZip(zipPath string) (*bundleZipPlan, error) {
	info, err := os.Stat(zipPath)
	if err != nil || info.IsDir() || info.Size() <= 0 {
		return nil, fmt.Errorf("%w: 压缩包文件不存在或为空", ErrInvalidBundle)
	}
	if info.Size() > MaxImportBundleZipBytes {
		return nil, fmt.Errorf("%w: 压缩包超出 %dMB 上限", ErrBundleTooLarge, MaxImportBundleZipBytes/(1024*1024))
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("%w: 无效的 .zip 压缩包", ErrInvalidBundle)
	}
	if len(zr.File) == 0 {
		_ = zr.Close()
		return nil, fmt.Errorf("%w: 压缩包为空", ErrInvalidBundle)
	}
	if len(zr.File) > maxImportBundleEntries {
		_ = zr.Close()
		return nil, fmt.Errorf("%w: 压缩包文件条目超出 %d 上限", ErrInvalidBundle, maxImportBundleEntries)
	}

	plans := make([]zipPlanEntry, 0, len(zr.File))
	seenLower := map[string]struct{}{}
	seenDirCase := map[string]string{}
	for _, zf := range zr.File {
		mode := zf.Mode()
		if mode&os.ModeSymlink != 0 {
			_ = zr.Close()
			return nil, fmt.Errorf("%w: 压缩包不允许包含符号链接 %q", ErrInvalidBundle, zf.Name)
		}
		if zf.FileInfo().IsDir() || strings.HasSuffix(zf.Name, "/") {
			continue
		}
		if mode != 0 && !mode.IsRegular() {
			_ = zr.Close()
			return nil, fmt.Errorf("%w: 压缩包包含非常规文件 %q", ErrInvalidBundle, zf.Name)
		}
		normRel, ok := normalizeZipRelPath(zf.Name)
		if !ok {
			_ = zr.Close()
			return nil, fmt.Errorf("%w: 压缩包包含非法路径 %q", ErrInvalidBundle, zf.Name)
		}
		if isIgnoredArchiveEntry(normRel) {
			continue
		}
		lower := strings.ToLower(normRel)
		if _, dup := seenLower[lower]; dup {
			_ = zr.Close()
			return nil, fmt.Errorf("%w: 压缩包包含大小写冲突文件 %q", ErrInvalidBundle, normRel)
		}
		if _, asDir := seenDirCase[lower]; asDir {
			_ = zr.Close()
			return nil, fmt.Errorf("%w: 压缩包包含文件与目录同名冲突 %q", ErrInvalidBundle, normRel)
		}
		parts := strings.Split(normRel, "/")
		for i := 1; i < len(parts); i++ {
			dirExact := strings.Join(parts[:i], "/")
			dirLower := strings.ToLower(dirExact)
			if _, asFile := seenLower[dirLower]; asFile {
				_ = zr.Close()
				return nil, fmt.Errorf("%w: 压缩包包含文件与目录同名冲突 %q", ErrInvalidBundle, dirExact)
			}
			if prev, exists := seenDirCase[dirLower]; exists && prev != dirExact {
				_ = zr.Close()
				return nil, fmt.Errorf("%w: 压缩包包含目录大小写冲突 %q 与 %q", ErrInvalidBundle, prev, dirExact)
			}
			seenDirCase[dirLower] = dirExact
		}
		seenLower[lower] = struct{}{}
		plans = append(plans, zipPlanEntry{file: zf, normRel: normRel})
	}
	if len(plans) == 0 {
		_ = zr.Close()
		return nil, fmt.Errorf("%w: 压缩包中没有有效文件", ErrInvalidBundle)
	}

	// Strip a single non-reserved wrapper directory (e.g. "MyBundle/bundle.json") when present.
	if common := findCommonSingleRootDir(func(i int) string { return plans[i].normRel }, len(plans)); common != "" && !isReservedBundleRoot(common) {
		prefix := common + "/"
		for i := range plans {
			plans[i].normRel = strings.TrimPrefix(plans[i].normRel, prefix)
		}
	}

	plan := &bundleZipPlan{closer: zr, plans: plans}
	for _, p := range plans {
		low := strings.ToLower(p.normRel)
		switch {
		case low == manifestFileName:
			plan.hasManifest = true
		case strings.HasPrefix(low, protocol.BundleFolderLive2D+"/"):
			plan.hasLive2DFolder = true
		case strings.HasPrefix(low, protocol.BundleFolderDSHPersona+"/"):
			plan.hasPersonaFolder = true
		case strings.HasPrefix(low, protocol.BundleFolderDSHPlugins+"/"):
			plan.hasPluginsFolder = true
		case strings.HasPrefix(low, protocol.BundleFolderVoicePack+"/"):
			plan.hasVoicePackFolder = true
		case strings.HasPrefix(low, protocol.BundleFolderMinigames+"/"):
			plan.hasMinigamesFolder = true
		case strings.HasSuffix(low, ".model3.json"):
			plan.hasRootModel3 = true
		case low == "manifest.json":
			plan.hasRootPackManifest = true
		}
	}
	return plan, nil
}

// extractTo unpacks every planned entry into stageDir enforcing per-file and total size bounds.
func (p *bundleZipPlan) extractTo(ctx context.Context, stageDir string) (int64, error) {
	var totalExtracted int64
	for _, entry := range p.plans {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		dstPath, jErr := safeJoin(stageDir, entry.normRel)
		if jErr != nil {
			return 0, fmt.Errorf("%w: 压缩包路径越界 %q", ErrInvalidBundle, entry.normRel)
		}
		if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
			return 0, err
		}
		remaining := MaxImportUnpackedBytes - totalExtracted
		if remaining <= 0 {
			return 0, fmt.Errorf("%w: 压缩包解压总体积超出上限", ErrBundleTooLarge)
		}
		limit := int64(maxImportSingleFileBytes)
		if remaining < limit {
			limit = remaining
		}
		written, extErr := extractZipFileBounded(entry.file, dstPath, limit)
		if extErr != nil {
			return 0, extErr
		}
		totalExtracted += written
	}
	return totalExtracted, nil
}

func isReservedBundleRoot(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case protocol.BundleFolderLive2D, protocol.BundleFolderDSHPersona, protocol.BundleFolderDSHPlugins, protocol.BundleFolderVoicePack, protocol.BundleFolderMinigames:
		return true
	default:
		return false
	}
}

func writeZipBytes(zw *zip.Writer, name string, raw []byte) error {
	hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
	dst, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = dst.Write(raw)
	return err
}

func copyZipFileEntriesWithPrefix(zw *zip.Writer, zipPath, prefix string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	cleanPrefix := strings.Trim(prefix, "/")
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() || strings.HasSuffix(zf.Name, "/") {
			continue
		}
		normRel, ok := normalizeZipRelPath(zf.Name)
		if !ok {
			continue
		}
		if err := copySingleZipEntry(zw, zf, cleanPrefix+"/"+normRel); err != nil {
			return err
		}
	}
	return nil
}

func copySingleZipEntry(zw *zip.Writer, src *zip.File, dstName string) error {
	rc, err := src.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	hdr := src.FileHeader
	hdr.Name = dstName
	dst, err := zw.CreateHeader(&hdr)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, rc)
	return err
}

func zipDirectoryToFile(ctx context.Context, srcDir, outZipPath string) error {
	f, err := os.OpenFile(outZipPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	var files []string
	walkErr := filepath.WalkDir(srcDir, func(p string, d os.DirEntry, wErr error) error {
		if wErr != nil || ctx.Err() != nil {
			if wErr != nil {
				return wErr
			}
			return ctx.Err()
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		files = append(files, p)
		return nil
	})
	if walkErr != nil {
		_ = zw.Close()
		_ = f.Close()
		return walkErr
	}
	sort.Strings(files)
	for _, p := range files {
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			return err
		}
		if err := copyFileToZip(zw, p, filepath.ToSlash(rel)); err != nil {
			_ = zw.Close()
			_ = f.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func copyFileToZip(zw *zip.Writer, srcPath, entryName string) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()
	hdr := &zip.FileHeader{Name: entryName, Method: zip.Deflate}
	dst, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, in)
	return err
}

func normalizeZipRelPath(raw string) (string, bool) {
	if raw == "" || strings.ContainsRune(raw, 0) {
		return "", false
	}
	replaced := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(replaced, "/") || (len(replaced) >= 2 && replaced[1] == ':') {
		return "", false
	}
	parts := strings.Split(replaced, "/")
	clean := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." || strings.ContainsRune(seg, ':') {
			return "", false
		}
		clean = append(clean, seg)
	}
	if len(clean) == 0 {
		return "", false
	}
	return strings.Join(clean, "/"), true
}

func isIgnoredArchiveEntry(normRel string) bool {
	parts := strings.Split(normRel, "/")
	for _, seg := range parts {
		if strings.EqualFold(seg, "__MACOSX") {
			return true
		}
	}
	base := parts[len(parts)-1]
	return strings.EqualFold(base, ".DS_Store") || strings.EqualFold(base, "Thumbs.db") || strings.HasPrefix(base, "._")
}

func findCommonSingleRootDir(get func(int) string, n int) string {
	if n == 0 {
		return ""
	}
	first := ""
	for i := 0; i < n; i++ {
		p := get(i)
		slash := strings.IndexByte(p, '/')
		if slash <= 0 {
			return ""
		}
		top := p[:slash]
		if first == "" {
			first = top
		} else if first != top {
			return ""
		}
	}
	return first
}

func safeJoin(root, rel string) (string, error) {
	return fsutil.SafeJoin(root, rel)
}

func extractZipFileBounded(zf *zip.File, dstPath string, maxBytes int64) (int64, error) {
	rc, err := zf.Open()
	if err != nil {
		return 0, fmt.Errorf("open zip entry %q: %w", zf.Name, err)
	}
	defer rc.Close()

	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, fmt.Errorf("create extracted file %q: %w", zf.Name, err)
	}
	limited := io.LimitReader(rc, maxBytes+1)
	written, cpErr := io.Copy(out, limited)
	closeErr := out.Close()
	if cpErr != nil {
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("extract zip entry %q: %w", zf.Name, cpErr)
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return 0, closeErr
	}
	if written > maxBytes {
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("%w: 文件 %q 超出体积上限", ErrBundleTooLarge, zf.Name)
	}
	return written, nil
}

// readPlanRootPackManifestID reads the id from a legacy standalone pack zip's root manifest.json
// using the normalized plan entries (wrapper directory and case rules already applied).
func readPlanRootPackManifestID(plan *bundleZipPlan) string {
	if plan == nil {
		return ""
	}
	for _, entry := range plan.plans {
		if strings.ToLower(entry.normRel) != "manifest.json" {
			continue
		}
		f := entry.file
		if f.UncompressedSize64 <= 0 || f.UncompressedSize64 > maxBundleJSONBytes {
			return ""
		}
		rc, oErr := f.Open()
		if oErr != nil {
			return ""
		}
		raw, rErr := io.ReadAll(io.LimitReader(rc, maxBundleJSONBytes+1))
		_ = rc.Close()
		if rErr != nil || len(raw) > maxBundleJSONBytes {
			return ""
		}
		var meta packManifestMeta
		if json.Unmarshal(raw, &meta) != nil {
			return ""
		}
		return strings.TrimSpace(meta.ID)
	}
	return ""
}
