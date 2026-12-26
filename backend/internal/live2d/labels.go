package live2d

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

const (
	settingLabelsPrefsKey = "live2d_labels_prefs_json"
	maxLabelsPerGroup     = 128
	maxLabelKeyRunes      = 128
	maxLabelValueRunes    = 64
)

func emptyModelLabels() protocol.Live2DModelLabels {
	return protocol.Live2DModelLabels{
		Expressions:  map[string]string{},
		MotionGroups: map[string]string{},
	}
}

func cloneModelLabels(src protocol.Live2DModelLabels) protocol.Live2DModelLabels {
	out := emptyModelLabels()
	for k, v := range src.Expressions {
		out.Expressions[k] = v
	}
	for k, v := range src.MotionGroups {
		out.MotionGroups[k] = v
	}
	return out
}

func labelsForModel(id string, all map[string]protocol.Live2DModelLabels) protocol.Live2DModelLabels {
	if saved, ok := all[id]; ok {
		return cloneModelLabels(saved)
	}
	return emptyModelLabels()
}

func normalizeLabelMap(raw map[string]string, groupName string) (map[string]string, error) {
	out := make(map[string]string, min(len(raw), maxLabelsPerGroup))
	for k, v := range raw {
		tk := strings.TrimSpace(k)
		if tk == "" || utf8.RuneCountInString(tk) > maxLabelKeyRunes {
			return nil, fmt.Errorf("%w: %s 键名需为 1~%d 字符", ErrInvalidDisplayParam, groupName, maxLabelKeyRunes)
		}
		tv := strings.TrimSpace(v)
		if tv == "" {
			continue
		}
		if utf8.RuneCountInString(tv) > maxLabelValueRunes {
			return nil, fmt.Errorf("%w: %s 备注不能超过 %d 字符", ErrInvalidDisplayParam, groupName, maxLabelValueRunes)
		}
		out[tk] = tv
		if len(out) > maxLabelsPerGroup {
			return nil, fmt.Errorf("%w: %s 标签数量不能超过 %d 项", ErrInvalidDisplayParam, groupName, maxLabelsPerGroup)
		}
	}
	return out, nil
}

func validateAndNormalizeModelLabels(req protocol.UpdateLive2DLabelsRequest) (protocol.Live2DModelLabels, error) {
	exprs, err := normalizeLabelMap(req.Expressions, "表情")
	if err != nil {
		return emptyModelLabels(), err
	}
	motions, err := normalizeLabelMap(req.MotionGroups, "动作")
	if err != nil {
		return emptyModelLabels(), err
	}
	return protocol.Live2DModelLabels{
		Expressions:  exprs,
		MotionGroups: motions,
	}, nil
}

// UpdateModelLabels persists custom expression & motion-group labels for an installed model
// (including the builtin muxiaokui model) and returns the updated model view.
func (m *Manager) UpdateModelLabels(ctx context.Context, modelID string, req protocol.UpdateLive2DLabelsRequest) (protocol.Live2DModelView, error) {
	id := strings.TrimSpace(modelID)
	if err := m.ValidateModelID(id); err != nil {
		return protocol.Live2DModelView{}, err
	}
	normalized, err := validateAndNormalizeModelLabels(req)
	if err != nil {
		return protocol.Live2DModelView{}, err
	}
	if _, err := m.prefs.RequireWriter(); err != nil {
		return protocol.Live2DModelView{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, err := m.resolveValidModelDirLocked(id); err != nil {
		return protocol.Live2DModelView{}, err
	}
	all, err := m.prefs.SaveModelLabels(ctx, id, normalized)
	if err != nil {
		return protocol.Live2DModelView{}, err
	}

	prefs := m.prefs.ReadDisplayPrefs(ctx)
	activeID := m.resolveEffectiveActiveIDLocked(ctx)
	return m.loadModelViewLocked(id, activeID, prefs, all)
}

// SetModelLabels persists normalized custom labels for an existing model ID (used by bundle import).
func (m *Manager) SetModelLabels(ctx context.Context, modelID string, labels protocol.Live2DModelLabels) error {
	_, err := m.UpdateModelLabels(ctx, modelID, protocol.UpdateLive2DLabelsRequest{
		Expressions:  labels.Expressions,
		MotionGroups: labels.MotionGroups,
	})
	return err
}
