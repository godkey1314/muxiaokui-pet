package live2d

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

const (
	DefaultModelID         = "muxiaokui"
	PrivateModelPrefix     = "local-"
	settingActiveLive2DID  = "active_live2d_id"
	settingDisplayPrefsKey = "live2d_display_prefs_json"
	inspectCacheTTL        = 30 * time.Second

	MaxImportZipBytes      = 128 * 1024 * 1024
	MaxImportUnpackedBytes = 200 * 1024 * 1024
	maxImportSingleFile    = 64 * 1024 * 1024
	maxImportZipFiles      = 256
	maxImportRawZipEntries = maxImportZipFiles * 4
	maxModelJSONBytes      = 2 * 1024 * 1024
	maxMetaJSONBytes       = 64 * 1024
	maxNameRunes           = 80
	maxDescriptionRunes    = 500
	metaFileName           = "live2d-meta.json"

	minScale  = 0.25
	maxScale  = 3.0
	minOffset = -1.0
	maxOffset = 1.0
	defaultSc = 1.0
)

var (
	ErrInvalidModelID      = errors.New("invalid live2d model id")
	ErrModelNotFound       = errors.New("live2d model not found")
	ErrModelAlreadyExists  = errors.New("live2d model already exists")
	ErrBuiltinReadOnly     = errors.New("built-in live2d model is read-only")
	ErrInvalidArchive      = errors.New("invalid or unsafe live2d zip archive")
	ErrArchiveTooLarge     = errors.New("live2d archive exceeds size limit")
	ErrInvalidFilePath     = errors.New("invalid live2d file path")
	ErrInvalidDisplayParam = errors.New("invalid live2d display parameter")
	ErrSettingsReadOnly    = errors.New("live2d persistence store unavailable")
	ErrModelBusy           = errors.New("live2d model directory is currently in use")
)

// SettingReader is the minimal store surface needed to read Live2D active pointers and display preferences.
type SettingReader interface {
	GetSetting(ctx context.Context, key string) (string, bool, error)
}

// SettingWriter is optionally implemented by stores supporting Live2D settings persistence.
type SettingWriter interface {
	SetSetting(ctx context.Context, key, value string) error
}

type modelMeta struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	EntryFile   string `json:"entryFile"`
}

type ResolvedFile struct {
	ModelID  string
	Path     string
	MimeType string
}

// Manager manages the on-disk Live2D Cubism 4 model library (`live2d/<id>/`)
// with fail-closed symlink/zip containment and per-model display preference persistence.
type Manager struct {
	rootDir      string
	prefs        *prefsStore
	inspectCache *modelInspectCache

	// Lock order: mu -> inspectCache.inspectMu -> inspectCache.cacheMu (never acquire in reverse).
	mu sync.RWMutex
}

func NewManager(rootDir string, settings SettingReader) *Manager {
	absRoot, err := filepath.Abs(strings.TrimSpace(rootDir))
	if err != nil || absRoot == "" {
		absRoot = filepath.Clean(strings.TrimSpace(rootDir))
	}
	return &Manager{
		rootDir: absRoot,
		prefs:   newPrefsStore(settings),
		inspectCache: newModelInspectCache(inspectCacheTTL, func(modelDir string) (inspectedCacheEntry, error) {
			return inspectModelDirDetailed(absRoot, modelDir)
		}),
	}
}

func (m *Manager) RootDir() string {
	return m.rootDir
}

func (m *Manager) ValidateModelID(id string) error {
	clean := strings.TrimSpace(id)
	if !isValidModelID(clean) {
		return fmt.Errorf("%w: 模型标识仅支持小写字母、数字、短横线与下划线（1~64 字符）", ErrInvalidModelID)
	}
	return nil
}

func (m *Manager) ValidateWritableModelID(id string) error {
	clean := strings.TrimSpace(id)
	if strings.EqualFold(clean, DefaultModelID) {
		return fmt.Errorf("%w: 内置默认模型 %s 受保护只读，请导入自定义模型", ErrBuiltinReadOnly, DefaultModelID)
	}
	if !isValidPrivateModelID(clean) {
		return fmt.Errorf("%w: 自定义 Live2D 模型 ID 必须以 %s 开头且仅含小写字母/数字/短横线/下划线", ErrInvalidModelID, PrivateModelPrefix)
	}
	return nil
}

var live2dStaleStagingPrefixes = []string{"import-", "bundle-import-", "delete-", "http-import-"}

func (m *Manager) CreateStagingDir(prefix string) (string, error) {
	if err := os.MkdirAll(m.rootDir, 0o755); err != nil {
		return "", fmt.Errorf("create live2d root dir: %w", err)
	}
	stageRoot := filepath.Join(m.rootDir, ".staging")
	if err := os.MkdirAll(stageRoot, 0o755); err != nil {
		return "", fmt.Errorf("create live2d staging root: %w", err)
	}
	fsutil.PruneStaleStagingDirs(stageRoot, fsutil.StaleStagingAge, live2dStaleStagingPrefixes)
	return os.MkdirTemp(stageRoot, prefix)
}

func (m *Manager) ActiveModelID(ctx context.Context) string {
	return m.prefs.ActiveModelID(ctx)
}

// EffectiveActiveModelID resolves the currently usable active Live2D model ID using the same fallback
// rules as GetActiveModelView (falling back to muxiaokui or the first valid model when the stored ID is missing).
func (m *Manager) EffectiveActiveModelID(ctx context.Context) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.resolveEffectiveActiveIDLocked(ctx)
}

func (m *Manager) ListModels(ctx context.Context) (protocol.Live2DListResponse, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	prefs := m.prefs.ReadDisplayPrefs(ctx)
	labelsPrefs := m.prefs.ReadLabelsPrefs(ctx)
	activeID := m.resolveEffectiveActiveIDLocked(ctx)
	items := m.scanModelsLocked(activeID, prefs, labelsPrefs)

	return protocol.Live2DListResponse{
		Live2DDir:     m.rootDir,
		ActiveModelID: activeID,
		Items:         items,
	}, nil
}

func (m *Manager) GetActiveModelView(ctx context.Context) (protocol.ActiveLive2DResponse, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	activeID := m.resolveEffectiveActiveIDLocked(ctx)
	if activeID == "" {
		return protocol.ActiveLive2DResponse{}, fmt.Errorf("%w: 尚未安装任何可用的 Live2D 模型", ErrModelNotFound)
	}
	prefs := m.prefs.ReadDisplayPrefs(ctx)
	labelsPrefs := m.prefs.ReadLabelsPrefs(ctx)
	view, err := m.loadModelViewLocked(activeID, activeID, prefs, labelsPrefs)
	if err != nil {
		return protocol.ActiveLive2DResponse{}, err
	}
	return protocol.ActiveLive2DResponse{
		ID:            view.ID,
		Name:          view.Name,
		Description:   view.Description,
		Builtin:       view.Builtin,
		EntryFile:     view.EntryFile,
		ModelURL:      buildPublicModelURL(view.ID, view.EntryFile, view.VersionTag),
		Expressions:   view.Expressions,
		MotionGroups:  view.MotionGroups,
		LipSyncParams: view.LipSyncParams,
		VersionTag:    view.VersionTag,
		Display:       view.Display,
		Labels:        view.Labels,
	}, nil
}

func (m *Manager) ResolveActiveModelFile(ctx context.Context, modelID, relPath string) (ResolvedFile, error) {
	id := strings.TrimSpace(modelID)
	if err := m.ValidateModelID(id); err != nil {
		return ResolvedFile{}, err
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	activeID := m.resolveEffectiveActiveIDLocked(ctx)
	if activeID == "" || !strings.EqualFold(activeID, id) {
		return ResolvedFile{}, fmt.Errorf("%w: 请求的模型并非当前激活模型", ErrModelNotFound)
	}
	return m.resolveFileLocked(activeID, relPath)
}

func (m *Manager) ResolveModelFile(modelID, relPath string) (ResolvedFile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	id := strings.TrimSpace(modelID)
	if err := m.ValidateModelID(id); err != nil {
		return ResolvedFile{}, err
	}
	return m.resolveFileLocked(id, relPath)
}

func (m *Manager) SetActiveModel(ctx context.Context, modelID string) (protocol.Live2DModelView, error) {
	id := strings.TrimSpace(modelID)
	if err := m.ValidateModelID(id); err != nil {
		return protocol.Live2DModelView{}, err
	}
	if _, err := m.prefs.RequireWriter(); err != nil {
		return protocol.Live2DModelView{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	prefs := m.prefs.ReadDisplayPrefs(ctx)
	labelsPrefs := m.prefs.ReadLabelsPrefs(ctx)
	if _, err := m.loadModelViewLocked(id, id, prefs, labelsPrefs); err != nil {
		return protocol.Live2DModelView{}, err
	}
	if err := m.prefs.SetActiveModelID(ctx, id); err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("persist active live2d model id: %w", err)
	}
	return m.loadModelViewLocked(id, id, prefs, labelsPrefs)
}

func (m *Manager) UpdateModel(ctx context.Context, modelID string, req protocol.UpdateLive2DModelRequest) (protocol.Live2DModelView, error) {
	id := strings.TrimSpace(modelID)
	if err := m.ValidateModelID(id); err != nil {
		return protocol.Live2DModelView{}, err
	}
	isBuiltin := strings.EqualFold(id, DefaultModelID)

	if isBuiltin && (req.Name != nil || req.Description != nil) {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: 内置默认模型 %s 仅允许调整缩放与位置，不支持修改名称或简介", ErrBuiltinReadOnly, DefaultModelID)
	}
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" || utf8.RuneCountInString(trimmed) > maxNameRunes {
			return protocol.Live2DModelView{}, fmt.Errorf("%w: 模型名称需为 1~%d 字符", ErrInvalidDisplayParam, maxNameRunes)
		}
	}
	if req.Description != nil {
		if utf8.RuneCountInString(strings.TrimSpace(*req.Description)) > maxDescriptionRunes {
			return protocol.Live2DModelView{}, fmt.Errorf("%w: 模型简介不能超过 %d 字符", ErrInvalidDisplayParam, maxDescriptionRunes)
		}
	}
	if req.Display != nil {
		if err := validateDisplayConfig(*req.Display); err != nil {
			return protocol.Live2DModelView{}, err
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	modelDir, err := m.resolveExistingModelDirLocked(id)
	if err != nil {
		return protocol.Live2DModelView{}, err
	}
	inspected, err := m.inspectCache.GetOrInspect(id, modelDir)
	if err != nil {
		return protocol.Live2DModelView{}, fmt.Errorf("%w: %s", ErrModelNotFound, id)
	}

	if !isBuiltin && (req.Name != nil || req.Description != nil) {
		meta := readModelMeta(modelDir, id, inspected.entryRel)
		if req.Name != nil {
			meta.Name = strings.TrimSpace(*req.Name)
		}
		if req.Description != nil {
			meta.Description = strings.TrimSpace(*req.Description)
		}
		meta.EntryFile = inspected.entryRel
		if err := writeModelMetaAtomic(modelDir, meta); err != nil {
			return protocol.Live2DModelView{}, err
		}
		m.inspectCache.Invalidate(id)
	}

	var prefs map[string]protocol.Live2DDisplayConfig
	if req.Display != nil {
		prefs, err = m.prefs.SaveDisplayPref(ctx, id, *req.Display)
		if err != nil {
			return protocol.Live2DModelView{}, err
		}
	} else {
		prefs = m.prefs.ReadDisplayPrefs(ctx)
	}

	activeID := m.resolveEffectiveActiveIDLocked(ctx)
	return m.loadModelViewLocked(id, activeID, prefs, m.prefs.ReadLabelsPrefs(ctx))
}

// ValidatePreviewDisplay validates a transient framing preview request without writing to SQLite
// and reports whether modelID is currently active on the desktop pet.
func (m *Manager) ValidatePreviewDisplay(ctx context.Context, modelID string, display protocol.Live2DDisplayConfig) (protocol.Live2DDisplayConfig, bool, error) {
	id := strings.TrimSpace(modelID)
	if err := m.ValidateModelID(id); err != nil {
		return protocol.Live2DDisplayConfig{}, false, err
	}
	if err := validateDisplayConfig(display); err != nil {
		return protocol.Live2DDisplayConfig{}, false, err
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	if _, err := m.resolveExistingModelDirLocked(id); err != nil {
		return protocol.Live2DDisplayConfig{}, false, err
	}
	activeID := m.resolveEffectiveActiveIDLocked(ctx)
	return normalizeDisplayConfig(display), strings.EqualFold(id, activeID), nil
}

func (m *Manager) DeleteModel(ctx context.Context, modelID string) (protocol.Live2DDeleteResponse, error) {
	id := strings.TrimSpace(modelID)
	if err := m.ValidateWritableModelID(id); err != nil {
		return protocol.Live2DDeleteResponse{}, err
	}

	stageDir, err := m.CreateStagingDir("delete-")
	if err != nil {
		return protocol.Live2DDeleteResponse{}, err
	}
	trashPath := filepath.Join(stageDir, id)
	shouldCleanStage := true
	defer func() {
		if shouldCleanStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	m.mu.Lock()
	modelDir, err := m.resolveExistingModelDirLocked(id)
	if err != nil {
		m.mu.Unlock()
		return protocol.Live2DDeleteResponse{}, err
	}
	if err := fsutil.RenameWithRetry(modelDir, trashPath); err != nil {
		m.mu.Unlock()
		return protocol.Live2DDeleteResponse{}, fmt.Errorf("%w: 模型目录正被占用，请稍后重试", ErrModelBusy)
	}
	m.inspectCache.Invalidate(id)
	shouldCleanStage = false

	curActive := m.ActiveModelID(ctx)
	nextActive := curActive
	if strings.EqualFold(curActive, id) {
		nextActive = m.resolveEffectiveActiveIDLocked(ctx)
		if err := m.prefs.TrySetActiveModelID(ctx, nextActive); err != nil {
			// Roll back directory move so filesystem and SQLite never diverge; if rollback also fails,
			// preserve trashPath under .staging/preserved-* with sentinel rather than wiping user files.
			if rbErr := fsutil.RenameWithRetry(trashPath, modelDir); rbErr == nil {
				shouldCleanStage = true
			} else {
				stageRoot := filepath.Dir(stageDir)
				if _, movedOut := fsutil.PreserveBackupDir(stageRoot, trashPath, "delete-"+id, false); movedOut {
					shouldCleanStage = true
				} else {
					fsutil.PreserveStageDir(stageDir, false)
				}
				m.mu.Unlock()
				return protocol.Live2DDeleteResponse{}, fmt.Errorf("persist fallback active live2d id (%w) and rollback failed (%v); backup preserved", err, rbErr)
			}
			m.mu.Unlock()
			return protocol.Live2DDeleteResponse{}, fmt.Errorf("persist fallback active live2d id: %w", err)
		}
	}
	shouldCleanStage = true

	// Clean up stored display preferences best-effort after durable deletion commit.
	m.prefs.DeleteDisplayPrefBestEffort(ctx, id)
	m.prefs.DeleteModelLabelsBestEffort(ctx, id)
	m.mu.Unlock()

	return protocol.Live2DDeleteResponse{
		Status:        "deleted",
		ID:            id,
		ActiveModelID: nextActive,
	}, nil
}

// GetModelView returns metadata and current display config for a single installed Live2D model.
func (m *Manager) GetModelView(ctx context.Context, modelID string) (protocol.Live2DModelView, error) {
	id := strings.TrimSpace(modelID)
	if err := m.ValidateModelID(id); err != nil {
		return protocol.Live2DModelView{}, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	prefs := m.prefs.ReadDisplayPrefs(ctx)
	activeID := m.resolveEffectiveActiveIDLocked(ctx)
	return m.loadModelViewLocked(id, activeID, prefs, m.prefs.ReadLabelsPrefs(ctx))
}

// SetDisplayPref persists normalized display framing preferences for an existing model ID.
func (m *Manager) SetDisplayPref(ctx context.Context, modelID string, display protocol.Live2DDisplayConfig) error {
	id := strings.TrimSpace(modelID)
	if err := m.ValidateModelID(id); err != nil {
		return err
	}
	if err := validateDisplayConfig(display); err != nil {
		return err
	}
	if _, err := m.prefs.RequireWriter(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.resolveValidModelDirLocked(id); err != nil {
		return err
	}
	_, err := m.prefs.SaveDisplayPref(ctx, id, display)
	return err
}
