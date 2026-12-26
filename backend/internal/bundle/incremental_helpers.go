package bundle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/protocol"
)

func (s *Service) importLegacyPackIncremental(ctx context.Context, zipPath, stageDir string, opts IncrementalImportOptions) (protocol.BundleImportResult, error) {
	meta := readPackManifestMeta(stageDir)
	targetID := strings.TrimSpace(opts.RequestedPackID)
	if targetID == "" && meta.ID != "" && strings.HasPrefix(meta.ID, pack.PrivatePackPrefix) {
		targetID = meta.ID
	}
	mergeable := false
	if s.packs != nil && targetID != "" && strings.HasPrefix(targetID, pack.PrivatePackPrefix) {
		if _, statErr := os.Lstat(filepath.Join(s.packs.PacksDir(), targetID)); statErr == nil {
			mergeable = true
		}
	}
	if !mergeable {
		return s.ImportBundle(ctx, zipPath, opts.ImportOptions)
	}
	sel := protocol.BundleSelection{}
	if opts.Selection == nil {
		preview, pErr := s.previewVoicePackDir(ctx, stageDir, meta.ID, meta.Name)
		if pErr != nil {
			return protocol.BundleImportResult{}, pErr
		}
		sel = defaultSelectionFromPreview(protocol.BundlePreviewResponse{VoicePack: preview})
	} else {
		sel = *opts.Selection
		if selectionEmpty(sel) {
			return protocol.BundleImportResult{}, fmt.Errorf("%w: 请至少勾选一项要应用的新增或变更内容", ErrInvalidBundle)
		}
	}
	applied, mErr := s.packs.MergeVoicePackFromDir(ctx, targetID, stageDir, sel)
	if mErr != nil {
		return protocol.BundleImportResult{}, mErr
	}
	result := protocol.BundleImportResult{
		DetectedFormat: "legacy-pack",
		Includes:       []string{},
	}
	if len(applied.VoiceGroups)+len(applied.VoiceSlots)+len(applied.VoiceLines) > 0 {
		result.Includes = append(result.Includes, protocol.BundleFolderVoicePack)
	}
	if view, vErr := s.findPackView(ctx, targetID); vErr == nil {
		result.VoicePack = &view
	}
	if opts.Activate && result.VoicePack != nil {
		if activePack, aErr := s.packs.SetActivePack(ctx, targetID); aErr == nil {
			result.VoicePack = &activePack
		}
	}
	result.Applied = &applied
	return result, nil
}

func selectionEmpty(sel protocol.BundleSelection) bool {
	return !sel.Model && !sel.Persona && !sel.Plugins &&
		len(sel.Items) == 0 && len(sel.Animations) == 0 && len(sel.Rules) == 0 &&
		len(sel.StateVars) == 0 && len(sel.ItemCategories) == 0 &&
		len(sel.VoiceGroups) == 0 && len(sel.VoiceSlots) == 0 && len(sel.VoiceLines) == 0 &&
		len(sel.Minigames) == 0 && len(sel.Bindings) == 0
}

// defaultSelectionFromPreview selects every new/changed entry in a preview response, skipping
// bindings with missing references. New (not-yet-installed) modules are created whole regardless.
func defaultSelectionFromPreview(p protocol.BundlePreviewResponse) protocol.BundleSelection {
	var sel protocol.BundleSelection
	if lp := p.Live2D; lp != nil && lp.Exists {
		sel.Model = lp.ModelChanged
		for _, e := range lp.Items {
			sel.Items = append(sel.Items, e.ID)
		}
		for _, e := range lp.Animations {
			sel.Animations = append(sel.Animations, e.ID)
		}
		for _, e := range lp.Rules {
			sel.Rules = append(sel.Rules, e.ID)
		}
		for _, e := range lp.StateVars {
			sel.StateVars = append(sel.StateVars, e.ID)
		}
		for _, e := range lp.ItemCategories {
			sel.ItemCategories = append(sel.ItemCategories, e.ID)
		}
		for _, b := range lp.Bindings {
			if len(b.MissingRefs) == 0 {
				sel.Bindings = append(sel.Bindings, bindingKey(b.GameID, b.EventKey))
			}
		}
	}
	if vp := p.VoicePack; vp != nil && vp.Exists {
		for _, g := range vp.Groups {
			sel.VoiceGroups = append(sel.VoiceGroups, g.ID)
		}
		for _, sl := range vp.Slots {
			sel.VoiceSlots = append(sel.VoiceSlots, sl.Slot)
		}
		for _, ln := range vp.Lines {
			sel.VoiceLines = append(sel.VoiceLines, ln.SlotID+"/"+ln.LineID)
		}
	}
	for _, mg := range p.Minigames {
		if !mg.Exists || mg.Changed {
			sel.Minigames = append(sel.Minigames, mg.ID)
		}
	}
	if p.Persona != nil {
		sel.Persona = true
	}
	if p.Plugins != nil && p.Plugins.FishMemory != nil && p.Plugins.FishMemory.Changed {
		sel.Plugins = true
	}
	return sel
}

func mergeAppliedSummary(dst *protocol.BundleAppliedSummary, src protocol.BundleAppliedSummary) {
	dst.ModelUpdated = dst.ModelUpdated || src.ModelUpdated
	dst.PersonaApplied = dst.PersonaApplied || src.PersonaApplied
	dst.PluginsApplied = dst.PluginsApplied || src.PluginsApplied
	dst.Items = append(dst.Items, src.Items...)
	dst.Animations = append(dst.Animations, src.Animations...)
	dst.Rules = append(dst.Rules, src.Rules...)
	dst.StateVars = append(dst.StateVars, src.StateVars...)
	dst.ItemCategories = append(dst.ItemCategories, src.ItemCategories...)
	dst.VoiceGroups = append(dst.VoiceGroups, src.VoiceGroups...)
	dst.VoiceSlots = append(dst.VoiceSlots, src.VoiceSlots...)
	dst.VoiceLines = append(dst.VoiceLines, src.VoiceLines...)
	dst.Minigames = append(dst.Minigames, src.Minigames...)
	dst.Bindings = append(dst.Bindings, src.Bindings...)
	dst.SkippedBindings = append(dst.SkippedBindings, src.SkippedBindings...)
}

func lowerKeySet(ids []string) map[string]bool {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if k := strings.ToLower(strings.TrimSpace(id)); k != "" {
			out[k] = true
		}
	}
	return out
}

func sortedBindingGameIDs(m characterBindingsPayload) []string {
	out := make([]string, 0, len(m))
	for gid := range m {
		out = append(out, gid)
	}
	sort.Strings(out)
	return out
}

func (s *Service) findPackView(ctx context.Context, packID string) (protocol.CharacterPackView, error) {
	if s.packs == nil {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: 语音包服务未初始化", ErrInvalidBundle)
	}
	listResp, err := s.packs.ListPacks(ctx)
	if err != nil {
		return protocol.CharacterPackView{}, err
	}
	for _, it := range listResp.Items {
		if strings.EqualFold(it.ID, packID) {
			return it, nil
		}
	}
	return protocol.CharacterPackView{}, fmt.Errorf("%w: %s", pack.ErrPackNotFound, packID)
}

// currentCharacterRefSets gathers the character's existing rule / animation ids and all local
// voice-pack slot slugs for binding reference validation.
func (s *Service) currentCharacterRefSets(ctx context.Context, modelID string) bindingRefSets {
	refs := newBindingRefSets()
	rules, anims := s.localCharacterRefIDs(ctx, modelID)
	addLowerKeys(refs.rules, rules)
	addLowerKeys(refs.animations, anims)
	addLowerKeys(refs.voiceSlots, s.collectLocalVoiceSlots(ctx))
	return refs
}

// mergeSelectedBindings merges the selected character-scoped minigame bindings for an existing
// model, skipping entries whose references are missing locally.
func (s *Service) mergeSelectedBindings(
	ctx context.Context,
	modelID string,
	raw []byte,
	selection []string,
	summary *protocol.BundleAppliedSummary,
	warnings *[]string,
) (bool, error) {
	srcBindings, bErr := parseBindingsPayload(raw)
	if bErr != nil {
		return false, bErr
	}
	refs := s.currentCharacterRefSets(ctx, modelID)
	want := lowerKeySet(selection)
	var allowed, skipped []string
	found := map[string]bool{}
	for _, gameID := range sortedBindingGameIDs(srcBindings) {
		for _, b := range srcBindings[gameID].Bindings {
			key := bindingKey(gameID, strings.TrimSpace(b.EventKey))
			lk := strings.ToLower(key)
			if !want[lk] {
				continue
			}
			found[lk] = true
			if len(bindingMissingRefs(b, refs)) > 0 {
				skipped = append(skipped, key)
				continue
			}
			allowed = append(allowed, key)
		}
	}
	for lk := range want {
		if !found[lk] {
			skipped = append(skipped, lk)
		}
	}
	sort.Strings(skipped)
	appliedKeys, mErr := s.minigames.MergeCharacterBindingsJSON(ctx, modelID, raw, allowed)
	if mErr != nil {
		return false, fmt.Errorf("增量合并小游戏绑定失败: %w", mErr)
	}
	if len(appliedKeys) > 0 {
		summary.Bindings = append(summary.Bindings, appliedKeys...)
	}
	if len(skipped) > 0 {
		summary.SkippedBindings = append(summary.SkippedBindings, skipped...)
		*warnings = append(*warnings, fmt.Sprintf("%d 条小游戏绑定因引用缺失或不存在已跳过", len(skipped)))
	}
	return len(appliedKeys) > 0, nil
}
