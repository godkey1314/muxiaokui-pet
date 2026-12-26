package modelmgr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type httpStatusError struct {
	code int
}

func (e httpStatusError) Error() string {
	return fmt.Sprintf("segment unexpected http status: %d", e.code)
}

type localWriteError struct {
	offset int64
	cause  error
}

func (e localWriteError) Error() string {
	return fmt.Sprintf("write segment at %d: %v", e.offset, e.cause)
}

func (e localWriteError) Unwrap() error {
	return e.cause
}

func isRetryableSegmentErr(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	if errors.Is(err, ErrRangeUnsupported) || errors.Is(err, ErrRangeMismatch) || errors.Is(err, ErrInvalidURL) {
		return false
	}
	var lw localWriteError
	if errors.As(err, &lw) {
		return false
	}
	var stErr httpStatusError
	if errors.As(err, &stErr) {
		return stErr.code == http.StatusRequestTimeout ||
			stErr.code == http.StatusTooManyRequests ||
			stErr.code >= 500
	}
	return true
}

func waitRetryBackoff(ctx context.Context, base time.Duration, attempt int) error {
	if base <= 0 {
		return nil
	}
	delay := base
	for i := 0; i < attempt; i++ {
		delay *= 2
		if delay >= 8*time.Second {
			delay = 8 * time.Second
			break
		}
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type partSegment struct {
	Start   int64 `json:"start"`
	End     int64 `json:"end"`
	Written int64 `json:"written"`
}

type partMeta struct {
	TotalBytes int64         `json:"totalBytes"`
	Segments   []partSegment `json:"segments"`
}

func buildInitialPartMeta(existingPrefix, totalBytes int64, workers int) (partMeta, int) {
	return buildInitialPartMetaWithChunk(existingPrefix, totalBytes, workers, defaultLargeChunkSize, largeChunkThreshold)
}

func buildInitialPartMetaWithChunk(existingPrefix, totalBytes int64, workers int, chunkSize, chunkThreshold int64) (partMeta, int) {
	if workers < 1 {
		workers = 1
	}
	segments := make([]partSegment, 0, workers+1)
	leadIdx := 0
	if existingPrefix > 0 {
		// Preserve already-downloaded single-stream prefix seamlessly without re-downloading.
		segments = append(segments, partSegment{
			Start:   0,
			End:     existingPrefix - 1,
			Written: existingPrefix,
		})
		leadIdx = 1
	}
	remaining := totalBytes - existingPrefix
	if remaining <= 0 {
		return partMeta{TotalBytes: totalBytes, Segments: segments}, leadIdx
	}

	// For large models (>= 256 MiB), split into fixed 64 MiB work-stealing chunks so a single slow CDN
	// connection never holds up multi-gigabyte tails and transient timeouts can retry cheaply.
	if chunkSize > 0 && chunkThreshold > 0 && remaining >= chunkThreshold {
		maxDynamic := maxPartMetaSegments - len(segments)
		if maxDynamic < workers {
			maxDynamic = workers
		}
		effectiveChunk := chunkSize
		if (remaining+effectiveChunk-1)/effectiveChunk > int64(maxDynamic) {
			effectiveChunk = (remaining + int64(maxDynamic) - 1) / int64(maxDynamic)
		}
		cur := existingPrefix
		for cur < totalBytes {
			end := cur + effectiveChunk - 1
			if end >= totalBytes {
				end = totalBytes - 1
			}
			segments = append(segments, partSegment{
				Start:   cur,
				End:     end,
				Written: 0,
			})
			cur = end + 1
		}
		return partMeta{TotalBytes: totalBytes, Segments: segments}, leadIdx
	}

	if int64(workers) > remaining {
		workers = int(remaining)
	}
	baseChunk := remaining / int64(workers)
	extra := remaining % int64(workers)
	cur := existingPrefix
	for i := 0; i < workers; i++ {
		sz := baseChunk
		if int64(i) < extra {
			sz++
		}
		segments = append(segments, partSegment{
			Start:   cur,
			End:     cur + sz - 1,
			Written: 0,
		})
		cur += sz
	}
	return partMeta{TotalBytes: totalBytes, Segments: segments}, leadIdx
}

// inspectResumableProgress checks whether destPath has an intact, partially downloaded .part/.part.meta pair.
func inspectResumableProgress(destPath string) (downloaded, total int64, ok bool) {
	partPath := destPath + ".part"
	metaPath := partPath + ".meta"
	meta, valid := loadValidPartMeta(metaPath, partPath)
	if !valid || meta.TotalBytes <= 0 {
		return 0, 0, false
	}
	var sum int64
	for _, seg := range meta.Segments {
		sum += seg.Written
	}
	if sum <= 0 || sum >= meta.TotalBytes {
		return 0, 0, false
	}
	return sum, meta.TotalBytes, true
}

func loadValidPartMeta(metaPath, partPath string) (partMeta, bool) {
	metaInfo, err := os.Stat(metaPath)
	if err != nil || metaInfo.IsDir() || metaInfo.Size() == 0 || metaInfo.Size() > maxPartMetaBytes {
		return partMeta{}, false
	}
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return partMeta{}, false
	}
	var meta partMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return partMeta{}, false
	}
	if meta.TotalBytes <= 0 || len(meta.Segments) == 0 || len(meta.Segments) > maxPartMetaSegments {
		return partMeta{}, false
	}
	info, err := os.Stat(partPath)
	if err != nil || info.IsDir() || info.Size() > meta.TotalBytes {
		return partMeta{}, false
	}
	var (
		expectedStart int64
		maxWrittenEnd int64
	)
	for _, seg := range meta.Segments {
		if seg.Start != expectedStart || seg.End < seg.Start {
			return partMeta{}, false
		}
		segLen := seg.End - seg.Start + 1
		if seg.Written < 0 || seg.Written > segLen {
			return partMeta{}, false
		}
		if seg.Written > 0 {
			if writtenEnd := seg.Start + seg.Written; writtenEnd > maxWrittenEnd {
				maxWrittenEnd = writtenEnd
			}
		}
		expectedStart = seg.End + 1
	}
	if expectedStart != meta.TotalBytes || info.Size() < maxWrittenEnd {
		return partMeta{}, false
	}
	return meta, true
}

func savePartMetaAtomic(metaPath string, meta *partMeta) error {
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	tmpPath := metaPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, metaPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// parseContentRange parses "bytes <start>-<end>/<total>".
func parseContentRange(header string) (start, end, total int64, ok bool) {
	trimmed := strings.TrimSpace(header)
	if !strings.HasPrefix(trimmed, "bytes ") {
		return 0, 0, 0, false
	}
	spec := strings.TrimPrefix(trimmed, "bytes ")
	rangePart, totalPart, hasSlash := strings.Cut(spec, "/")
	if !hasSlash || totalPart == "*" {
		return 0, 0, 0, false
	}
	startStr, endStr, hasDash := strings.Cut(rangePart, "-")
	if !hasDash {
		return 0, 0, 0, false
	}
	s, err1 := strconv.ParseInt(strings.TrimSpace(startStr), 10, 64)
	e, err2 := strconv.ParseInt(strings.TrimSpace(endStr), 10, 64)
	tot, err3 := strconv.ParseInt(strings.TrimSpace(totalPart), 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || s < 0 || e < s || tot <= e {
		return 0, 0, 0, false
	}
	return s, e, tot, true
}

func computeFileSHA256(ctx context.Context, path string) (string, error) {
	return computeFileSHA256WithProgress(ctx, path, nil)
}

func computeFileSHA256WithProgress(ctx context.Context, path string, onProgress ProgressFunc) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	var totalSize int64
	if info, statErr := f.Stat(); statErr == nil {
		totalSize = info.Size()
	}
	var (
		hashed   int64
		lastEmit time.Time
	)
	if onProgress != nil {
		onProgress(0, totalSize)
		lastEmit = time.Now()
	}

	h := sha256.New()
	buf := make([]byte, sha256ReadBufferSize)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, readErr := f.Read(buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
			hashed += int64(n)
			if onProgress != nil {
				now := time.Now()
				if (totalSize > 0 && hashed >= totalSize) || now.Sub(lastEmit) >= progressEmitInterval {
					onProgress(hashed, totalSize)
					lastEmit = now
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	if onProgress != nil {
		onProgress(hashed, totalSize)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
