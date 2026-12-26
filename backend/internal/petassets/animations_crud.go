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

func (m *Manager) ListAnimations(ctx context.Context) (protocol.PetAnimationListResponse, error) {
	if err := ctx.Err(); err != nil {
		return protocol.PetAnimationListResponse{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	cat, err := m.loadCatalogLocked()
	if err != nil {
		return protocol.PetAnimationListResponse{}, err
	}
	items := make([]protocol.PetAnimationView, 0, len(cat.Animations))
	for _, rec := range cat.Animations {
		if !isValidAssetID(rec.ID) {
			continue
		}
		items = append(items, m.buildAnimationView(rec))
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Builtin != items[j].Builtin {
			return items[i].Builtin
		}
		return items[i].ID < items[j].ID
	})
	return protocol.PetAnimationListResponse{
		PetAssetsDir: m.rootDir,
		Items:        items,
	}, nil
}

func (m *Manager) CreateAnimation(ctx context.Context, input CreateAnimationInput) (protocol.PetAnimationView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.PetAnimationView{}, err
	}
	if reqID := strings.TrimSpace(input.ID); reqID != "" {
		if err := m.ValidateAssetID(reqID); err != nil {
			return protocol.PetAnimationView{}, err
		}
	}
	kind := strings.TrimSpace(input.Kind)
	if kind == "" {
		kind = "pose_override"
	}
	if !isValidAnimationKind(kind) {
		return protocol.PetAnimationView{}, fmt.Errorf("%w: 不支持的演出素材类型 %q（仅支持 pose_override / prop_overlay / live2d_performance）", ErrInvalidParam, kind)
	}

	var validated []validatedFrame
	var totalBytes int64
	if isLive2DPerformanceKind(kind) {
		if len(input.Frames) > 0 {
			return protocol.PetAnimationView{}, fmt.Errorf("%w: Live2D 演出为纯参数配置，不支持上传图片/视频帧", ErrInvalidParam)
		}
	} else {
		var vErr error
		validated, totalBytes, vErr = validateUploadedFrames(input.Frames, MaxAnimationFrames, MaxAnimationFrameBytes, MaxAnimationTotalBytes, "动画", true)
		if vErr != nil {
			return protocol.PetAnimationView{}, vErr
		}
	}

	name := strings.TrimSpace(input.Name)
	if name == "" && len(input.Frames) > 0 {
		name = inferNameFromFilename(input.Frames[0].OrigFilename, "未命名扩展动画")
	}
	if err := validateTextLengths(name, input.Description); err != nil {
		return protocol.PetAnimationView{}, err
	}

	fps := defaultFPS
	if input.FPS != nil {
		if err := validateFPS(*input.FPS); err != nil {
			return protocol.PetAnimationView{}, err
		}
		fps = round2(*input.FPS)
	}
	loop := true
	if input.Loop != nil {
		loop = *input.Loop
	}
	fadeMS := defaultFadeMS
	if input.FadeMS != nil {
		if err := validateFadeMS(*input.FadeMS); err != nil {
			return protocol.PetAnimationView{}, err
		}
		fadeMS = *input.FadeMS
	}
	placement := DefaultAnimationPlacement()
	if input.Placement != nil {
		if err := validateAnimationPlacement(*input.Placement); err != nil {
			return protocol.PetAnimationView{}, err
		}
		placement = normalizeAnimationPlacement(*input.Placement)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.ensureRootStructureLocked(animationsDirName); err != nil {
		return protocol.PetAnimationView{}, err
	}
	cat, err := m.loadCatalogLocked()
	if err != nil {
		return protocol.PetAnimationView{}, err
	}

	existingIDs := make(map[string]struct{}, len(cat.Animations))
	for _, item := range cat.Animations {
		existingIDs[strings.ToLower(item.ID)] = struct{}{}
	}
	animRoot := filepath.Join(m.rootDir, animationsDirName)
	targetID, err := resolveNewAssetID(animRoot, existingIDs, input.ID, name, defaultPrefixForKind(kind))
	if err != nil {
		return protocol.PetAnimationView{}, err
	}
	normLive2D, normStage, normProps, normMirror, perfErr := validateAnimationPerformanceConfig(
		kind, targetID, input.Live2D, input.StageEffect, input.PropOverlayIDs, input.MirrorOnMove,
	)
	if perfErr != nil {
		return protocol.PetAnimationView{}, perfErr
	}

	var (
		frameRecords []assetFrameRecord
		targetDir    string
	)
	if isLive2DPerformanceKind(kind) {
		frameRecords = []assetFrameRecord{}
	} else {
		stageDir, err := m.createStagingDirLocked("anim-")
		if err != nil {
			return protocol.PetAnimationView{}, err
		}
		defer func() { _ = os.RemoveAll(stageDir) }()
		stagedAnimDir := filepath.Join(stageDir, targetID)
		frameRecords, err = writeStagedFrames(stagedAnimDir, validated)
		if err != nil {
			return protocol.PetAnimationView{}, err
		}
		targetDir, err = safeJoin(animRoot, targetID)
		if err != nil {
			return protocol.PetAnimationView{}, fmt.Errorf("%w: %w", ErrInvalidAssetID, err)
		}
		if _, statErr := os.Lstat(targetDir); statErr == nil {
			return protocol.PetAnimationView{}, fmt.Errorf("%w: %s", ErrAssetAlreadyExists, targetID)
		}
		if err := fsutil.RenameWithRetry(stagedAnimDir, targetDir); err != nil {
			return protocol.PetAnimationView{}, fmt.Errorf("commit animation dir: %w", err)
		}
	}

	now := time.Now().UTC()
	rec := animationRecord{
		ID:             targetID,
		Name:           name,
		Description:    strings.TrimSpace(input.Description),
		Builtin:        false,
		Kind:           kind,
		FPS:            fps,
		Loop:           loop,
		FadeMS:         fadeMS,
		Placement:      placement,
		Live2D:         normLive2D,
		StageEffect:    normStage,
		PropOverlayIDs: normProps,
		MirrorOnMove:   normMirror,
		Frames:         frameRecords,
		VersionTag:     newVersionTag(now, totalBytes),
		UpdatedAt:      now.Format(time.RFC3339Nano),
	}
	cat.Animations = append(cat.Animations, rec)
	if err := m.writeCatalogAtomicLocked(cat); err != nil {
		if targetDir != "" {
			_ = os.RemoveAll(targetDir)
		}
		return protocol.PetAnimationView{}, err
	}
	return m.buildAnimationView(rec), nil
}

func (m *Manager) UpdateAnimation(ctx context.Context, id string, req protocol.UpdatePetAnimationRequest) (protocol.PetAnimationView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.PetAnimationView{}, err
	}
	cleanID := strings.TrimSpace(id)
	if err := m.ValidateAssetID(cleanID); err != nil {
		return protocol.PetAnimationView{}, err
	}
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" || utf8.RuneCountInString(trimmed) > maxNameRunes {
			return protocol.PetAnimationView{}, fmt.Errorf("%w: 素材名称需为 1~%d 字符", ErrInvalidParam, maxNameRunes)
		}
	}
	if req.Description != nil {
		if utf8.RuneCountInString(strings.TrimSpace(*req.Description)) > maxDescriptionRunes {
			return protocol.PetAnimationView{}, fmt.Errorf("%w: 素材简介不能超过 %d 字符", ErrInvalidParam, maxDescriptionRunes)
		}
	}
	if req.Kind != nil && !isValidAnimationKind(strings.TrimSpace(*req.Kind)) {
		return protocol.PetAnimationView{}, fmt.Errorf("%w: 不支持的素材类型 %q", ErrInvalidParam, *req.Kind)
	}
	if req.FPS != nil {
		if err := validateFPS(*req.FPS); err != nil {
			return protocol.PetAnimationView{}, err
		}
	}
	if req.FadeMS != nil {
		if err := validateFadeMS(*req.FadeMS); err != nil {
			return protocol.PetAnimationView{}, err
		}
	}
	var normPlacement *protocol.PetAnimationPlacement
	if req.Placement != nil {
		if err := validateAnimationPlacement(*req.Placement); err != nil {
			return protocol.PetAnimationView{}, err
		}
		p := normalizeAnimationPlacement(*req.Placement)
		normPlacement = &p
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	cat, err := m.loadCatalogLocked()
	if err != nil {
		return protocol.PetAnimationView{}, err
	}
	idx := findAnimationIndex(cat.Animations, cleanID)
	if idx < 0 {
		return protocol.PetAnimationView{}, fmt.Errorf("%w: %s", ErrAssetNotFound, cleanID)
	}

	rec := cat.Animations[idx]
	if req.Name != nil {
		rec.Name = strings.TrimSpace(*req.Name)
	}
	if req.Description != nil {
		rec.Description = strings.TrimSpace(*req.Description)
	}
	if err := applyAnimationPerformanceUpdate(&rec, req); err != nil {
		return protocol.PetAnimationView{}, err
	}
	if req.FPS != nil {
		rec.FPS = round2(*req.FPS)
	}
	if req.Loop != nil {
		rec.Loop = *req.Loop
	}
	if req.FadeMS != nil {
		rec.FadeMS = *req.FadeMS
	}
	if normPlacement != nil {
		rec.Placement = *normPlacement
	}
	rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	cat.Animations[idx] = rec

	if err := m.writeCatalogAtomicLocked(cat); err != nil {
		return protocol.PetAnimationView{}, err
	}
	return m.buildAnimationView(rec), nil
}

func (m *Manager) ReplaceAnimationFrames(ctx context.Context, id string, frames []UploadedFrame) (protocol.PetAnimationView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.PetAnimationView{}, err
	}
	cleanID := strings.TrimSpace(id)
	if err := m.ValidateAssetID(cleanID); err != nil {
		return protocol.PetAnimationView{}, err
	}
	validated, totalBytes, err := validateUploadedFrames(frames, MaxAnimationFrames, MaxAnimationFrameBytes, MaxAnimationTotalBytes, "动画", true)
	if err != nil {
		return protocol.PetAnimationView{}, err
	}

	var oldTrashStageDir string
	m.mu.Lock()
	if err := m.ensureRootStructureLocked(animationsDirName); err != nil {
		m.mu.Unlock()
		return protocol.PetAnimationView{}, err
	}
	cat, err := m.loadCatalogLocked()
	if err != nil {
		m.mu.Unlock()
		return protocol.PetAnimationView{}, err
	}
	idx := findAnimationIndex(cat.Animations, cleanID)
	if idx < 0 {
		m.mu.Unlock()
		return protocol.PetAnimationView{}, fmt.Errorf("%w: %s", ErrAssetNotFound, cleanID)
	}

	rec := cat.Animations[idx]
	if isLive2DPerformanceKind(rec.Kind) {
		m.mu.Unlock()
		return protocol.PetAnimationView{}, fmt.Errorf("%w: Live2D 演出为纯参数配置，不支持上传图片/视频帧", ErrInvalidParam)
	}
	frameRecords, trashDir, rollback, swapErr := m.replaceAssetFramesLocked(animationsDirName, rec.ID, "anim-replace-", validated)
	if swapErr != nil {
		m.mu.Unlock()
		return protocol.PetAnimationView{}, swapErr
	}
	oldTrashStageDir = trashDir

	now := time.Now().UTC()
	rec.Frames = frameRecords
	rec.VersionTag = newVersionTag(now, totalBytes)
	rec.UpdatedAt = now.Format(time.RFC3339Nano)
	cat.Animations[idx] = rec

	if err := m.writeCatalogAtomicLocked(cat); err != nil {
		if rbErr := rollback(); rbErr != nil {
			m.mu.Unlock()
			return protocol.PetAnimationView{}, fmt.Errorf("persist catalog (%w) and rollback failed (%v); backup preserved", err, rbErr)
		}
		m.mu.Unlock()
		return protocol.PetAnimationView{}, err
	}
	m.mu.Unlock()

	if oldTrashStageDir != "" {
		_ = os.RemoveAll(oldTrashStageDir)
	}
	return m.buildAnimationView(rec), nil
}

func (m *Manager) DeleteAnimation(ctx context.Context, id string) (protocol.PetAssetDeleteResponse, error) {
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
	idx := findAnimationIndex(cat.Animations, cleanID)
	if idx < 0 {
		m.mu.Unlock()
		return protocol.PetAssetDeleteResponse{}, fmt.Errorf("%w: %s", ErrAssetNotFound, cleanID)
	}
	if cat.Animations[idx].Builtin {
		m.mu.Unlock()
		return protocol.PetAssetDeleteResponse{}, fmt.Errorf("%w: 内置扩展动画 %s 仅支持调整参数，禁止删除", ErrBuiltinReadOnly, cleanID)
	}

	animDir, trashAssetDir, stageDir, moved, moveErr := m.stageDeleteAssetDirLocked(animationsDirName, cat.Animations[idx].ID)
	if moveErr != nil {
		m.mu.Unlock()
		return protocol.PetAssetDeleteResponse{}, moveErr
	}
	trashPath = stageDir

	deletedID := cat.Animations[idx].ID
	cat.Animations = append(cat.Animations[:idx], cat.Animations[idx+1:]...)
	if err := m.writeCatalogAtomicLocked(cat); err != nil {
		if moved {
			if rbErr := restoreOrPreserveDir(trashAssetDir, animDir, stageDir, "delete-anim-"+deletedID); rbErr != nil {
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

func findAnimationIndex(items []animationRecord, id string) int {
	for i := range items {
		if strings.EqualFold(items[i].ID, id) {
			return i
		}
	}
	return -1
}
