package bundle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/minigame"
	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/petassets"
	"muxiaokui-companion/internal/protocol"
)

// bundleFolders records which standard bundle folders are present in a planned archive.
type bundleFolders struct {
	live2d    bool
	persona   bool
	plugins   bool
	voicePack bool
	minigames bool
}

// detectBundleFormat classifies a planned archive with the same precedence as ImportBundle.
func detectBundleFormat(plan *bundleZipPlan) (string, error) {
	if !plan.hasManifest && !plan.hasLive2DFolder && !plan.hasPersonaFolder && !plan.hasMinigamesFolder && !plan.hasPluginsFolder && plan.hasRootPackManifest {
		return "legacy-pack", nil
	}
	if !plan.hasManifest && !plan.hasLive2DFolder && !plan.hasPersonaFolder && !plan.hasVoicePackFolder && !plan.hasMinigamesFolder && !plan.hasPluginsFolder && plan.hasRootModel3 {
		return "raw-live2d", nil
	}
	if !plan.hasLive2DFolder && !plan.hasPersonaFolder && !plan.hasVoicePackFolder && !plan.hasMinigamesFolder && !plan.hasPluginsFolder {
		return "", fmt.Errorf("%w: 无法识别的压缩包内容（未检测到 live2d/、dsh-persona/、dsh-plugins/、voice-pack/、minigames/ 或 .model3.json）", ErrInvalidBundle)
	}
	return "bundle", nil
}

// PreviewBundle performs a read-only difference scan of an uploaded bundle zip against local state.
// It lists only entries that are new or changed (deletion is ignored) and never mutates disk or store.
func (s *Service) PreviewBundle(ctx context.Context, zipPath string) (protocol.BundlePreviewResponse, error) {
	if err := ctx.Err(); err != nil {
		return protocol.BundlePreviewResponse{}, err
	}
	plan, err := planBundleZip(zipPath)
	if err != nil {
		return protocol.BundlePreviewResponse{}, err
	}
	defer plan.Close()

	format, err := detectBundleFormat(plan)
	if err != nil {
		return protocol.BundlePreviewResponse{}, err
	}
	if format == "raw-live2d" {
		return protocol.BundlePreviewResponse{
			DetectedFormat: format,
			Warnings:       []string{"外部 Live2D 模型压缩包将按新建模型导入，无差异对比"},
		}, nil
	}

	stageDir, err := os.MkdirTemp("", "muxiaokui-bundle-preview-")
	if err != nil {
		return protocol.BundlePreviewResponse{}, fmt.Errorf("create bundle preview staging dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(stageDir) }()
	if _, err := plan.extractTo(ctx, stageDir); err != nil {
		return protocol.BundlePreviewResponse{}, err
	}

	if format == "legacy-pack" {
		return s.previewLegacyPack(ctx, stageDir)
	}

	var manifest protocol.BundleManifest
	if plan.hasManifest {
		raw, rErr := os.ReadFile(filepath.Join(stageDir, manifestFileName))
		if rErr != nil {
			return protocol.BundlePreviewResponse{}, fmt.Errorf("read bundle.json: %w", rErr)
		}
		if len(raw) > maxBundleJSONBytes || json.Unmarshal(raw, &manifest) != nil {
			return protocol.BundlePreviewResponse{}, fmt.Errorf("%w: bundle.json 解析失败", ErrInvalidBundle)
		}
	}
	folders := bundleFolders{
		live2d:    plan.hasLive2DFolder,
		persona:   plan.hasPersonaFolder,
		plugins:   plan.hasPluginsFolder,
		voicePack: plan.hasVoicePackFolder,
		minigames: plan.hasMinigamesFolder,
	}
	resp, err := s.buildBundlePreview(ctx, stageDir, manifest, folders, "", "")
	if err != nil {
		return protocol.BundlePreviewResponse{}, err
	}
	resp.DetectedFormat = "bundle"
	if plan.hasManifest {
		resp.Manifest = &manifest
	}
	return resp, nil
}

type packManifestMeta struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func readPackManifestMeta(packRootDir string) packManifestMeta {
	var meta packManifestMeta
	p := filepath.Join(packRootDir, "manifest.json")
	info, err := os.Lstat(p)
	if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Size() <= 0 || info.Size() > maxBundleJSONBytes {
		return meta
	}
	raw, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(raw, &meta) != nil {
		return packManifestMeta{}
	}
	meta.ID = strings.TrimSpace(meta.ID)
	meta.Name = strings.TrimSpace(meta.Name)
	return meta
}

func (s *Service) previewLegacyPack(ctx context.Context, stageDir string) (protocol.BundlePreviewResponse, error) {
	resp := protocol.BundlePreviewResponse{DetectedFormat: "legacy-pack"}
	meta := readPackManifestMeta(stageDir)
	vp, err := s.previewVoicePackDir(ctx, stageDir, "", meta.ID, meta.Name)
	if err != nil {
		return protocol.BundlePreviewResponse{}, err
	}
	resp.VoicePack = vp
	return resp, nil
}

func (s *Service) previewVoicePackDir(ctx context.Context, packRootDir, requestedPackID, manifestID, manifestName string) (*protocol.BundlePreviewVoicePack, error) {
	snap, err := pack.ReadVoicePackSnapshotFromDir(packRootDir)
	if err != nil {
		return nil, fmt.Errorf("%w: 语音包内容无效: %v", ErrInvalidBundle, err)
	}
	return s.previewVoicePackFromSnapshot(ctx, snap, requestedPackID, manifestID, manifestName)
}

func (s *Service) previewVoicePackFromSnapshot(ctx context.Context, snap pack.VoicePackSnapshot, requestedPackID, manifestID, manifestName string) (*protocol.BundlePreviewVoicePack, error) {
	reqID := strings.TrimSpace(requestedPackID)
	if reqID != "" && s.packs != nil {
		if err := s.packs.ValidatePackID(reqID); err != nil {
			return nil, err
		}
	}
	id := reqID
	if id == "" {
		id = strings.TrimSpace(manifestID)
	}
	if id == "" {
		id = strings.TrimSpace(snap.ID)
	}
	name := strings.TrimSpace(manifestName)
	if name == "" {
		name = strings.TrimSpace(snap.Name)
	}
	if name == "" {
		name = id
	}
	out := &protocol.BundlePreviewVoicePack{ID: id, Name: name}
	if s.packs == nil || id == "" || s.packs.ValidatePackID(id) != nil {
		return out, nil
	}
	if _, statErr := os.Lstat(filepath.Join(s.packs.PacksDir(), id)); statErr != nil {
		return out, nil
	}
	localSnap, err := s.packs.VoicePackSnapshotForPack(ctx, id)
	if err != nil {
		return nil, err
	}
	out.Exists = true
	out.Groups, out.Slots, out.Lines = diffVoicePackSnapshots(snap, localSnap)
	return out, nil
}

// buildBundlePreview diffs an extracted standard bundle staging directory against local state.
// It is shared by PreviewBundle and by incremental import's default "apply all new/changed" selection.
func (s *Service) buildBundlePreview(ctx context.Context, stageDir string, manifest protocol.BundleManifest, folders bundleFolders, requestedLive2DID, requestedPackID string) (protocol.BundlePreviewResponse, error) {
	var resp protocol.BundlePreviewResponse
	var warnings []string

	// Voice pack preview is computed first because binding reference checks include bundle voice slots.
	var voiceSnap *pack.VoicePackSnapshot
	if folders.voicePack {
		vpDir := filepath.Join(stageDir, protocol.BundleFolderVoicePack)
		snap, sErr := pack.ReadVoicePackSnapshotFromDir(vpDir)
		if sErr != nil {
			return resp, fmt.Errorf("%w: 语音包内容无效: %v", ErrInvalidBundle, sErr)
		}
		voiceSnap = &snap
		metaID, metaName := "", ""
		if manifest.VoicePack != nil {
			metaID, metaName = manifest.VoicePack.ID, manifest.VoicePack.Name
		}
		vp, vErr := s.previewVoicePackFromSnapshot(ctx, snap, requestedPackID, metaID, metaName)
		if vErr != nil {
			return resp, vErr
		}
		resp.VoicePack = vp
	}

	refs := newBindingRefSets()
	addLowerKeys(refs.voiceSlots, s.collectLocalVoiceSlots(ctx))
	if voiceSnap != nil {
		for _, sl := range voiceSnap.Slots {
			addLowerKeys(refs.voiceSlots, []string{sl.Slot})
		}
	}

	if folders.live2d {
		if s.live2d == nil {
			return resp, fmt.Errorf("%w: Live2D 模型服务未初始化", ErrInvalidBundle)
		}
		lp, lpErr := s.previewLive2DFolder(ctx, stageDir, manifest, requestedLive2DID, refs, &warnings)
		if lpErr != nil {
			return resp, lpErr
		}
		resp.Live2D = lp
	}

	if folders.minigames {
		if s.minigames == nil {
			return resp, fmt.Errorf("%w: 小游戏服务未初始化", ErrInvalidBundle)
		}
		mgList, mgErr := validateMinigamesFolder(filepath.Join(stageDir, protocol.BundleFolderMinigames))
		if mgErr != nil {
			return resp, mgErr
		}
		for _, sg := range mgList {
			_, localFP, exists, dErr := s.minigames.DescribeLocalGame(ctx, sg.ID)
			if dErr != nil {
				return resp, dErr
			}
			resp.Minigames = append(resp.Minigames, protocol.BundlePreviewMinigame{
				ID:         sg.ID,
				Name:       sg.Manifest.Name,
				Version:    sg.Manifest.Version,
				EventCount: len(sg.Manifest.Events),
				Exists:     exists,
				Changed:    !exists || localFP != sg.Fingerprint,
			})
		}
	}

	if folders.plugins {
		cfg, pErr := readPluginConfigFromDir(filepath.Join(stageDir, protocol.BundleFolderDSHPlugins))
		if pErr != nil {
			return resp, pErr
		}
		pp := &protocol.BundlePreviewPlugins{}
		if cfg.FishMemory != nil {
			fm := &protocol.BundlePreviewPluginConfig{}
			if s.plugins == nil {
				warnings = append(warnings, "当前未连接 DSH 插件配置服务，插件配置导入时将被跳过")
			} else if local, found, eErr := s.plugins.ExportPluginConfig(ctx); eErr != nil {
				return resp, eErr
			} else {
				fm.Changed = !found || fishMemoryConfigChanged(local.FishMemory, cfg.FishMemory)
			}
			pp.FishMemory = fm
		}
		resp.Plugins = pp
	}

	if folders.persona {
		persona, pErr := readPersonaFromDir(filepath.Join(stageDir, protocol.BundleFolderDSHPersona))
		if pErr != nil {
			return resp, pErr
		}
		pp := &protocol.BundlePreviewPersona{Name: persona.Name}
		if s.personas == nil {
			warnings = append(warnings, "当前未启用 DSH 角色卡服务，角色卡导入时将被跳过")
		} else {
			for _, c := range s.personas.ListPersonas(ctx).Cards {
				if strings.EqualFold(strings.TrimSpace(c.Name), persona.Name) {
					pp.Exists = true
					break
				}
			}
		}
		resp.Persona = pp
	}

	resp.Warnings = warnings
	return resp, nil
}

func (s *Service) previewLive2DFolder(
	ctx context.Context,
	stageDir string,
	manifest protocol.BundleManifest,
	requestedLive2DID string,
	refs bindingRefSets,
	warnings *[]string,
) (*protocol.BundlePreviewLive2D, error) {
	live2dRoot := filepath.Join(stageDir, protocol.BundleFolderLive2D)
	modelSrc := resolveBundleLive2DModelSrc(stageDir)
	srcFP, fpErr := live2d.FingerprintModelDir(modelSrc)
	if fpErr != nil {
		return nil, fmt.Errorf("%w: 压缩包中的 Live2D 模型文件无效: %v", ErrInvalidBundle, fpErr)
	}

	target := s.resolveIncomingLive2DTarget(ctx, requestedLive2DID, &manifest, modelSrc)
	if target.TargetID != "" {
		if vErr := s.live2d.ValidateModelID(target.TargetID); vErr != nil {
			return nil, vErr
		}
	}
	lp := &protocol.BundlePreviewLive2D{}
	if manifest.Live2D != nil {
		lp.ID = strings.TrimSpace(manifest.Live2D.ID)
		lp.Name = strings.TrimSpace(manifest.Live2D.Name)
	}
	if target.TargetID != "" {
		lp.ID = target.TargetID
	}

	exists := target.Exists
	if exists && lp.Name == "" {
		lp.Name = target.ExistingView.Name
	}
	if lp.Name == "" {
		lp.Name = lp.ID
	}
	lp.Exists = exists

	var localSnap petassets.CharacterAssetSnapshot
	if exists {
		localFP, _, mErr := s.live2d.ModelFingerprint(ctx, lp.ID)
		if mErr != nil {
			return nil, mErr
		}
		lp.ModelChanged = localFP != srcFP
		if s.petAssets != nil {
			if charMgr, cErr := s.petAssets.ForCharacter(lp.ID); cErr == nil {
				if snap, aErr := charMgr.AssetSnapshot(ctx); aErr == nil {
					localSnap = snap
				} else {
					*warnings = append(*warnings, "读取本机角色素材失败："+aErr.Error())
				}
			}
		}
	}

	petAssetsSrc := filepath.Join(live2dRoot, "pet-assets")
	var srcSnap petassets.CharacterAssetSnapshot
	hasPetSnap := false
	if info, sErr := os.Stat(petAssetsSrc); sErr == nil && info.IsDir() {
		snap, pErr := petassets.SnapshotFromBundleDir(petAssetsSrc)
		if pErr != nil {
			return nil, fmt.Errorf("%w: 角色素材内容无效: %v", ErrInvalidBundle, pErr)
		}
		srcSnap = snap
		hasPetSnap = true
	}

	// Reference sets for binding checks: local existing ∪ bundle source rules / animations.
	for _, r := range localSnap.Rules {
		addLowerKeys(refs.rules, []string{r.ID})
	}
	for _, a := range localSnap.Animations {
		addLowerKeys(refs.animations, []string{a.ID})
	}
	if hasPetSnap {
		for _, r := range srcSnap.Rules {
			addLowerKeys(refs.rules, []string{r.ID})
		}
		for _, a := range srcSnap.Animations {
			addLowerKeys(refs.animations, []string{a.ID})
		}
	}

	if exists && hasPetSnap {
		lp.Items = diffAssetEntries(srcSnap.Items, localSnap.Items)
		lp.Animations = diffAssetEntries(srcSnap.Animations, localSnap.Animations)
		lp.Rules = diffAssetEntries(srcSnap.Rules, localSnap.Rules)
		lp.StateVars = diffAssetEntries(srcSnap.StateVars, localSnap.StateVars)
		lp.ItemCategories = diffAssetEntries(srcSnap.Categories, localSnap.Categories)
	}

	if !exists {
		return lp, nil
	}

	mbPath := filepath.Join(live2dRoot, minigameBindingsFileName)
	info, sErr := os.Stat(mbPath)
	if sErr != nil {
		if errors.Is(sErr, os.ErrNotExist) {
			return lp, nil
		}
		return nil, fmt.Errorf("检查小游戏绑定文件失败: %w", sErr)
	}
	if info.IsDir() || info.Size() > maxBundleJSONBytes {
		return nil, fmt.Errorf("%w: 小游戏绑定文件无效", ErrInvalidBundle)
	}
	raw, rErr := os.ReadFile(mbPath)
	if rErr != nil {
		return nil, fmt.Errorf("读取小游戏绑定文件失败: %w", rErr)
	}
	if vErr := minigame.ValidateCharacterBindingsJSON(raw); vErr != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidBundle, vErr)
	}
	srcBindings, bErr := parseBindingsPayload(raw)
	if bErr != nil {
		return nil, bErr
	}
	var localBindings characterBindingsPayload
	if s.minigames != nil {
		if lbRaw, has, eErr := s.minigames.ExportCharacterBindingsJSON(ctx, lp.ID); eErr == nil && has {
			if parsed, pErr := parseBindingsPayload(lbRaw); pErr == nil {
				localBindings = parsed
			}
		}
	}
	lp.Bindings = diffBindingPreviews(srcBindings, localBindings, refs)
	return lp, nil
}
