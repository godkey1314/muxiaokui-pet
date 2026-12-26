package petassets

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

// DefaultBuiltinItemCategories returns the 3 protected core inventory categories.
func DefaultBuiltinItemCategories() []protocol.PetItemCategorySpec {
	return []protocol.PetItemCategorySpec{
		{ID: "headwear", Label: "头饰", Icon: "🎀", Builtin: true},
		{ID: "food", Label: "食物", Icon: "🍙", Builtin: true},
		{ID: "toy", Label: "玩具", Icon: "🪁", Builtin: true},
	}
}

func isBuiltinItemCategory(cat string) bool {
	switch cat {
	case "headwear", "food", "toy":
		return true
	default:
		return false
	}
}

func resolveCatalogItemCategories(cat catalogFile) []protocol.PetItemCategorySpec {
	builtins := DefaultBuiltinItemCategories()
	out := make([]protocol.PetItemCategorySpec, 0, len(builtins)+len(cat.ItemCategories))
	seen := make(map[string]struct{}, len(builtins)+len(cat.ItemCategories))
	for _, b := range builtins {
		out = append(out, b)
		seen[b.ID] = struct{}{}
	}
	for _, c := range cat.ItemCategories {
		id := strings.TrimSpace(c.ID)
		if !isValidItemCategory(id) {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		label := strings.TrimSpace(c.Label)
		if label == "" {
			label = id
		}
		icon := strings.TrimSpace(c.Icon)
		if icon == "" {
			icon = "✨"
		}
		seen[id] = struct{}{}
		out = append(out, protocol.PetItemCategorySpec{
			ID:      id,
			Label:   label,
			Icon:    icon,
			Builtin: false,
		})
	}
	for _, item := range cat.Items {
		id := strings.TrimSpace(item.Category)
		if !isValidItemCategory(id) {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		label := id
		if id == "custom" {
			label = "其他"
		}
		out = append(out, protocol.PetItemCategorySpec{
			ID:      id,
			Label:   label,
			Icon:    "✨",
			Builtin: false,
		})
	}
	return out
}

func validateAndNormalizeCustomItemCategories(raw []protocol.PetItemCategorySpec) ([]protocol.PetItemCategorySpec, error) {
	out := make([]protocol.PetItemCategorySpec, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for i, c := range raw {
		id := strings.TrimSpace(c.ID)
		if isBuiltinItemCategory(id) {
			continue
		}
		if !isValidItemCategory(id) {
			return nil, fmt.Errorf("%w: 第 %d 个自定义分类标识 %q 无效（仅支持 1~32 位小写字母、数字、短横线或下划线，且不能为 all）", ErrInvalidParam, i+1, c.ID)
		}
		if _, dup := seen[id]; dup {
			return nil, fmt.Errorf("%w: 自定义分类标识 %q 重复", ErrInvalidParam, id)
		}
		label := strings.TrimSpace(c.Label)
		labelRunes := utf8.RuneCountInString(label)
		if labelRunes < 1 || labelRunes > maxCategoryLabelRunes {
			return nil, fmt.Errorf("%w: 自定义分类 %q 的名称须为 1~%d 字符", ErrInvalidParam, id, maxCategoryLabelRunes)
		}
		icon := strings.TrimSpace(c.Icon)
		if icon == "" {
			icon = "✨"
		}
		if utf8.RuneCountInString(icon) > maxCategoryIconRunes {
			return nil, fmt.Errorf("%w: 自定义分类 %q 的图标超出 %d 字符上限", ErrInvalidParam, id, maxCategoryIconRunes)
		}
		seen[id] = struct{}{}
		out = append(out, protocol.PetItemCategorySpec{
			ID:      id,
			Label:   label,
			Icon:    icon,
			Builtin: false,
		})
		if len(out) > maxCustomCategories {
			return nil, fmt.Errorf("%w: 自定义分类最多支持 %d 个", ErrInvalidParam, maxCustomCategories)
		}
	}
	return out, nil
}

// SaveItemCategories updates the character's custom inventory categories while keeping
// built-in categories intact and safely reassigning items belonging to removed categories.
func (m *Manager) SaveItemCategories(ctx context.Context, req protocol.UpdatePetItemCategoriesRequest) (protocol.PetItemListResponse, error) {
	if err := ctx.Err(); err != nil {
		return protocol.PetItemListResponse{}, err
	}
	customCats, err := validateAndNormalizeCustomItemCategories(req.Categories)
	if err != nil {
		return protocol.PetItemListResponse{}, err
	}

	validSet := map[string]struct{}{
		"headwear": {},
		"food":     {},
		"toy":      {},
	}
	for _, c := range customCats {
		validSet[c.ID] = struct{}{}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.ensureRootStructureLocked(itemsDirName); err != nil {
		return protocol.PetItemListResponse{}, err
	}
	cat, err := m.loadCatalogLocked()
	if err != nil {
		return protocol.PetItemListResponse{}, err
	}
	cat.ItemCategories = customCats
	for i := range cat.Items {
		if _, ok := validSet[cat.Items[i].Category]; !ok {
			if cat.Items[i].Equippable != nil && cat.Items[i].Equippable.Slot == "head" {
				cat.Items[i].Category = "headwear"
			} else {
				cat.Items[i].Category = "toy"
			}
		}
	}
	if err := m.writeCatalogAtomicLocked(cat); err != nil {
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

func validateInventoryOrder(order int) error {
	if order < minInventoryOrder || order > maxInventoryOrder {
		return fmt.Errorf("%w: inventoryOrder 必须在 %d ~ %d 之间", ErrInvalidParam, minInventoryOrder, maxInventoryOrder)
	}
	return nil
}

func isValidItemCategory(cat string) bool {
	if len(cat) < 1 || len(cat) > 32 || cat == "all" {
		return false
	}
	first := cat[0]
	if !((first >= 'a' && first <= 'z') || (first >= '0' && first <= '9')) {
		return false
	}
	for i := 1; i < len(cat); i++ {
		c := cat[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func isCategoryAllowedInCatalog(cat string, cf catalogFile) bool {
	if isBuiltinItemCategory(cat) {
		return true
	}
	for _, c := range cf.ItemCategories {
		if strings.TrimSpace(c.ID) == cat {
			return true
		}
	}
	return false
}

func isValidEquipSlot(slot string) bool {
	switch slot {
	case "head", "face", "back", "left_hand", "right_hand":
		return true
	default:
		return false
	}
}

func isValidDropZone(zone string) bool {
	switch zone {
	case "head", "mouth", "body", "any":
		return true
	default:
		return false
	}
}

func defaultPreferredZoneForCategory(cat string) string {
	switch cat {
	case "headwear":
		return "head"
	case "food":
		return "mouth"
	case "toy":
		return "body"
	default:
		return "any"
	}
}

func defaultPrefixForItemCategory(cat string) string {
	switch cat {
	case "headwear":
		return "hat"
	case "food":
		return "food"
	case "toy":
		return "toy"
	default:
		return "item"
	}
}
