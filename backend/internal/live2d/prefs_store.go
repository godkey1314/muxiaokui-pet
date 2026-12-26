package live2d

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

// prefsStore encapsulates SQLite app_settings persistence for Live2D active model ID,
// display framing configs, and per-model expression/motion labels without depending on Manager.
// It carries no internal mutex; callers must hold Manager.mu to serialize read-modify-write sequences.
type prefsStore struct {
	settings SettingReader
}

func newPrefsStore(settings SettingReader) *prefsStore {
	return &prefsStore{settings: settings}
}

func (s *prefsStore) RequireWriter() (SettingWriter, error) {
	if s == nil {
		return nil, ErrSettingsReadOnly
	}
	writer, ok := s.settings.(SettingWriter)
	if !ok || writer == nil {
		return nil, ErrSettingsReadOnly
	}
	return writer, nil
}

func (s *prefsStore) ActiveModelID(ctx context.Context) string {
	if s != nil && s.settings != nil {
		if val, ok, err := s.settings.GetSetting(ctx, settingActiveLive2DID); err == nil && ok {
			trimmed := strings.TrimSpace(val)
			if isValidModelID(trimmed) {
				return trimmed
			}
		}
	}
	return DefaultModelID
}

func (s *prefsStore) SetActiveModelID(ctx context.Context, id string) error {
	writer, err := s.RequireWriter()
	if err != nil {
		return err
	}
	return writer.SetSetting(ctx, settingActiveLive2DID, id)
}

func (s *prefsStore) TrySetActiveModelID(ctx context.Context, id string) error {
	writer, err := s.RequireWriter()
	if err != nil {
		return nil
	}
	return writer.SetSetting(ctx, settingActiveLive2DID, id)
}

func (s *prefsStore) ReadDisplayPrefs(ctx context.Context) map[string]protocol.Live2DDisplayConfig {
	out := make(map[string]protocol.Live2DDisplayConfig)
	if s == nil || s.settings == nil {
		return out
	}
	raw, ok, err := s.settings.GetSetting(ctx, settingDisplayPrefsKey)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return out
	}
	var parsed map[string]protocol.Live2DDisplayConfig
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return out
	}
	for k, v := range parsed {
		if isValidModelID(k) {
			out[k] = normalizeDisplayConfig(v)
		}
	}
	return out
}

func (s *prefsStore) SaveDisplayPref(ctx context.Context, id string, display protocol.Live2DDisplayConfig) (map[string]protocol.Live2DDisplayConfig, error) {
	writer, err := s.RequireWriter()
	if err != nil {
		return nil, err
	}
	prefs := s.ReadDisplayPrefs(ctx)
	prefs[id] = normalizeDisplayConfig(display)
	raw, err := json.Marshal(prefs)
	if err != nil {
		return nil, fmt.Errorf("marshal display prefs: %w", err)
	}
	if err := writer.SetSetting(ctx, settingDisplayPrefsKey, string(raw)); err != nil {
		return nil, fmt.Errorf("persist live2d display prefs: %w", err)
	}
	return prefs, nil
}

func (s *prefsStore) DeleteDisplayPrefBestEffort(ctx context.Context, id string) {
	prefs := s.ReadDisplayPrefs(ctx)
	if _, existed := prefs[id]; !existed {
		return
	}
	delete(prefs, id)
	if writer, err := s.RequireWriter(); err == nil {
		if raw, mErr := json.Marshal(prefs); mErr == nil {
			_ = writer.SetSetting(ctx, settingDisplayPrefsKey, string(raw))
		}
	}
}

func (s *prefsStore) ReadLabelsPrefsStrict(ctx context.Context) (map[string]protocol.Live2DModelLabels, error) {
	out := make(map[string]protocol.Live2DModelLabels)
	if s == nil || s.settings == nil {
		return out, nil
	}
	raw, ok, err := s.settings.GetSetting(ctx, settingLabelsPrefsKey)
	if err != nil {
		return nil, fmt.Errorf("read live2d labels prefs: %w", err)
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return out, nil
	}
	var parsed map[string]protocol.Live2DModelLabels
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, fmt.Errorf("decode live2d labels prefs: %w", err)
	}
	for k, v := range parsed {
		if !isValidModelID(k) {
			continue
		}
		normalized, nErr := validateAndNormalizeModelLabels(protocol.UpdateLive2DLabelsRequest{
			Expressions:  v.Expressions,
			MotionGroups: v.MotionGroups,
		})
		if nErr != nil {
			continue
		}
		out[k] = normalized
	}
	return out, nil
}

func (s *prefsStore) ReadLabelsPrefs(ctx context.Context) map[string]protocol.Live2DModelLabels {
	all, err := s.ReadLabelsPrefsStrict(ctx)
	if err != nil {
		return make(map[string]protocol.Live2DModelLabels)
	}
	return all
}

func (s *prefsStore) writeLabelsPrefs(ctx context.Context, all map[string]protocol.Live2DModelLabels) error {
	writer, err := s.RequireWriter()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(all)
	if err != nil {
		return fmt.Errorf("marshal live2d labels prefs: %w", err)
	}
	if err := writer.SetSetting(ctx, settingLabelsPrefsKey, string(raw)); err != nil {
		return fmt.Errorf("persist live2d labels prefs: %w", err)
	}
	return nil
}

func (s *prefsStore) SaveModelLabels(ctx context.Context, id string, normalized protocol.Live2DModelLabels) (map[string]protocol.Live2DModelLabels, error) {
	if _, err := s.RequireWriter(); err != nil {
		return nil, err
	}
	all, err := s.ReadLabelsPrefsStrict(ctx)
	if err != nil {
		return nil, err
	}
	if len(normalized.Expressions) == 0 && len(normalized.MotionGroups) == 0 {
		delete(all, id)
	} else {
		all[id] = normalized
	}
	if err := s.writeLabelsPrefs(ctx, all); err != nil {
		return nil, err
	}
	return all, nil
}

func (s *prefsStore) DeleteModelLabelsBestEffort(ctx context.Context, id string) {
	all, err := s.ReadLabelsPrefsStrict(ctx)
	if err != nil {
		return
	}
	if _, existed := all[id]; !existed {
		return
	}
	delete(all, id)
	_ = s.writeLabelsPrefs(ctx, all)
}
