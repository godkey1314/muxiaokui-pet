package petassets

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"muxiaokui-companion/internal/protocol"
)

const (
	catalogFileName   = "catalog.json"
	itemsDirName      = "items"
	animationsDirName = "animations"

	MaxItemFrameBytes      = 16 * 1024 * 1024
	MaxItemTotalBytes      = 64 * 1024 * 1024
	MaxItemFrames          = 32
	MaxAnimationFrameBytes = 16 * 1024 * 1024
	MaxAnimationTotalBytes = 64 * 1024 * 1024
	MaxAnimationFrames     = 32
	MaxImageDimension      = 4096

	maxCatalogBytes       = 4 * 1024 * 1024
	maxCatalogItems       = 128
	maxCatalogAnimations  = 128
	maxCustomCategories   = 24
	maxCategoryLabelRunes = 16
	maxCategoryIconRunes  = 8
	maxNameRunes          = 80
	maxDescriptionRunes   = 500
	minInventoryOrder     = -9999
	maxInventoryOrder     = 9999

	minOffset     = -1.0
	maxOffset     = 1.0
	minScale      = 0.1
	maxScale      = 3.0
	minRotation   = -180.0
	maxRotation   = 180.0
	minFPS        = 0.5
	maxFPS        = 60.0
	defaultFPS    = 8.0
	minFadeMS     = 0
	maxFadeMS     = 3000
	defaultFadeMS = 220
)

var (
	ErrInvalidAssetID        = errors.New("invalid pet asset id")
	ErrAssetNotFound         = errors.New("pet asset not found")
	ErrAssetAlreadyExists    = errors.New("pet asset already exists")
	ErrInvalidAsset          = errors.New("invalid pet asset file")
	ErrAssetTooLarge         = errors.New("pet asset exceeds size limit")
	ErrInvalidParam          = errors.New("invalid pet asset parameter")
	ErrInvalidFilePath       = errors.New("invalid pet asset file path")
	ErrAssetBusy             = errors.New("pet asset directory is currently in use")
	ErrInvalidRule           = errors.New("invalid pet interaction rule")
	ErrRulesStoreUnavailable = errors.New("pet interaction rules store unavailable")
)

// SettingReader is the minimal store surface needed to read persisted pet interaction rules.
type SettingReader interface {
	GetSetting(ctx context.Context, key string) (string, bool, error)
}

// SettingWriter is optionally implemented by stores supporting pet interaction rules persistence.
type SettingWriter interface {
	SetSetting(ctx context.Context, key, value string) error
}

type ResolvedFile struct {
	AssetID    string
	Path       string
	MimeType   string
	VersionTag string
}

type CreateItemInput struct {
	ID             string
	Name           string
	Description    string
	Category       string
	Draggable      *bool
	PreferredZone  string
	InventoryOrder *int
	Equippable     *protocol.PetItemEquippable
	Enabled        *bool
	FPS            *float64
	Frames         []UploadedFrame
}

type UploadedFrame struct {
	OrigFilename string
	Data         []byte
}

type CreateAnimationInput struct {
	ID             string
	Name           string
	Description    string
	Kind           string
	FPS            *float64
	Loop           *bool
	FadeMS         *int
	Placement      *protocol.PetAnimationPlacement
	Live2D         *protocol.PetLive2DPerformanceSpec
	StageEffect    string
	PropOverlayIDs []string
	MirrorOnMove   *bool
	Frames         []UploadedFrame
}

type catalogFile struct {
	Version        int                            `json:"version"`
	ItemCategories []protocol.PetItemCategorySpec `json:"itemCategories,omitempty"`
	Items          []itemRecord                   `json:"items"`
	Animations     []animationRecord              `json:"animations"`
}

type assetFrameRecord struct {
	Filename  string `json:"filename"`
	MimeType  string `json:"mimeType"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	SizeBytes int64  `json:"sizeBytes"`
}

type itemRecord struct {
	ID             string                      `json:"id"`
	Name           string                      `json:"name"`
	Description    string                      `json:"description,omitempty"`
	Builtin        bool                        `json:"builtin,omitempty"`
	Enabled        bool                        `json:"enabled"`
	Category       string                      `json:"category"`
	Draggable      bool                        `json:"draggable"`
	PreferredZone  string                      `json:"preferredZone"`
	InventoryOrder int                         `json:"inventoryOrder"`
	Equippable     *protocol.PetItemEquippable `json:"equippable,omitempty"`
	FPS            float64                     `json:"fps"`
	Frames         []assetFrameRecord          `json:"frames"`
	VersionTag     string                      `json:"versionTag"`
	UpdatedAt      string                      `json:"updatedAt,omitempty"`
}

type animationRecord struct {
	ID             string                             `json:"id"`
	Name           string                             `json:"name"`
	Description    string                             `json:"description,omitempty"`
	Builtin        bool                               `json:"builtin,omitempty"`
	Kind           string                             `json:"kind"`
	FPS            float64                            `json:"fps"`
	Loop           bool                               `json:"loop"`
	FadeMS         int                                `json:"fadeMs"`
	Placement      protocol.PetAnimationPlacement     `json:"placement"`
	Live2D         *protocol.PetLive2DPerformanceSpec `json:"live2d,omitempty"`
	StageEffect    string                             `json:"stageEffect,omitempty"`
	PropOverlayIDs []string                           `json:"propOverlayIds,omitempty"`
	MirrorOnMove   *bool                              `json:"mirrorOnMove,omitempty"`
	Frames         []assetFrameRecord                 `json:"frames"`
	VersionTag     string                             `json:"versionTag"`
	UpdatedAt      string                             `json:"updatedAt,omitempty"`
}

// characterRegistry isolates per-character child Manager lookup and teardown under its own mutex.
type characterRegistry struct {
	mu    sync.Mutex
	items map[string]*Manager
}

func (r *characterRegistry) getOrCreate(key string, create func() *Manager) *Manager {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.items == nil {
		r.items = make(map[string]*Manager)
	}
	if existing, ok := r.items[key]; ok {
		return existing
	}
	child := create()
	r.items[key] = child
	return child
}

func (r *characterRegistry) snapshot() []*Manager {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*Manager, 0, len(r.items))
	for _, ch := range r.items {
		out = append(out, ch)
	}
	return out
}

// Manager manages standalone desktop-pet visual assets (items warehouse + pure performance animations warehouse)
// under <rootDir> with atomic catalog commits and fail-closed symlink/path validation.
// Per-character scopes are isolated under <rootDir>/characters/<characterID>/ with independent caches and rules keys.
type Manager struct {
	rootDir     string
	characterID string
	retired     atomic.Bool

	children characterRegistry

	// Lock order: mu -> catalog.cacheMu (never acquire in reverse).
	mu      sync.RWMutex
	catalog catalogStore

	// Independent lock for interaction-rule settings store & snapshot cache (never nested with mu/catalog.cacheMu).
	rulesMu               sync.RWMutex
	settings              SettingReader
	cachedRulesLoaded     bool
	cachedRulesFromStore  bool
	cachedRulesVersionTag string
	cachedStateVars       []protocol.PetStateVarSpec
	cachedRules           []protocol.PetInteractionRule
	cachedSeedExists      bool
	cachedSeedModTime     time.Time
	cachedSeedSize        int64
}

func NewManager(rootDir string) *Manager {
	cleaned := strings.TrimSpace(rootDir)
	if cleaned == "" {
		cleaned = "./pet-assets"
	}
	absRoot, err := filepath.Abs(filepath.Clean(cleaned))
	if err != nil || absRoot == "" {
		absRoot = filepath.Clean(cleaned)
	}
	return &Manager{
		rootDir: absRoot,
		children: characterRegistry{
			items: make(map[string]*Manager),
		},
	}
}

func (m *Manager) RootDir() string {
	return m.rootDir
}

func (m *Manager) CharacterID() string {
	return m.characterID
}

// ForCharacter returns an isolated Manager scoped to the given Live2D character ID.
// Every non-empty valid character ID gets an isolated directory <rootDir>/characters/<id>/ and empty initial state;
// only an empty modelID (no active model installed yet) returns the empty root scope.
func (m *Manager) ForCharacter(modelID string) (*Manager, error) {
	clean := strings.TrimSpace(modelID)
	if clean == "" {
		return m, nil
	}
	if !isValidAssetID(clean) {
		return nil, fmt.Errorf("%w: 非法角色标识 %q", ErrInvalidAssetID, modelID)
	}
	if m.characterID != "" {
		if strings.EqualFold(m.characterID, clean) {
			return m, nil
		}
		return nil, fmt.Errorf("%w: 无法从子角色作用域嵌套切换至 %q", ErrInvalidAssetID, clean)
	}
	charDir, err := safeJoin(filepath.Join(m.rootDir, "characters"), clean)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidAssetID, err)
	}

	return m.children.getOrCreate(clean, func() *Manager {
		m.rulesMu.RLock()
		st := m.settings
		m.rulesMu.RUnlock()
		return &Manager{
			rootDir:     charDir,
			characterID: clean,
			settings:    st,
		}
	}), nil
}

// DeleteCharacter removes all isolated pet assets and persisted rules belonging to a character
// under <rootDir>/characters/<id>/ and setting key pet_interaction_rules_json:<id>.
func (m *Manager) DeleteCharacter(ctx context.Context, modelID string) error {
	if m.characterID != "" {
		return fmt.Errorf("%w: 无法从子角色作用域删除其他角色素材", ErrInvalidAssetID)
	}
	clean := strings.TrimSpace(modelID)
	if clean == "" {
		return nil
	}
	if !isValidAssetID(clean) {
		return fmt.Errorf("%w: 非法角色标识 %q", ErrInvalidAssetID, modelID)
	}
	charRoot := filepath.Join(m.rootDir, "characters")
	charDir, err := safeJoin(charRoot, clean)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidAssetID, err)
	}

	// Hold children.mu across map removal, disk cleanup, and rule-key reset so concurrent ForCharacter
	// cannot recreate a new child handle racing against removal. Synchronize disk removal under child.mu
	// and rule clearing under child.rulesMu separately (never nesting child.mu with child.rulesMu).
	m.children.mu.Lock()
	defer m.children.mu.Unlock()

	child := m.children.items[clean]
	delete(m.children.items, clean)

	if child != nil {
		child.mu.Lock()
		child.retired.Store(true)
	}
	var rmErr error
	if info, lerr := os.Lstat(charDir); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			rmErr = fmt.Errorf("%w: 角色素材目录包含非法符号链接", ErrInvalidFilePath)
		} else if err := os.RemoveAll(charDir); err != nil {
			rmErr = fmt.Errorf("remove character pet assets dir: %w", err)
		}
	}
	if child != nil {
		child.catalog.invalidate()
		child.mu.Unlock()
	}
	if rmErr != nil {
		return rmErr
	}

	m.rulesMu.RLock()
	st := m.settings
	m.rulesMu.RUnlock()

	if child != nil {
		child.rulesMu.Lock()
		child.retired.Store(true)
	}
	var clearErr error
	if writer, ok := st.(SettingWriter); ok && writer != nil {
		if err := writer.SetSetting(ctx, settingKeyPetInteractionRules+":"+clean, ""); err != nil {
			clearErr = fmt.Errorf("clear character pet interaction rules: %w", err)
		}
	}
	if child != nil {
		child.invalidateRulesCacheLocked()
		child.rulesMu.Unlock()
	}
	return clearErr
}

// SetSettingsStore attaches an optional SQLite-backed settings store for persisting interaction rules.
func (m *Manager) SetSettingsStore(st SettingReader) {
	m.rulesMu.Lock()
	m.settings = st
	m.invalidateRulesCacheLocked()
	m.rulesMu.Unlock()

	for _, ch := range m.children.snapshot() {
		ch.SetSettingsStore(st)
	}
}

func (m *Manager) invalidateRulesCacheLocked() {
	m.cachedRulesLoaded = false
	m.cachedRulesFromStore = false
	m.cachedRulesVersionTag = ""
	m.cachedStateVars = nil
	m.cachedRules = nil
	m.cachedSeedExists = false
	m.cachedSeedModTime = time.Time{}
	m.cachedSeedSize = 0
}

func DefaultItemAnchor() protocol.PetItemAnchor {
	return protocol.PetItemAnchor{
		OffsetX:  0,
		OffsetY:  -0.35,
		Scale:    0.65,
		Rotation: 0,
	}
}

func DefaultAnimationPlacement() protocol.PetAnimationPlacement {
	return protocol.PetAnimationPlacement{
		OffsetX:     0,
		OffsetY:     0,
		Scale:       1.0,
		Rotation:    0,
		MotionStyle: "none",
	}
}

func (m *Manager) ValidateAssetID(id string) error {
	clean := strings.TrimSpace(id)
	if !isValidAssetID(clean) {
		return fmt.Errorf("%w: 素材标识仅支持以小写字母或数字开头的 1~64 位小写字母、数字、短横线或下划线", ErrInvalidAssetID)
	}
	return nil
}
