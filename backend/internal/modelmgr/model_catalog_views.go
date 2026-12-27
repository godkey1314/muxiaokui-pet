package modelmgr

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/store"
)

const (
	localTTSIDPrefix          = "local-tts-"
	maxCustomVoiceConfigBytes = 1 << 20
	maxLocalModelMetaBytes    = 64 << 10
)

func modelFilesComplete(modelsDir string, item CatalogItem) (string, bool) {
	dest, err := safeJoin(modelsDir, item.RelPath)
	if err != nil {
		return "", false
	}
	info, statErr := os.Stat(dest)
	if statErr != nil || info.IsDir() || info.Size() <= 0 {
		return dest, false
	}
	for _, comp := range item.CompanionFiles {
		compPath, cErr := safeJoin(modelsDir, comp.RelPath)
		if cErr != nil {
			return dest, false
		}
		cInfo, cStatErr := os.Stat(compPath)
		if cStatErr != nil || cInfo.IsDir() || cInfo.Size() <= 0 {
			return dest, false
		}
	}
	return dest, true
}

func inspectModelResumable(modelsDir string, item CatalogItem, primaryDest string) (int64, int64, bool) {
	if len(item.CompanionFiles) == 0 {
		return inspectResumableProgress(primaryDest)
	}
	paths := make([]string, 0, 1+len(item.CompanionFiles))
	paths = append(paths, primaryDest)
	for _, comp := range item.CompanionFiles {
		compPath, err := safeJoin(modelsDir, comp.RelPath)
		if err != nil {
			continue
		}
		paths = append(paths, compPath)
	}
	var downloaded, knownTotal int64
	hasPartial := false
	hasCompleted := false
	hasMissing := false
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
			downloaded += info.Size()
			knownTotal += info.Size()
			hasCompleted = true
			continue
		}
		hasMissing = true
		if dl, tot, ok := inspectResumableProgress(p); ok {
			downloaded += dl
			knownTotal += tot
			hasPartial = true
		}
	}
	if !hasMissing || (!hasPartial && !hasCompleted) {
		return 0, 0, false
	}
	hintBytes := int64(item.SizeHintMB) * 1024 * 1024
	total := knownTotal
	if hintBytes > total {
		total = hintBytes
	}
	if total < downloaded {
		total = downloaded
	}
	return downloaded, total, downloaded > 0 && total > 0
}

func (m *Manager) scanExistingModels(ctx context.Context, modelsDir string) error {
	for _, item := range m.modelCatalog {
		dest, complete := modelFilesComplete(modelsDir, item)
		if complete {
			rec, ok, err := m.store.GetInstalledModel(ctx, item.ID)
			if err != nil {
				return err
			}
			sha := ""
			if ok && rec.LocalPath == dest {
				sha = rec.SHA256
			}
			if err := m.store.UpsertInstalledModel(ctx, store.InstalledModelRecord{
				ModelID:   item.ID,
				Slot:      item.Slot,
				Version:   item.Version,
				LocalPath: dest,
				SHA256:    sha,
				Status:    "ready",
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) ListModels(ctx context.Context) (protocol.ModelsResponse, error) {
	// Hold dirMu.RLock and snapshot in-memory progress BEFORE querying SQLite so read order
	// reverses runDownloadTask's write order (DB first, then Active=false) for linearizable views.
	m.dirMu.RLock()
	defer m.dirMu.RUnlock()

	progressMap, deletingIDs := m.downloads.SnapshotKindState(KindModel, time.Now())

	modelsDir, err := m.GetModelsDir(ctx)
	if err != nil {
		return protocol.ModelsResponse{}, err
	}
	installedRows, err := m.store.ListInstalledModels(ctx)
	if err != nil {
		return protocol.ModelsResponse{}, err
	}
	installedMap := make(map[string]store.InstalledModelRecord, len(installedRows))
	for _, r := range installedRows {
		installedMap[r.ModelID] = r
	}

	items := make([]protocol.ModelView, 0, len(m.modelCatalog))
	catalogTTSDirs := make(map[string]struct{})
	seenIDs := make(map[string]struct{}, len(m.modelCatalog))
	for _, cat := range m.modelCatalog {
		dest, joinErr := safeJoin(modelsDir, cat.RelPath)
		if joinErr != nil {
			m.logger.Warn("skipping catalog model with invalid relPath", "id", cat.ID, "error", joinErr)
			continue
		}
		seenIDs[cat.ID] = struct{}{}
		if cat.Slot == "tts" {
			catalogTTSDirs[strings.ToLower(filepath.Clean(filepath.Dir(dest)))] = struct{}{}
		}
		progress := progressMap[cat.ID]
		var speakers []string
		if len(cat.Speakers) > 0 {
			speakers = append([]string(nil), cat.Speakers...)
		}
		view := protocol.ModelView{
			ID:            cat.ID,
			Slot:          cat.Slot,
			Name:          cat.Name,
			Version:       cat.Version,
			Description:   cat.Description,
			SizeHintMB:    cat.SizeHintMB,
			HardwareTag:   cat.HardwareTag,
			ContextWindow: cat.ContextWindow,
			MaxTokens:     cat.MaxTokens,
			MinVRAMGB:     cat.MinVRAMGB,
			Recommended:   cat.Recommended,
			ModelType:     cat.ModelType,
			Speakers:      speakers,
			Status:        "not_installed",
			LocalPath:     dest,
			Download:      progress,
		}

		rec, hasRec := installedMap[cat.ID]
		samePath := hasRec && rec.LocalPath == dest
		if deletingIDs[cat.ID] {
			view.Status = "not_installed"
		} else if progress.Active {
			view.Status = "downloading"
		} else if samePath && rec.Status == "corrupted" {
			view.Status = "corrupted"
		} else if _, complete := modelFilesComplete(modelsDir, cat); complete {
			view.Status = "ready"
			if samePath {
				view.SHA256 = rec.SHA256
			}
		} else if dlBytes, totBytes, hasResume := inspectModelResumable(modelsDir, cat, dest); hasResume {
			pct := int((dlBytes * 100) / totBytes)
			if pct > 99 {
				pct = 99
			}
			view.Download.Phase = "resumable"
			view.Download.BytesDownloaded = dlBytes
			view.Download.TotalBytes = totBytes
			view.Download.Percent = pct
			view.Download.BytesPerSec = 0
		}
		items = append(items, view)
	}

	items = append(items, m.scanLocalTTSModels(modelsDir, catalogTTSDirs, seenIDs)...)

	return protocol.ModelsResponse{
		ModelsDir: modelsDir,
		Items:     items,
	}, nil
}

// FindReadyModelForSlot implements sensory.LocalModelChecker.
func (m *Manager) FindReadyModelForSlot(ctx context.Context, slot, preferredModelID string) (string, bool, error) {
	resp, err := m.ListModels(ctx)
	if err != nil {
		return "", false, err
	}
	var customVoiceFallback string
	var fallbackPath string
	for _, item := range resp.Items {
		if item.Slot != slot || item.Status != "ready" {
			continue
		}
		if preferredModelID != "" && item.ID == preferredModelID {
			return item.LocalPath, true, nil
		}
		if customVoiceFallback == "" && item.ModelType == "custom_voice" {
			customVoiceFallback = item.LocalPath
		}
		if fallbackPath == "" {
			fallbackPath = item.LocalPath
		}
	}
	if customVoiceFallback != "" {
		return customVoiceFallback, true, nil
	}
	if fallbackPath != "" {
		return fallbackPath, true, nil
	}
	return "", false, nil
}

// FindModelByID looks up a single catalog model and its current installation status/path.
func (m *Manager) FindModelByID(ctx context.Context, modelID string) (protocol.ModelView, bool, error) {
	resp, err := m.ListModels(ctx)
	if err != nil {
		return protocol.ModelView{}, false, err
	}
	for _, item := range resp.Items {
		if item.ID == modelID {
			return item, true, nil
		}
	}
	return protocol.ModelView{}, false, nil
}

func (m *Manager) ListRuntimeItems() protocol.RuntimeListResponse {
	rtDir := m.RuntimeDir()
	items := make([]protocol.RuntimeItemView, 0, len(m.runtimeCatalog))
	for _, cat := range m.runtimeCatalog {
		verifyPath, joinErr := safeJoin(rtDir, cat.VerifyRelBin)
		if joinErr != nil {
			m.logger.Warn("skipping runtime catalog item with invalid verify path", "id", cat.ID, "error", joinErr)
			continue
		}
		progress := m.snapshotProgress(KindRuntime, cat.ID)
		status := "not_installed"
		if progress.Active {
			status = "downloading"
		} else if info, err := os.Stat(verifyPath); err == nil && !info.IsDir() {
			status = "ready"
		}
		items = append(items, protocol.RuntimeItemView{
			ID:          cat.ID,
			Name:        cat.Name,
			Version:     cat.Version,
			Description: cat.Description,
			SizeHintMB:  cat.SizeHintMB,
			Status:      status,
			LocalPath:   verifyPath,
			Download:    progress,
		})
	}
	return protocol.RuntimeListResponse{
		RuntimeDir: rtDir,
		Items:      items,
		Bootstrap:  m.BootstrapStatus(),
	}
}
