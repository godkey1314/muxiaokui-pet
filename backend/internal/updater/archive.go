package updater

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

const (
	// MaxPatchArchiveBytes bounds uploaded or downloaded update archives (128 MiB).
	MaxPatchArchiveBytes int64 = 128 << 20
	// MaxExtractedBytes bounds total unpacked payload bytes per update stage to prevent zip bombs.
	MaxExtractedBytes int64 = 256 << 20
	// MaxArchiveFiles bounds file count in one update archive.
	MaxArchiveFiles = 2000

	localPatchMetaFileName = "update-manifest.json"
	petLauncherFilename    = "沐小葵桌宠.exe"
	studioLauncherFilename = "沐小葵桌宠后台.exe"
	usageDocFilename       = "使用说明.txt"
	serverRelPath          = "app/muxiaokui-server.exe"
)

// Logical target identifiers recorded in ApplyPlanSpec.Components.
const (
	TargetPlayerDist     = "player-dist"
	TargetStudioDist     = "studio-dist"
	TargetVoiceSidecar   = "voice-sidecar"
	TargetUsageDoc       = "usage-doc"
	TargetServerBinary   = "server"
	TargetPetLauncher    = "pet-launcher"
	TargetStudioLauncher = "studio-launcher"
)

// LocalPatchMeta is optional metadata embedded as update-manifest.json inside an offline patch ZIP.
type LocalPatchMeta struct {
	SchemaVersion           int               `json:"schemaVersion"`
	Version                 string            `json:"version"`
	Channel                 string            `json:"channel,omitempty"`
	Changelog               string            `json:"changelog,omitempty"`
	VoiceRequirementsSHA256 map[string]string `json:"voiceRequirementsSha256,omitempty"`
	ComponentHashes         map[string]string `json:"componentHashes,omitempty"`
}

// AllowedEntryForKind validates a raw ZIP entry path against the strict program-only allowlist
// for kind, rejecting raw traversal segments, backslashes, trailing spaces/dots, Windows reserved
// names, user data directories, and .venv* entries.
func AllowedEntryForKind(rawName, kind string) (string, string, bool) {
	cleaned, ok := validateRawArchiveRelPath(rawName)
	if !ok {
		return "", "", false
	}
	segs := strings.Split(cleaned, "/")

	allowWeb := kind == protocol.UpdatePackageKindWeb || kind == protocol.UpdatePackageKindFull
	allowServer := kind == protocol.UpdatePackageKindServer || kind == protocol.UpdatePackageKindFull
	allowLaunchers := kind == protocol.UpdatePackageKindLaunchers || kind == protocol.UpdatePackageKindFull

	if allowWeb {
		switch {
		case cleaned == usageDocFilename:
			return cleaned, TargetUsageDoc, true
		case strings.HasPrefix(cleaned, "app/player-dist/") && len(segs) >= 3:
			return cleaned, TargetPlayerDist, true
		case strings.HasPrefix(cleaned, "app/studio-dist/") && len(segs) >= 3:
			return cleaned, TargetStudioDist, true
		case strings.HasPrefix(cleaned, "app/sidecars/voice/") && len(segs) >= 4:
			if isProtectedVoiceSidecarSegment(segs[3:]) {
				return "", "", false
			}
			return cleaned, TargetVoiceSidecar, true
		}
	}
	if allowServer && cleaned == serverRelPath {
		return cleaned, TargetServerBinary, true
	}
	if allowLaunchers {
		switch cleaned {
		case petLauncherFilename:
			return cleaned, TargetPetLauncher, true
		case studioLauncherFilename:
			return cleaned, TargetStudioLauncher, true
		}
	}
	return "", "", false
}

func validateRawArchiveRelPath(rawName string) (string, bool) {
	if rawName == "" || strings.ContainsRune(rawName, '\x00') || strings.Contains(rawName, "\\") {
		return "", false
	}
	if strings.HasPrefix(rawName, "/") || strings.HasSuffix(rawName, "/") {
		return "", false
	}
	for _, r := range rawName {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	segs := strings.Split(rawName, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
		if strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".") {
			return "", false
		}
		if strings.Contains(seg, ":") || fsutil.IsWindowsReservedName(seg) {
			return "", false
		}
	}
	cleaned := path.Clean(rawName)
	if cleaned != rawName {
		return "", false
	}
	return cleaned, true
}

// isProtectedVoiceSidecarSegment blocks virtualenvs and bytecode caches inside app/sidecars/voice/.
func isProtectedVoiceSidecarSegment(subSegs []string) bool {
	for _, seg := range subSegs {
		lower := strings.ToLower(seg)
		if lower == "__pycache__" || lower == ".venv" || strings.HasPrefix(lower, ".venv-") {
			return true
		}
	}
	return false
}

// ExtractVerifiedPackage validates every entry in zipPath against the strict allowlist for kind
// and unpacks allowed files into dstPayloadDir using the full MaxExtractedBytes budget.
func ExtractVerifiedPackage(zipPath, kind, dstPayloadDir string) ([]string, *LocalPatchMeta, error) {
	comps, meta, _, err := ExtractVerifiedPackageWithBudget(zipPath, kind, dstPayloadDir, MaxExtractedBytes)
	return comps, meta, err
}

// ExtractVerifiedPackageWithBudget validates and unpacks one archive against a shared remaining
// byte budget so multi-package split updates stay within the combined MaxExtractedBytes cap.
func ExtractVerifiedPackageWithBudget(zipPath, kind, dstPayloadDir string, remainingBytes int64) ([]string, *LocalPatchMeta, int64, error) {
	if remainingBytes <= 0 {
		return nil, nil, 0, fmt.Errorf("%w: 解压总体积超出上限", ErrArchiveTooLarge)
	}
	info, err := os.Stat(zipPath)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("%w: 读取更新包失败", ErrInvalidArchive)
	}
	if info.IsDir() || info.Size() <= 0 {
		return nil, nil, 0, fmt.Errorf("%w: 更新包为空文件", ErrInvalidArchive)
	}
	if info.Size() > MaxPatchArchiveBytes {
		return nil, nil, 0, fmt.Errorf("%w: 更新包体积超出上限", ErrArchiveTooLarge)
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("%w: 无法解析 ZIP 压缩包", ErrInvalidArchive)
	}
	defer zr.Close()

	if len(zr.File) == 0 {
		return nil, nil, 0, fmt.Errorf("%w: 更新包内无任何文件", ErrInvalidArchive)
	}
	if len(zr.File) > MaxArchiveFiles {
		return nil, nil, 0, fmt.Errorf("%w: 更新包文件数量超出上限 (%d)", ErrInvalidArchive, MaxArchiveFiles)
	}
	if err := os.MkdirAll(dstPayloadDir, 0o755); err != nil {
		return nil, nil, 0, fmt.Errorf("create staged payload dir: %w", err)
	}

	var (
		totalBytes  int64
		fileCount   int
		meta        *LocalPatchMeta
		targets     = make(map[string]struct{}, 7)
		seenFiles   = make(map[string]struct{}, len(zr.File))
		seenDirCase = make(map[string]string, 16)
	)

	for _, zf := range zr.File {
		mode := zf.Mode()
		if mode&os.ModeSymlink != 0 {
			return nil, nil, 0, fmt.Errorf("%w: 拒绝包含符号链接的更新包 (%s)", ErrInvalidArchive, zf.Name)
		}
		if zf.FileInfo().IsDir() || strings.HasSuffix(zf.Name, "/") {
			trimmedDir := strings.TrimSuffix(zf.Name, "/")
			if trimmedDir == "" {
				continue
			}
			if !isAllowedDirEntry(trimmedDir, kind) {
				return nil, nil, 0, fmt.Errorf("%w: 更新包包含白名单之外的目录 %q", ErrInvalidArchive, zf.Name)
			}
			continue
		}
		if mode != 0 && !mode.IsRegular() {
			return nil, nil, 0, fmt.Errorf("%w: 拒绝包含非常规文件的更新包 (%s)", ErrInvalidArchive, zf.Name)
		}

		rawValidated, pathOK := validateRawArchiveRelPath(zf.Name)
		if !pathOK {
			return nil, nil, 0, fmt.Errorf("%w: 更新包包含非法路径 %q", ErrInvalidArchive, zf.Name)
		}
		lowerName := strings.ToLower(rawValidated)
		if _, dup := seenFiles[lowerName]; dup {
			return nil, nil, 0, fmt.Errorf("%w: 更新包包含重复或大小写冲突文件 %q", ErrInvalidArchive, rawValidated)
		}
		if _, asDir := seenDirCase[lowerName]; asDir {
			return nil, nil, 0, fmt.Errorf("%w: 更新包包含文件与目录同名冲突 %q", ErrInvalidArchive, rawValidated)
		}
		parts := strings.Split(rawValidated, "/")
		for i := 1; i < len(parts); i++ {
			dirExact := strings.Join(parts[:i], "/")
			dirLower := strings.ToLower(dirExact)
			if _, asFile := seenFiles[dirLower]; asFile {
				return nil, nil, 0, fmt.Errorf("%w: 更新包包含文件与目录同名冲突 %q", ErrInvalidArchive, dirExact)
			}
			if prev, exists := seenDirCase[dirLower]; exists && prev != dirExact {
				return nil, nil, 0, fmt.Errorf("%w: 更新包包含目录大小写冲突 %q 与 %q", ErrInvalidArchive, prev, dirExact)
			}
			seenDirCase[dirLower] = dirExact
		}
		seenFiles[lowerName] = struct{}{}

		if kind == protocol.UpdatePackageKindFull && rawValidated == localPatchMetaFileName {
			parsed, err := readLocalPatchMeta(zf)
			if err != nil {
				return nil, nil, 0, err
			}
			meta = parsed
			continue
		}

		relSlash, targetID, ok := AllowedEntryForKind(rawValidated, kind)
		if !ok {
			return nil, nil, 0, fmt.Errorf("%w: 更新包包含白名单之外的路径 %q", ErrInvalidArchive, zf.Name)
		}
		dstPath, err := fsutil.SafeJoin(dstPayloadDir, relSlash)
		if err != nil {
			return nil, nil, 0, fmt.Errorf("%w: 非法路径 %q", ErrInvalidArchive, zf.Name)
		}

		fileCount++
		written, err := extractSingleZipFile(zf, dstPath, remainingBytes-totalBytes)
		if err != nil {
			return nil, nil, 0, err
		}
		totalBytes += written
		targets[targetID] = struct{}{}
	}

	if fileCount == 0 || len(targets) == 0 {
		return nil, nil, 0, fmt.Errorf("%w: 更新包未包含任何有效程序文件", ErrInvalidArchive)
	}
	if _, ok := targets[TargetPlayerDist]; ok {
		if !regularFileExists(filepath.Join(dstPayloadDir, "app", "player-dist", "index.html")) {
			return nil, nil, 0, fmt.Errorf("%w: player-dist 缺少 index.html", ErrInvalidArchive)
		}
	}
	if _, ok := targets[TargetStudioDist]; ok {
		if !regularFileExists(filepath.Join(dstPayloadDir, "app", "studio-dist", "index.html")) {
			return nil, nil, 0, fmt.Errorf("%w: studio-dist 缺少 index.html", ErrInvalidArchive)
		}
	}
	if _, ok := targets[TargetVoiceSidecar]; ok {
		if !regularFileExists(filepath.Join(dstPayloadDir, "app", "sidecars", "voice", "server.py")) {
			return nil, nil, 0, fmt.Errorf("%w: voice-sidecar 缺少 server.py", ErrInvalidArchive)
		}
	}

	out := make([]string, 0, len(targets))
	for k := range targets {
		out = append(out, k)
	}
	slices.Sort(out)
	return out, meta, totalBytes, nil
}

func isAllowedDirEntry(dirSlash, kind string) bool {
	cleaned, ok := validateRawArchiveRelPath(dirSlash)
	if !ok {
		return false
	}
	if cleaned == "app" {
		return kind != protocol.UpdatePackageKindLaunchers
	}
	allowWeb := kind == protocol.UpdatePackageKindWeb || kind == protocol.UpdatePackageKindFull
	if !allowWeb {
		return false
	}
	if cleaned == "app/player-dist" || strings.HasPrefix(cleaned, "app/player-dist/") ||
		cleaned == "app/studio-dist" || strings.HasPrefix(cleaned, "app/studio-dist/") ||
		cleaned == "app/sidecars" || cleaned == "app/sidecars/voice" {
		return true
	}
	if strings.HasPrefix(cleaned, "app/sidecars/voice/") {
		segs := strings.Split(cleaned, "/")
		return !isProtectedVoiceSidecarSegment(segs[3:])
	}
	return false
}

func readLocalPatchMeta(zf *zip.File) (*LocalPatchMeta, error) {
	rc, err := zf.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: 读取 %s 失败", ErrInvalidArchive, localPatchMetaFileName)
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, 64*1024+1))
	if err != nil || len(raw) > 64*1024 {
		return nil, fmt.Errorf("%w: %s 超出大小限制或无法读取", ErrInvalidArchive, localPatchMetaFileName)
	}
	var meta LocalPatchMeta
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&meta); err != nil {
		return nil, fmt.Errorf("%w: 解析 %s 失败", ErrInvalidArchive, localPatchMetaFileName)
	}
	if meta.SchemaVersion != 0 && meta.SchemaVersion != supportedManifestSchema {
		return nil, fmt.Errorf("%w: %s 协议版本 %d 不受支持", ErrInvalidArchive, localPatchMetaFileName, meta.SchemaVersion)
	}
	meta.Version = strings.TrimSpace(meta.Version)
	if meta.Version != "" && !IsValidSemVer(meta.Version) {
		return nil, fmt.Errorf("%w: %s 中版本号 %q 无效", ErrInvalidArchive, localPatchMetaFileName, meta.Version)
	}
	for k, v := range meta.ComponentHashes {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case protocol.UpdatePackageKindWeb, protocol.UpdatePackageKindServer, protocol.UpdatePackageKindLaunchers:
		default:
			return nil, fmt.Errorf("%w: %s 包含非法组件哈希键 %q", ErrInvalidArchive, localPatchMetaFileName, k)
		}
		if !isValidSHA256Hex(strings.ToLower(strings.TrimSpace(v))) {
			return nil, fmt.Errorf("%w: %s 中组件 %q 的哈希格式无效", ErrInvalidArchive, localPatchMetaFileName, k)
		}
	}
	for k, v := range meta.VoiceRequirementsSHA256 {
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "base", "stt", "tts":
		default:
			return nil, fmt.Errorf("%w: %s 包含非法语音依赖键 %q", ErrInvalidArchive, localPatchMetaFileName, k)
		}
		if !isValidSHA256Hex(strings.ToLower(strings.TrimSpace(v))) {
			return nil, fmt.Errorf("%w: %s 中语音依赖 %q 的哈希格式无效", ErrInvalidArchive, localPatchMetaFileName, k)
		}
	}
	return &meta, nil
}

func extractSingleZipFile(zf *zip.File, dstPath string, remaining int64) (int64, error) {
	if remaining <= 0 {
		return 0, fmt.Errorf("%w: 解压总体积超出上限", ErrArchiveTooLarge)
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return 0, fmt.Errorf("mkdir %s: %w", filepath.Dir(dstPath), err)
	}
	rc, err := zf.Open()
	if err != nil {
		return 0, fmt.Errorf("%w: 打开压缩条目 %s 失败", ErrInvalidArchive, zf.Name)
	}
	defer rc.Close()

	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, fmt.Errorf("create extracted file %s: %w", dstPath, err)
	}
	n, copyErr := io.Copy(out, io.LimitReader(rc, remaining+1))
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("%w: 解压条目 %s 失败", ErrInvalidArchive, zf.Name)
	}
	if n > remaining {
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("%w: 解压总体积超出上限 (%d MiB)", ErrArchiveTooLarge, MaxExtractedBytes>>20)
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return 0, fmt.Errorf("close extracted file %s: %w", dstPath, closeErr)
	}
	return n, nil
}

func regularFileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}
