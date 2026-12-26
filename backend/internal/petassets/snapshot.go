package petassets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"muxiaokui-companion/internal/protocol"
)

// AssetEntrySnapshot is one content-addressed item/animation/category/rule/state-var entry used by
// bundle preview diffing. Machine-local fields (VersionTag / UpdatedAt / Builtin) are excluded.
type AssetEntrySnapshot struct {
	ID    string
	Label string
	Hash  string
}

// CharacterAssetSnapshot carries per-entry content hashes of a character's pet assets, categories and rules.
type CharacterAssetSnapshot struct {
	Items      []AssetEntrySnapshot
	Animations []AssetEntrySnapshot
	Categories []AssetEntrySnapshot
	Rules      []AssetEntrySnapshot
	StateVars  []AssetEntrySnapshot
}

type itemHashPayload struct {
	ID             string                      `json:"id"`
	Name           string                      `json:"name"`
	Description    string                      `json:"description"`
	Enabled        bool                        `json:"enabled"`
	Category       string                      `json:"category"`
	Draggable      bool                        `json:"draggable"`
	PreferredZone  string                      `json:"preferredZone"`
	InventoryOrder int                         `json:"inventoryOrder"`
	Equippable     *protocol.PetItemEquippable `json:"equippable,omitempty"`
	FPS            float64                     `json:"fps"`
	Frames         [][2]string                 `json:"frames"`
}

type animationHashPayload struct {
	ID             string                             `json:"id"`
	Name           string                             `json:"name"`
	Description    string                             `json:"description,omitempty"`
	Kind           string                             `json:"kind"`
	FPS            float64                            `json:"fps"`
	Loop           bool                               `json:"loop"`
	FadeMS         int                                `json:"fadeMs"`
	Placement      protocol.PetAnimationPlacement     `json:"placement"`
	Live2D         *protocol.PetLive2DPerformanceSpec `json:"live2d,omitempty"`
	StageEffect    string                             `json:"stageEffect,omitempty"`
	PropOverlayIDs []string                           `json:"propOverlayIds,omitempty"`
	MirrorOnMove   *bool                              `json:"mirrorOnMove,omitempty"`
	Frames         [][2]string                        `json:"frames"`
}

type categoryHashPayload struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Icon  string `json:"icon"`
}

func hashCanonical(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func hashFramePairs(pairs [][2]string) [][2]string {
	out := append([][2]string(nil), pairs...)
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

// SnapshotFromBundleDir validates an extracted bundle pet-assets directory and returns per-entry content hashes.
func SnapshotFromBundleDir(srcDir string) (CharacterAssetSnapshot, error) {
	plan, err := planImportedCharacterAssets(srcDir, false)
	if err != nil {
		return CharacterAssetSnapshot{}, err
	}
	var snap CharacterAssetSnapshot
	for _, ic := range plan.items {
		pairs := make([][2]string, 0, len(ic.frames))
		for _, f := range ic.frames {
			sum := sha256.Sum256(f.data)
			pairs = append(pairs, [2]string{f.filename, hex.EncodeToString(sum[:])})
		}
		h, hErr := hashCanonical(itemHashPayload{
			ID:             ic.rec.ID,
			Name:           ic.rec.Name,
			Description:    ic.rec.Description,
			Enabled:        ic.rec.Enabled,
			Category:       ic.rec.Category,
			Draggable:      ic.rec.Draggable,
			PreferredZone:  ic.rec.PreferredZone,
			InventoryOrder: ic.rec.InventoryOrder,
			Equippable:     ic.rec.Equippable,
			FPS:            ic.rec.FPS,
			Frames:         hashFramePairs(pairs),
		})
		if hErr != nil {
			return CharacterAssetSnapshot{}, hErr
		}
		snap.Items = append(snap.Items, AssetEntrySnapshot{ID: ic.rec.ID, Label: ic.rec.Name, Hash: h})
	}
	for _, ac := range plan.animations {
		pairs := make([][2]string, 0, len(ac.frames))
		for _, f := range ac.frames {
			sum := sha256.Sum256(f.data)
			pairs = append(pairs, [2]string{f.filename, hex.EncodeToString(sum[:])})
		}
		h, hErr := hashCanonical(animationHashPayload{
			ID:             ac.rec.ID,
			Name:           ac.rec.Name,
			Description:    ac.rec.Description,
			Kind:           ac.rec.Kind,
			FPS:            ac.rec.FPS,
			Loop:           ac.rec.Loop,
			FadeMS:         ac.rec.FadeMS,
			Placement:      ac.rec.Placement,
			Live2D:         ac.rec.Live2D,
			StageEffect:    ac.rec.StageEffect,
			PropOverlayIDs: ac.rec.PropOverlayIDs,
			MirrorOnMove:   ac.rec.MirrorOnMove,
			Frames:         hashFramePairs(pairs),
		})
		if hErr != nil {
			return CharacterAssetSnapshot{}, hErr
		}
		snap.Animations = append(snap.Animations, AssetEntrySnapshot{ID: ac.rec.ID, Label: ac.rec.Name, Hash: h})
	}
	for _, c := range plan.customCats {
		h, hErr := hashCanonical(categoryHashPayload{ID: c.ID, Label: c.Label, Icon: c.Icon})
		if hErr != nil {
			return CharacterAssetSnapshot{}, hErr
		}
		snap.Categories = append(snap.Categories, AssetEntrySnapshot{ID: c.ID, Label: c.Label, Hash: h})
	}
	if plan.rules != nil {
		for _, r := range plan.rules.Rules {
			h, hErr := hashCanonical(r)
			if hErr != nil {
				return CharacterAssetSnapshot{}, hErr
			}
			snap.Rules = append(snap.Rules, AssetEntrySnapshot{ID: r.ID, Label: r.Name, Hash: h})
		}
		for _, v := range plan.rules.StateVars {
			h, hErr := hashCanonical(v)
			if hErr != nil {
				return CharacterAssetSnapshot{}, hErr
			}
			snap.StateVars = append(snap.StateVars, AssetEntrySnapshot{ID: v.Key, Label: v.Label, Hash: h})
		}
	}
	return snap, nil
}

// AssetSnapshot returns per-entry content hashes of this character scope's local pet assets and rules.
func (m *Manager) AssetSnapshot(ctx context.Context) (CharacterAssetSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return CharacterAssetSnapshot{}, err
	}
	m.mu.RLock()
	cat, err := m.loadCatalogLocked()
	m.mu.RUnlock()
	if err != nil {
		return CharacterAssetSnapshot{}, err
	}

	readFrameHashes := func(kindDir, id string, recs []assetFrameRecord) ([][2]string, error) {
		pairs := make([][2]string, 0, len(recs))
		for _, f := range recs {
			p, jErr := safeJoin(filepath.Join(m.rootDir, kindDir, id), f.Filename)
			if jErr != nil {
				return nil, fmt.Errorf("%w: 帧文件名非法 %q", ErrInvalidAsset, f.Filename)
			}
			data, rErr := os.ReadFile(p)
			if rErr != nil {
				if errors.Is(rErr, os.ErrNotExist) {
					continue
				}
				return nil, fmt.Errorf("read asset frame %s: %w", f.Filename, rErr)
			}
			sum := sha256.Sum256(data)
			pairs = append(pairs, [2]string{f.Filename, hex.EncodeToString(sum[:])})
		}
		return hashFramePairs(pairs), nil
	}

	var snap CharacterAssetSnapshot
	for _, rec := range cat.Items {
		frames, fErr := readFrameHashes(itemsDirName, rec.ID, rec.Frames)
		if fErr != nil {
			return CharacterAssetSnapshot{}, fErr
		}
		h, hErr := hashCanonical(itemHashPayload{
			ID:             rec.ID,
			Name:           rec.Name,
			Description:    rec.Description,
			Enabled:        rec.Enabled,
			Category:       rec.Category,
			Draggable:      rec.Draggable,
			PreferredZone:  rec.PreferredZone,
			InventoryOrder: rec.InventoryOrder,
			Equippable:     rec.Equippable,
			FPS:            rec.FPS,
			Frames:         frames,
		})
		if hErr != nil {
			return CharacterAssetSnapshot{}, hErr
		}
		snap.Items = append(snap.Items, AssetEntrySnapshot{ID: rec.ID, Label: rec.Name, Hash: h})
	}
	for _, rec := range cat.Animations {
		frames, fErr := readFrameHashes(animationsDirName, rec.ID, rec.Frames)
		if fErr != nil {
			return CharacterAssetSnapshot{}, fErr
		}
		h, hErr := hashCanonical(animationHashPayload{
			ID:             rec.ID,
			Name:           rec.Name,
			Description:    rec.Description,
			Kind:           rec.Kind,
			FPS:            rec.FPS,
			Loop:           rec.Loop,
			FadeMS:         rec.FadeMS,
			Placement:      rec.Placement,
			Live2D:         rec.Live2D,
			StageEffect:    rec.StageEffect,
			PropOverlayIDs: rec.PropOverlayIDs,
			MirrorOnMove:   rec.MirrorOnMove,
			Frames:         frames,
		})
		if hErr != nil {
			return CharacterAssetSnapshot{}, hErr
		}
		snap.Animations = append(snap.Animations, AssetEntrySnapshot{ID: rec.ID, Label: rec.Name, Hash: h})
	}
	for _, c := range cat.ItemCategories {
		if c.Builtin {
			continue
		}
		h, hErr := hashCanonical(categoryHashPayload{ID: c.ID, Label: c.Label, Icon: c.Icon})
		if hErr != nil {
			return CharacterAssetSnapshot{}, hErr
		}
		snap.Categories = append(snap.Categories, AssetEntrySnapshot{ID: c.ID, Label: c.Label, Hash: h})
	}

	rulesResp, err := m.ListRules(ctx)
	if err != nil {
		return CharacterAssetSnapshot{}, err
	}
	stateVars, rules := rulesResp.StateVars, rulesResp.Rules
	if normVars, normRules, vErr := validateAndNormalizeRuleBundle(stateVars, rules); vErr == nil {
		stateVars, rules = normVars, normRules
	}
	for _, r := range rules {
		h, hErr := hashCanonical(r)
		if hErr != nil {
			return CharacterAssetSnapshot{}, hErr
		}
		snap.Rules = append(snap.Rules, AssetEntrySnapshot{ID: r.ID, Label: r.Name, Hash: h})
	}
	for _, v := range stateVars {
		h, hErr := hashCanonical(v)
		if hErr != nil {
			return CharacterAssetSnapshot{}, hErr
		}
		snap.StateVars = append(snap.StateVars, AssetEntrySnapshot{ID: v.Key, Label: v.Label, Hash: h})
	}
	return snap, nil
}
