package modelmgr

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

func runParallelSegments(
	ctx context.Context,
	client *http.Client,
	rawURL string,
	partPath string,
	metaPath string,
	meta partMeta,
	leadResp *http.Response,
	leadCancel context.CancelFunc,
	leadIdx int,
	onProgress ProgressFunc,
	opts downloadOptions,
) error {
	defer func() {
		if leadResp != nil {
			_ = leadResp.Body.Close()
		}
	}()

	var (
		metaMu        sync.Mutex
		lastMetaFlush = time.Now()
	)
	if err := savePartMetaAtomic(metaPath, &meta); err != nil {
		return fmt.Errorf("persist part meta: %w", err)
	}

	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open parallel part file: %w", err)
	}
	markFileSparse(f)
	fileClosed := false
	closeFile := func() error {
		if fileClosed {
			return nil
		}
		fileClosed = true
		return f.Close()
	}
	defer func() {
		_ = closeFile()
	}()

	var totalWritten atomic.Int64
	for _, seg := range meta.Segments {
		totalWritten.Add(seg.Written)
	}

	var (
		progressMu   sync.Mutex
		lastEmitTime time.Time
		lastEmitVal  int64 = -1
	)
	emitProgress := func(force bool, startThrottle bool) {
		if onProgress == nil {
			return
		}
		progressMu.Lock()
		cur := totalWritten.Load()
		now := time.Now()
		if !force && cur < meta.TotalBytes && !lastEmitTime.IsZero() && now.Sub(lastEmitTime) < progressEmitInterval {
			progressMu.Unlock()
			return
		}
		if cur < lastEmitVal {
			cur = lastEmitVal
		}
		lastEmitVal = cur
		if startThrottle {
			lastEmitTime = now
		}
		onProgress(cur, meta.TotalBytes)
		progressMu.Unlock()
	}
	emitProgress(true, false)

	groupCtx, groupCancel := context.WithCancel(ctx)
	defer groupCancel()

	var (
		firstErrMu sync.Mutex
		firstErr   error
		wg         sync.WaitGroup
	)
	recordErr := func(e error) {
		if e == nil {
			return
		}
		firstErrMu.Lock()
		if firstErr == nil {
			firstErr = e
			groupCancel()
		}
		firstErrMu.Unlock()
	}

	var (
		queueMu sync.Mutex
		pending []int
	)
	for i := range meta.Segments {
		seg := meta.Segments[i]
		segLen := seg.End - seg.Start + 1
		if seg.Written >= segLen {
			continue
		}
		if i == leadIdx && leadResp != nil {
			continue
		}
		pending = append(pending, i)
	}

	hasLeadTask := leadIdx >= 0 && leadIdx < len(meta.Segments) && leadResp != nil &&
		meta.Segments[leadIdx].Written < (meta.Segments[leadIdx].End-meta.Segments[leadIdx].Start+1)
	defer func() {
		// Close unconsumed lead response if an early exit prevented worker 0 from taking ownership.
		if leadResp != nil {
			if leadCancel != nil {
				leadCancel()
			}
			_ = leadResp.Body.Close()
		}
	}()

	totalTasks := len(pending)
	if hasLeadTask {
		totalTasks++
	}
	workerCount := opts.parallelWorkers
	if workerCount > totalTasks {
		workerCount = totalTasks
	}
	if workerCount < 1 && totalTasks > 0 {
		workerCount = 1
	}

	takeNext := func() (int, bool) {
		queueMu.Lock()
		defer queueMu.Unlock()
		if len(pending) == 0 {
			return -1, false
		}
		idx := pending[0]
		pending = pending[1:]
		return idx, true
	}

	onSegDelta := func(segIdx int, delta, curWritten int64) {
		metaMu.Lock()
		meta.Segments[segIdx].Written = curWritten
		if time.Since(lastMetaFlush) >= metaFlushInterval {
			_ = savePartMetaAtomic(metaPath, &meta)
			lastMetaFlush = time.Now()
		}
		metaMu.Unlock()
		totalWritten.Add(delta)
		emitProgress(false, true)
	}

	for w := 0; w < workerCount; w++ {
		var (
			initSegIdx   = -1
			reusedResp   *http.Response
			reusedCancel context.CancelFunc
		)
		if w == 0 && hasLeadTask {
			initSegIdx = leadIdx
			reusedResp = leadResp
			reusedCancel = leadCancel
			leadResp = nil
		}

		wg.Add(1)
		go func(firstSeg int, preOpened *http.Response, preOpenedCancel context.CancelFunc) {
			defer wg.Done()

			segIdx := firstSeg
			usePreOpened := preOpened
			usePreCancel := preOpenedCancel
			defer func() {
				// Defensive cleanup if worker exits before consuming preOpened (e.g. groupCtx already cancelled).
				if usePreOpened != nil {
					if usePreCancel != nil {
						usePreCancel()
					}
					_ = usePreOpened.Body.Close()
				}
			}()

			for {
				if segIdx < 0 {
					var ok bool
					segIdx, ok = takeNext()
					if !ok {
						return
					}
				}
				if groupCtx.Err() != nil {
					return
				}

				metaMu.Lock()
				segCopy := meta.Segments[segIdx]
				metaMu.Unlock()

				segErr := streamSegmentWithRetry(
					groupCtx,
					client,
					rawURL,
					f,
					&segCopy,
					meta.TotalBytes,
					usePreOpened,
					usePreCancel,
					opts,
					func(delta, curWritten int64) {
						onSegDelta(segIdx, delta, curWritten)
					},
				)
				usePreOpened = nil
				usePreCancel = nil

				metaMu.Lock()
				meta.Segments[segIdx].Written = segCopy.Written
				_ = savePartMetaAtomic(metaPath, &meta)
				lastMetaFlush = time.Now()
				metaMu.Unlock()

				if segErr != nil {
					recordErr(segErr)
					return
				}
				segIdx = -1
			}
		}(initSegIdx, reusedResp, reusedCancel)
	}

	wg.Wait()

	if firstErr != nil {
		if !errors.Is(firstErr, ErrRangeUnsupported) && !errors.Is(firstErr, ErrRangeMismatch) {
			metaMu.Lock()
			_ = savePartMetaAtomic(metaPath, &meta)
			metaMu.Unlock()
		}
		return firstErr
	}
	if err := ctx.Err(); err != nil {
		metaMu.Lock()
		_ = savePartMetaAtomic(metaPath, &meta)
		metaMu.Unlock()
		return err
	}
	emitProgress(true, true)
	if opts.onPhase != nil && totalWritten.Load() == meta.TotalBytes {
		opts.onPhase("verifying", 0, meta.TotalBytes)
	}
	// Close without blocking on a full sparse FlushFileBuffers (which stalls 20+ seconds on SATA HDDs);
	// integrity is immediately verified end-to-end by full-file SHA256 before atomic rename.
	if err := closeFile(); err != nil {
		return fmt.Errorf("close parallel part file: %w", err)
	}
	if totalWritten.Load() != meta.TotalBytes {
		return fmt.Errorf("%w: got %d of %d bytes", ErrIncompleteDownload, totalWritten.Load(), meta.TotalBytes)
	}
	return nil
}

func streamSegmentWithRetry(
	ctx context.Context,
	client *http.Client,
	rawURL string,
	f *os.File,
	seg *partSegment,
	totalBytes int64,
	preOpened *http.Response,
	preOpenedCancel context.CancelFunc,
	opts downloadOptions,
	onDelta func(delta int64, curWritten int64),
) error {
	maxAttempts := 1 + opts.segmentRetries
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			if waitErr := waitRetryBackoff(ctx, opts.retryBaseDelay, attempt-1); waitErr != nil {
				return waitErr
			}
		}
		curPreOpened := preOpened
		curPreCancel := preOpenedCancel
		if attempt > 0 {
			curPreOpened = nil
			curPreCancel = nil
		}
		err := streamSegment(ctx, client, rawURL, f, seg, totalBytes, curPreOpened, curPreCancel, opts.stallTimeout, onDelta)
		if err == nil {
			return nil
		}
		lastErr = err
		if !isRetryableSegmentErr(ctx, err) || attempt == maxAttempts-1 {
			return err
		}
	}
	return lastErr
}

func streamSegment(
	ctx context.Context,
	client *http.Client,
	rawURL string,
	f *os.File,
	seg *partSegment,
	totalBytes int64,
	preOpened *http.Response,
	preOpenedCancel context.CancelFunc,
	stallTimeout time.Duration,
	onDelta func(delta int64, curWritten int64),
) error {
	segLen := seg.End - seg.Start + 1
	remaining := segLen - seg.Written
	if remaining <= 0 {
		if preOpened != nil {
			if preOpenedCancel != nil {
				preOpenedCancel()
			}
			_ = preOpened.Body.Close()
		}
		return nil
	}

	reqCtx, cancelReq := context.WithCancel(ctx)
	var stalled atomic.Bool
	timer := time.AfterFunc(stallTimeout, func() {
		stalled.Store(true)
		cancelReq()
	})
	defer func() {
		timer.Stop()
		cancelReq()
	}()

	var body io.Reader
	if preOpened != nil {
		// Release the unbounded lead stream immediately once segment 0 completes (or errors)
		// so unread tail bytes never leak connections or exhaust HTTP/2 flow-control windows.
		defer func() {
			if preOpenedCancel != nil {
				preOpenedCancel()
			}
			_ = preOpened.Body.Close()
		}()
		// Cancel the pre-opened HTTP request via its Context (Go net/http concurrency-safe path for HTTP/1.1 & HTTP/2)
		// rather than calling Body.Close() concurrently with Body.Read().
		if preOpenedCancel != nil {
			stopWatch := context.AfterFunc(reqCtx, preOpenedCancel)
			defer stopWatch()
		}
		body = io.LimitReader(preOpened.Body, remaining)
	} else {
		reqStart := seg.Start + seg.Written
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
		if err != nil {
			return fmt.Errorf("build segment request: %w", err)
		}
		req.Header.Set("User-Agent", downloadUserAgent)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", reqStart, seg.End))

		resp, err := client.Do(req)
		if err != nil {
			if stalled.Load() && ctx.Err() == nil {
				return fmt.Errorf("%w: segment header timeout after %s", ErrDownloadStalled, stallTimeout)
			}
			return fmt.Errorf("segment http get: %w", err)
		}
		defer resp.Body.Close()
		timer.Reset(stallTimeout)

		switch resp.StatusCode {
		case http.StatusPartialContent:
		case http.StatusOK:
			return fmt.Errorf("%w: segment received status 200", ErrRangeUnsupported)
		case http.StatusRequestedRangeNotSatisfiable:
			return fmt.Errorf("%w: segment received status 416", ErrRangeMismatch)
		default:
			return httpStatusError{code: resp.StatusCode}
		}
		rStart, rEnd, rTotal, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if !ok || rStart != reqStart || rEnd != seg.End || rTotal != totalBytes {
			return fmt.Errorf("%w: segment header=%q want=%d-%d/%d", ErrRangeMismatch, resp.Header.Get("Content-Range"), reqStart, seg.End, totalBytes)
		}
		body = io.LimitReader(resp.Body, remaining)
	}

	// Coalesce reads into up to 1 MiB sequential WriteAt batches (scaled to small segments, with
	// immediate first-chunk flush and 500ms flush cap) so multi-GB downloads avoid HDD fragmentation
	// while still reporting immediate progress on slow or small streams.
	bufCap := segmentWriteBufferSize
	if quarter := int(segLen / 4); quarter > 0 && quarter < bufCap {
		bufCap = quarter
	}
	if bufCap < 16*1024 {
		bufCap = 16 * 1024
	}
	writeBuf := make([]byte, bufCap)
	bufLen := 0
	lastFlush := time.Now()
	flushBuf := func() error {
		if bufLen == 0 {
			return nil
		}
		writeOffset := seg.Start + seg.Written
		if _, wErr := f.WriteAt(writeBuf[:bufLen], writeOffset); wErr != nil {
			return localWriteError{offset: writeOffset, cause: wErr}
		}
		delta := int64(bufLen)
		seg.Written += delta
		bufLen = 0
		lastFlush = time.Now()
		onDelta(delta, seg.Written)
		return nil
	}

	for remaining > 0 {
		maxRead := len(writeBuf) - bufLen
		if int64(maxRead) > remaining {
			maxRead = int(remaining)
		}
		n, readErr := body.Read(writeBuf[bufLen : bufLen+maxRead])
		if n > 0 {
			timer.Reset(stallTimeout)
			bufLen += n
			remaining -= int64(n)
			if seg.Written == 0 || bufLen >= len(writeBuf) || remaining == 0 || time.Since(lastFlush) >= segmentWriteFlushInterval {
				if wErr := flushBuf(); wErr != nil {
					return wErr
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			if wErr := flushBuf(); wErr != nil {
				return wErr
			}
			if stalled.Load() && ctx.Err() == nil {
				return fmt.Errorf("%w: segment stalled for %s", ErrDownloadStalled, stallTimeout)
			}
			return fmt.Errorf("read segment stream: %w", readErr)
		}
	}
	if wErr := flushBuf(); wErr != nil {
		return wErr
	}

	if remaining != 0 {
		return fmt.Errorf("%w: segment short by %d bytes", ErrIncompleteDownload, remaining)
	}
	return nil
}
