package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/redact"
)

const (
	maxManifestBytes          = 1 << 20
	maxSignatureBytes         = 4096
	progressBroadcastInterval = 200 * time.Millisecond
)

// PackageDownloader is a self-contained, stateless downloader and allowlisted unpacker
// with zero coupling to Service state or locks.
type PackageDownloader struct {
	httpClient *http.Client
	logger     *slog.Logger
}

// DownloadStageResult reports the verified unpacked components and component hashes.
type DownloadStageResult struct {
	Components      []string
	ComponentHashes map[string]string
}

func NewPackageDownloader(client *http.Client, logger *slog.Logger) *PackageDownloader {
	if client == nil {
		client = newSecureUpdateHTTPClient()
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &PackageDownloader{
		httpClient: client,
		logger:     logger,
	}
}

// FetchAndVerifyManifestFromSources tries each candidate manifest URL in order with per-source timeout fallback.
// Parent context cancellation stops immediately without contacting remaining sources.
// If an earlier source failed signature verification and later sources fail with network/HTTP errors,
// the signature error is preserved instead of being masked by a generic fetch failure.
func (d *PackageDownloader) FetchAndVerifyManifestFromSources(ctx context.Context, urls []string, pubKeyBase64 string, perSourceTimeout time.Duration) (protocol.UpdateManifest, bool, error) {
	var (
		lastErr    error
		sigFailure error
	)
	for idx, manifestURL := range urls {
		if ctx.Err() != nil {
			return protocol.UpdateManifest{}, false, ctx.Err()
		}
		attemptCtx, cancel := ctx, func() {}
		if perSourceTimeout > 0 {
			attemptCtx, cancel = context.WithTimeout(ctx, perSourceTimeout)
		}
		manifest, sigVerified, err := d.FetchAndVerifyManifest(attemptCtx, manifestURL, pubKeyBase64)
		cancel()
		if err == nil {
			return manifest, sigVerified, nil
		}
		if ctx.Err() != nil {
			return protocol.UpdateManifest{}, false, ctx.Err()
		}
		if errors.Is(err, ErrInvalidSignature) && sigFailure == nil {
			sigFailure = err
		}
		lastErr = err
		if idx+1 < len(urls) {
			d.logger.Warn("primary update source failed, falling back to secondary source", "failedIndex", idx, "error", redact.Text(err.Error()))
		}
	}
	if sigFailure != nil {
		return protocol.UpdateManifest{}, false, sigFailure
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("%w: 当前版本未配置可用的在线更新源", ErrInvalidConfig)
	}
	return protocol.UpdateManifest{}, false, lastErr
}

// FetchAndVerifyManifest downloads latest.json (and latest.json.sig when pubKeyBase64 is set),
// verifies Ed25519 signature and schema rules, and returns the parsed manifest + signature status.
func (d *PackageDownloader) FetchAndVerifyManifest(ctx context.Context, manifestURL, pubKeyBase64 string) (protocol.UpdateManifest, bool, error) {
	rawManifest, err := d.FetchBytes(ctx, manifestURL, maxManifestBytes)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return protocol.UpdateManifest{}, false, ctx.Err()
		}
		d.logger.Warn("fetch update manifest failed", "url", redact.Text(manifestURL), "error", redact.Text(err.Error()))
		return protocol.UpdateManifest{}, false, fmt.Errorf("%w: 拉取远程更新清单失败", ErrCheckFailed)
	}

	sigVerified := false
	if strings.TrimSpace(pubKeyBase64) != "" {
		sigURL, sigErr := buildSignatureURL(manifestURL)
		if sigErr != nil {
			return protocol.UpdateManifest{}, false, fmt.Errorf("%w: 构造更新清单签名地址失败", ErrInvalidSignature)
		}
		rawSig, fetchSigErr := d.FetchBytes(ctx, sigURL, maxSignatureBytes)
		if fetchSigErr != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return protocol.UpdateManifest{}, false, ctx.Err()
			}
			d.logger.Warn("fetch update signature failed", "url", redact.Text(sigURL), "error", redact.Text(fetchSigErr.Error()))
			return protocol.UpdateManifest{}, false, fmt.Errorf("%w: 获取更新清单数字签名失败", ErrInvalidSignature)
		}
		if err := VerifyManifestSignature(pubKeyBase64, rawManifest, string(rawSig)); err != nil {
			return protocol.UpdateManifest{}, false, err
		}
		sigVerified = true
	}

	var manifest protocol.UpdateManifest
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		d.logger.Warn("parse update manifest json failed", "error", err)
		return protocol.UpdateManifest{}, false, fmt.Errorf("%w: 解析更新清单 JSON 失败", ErrInvalidManifest)
	}
	if err := ValidateManifest(&manifest); err != nil {
		return protocol.UpdateManifest{}, false, err
	}
	return manifest, sigVerified, nil
}

func buildSignatureURL(manifestURL string) (string, error) {
	u, err := ValidateUpdateURL(manifestURL)
	if err != nil {
		return "", err
	}
	u.Path += ".sig"
	return u.String(), nil
}

// FetchBytes downloads a bounded text/JSON/signature payload from a validated remote URL.
func (d *PackageDownloader) FetchBytes(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	if _, err := ValidateUpdateURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("response exceeds %d bytes limit", maxBytes)
	}
	return raw, nil
}

// DownloadAndStage downloads all selected packages with resumable .part support, verifies SHA-256,
// and unpacks them into payloadDir under a single shared MaxExtractedBytes budget.
func (d *PackageDownloader) DownloadAndStage(
	ctx context.Context,
	pkgs []protocol.UpdatePackage,
	dlDir, payloadDir string,
	onProgress func(*protocol.UpdateDownloadProgress),
) (DownloadStageResult, error) {
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		return DownloadStageResult{}, fmt.Errorf("%w: 创建下载目录失败", ErrDownloadFailed)
	}

	var (
		completedBytes  int64
		totalBytes      int64
		remainingBudget = MaxExtractedBytes
		compSet         = make(map[string]struct{}, 7)
		compHashes      = make(map[string]string, len(pkgs))
		lastEmitAt      time.Time
		lastEmitPct     = -1
	)
	for _, p := range pkgs {
		totalBytes += p.SizeBytes
	}

	emit := func(p *protocol.UpdateDownloadProgress, force bool) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && p.Percent == lastEmitPct && now.Sub(lastEmitAt) < progressBroadcastInterval {
			return
		}
		lastEmitPct = p.Percent
		lastEmitAt = now
		onProgress(p)
	}

	for idx, pkg := range pkgs {
		if err := ctx.Err(); err != nil {
			return DownloadStageResult{}, err
		}
		dstZip := filepath.Join(dlDir, sanitizePathToken(pkg.ID)+".zip")
		err := d.downloadPackageWithMirrors(ctx, pkg, dstZip, func(pkgDone int64) {
			done := completedBytes + pkgDone
			pct := 0
			if totalBytes > 0 {
				pct = int(min(int64(95), done*95/totalBytes))
			}
			emit(&protocol.UpdateDownloadProgress{
				CurrentPackageID: pkg.ID,
				CompletedFiles:   idx,
				TotalFiles:       len(pkgs),
				DownloadedBytes:  done,
				TotalBytes:       totalBytes,
				Percent:          pct,
				Detail:           fmt.Sprintf("正在下载 %s (%d/%d)...", pkg.ID, idx+1, len(pkgs)),
			}, false)
		})
		if err != nil {
			return DownloadStageResult{}, err
		}
		completedBytes += pkg.SizeBytes
		emit(&protocol.UpdateDownloadProgress{
			CurrentPackageID: pkg.ID,
			CompletedFiles:   idx + 1,
			TotalFiles:       len(pkgs),
			DownloadedBytes:  completedBytes,
			TotalBytes:       totalBytes,
			Percent:          96,
			Detail:           fmt.Sprintf("正在校验并解压 %s...", pkg.ID),
		}, true)

		if err := ctx.Err(); err != nil {
			return DownloadStageResult{}, err
		}
		comps, _, usedBytes, extractErr := ExtractVerifiedPackageWithBudget(dstZip, pkg.Kind, payloadDir, remainingBudget)
		if extractErr != nil {
			return DownloadStageResult{}, extractErr
		}
		if err := ctx.Err(); err != nil {
			return DownloadStageResult{}, err
		}
		remainingBudget -= usedBytes
		for _, c := range comps {
			compSet[c] = struct{}{}
		}
		if pkg.Kind != protocol.UpdatePackageKindFull && pkg.ContentSHA256 != "" {
			compHashes[pkg.Kind] = pkg.ContentSHA256
		}
	}

	components := make([]string, 0, len(compSet))
	for c := range compSet {
		components = append(components, c)
	}
	slices.Sort(components)
	return DownloadStageResult{
		Components:      components,
		ComponentHashes: compHashes,
	}, nil
}

func (d *PackageDownloader) downloadPackageWithMirrors(ctx context.Context, pkg protocol.UpdatePackage, dstZip string, onBytes func(int64)) error {
	if regularFileExists(dstZip) {
		if sum, err := sha256FileHex(dstZip); err == nil && sum == pkg.SHA256 {
			onBytes(pkg.SizeBytes)
			return nil
		}
		_ = os.Remove(dstZip)
	}
	var lastErr error
	for _, rawURL := range pkg.URLs {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := d.downloadSingleResumable(ctx, rawURL, dstZip, pkg.SizeBytes, pkg.SHA256, onBytes)
		if err == nil {
			return nil
		}
		lastErr = err
		d.logger.Warn("update package mirror failed", "package", pkg.ID, "url", redact.Text(rawURL), "error", redact.Text(err.Error()))
	}
	if lastErr == nil {
		lastErr = ErrDownloadFailed
	}
	return lastErr
}

func (d *PackageDownloader) downloadSingleResumable(ctx context.Context, rawURL, dstZip string, expectedSize int64, wantSHA string, onBytes func(int64)) error {
	if _, err := ValidateUpdateURL(rawURL); err != nil {
		return err
	}
	partPath := dstZip + ".part"
	for attempt := 0; attempt < 2; attempt++ {
		var offset int64
		if info, err := os.Stat(partPath); err == nil && !info.IsDir() {
			if info.Size() > 0 && info.Size() < expectedSize {
				offset = info.Size()
			} else {
				_ = os.Remove(partPath)
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return err
		}
		if offset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		}
		resp, err := d.httpClient.Do(req)
		if err != nil {
			return fmt.Errorf("%w: 网络请求失败", ErrDownloadFailed)
		}

		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset > 0 && attempt == 0 {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			_ = os.Remove(partPath)
			continue
		}

		err = d.consumeDownloadResponse(resp, partPath, dstZip, offset, expectedSize, wantSHA, onBytes)
		_ = resp.Body.Close()
		return err
	}
	return ErrDownloadFailed
}

func (d *PackageDownloader) consumeDownloadResponse(
	resp *http.Response,
	partPath, dstZip string,
	offset, expectedSize int64,
	wantSHA string,
	onBytes func(int64),
) error {
	flags := os.O_CREATE | os.O_WRONLY
	switch resp.StatusCode {
	case http.StatusPartialContent:
		if offset == 0 || !contentRangeStartsAt(resp.Header.Get("Content-Range"), offset) {
			return fmt.Errorf("%w: 服务端返回的断点续传区间无效", ErrDownloadFailed)
		}
		flags |= os.O_APPEND
	case http.StatusOK:
		offset = 0
		flags |= os.O_TRUNC
	default:
		return fmt.Errorf("%w: 服务器返回 HTTP %d", ErrDownloadFailed, resp.StatusCode)
	}

	f, err := os.OpenFile(partPath, flags, 0o644)
	if err != nil {
		return fmt.Errorf("%w: 打开临时下载文件失败", ErrDownloadFailed)
	}
	written := offset
	onBytes(written)
	buf := make([]byte, 64*1024)
	remaining := expectedSize - offset
	limited := io.LimitReader(resp.Body, remaining+1)
	for {
		n, readErr := limited.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > expectedSize {
				_ = f.Close()
				_ = os.Remove(partPath)
				return fmt.Errorf("%w: 下载体积超过声明大小", ErrDownloadFailed)
			}
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				_ = f.Close()
				return fmt.Errorf("%w: 写入下载缓存失败", ErrDownloadFailed)
			}
			onBytes(written)
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			_ = f.Close()
			// Preserve partial .part on transient transport errors so retry can resume via Range 206.
			return fmt.Errorf("%w: 下载连接中断", ErrDownloadFailed)
		}
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("%w: 关闭下载文件失败", ErrDownloadFailed)
	}
	if written < expectedSize {
		// Premature EOF: preserve .part for Range resume rather than misreporting checksum tampering.
		return fmt.Errorf("%w: 下载提前结束（已下载 %d / %d 字节），可重试继续断点续传", ErrDownloadFailed, written, expectedSize)
	}

	gotSHA, err := sha256FileHex(partPath)
	if err != nil {
		return fmt.Errorf("%w: 计算校验和失败", ErrDownloadFailed)
	}
	if gotSHA != wantSHA {
		_ = os.Remove(partPath)
		return fmt.Errorf("%w: 文件校验和不匹配（期望 %s，实际 %s）", ErrChecksumMismatch, wantSHA[:12], gotSHA[:12])
	}
	return fsutil.RenameWithRetry(partPath, dstZip)
}

func contentRangeStartsAt(header string, wantOffset int64) bool {
	trimmed := strings.TrimSpace(header)
	if !strings.HasPrefix(strings.ToLower(trimmed), "bytes ") {
		return false
	}
	rest := strings.TrimSpace(trimmed[6:])
	dash := strings.IndexByte(rest, '-')
	if dash <= 0 {
		return false
	}
	got, err := strconv.ParseInt(rest[:dash], 10, 64)
	return err == nil && got == wantOffset
}

