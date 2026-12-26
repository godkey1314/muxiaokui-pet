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
	"muxiaokui-companion/internal/protocol"
)

// IncrementalImportOptions configures an incremental bundle import: only the selected new/changed
// entries are applied via per-domain merge methods, while modules whose target id does not exist
// locally go through the normal full creation import. Selection == nil auto-applies every
// new/changed entry from the preview (skipping bindings with missing references).
type IncrementalImportOptions struct {
	ImportOptions
	Selection *protocol.BundleSelection
}

// ImportBundleIncremental applies a bundle archive without replacing whole local modules: existing
// targets are merged entry-by-entry per BundleSelection, new targets are created as usual.
func (s *Service) ImportBundleIncremental(ctx context.Context, zipPath string, opts IncrementalImportOptions) (protocol.BundleImportResult, error) {
	if err := ctx.Err(); err != nil {
		return protocol.BundleImportResult{}, err
	}
	plan, err := planBundleZip(zipPath)
	if err != nil {
		return protocol.BundleImportResult{}, err
	}
	defer plan.Close()

	format, err := detectBundleFormat(plan)
	if err != nil {
		return protocol.BundleImportResult{}, err
	}
	if format == "raw-live2d" {
		return s.ImportBundle(ctx, zipPath, opts.ImportOptions)
	}

	stageDir, err := os.MkdirTemp("", "muxiaokui-bundle-inc-")
	if err != nil {
		return protocol.BundleImportResult{}, fmt.Errorf("create bundle staging dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(stageDir) }()
	if _, err := plan.extractTo(ctx, stageDir); err != nil {
		return protocol.BundleImportResult{}, err
	}
	if format == "legacy-pack" {
		return s.importLegacyPackIncremental(ctx, zipPath, stageDir, opts)
	}

	var manifest protocol.BundleManifest
	if plan.hasManifest {
		raw, rErr := os.ReadFile(filepath.Join(stageDir, manifestFileName))
		if rErr != nil {
			return protocol.BundleImportResult{}, fmt.Errorf("read bundle.json: %w", rErr)
		}
		if len(raw) > maxBundleJSONBytes || json.Unmarshal(raw, &manifest) != nil {
			return protocol.BundleImportResult{}, fmt.Errorf("%w: bundle.json 解析失败", ErrInvalidBundle)
		}
	}
	folders := bundleFolders{
		live2d:    plan.hasLive2DFolder,
		persona:   plan.hasPersonaFolder,
		plugins:   plan.hasPluginsFolder,
		voicePack: plan.hasVoicePackFolder,
		minigames: plan.hasMinigamesFolder,
	}

	var validatedPersona *personaPayload
	if folders.persona {
		persona, pErr := readPersonaFromDir(filepath.Join(stageDir, protocol.BundleFolderDSHPersona))
		if pErr != nil {
			return protocol.BundleImportResult{}, pErr
		}
		validatedPersona = &persona
	}
	var validatedPluginCfg *protocol.BundlePluginConfig
	if folders.plugins {
		cfg, pErr := readPluginConfigFromDir(filepath.Join(stageDir, protocol.BundleFolderDSHPlugins))
		if pErr != nil {
			return protocol.BundleImportResult{}, pErr
		}
		validatedPluginCfg = &cfg
	}
	var validatedMinigameBindings []byte
	if folders.live2d {
		mbPath := filepath.Join(stageDir, protocol.BundleFolderLive2D, minigameBindingsFileName)
		if info, sErr := os.Stat(mbPath); sErr == nil {
			if info.IsDir() || info.Size() > maxBundleJSONBytes {
				return protocol.BundleImportResult{}, fmt.Errorf("%w: 小游戏绑定文件无效", ErrInvalidBundle)
			}
			mbRaw, rErr := os.ReadFile(mbPath)
			if rErr != nil {
				return protocol.BundleImportResult{}, fmt.Errorf("读取小游戏绑定文件失败: %w", rErr)
			}
			if vErr := minigame.ValidateCharacterBindingsJSON(mbRaw); vErr != nil {
				return protocol.BundleImportResult{}, fmt.Errorf("%w: %v", ErrInvalidBundle, vErr)
			}
			validatedMinigameBindings = mbRaw
		} else if !errors.Is(sErr, os.ErrNotExist) {
			return protocol.BundleImportResult{}, fmt.Errorf("检查小游戏绑定文件失败: %w", sErr)
		}
	}
	var stagedMinigames []stagedMinigameDir
	if folders.minigames {
		if s.minigames == nil {
			return protocol.BundleImportResult{}, fmt.Errorf("%w: 小游戏服务未初始化", ErrInvalidBundle)
		}
		mgList, mgErr := validateMinigamesFolder(filepath.Join(stageDir, protocol.BundleFolderMinigames))
		if mgErr != nil {
			return protocol.BundleImportResult{}, mgErr
		}
		stagedMinigames = mgList
	}

	// Validate target IDs for both voice-pack and Live2D before any preview/staging/mutation.
	var (
		resolvedLive2D resolvedLive2DTarget
		live2dModelSrc string
		resolvedPack   resolvedPackTarget
		vpDir          string
	)
	if folders.live2d {
		if s.live2d == nil {
			return protocol.BundleImportResult{}, fmt.Errorf("%w: Live2D 模型服务未初始化", ErrInvalidBundle)
		}
		live2dModelSrc = resolveBundleLive2DModelSrc(stageDir)
		resolvedLive2D = s.resolveIncomingLive2DTarget(ctx, opts.RequestedLive2DID, &manifest, live2dModelSrc)
		if resolvedLive2D.TargetID != "" {
			if vErr := s.live2d.ValidateModelID(resolvedLive2D.TargetID); vErr != nil {
				return protocol.BundleImportResult{}, vErr
			}
		}
	}
	if folders.voicePack {
		if s.packs == nil {
			return protocol.BundleImportResult{}, fmt.Errorf("%w: 语音包服务未初始化", ErrInvalidBundle)
		}
		if reqPack := strings.TrimSpace(opts.RequestedPackID); reqPack != "" {
			if err := s.packs.ValidatePackID(reqPack); err != nil {
				return protocol.BundleImportResult{}, err
			}
		}
		vpDir = filepath.Join(stageDir, protocol.BundleFolderVoicePack)
		resolvedPack = s.resolveIncomingPackTarget(opts.RequestedPackID, &manifest, vpDir)
	}

	sel := protocol.BundleSelection{}
	if opts.Selection == nil {
		preview, pErr := s.buildBundlePreview(ctx, stageDir, manifest, folders, opts.RequestedLive2DID, opts.RequestedPackID)
		if pErr != nil {
			return protocol.BundleImportResult{}, pErr
		}
		sel = defaultSelectionFromPreview(preview)
	} else {
		sel = *opts.Selection
		if selectionEmpty(sel) {
			return protocol.BundleImportResult{}, fmt.Errorf("%w: 请至少勾选一项要应用的新增或变更内容", ErrInvalidBundle)
		}
	}

	result := protocol.BundleImportResult{DetectedFormat: "bundle", Includes: []string{}}
	var summary protocol.BundleAppliedSummary
	var warnings []string
	var createdLive2DID, createdPackID string
	var createdMinigameIDs []string
	rollbackImported := func() {
		s.rollbackImportedAssets(&createdMinigameIDs, &createdPackID, &createdLive2DID)
	}

	emptyDomains := s.snapshotEmptyDomains(ctx, opts.ImportOptions)

	// 1. Voice pack: merge into an existing pack, otherwise create a new pack using the resolved target ID.
	if folders.voicePack {
		targetPackID := resolvedPack.TargetID
		if resolvedPack.Exists {
			applied, mErr := s.packs.MergeVoicePackFromDir(ctx, targetPackID, vpDir, sel)
			if mErr != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, mErr
			}
			mergeAppliedSummary(&summary, applied)
			if len(applied.VoiceGroups)+len(applied.VoiceSlots)+len(applied.VoiceLines) > 0 {
				result.Includes = append(result.Includes, protocol.BundleFolderVoicePack)
			}
			if view, vErr := s.findPackView(ctx, targetPackID); vErr == nil {
				result.VoicePack = &view
			}
		} else {
			reqPackID := strings.TrimSpace(opts.RequestedPackID)
			if reqPackID == "" && targetPackID != "" && s.packs.ValidatePackID(targetPackID) == nil {
				reqPackID = targetPackID
			}
			repackPath := filepath.Join(stageDir, "voice-pack-repack.zip")
			if err := zipDirectoryToFile(ctx, vpDir, repackPath); err != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, fmt.Errorf("repack voice-pack: %w", err)
			}
			packExisted := false
			if reqPackID != "" {
				if _, statErr := os.Lstat(filepath.Join(s.packs.PacksDir(), reqPackID)); statErr == nil {
					packExisted = true
				}
			}
			importedPack, impErr := s.packs.ImportPackZipWithOptions(ctx, repackPath, reqPackID, opts.OverwriteExisting)
			if impErr != nil {
				if errors.Is(impErr, pack.ErrPackAlreadyExists) && reqPackID != "" && !opts.OverwriteExisting {
					importedPack, impErr = s.packs.ImportPackZipWithOptions(ctx, repackPath, "", false)
					packExisted = false
				}
				if impErr != nil {
					rollbackImported()
					return protocol.BundleImportResult{}, impErr
				}
			}
			if !packExisted {
				createdPackID = importedPack.ID
			}
			result.VoicePack = &importedPack
			result.Includes = append(result.Includes, protocol.BundleFolderVoicePack)
		}
	}

	// 2. Live2D model + pet assets + rules (existing target merged incrementally; new target created whole).
	existingModelID := ""
	live2dApplied := false
	if folders.live2d {
		live2dRoot := filepath.Join(stageDir, protocol.BundleFolderLive2D)
		modelSrc := live2dModelSrc
		reqModelID := resolvedLive2D.TargetID
		name := strings.TrimSpace(opts.OverrideName)
		if name == "" && manifest.Live2D != nil {
			name = strings.TrimSpace(manifest.Live2D.Name)
		}
		desc := strings.TrimSpace(opts.OverrideDescription)
		if desc == "" && manifest.Live2D != nil {
			desc = strings.TrimSpace(manifest.Live2D.Description)
		}

		existingView := resolvedLive2D.ExistingView
		targetExists := resolvedLive2D.Exists

		if targetExists {
			existingModelID = existingView.ID
			if sel.Model {
				if _, iErr := s.live2d.ImportModelFromDir(ctx, modelSrc, existingModelID, name, desc, true); iErr != nil {
					rollbackImported()
					return protocol.BundleImportResult{}, iErr
				}
				summary.ModelUpdated = true
				live2dApplied = true
				existingView = applyBundledLive2DPrefs(ctx, s, live2dRoot, manifest, existingView, &warnings)
			}
			petAssetsSrc := filepath.Join(live2dRoot, "pet-assets")
			if info, sErr := os.Stat(petAssetsSrc); sErr == nil && info.IsDir() && s.petAssets != nil {
				charPetMgr, pErr := s.petAssets.ForCharacter(existingModelID)
				if pErr != nil {
					rollbackImported()
					return protocol.BundleImportResult{}, pErr
				}
				applied, mErr := charPetMgr.MergeCharacterAssetsFromDir(ctx, petAssetsSrc, sel)
				if mErr != nil {
					rollbackImported()
					return protocol.BundleImportResult{}, fmt.Errorf("增量合并角色素材失败: %w", mErr)
				}
				mergeAppliedSummary(&summary, applied)
				if len(applied.Items)+len(applied.Animations)+len(applied.Rules)+len(applied.StateVars)+len(applied.ItemCategories) > 0 {
					live2dApplied = true
				}
			}
		} else {
			importedModel, iErr := s.live2d.ImportModelFromDir(ctx, modelSrc, reqModelID, name, desc, opts.OverwriteExisting)
			if iErr != nil {
				if errors.Is(iErr, live2d.ErrModelAlreadyExists) && reqModelID != "" && !opts.OverwriteExisting {
					importedModel, iErr = s.live2d.ImportModelFromDir(ctx, modelSrc, "", name, desc, false)
				}
				if iErr != nil {
					rollbackImported()
					return protocol.BundleImportResult{}, iErr
				}
			}
			createdLive2DID = importedModel.ID
			importedModel = applyBundledLive2DPrefs(ctx, s, live2dRoot, manifest, importedModel, &warnings)
			petAssetsSrc := filepath.Join(live2dRoot, "pet-assets")
			if info, sErr := os.Stat(petAssetsSrc); sErr == nil && info.IsDir() && s.petAssets != nil {
				charPetMgr, pErr := s.petAssets.ForCharacter(importedModel.ID)
				if pErr != nil {
					rollbackImported()
					return protocol.BundleImportResult{}, pErr
				}
				if err := charPetMgr.ImportCharacterAssetsFromDir(ctx, petAssetsSrc); err != nil {
					rollbackImported()
					return protocol.BundleImportResult{}, fmt.Errorf("导入角色专属物品/演出/规则失败: %w", err)
				}
			}
			if len(validatedMinigameBindings) > 0 && s.minigames != nil {
				if err := s.minigames.ImportCharacterBindingsJSON(ctx, importedModel.ID, validatedMinigameBindings); err != nil {
					rollbackImported()
					if errors.Is(err, minigame.ErrInvalidParam) {
						return protocol.BundleImportResult{}, fmt.Errorf("%w: %v", ErrInvalidBundle, err)
					}
					return protocol.BundleImportResult{}, fmt.Errorf("导入角色专属小游戏绑定失败: %w", err)
				}
			}
			result.Live2D = &importedModel
			result.Includes = append(result.Includes, protocol.BundleFolderLive2D)
		}
	}

	// 3. Minigame bindings are merged after assets & voice pack so reference checks see final local state.
	if existingModelID != "" && len(sel.Bindings) > 0 && len(validatedMinigameBindings) > 0 && s.minigames != nil {
		appliedBindings, bErr := s.mergeSelectedBindings(ctx, existingModelID, validatedMinigameBindings, sel.Bindings, &summary, &warnings)
		if bErr != nil {
			rollbackImported()
			return protocol.BundleImportResult{}, bErr
		}
		if appliedBindings {
			live2dApplied = true
		}
	}
	if existingModelID != "" {
		if live2dApplied {
			result.Includes = append(result.Includes, protocol.BundleFolderLive2D)
		}
		if v, gErr := s.live2d.GetModelView(ctx, existingModelID); gErr == nil {
			result.Live2D = &v
		}
	}

	// 4. Private minigame packages selected for application (create new / overwrite existing).
	if len(stagedMinigames) > 0 {
		selMG := lowerKeySet(sel.Minigames)
		targetModelID := ""
		if result.Live2D != nil {
			targetModelID = result.Live2D.ID
		}
		for _, sg := range stagedMinigames {
			if !selMG[strings.ToLower(sg.ID)] {
				continue
			}
			_, _, exists, dErr := s.minigames.DescribeLocalGame(ctx, sg.ID)
			if dErr != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, dErr
			}
			if iErr := s.importMinigameFromDir(ctx, sg, targetModelID, exists, stageDir); iErr != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, fmt.Errorf("导入小游戏 %q 失败: %w", sg.ID, iErr)
			}
			if !exists {
				createdMinigameIDs = append(createdMinigameIDs, sg.ID)
			}
			summary.Minigames = append(summary.Minigames, sg.ID)
		}
		if len(summary.Minigames) > 0 {
			result.Includes = append(result.Includes, protocol.BundleFolderMinigames)
		}
	}

	// 5. DSH persona card.
	if validatedPersona != nil && sel.Persona {
		if s.personas == nil {
			warnings = append(warnings, "当前未启用 DSH 角色卡服务，已跳过角色卡导入")
		} else {
			staged, pErr := s.personas.ApplyOrStagePersona(ctx, validatedPersona.Name, validatedPersona.Content, opts.Activate || emptyDomains.persona)
			if pErr != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, pErr
			}
			result.PersonaName = validatedPersona.Name
			result.PersonaStaged = staged
			summary.PersonaApplied = true
			if staged {
				warnings = append(warnings, "DSH 尚未安装或启动，角色卡已暂存，安装启动 DSH 后会自动同步生效")
			}
		}
		result.Includes = append(result.Includes, protocol.BundleFolderDSHPersona)
	}

	// 6. DSH companion plugin configuration (dsh-plugins/).
	if validatedPluginCfg != nil && sel.Plugins {
		if s.plugins == nil {
			warnings = append(warnings, "当前未连接 DSH 插件配置服务，已跳过插件配置导入")
		} else {
			if pErr := s.plugins.ApplyPluginConfig(ctx, *validatedPluginCfg); pErr != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, pErr
			}
			summary.PluginsApplied = true
		}
		result.Includes = append(result.Includes, protocol.BundleFolderDSHPlugins)
	}

	s.applyDomainActivation(ctx, opts.ImportOptions, emptyDomains, &result)

	result.Warnings = append(result.Warnings, warnings...)
	result.Applied = &summary
	return result, nil
}
