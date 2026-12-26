package bundle

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/protocol"
)

func (s *Service) importLegacyPackIncremental(ctx context.Context, zipPath, stageDir string, opts IncrementalImportOptions) (protocol.BundleImportResult, error) {
	if s.packs != nil && strings.TrimSpace(opts.RequestedPackID) != "" {
		if err := s.packs.ValidatePackID(strings.TrimSpace(opts.RequestedPackID)); err != nil {
			return protocol.BundleImportResult{}, err
		}
	}
	meta := readPackManifestMeta(stageDir)
	resolvedPack := s.resolveIncomingPackTarget(opts.RequestedPackID, nil, stageDir)
	targetID := resolvedPack.TargetID
	if !resolvedPack.Exists {
		return s.ImportBundle(ctx, zipPath, opts.ImportOptions)
	}
	packWasEmpty := opts.AutoActivateEmpty && s.packs != nil && s.packs.ActivePackID(ctx) == ""
	sel := protocol.BundleSelection{}
	if opts.Selection == nil {
		preview, pErr := s.previewVoicePackDir(ctx, stageDir, targetID, meta.ID, meta.Name)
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
	if (opts.Activate || packWasEmpty) && result.VoicePack != nil {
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

type emptyDomainSnapshot struct {
	live2d  bool
	pack    bool
	persona bool
}

// snapshotEmptyDomains captures each domain's pre-import empty activation state independently so
// AutoActivateEmpty activates only domains that had no active target before import without ever
// hijacking another domain's already-active configuration.
func (s *Service) snapshotEmptyDomains(ctx context.Context, opts ImportOptions) emptyDomainSnapshot {
	if !opts.AutoActivateEmpty {
		return emptyDomainSnapshot{}
	}
	var snap emptyDomainSnapshot
	if s.live2d != nil && s.live2d.EffectiveActiveModelID(ctx) == "" {
		snap.live2d = true
	}
	if s.packs != nil && s.packs.ActivePackID(ctx) == "" {
		snap.pack = true
	}
	if s.personas != nil {
		list := s.personas.ListPersonas(ctx)
		if (!list.DSHInstalled || list.DSHReady) && strings.TrimSpace(list.Active) == "" {
			snap.persona = true
		}
	}
	return snap
}

func (s *Service) applyDomainActivation(
	ctx context.Context,
	opts ImportOptions,
	empty emptyDomainSnapshot,
	result *protocol.BundleImportResult,
) {
	if result.Live2D != nil && s.live2d != nil && (opts.Activate || empty.live2d) {
		if activeView, aErr := s.live2d.SetActiveModel(ctx, result.Live2D.ID); aErr == nil {
			result.Live2D = &activeView
		}
	}
	if result.VoicePack != nil && s.packs != nil && (opts.Activate || empty.pack) {
		if activePack, aErr := s.packs.SetActivePack(ctx, result.VoicePack.ID); aErr == nil {
			result.VoicePack = &activePack
		}
	}
}

func resolveBundleLive2DModelSrc(stageDir string) string {
	live2dRoot := filepath.Join(stageDir, protocol.BundleFolderLive2D)
	modelSrc := filepath.Join(live2dRoot, "model")
	if info, err := os.Stat(modelSrc); err == nil && info.IsDir() {
		return modelSrc
	}
	return live2dRoot
}

func readLive2DMetaID(modelSrc string) string {
	if strings.TrimSpace(modelSrc) == "" {
		return ""
	}
	entries, err := os.ReadDir(modelSrc)
	if err != nil {
		return ""
	}
	metaPath := ""
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		if strings.EqualFold(ent.Name(), "live2d-meta.json") {
			metaPath = filepath.Join(modelSrc, ent.Name())
			break
		}
	}
	if metaPath == "" {
		return ""
	}
	info, err := os.Lstat(metaPath)
	if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Size() <= 0 || info.Size() > maxBundleJSONBytes {
		return ""
	}
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return ""
	}
	var meta struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &meta) != nil {
		return ""
	}
	return strings.TrimSpace(meta.ID)
}

type resolvedLive2DTarget struct {
	TargetID     string
	ExistingView protocol.Live2DModelView
	Exists       bool
}

// resolveIncomingLive2DTarget is the single source of truth across preview, incremental merge, and
// full import for resolving which local Live2D model ID an incoming bundle targets:
// explicit requestedID -> manifest.Live2D.ID -> live2d-meta.json id (or "" to auto-allocate).
// All valid Live2D model IDs are treated uniformly without special built-in protection or remapping.
func (s *Service) resolveIncomingLive2DTarget(
	ctx context.Context,
	requestedID string,
	manifest *protocol.BundleManifest,
	modelSrc string,
) resolvedLive2DTarget {
	cand := strings.TrimSpace(requestedID)
	if cand == "" && manifest != nil && manifest.Live2D != nil {
		cand = strings.TrimSpace(manifest.Live2D.ID)
	}
	if cand == "" {
		cand = readLive2DMetaID(modelSrc)
	}
	if cand == "" {
		return resolvedLive2DTarget{}
	}
	out := resolvedLive2DTarget{TargetID: cand}
	if s.live2d != nil {
		if v, err := s.live2d.GetModelView(ctx, cand); err == nil {
			out.ExistingView = v
			out.Exists = true
		}
	}
	return out
}

type resolvedPackTarget struct {
	TargetID string
	Exists   bool
}

// resolveIncomingPackTarget is the single source of truth across preview, incremental merge, and
// full import for resolving which local voice pack ID an incoming bundle targets:
// explicit requestedID -> manifest.VoicePack.ID -> voice-pack/manifest.json id (or "" to auto-allocate).
func (s *Service) resolveIncomingPackTarget(
	requestedID string,
	manifest *protocol.BundleManifest,
	packDir string,
) resolvedPackTarget {
	cand := strings.TrimSpace(requestedID)
	if cand == "" && manifest != nil && manifest.VoicePack != nil {
		cand = strings.TrimSpace(manifest.VoicePack.ID)
	}
	if cand == "" && packDir != "" {
		cand = readPackManifestMeta(packDir).ID
	}
	if cand == "" {
		return resolvedPackTarget{}
	}
	out := resolvedPackTarget{TargetID: cand}
	if s.packs != nil && s.packs.ValidatePackID(cand) == nil {
		if _, statErr := os.Lstat(filepath.Join(s.packs.PacksDir(), cand)); statErr == nil {
			out.Exists = true
		}
	}
	return out
}
