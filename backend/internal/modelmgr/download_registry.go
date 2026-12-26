package modelmgr

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
)

type taskKey struct {
	kind ItemKind
	id   string
}

type activeTask struct {
	cancel         context.CancelFunc
	done           chan struct{}
	lastProgressAt time.Time
	progress       protocol.DownloadProgress
}

// downloadRegistry tracks in-flight downloads and model deletion reservations under an isolated
// leaf RWMutex. It holds no *Manager reference and never invokes external callbacks under mu.
type downloadRegistry struct {
	mu            sync.RWMutex
	maxConcurrent int
	shuttingDown  bool
	tasks         map[taskKey]*activeTask
	deleting      map[taskKey]bool
}

func newDownloadRegistry(maxConcurrent int) *downloadRegistry {
	if maxConcurrent <= 0 {
		maxConcurrent = maxConcurrentDownloads
	}
	return &downloadRegistry{
		maxConcurrent: maxConcurrent,
		tasks:         make(map[taskKey]*activeTask),
		deleting:      make(map[taskKey]bool),
	}
}

func (r *downloadRegistry) MarkShuttingDown() {
	r.mu.Lock()
	r.shuttingDown = true
	r.mu.Unlock()
}

// TryStart atomically checks shutdown, deletion, duplicate, and concurrency limits, registers
// the new active task, and increments wg (when non-nil) under mu to avoid Shutdown WaitGroup races.
func (r *downloadRegistry) TryStart(
	key taskKey,
	baseCtx context.Context,
	wg *sync.WaitGroup,
) (*activeTask, context.Context, context.CancelFunc, error) {
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.shuttingDown {
		return nil, nil, nil, ErrShuttingDown
	}
	if r.deleting[key] {
		return nil, nil, nil, fmt.Errorf("%w: %s", ErrModelDeleting, key.id)
	}
	if existing, exists := r.tasks[key]; exists && existing.progress.Active {
		return nil, nil, nil, fmt.Errorf("%w: %s", ErrAlreadyDownloading, key.id)
	}
	activeCount := 0
	for _, t := range r.tasks {
		if t.progress.Active {
			activeCount++
		}
	}
	if activeCount >= r.maxConcurrent {
		return nil, nil, nil, fmt.Errorf("%w: limit=%d", ErrTooManyDownloads, r.maxConcurrent)
	}

	taskCtx, cancel := context.WithCancel(baseCtx)
	task := &activeTask{
		cancel:   cancel,
		done:     make(chan struct{}),
		progress: protocol.DownloadProgress{Active: true, Phase: "downloading"},
	}
	r.tasks[key] = task
	if wg != nil {
		wg.Add(1)
	}
	return task, taskCtx, cancel, nil
}

func (r *downloadRegistry) UpdatePhase(key taskKey, task *activeTask, phase string, verifyPct int, now time.Time) {
	r.mu.Lock()
	if cur, ok := r.tasks[key]; ok && cur == task {
		cur.lastProgressAt = now
		cur.progress.Phase = phase
		cur.progress.VerifyPercent = verifyPct
		cur.progress.BytesPerSec = 0
	}
	r.mu.Unlock()
}

func (r *downloadRegistry) UpdateProgress(
	key taskKey,
	task *activeTask,
	downloaded, total int64,
	pct int,
	bps int64,
	now time.Time,
) {
	r.mu.Lock()
	if cur, ok := r.tasks[key]; ok && cur == task {
		cur.lastProgressAt = now
		cur.progress.Phase = "downloading"
		cur.progress.VerifyPercent = 0
		cur.progress.BytesDownloaded = downloaded
		cur.progress.TotalBytes = total
		cur.progress.Percent = pct
		cur.progress.BytesPerSec = bps
	}
	r.mu.Unlock()
}

func (r *downloadRegistry) SetExtracting(key taskKey, task *activeTask) {
	r.mu.Lock()
	if cur, ok := r.tasks[key]; ok && cur == task {
		cur.progress.Phase = "extracting"
		cur.progress.BytesPerSec = 0
	}
	r.mu.Unlock()
}

func (r *downloadRegistry) ShouldPersist(key taskKey, task *activeTask) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.tasks[key] == task && !r.deleting[key]
}

func (r *downloadRegistry) Finish(key taskKey, task *activeTask, err error, cancelled bool) {
	r.mu.Lock()
	if cur, ok := r.tasks[key]; ok && cur == task {
		cur.progress.Active = false
		cur.progress.BytesPerSec = 0
		if err != nil {
			cur.progress.Phase = ""
			cur.progress.VerifyPercent = 0
			if cancelled {
				cur.progress.Error = ""
			} else {
				cur.progress.Error = friendlyDownloadError(err)
			}
		} else {
			cur.progress.Phase = ""
			cur.progress.Percent = 100
			cur.progress.VerifyPercent = 100
			cur.progress.Error = ""
		}
	}
	r.mu.Unlock()
}

func (r *downloadRegistry) Cancel(key taskKey) bool {
	r.mu.RLock()
	t, ok := r.tasks[key]
	if !ok || !t.progress.Active {
		r.mu.RUnlock()
		return false
	}
	cancel := t.cancel
	r.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
	return true
}

func (r *downloadRegistry) BeginDelete(key taskKey) (*activeTask, error) {
	r.mu.Lock()
	if r.deleting[key] {
		r.mu.Unlock()
		return nil, fmt.Errorf("%w: %s", ErrModelDeleting, key.id)
	}
	r.deleting[key] = true
	existing := r.tasks[key]
	var cancel context.CancelFunc
	if existing != nil {
		cancel = existing.cancel
	}
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return existing, nil
}

func (r *downloadRegistry) EndDelete(key taskKey) {
	r.mu.Lock()
	delete(r.deleting, key)
	r.mu.Unlock()
}

func (r *downloadRegistry) ClearTaskIfSame(key taskKey, expected *activeTask) {
	r.mu.Lock()
	if cur, exists := r.tasks[key]; exists && cur == expected {
		delete(r.tasks, key)
	}
	r.mu.Unlock()
}

func (r *downloadRegistry) HasActiveKind(kind ItemKind) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for k, t := range r.tasks {
		if k.kind == kind && t.progress.Active {
			return true
		}
	}
	return false
}

func (r *downloadRegistry) SnapshotKindState(
	kind ItemKind,
	now time.Time,
) (map[string]protocol.DownloadProgress, map[string]bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	progress := make(map[string]protocol.DownloadProgress, len(r.tasks))
	for k, t := range r.tasks {
		if k.kind == kind {
			progress[k.id] = snapshotTaskProgress(t, now)
		}
	}
	deleting := make(map[string]bool, len(r.deleting))
	for k, del := range r.deleting {
		if del && k.kind == kind {
			deleting[k.id] = true
		}
	}
	return progress, deleting
}

func (r *downloadRegistry) SnapshotProgress(key taskKey, now time.Time) protocol.DownloadProgress {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tasks[key]
	if !ok {
		return protocol.DownloadProgress{}
	}
	return snapshotTaskProgress(t, now)
}

func (r *downloadRegistry) ActiveDoneChan(key taskKey) <-chan struct{} {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if task, ok := r.tasks[key]; ok && task.progress.Active {
		return task.done
	}
	return nil
}

func snapshotTaskProgress(t *activeTask, now time.Time) protocol.DownloadProgress {
	p := t.progress
	if p.Phase == "verifying" || p.Phase == "extracting" {
		p.BytesPerSec = 0
		return p
	}
	if p.Active && !t.lastProgressAt.IsZero() && now.Sub(t.lastProgressAt) > 3*time.Second {
		p.BytesPerSec = 0
	}
	return p
}

func friendlyDownloadError(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, ErrDownloadStalled):
		return "下载连接超时或断流，已保留已下载进度，点「继续下载」可断点续传"
	case errors.Is(err, ErrIncompleteDownload):
		return "远端连接提前中断，已保留已下载进度，点「继续下载」可断点续传"
	case errors.Is(err, ErrChecksumMismatch):
		return "文件完整性校验失败，请重新下载"
	case errors.Is(err, ErrRangeMismatch), errors.Is(err, ErrRangeUnsupported):
		return fmt.Sprintf("远端文件版本变化或不支持断点续传，请点击重新下载（%s）", sanitizeErrorString(err.Error()))
	default:
		return sanitizeErrorString(err.Error())
	}
}
