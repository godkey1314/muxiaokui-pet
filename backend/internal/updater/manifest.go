package updater

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/runtimebin"
)

var (
	ErrInvalidConfig    = errors.New("invalid update config")
	ErrInvalidManifest  = errors.New("invalid update manifest")
	ErrInvalidSignature = errors.New("invalid update manifest signature")
	ErrChecksumMismatch = errors.New("update package checksum mismatch")
	ErrInvalidArchive   = errors.New("invalid update archive")
	ErrArchiveTooLarge  = errors.New("update archive too large")
	ErrBusy             = errors.New("update task already in progress")
	ErrNotStaged        = errors.New("no staged update ready to apply")
	ErrCheckFailed      = errors.New("update check failed")
	ErrDownloadFailed   = errors.New("update download failed")
	ErrApplyFailed      = errors.New("update apply failed")
)

const supportedManifestSchema = 1

// InstalledState tracks the last successfully applied component content hashes under .runtime/updates/.
type InstalledState struct {
	Version         string            `json:"version"`
	ComponentHashes map[string]string `json:"componentHashes,omitempty"`
	UpdatedAt       string            `json:"updatedAt,omitempty"`
}

type parsedSemVer struct {
	major int
	minor int
	patch int
	pre   []string
}

// IsValidSemVer reports whether raw is a valid semantic version (optional leading 'v').
func IsValidSemVer(raw string) bool {
	_, ok := parseSemVer(raw)
	return ok
}

// CompareVersions compares two semantic versions: returns -1 if a < b, 0 if equal, +1 if a > b.
// Stable versions sort higher than pre-releases of the same major.minor.patch (e.g. 0.2.0 > 0.2.0-dev).
func CompareVersions(a, b string) int {
	pa, okA := parseSemVer(a)
	pb, okB := parseSemVer(b)
	if !okA || !okB {
		return strings.Compare(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	if pa.major != pb.major {
		return cmpInt(pa.major, pb.major)
	}
	if pa.minor != pb.minor {
		return cmpInt(pa.minor, pb.minor)
	}
	if pa.patch != pb.patch {
		return cmpInt(pa.patch, pb.patch)
	}
	if len(pa.pre) == 0 && len(pb.pre) == 0 {
		return 0
	}
	if len(pa.pre) == 0 {
		return 1
	}
	if len(pb.pre) == 0 {
		return -1
	}
	n := min(len(pa.pre), len(pb.pre))
	for i := 0; i < n; i++ {
		if pa.pre[i] == pb.pre[i] {
			continue
		}
		na, errA := strconv.Atoi(pa.pre[i])
		nb, errB := strconv.Atoi(pb.pre[i])
		switch {
		case errA == nil && errB == nil:
			return cmpInt(na, nb)
		case errA == nil:
			return -1
		case errB == nil:
			return 1
		default:
			return strings.Compare(pa.pre[i], pb.pre[i])
		}
	}
	return cmpInt(len(pa.pre), len(pb.pre))
}

func parseSemVer(raw string) (parsedSemVer, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if s == "" {
		return parsedSemVer{}, false
	}
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		s = s[:plus]
	}
	var prePart string
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		prePart = s[dash+1:]
		s = s[:dash]
		if prePart == "" {
			return parsedSemVer{}, false
		}
	}
	core := strings.Split(s, ".")
	if len(core) != 3 {
		return parsedSemVer{}, false
	}
	nums := make([]int, 3)
	for i, seg := range core {
		if !isStrictNonNegIntSegment(seg) {
			return parsedSemVer{}, false
		}
		v, err := strconv.Atoi(seg)
		if err != nil || v < 0 {
			return parsedSemVer{}, false
		}
		nums[i] = v
	}
	var pre []string
	if prePart != "" {
		pre = strings.Split(prePart, ".")
		for _, p := range pre {
			if strings.TrimSpace(p) == "" {
				return parsedSemVer{}, false
			}
		}
	}
	return parsedSemVer{major: nums[0], minor: nums[1], patch: nums[2], pre: pre}, true
}

func isStrictNonNegIntSegment(seg string) bool {
	if len(seg) == 0 || (len(seg) > 1 && seg[0] == '0') {
		return false
	}
	for i := 0; i < len(seg); i++ {
		if seg[i] < '0' || seg[i] > '9' {
			return false
		}
	}
	return true
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// ValidateUpdateURL ensures update manifest and package URLs strictly use HTTPS, carry no embedded
// credentials, and do not target loopback, private, link-local, unspecified, or cloud metadata hosts.
func ValidateUpdateURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: 更新地址不能为空", ErrInvalidConfig)
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: 更新地址格式无效", ErrInvalidConfig)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: 更新地址禁止内嵌账号密码", ErrInvalidConfig)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, fmt.Errorf("%w: 仅支持 https:// 更新地址", ErrInvalidConfig)
	}
	host := strings.ToLower(strings.TrimSuffix(strings.Trim(u.Hostname(), "[]"), "."))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		host == "metadata.google.internal" || host == "metadata.goog" {
		return nil, fmt.Errorf("%w: 禁止访问本机或云元数据地址", ErrInvalidConfig)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if err := validateRemoteIP(addr); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
		}
	}
	return u, nil
}

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

func validateRemoteIP(addr netip.Addr) error {
	ip := addr.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || cgnatPrefix.Contains(ip) {
		return errors.New("禁止访问回环、内网或链路本地地址")
	}
	return nil
}

// GenerateEd25519KeyPair creates a fresh base64-encoded (publicKey, privateKey) pair for release signing.
func GenerateEd25519KeyPair() (string, string, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(pub), base64.StdEncoding.EncodeToString(priv), nil
}

// SignManifestBytes signs raw manifest bytes with an Ed25519 private key and returns base64 signature.
func SignManifestBytes(priv ed25519.PrivateKey, rawManifest []byte) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, rawManifest))
}

// SignManifestFile signs the exact bytes of manifestPath using a base64 Ed25519 private key and
// atomically writes <manifestPath>.sig.
func SignManifestFile(manifestPath, privKeyBase64 string) (string, error) {
	privRaw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(privKeyBase64))
	if err != nil || len(privRaw) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("%w: 无效的 Ed25519 私钥", ErrInvalidSignature)
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return "", fmt.Errorf("read manifest for signing: %w", err)
	}
	sigPath := manifestPath + ".sig"
	sig := SignManifestBytes(ed25519.PrivateKey(privRaw), raw) + "\n"
	if err := fsutil.WriteFileAtomic(sigPath, []byte(sig), 0o644); err != nil {
		return "", fmt.Errorf("write signature file: %w", err)
	}
	return sigPath, nil
}

// VerifyManifestSignature verifies base64 Ed25519 signature over raw manifest bytes.
func VerifyManifestSignature(pubKeyBase64 string, rawManifest []byte, sigBase64 string) error {
	pubRaw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pubKeyBase64))
	if err != nil || len(pubRaw) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: 内置更新验签公钥无效", ErrInvalidSignature)
	}
	sigRaw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sigBase64))
	if err != nil || len(sigRaw) != ed25519.SignatureSize {
		return fmt.Errorf("%w: 清单签名格式无效", ErrInvalidSignature)
	}
	if !ed25519.Verify(ed25519.PublicKey(pubRaw), rawManifest, sigRaw) {
		return fmt.Errorf("%w: 清单数字签名不匹配", ErrInvalidSignature)
	}
	return nil
}

// ValidateManifest strictly checks latest.json structure, checksums, URLs, and package kinds.
func ValidateManifest(m *protocol.UpdateManifest) error {
	if m == nil {
		return fmt.Errorf("%w: 清单为空", ErrInvalidManifest)
	}
	if m.SchemaVersion != supportedManifestSchema {
		return fmt.Errorf("%w: 不支持的更新清单协议版本 %d", ErrInvalidManifest, m.SchemaVersion)
	}
	m.Version = strings.TrimSpace(m.Version)
	if !IsValidSemVer(m.Version) {
		return fmt.Errorf("%w: 非法目标版本号 %q", ErrInvalidManifest, m.Version)
	}
	m.MinCompatibleVersion = strings.TrimSpace(m.MinCompatibleVersion)
	if m.MinCompatibleVersion != "" && !IsValidSemVer(m.MinCompatibleVersion) {
		return fmt.Errorf("%w: 非法最低兼容版本号 %q", ErrInvalidManifest, m.MinCompatibleVersion)
	}
	if fb := strings.TrimSpace(m.FallbackPageURL); fb != "" {
		if _, err := ValidateUpdateURL(fb); err != nil {
			return fmt.Errorf("%w: fallbackPageUrl 非法", ErrInvalidManifest)
		}
		m.FallbackPageURL = fb
	}
	if len(m.Packages) == 0 {
		return fmt.Errorf("%w: 更新清单缺少 packages 条目", ErrInvalidManifest)
	}
	seenID := make(map[string]struct{}, len(m.Packages))
	seenKind := make(map[string]struct{}, len(m.Packages))
	hasFull := false
	hasSplit := false
	for i := range m.Packages {
		p := &m.Packages[i]
		p.ID = strings.TrimSpace(p.ID)
		p.Kind = strings.ToLower(strings.TrimSpace(p.Kind))
		p.SHA256 = strings.ToLower(strings.TrimSpace(p.SHA256))
		p.ContentSHA256 = strings.ToLower(strings.TrimSpace(p.ContentSHA256))
		if p.ID == "" {
			return fmt.Errorf("%w: 第 %d 个包缺少 id", ErrInvalidManifest, i)
		}
		if _, dup := seenID[p.ID]; dup {
			return fmt.Errorf("%w: 重复的包 id %q", ErrInvalidManifest, p.ID)
		}
		seenID[p.ID] = struct{}{}
		switch p.Kind {
		case protocol.UpdatePackageKindWeb, protocol.UpdatePackageKindServer, protocol.UpdatePackageKindLaunchers:
			hasSplit = true
		case protocol.UpdatePackageKindFull:
			hasFull = true
		default:
			return fmt.Errorf("%w: 不支持的包类型 %q", ErrInvalidManifest, p.Kind)
		}
		if _, dupKind := seenKind[p.Kind]; dupKind {
			return fmt.Errorf("%w: 重复的包类型 %q", ErrInvalidManifest, p.Kind)
		}
		seenKind[p.Kind] = struct{}{}
		if len(p.URLs) == 0 {
			return fmt.Errorf("%w: 包 %q 缺少下载地址", ErrInvalidManifest, p.ID)
		}
		for _, rawURL := range p.URLs {
			if _, err := ValidateUpdateURL(rawURL); err != nil {
				return fmt.Errorf("%w: 包 %q 下载地址无效: %v", ErrInvalidManifest, p.ID, err)
			}
		}
		if !isValidSHA256Hex(p.SHA256) {
			return fmt.Errorf("%w: 包 %q 的 sha256 必须为 64 位十六进制", ErrInvalidManifest, p.ID)
		}
		if p.ContentSHA256 != "" && !isValidSHA256Hex(p.ContentSHA256) {
			return fmt.Errorf("%w: 包 %q 的 contentSha256 格式无效", ErrInvalidManifest, p.ID)
		}
		if p.SizeBytes <= 0 || p.SizeBytes > MaxPatchArchiveBytes {
			return fmt.Errorf("%w: 包 %q 体积 %d 超出允许范围", ErrInvalidManifest, p.ID, p.SizeBytes)
		}
	}
	if hasFull && hasSplit {
		return fmt.Errorf("%w: 清单不能同时混用 full 与拆包条目", ErrInvalidManifest)
	}
	return nil
}

// SelectPackagesToDownload skips split packages whose contentSha256 matches the installed state.
func SelectPackagesToDownload(m protocol.UpdateManifest, installed InstalledState) []protocol.UpdatePackage {
	if len(installed.ComponentHashes) == 0 {
		return append([]protocol.UpdatePackage(nil), m.Packages...)
	}
	selected := make([]protocol.UpdatePackage, 0, len(m.Packages))
	for _, pkg := range m.Packages {
		if pkg.Kind != protocol.UpdatePackageKindFull && pkg.ContentSHA256 != "" {
			if curHash, ok := installed.ComponentHashes[pkg.Kind]; ok && strings.EqualFold(strings.TrimSpace(curHash), pkg.ContentSHA256) {
				continue
			}
		}
		selected = append(selected, pkg)
	}
	if len(selected) == 0 {
		return append([]protocol.UpdatePackage(nil), m.Packages...)
	}
	return selected
}

// EvaluateAvailableUpdate compares a validated remote manifest against the installed logical and
// binary versions, returning nil when already up to date, or the available summary and incremental packages.
func EvaluateAvailableUpdate(
	manifest protocol.UpdateManifest,
	installed InstalledState,
	binaryVersion, effectiveVersion, baseDir string,
	sigVerified bool,
) (*protocol.UpdateAvailableInfo, []protocol.UpdatePackage) {
	if CompareVersions(manifest.Version, effectiveVersion) <= 0 {
		return nil, nil
	}
	selected := SelectPackagesToDownload(manifest, installed)
	var totalBytes int64
	reqIDs := make([]string, 0, len(selected))
	for _, p := range selected {
		totalBytes += p.SizeBytes
		reqIDs = append(reqIDs, p.ID)
	}
	avail := &protocol.UpdateAvailableInfo{
		Version:            manifest.Version,
		Channel:            manifest.Channel,
		PublishedAt:        manifest.PublishedAt,
		Changelog:          manifest.Changelog,
		FallbackPageURL:    manifest.FallbackPageURL,
		VoiceDepsChanged:   HasVoiceRequirementsChanged(baseDir, manifest.VoiceRequirementsSHA256),
		RequiredPackageIDs: reqIDs,
		TotalDownloadBytes: totalBytes,
		SignatureVerified:  sigVerified,
	}
	if manifest.MinCompatibleVersion != "" &&
		(CompareVersions(binaryVersion, manifest.MinCompatibleVersion) < 0 ||
			CompareVersions(effectiveVersion, manifest.MinCompatibleVersion) < 0) {
		avail.RequiresManualReinst = true
		avail.IncompatibleReason = fmt.Sprintf("当前版本 %s 低于在线直升最低要求 %s，请下载完整包覆盖升级", effectiveVersion, manifest.MinCompatibleVersion)
	}
	avail.CanAutoDownload = sigVerified && !avail.RequiresManualReinst
	return avail, selected
}

// HasVoiceRequirementsChanged compares local voice sidecar requirements-*.txt SHA-256 against manifest hashes.
func HasVoiceRequirementsChanged(baseDir string, remote map[string]string) bool {
	if len(remote) == 0 {
		return false
	}
	sidecarDir := runtimebin.ResolveVoiceSidecarDir(baseDir)
	if sidecarDir == "" {
		return false
	}
	files := map[string]string{
		"base": "requirements-base.txt",
		"stt":  "requirements-stt.txt",
		"tts":  "requirements-tts.txt",
	}
	for key, filename := range files {
		want := strings.ToLower(strings.TrimSpace(remote[key]))
		if want == "" {
			continue
		}
		got, err := sha256FileHex(filepath.Join(sidecarDir, filename))
		if err != nil {
			return true
		}
		if got != want {
			return true
		}
	}
	return false
}

func isValidSHA256Hex(raw string) bool {
	if len(raw) != 64 {
		return false
	}
	_, err := hex.DecodeString(raw)
	return err == nil
}

func sha256FileHex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
