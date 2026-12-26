package petassets

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

func (m *Manager) ListItems(ctx context.Context) (protocol.PetItemListResponse, error) {
	if err := ctx.Err(); err != nil {
		return protocol.PetItemListResponse{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	cat, err := m.loadCatalogLocked()
	if err != nil {
		return protocol.PetItemListResponse{}, err
	}
	items := make([]protocol.PetItemView, 0, len(cat.Items))
	for _, rec := range cat.Items {
		if !isValidAssetID(rec.ID) {
			continue
		}
		items = append(items, m.buildItemView(rec))
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].InventoryOrder != items[j].InventoryOrder {
			return items[i].InventoryOrder < items[j].InventoryOrder
		}
		if items[i].Builtin != items[j].Builtin {
			return items[i].Builtin
		}
		return items[i].ID < items[j].ID
	})
	return protocol.PetItemListResponse{
		PetAssetsDir: m.rootDir,
		Categories:   resolveCatalogItemCategories(cat),
		Items:        items,
	}, nil
}

func (m *Manager) CreateItem(ctx context.Context, input CreateItemInput) (protocol.PetItemView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.PetItemView{}, err
	}
	if reqID := strings.TrimSpace(input.ID); reqID != "" {
		if err := m.ValidateAssetID(reqID); err != nil {
			return protocol.PetItemView{}, err
		}
	}
	category := strings.TrimSpace(input.Category)
	if category == "" {
		category = "toy"
	}
	if !isValidItemCategory(category) {
		return protocol.PetItemView{}, fmt.Errorf("%w: 不支持的物品分类 %q（仅支持 1~32 位小写字母、数字、短横线或下划线）", ErrInvalidParam, category)
	}
	preferredZone := strings.TrimSpace(input.PreferredZone)
	if preferredZone == "" {
		preferredZone = defaultPreferredZoneForCategory(category)
	}
	if !isValidDropZone(preferredZone) {
		return protocol.PetItemView{}, fmt.Errorf("%w: 不支持的目标交互区 %q（仅支持 head / mouth / body / any）", ErrInvalidParam, preferredZone)
	}
	inventoryOrder := 0
	if input.InventoryOrder != nil {
		if err := validateInventoryOrder(*input.InventoryOrder); err != nil {
			return protocol.PetItemView{}, err
		}
		inventoryOrder = *input.InventoryOrder
	}
	var equippable *protocol.PetItemEquippable
	if input.Equippable != nil {
		normEq, eqErr := validateAndNormalizeEquippable(*input.Equippable)
		if eqErr != nil {
			return protocol.PetItemView{}, eqErr
		}
		equippable = &normEq
	} else if category == "headwear" {
		defEq := protocol.PetItemEquippable{
			Slot:   "head",
			Anchor: DefaultItemAnchor(),
		}
		equippable = &defEq
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	draggable := true
	if input.Draggable != nil {
		draggable = *input.Draggable
	}

	validated, totalBytes, err := validateUploadedFrames(input.Frames, MaxItemFrames, MaxItemFrameBytes, MaxItemTotalBytes, "物品", false)
	if err != nil {
		return protocol.PetItemView{}, err
	}

	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = inferNameFromFilename(input.Frames[0].OrigFilename, "未命名物品")
	}
	if err := validateTextLengths(name, input.Description); err != nil {
		return protocol.PetItemView{}, err
	}

	fps := 1.0
	if len(validated) > 1 {
		fps = defaultFPS
	}
	if input.FPS != nil {
		if err := validateFPS(*input.FPS); err != nil {
			return protocol.PetItemView{}, err
		}
		fps = round2(*input.FPS)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.ensureRootStructureLocked(itemsDirName); err != nil {
		return protocol.PetItemView{}, err
	}
	cat, err := m.loadCatalogLocked()
	if err != nil {
		return protocol.PetItemView{}, err
	}
	if !isCategoryAllowedInCatalog(category, cat) {
		return protocol.PetItemView{}, fmt.Errorf("%w: 物品分类 %q 尚未在物品仓库分类列表中定义", ErrInvalidParam, category)
	}

	existingIDs := make(map[string]struct{}, len(cat.Items))
	for _, item := range cat.Items {
		existingIDs[strings.ToLower(item.ID)] = struct{}{}
	}
	itemRoot := filepath.Join(m.rootDir, itemsDirName)
	targetID, err := resolveNewAssetID(itemRoot, existingIDs, input.ID, name, defaultPrefixForItemCategory(category))
	if err != nil {
		return protocol.PetItemView{}, err
	}

	stageDir, err := m.createStagingDirLocked("item-")
	if err != nil {
		return protocol.PetItemView{}, err
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	stagedItemDir := filepath.Join(stageDir, targetID)
	frameRecords, err := writeStagedFrames(stagedItemDir, validated)
	if err != nil {
		return protocol.PetItemView{}, err
	}

	targetDir, err := safeJoin(itemRoot, targetID)
	if err != nil {
		return protocol.PetItemView{}, fmt.Errorf("%w: %w", ErrInvalidAssetID, err)
	}
	if _, statErr := os.Lstat(targetDir); statErr == nil {
		return protocol.PetItemView{}, fmt.Errorf("%w: %s", ErrAssetAlreadyExists, targetID)
	}
	if err := fsutil.RenameWithRetry(stagedItemDir, targetDir); err != nil {
		return protocol.PetItemView{}, fmt.Errorf("commit item dir: %w", err)
	}

	now := time.Now().UTC()
	rec := itemRecord{
		ID:             targetID,
		Name:           name,
		Description:    strings.TrimSpace(input.Description),
		Builtin:        false,
		Enabled:        enabled,
		Category:       category,
		Draggable:      draggable,
		PreferredZone:  preferredZone,
		InventoryOrder: inventoryOrder,
		Equippable:     equippable,
		FPS:            fps,
		Frames:         frameRecords,
		VersionTag:     newVersionTag(now, totalBytes),
		UpdatedAt:      now.Format(time.RFC3339Nano),
	}
	cat.Items = append(cat.Items, rec)
	if err := m.writeCatalogAtomicLocked(cat); err != nil {
		_ = os.RemoveAll(targetDir)
		return protocol.PetItemView{}, err
	}
	return m.buildItemView(rec), nil
}

func (m *Manager) UpdateItem(ctx context.Context, id string, req protocol.UpdatePetItemRequest) (protocol.PetItemView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.PetItemView{}, err
	}
	cleanID := strings.TrimSpace(id)
	if err := m.ValidateAssetID(cleanID); err != nil {
		return protocol.PetItemView{}, err
	}
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" || utf8.RuneCountInString(trimmed) > maxNameRunes {
			return protocol.PetItemView{}, fmt.Errorf("%w: 物品名称需为 1~%d 字符", ErrInvalidParam, maxNameRunes)
		}
	}
	if req.Description != nil {
		if utf8.RuneCountInString(strings.TrimSpace(*req.Description)) > maxDescriptionRunes {
			return protocol.PetItemView{}, fmt.Errorf("%w: 物品简介不能超过 %d 字符", ErrInvalidParam, maxDescriptionRunes)
		}
	}
	if req.Category != nil && !isValidItemCategory(strings.TrimSpace(*req.Category)) {
		return protocol.PetItemView{}, fmt.Errorf("%w: 不支持的物品分类 %q（仅支持 1~32 位小写字母、数字、短横线或下划线）", ErrInvalidParam, *req.Category)
	}
	if req.PreferredZone != nil && !isValidDropZone(strings.TrimSpace(*req.PreferredZone)) {
		return protocol.PetItemView{}, fmt.Errorf("%w: 不支持的目标交互区 %q（仅支持 head / mouth / body / any）", ErrInvalidParam, *req.PreferredZone)
	}
	if req.InventoryOrder != nil {
		if err := validateInventoryOrder(*req.InventoryOrder); err != nil {
			return protocol.PetItemView{}, err
		}
	}
	if req.FPS != nil {
		if err := validateFPS(*req.FPS); err != nil {
			return protocol.PetItemView{}, err
		}
	}
	var normEquippable *protocol.PetItemEquippable
	if req.Equippable != nil {
		eq, err := validateAndNormalizeEquippable(*req.Equippable)
		if err != nil {
			return protocol.PetItemView{}, err
		}
		normEquippable = &eq
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	cat, err := m.loadCatalogLocked()
	if err != nil {
		return protocol.PetItemView{}, err
	}
	if req.Category != nil && !isCategoryAllowedInCatalog(strings.TrimSpace(*req.Category), cat) {
		return protocol.PetItemView{}, fmt.Errorf("%w: 物品分类 %q 尚未在物品仓库分类列表中定义", ErrInvalidParam, *req.Category)
	}
	idx := findItemIndex(cat.Items, cleanID)
	if idx < 0 {
		return protocol.PetItemView{}, fmt.Errorf("%w: %s", ErrAssetNotFound, cleanID)
	}

	rec := cat.Items[idx]
	if req.Name != nil {
		rec.Name = strings.TrimSpace(*req.Name)
	}
	if req.Description != nil {
		rec.Description = strings.TrimSpace(*req.Description)
	}
	if req.Enabled != nil {
		rec.Enabled = *req.Enabled
	}
	if req.Category != nil {
		rec.Category = strings.TrimSpace(*req.Category)
	}
	if req.Draggable != nil {
		rec.Draggable = *req.Draggable
	}
	if req.PreferredZone != nil {
		rec.PreferredZone = strings.TrimSpace(*req.PreferredZone)
	}
	if req.InventoryOrder != nil {
		rec.InventoryOrder = *req.InventoryOrder
	}
	if req.ClearEquippable != nil && *req.ClearEquippable {
		rec.Equippable = nil
	} else if normEquippable != nil {
		rec.Equippable = normEquippable
	}
	if req.FPS != nil {
		rec.FPS = round2(*req.FPS)
	}
	rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	cat.Items[idx] = rec

	if err := m.writeCatalogAtomicLocked(cat); err != nil {
		return protocol.PetItemView{}, err
	}
	return m.buildItemView(rec), nil
}

func (m *Manager) ReplaceItemFrames(ctx context.Context, id string, frames []UploadedFrame) (protocol.PetItemView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.PetItemView{}, err
	}
	cleanID := strings.TrimSpace(id)
	if err := m.ValidateAssetID(cleanID); err != nil {
		return protocol.PetItemView{}, err
	}
	validated, totalBytes, err := validateUploadedFrames(frames, MaxItemFrames, MaxItemFrameBytes, MaxItemTotalBytes, "物品", false)
	if err != nil {
		return protocol.PetItemView{}, err
	}

	var oldTrashStageDir string
	m.mu.Lock()
	if err := m.ensureRootStructureLocked(itemsDirName); err != nil {
		m.mu.Unlock()
		return protocol.PetItemView{}, err
	}
	cat, err := m.loadCatalogLocked()
	if err != nil {
		m.mu.Unlock()
		return protocol.PetItemView{}, err
	}
	idx := findItemIndex(cat.Items, cleanID)
	if idx < 0 {
		m.mu.Unlock()
		return protocol.PetItemView{}, fmt.Errorf("%w: %s", ErrAssetNotFound, cleanID)
	}

	rec := cat.Items[idx]
	frameRecords, trashDir, rollback, swapErr := m.replaceAssetFramesLocked(itemsDirName, rec.ID, "item-replace-", validated)
	if swapErr != nil {
		m.mu.Unlock()
		return protocol.PetItemView{}, swapErr
	}
	oldTrashStageDir = trashDir

	now := time.Now().UTC()
	rec.Frames = frameRecords
	rec.VersionTag = newVersionTag(now, totalBytes)
	rec.UpdatedAt = now.Format(time.RFC3339Nano)
	cat.Items[idx] = rec

	if err := m.writeCatalogAtomicLocked(cat); err != nil {
		if rbErr := rollback(); rbErr != nil {
			m.mu.Unlock()
			return protocol.PetItemView{}, fmt.Errorf("persist catalog (%w) and rollback failed (%v); backup preserved", err, rbErr)
		}
		m.mu.Unlock()
		return protocol.PetItemView{}, err
	}
	m.mu.Unlock()

	if oldTrashStageDir != "" {
		_ = os.RemoveAll(oldTrashStageDir)
	}
	return m.buildItemView(rec), nil
}

func (m *Manager) DeleteItem(ctx context.Context, id string) (protocol.PetAssetDeleteResponse, error) {
	if err := ctx.Err(); err != nil {
		return protocol.PetAssetDeleteResponse{}, err
	}
	cleanID := strings.TrimSpace(id)
	if err := m.ValidateAssetID(cleanID); err != nil {
		return protocol.PetAssetDeleteResponse{}, err
	}

	var trashPath string
	m.mu.Lock()
	cat, err := m.loadCatalogLocked()
	if err != nil {
		m.mu.Unlock()
		return protocol.PetAssetDeleteResponse{}, err
	}
	idx := findItemIndex(cat.Items, cleanID)
	if idx < 0 {
		m.mu.Unlock()
		return protocol.PetAssetDeleteResponse{}, fmt.Errorf("%w: %s", ErrAssetNotFound, cleanID)
	}
	if cat.Items[idx].Builtin {
		m.mu.Unlock()
		return protocol.PetAssetDeleteResponse{}, fmt.Errorf("%w: 内置物品 %s 仅支持调整参数或替换图片，禁止删除", ErrBuiltinReadOnly, cleanID)
	}

	itemDir, trashAssetDir, stageDir, moved, moveErr := m.stageDeleteAssetDirLocked(itemsDirName, cat.Items[idx].ID)
	if moveErr != nil {
		m.mu.Unlock()
		return protocol.PetAssetDeleteResponse{}, moveErr
	}
	trashPath = stageDir

	deletedID := cat.Items[idx].ID
	cat.Items = append(cat.Items[:idx], cat.Items[idx+1:]...)
	if err := m.writeCatalogAtomicLocked(cat); err != nil {
		if moved {
			if rbErr := restoreOrPreserveDir(trashAssetDir, itemDir, stageDir, "delete-item-"+deletedID); rbErr != nil {
				m.mu.Unlock()
				return protocol.PetAssetDeleteResponse{}, fmt.Errorf("persist catalog (%w) and rollback failed (%v); backup preserved", err, rbErr)
			}
		}
		m.mu.Unlock()
		return protocol.PetAssetDeleteResponse{}, err
	}
	m.mu.Unlock()

	if trashPath != "" {
		_ = os.RemoveAll(trashPath)
	}
	return protocol.PetAssetDeleteResponse{
		Status: "deleted",
		ID:     deletedID,
	}, nil
}

func findItemIndex(items []itemRecord, id string) int {
	for i := range items {
		if strings.EqualFold(items[i].ID, id) {
			return i
		}
	}
	return -1
}
