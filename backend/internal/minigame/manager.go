package minigame

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"muxiaokui-companion/internal/protocol"
)

const (
	overridesDirName      = ".overrides"
	stagingDirName        = ".staging"
	overridesMetaFileName = "overrides.json"
	overrideAssetsDirName = "assets"
	defaultModelScopeID   = "default"

	settingEnabledMapKey  = "minigame_enabled_map_json"
	settingRecordsKey     = "minigame_records_json"
	settingBindingsPrefix = "minigame_bindings_json:"
)

var (
	ErrInvalidGameID     = errors.New("invalid minigame id")
	ErrGameNotFound      = errors.New("minigame not found")
	ErrGameAlreadyExists = errors.New("minigame already exists")
	ErrBuiltinReadOnly   = errors.New("built-in minigame is read-only")
	ErrInvalidManifest   = errors.New("invalid minigame manifest")
	ErrInvalidArchive    = errors.New("invalid or unsafe minigame zip archive")
	ErrArchiveTooLarge   = errors.New("minigame archive exceeds size limit")
	ErrInvalidFilePath   = errors.New("invalid minigame file path")
	ErrInvalidParam      = errors.New("invalid minigame parameter")
	ErrInvalidOverride   = errors.New("invalid minigame override asset")
	ErrOverrideTooLarge  = errors.New("minigame override asset exceeds size limit")
	ErrSlotNotFound      = errors.New("minigame override slot not found")
	ErrSettingsReadOnly  = errors.New("minigame persistence store unavailable")
	ErrGameBusy          = errors.New("minigame directory is currently in use")
)

// SettingReader is the minimal store surface needed to read persisted minigame settings.
type SettingReader interface {
	GetSetting(ctx context.Context, key string) (string, bool, error)
}

// SettingWriter is optionally implemented by stores supporting minigame settings persistence.
type SettingWriter interface {
	SetSetting(ctx context.Context, key, value string) error
}

// SettingPrefixLister is optionally implemented by stores supporting prefix enumeration of app_settings.
type SettingPrefixLister interface {
	ListSettingsByPrefix(ctx context.Context, prefix string) (map[string]string, error)
}

// ResolvedFile represents a symlink-verified static asset file ready for HTTP serving.
type ResolvedFile struct {
	GameID     string
	Path       string
	MimeType   string
	VersionTag string
}

type loadedGame struct {
	id         string
	dir        string
	builtin    bool
	manifest   protocol.MinigameManifest
	fileCount  int
	totalBytes int64
	versionTag string
}

// Manager manages the orthogonal minigames/ directory (built-in read-only, user local-* imports,
// .overrides/<game_id>/ L2 skins/texts) and SQLite app_settings bindings/records.
type Manager struct {
	rootDir      string
	store        *settingsStore
	catalogCache *gameCatalogCache

	// Lock order: mu -> catalogCache.mu (never acquire in reverse).
	mu sync.RWMutex
}

func NewManager(rootDir string, settings SettingReader) *Manager {
	absRoot, err := filepath.Abs(strings.TrimSpace(rootDir))
	if err != nil || absRoot == "" {
		absRoot = filepath.Clean(strings.TrimSpace(rootDir))
	}
	return &Manager{
		rootDir:      absRoot,
		store:        newSettingsStore(settings),
		catalogCache: newGameCatalogCache(gameCacheTTL),
	}
}

func (m *Manager) RootDir() string {
	return m.rootDir
}

func (m *Manager) SDKScript() []byte {
	return []byte(SDKScriptSource)
}

// ListGames returns all valid discovered minigames (filtered to enabled-only when includeDisabled is false)
// enriched with per-character bindings, L2 overrides, and global score records.
func (m *Manager) ListGames(ctx context.Context, modelID string, includeDisabled bool) (protocol.MinigameListResponse, error) {
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return protocol.MinigameListResponse{}, err
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	enabledMap, err := m.store.ReadEnabledMap(ctx)
	if err != nil {
		return protocol.MinigameListResponse{}, err
	}
	recordsMap, err := m.store.ReadRecordsMap(ctx)
	if err != nil {
		return protocol.MinigameListResponse{}, err
	}
	bindingsMap, err := m.store.ReadBindingsMap(ctx, scopeModelID)
	if err != nil {
		return protocol.MinigameListResponse{}, err
	}
	stateMap, err := m.store.ReadStateMap(ctx)
	if err != nil {
		return protocol.MinigameListResponse{}, err
	}

	games := m.scanGamesLocked()
	items := make([]protocol.MinigameView, 0, len(games))
	for _, g := range games {
		enabled := true
		if flag, ok := enabledMap[g.id]; ok {
			enabled = flag
		}
		if !includeDisabled && !enabled {
			continue
		}
		view, vErr := m.buildGameViewLocked(g, enabled, scopeModelID, bindingsMap[g.id], recordsMap[g.id])
		if vErr != nil {
			return protocol.MinigameListResponse{}, vErr
		}
		attachStateForGame(&view, stateMap)
		items = append(items, view)
	}

	return protocol.MinigameListResponse{
		MinigamesDir: m.rootDir,
		ModelID:      scopeModelID,
		SDKURL:       SDKScriptRoute,
		Items:        items,
	}, nil
}

// GetGame returns a single minigame view enriched for modelID.
func (m *Manager) GetGame(ctx context.Context, gameID, modelID string) (protocol.MinigameView, error) {
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return protocol.MinigameView{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return protocol.MinigameView{}, err
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	g, err := m.loadGameLocked(id)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	enabledMap, err := m.store.ReadEnabledMap(ctx)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	recordsMap, err := m.store.ReadRecordsMap(ctx)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	bindingsMap, err := m.store.ReadBindingsMap(ctx, scopeModelID)
	if err != nil {
		return protocol.MinigameView{}, err
	}

	enabled := true
	if flag, ok := enabledMap[g.id]; ok {
		enabled = flag
	}
	return m.buildGameViewWithStateLocked(ctx, g, enabled, scopeModelID, bindingsMap[g.id], recordsMap[g.id])
}

// UpdateGame toggles enabled status for a minigame (allowed for both built-in and imported games).
func (m *Manager) UpdateGame(ctx context.Context, gameID, modelID string, req protocol.UpdateMinigameRequest) (protocol.MinigameView, error) {
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return protocol.MinigameView{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	if _, err := m.store.RequireWriter(); err != nil {
		return protocol.MinigameView{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	g, err := m.loadGameLocked(id)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	enabledMap, err := m.store.ReadEnabledMap(ctx)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	if req.Enabled != nil {
		enabledMap[g.id] = *req.Enabled
		if err := m.store.WriteEnabledMap(ctx, enabledMap); err != nil {
			return protocol.MinigameView{}, fmt.Errorf("persist minigame enabled map: %w", err)
		}
	}
	enabled := true
	if flag, exists := enabledMap[g.id]; exists {
		enabled = flag
	}
	recordsMap, err := m.store.ReadRecordsMap(ctx)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	bindingsMap, err := m.store.ReadBindingsMap(ctx, scopeModelID)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	return m.buildGameViewWithStateLocked(ctx, g, enabled, scopeModelID, bindingsMap[g.id], recordsMap[g.id])
}

// DeleteGame removes a user-imported local-* minigame and its override folder. Built-in games are read-only.
func (m *Manager) DeleteGame(ctx context.Context, gameID string) (protocol.MinigameDeleteResponse, error) {
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return protocol.MinigameDeleteResponse{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	if !strings.HasPrefix(id, PrivateGamePrefix) {
		return protocol.MinigameDeleteResponse{}, fmt.Errorf("%w: 内置小游戏受保护不可删除，如需隐藏可关闭启用开关", ErrBuiltinReadOnly)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	targetDir, err := m.resolveGameDirLocked(id)
	if err != nil {
		return protocol.MinigameDeleteResponse{}, err
	}
	if err := os.RemoveAll(targetDir); err != nil {
		return protocol.MinigameDeleteResponse{}, fmt.Errorf("%w: 无法删除小游戏目录（可能正被占用）", ErrGameBusy)
	}
	m.catalogCache.Invalidate(id)
	_ = os.RemoveAll(filepath.Join(m.rootDir, overridesDirName, id))
	m.store.CleanupDeletedGameBestEffort(ctx, id)

	return protocol.MinigameDeleteResponse{
		Status: "deleted",
		ID:     id,
	}, nil
}

// ReportScore records a play result and updates the global high score record if beaten.
func (m *Manager) ReportScore(ctx context.Context, gameID string, req protocol.ReportMinigameScoreRequest) (protocol.ReportMinigameScoreResponse, error) {
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return protocol.ReportMinigameScoreResponse{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	if req.Score < 0 || req.Score > maxReportedScore {
		return protocol.ReportMinigameScoreResponse{}, fmt.Errorf("%w: 分数必须在 0~%d 之间", ErrInvalidParam, maxReportedScore)
	}
	if _, err := m.store.RequireWriter(); err != nil {
		return protocol.ReportMinigameScoreResponse{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, err := m.loadGameLocked(id); err != nil {
		return protocol.ReportMinigameScoreResponse{}, err
	}

	records, err := m.store.ReadRecordsMap(ctx)
	if err != nil {
		return protocol.ReportMinigameScoreResponse{}, err
	}
	cur := records[id]
	isNewRecord := req.Score > cur.BestScore
	if isNewRecord {
		cur.BestScore = req.Score
	}
	cur.PlayCount++
	cur.LastScore = req.Score
	cur.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	records[id] = cur

	if err := m.store.WriteRecordsMap(ctx, records); err != nil {
		return protocol.ReportMinigameScoreResponse{}, fmt.Errorf("persist minigame records: %w", err)
	}
	return protocol.ReportMinigameScoreResponse{
		GameID:      id,
		IsNewRecord: isNewRecord,
		Record:      cur,
	}, nil
}

// ResetScore clears the persisted play record for a minigame.
func (m *Manager) ResetScore(ctx context.Context, gameID string) (protocol.MinigameRecordView, error) {
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return protocol.MinigameRecordView{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	if _, err := m.store.RequireWriter(); err != nil {
		return protocol.MinigameRecordView{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, err := m.loadGameLocked(id); err != nil {
		return protocol.MinigameRecordView{}, err
	}
	records, err := m.store.ReadRecordsMap(ctx)
	if err != nil {
		return protocol.MinigameRecordView{}, err
	}
	delete(records, id)
	if err := m.store.WriteRecordsMap(ctx, records); err != nil {
		return protocol.MinigameRecordView{}, fmt.Errorf("reset minigame record: %w", err)
	}
	return protocol.MinigameRecordView{}, nil
}

// ResolveStaticFile validates and resolves a static asset inside minigames/<game_id>/.
func (m *Manager) ResolveStaticFile(gameID, relPath string) (ResolvedFile, error) {
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return ResolvedFile{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	cleanRel, ok := normalizeRelativePath(relPath)
	if !ok {
		return ResolvedFile{}, fmt.Errorf("%w: 非法的静态资源路径", ErrInvalidFilePath)
	}
	mimeType, allowed := isAllowedStaticFile(cleanRel)
	if !allowed {
		return ResolvedFile{}, fmt.Errorf("%w: 不允许访问此类型文件", ErrInvalidFilePath)
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	g, err := m.loadGameLocked(id)
	if err != nil {
		return ResolvedFile{}, err
	}
	resolved, err := resolveContainedFile(g.dir, cleanRel)
	if err != nil {
		return ResolvedFile{}, err
	}
	return ResolvedFile{
		GameID:     g.id,
		Path:       resolved,
		MimeType:   mimeType,
		VersionTag: g.versionTag,
	}, nil
}
