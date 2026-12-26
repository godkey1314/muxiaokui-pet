package petassets

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

const (
	AnimationKindPoseOverride      = "pose_override"
	AnimationKindPropOverlay       = "prop_overlay"
	AnimationKindLive2DPerformance = "live2d_performance"

	MaxAnimationPropOverlays = 4
	maxLive2DPerfTokenRunes  = 128
)

func isLive2DPerformanceKind(kind string) bool {
	return strings.TrimSpace(kind) == AnimationKindLive2DPerformance
}

func isValidAnimationKind(kind string) bool {
	switch kind {
	case AnimationKindPoseOverride, AnimationKindPropOverlay, AnimationKindLive2DPerformance:
		return true
	default:
		return false
	}
}

func defaultPrefixForKind(kind string) string {
	switch kind {
	case AnimationKindPropOverlay:
		return "prop"
	case AnimationKindLive2DPerformance:
		return "live2d"
	default:
		return "pose"
	}
}

func boolPtr(v bool) *bool {
	return &v
}

func cloneBoolPtr(v *bool) *bool {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func cloneLive2DPerformanceSpec(spec *protocol.PetLive2DPerformanceSpec) *protocol.PetLive2DPerformanceSpec {
	if spec == nil {
		return nil
	}
	cp := *spec
	return &cp
}

func cloneStringSlice(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, len(items))
	copy(out, items)
	return out
}

func normalizeStageEffect(raw string) (string, error) {
	effect := strings.TrimSpace(raw)
	switch effect {
	case "", "none":
		return "", nil
	case "bounce", "shake", "head_wobble":
		return effect, nil
	default:
		return "", fmt.Errorf("%w: 不支持的舞台动效 %q（仅支持 none / bounce / shake / head_wobble）", ErrInvalidParam, effect)
	}
}

func normalizePropOverlayIDs(ids []string, selfID string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if !isValidAssetID(id) {
			return nil, fmt.Errorf("%w: 绑定特效贴纸 ID 非法 %q", ErrInvalidParam, id)
		}
		if selfID != "" && strings.EqualFold(id, selfID) {
			return nil, fmt.Errorf("%w: 演出不能将自身 %q 绑定为特效贴纸", ErrInvalidParam, id)
		}
		low := strings.ToLower(id)
		if _, dup := seen[low]; dup {
			continue
		}
		seen[low] = struct{}{}
		out = append(out, id)
		if len(out) > MaxAnimationPropOverlays {
			return nil, fmt.Errorf("%w: 单个演出最多绑定 %d 个特效贴纸", ErrInvalidParam, MaxAnimationPropOverlays)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func normalizeLive2DPerformanceSpec(spec *protocol.PetLive2DPerformanceSpec) (*protocol.PetLive2DPerformanceSpec, error) {
	if spec == nil {
		return nil, nil
	}
	expr := strings.TrimSpace(spec.Expression)
	motion := strings.TrimSpace(spec.MotionGroup)
	if utf8.RuneCountInString(expr) > maxLive2DPerfTokenRunes {
		return nil, fmt.Errorf("%w: Live2D 表情名称不能超过 %d 字符", ErrInvalidParam, maxLive2DPerfTokenRunes)
	}
	if utf8.RuneCountInString(motion) > maxLive2DPerfTokenRunes {
		return nil, fmt.Errorf("%w: Live2D 动作组名称不能超过 %d 字符", ErrInvalidParam, maxLive2DPerfTokenRunes)
	}
	loop := spec.MotionLoop && motion != ""
	if expr == "" && motion == "" {
		return nil, nil
	}
	return &protocol.PetLive2DPerformanceSpec{
		Expression:  expr,
		MotionGroup: motion,
		MotionLoop:  loop,
	}, nil
}

func validateAnimationPerformanceConfig(
	kind string,
	selfID string,
	live2d *protocol.PetLive2DPerformanceSpec,
	stageEffect string,
	propOverlayIDs []string,
	mirrorOnMove *bool,
) (*protocol.PetLive2DPerformanceSpec, string, []string, *bool, error) {
	normStage, err := normalizeStageEffect(stageEffect)
	if err != nil {
		return nil, "", nil, nil, err
	}
	normProps, err := normalizePropOverlayIDs(propOverlayIDs, selfID)
	if err != nil {
		return nil, "", nil, nil, err
	}

	switch kind {
	case AnimationKindLive2DPerformance:
		normLive2D, err := normalizeLive2DPerformanceSpec(live2d)
		if err != nil {
			return nil, "", nil, nil, err
		}
		hasVisual := (normLive2D != nil && (normLive2D.Expression != "" || normLive2D.MotionGroup != "")) ||
			normStage != "" || len(normProps) > 0
		if !hasVisual {
			return nil, "", nil, nil, fmt.Errorf("%w: Live2D 演出至少需配置表情、身体动作、舞台动效或绑定特效贴纸之一", ErrInvalidParam)
		}
		return normLive2D, normStage, normProps, nil, nil

	case AnimationKindPoseOverride:
		if live2d != nil {
			return nil, "", nil, nil, fmt.Errorf("%w: 2D 整身演出不支持配置 live2d 字段", ErrInvalidParam)
		}
		mirror := cloneBoolPtr(mirrorOnMove)
		if mirror == nil {
			mirror = boolPtr(true)
		}
		return nil, normStage, normProps, mirror, nil

	case AnimationKindPropOverlay:
		if live2d != nil {
			return nil, "", nil, nil, fmt.Errorf("%w: 特效贴纸不支持配置 live2d 字段", ErrInvalidParam)
		}
		if normStage != "" {
			return nil, "", nil, nil, fmt.Errorf("%w: 特效贴纸不支持配置舞台动效 stageEffect", ErrInvalidParam)
		}
		if len(normProps) > 0 {
			return nil, "", nil, nil, fmt.Errorf("%w: 特效贴纸不支持嵌套绑定 propOverlayIds", ErrInvalidParam)
		}
		return nil, "", nil, nil, nil

	default:
		return nil, "", nil, nil, fmt.Errorf("%w: 不支持的演出素材类型 %q", ErrInvalidParam, kind)
	}
}

func applyAnimationPerformanceUpdate(rec *animationRecord, req protocol.UpdatePetAnimationRequest) error {
	if req.Kind != nil {
		nextKind := strings.TrimSpace(*req.Kind)
		if isLive2DPerformanceKind(rec.Kind) != isLive2DPerformanceKind(nextKind) {
			return fmt.Errorf("%w: 不允许在有帧演出与 Live2D 演出之间直接转换类型", ErrInvalidParam)
		}
		rec.Kind = nextKind
	}

	live2d := rec.Live2D
	if req.Live2D != nil {
		live2d = req.Live2D
	}
	stageEffect := rec.StageEffect
	if req.StageEffect != nil {
		stageEffect = *req.StageEffect
	}
	propOverlayIDs := rec.PropOverlayIDs
	if req.PropOverlayIDs != nil {
		propOverlayIDs = *req.PropOverlayIDs
	}
	mirrorOnMove := rec.MirrorOnMove
	if req.MirrorOnMove != nil {
		mirrorOnMove = cloneBoolPtr(req.MirrorOnMove)
	}

	if rec.Kind == AnimationKindPropOverlay {
		if req.StageEffect == nil {
			stageEffect = ""
		}
		if req.PropOverlayIDs == nil {
			propOverlayIDs = nil
		}
		if req.MirrorOnMove == nil {
			mirrorOnMove = nil
		}
	}

	normLive2D, normStage, normProps, normMirror, err := validateAnimationPerformanceConfig(
		rec.Kind, rec.ID, live2d, stageEffect, propOverlayIDs, mirrorOnMove,
	)
	if err != nil {
		return err
	}
	rec.Live2D = normLive2D
	rec.StageEffect = normStage
	rec.PropOverlayIDs = normProps
	rec.MirrorOnMove = normMirror
	return nil
}

func applyAnimationViewPerformance(view *protocol.PetAnimationView, rec animationRecord) {
	switch view.Kind {
	case AnimationKindLive2DPerformance:
		view.Live2D = cloneLive2DPerformanceSpec(rec.Live2D)
		if eff, err := normalizeStageEffect(rec.StageEffect); err == nil {
			view.StageEffect = eff
		}
		view.PropOverlayIDs = cloneStringSlice(rec.PropOverlayIDs)
	case AnimationKindPoseOverride:
		if eff, err := normalizeStageEffect(rec.StageEffect); err == nil {
			view.StageEffect = eff
		}
		view.PropOverlayIDs = cloneStringSlice(rec.PropOverlayIDs)
		if rec.MirrorOnMove != nil {
			view.MirrorOnMove = cloneBoolPtr(rec.MirrorOnMove)
		} else {
			view.MirrorOnMove = boolPtr(true)
		}
	}
}

func normalizeImportedAnimationPerformance(rec *animationRecord) error {
	normLive2D, normStage, normProps, normMirror, err := validateAnimationPerformanceConfig(
		rec.Kind, rec.ID, rec.Live2D, rec.StageEffect, rec.PropOverlayIDs, rec.MirrorOnMove,
	)
	if err != nil {
		return err
	}
	rec.Live2D = normLive2D
	rec.StageEffect = normStage
	rec.PropOverlayIDs = normProps
	rec.MirrorOnMove = normMirror
	return nil
}

func (m *Manager) buildAnimationView(rec animationRecord) protocol.PetAnimationView {
	vTag := strings.TrimSpace(rec.VersionTag)
	if vTag == "" {
		vTag = "v1"
	}
	suffix := m.frameURLQuerySuffix()
	frames := make([]protocol.PetAssetFrameView, 0, len(rec.Frames))
	for _, f := range rec.Frames {
		frames = append(frames, protocol.PetAssetFrameView{
			Filename:  f.Filename,
			URL:       fmt.Sprintf("/api/pet/animations/%s/%s/%s%s", url.PathEscape(rec.ID), url.PathEscape(vTag), url.PathEscape(f.Filename), suffix),
			MimeType:  f.MimeType,
			Width:     f.Width,
			Height:    f.Height,
			SizeBytes: f.SizeBytes,
		})
	}
	fps := rec.FPS
	if fps < minFPS || fps > maxFPS {
		fps = defaultFPS
	}
	fadeMS := rec.FadeMS
	if fadeMS < minFadeMS || fadeMS > maxFadeMS {
		fadeMS = defaultFadeMS
	}
	kind := rec.Kind
	if !isValidAnimationKind(kind) {
		kind = AnimationKindPoseOverride
	}
	view := protocol.PetAnimationView{
		ID:          rec.ID,
		Name:        rec.Name,
		Description: rec.Description,
		Builtin:     rec.Builtin,
		Kind:        kind,
		FPS:         round2(fps),
		Loop:        rec.Loop,
		FadeMS:      fadeMS,
		Placement:   normalizeAnimationPlacement(rec.Placement),
		FrameCount:  len(frames),
		Frames:      frames,
		VersionTag:  vTag,
	}
	applyAnimationViewPerformance(&view, rec)
	return view
}

func prepareImportedAnimation(
	rec animationRecord,
	srcDir string,
	srcReal string,
	preserveBuiltinFlag bool,
	now time.Time,
) (animationRecord, []validatedFrame, bool, error) {
	kind := strings.TrimSpace(rec.Kind)
	if !isValidAnimationKind(kind) {
		kind = AnimationKindPoseOverride
	}
	var validated []validatedFrame
	var totalBytes int64
	if !isLive2DPerformanceKind(kind) {
		var uploads []UploadedFrame
		for _, f := range rec.Frames {
			fp, jErr := safeJoin(filepath.Join(srcDir, animationsDirName, rec.ID), f.Filename)
			if jErr != nil {
				return animationRecord{}, nil, false, fmt.Errorf("%w: 演出帧路径非法 %q", ErrInvalidAsset, f.Filename)
			}
			rf, eErr := filepath.EvalSymlinks(fp)
			if eErr != nil || !isSubpath(srcReal, rf) {
				return animationRecord{}, nil, false, fmt.Errorf("%w: 演出帧文件缺失或越界 %q", ErrInvalidAsset, f.Filename)
			}
			raw, rdErr := os.ReadFile(rf)
			if rdErr != nil {
				return animationRecord{}, nil, false, fmt.Errorf("read animation frame %s: %w", f.Filename, rdErr)
			}
			uploads = append(uploads, UploadedFrame{OrigFilename: f.Filename, Data: raw})
		}
		if len(uploads) == 0 {
			return animationRecord{}, nil, false, nil
		}
		var vErr error
		validated, totalBytes, vErr = validateUploadedFrames(uploads, MaxAnimationFrames, MaxAnimationFrameBytes, MaxAnimationTotalBytes, "演出", true)
		if vErr != nil {
			return animationRecord{}, nil, false, vErr
		}
	}
	fps := rec.FPS
	if fps < minFPS || fps > maxFPS {
		fps = defaultFPS
	}
	fadeMS := rec.FadeMS
	if fadeMS < minFadeMS || fadeMS > maxFadeMS {
		fadeMS = defaultFadeMS
	}
	cp := rec
	cp.Name = strings.TrimSpace(rec.Name)
	if cp.Name == "" {
		cp.Name = rec.ID
	}
	if utf8.RuneCountInString(cp.Name) > maxNameRunes {
		return animationRecord{}, nil, false, fmt.Errorf("%w: 演出 %q 名称超出 %d 字符上限", ErrInvalidParam, rec.ID, maxNameRunes)
	}
	cp.Description = strings.TrimSpace(rec.Description)
	if utf8.RuneCountInString(cp.Description) > maxDescriptionRunes {
		return animationRecord{}, nil, false, fmt.Errorf("%w: 演出 %q 简介超出 %d 字符上限", ErrInvalidParam, rec.ID, maxDescriptionRunes)
	}
	cp.Kind = kind
	cp.FPS = round2(fps)
	cp.FadeMS = fadeMS
	cp.Placement = normalizeAnimationPlacement(rec.Placement)
	if err := normalizeImportedAnimationPerformance(&cp); err != nil {
		return animationRecord{}, nil, false, err
	}
	if !preserveBuiltinFlag {
		cp.Builtin = false
	}
	cp.VersionTag = newVersionTag(now, totalBytes)
	cp.UpdatedAt = now.Format(time.RFC3339Nano)
	return cp, validated, true, nil
}
