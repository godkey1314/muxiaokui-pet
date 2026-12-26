package petassets

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

type validatedItemCommit struct {
	rec    itemRecord
	frames []validatedFrame
}

type validatedAnimCommit struct {
	rec    animationRecord
	frames []validatedFrame
}

// importedCharacterPlan is the validated, normalized result of planning a bundle pet-assets import.
// Both ImportCharacterAssetsFromDir (full replace) and MergeCharacterAssetsFromDir (incremental upsert)
// share this planning stage so validation and normalization stay identical.
type importedCharacterPlan struct {
	items      []validatedItemCommit
	animations []validatedAnimCommit
	customCats []protocol.PetItemCategorySpec
	rules      *ruleBundlePayload
}

func planImportedCharacterAssets(srcDir string, preserveBuiltinFlag bool) (*importedCharacterPlan, error) {
	srcReal, err := filepath.EvalSymlinks(srcDir)
	if err != nil {
		return nil, fmt.Errorf("%w: 角色素材来源目录无效", ErrInvalidAsset)
	}

	var parsedCat catalogFile
	catPath, err := safeJoin(srcDir, catalogFileName)
	if err == nil {
		info, sErr := os.Lstat(catPath)
		if sErr == nil {
			if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("%w: catalog.json 类型非法", ErrInvalidAsset)
			}
			if info.Size() > maxCatalogBytes {
				return nil, fmt.Errorf("%w: catalog.json 超出体积上限", ErrAssetTooLarge)
			}
			raw, rErr := os.ReadFile(catPath)
			if rErr != nil {
				return nil, fmt.Errorf("read bundle catalog.json: %w", rErr)
			}
			if uErr := json.Unmarshal(raw, &parsedCat); uErr != nil {
				return nil, fmt.Errorf("%w: catalog.json 格式无效", ErrInvalidAsset)
			}
		} else if !errors.Is(sErr, os.ErrNotExist) {
			return nil, fmt.Errorf("stat bundle catalog.json: %w", sErr)
		}
	}
	if len(parsedCat.Items) > maxCatalogItems {
		return nil, fmt.Errorf("%w: 物品数量超出上限（最多 %d 个）", ErrInvalidParam, maxCatalogItems)
	}
	if len(parsedCat.Animations) > maxCatalogAnimations {
		return nil, fmt.Errorf("%w: 演出数量超出上限（最多 %d 组）", ErrInvalidParam, maxCatalogAnimations)
	}

	var itemCommits []validatedItemCommit
	seenItems := map[string]struct{}{}
	now := time.Now().UTC()

	for _, rec := range parsedCat.Items {
		if !isValidAssetID(rec.ID) {
			continue
		}
		low := strings.ToLower(rec.ID)
		if _, dup := seenItems[low]; dup {
			continue
		}
		var uploads []UploadedFrame
		for _, f := range rec.Frames {
			fp, jErr := safeJoin(filepath.Join(srcDir, itemsDirName, rec.ID), f.Filename)
			if jErr != nil {
				return nil, fmt.Errorf("%w: 物品帧路径非法 %q", ErrInvalidAsset, f.Filename)
			}
			rf, eErr := filepath.EvalSymlinks(fp)
			if eErr != nil || !isSubpath(srcReal, rf) {
				return nil, fmt.Errorf("%w: 物品帧文件缺失或越界 %q", ErrInvalidAsset, f.Filename)
			}
			raw, rdErr := os.ReadFile(rf)
			if rdErr != nil {
				return nil, fmt.Errorf("read item frame %s: %w", f.Filename, rdErr)
			}
			uploads = append(uploads, UploadedFrame{OrigFilename: f.Filename, Data: raw})
		}
		if len(uploads) == 0 {
			continue
		}
		validated, totalBytes, vErr := validateUploadedFrames(uploads, MaxItemFrames, MaxItemFrameBytes, MaxItemTotalBytes, "物品", false)
		if vErr != nil {
			return nil, vErr
		}
		catName := strings.TrimSpace(rec.Category)
		if !isValidItemCategory(catName) {
			catName = "toy"
		}
		zone := strings.TrimSpace(rec.PreferredZone)
		if !isValidDropZone(zone) {
			zone = defaultPreferredZoneForCategory(catName)
		}
		fps := rec.FPS
		if fps < minFPS || fps > maxFPS {
			if len(validated) > 1 {
				fps = defaultFPS
			} else {
				fps = 1.0
			}
		}
		var eq *protocol.PetItemEquippable
		if rec.Equippable != nil {
			if normEq, eqErr := validateAndNormalizeEquippable(*rec.Equippable); eqErr == nil {
				eq = &normEq
			}
		}
		cp := rec
		cp.Name = strings.TrimSpace(rec.Name)
		if cp.Name == "" {
			cp.Name = rec.ID
		}
		if utf8.RuneCountInString(cp.Name) > maxNameRunes {
			return nil, fmt.Errorf("%w: 物品 %q 名称超出 %d 字符上限", ErrInvalidParam, rec.ID, maxNameRunes)
		}
		cp.Description = strings.TrimSpace(rec.Description)
		if utf8.RuneCountInString(cp.Description) > maxDescriptionRunes {
			return nil, fmt.Errorf("%w: 物品 %q 简介超出 %d 字符上限", ErrInvalidParam, rec.ID, maxDescriptionRunes)
		}
		if cp.InventoryOrder < minInventoryOrder || cp.InventoryOrder > maxInventoryOrder {
			cp.InventoryOrder = 0
		}
		cp.Category = catName
		cp.PreferredZone = zone
		cp.FPS = round2(fps)
		cp.Equippable = eq
		if !preserveBuiltinFlag {
			cp.Builtin = false
		}
		cp.VersionTag = newVersionTag(now, totalBytes)
		cp.UpdatedAt = now.Format(time.RFC3339Nano)
		seenItems[low] = struct{}{}
		itemCommits = append(itemCommits, validatedItemCommit{rec: cp, frames: validated})
	}

	var animCommits []validatedAnimCommit
	seenAnims := map[string]struct{}{}
	for _, rec := range parsedCat.Animations {
		if !isValidAssetID(rec.ID) {
			continue
		}
		low := strings.ToLower(rec.ID)
		if _, dup := seenAnims[low]; dup {
			continue
		}
		cp, validated, ok, prepErr := prepareImportedAnimation(rec, srcDir, srcReal, preserveBuiltinFlag, now)
		if prepErr != nil {
			return nil, prepErr
		}
		if !ok {
			continue
		}
		seenAnims[low] = struct{}{}
		animCommits = append(animCommits, validatedAnimCommit{rec: cp, frames: validated})
	}

	// Validate optional rules.json / default-rules.json before touching target disk state.
	var importedRules *ruleBundlePayload
	for _, candidate := range []string{"rules.json", defaultRulesFileName} {
		rp, jErr := safeJoin(srcDir, candidate)
		if jErr != nil {
			continue
		}
		info, sErr := os.Lstat(rp)
		if sErr != nil {
			if errors.Is(sErr, os.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("stat bundle %s: %w", candidate, sErr)
		}
		if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: 规则文件 %s 类型非法", ErrInvalidRule, candidate)
		}
		if info.Size() > maxDefaultRulesBytes {
			return nil, fmt.Errorf("%w: 规则文件 %s 超出体积上限", ErrAssetTooLarge, candidate)
		}
		if info.Size() <= 0 {
			return nil, fmt.Errorf("%w: 规则文件 %s 内容为空", ErrInvalidRule, candidate)
		}
		raw, rErr := os.ReadFile(rp)
		if rErr != nil {
			return nil, fmt.Errorf("read bundle %s: %w", candidate, rErr)
		}
		parsed, pErr := parseRuleBundlePayload(raw)
		if pErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidRule, pErr)
		}
		normVars, normRules, valErr := validateAndNormalizeRuleBundle(
			parsed.StateVars,
			parsed.Rules,
		)
		if valErr != nil {
			return nil, valErr
		}
		importedRules = &ruleBundlePayload{
			StateVars: normVars,
			Rules:     normRules,
		}
		break
	}

	importedCustomCats, catValErr := validateAndNormalizeCustomItemCategories(parsedCat.ItemCategories)
	if catValErr != nil {
		return nil, catValErr
	}
	declaredCatSet := map[string]struct{}{
		"headwear": {},
		"food":     {},
		"toy":      {},
	}
	for _, c := range importedCustomCats {
		declaredCatSet[c.ID] = struct{}{}
	}
	for _, ic := range itemCommits {
		catID := ic.rec.Category
		if _, ok := declaredCatSet[catID]; !ok {
			if len(importedCustomCats) >= maxCustomCategories {
				return nil, fmt.Errorf("%w: 导入物品使用的自定义分类总数超出上限（最多 %d 个）", ErrInvalidParam, maxCustomCategories)
			}
			label := catID
			if catID == "custom" {
				label = "更多"
			}
			importedCustomCats = append(importedCustomCats, protocol.PetItemCategorySpec{
				ID:      catID,
				Label:   label,
				Icon:    "✨",
				Builtin: false,
			})
			declaredCatSet[catID] = struct{}{}
		}
	}

	return &importedCharacterPlan{
		items:      itemCommits,
		animations: animCommits,
		customCats: importedCustomCats,
		rules:      importedRules,
	}, nil
}
