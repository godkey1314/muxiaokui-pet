package minigame

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
)

// settingsStore encapsulates SQLite app_settings JSON persistence for minigame enabled flags,
// high-score records, per-character companion bindings, and per-game host state without depending on Manager.
// It carries no internal mutex; callers must hold Manager.mu to serialize read-modify-write sequences.
type settingsStore struct {
	settings SettingReader
}

func newSettingsStore(settings SettingReader) *settingsStore {
	return &settingsStore{settings: settings}
}

func (s *settingsStore) HasBackend() bool {
	return s != nil && s.settings != nil
}

func (s *settingsStore) RequireWriter() (SettingWriter, error) {
	if s == nil {
		return nil, ErrSettingsReadOnly
	}
	writer, ok := s.settings.(SettingWriter)
	if !ok || writer == nil {
		return nil, ErrSettingsReadOnly
	}
	return writer, nil
}

func (s *settingsStore) writeJSONSetting(ctx context.Context, writer SettingWriter, key string, val any) error {
	raw, err := json.Marshal(val)
	if err != nil {
		return err
	}
	return writer.SetSetting(ctx, key, string(raw))
}

func (s *settingsStore) ReadEnabledMap(ctx context.Context) (map[string]bool, error) {
	out := make(map[string]bool)
	if !s.HasBackend() {
		return out, nil
	}
	raw, ok, err := s.settings.GetSetting(ctx, settingEnabledMapKey)
	if err != nil {
		return nil, fmt.Errorf("read minigame enabled map: %w", err)
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("decode minigame enabled map: %w", err)
	}
	if out == nil {
		return nil, fmt.Errorf("decode minigame enabled map: unexpected JSON null")
	}
	return out, nil
}

func (s *settingsStore) WriteEnabledMap(ctx context.Context, enabledMap map[string]bool) error {
	writer, err := s.RequireWriter()
	if err != nil {
		return err
	}
	return s.writeJSONSetting(ctx, writer, settingEnabledMapKey, enabledMap)
}

func (s *settingsStore) ReadRecordsMap(ctx context.Context) (map[string]protocol.MinigameRecordView, error) {
	out := make(map[string]protocol.MinigameRecordView)
	if !s.HasBackend() {
		return out, nil
	}
	raw, ok, err := s.settings.GetSetting(ctx, settingRecordsKey)
	if err != nil {
		return nil, fmt.Errorf("read minigame records: %w", err)
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("decode minigame records: %w", err)
	}
	if out == nil {
		return nil, fmt.Errorf("decode minigame records: unexpected JSON null")
	}
	return out, nil
}

func (s *settingsStore) WriteRecordsMap(ctx context.Context, records map[string]protocol.MinigameRecordView) error {
	writer, err := s.RequireWriter()
	if err != nil {
		return err
	}
	return s.writeJSONSetting(ctx, writer, settingRecordsKey, records)
}

func (s *settingsStore) ReadBindingsMap(ctx context.Context, scopeModelID string) (map[string]storedGameBindings, error) {
	out := make(map[string]storedGameBindings)
	if !s.HasBackend() {
		return out, nil
	}
	raw, ok, err := s.settings.GetSetting(ctx, settingBindingsPrefix+scopeModelID)
	if err != nil {
		return nil, fmt.Errorf("read minigame bindings for %s: %w", scopeModelID, err)
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("decode minigame bindings for %s: %w", scopeModelID, err)
	}
	if out == nil {
		return nil, fmt.Errorf("decode minigame bindings for %s: unexpected JSON null", scopeModelID)
	}
	return out, nil
}

func (s *settingsStore) WriteBindingsMap(ctx context.Context, scopeModelID string, bindingsMap map[string]storedGameBindings) error {
	writer, err := s.RequireWriter()
	if err != nil {
		return err
	}
	return s.writeJSONSetting(ctx, writer, settingBindingsPrefix+scopeModelID, bindingsMap)
}

func (s *settingsStore) ClearCharacterBindings(ctx context.Context, scopeModelID string) error {
	writer, err := s.RequireWriter()
	if err != nil {
		return nil
	}
	return writer.SetSetting(ctx, settingBindingsPrefix+scopeModelID, "{}")
}

func (s *settingsStore) ReadStateMap(ctx context.Context) (map[string]map[string]json.RawMessage, error) {
	out := make(map[string]map[string]json.RawMessage)
	if !s.HasBackend() {
		return out, nil
	}
	raw, ok, err := s.settings.GetSetting(ctx, settingStateMapKey)
	if err != nil {
		return nil, fmt.Errorf("read minigame state: %w", err)
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("decode minigame state: %w", err)
	}
	if out == nil {
		return nil, fmt.Errorf("decode minigame state: unexpected JSON null")
	}
	return out, nil
}

func (s *settingsStore) WriteStateMap(ctx context.Context, stateMap map[string]map[string]json.RawMessage) error {
	writer, err := s.RequireWriter()
	if err != nil {
		return err
	}
	return s.writeJSONSetting(ctx, writer, settingStateMapKey, stateMap)
}

func (s *settingsStore) clearGameStateBestEffort(ctx context.Context, writer SettingWriter, gameID string) {
	stateMap, err := s.ReadStateMap(ctx)
	if err != nil {
		return
	}
	if _, exists := stateMap[gameID]; exists {
		delete(stateMap, gameID)
		_ = s.writeJSONSetting(ctx, writer, settingStateMapKey, stateMap)
	}
}

// CleanupDeletedGameBestEffort removes orphaned enabled/records/state/bindings entries after
// a minigame directory has already been durably deleted on disk.
func (s *settingsStore) CleanupDeletedGameBestEffort(ctx context.Context, gameID string) {
	writer, err := s.RequireWriter()
	if err != nil {
		return
	}
	// Directory deletion is already committed; decouple cleanup from caller cancellation so SQLite never retains orphans.
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	if enabledMap, readErr := s.ReadEnabledMap(cleanupCtx); readErr == nil {
		if _, exists := enabledMap[gameID]; exists {
			delete(enabledMap, gameID)
			_ = s.writeJSONSetting(cleanupCtx, writer, settingEnabledMapKey, enabledMap)
		}
	}
	if recordsMap, readErr := s.ReadRecordsMap(cleanupCtx); readErr == nil {
		if _, exists := recordsMap[gameID]; exists {
			delete(recordsMap, gameID)
			_ = s.writeJSONSetting(cleanupCtx, writer, settingRecordsKey, recordsMap)
		}
	}
	s.clearGameStateBestEffort(cleanupCtx, writer, gameID)

	if lister, ok := s.settings.(SettingPrefixLister); ok && lister != nil {
		if rows, listErr := lister.ListSettingsByPrefix(cleanupCtx, settingBindingsPrefix); listErr == nil && len(rows) > 0 {
			keys := make([]string, 0, len(rows))
			for k := range rows {
				if strings.HasPrefix(k, settingBindingsPrefix) {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			for _, key := range keys {
				raw := strings.TrimSpace(rows[key])
				if raw == "" {
					continue
				}
				var bindingsMap map[string]storedGameBindings
				if uErr := json.Unmarshal([]byte(raw), &bindingsMap); uErr != nil || bindingsMap == nil {
					continue
				}
				if _, exists := bindingsMap[gameID]; exists {
					delete(bindingsMap, gameID)
					_ = s.writeJSONSetting(cleanupCtx, writer, key, bindingsMap)
				}
			}
		}
	}
}
