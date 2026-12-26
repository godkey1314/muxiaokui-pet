package modelmgr

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
)

func downloadWithMirrorFallback(
	ctx context.Context,
	client *http.Client,
	item CatalogItem,
	useMirror bool,
	destPath string,
	onProgress func(downloaded, total int64),
	logger *slog.Logger,
) (string, error) {
	return downloadWithMirrorFallbackOpts(ctx, client, item, useMirror, destPath, onProgress, logger, defaultDownloadOptions())
}

func downloadWithMirrorFallbackOpts(
	ctx context.Context,
	client *http.Client,
	item CatalogItem,
	useMirror bool,
	destPath string,
	onProgress func(downloaded, total int64),
	logger *slog.Logger,
	opts downloadOptions,
) (string, error) {
	candidates := make([]string, 0, len(item.MirrorURLs)+1)
	seen := make(map[string]struct{}, len(item.MirrorURLs)+1)
	if useMirror {
		for _, mURL := range item.MirrorURLs {
			trimmed := strings.TrimSpace(mURL)
			if trimmed == "" {
				continue
			}
			if _, ok := seen[trimmed]; !ok {
				seen[trimmed] = struct{}{}
				candidates = append(candidates, trimmed)
			}
		}
	}
	if official := strings.TrimSpace(item.DownloadURL); official != "" {
		if _, ok := seen[official]; !ok {
			candidates = append(candidates, official)
		}
	}
	if len(candidates) == 0 {
		return "", ErrInvalidURL
	}

	var lastErr error
	for idx, rawURL := range candidates {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		sha, err := downloadFileWithOptions(ctx, client, rawURL, destPath, item.SHA256, item.RequireChecksum, onProgress, opts)
		if err == nil {
			return sha, nil
		}
		if ctx.Err() != nil {
			return "", err
		}
		lastErr = err
		if idx < len(candidates)-1 {
			if logger != nil {
				logger.Warn("download source failed, falling back to next candidate", "id", item.ID, "attempt", idx+1, "error", sanitizeErrorString(err.Error()))
			}
			// Preserve partial chunks across mirrors whenever a valid parallel .part.meta exists
			// and the failure is a transient transport/CDN error (not checksum/range/local-disk failure).
			partPath := destPath + ".part"
			metaPath := partPath + ".meta"
			var lwErr localWriteError
			nonReusable := errors.Is(err, ErrChecksumMismatch) ||
				errors.Is(err, ErrRangeMismatch) ||
				errors.Is(err, ErrRangeUnsupported) ||
				errors.As(err, &lwErr)
			canReuseAcrossMirrors := !nonReusable
			if canReuseAcrossMirrors {
				_, canReuseAcrossMirrors = loadValidPartMeta(metaPath, partPath)
			}
			if !canReuseAcrossMirrors {
				removePartArtifacts(partPath, metaPath)
			}
		}
	}
	return "", lastErr
}

type bundleFileEntry struct {
	item        CatalogItem
	destPath    string
	sizeHint    int64
	actualSize  int64
	alreadyDone bool
	sha         string
	isPrimary   bool
}

func (m *Manager) downloadMultiFileModel(
	ctx context.Context,
	item CatalogItem,
	useMirror bool,
	modelsDir string,
	primaryDest string,
	onProgress ProgressFunc,
	opts downloadOptions,
) (string, error) {
	entries := make([]bundleFileEntry, 0, 1+len(item.CompanionFiles))

	var companionHintSum int64
	for _, c := range item.CompanionFiles {
		if c.SizeBytes > 0 {
			companionHintSum += c.SizeBytes
		}
	}
	primaryHint := int64(item.SizeHintMB) * 1024 * 1024
	if primaryHint > companionHintSum {
		primaryHint -= companionHintSum
	}
	entries = append(entries, bundleFileEntry{
		item:      item,
		destPath:  primaryDest,
		sizeHint:  primaryHint,
		isPrimary: true,
	})
	for i, c := range item.CompanionFiles {
		dest, err := safeJoin(modelsDir, c.RelPath)
		if err != nil {
			return "", fmt.Errorf("resolve companion file %q: %w", c.RelPath, err)
		}
		entries = append(entries, bundleFileEntry{
			item: CatalogItem{
				ID:              fmt.Sprintf("%s#%d", item.ID, i+1),
				Kind:            KindModel,
				Slot:            item.Slot,
				DownloadURL:     c.DownloadURL,
				MirrorURLs:      c.MirrorURLs,
				SHA256:          c.SHA256,
				RequireChecksum: c.RequireChecksum,
				RelPath:         c.RelPath,
			},
			destPath: dest,
			sizeHint: c.SizeBytes,
		})
	}

	// Reuse any already-downloaded files whose pinned SHA256 matches on disk.
	var completedBytes int64
	var totalEstimated int64
	for i := range entries {
		e := &entries[i]
		expected := strings.ToLower(strings.TrimSpace(e.item.SHA256))
		if expected != "" {
			if info, statErr := os.Stat(e.destPath); statErr == nil && !info.IsDir() && info.Size() > 0 {
				var verifyCb ProgressFunc
				if opts.onPhase != nil {
					verifyCb = func(done, total int64) {
						opts.onPhase("verifying", done, total)
					}
				}
				actual, hashErr := computeFileSHA256WithProgress(ctx, e.destPath, verifyCb)
				if hashErr != nil {
					if ctx.Err() != nil {
						return "", ctx.Err()
					}
				} else if strings.EqualFold(actual, expected) {
					e.alreadyDone = true
					e.actualSize = info.Size()
					e.sha = actual
					completedBytes += info.Size()
					totalEstimated += info.Size()
					continue
				}
			}
		}
		if e.sizeHint > 0 {
			totalEstimated += e.sizeHint
		}
	}

	if onProgress != nil && completedBytes > 0 && totalEstimated > 0 {
		onProgress(completedBytes, totalEstimated)
	}

	var primarySHA string
	for i := range entries {
		e := &entries[i]
		if e.alreadyDone {
			if e.isPrimary {
				primarySHA = e.sha
			}
			continue
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}

		baseCompleted := completedBytes
		baseRemainingHint := totalEstimated - baseCompleted - e.sizeHint
		if baseRemainingHint < 0 {
			baseRemainingHint = 0
		}
		fileProgress := func(dl, tot int64) {
			if onProgress == nil {
				return
			}
			effFileTot := tot
			if effFileTot <= 0 {
				effFileTot = e.sizeHint
			}
			if dl > effFileTot {
				effFileTot = dl
			}
			grandTotal := baseCompleted + effFileTot + baseRemainingHint
			if grandTotal < baseCompleted+dl {
				grandTotal = baseCompleted + dl
			}
			onProgress(baseCompleted+dl, grandTotal)
		}

		sha, err := downloadWithMirrorFallbackOpts(ctx, m.client, e.item, useMirror, e.destPath, fileProgress, m.logger, opts)
		if err != nil {
			return "", err
		}
		if info, statErr := os.Stat(e.destPath); statErr == nil {
			e.actualSize = info.Size()
		} else {
			e.actualSize = e.sizeHint
		}
		completedBytes += e.actualSize
		if e.sizeHint > 0 && e.actualSize != e.sizeHint {
			totalEstimated += e.actualSize - e.sizeHint
		} else if e.sizeHint == 0 {
			totalEstimated += e.actualSize
		}
		if e.isPrimary {
			primarySHA = sha
		}
		if onProgress != nil && totalEstimated > 0 {
			onProgress(completedBytes, totalEstimated)
		}
	}

	return primarySHA, nil
}
