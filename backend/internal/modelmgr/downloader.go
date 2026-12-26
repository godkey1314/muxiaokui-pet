package modelmgr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

const (
	defaultParallelThreshold  = int64(8) << 20   // >= 8 MiB switches to multi-connection Range download
	largeChunkThreshold       = int64(256) << 20 // >= 256 MiB uses fixed 64 MiB work-stealing chunks
	defaultLargeChunkSize     = int64(64) << 20
	defaultParallelWorkers    = 6
	defaultReadStallTimeout   = 35 * time.Second
	defaultSegmentRetries     = 4
	defaultRetryBaseDelay     = 1 * time.Second
	segmentWriteBufferSize    = 1 << 20 // 1 MiB coalesced WriteAt reduces HDD seek fragmentation 32x
	segmentWriteFlushInterval = 500 * time.Millisecond
	sha256ReadBufferSize      = 1 << 20
	progressEmitInterval      = 100 * time.Millisecond
	metaFlushInterval         = 1 * time.Second
	maxPartMetaBytes          = 512 * 1024
	maxPartMetaSegments       = 4096
	downloadUserAgent         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) muxiaokui-companion/0.1"
)

var (
	ErrChecksumMismatch   = errors.New("downloaded file sha256 checksum mismatch")
	ErrChecksumRequired   = errors.New("pinned sha256 checksum is required")
	ErrInvalidURL         = errors.New("invalid download url")
	ErrRangeMismatch      = errors.New("server content-range does not match requested resume offset")
	ErrRangeUnsupported   = errors.New("server does not support range requests for parallel resume")
	ErrIncompleteDownload = errors.New("download stream ended before expected content length")
	ErrDownloadStalled    = errors.New("download stream stalled without progress")
	ErrZipLimitExceeded   = errors.New("zip archive exceeds extraction safety limits")
	ErrMissingVerifyBin   = errors.New("extracted archive missing required verification binary")
)

type PhaseFunc func(phase string, done, total int64)

type downloadOptions struct {
	parallelThreshold int64
	largeChunkSize    int64
	chunkThreshold    int64
	parallelWorkers   int
	stallTimeout      time.Duration
	segmentRetries    int
	retryBaseDelay    time.Duration
	onPhase           PhaseFunc
}

func defaultDownloadOptions() downloadOptions {
	return downloadOptions{
		parallelThreshold: defaultParallelThreshold,
		largeChunkSize:    defaultLargeChunkSize,
		chunkThreshold:    largeChunkThreshold,
		parallelWorkers:   defaultParallelWorkers,
		stallTimeout:      defaultReadStallTimeout,
		segmentRetries:    defaultSegmentRetries,
		retryBaseDelay:    defaultRetryBaseDelay,
	}
}

type ProgressFunc func(downloaded, total int64)

func isLoopbackHostname(host string) bool {
	lower := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if lower == "localhost" {
		return true
	}
	if ip := net.ParseIP(lower); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func validateDownloadURL(rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("%w: %q", ErrInvalidURL, rawURL)
	}
	switch parsed.Scheme {
	case "https":
		return nil
	case "http":
		if isLoopbackHostname(parsed.Hostname()) {
			return nil
		}
		return fmt.Errorf("%w: non-loopback plain http is not allowed", ErrInvalidURL)
	default:
		return fmt.Errorf("%w: unsupported scheme %q", ErrInvalidURL, parsed.Scheme)
	}
}

func secureHTTPClient(base *http.Client) *http.Client {
	cloned := *base
	prevRedirect := cloned.CheckRedirect
	cloned.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if err := validateDownloadURL(req.URL.String()); err != nil {
			return err
		}
		if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return errors.New("refused insecure https-to-http redirect")
		}
		if prevRedirect != nil {
			return prevRedirect(req, via)
		}
		return nil
	}
	return &cloned
}

func downloadFile(
	ctx context.Context,
	client *http.Client,
	rawURL string,
	destPath string,
	expectedSHA256 string,
	requireChecksum bool,
	onProgress ProgressFunc,
) (string, error) {
	return downloadFileWithOptions(ctx, client, rawURL, destPath, expectedSHA256, requireChecksum, onProgress, defaultDownloadOptions())
}

func downloadFileWithOptions(
	ctx context.Context,
	client *http.Client,
	rawURL string,
	destPath string,
	expectedSHA256 string,
	requireChecksum bool,
	onProgress ProgressFunc,
	opts downloadOptions,
) (string, error) {
	if requireChecksum && strings.TrimSpace(expectedSHA256) == "" {
		return "", ErrChecksumRequired
	}
	if err := validateDownloadURL(rawURL); err != nil {
		return "", err
	}
	if opts.parallelThreshold <= 0 {
		opts.parallelThreshold = defaultParallelThreshold
	}
	if opts.largeChunkSize <= 0 {
		opts.largeChunkSize = defaultLargeChunkSize
	}
	if opts.chunkThreshold <= 0 {
		opts.chunkThreshold = largeChunkThreshold
	}
	if opts.parallelWorkers <= 0 {
		opts.parallelWorkers = defaultParallelWorkers
	}
	if opts.stallTimeout <= 0 {
		opts.stallTimeout = defaultReadStallTimeout
	}
	if opts.segmentRetries <= 0 {
		opts.segmentRetries = defaultSegmentRetries
	}
	if opts.retryBaseDelay <= 0 {
		// Scale backoff proportionally when callers specify tight stall timeouts.
		derived := opts.stallTimeout / 3
		if derived > defaultRetryBaseDelay {
			derived = defaultRetryBaseDelay
		}
		if derived < 20*time.Millisecond {
			derived = 20 * time.Millisecond
		}
		opts.retryBaseDelay = derived
	}

	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return "", fmt.Errorf("create target dir: %w", err)
	}

	partPath := destPath + ".part"
	metaPath := partPath + ".meta"
	safeClient := secureHTTPClient(client)

	if err := fetchFileResumable(ctx, safeClient, rawURL, partPath, metaPath, expectedSHA256, onProgress, opts); err != nil {
		if errors.Is(err, ErrRangeMismatch) || errors.Is(err, ErrRangeUnsupported) {
			removePartArtifacts(partPath, metaPath)
		}
		return "", err
	}

	actualHash, err := computeFileSHA256WithProgress(ctx, partPath, func(hashed, total int64) {
		if opts.onPhase != nil {
			opts.onPhase("verifying", hashed, total)
		}
	})
	if err != nil {
		return "", fmt.Errorf("hash part file: %w", err)
	}
	if expectedSHA256 != "" && !strings.EqualFold(actualHash, strings.TrimSpace(expectedSHA256)) {
		removePartArtifacts(partPath, metaPath)
		return "", fmt.Errorf("%w: expected %s got %s", ErrChecksumMismatch, expectedSHA256, actualHash)
	}

	_ = os.Remove(metaPath)
	_ = os.Remove(metaPath + ".tmp")

	// Remove any existing destination file before rename for Windows compatibility.
	if _, err := os.Stat(destPath); err == nil {
		if err := os.Remove(destPath); err != nil {
			return "", fmt.Errorf("remove existing target: %w", err)
		}
	}
	if err := os.Rename(partPath, destPath); err != nil {
		return "", fmt.Errorf("finalize download: %w", err)
	}

	return actualHash, nil
}

func removePartArtifacts(partPath, metaPath string) {
	_ = os.Remove(partPath)
	_ = os.Remove(metaPath)
	_ = os.Remove(metaPath + ".tmp")
}

func fetchFileResumable(
	ctx context.Context,
	client *http.Client,
	rawURL string,
	partPath string,
	metaPath string,
	expectedSHA256 string,
	onProgress ProgressFunc,
	opts downloadOptions,
) error {
	// If a parallel segment metadata file already exists, resume segments directly without extra probe.
	if meta, ok := loadValidPartMeta(metaPath, partPath); ok {
		err := runParallelSegments(ctx, client, rawURL, partPath, metaPath, meta, nil, nil, -1, onProgress, opts)
		if err == nil {
			return nil
		}
		// Self-heal when the target server no longer supports Range (200 OK) or changed object size (416/range mismatch):
		// discard incompatible parallel artifacts and fall back once to a clean offset=0 transfer instead of locking the slot.
		if ctx.Err() == nil && (errors.Is(err, ErrRangeUnsupported) || errors.Is(err, ErrRangeMismatch)) {
			removePartArtifacts(partPath, metaPath)
			return fetchToPart(ctx, client, rawURL, partPath, metaPath, 0, expectedSHA256, onProgress, opts)
		}
		return err
	}
	_ = os.Remove(metaPath)
	_ = os.Remove(metaPath + ".tmp")

	var offset int64
	if info, err := os.Stat(partPath); err == nil && !info.IsDir() {
		offset = info.Size()
	}

	return fetchToPart(ctx, client, rawURL, partPath, metaPath, offset, expectedSHA256, onProgress, opts)
}

func fetchToPart(
	ctx context.Context,
	client *http.Client,
	rawURL string,
	partPath string,
	metaPath string,
	offset int64,
	expectedSHA256 string,
	onProgress ProgressFunc,
	opts downloadOptions,
) error {
	reqCtx, cancelReq := context.WithCancel(ctx)
	var stalled atomic.Bool
	timer := time.AfterFunc(opts.stallTimeout, func() {
		stalled.Store(true)
		cancelReq()
	})
	cleanupReq := func() {
		timer.Stop()
		cancelReq()
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		cleanupReq()
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", downloadUserAgent)

	sentRange := offset > 0 || opts.parallelWorkers > 1
	if sentRange {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}

	resp, err := client.Do(req)
	if err != nil {
		cleanupReq()
		if stalled.Load() && ctx.Err() == nil {
			return fmt.Errorf("%w: no response headers within %s", ErrDownloadStalled, opts.stallTimeout)
		}
		return fmt.Errorf("http get: %w", err)
	}
	timer.Reset(opts.stallTimeout)

	// If local .part is out-of-range (416), first verify whether .part is already a complete valid file.
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset > 0 {
		_ = resp.Body.Close()
		cleanupReq()
		if trimmed := strings.TrimSpace(expectedSHA256); trimmed != "" {
			existingHash, hErr := computeFileSHA256(ctx, partPath)
			if err := ctx.Err(); err != nil {
				return err
			}
			if hErr == nil && strings.EqualFold(existingHash, trimmed) {
				if onProgress != nil {
					onProgress(offset, offset)
				}
				return nil
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		removePartArtifacts(partPath, metaPath)
		return fetchToPart(ctx, client, rawURL, partPath, metaPath, 0, expectedSHA256, onProgress, opts)
	}

	var (
		openFlags  int
		startBytes int64
		totalBytes int64
	)
	switch resp.StatusCode {
	case http.StatusPartialContent:
		if !sentRange {
			_ = resp.Body.Close()
			cleanupReq()
			return fmt.Errorf("%w: received 206 without range request", ErrRangeMismatch)
		}
		rangeStart, rangeEnd, rangeTotal, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if !ok || rangeStart != offset || rangeEnd != rangeTotal-1 {
			cr := resp.Header.Get("Content-Range")
			_ = resp.Body.Close()
			cleanupReq()
			return fmt.Errorf("%w: header=%q offset=%d", ErrRangeMismatch, cr, offset)
		}
		// Upgrade large Range-capable downloads to multi-connection parallel chunks while reusing this open stream for segment 0.
		if opts.parallelWorkers > 1 && rangeTotal-offset >= opts.parallelThreshold {
			// Verify the initial request watchdog did not race-fire right before handoff.
			if !timer.Stop() || stalled.Load() {
				_ = resp.Body.Close()
				cancelReq()
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return fmt.Errorf("%w: lead stream stalled before parallel handoff", ErrDownloadStalled)
			}
			meta, leadIdx := buildInitialPartMetaWithChunk(offset, rangeTotal, opts.parallelWorkers, opts.largeChunkSize, opts.chunkThreshold)
			defer cancelReq()
			return runParallelSegments(ctx, client, rawURL, partPath, metaPath, meta, resp, cancelReq, leadIdx, onProgress, opts)
		}
		if offset > 0 {
			openFlags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
		} else {
			openFlags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
		}
		startBytes = offset
		totalBytes = rangeTotal
	case http.StatusOK:
		openFlags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
		startBytes = 0
		if resp.ContentLength > 0 {
			totalBytes = resp.ContentLength
		}
	default:
		code := resp.StatusCode
		_ = resp.Body.Close()
		cleanupReq()
		return fmt.Errorf("unexpected http status: %d", code)
	}

	defer func() {
		_ = resp.Body.Close()
		cleanupReq()
	}()

	f, err := os.OpenFile(partPath, openFlags, 0o644)
	if err != nil {
		return fmt.Errorf("open part file: %w", err)
	}

	buf := make([]byte, 32*1024)
	written := startBytes
	var lastEmit time.Time
	if onProgress != nil {
		onProgress(written, totalBytes)
		lastEmit = time.Now()
	}

	var streamErr error
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			timer.Reset(opts.stallTimeout)
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				streamErr = fmt.Errorf("write part file: %w", wErr)
				break
			}
			written += int64(n)
			if onProgress != nil {
				now := time.Now()
				if (totalBytes > 0 && written >= totalBytes) || now.Sub(lastEmit) >= progressEmitInterval {
					onProgress(written, totalBytes)
					lastEmit = now
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			if stalled.Load() && ctx.Err() == nil {
				streamErr = fmt.Errorf("%w: no data received for %s", ErrDownloadStalled, opts.stallTimeout)
			} else {
				streamErr = fmt.Errorf("read response stream: %w", readErr)
			}
			break
		}
	}

	if streamErr != nil {
		_ = f.Close()
		return streamErr
	}
	if onProgress != nil {
		onProgress(written, totalBytes)
	}
	if opts.onPhase != nil && (totalBytes == 0 || written == totalBytes) {
		opts.onPhase("verifying", 0, totalBytes)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close part file: %w", err)
	}
	if totalBytes > 0 && written != totalBytes {
		return fmt.Errorf("%w: got %d of %d bytes", ErrIncompleteDownload, written, totalBytes)
	}
	return nil
}
