package diaglog

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxFileBytes  int64 = 5 << 20 // 5 MiB
	minMaxFileBytes      int64 = 64 << 10
	maxBufferedLineBytes       = 32 << 10
	rotateRetryAttempts        = 3
	rotateRetryBackoff         = 10 * time.Millisecond
)

// RotatingFileWriter is a thread-safe io.WriteCloser that lazily opens its target file
// and rotates it to "<path>.old" once writes exceed maxBytes.
type RotatingFileWriter struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	file     *os.File
	size     int64
	closed   bool
}

// NewRotatingFileWriter creates a rotating writer clamped to at least 64 KiB (default 5 MiB).
func NewRotatingFileWriter(path string, maxBytes int64) *RotatingFileWriter {
	if maxBytes <= 0 {
		maxBytes = defaultMaxFileBytes
	}
	if maxBytes < minMaxFileBytes {
		maxBytes = minMaxFileBytes
	}
	return &RotatingFileWriter{
		path:     filepath.Clean(strings.TrimSpace(path)),
		maxBytes: maxBytes,
	}
}

func (w *RotatingFileWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return 0, os.ErrClosed
	}
	if len(p) == 0 {
		return 0, nil
	}
	if w.path == "" || w.path == "." {
		return 0, errors.New("rotating file writer: empty file path")
	}
	if err := w.ensureOpenLocked(); err != nil {
		return 0, err
	}
	if w.size > 0 && w.size+int64(len(p)) > w.maxBytes {
		if err := w.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *RotatingFileWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return nil
	}
	w.closed = true
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func (w *RotatingFileWriter) ensureOpenLocked() error {
	if w.file != nil {
		return nil
	}
	dir := filepath.Dir(w.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create log dir %q: %w", dir, err)
	}
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open log file %q: %w", w.path, err)
	}
	var sz int64
	if info, statErr := f.Stat(); statErr == nil {
		sz = info.Size()
	}
	w.file = f
	w.size = sz
	return nil
}

func (w *RotatingFileWriter) rotateLocked() error {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	oldPath := w.path + ".old"
	var renameErr error
	for attempt := 0; attempt < rotateRetryAttempts; attempt++ {
		_ = os.Remove(oldPath)
		renameErr = os.Rename(w.path, oldPath)
		if renameErr == nil || errors.Is(renameErr, os.ErrNotExist) {
			renameErr = nil
			break
		}
		time.Sleep(rotateRetryBackoff)
	}
	if renameErr != nil {
		// Fall back to truncating in-place when Windows sharing temporarily blocks rename,
		// so disk logs remain bounded and never wedge the writer.
		f, err := os.OpenFile(w.path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			return fmt.Errorf("truncate log file after rotate failure: %w", err)
		}
		w.file = f
		w.size = 0
		return nil
	}
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("reopen rotated log file %q: %w", w.path, err)
	}
	w.file = f
	w.size = 0
	return nil
}

type sanitizingLineWriter struct {
	mu     sync.Mutex
	dst    io.Writer
	buf    []byte
	closed bool
}

func newSanitizingLineWriter(dst io.Writer) *sanitizingLineWriter {
	return &sanitizingLineWriter{dst: dst}
}

func (w *sanitizingLineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return 0, os.ErrClosed
	}
	if len(p) == 0 {
		return 0, nil
	}
	total := len(p)
	data := p
	for len(data) > 0 {
		nl := bytes.IndexByte(data, '\n')
		if nl < 0 {
			w.buf = append(w.buf, data...)
			if len(w.buf) >= maxBufferedLineBytes {
				if err := w.flushBufLocked(); err != nil {
					return 0, err
				}
			}
			break
		}
		w.buf = append(w.buf, data[:nl]...)
		if err := w.flushBufLocked(); err != nil {
			return 0, err
		}
		data = data[nl+1:]
	}
	return total, nil
}

func (w *sanitizingLineWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return nil
	}
	w.closed = true
	if len(w.buf) > 0 {
		return w.flushBufLocked()
	}
	return nil
}

func (w *sanitizingLineWriter) flushBufLocked() error {
	line := strings.TrimRight(string(w.buf), "\r")
	w.buf = w.buf[:0]
	sanitized := SanitizeLine(line)
	_, err := w.dst.Write([]byte(sanitized + "\n"))
	return err
}
