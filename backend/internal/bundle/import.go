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

// ImportBundle automatically identifies and imports either a standard bundle ZIP
// (live2d/ + dsh-persona/ + dsh-plugins/ + voice-pack/ + minigames/), a raw external Live2D ZIP,
// or a legacy single pack ZIP.
func (s *Service) ImportBundle(ctx context.Context, zipPath string, opts ImportOptions) (protocol.BundleImportResult, error) {
	if err := ctx.Err(); err != nil {
		return protocol.BundleImportResult{}, err
	}
	plan, err := planBundleZip(zipPath)
	if err != nil {
		return protocol.BundleImportResult{}, err
	}
	defer plan.Close()
	hasManifest := plan.hasManifest
	hasLive2DFolder := plan.hasLive2DFolder
	hasPersonaFolder := plan.hasPersonaFolder
	hasVoicePackFolder := plan.hasVoicePackFolder
	hasMinigamesFolder := plan.hasMinigamesFolder
	hasPluginsFolder := plan.hasPluginsFolder
	hasRootModel3 := plan.hasRootModel3
	hasRootPackManifest := plan.hasRootPackManifest

	// Fallback 1: legacy standalone pack zip (root manifest.json without standard bundle folders).
	if !hasManifest && !hasLive2DFolder && !hasPersonaFolder && !hasMinigamesFolder && !hasPluginsFolder && hasRootPackManifest {
		if s.packs == nil {
			return protocol.BundleImportResult{}, fmt.Errorf("%w: 语音包服务未初始化", ErrInvalidBundle)
		}
		requestedPackID := strings.TrimSpace(opts.RequestedPackID)
		if requestedPackID == "" && opts.OverwriteExisting {
			if cand := readPlanRootPackManifestID(plan); strings.HasPrefix(cand, pack.PrivatePackPrefix) {
				requestedPackID = cand
			}
		}
		view, err := s.packs.ImportPackZipWithOptions(ctx, zipPath, requestedPackID, opts.OverwriteExisting)
		if err != nil {
			return protocol.BundleImportResult{}, err
		}
		if opts.Activate {
			if activeView, aErr := s.packs.SetActivePack(ctx, view.ID); aErr == nil {
				view = activeView
			}
		}
		return protocol.BundleImportResult{
			DetectedFormat: "legacy-pack",
			Includes:       []string{protocol.BundleFolderVoicePack},
			VoicePack:      &view,
		}, nil
	}

	// Fallback 2: raw external Live2D model zip (no bundle folders, contains *.model3.json).
	if !hasManifest && !hasLive2DFolder && !hasPersonaFolder && !hasVoicePackFolder && !hasMinigamesFolder && !hasPluginsFolder && hasRootModel3 {
		if s.live2d == nil {
			return protocol.BundleImportResult{}, fmt.Errorf("%w: Live2D 模型服务未初始化", ErrInvalidBundle)
		}
		view, err := s.live2d.ImportModelZip(ctx, zipPath, opts.RequestedLive2DID, opts.OverrideName, opts.OverrideDescription)
		if err != nil {
			return protocol.BundleImportResult{}, err
		}
		if opts.Activate {
			if activeView, aErr := s.live2d.SetActiveModel(ctx, view.ID); aErr == nil {
				view = activeView
			}
		}
		return protocol.BundleImportResult{
			DetectedFormat: "raw-live2d",
			Includes:       []string{protocol.BundleFolderLive2D},
			Live2D:         &view,
		}, nil
	}

	if !hasLive2DFolder && !hasPersonaFolder && !hasVoicePackFolder && !hasMinigamesFolder && !hasPluginsFolder {
		return protocol.BundleImportResult{}, fmt.Errorf("%w: 无法识别的压缩包内容（未检测到 live2d/、dsh-persona/、dsh-plugins/、voice-pack/、minigames/ 或 .model3.json）", ErrInvalidBundle)
	}

	// Standard unified bundle import.
	stageDir, err := os.MkdirTemp("", "muxiaokui-bundle-")
	if err != nil {
		return protocol.BundleImportResult{}, fmt.Errorf("create bundle staging dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	if _, err := plan.extractTo(ctx, stageDir); err != nil {
		return protocol.BundleImportResult{}, err
	}

	var manifest protocol.BundleManifest
	if hasManifest {
		raw, rErr := os.ReadFile(filepath.Join(stageDir, manifestFileName))
		if rErr != nil {
			return protocol.BundleImportResult{}, fmt.Errorf("read bundle.json: %w", rErr)
		}
		if len(raw) > maxBundleJSONBytes || json.Unmarshal(raw, &manifest) != nil {
			return protocol.BundleImportResult{}, fmt.Errorf("%w: bundle.json 解析失败", ErrInvalidBundle)
		}
	}

	// Pre-validate optional dsh-persona/ and live2d/minigame-bindings.json before committing any
	// on-disk module so malformed payloads never leave partial or half-overwritten character state.
	var validatedPersona *personaPayload
	if hasPersonaFolder {
		personaDir := filepath.Join(stageDir, protocol.BundleFolderDSHPersona)
		persona, pErr := readPersonaFromDir(personaDir)
		if pErr != nil {
			return protocol.BundleImportResult{}, pErr
		}
		validatedPersona = &persona
	}
	var validatedPluginCfg *protocol.BundlePluginConfig
	if hasPluginsFolder {
		cfg, pErr := readPluginConfigFromDir(filepath.Join(stageDir, protocol.BundleFolderDSHPlugins))
		if pErr != nil {
			return protocol.BundleImportResult{}, pErr
		}
		validatedPluginCfg = &cfg
	}
	var validatedMinigameBindings []byte
	if hasLive2DFolder {
		mbPath := filepath.Join(stageDir, protocol.BundleFolderLive2D, minigameBindingsFileName)
		if info, sErr := os.Stat(mbPath); sErr == nil {
			if info.IsDir() {
				return protocol.BundleImportResult{}, fmt.Errorf("%w: live2d/%s 不能是目录", ErrInvalidBundle, minigameBindingsFileName)
			}
			if info.Size() > maxBundleJSONBytes {
				return protocol.BundleImportResult{}, fmt.Errorf("%w: 小游戏绑定文件超出大小上限", ErrInvalidBundle)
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
	if hasMinigamesFolder {
		if s.minigames == nil {
			return protocol.BundleImportResult{}, fmt.Errorf("%w: 小游戏服务未初始化", ErrInvalidBundle)
		}
		mgList, mgErr := validateMinigamesFolder(filepath.Join(stageDir, protocol.BundleFolderMinigames))
		if mgErr != nil {
			return protocol.BundleImportResult{}, mgErr
		}
		for _, sg := range mgList {
			_, _, exists, dErr := s.minigames.DescribeLocalGame(ctx, sg.ID)
			if dErr != nil {
				return protocol.BundleImportResult{}, dErr
			}
			if exists && !opts.OverwriteExisting {
				return protocol.BundleImportResult{}, fmt.Errorf("%w: 小游戏 %q 已存在；如需更新请选择覆盖更新导入", ErrInvalidBundle, sg.ID)
			}
		}
		stagedMinigames = mgList
	}

	result := protocol.BundleImportResult{
		DetectedFormat: "bundle",
		Includes:       []string{},
	}

	// Track freshly created Live2D character / voice pack / minigames so later module failures can roll back cleanly.
	var createdLive2DID, createdPackID string
	var createdMinigameIDs []string
	rollbackImported := func() {
		s.rollbackImportedAssets(&createdMinigameIDs, &createdPackID, &createdLive2DID)
	}

	if hasLive2DFolder {
		if s.live2d == nil {
			return protocol.BundleImportResult{}, fmt.Errorf("%w: Live2D 模型服务未初始化", ErrInvalidBundle)
		}
		live2dRoot := filepath.Join(stageDir, protocol.BundleFolderLive2D)
		modelSrc := filepath.Join(live2dRoot, "model")
		if info, sErr := os.Stat(modelSrc); sErr != nil || !info.IsDir() {
			modelSrc = live2dRoot
		}

		reqModelID := strings.TrimSpace(opts.RequestedLive2DID)
		if reqModelID == "" && manifest.Live2D != nil {
			cand := strings.TrimSpace(manifest.Live2D.ID)
			if opts.AllowBuiltinTarget && strings.EqualFold(cand, live2d.DefaultModelID) {
				reqModelID = live2d.DefaultModelID
			} else if strings.HasPrefix(cand, live2d.PrivateModelPrefix) {
				reqModelID = cand
			}
		}
		existedBefore := false
		if reqModelID != "" {
			if _, gErr := s.live2d.GetModelView(ctx, reqModelID); gErr == nil {
				existedBefore = true
			}
		}
		name := strings.TrimSpace(opts.OverrideName)
		if name == "" && manifest.Live2D != nil {
			name = strings.TrimSpace(manifest.Live2D.Name)
		}
		desc := strings.TrimSpace(opts.OverrideDescription)
		if desc == "" && manifest.Live2D != nil {
			desc = strings.TrimSpace(manifest.Live2D.Description)
		}

		importedModel, err := s.live2d.ImportModelFromDir(
			ctx,
			modelSrc,
			reqModelID,
			name,
			desc,
			opts.OverwriteExisting,
			opts.AllowBuiltinTarget,
		)
		if err != nil {
			if errors.Is(err, live2d.ErrModelAlreadyExists) && reqModelID != "" && !opts.OverwriteExisting {
				existedBefore = false
				importedModel, err = s.live2d.ImportModelFromDir(
					ctx,
					modelSrc,
					"",
					name,
					desc,
					false,
					false,
				)
			}
			if err != nil {
				return protocol.BundleImportResult{}, err
			}
		}
		if !existedBefore && !importedModel.Builtin {
			createdLive2DID = importedModel.ID
		}

		importedModel = applyBundledLive2DPrefs(ctx, s, live2dRoot, manifest, importedModel, &result.Warnings)

		// Apply character-isolated pet assets & rules if bundled.
		petAssetsSrc := filepath.Join(live2dRoot, "pet-assets")
		if info, sErr := os.Stat(petAssetsSrc); sErr == nil && info.IsDir() && s.petAssets != nil {
			charPetMgr, pErr := s.petAssets.ForCharacter(importedModel.ID)
			if pErr != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, pErr
			}
			if err := charPetMgr.ImportCharacterAssetsFromDir(ctx, petAssetsSrc, opts.PreserveBuiltinFlag); err != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, fmt.Errorf("导入角色专属物品/演出/规则失败: %w", err)
			}
		}

		// Apply pre-validated character-scoped minigame companion bindings (backward-compatible with older bundles).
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

	if hasVoicePackFolder {
		if s.packs == nil {
			rollbackImported()
			return protocol.BundleImportResult{}, fmt.Errorf("%w: 语音包服务未初始化", ErrInvalidBundle)
		}
		vpDir := filepath.Join(stageDir, protocol.BundleFolderVoicePack)
		repackPath := filepath.Join(stageDir, "voice-pack-repack.zip")
		if err := zipDirectoryToFile(ctx, vpDir, repackPath); err != nil {
			rollbackImported()
			return protocol.BundleImportResult{}, fmt.Errorf("repack voice-pack: %w", err)
		}
		reqPackID := strings.TrimSpace(opts.RequestedPackID)
		if reqPackID == "" && opts.OverwriteExisting {
			cand := ""
			if manifest.VoicePack != nil {
				cand = strings.TrimSpace(manifest.VoicePack.ID)
			}
			if cand == "" {
				cand = readPackManifestMeta(vpDir).ID
			}
			if strings.HasPrefix(cand, pack.PrivatePackPrefix) {
				reqPackID = cand
			}
		}
		packExisted := false
		if reqPackID != "" {
			if err := s.packs.ValidateWritablePackID(reqPackID); err != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, err
			}
			if _, statErr := os.Lstat(filepath.Join(s.packs.PacksDir(), reqPackID)); statErr == nil {
				packExisted = true
			}
		}
		importedPack, err := s.packs.ImportPackZipWithOptions(ctx, repackPath, reqPackID, opts.OverwriteExisting)
		if err != nil {
			if errors.Is(err, pack.ErrPackAlreadyExists) && reqPackID != "" && !opts.OverwriteExisting {
				importedPack, err = s.packs.ImportPackZipWithOptions(ctx, repackPath, "", false)
				packExisted = false
			}
			if err != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, err
			}
		}
		if !packExisted {
			createdPackID = importedPack.ID
		}
		result.VoicePack = &importedPack
		result.Includes = append(result.Includes, protocol.BundleFolderVoicePack)
	}

	if len(stagedMinigames) > 0 {
		targetModelID := ""
		if result.Live2D != nil {
			targetModelID = result.Live2D.ID
		}
		for _, sg := range stagedMinigames {
			_, _, exists, dErr := s.minigames.DescribeLocalGame(ctx, sg.ID)
			if dErr != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, dErr
			}
			if exists && !opts.OverwriteExisting {
				rollbackImported()
				return protocol.BundleImportResult{}, fmt.Errorf("%w: 小游戏 %q 已存在；如需更新请选择覆盖更新导入", ErrInvalidBundle, sg.ID)
			}
			if iErr := s.importMinigameFromDir(ctx, sg, targetModelID, opts.OverwriteExisting, stageDir); iErr != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, fmt.Errorf("导入小游戏 %q 失败: %w", sg.ID, iErr)
			}
			if !exists {
				createdMinigameIDs = append(createdMinigameIDs, sg.ID)
			}
		}
		result.Includes = append(result.Includes, protocol.BundleFolderMinigames)
	}

	if validatedPersona != nil {
		if s.personas == nil {
			result.Warnings = append(result.Warnings, "当前未启用 DSH 角色卡服务，已跳过角色卡导入")
		} else {
			staged, err := s.personas.ApplyOrStagePersona(ctx, validatedPersona.Name, validatedPersona.Content, opts.Activate)
			if err != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, err
			}
			result.PersonaName = validatedPersona.Name
			result.PersonaStaged = staged
			if staged {
				result.Warnings = append(result.Warnings, "DSH 尚未安装或启动，角色卡已暂存，安装启动 DSH 后会自动同步生效")
			}
		}
		result.Includes = append(result.Includes, protocol.BundleFolderDSHPersona)
	}

	if validatedPluginCfg != nil {
		if s.plugins == nil {
			result.Warnings = append(result.Warnings, "当前未连接 DSH 插件配置服务，已跳过插件配置导入")
		} else {
			if err := s.plugins.ApplyPluginConfig(ctx, *validatedPluginCfg); err != nil {
				rollbackImported()
				return protocol.BundleImportResult{}, err
			}
		}
		result.Includes = append(result.Includes, protocol.BundleFolderDSHPlugins)
	}

	// Activate imported modules only after every module in the bundle succeeded.
	if opts.Activate {
		if result.Live2D != nil && s.live2d != nil {
			if activeView, aErr := s.live2d.SetActiveModel(ctx, result.Live2D.ID); aErr == nil {
				result.Live2D = &activeView
			}
		}
		if result.VoicePack != nil && s.packs != nil {
			if activePack, aErr := s.packs.SetActivePack(ctx, result.VoicePack.ID); aErr == nil {
				result.VoicePack = &activePack
			}
		}
	}

	return result, nil
}

func (s *Service) rollbackImportedAssets(createdMinigameIDs *[]string, createdPackID, createdLive2DID *string) {
	var minigameIDs []string
	if createdMinigameIDs != nil {
		minigameIDs = *createdMinigameIDs
	}
	packID := ""
	if createdPackID != nil {
		packID = *createdPackID
	}
	live2dID := ""
	if createdLive2DID != nil {
		live2dID = *createdLive2DID
	}

	minigameCount := len(minigameIDs)
	hadPack := packID != ""
	hadLive2D := live2dID != ""
	if minigameCount == 0 && !hadPack && !hadLive2D {
		return
	}
	s.logger.Warn("bundle import rollback started",
		"live2dId", live2dID,
		"packId", packID,
		"minigameIds", minigameIDs,
	)
	failedSteps := 0
	for i := len(minigameIDs) - 1; i >= 0; i-- {
		gameID := minigameIDs[i]
		if s.minigames != nil {
			if _, delErr := s.minigames.DeleteGame(context.Background(), gameID); delErr != nil {
				failedSteps++
				s.logger.Warn("rollback minigame failed", "gameId", gameID, "error", delErr)
			}
		}
	}
	if createdMinigameIDs != nil {
		*createdMinigameIDs = nil
	}
	if packID != "" {
		if s.packs != nil {
			if _, delErr := s.packs.DeletePack(context.Background(), packID); delErr != nil {
				failedSteps++
				s.logger.Warn("rollback voice pack failed", "packId", packID, "error", delErr)
			}
		}
		if createdPackID != nil {
			*createdPackID = ""
		}
	}
	if live2dID != "" {
		if s.minigames != nil {
			if delErr := s.minigames.DeleteCharacterBindings(context.Background(), live2dID); delErr != nil {
				failedSteps++
				s.logger.Warn("rollback minigame character bindings failed", "modelId", live2dID, "error", delErr)
			}
		}
		if s.petAssets != nil {
			if delErr := s.petAssets.DeleteCharacter(context.Background(), live2dID); delErr != nil {
				failedSteps++
				s.logger.Warn("rollback pet assets failed", "modelId", live2dID, "error", delErr)
			}
		}
		if s.live2d != nil {
			if _, delErr := s.live2d.DeleteModel(context.Background(), live2dID); delErr != nil {
				failedSteps++
				s.logger.Warn("rollback live2d model failed", "modelId", live2dID, "error", delErr)
			}
		}
		if createdLive2DID != nil {
			*createdLive2DID = ""
		}
	}
	s.logger.Warn("bundle import rollback finished",
		"rolledBackMinigames", minigameCount,
		"rolledBackPack", hadPack,
		"rolledBackLive2D", hadLive2D,
		"failedSteps", failedSteps,
	)
}
