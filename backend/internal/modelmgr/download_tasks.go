package modelmgr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

func (m *Manager) StartDownload(ctx context.Context, kind ItemKind, id string, useMirror bool) error {
	item, ok := m.findCatalogItem(kind, id)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownItem, id)
	}

	if kind == KindModel {
		m.dirMu.RLock()
		defer m.dirMu.RUnlock()
	}

	var baseTarget string
	if kind == KindModel {
		dir, err := m.GetModelsDir(ctx)
		if err != nil {
			return err
		}
		baseTarget = dir
	} else {
		baseTarget = m.RuntimeDir()
	}

	destPath, err := safeJoin(baseTarget, item.RelPath)
	if err != nil {
		return fmt.Errorf("resolve destination: %w", err)
	}

	key := taskKey{kind: kind, id: id}

	var (
		task    *activeTask
		taskCtx context.Context
		cancel  context.CancelFunc
	)
	if kind == KindRuntime {
		m.mu.RLock()
		if m.shuttingDown {
			m.mu.RUnlock()
			return ErrShuttingDown
		}
		if m.runtimeComponentInstallingLocked(id) {
			m.mu.RUnlock()
			return fmt.Errorf("%w: runtime install chain already active for %s", ErrAlreadyDownloading, id)
		}
		task, taskCtx, cancel, err = m.downloads.TryStart(key, m.baseCtx, &m.wg)
		m.mu.RUnlock()
	} else {
		task, taskCtx, cancel, err = m.downloads.TryStart(key, m.baseCtx, &m.wg)
	}
	if err != nil {
		return err
	}

	if kind == KindModel {
		if err := m.store.UpsertInstalledModel(ctx, store.InstalledModelRecord{
			ModelID:   item.ID,
			Slot:      item.Slot,
			Version:   item.Version,
			LocalPath: destPath,
			Status:    "downloading",
		}); err != nil {
			m.logger.Warn("failed to record downloading status", "id", item.ID, "error", err)
		}
	}

	go func() {
		defer m.wg.Done()
		defer close(task.done)
		defer cancel()
		m.runDownloadTask(taskCtx, key, task, item, useMirror, baseTarget, destPath)
	}()

	return nil
}

func (m *Manager) runDownloadTask(
	ctx context.Context,
	key taskKey,
	task *activeTask,
	item CatalogItem,
	useMirror bool,
	baseTarget string,
	destPath string,
) {
	var (
		speedMu         sync.Mutex
		lastSampleTime  = time.Now()
		lastSampleBytes int64
		currentSpeed    int64
		initialized     bool
	)

	opts := defaultDownloadOptions()
	opts.onPhase = func(phase string, done, total int64) {
		vpct := 0
		if total > 0 {
			vpct = int((done * 100) / total)
			if vpct > 100 {
				vpct = 100
			}
		}
		m.downloads.UpdatePhase(key, task, phase, vpct, time.Now())
	}

	onProgress := func(downloaded, total int64) {
		pct := 0
		if total > 0 {
			pct = int((downloaded * 100) / total)
			if pct > 100 {
				pct = 100
			}
		}

		now := time.Now()
		speedMu.Lock()
		if !initialized || downloaded < lastSampleBytes {
			initialized = true
			lastSampleTime = now
			lastSampleBytes = downloaded
			currentSpeed = 0
		} else if elapsed := now.Sub(lastSampleTime); elapsed >= 500*time.Millisecond {
			delta := downloaded - lastSampleBytes
			currentSpeed = int64(float64(delta) / elapsed.Seconds())
			lastSampleTime = now
			lastSampleBytes = downloaded
		}
		bps := currentSpeed
		speedMu.Unlock()

		m.downloads.UpdateProgress(key, task, downloaded, total, pct, bps, now)
	}

	var (
		sha string
		err error
	)
	if len(item.CompanionFiles) == 0 {
		sha, err = downloadWithMirrorFallbackOpts(ctx, m.client, item, useMirror, destPath, onProgress, m.logger, opts)
	} else {
		sha, err = m.downloadMultiFileModel(ctx, item, useMirror, baseTarget, destPath, onProgress, opts)
	}

	if err == nil && item.Kind == KindRuntime && (item.ExtractSubdir != "" || strings.HasSuffix(strings.ToLower(destPath), ".gz")) {
		m.downloads.SetExtracting(key, task)
		err = extractRuntimeArchiveSafe(ctx, destPath, baseTarget, item)
		if err == nil {
			_ = os.Remove(destPath)
		}
	}

	cancelled := errors.Is(ctx.Err(), context.Canceled)

	// Persist final model DB state BEFORE flipping Active=false so Active remains a strict barrier
	// against concurrent StartDownload / SetModelsDir and ListModels never observes a torn state.
	if item.Kind == KindModel && m.downloads.ShouldPersist(key, task) {
		persistCtx, persistCancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err == nil {
			if dbErr := m.store.UpsertInstalledModel(persistCtx, store.InstalledModelRecord{
				ModelID:   item.ID,
				Slot:      item.Slot,
				Version:   item.Version,
				LocalPath: destPath,
				SHA256:    sha,
				Status:    "ready",
			}); dbErr != nil {
				m.logger.Warn("failed to persist ready model", "id", item.ID, "error", dbErr)
			}
		} else if errors.Is(err, ErrChecksumMismatch) {
			if dbErr := m.store.UpsertInstalledModel(persistCtx, store.InstalledModelRecord{
				ModelID:   item.ID,
				Slot:      item.Slot,
				Version:   item.Version,
				LocalPath: destPath,
				Status:    "corrupted",
			}); dbErr != nil {
				m.logger.Warn("failed to persist corrupted model", "id", item.ID, "error", dbErr)
			}
		} else {
			// Clear transient downloading state so DB does not remain stuck in 'downloading'.
			if dbErr := m.store.DeleteInstalledModel(persistCtx, item.ID); dbErr != nil {
				m.logger.Warn("failed to clear aborted download record", "id", item.ID, "error", dbErr)
			}
		}
		persistCancel()
	}

	m.downloads.Finish(key, task, err, cancelled)

	if item.Kind == KindRuntime && m.onRuntimeChanged != nil {
		m.onRuntimeChanged()
	} else if item.Kind == KindModel && err == nil && m.onModelChanged != nil {
		m.onModelChanged(item.Slot, item.ID)
	}

	if err != nil {
		if cancelled {
			m.logger.Info("download task cancelled", "kind", item.Kind, "id", item.ID)
		} else {
			m.logger.Warn("download task failed", "kind", item.Kind, "id", item.ID, "error", sanitizeErrorString(err.Error()))
		}
	} else {
		m.logger.Info("download task completed", "kind", item.Kind, "id", item.ID, "sha256", sha)
	}
}

func (m *Manager) CancelDownload(kind ItemKind, id string) bool {
	return m.downloads.Cancel(taskKey{kind: kind, id: id})
}

func (m *Manager) DeleteModel(ctx context.Context, id string) error {
	item, ok := m.findCatalogItem(KindModel, id)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownItem, id)
	}

	if err := m.deleteModelUnderDirLock(ctx, item); err != nil {
		return err
	}

	// Run post-delete hook strictly AFTER releasing dirMu so callers (e.g. ChatService.OnLocalModelDeleted)
	// can safely acquire higher-level locks without violating lock hierarchy.
	if item.Slot == "llm" && m.afterModelDelete != nil {
		m.afterModelDelete(ctx, id)
	}
	return nil
}

func (m *Manager) deleteModelUnderDirLock(ctx context.Context, item CatalogItem) error {
	id := item.ID
	// Hold dirMu.RLock and reserve deleting[key] so neither SetModelsDir nor StartDownload can race deletion.
	m.dirMu.RLock()
	defer m.dirMu.RUnlock()

	key := taskKey{kind: KindModel, id: id}
	existing, err := m.downloads.BeginDelete(key)
	if err != nil {
		return err
	}
	defer m.downloads.EndDelete(key)

	// Wait for any active download goroutine to close file handles before deleting files on Windows.
	if existing != nil {
		select {
		case <-existing.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	modelsDir, err := m.GetModelsDir(ctx)
	if err != nil {
		return err
	}
	destPath, err := safeJoin(modelsDir, item.RelPath)
	if err != nil {
		return err
	}

	// Release any Windows file locks held by local LLM or voice sidecar before removing weights.
	if (item.Slot == "llm" || item.Slot == "stt" || item.Slot == "tts") && m.beforeModelDelete != nil {
		m.beforeModelDelete(item.Slot, id)
	}

	removeTargetAndParts := func(target string) error {
		for _, p := range []string{target, target + ".part", target + ".part.meta", target + ".part.meta.tmp"} {
			if rmErr := os.Remove(p); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				return fmt.Errorf("remove %q: %w", p, rmErr)
			}
		}
		return nil
	}
	if err := removeTargetAndParts(destPath); err != nil {
		return err
	}
	for _, comp := range item.CompanionFiles {
		compPath, cErr := safeJoin(modelsDir, comp.RelPath)
		if cErr != nil {
			continue
		}
		if err := removeTargetAndParts(compPath); err != nil {
			return err
		}
	}

	m.downloads.ClearTaskIfSame(key, existing)

	return m.store.DeleteInstalledModel(ctx, id)
}

func (m *Manager) snapshotProgress(kind ItemKind, id string) protocol.DownloadProgress {
	return m.downloads.SnapshotProgress(taskKey{kind: kind, id: id}, time.Now())
}
