package petassets

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

// MergeCharacterAssetsFromDir incrementally upserts the BundleSelection entries from an extracted
// bundle pet-assets directory into this character scope. Unselected entries and local-only entries
// are preserved untouched; nothing is deleted. Returns the IDs that were actually applied.
func (m *Manager) MergeCharacterAssetsFromDir(
	ctx context.Context,
	srcDir string,
	sel protocol.BundleSelection,
	preserveBuiltinFlag bool,
) (protocol.BundleAppliedSummary, error) {
	if err := ctx.Err(); err != nil {
		return protocol.BundleAppliedSummary{}, err
	}
	plan, err := planImportedCharacterAssets(srcDir, preserveBuiltinFlag)
	if err != nil {
		return protocol.BundleAppliedSummary{}, err
	}

	itemSel := lowerStringSet(sel.Items)
	animSel := lowerStringSet(sel.Animations)
	catSel := lowerStringSet(sel.ItemCategories)
	needItemsDir := false
	for _, ic := range plan.items {
		if itemSel[strings.ToLower(ic.rec.ID)] {
			needItemsDir = true
			break
		}
	}
	needAnimsDir := false
	for _, ac := range plan.animations {
		if animSel[strings.ToLower(ac.rec.ID)] {
			needAnimsDir = true
			break
		}
	}
	needCatalog := needItemsDir || needAnimsDir || len(catSel) > 0
	var summary protocol.BundleAppliedSummary

	m.mu.Lock()
	if err := os.MkdirAll(m.rootDir, 0o755); err != nil {
		m.mu.Unlock()
		return protocol.BundleAppliedSummary{}, fmt.Errorf("ensure pet assets dir: %w", err)
	}
	stageDir, err := m.createStagingDirLocked("bundle-merge-")
	if err != nil {
		m.mu.Unlock()
		return protocol.BundleAppliedSummary{}, err
	}
	preserveStage := false
	defer func() {
		if preserveStage {
			fsutil.PreserveStageDir(stageDir, false)
			return
		}
		_ = os.RemoveAll(stageDir)
	}()

	curCat, catErr := m.loadCatalogLocked()
	if catErr != nil {
		m.mu.Unlock()
		return protocol.BundleAppliedSummary{}, catErr
	}
	finalCat := catalogFile{
		Version:        2,
		ItemCategories: append([]protocol.PetItemCategorySpec(nil), curCat.ItemCategories...),
		Items:          append([]itemRecord(nil), curCat.Items...),
		Animations:     append([]animationRecord(nil), curCat.Animations...),
	}

	stagedItemsRoot := filepath.Join(stageDir, itemsDirName)
	stagedAnimsRoot := filepath.Join(stageDir, animationsDirName)
	if needItemsDir {
		if err := os.MkdirAll(stagedItemsRoot, 0o755); err != nil {
			m.mu.Unlock()
			return protocol.BundleAppliedSummary{}, err
		}
		if err := copyDirTree(filepath.Join(m.rootDir, itemsDirName), stagedItemsRoot); err != nil {
			m.mu.Unlock()
			return protocol.BundleAppliedSummary{}, fmt.Errorf("stage existing items dir: %w", err)
		}
	}
	if needAnimsDir {
		if err := os.MkdirAll(stagedAnimsRoot, 0o755); err != nil {
			m.mu.Unlock()
			return protocol.BundleAppliedSummary{}, err
		}
		if err := copyDirTree(filepath.Join(m.rootDir, animationsDirName), stagedAnimsRoot); err != nil {
			m.mu.Unlock()
			return protocol.BundleAppliedSummary{}, fmt.Errorf("stage existing animations dir: %w", err)
		}
	}

	neededCats := map[string]struct{}{}
	for _, ic := range plan.items {
		if !itemSel[strings.ToLower(ic.rec.ID)] {
			continue
		}
		dstDir, jErr := safeJoin(stagedItemsRoot, ic.rec.ID)
		if jErr != nil {
			m.mu.Unlock()
			return protocol.BundleAppliedSummary{}, fmt.Errorf("%w: 物品 %q 目录非法", ErrInvalidAsset, ic.rec.ID)
		}
		_ = os.RemoveAll(dstDir)
		frameRecs, wErr := writeStagedFrames(dstDir, ic.frames)
		if wErr != nil {
			m.mu.Unlock()
			return protocol.BundleAppliedSummary{}, wErr
		}
		ic.rec.Frames = frameRecs
		finalCat.Items = upsertItemRecord(finalCat.Items, ic.rec)
		neededCats[strings.ToLower(ic.rec.Category)] = struct{}{}
		summary.Items = append(summary.Items, ic.rec.ID)
	}
	for _, ac := range plan.animations {
		if !animSel[strings.ToLower(ac.rec.ID)] {
			continue
		}
		if isLive2DPerformanceKind(ac.rec.Kind) {
			ac.rec.Frames = []assetFrameRecord{}
		} else {
			dstDir, jErr := safeJoin(stagedAnimsRoot, ac.rec.ID)
			if jErr != nil {
				m.mu.Unlock()
				return protocol.BundleAppliedSummary{}, fmt.Errorf("%w: 演出 %q 目录非法", ErrInvalidAsset, ac.rec.ID)
			}
			_ = os.RemoveAll(dstDir)
			frameRecs, wErr := writeStagedFrames(dstDir, ac.frames)
			if wErr != nil {
				m.mu.Unlock()
				return protocol.BundleAppliedSummary{}, wErr
			}
			ac.rec.Frames = frameRecs
		}
		finalCat.Animations = upsertAnimRecord(finalCat.Animations, ac.rec)
		summary.Animations = append(summary.Animations, ac.rec.ID)
	}
	for _, c := range plan.customCats {
		_, needed := neededCats[strings.ToLower(c.ID)]
		if !catSel[strings.ToLower(c.ID)] && !needed {
			continue
		}
		finalCat.ItemCategories = upsertCategory(finalCat.ItemCategories, c)
		summary.ItemCategories = append(summary.ItemCategories, c.ID)
	}

	// Swap items/ and animations/ directories with reverse-order rollback on any commit failure.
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
	if needItemsDir {
		if err := swapSubdir(itemsDirName, stagedItemsRoot); err != nil {
			m.mu.Unlock()
			return protocol.BundleAppliedSummary{}, fmt.Errorf("commit merged items dir: %w", err)
		}
	}
	if needAnimsDir {
		if err := swapSubdir(animationsDirName, stagedAnimsRoot); err != nil {
			rbErr := rollbackSwaps()
			m.mu.Unlock()
			if rbErr != nil {
				return protocol.BundleAppliedSummary{}, fmt.Errorf("commit merged animations dir (%w) and rollback failed (%v); backup preserved", err, rbErr)
			}
			return protocol.BundleAppliedSummary{}, fmt.Errorf("commit merged animations dir: %w", err)
		}
	}
	if needCatalog {
		if err := m.writeCatalogAtomicLocked(finalCat); err != nil {
			rbErr := rollbackSwaps()
			m.mu.Unlock()
			if rbErr != nil {
				return protocol.BundleAppliedSummary{}, fmt.Errorf("persist merged catalog (%w) and rollback failed (%v); backup preserved", err, rbErr)
			}
			return protocol.BundleAppliedSummary{}, err
		}
	}
	m.mu.Unlock()

	if (len(sel.Rules) > 0 || len(sel.StateVars) > 0) && plan.rules != nil {
		appliedRules, appliedVars, mErr := m.mergeImportedRules(ctx, plan.rules, sel)
		if mErr != nil {
			return summary, mErr
		}
		summary.Rules = appliedRules
		summary.StateVars = appliedVars
	}
	return summary, nil
}

func lowerStringSet(ids []string) map[string]bool {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		trimmed := strings.ToLower(strings.TrimSpace(id))
		if trimmed != "" {
			out[trimmed] = true
		}
	}
	return out
}

func upsertItemRecord(list []itemRecord, rec itemRecord) []itemRecord {
	for i := range list {
		if list[i].ID == rec.ID {
			list[i] = rec
			return list
		}
	}
	return append(list, rec)
}

func upsertAnimRecord(list []animationRecord, rec animationRecord) []animationRecord {
	for i := range list {
		if list[i].ID == rec.ID {
			list[i] = rec
			return list
		}
	}
	return append(list, rec)
}

func upsertCategory(list []protocol.PetItemCategorySpec, cat protocol.PetItemCategorySpec) []protocol.PetItemCategorySpec {
	for i := range list {
		if list[i].ID == cat.ID {
			list[i] = cat
			return list
		}
	}
	return append(list, cat)
}

// copyDirTree copies regular files and subdirectories from srcDir into dstDir (which must exist).
// A missing srcDir is treated as empty; symlinks are skipped.
func copyDirTree(srcDir, dstDir string) error {
	info, err := os.Lstat(srcDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	return filepath.WalkDir(srcDir, func(p string, d os.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, rErr := filepath.Rel(srcDir, p)
		if rErr != nil {
			return rErr
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, oErr := os.Open(p)
		if oErr != nil {
			return oErr
		}
		defer in.Close()
		out, cErr := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if cErr != nil {
			return cErr
		}
		_, cpErr := io.Copy(out, in)
		clErr := out.Close()
		if cpErr != nil {
			return cpErr
		}
		return clErr
	})
}
