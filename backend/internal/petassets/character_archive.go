package petassets

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

// ExportCharacterAssetsToZip writes this character scope's catalog, item/animation frames, and effective
// interaction rules (rules.json) into zw under zipPrefix (e.g. "live2d/pet-assets").
func (m *Manager) ExportCharacterAssetsToZip(ctx context.Context, zw *zip.Writer, zipPrefix string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cleanPrefix := strings.Trim(strings.ReplaceAll(strings.TrimSpace(zipPrefix), "\\", "/"), "/")
	joinZip := func(rel string) string {
		if cleanPrefix == "" {
			return rel
		}
		return cleanPrefix + "/" + rel
	}

	m.mu.RLock()
	cat, catErr := m.loadCatalogLocked()
	rootDir := m.rootDir
	m.mu.RUnlock()
	if catErr != nil {
		return catErr
	}

	rulesResp, rulesErr := m.ListRules(ctx)
	if rulesErr != nil {
		return rulesErr
	}

	writeBytes := func(zipName string, raw []byte) error {
		hdr := &zip.FileHeader{
			Name:   zipName,
			Method: zip.Deflate,
		}
		dst, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = dst.Write(raw)
		return err
	}

	// Copy only valid item/animation records whose files exist on disk; builtin preservation is decided on import.
	exportCat := catalogFile{
		Version:        2,
		ItemCategories: append([]protocol.PetItemCategorySpec(nil), cat.ItemCategories...),
		Items:          make([]itemRecord, 0, len(cat.Items)),
		Animations:     make([]animationRecord, 0, len(cat.Animations)),
	}
	type frameCopy struct {
		zipName  string
		realPath string
	}
	var frameCopies []frameCopy

	realRoot, _ := filepath.EvalSymlinks(rootDir)

	for _, rec := range cat.Items {
		if !isValidAssetID(rec.ID) {
			continue
		}
		var validFrames []assetFrameRecord
		for _, f := range rec.Frames {
			p, jErr := safeJoin(filepath.Join(rootDir, itemsDirName, rec.ID), f.Filename)
			if jErr != nil {
				continue
			}
			realF, eErr := filepath.EvalSymlinks(p)
			if eErr != nil || realRoot == "" || !isSubpath(realRoot, realF) {
				continue
			}
			if info, sErr := os.Stat(realF); sErr != nil || info.IsDir() || info.Size() <= 0 {
				continue
			}
			validFrames = append(validFrames, f)
			frameCopies = append(frameCopies, frameCopy{
				zipName:  joinZip(itemsDirName + "/" + rec.ID + "/" + f.Filename),
				realPath: realF,
			})
		}
		if len(validFrames) == 0 {
			continue
		}
		cp := rec
		cp.Frames = validFrames
		exportCat.Items = append(exportCat.Items, cp)
	}

	for _, rec := range cat.Animations {
		if !isValidAssetID(rec.ID) {
			continue
		}
		if isLive2DPerformanceKind(rec.Kind) {
			cp := rec
			cp.Frames = []assetFrameRecord{}
			exportCat.Animations = append(exportCat.Animations, cp)
			continue
		}
		var validFrames []assetFrameRecord
		for _, f := range rec.Frames {
			p, jErr := safeJoin(filepath.Join(rootDir, animationsDirName, rec.ID), f.Filename)
			if jErr != nil {
				continue
			}
			realF, eErr := filepath.EvalSymlinks(p)
			if eErr != nil || realRoot == "" || !isSubpath(realRoot, realF) {
				continue
			}
			if info, sErr := os.Stat(realF); sErr != nil || info.IsDir() || info.Size() <= 0 {
				continue
			}
			validFrames = append(validFrames, f)
			frameCopies = append(frameCopies, frameCopy{
				zipName:  joinZip(animationsDirName + "/" + rec.ID + "/" + f.Filename),
				realPath: realF,
			})
		}
		if len(validFrames) == 0 {
			continue
		}
		cp := rec
		cp.Frames = validFrames
		exportCat.Animations = append(exportCat.Animations, cp)
	}

	catBytes, err := json.MarshalIndent(exportCat, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal pet assets catalog for export: %w", err)
	}
	if err := writeBytes(joinZip(catalogFileName), append(catBytes, '\n')); err != nil {
		return err
	}

	rulesPayload := ruleBundlePayload{
		StateVars: rulesResp.StateVars,
		Rules:     rulesResp.Rules,
	}
	rulesBytes, err := json.MarshalIndent(rulesPayload, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal pet rules for export: %w", err)
	}
	if err := writeBytes(joinZip("rules.json"), append(rulesBytes, '\n')); err != nil {
		return err
	}

	for _, fc := range frameCopies {
		if err := ctx.Err(); err != nil {
			return err
		}
		f, oErr := os.Open(fc.realPath)
		if oErr != nil {
			return oErr
		}
		info, sErr := f.Stat()
		if sErr != nil || info.IsDir() {
			_ = f.Close()
			continue
		}
		hdr, hErr := zip.FileInfoHeader(info)
		if hErr != nil {
			_ = f.Close()
			return hErr
		}
		hdr.Name = fc.zipName
		hdr.Method = zip.Store
		dst, cErr := zw.CreateHeader(hdr)
		if cErr != nil {
			_ = f.Close()
			return cErr
		}
		_, cpErr := io.Copy(dst, f)
		_ = f.Close()
		if cpErr != nil {
			return cpErr
		}
	}
	return nil
}

// ImportCharacterAssetsFromDir validates and replaces this character scope's items, animations, and rules
// from an extracted bundle pet-assets directory. Existing invalid entries are rejected before commit.
func (m *Manager) ImportCharacterAssetsFromDir(ctx context.Context, srcDir string, preserveBuiltinFlag bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	plan, err := planImportedCharacterAssets(srcDir, preserveBuiltinFlag)
	if err != nil {
		return err
	}
	itemCommits := plan.items
	animCommits := plan.animations
	importedCustomCats := plan.customCats
	importedRules := plan.rules
	m.mu.Lock()
	if err := os.MkdirAll(m.rootDir, 0o755); err != nil {
		m.mu.Unlock()
		return fmt.Errorf("ensure pet assets dir: %w", err)
	}
	stageDir, err := m.createStagingDirLocked("bundle-assets-")
	if err != nil {
		m.mu.Unlock()
		return err
	}
	preserveStage := false
	defer func() {
		if preserveStage {
			fsutil.PreserveStageDir(stageDir, false)
			return
		}
		_ = os.RemoveAll(stageDir)
	}()

	stagedItemsRoot := filepath.Join(stageDir, itemsDirName)
	stagedAnimsRoot := filepath.Join(stageDir, animationsDirName)
	if err := os.MkdirAll(stagedItemsRoot, 0o755); err != nil {
		m.mu.Unlock()
		return err
	}
	if err := os.MkdirAll(stagedAnimsRoot, 0o755); err != nil {
		m.mu.Unlock()
		return err
	}

	finalCat := catalogFile{
		Version:        2,
		ItemCategories: importedCustomCats,
		Items:          make([]itemRecord, 0, len(itemCommits)),
		Animations:     make([]animationRecord, 0, len(animCommits)),
	}
	for _, ic := range itemCommits {
		frameRecs, wErr := writeStagedFrames(filepath.Join(stagedItemsRoot, ic.rec.ID), ic.frames)
		if wErr != nil {
			m.mu.Unlock()
			return wErr
		}
		ic.rec.Frames = frameRecs
		finalCat.Items = append(finalCat.Items, ic.rec)
	}
	for _, ac := range animCommits {
		if isLive2DPerformanceKind(ac.rec.Kind) {
			ac.rec.Frames = []assetFrameRecord{}
			finalCat.Animations = append(finalCat.Animations, ac.rec)
			continue
		}
		frameRecs, wErr := writeStagedFrames(filepath.Join(stagedAnimsRoot, ac.rec.ID), ac.frames)
		if wErr != nil {
			m.mu.Unlock()
			return wErr
		}
		ac.rec.Frames = frameRecs
		finalCat.Animations = append(finalCat.Animations, ac.rec)
	}

	// Swap items/ and animations/ directories with reverse-order rollback on any commit failure.
	// Never let defer os.RemoveAll(stageDir) delete a backup directory if rollback fails.
	stageRoot := filepath.Dir(stageDir)
	preserveOrKeepStage := func(backupPath, label string) {
		if _, movedOut := fsutil.PreserveBackupDir(stageRoot, backupPath, label, false); !movedOut {
			preserveStage = true
		}
	}
	type swappedDir struct {
		name   string
		dst    string
		backup string
		hadOld bool
	}
	var swapped []swappedDir
	rollbackSwaps := func() error {
		var rbErrs []error
		for i := len(swapped) - 1; i >= 0; i-- {
			sw := swapped[i]
			if rmErr := os.RemoveAll(sw.dst); rmErr != nil {
				if _, statErr := os.Lstat(sw.dst); statErr == nil {
					if mvErr := fsutil.RenameWithRetry(sw.dst, filepath.Join(stageDir, "discard-"+sw.name+"-"+randomHex(4))); mvErr != nil {
						rbErrs = append(rbErrs, fmt.Errorf("remove uncommitted %s: %w (move aside: %v)", sw.name, rmErr, mvErr))
						if sw.hadOld {
							preserveOrKeepStage(sw.backup, "backup-"+sw.name)
							rbErrs = append(rbErrs, fmt.Errorf("restore %s blocked by uncommitted dir; backup preserved", sw.name))
						}
						continue
					}
				}
			}
			if sw.hadOld {
				if rbErr := fsutil.RenameWithRetry(sw.backup, sw.dst); rbErr != nil {
					preserveOrKeepStage(sw.backup, "backup-"+sw.name)
					rbErrs = append(rbErrs, fmt.Errorf("restore %s: %w", sw.name, rbErr))
				}
			}
		}
		return errors.Join(rbErrs...)
	}
	swapSubdir := func(name, stagedSrc string) error {
		dst := filepath.Join(m.rootDir, name)
		backup := filepath.Join(stageDir, "backup-"+name)
		hadOld := false
		if _, sErr := os.Lstat(dst); sErr == nil {
			if rErr := fsutil.RenameWithRetry(dst, backup); rErr != nil {
				return rErr
			}
			hadOld = true
		}
		if rErr := fsutil.RenameWithRetry(stagedSrc, dst); rErr != nil {
			if hadOld {
				if rbErr := fsutil.RenameWithRetry(backup, dst); rbErr != nil {
					preserveOrKeepStage(backup, "backup-"+name)
					return fmt.Errorf("%w (rollback failed: %v; backup preserved)", rErr, rbErr)
				}
			}
			return rErr
		}
		swapped = append(swapped, swappedDir{name: name, dst: dst, backup: backup, hadOld: hadOld})
		return nil
	}
	if err := swapSubdir(itemsDirName, stagedItemsRoot); err != nil {
		m.mu.Unlock()
		return fmt.Errorf("commit imported items dir: %w", err)
	}
	if err := swapSubdir(animationsDirName, stagedAnimsRoot); err != nil {
		rbErr := rollbackSwaps()
		m.mu.Unlock()
		if rbErr != nil {
			return fmt.Errorf("commit imported animations dir (%w) and rollback failed (%v); backup preserved", err, rbErr)
		}
		return fmt.Errorf("commit imported animations dir: %w", err)
	}
	if err := m.writeCatalogAtomicLocked(finalCat); err != nil {
		rbErr := rollbackSwaps()
		m.mu.Unlock()
		if rbErr != nil {
			return fmt.Errorf("persist imported catalog (%w) and rollback failed (%v); backup preserved", err, rbErr)
		}
		return err
	}

	if importedRules != nil {
		rawRules, mErr := json.MarshalIndent(importedRules, "", "  ")
		if mErr == nil {
			_ = os.WriteFile(filepath.Join(m.rootDir, defaultRulesFileName), append(rawRules, '\n'), 0o644)
		}
	}
	m.mu.Unlock()

	if importedRules != nil {
		if _, err := m.SaveRules(ctx, protocol.UpdatePetRulesRequest{
			StateVars: importedRules.StateVars,
			Rules:     importedRules.Rules,
		}); err != nil && !errors.Is(err, ErrRulesStoreUnavailable) {
			return err
		}
	}
	return nil
}
