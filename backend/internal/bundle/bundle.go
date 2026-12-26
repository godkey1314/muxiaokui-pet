package bundle

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/petassets"
	"muxiaokui-companion/internal/protocol"
)

const (
	manifestFileName         = "bundle.json"
	personaFileName          = "persona.json"
	displayFileName          = "display.json"
	minigameBindingsFileName = "minigame-bindings.json"
	settingKeyFactorySeeded  = "factory_seed_applied"

	MaxImportBundleZipBytes  = 384 * 1024 * 1024
	MaxImportUnpackedBytes   = 512 * 1024 * 1024
	maxImportSingleFileBytes = 64 * 1024 * 1024
	maxImportBundleEntries   = 8192
	maxBundleJSONBytes       = 1 << 20
	maxPersonaContentRunes   = 32000
	maxPersonaNameRunes      = 80
)

var (
	ErrInvalidBundle        = errors.New("invalid asset bundle")
	ErrBundleTooLarge       = errors.New("asset bundle exceeds size limit")
	ErrEmptyExportSelection = errors.New("at least one asset module must be selected for export")
	ErrDSHNotInstalled      = errors.New("dsh runtime is not installed or ready")
	ErrPersonaNotFound      = errors.New("dsh persona card not found")
)

// PersonaStore abstracts DSH persona listing and online/offline staging without coupling bundle to provider/dsh.
type PersonaStore interface {
	ListPersonas(ctx context.Context) protocol.DSHPersonaListResponse
	ApplyOrStagePersona(ctx context.Context, name, content string, activate bool) (staged bool, err error)
}

// MinigameStore abstracts minigame package import/export, content fingerprinting and per-character
// companion bindings access under minigame.Manager synchronization so bundle orchestration never
// bypasses domain locks.
type MinigameStore interface {
	ExportCharacterBindingsJSON(ctx context.Context, modelID string) ([]byte, bool, error)
	ImportCharacterBindingsJSON(ctx context.Context, modelID string, raw []byte) error
	MergeCharacterBindingsJSON(ctx context.Context, modelID string, raw []byte, selection []string) ([]string, error)
	DeleteCharacterBindings(ctx context.Context, modelID string) error
	ImportZip(ctx context.Context, readerAt io.ReaderAt, size int64, overrideID, modelID string, overwrite bool) (protocol.ImportMinigameResponse, error)
	WriteGameToZipLayer(ctx context.Context, gameID string, zw *zip.Writer, prefix string) error
	DescribeLocalGame(ctx context.Context, gameID string) (protocol.MinigameManifest, string, bool, error)
	DeleteGame(ctx context.Context, gameID string) (protocol.MinigameDeleteResponse, error)
}

// SettingsStore abstracts SQLite app_settings access for factory seed idempotency.
type SettingsStore interface {
	GetSetting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
}

// ImportOptions configures conflict resolution and activation during bundle import.
type ImportOptions struct {
	RequestedLive2DID   string
	RequestedPackID     string
	OverrideName        string
	OverrideDescription string
	OverwriteExisting   bool
	AllowBuiltinTarget  bool
	Activate            bool
	PreserveBuiltinFlag bool
}

type personaPayload struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// Service orchestrates unified asset bundle ZIPs (live2d/ + dsh-persona/ + dsh-plugins/ + voice-pack/ + minigames/)
// and cold-start clean factory seed initialization across live2d, petassets, pack, minigame, persona, and plugin-config domains.
type Service struct {
	live2d    *live2d.Manager
	petAssets *petassets.Manager
	packs     *pack.Loader
	minigames MinigameStore
	personas  PersonaStore
	plugins   PluginConfigStore
	settings  SettingsStore
	logger    *slog.Logger
}

func NewService(
	live2dMgr *live2d.Manager,
	petAssetsMgr *petassets.Manager,
	packLoader *pack.Loader,
	minigameStore MinigameStore,
	personas PersonaStore,
	plugins PluginConfigStore,
	settings SettingsStore,
	logger *slog.Logger,
) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		live2d:    live2dMgr,
		petAssets: petAssetsMgr,
		packs:     packLoader,
		minigames: minigameStore,
		personas:  personas,
		plugins:   plugins,
		settings:  settings,
		logger:    logger,
	}
}

// ExportBundle builds a standard multi-folder ZIP containing any requested subset of
// live2d/ (model + display framing + character-scoped pet-assets & rules), dsh-persona/, dsh-plugins/,
// voice-pack/ and minigames/ as selected by the export request.
func (s *Service) ExportBundle(ctx context.Context, req protocol.BundleExportRequest, w io.Writer) (protocol.BundleManifest, error) {
	if err := ctx.Err(); err != nil {
		return protocol.BundleManifest{}, err
	}
	modelID := strings.TrimSpace(req.Live2DModelID)
	packID := strings.TrimSpace(req.VoicePackID)
	personaName := strings.TrimSpace(req.PersonaName)
	minigameExports, err := s.validateMinigameExports(ctx, req.MinigameIDs)
	if err != nil {
		return protocol.BundleManifest{}, err
	}
	if modelID == "" && packID == "" && personaName == "" && len(minigameExports) == 0 && !req.IncludePluginConfig {
		return protocol.BundleManifest{}, fmt.Errorf("%w: 请至少选择一项要导出的内容（形象 / 语音包 / DSH 角色卡 / 插件配置 / 小游戏）", ErrEmptyExportSelection)
	}

	// Pre-validate persona availability before writing any bytes to the archive stream.
	var personaToExport *personaPayload
	if personaName != "" {
		if s.personas == nil {
			return protocol.BundleManifest{}, fmt.Errorf("%w: 当前未连接 DSH 角色卡服务", ErrDSHNotInstalled)
		}
		list := s.personas.ListPersonas(ctx)
		if !list.DSHInstalled {
			return protocol.BundleManifest{}, fmt.Errorf("%w: 尚未安装 DSH 运行环境，无法导出 DSH 角色卡", ErrDSHNotInstalled)
		}
		for _, c := range list.Cards {
			if strings.EqualFold(strings.TrimSpace(c.Name), personaName) {
				personaToExport = &personaPayload{Name: c.Name, Content: c.Content}
				break
			}
		}
		if personaToExport == nil {
			if !list.DSHReady {
				return protocol.BundleManifest{}, fmt.Errorf("%w: DSH 尚未启动就绪，请稍候或在后台打开 DSH 控制台后重试", ErrDSHNotInstalled)
			}
			return protocol.BundleManifest{}, fmt.Errorf("%w: 未找到名为 %q 的 DSH 角色卡", ErrPersonaNotFound, personaName)
		}
	}

	var pluginConfigToExport *protocol.BundlePluginConfig
	if req.IncludePluginConfig {
		if s.plugins == nil {
			return protocol.BundleManifest{}, fmt.Errorf("%w: 当前未连接 DSH 插件配置服务", ErrDSHNotInstalled)
		}
		cfg, found, pErr := s.plugins.ExportPluginConfig(ctx)
		if pErr != nil {
			return protocol.BundleManifest{}, pErr
		}
		if !found {
			return protocol.BundleManifest{}, fmt.Errorf("%w: 未找到 DSH 记忆插件配置（%s），请先完成 DSH 初始化后再导出", ErrPluginConfigNotFound, fishMemoryConfigFileName)
		}
		pluginConfigToExport = &cfg
	}

	var packZipPath string
	var packView *protocol.CharacterPackView
	if packID != "" {
		if s.packs == nil {
			return protocol.BundleManifest{}, fmt.Errorf("%w: 语音包服务未初始化", ErrInvalidBundle)
		}
		tmpStage, mkErr := os.MkdirTemp("", "muxiaokui-pack-export-")
		if mkErr != nil {
			return protocol.BundleManifest{}, fmt.Errorf("create pack export staging dir: %w", mkErr)
		}
		defer func() { _ = os.RemoveAll(tmpStage) }()
		packZipPath = filepath.Join(tmpStage, "voice-pack.zip")
		pf, cErr := os.OpenFile(packZipPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if cErr != nil {
			return protocol.BundleManifest{}, fmt.Errorf("create pack export temp zip: %w", cErr)
		}
		expErr := s.packs.ExportPackZip(ctx, packID, pf)
		clsErr := pf.Close()
		if expErr != nil {
			return protocol.BundleManifest{}, expErr
		}
		if clsErr != nil {
			return protocol.BundleManifest{}, clsErr
		}
		if listResp, err := s.packs.ListPacks(ctx); err == nil {
			for i := range listResp.Items {
				if strings.EqualFold(listResp.Items[i].ID, packID) {
					cp := listResp.Items[i]
					packView = &cp
					break
				}
			}
		}
	}

	zw := zip.NewWriter(w)
	manifest := protocol.BundleManifest{
		SchemaVersion: protocol.BundleSchemaVersion,
		Name:          strings.TrimSpace(req.ArchiveName),
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
		Includes:      []string{},
	}

	if modelID != "" {
		if s.live2d == nil {
			_ = zw.Close()
			return protocol.BundleManifest{}, fmt.Errorf("%w: Live2D 模型服务未初始化", ErrInvalidBundle)
		}
		view, err := s.live2d.ExportModelToZip(ctx, modelID, zw, protocol.BundleFolderLive2D+"/model")
		if err != nil {
			_ = zw.Close()
			return protocol.BundleManifest{}, err
		}
		if err := writeLive2DBundlePrefs(zw, view); err != nil {
			_ = zw.Close()
			return protocol.BundleManifest{}, err
		}
		if s.petAssets != nil {
			charPetMgr, pErr := s.petAssets.ForCharacter(view.ID)
			if pErr != nil {
				_ = zw.Close()
				return protocol.BundleManifest{}, pErr
			}
			if err := charPetMgr.ExportCharacterAssetsToZip(ctx, zw, protocol.BundleFolderLive2D+"/pet-assets"); err != nil {
				_ = zw.Close()
				return protocol.BundleManifest{}, err
			}
		}
		if s.minigames != nil {
			mbRaw, hasBindings, mbErr := s.minigames.ExportCharacterBindingsJSON(ctx, view.ID)
			if mbErr != nil {
				_ = zw.Close()
				return protocol.BundleManifest{}, mbErr
			}
			if hasBindings {
				if err := writeZipBytes(zw, protocol.BundleFolderLive2D+"/"+minigameBindingsFileName, mbRaw); err != nil {
					_ = zw.Close()
					return protocol.BundleManifest{}, err
				}
			}
		}
		manifest.Includes = append(manifest.Includes, protocol.BundleFolderLive2D)
		manifest.Live2D = &protocol.BundleLive2DMeta{
			ID:          view.ID,
			Name:        view.Name,
			Description: view.Description,
			Display:     view.Display,
		}
		if manifest.Name == "" {
			manifest.Name = view.Name
		}
	}

	if personaToExport != nil {
		raw, err := json.MarshalIndent(personaToExport, "", "  ")
		if err != nil {
			_ = zw.Close()
			return protocol.BundleManifest{}, err
		}
		if err := writeZipBytes(zw, protocol.BundleFolderDSHPersona+"/"+personaFileName, append(raw, '\n')); err != nil {
			_ = zw.Close()
			return protocol.BundleManifest{}, err
		}
		manifest.Includes = append(manifest.Includes, protocol.BundleFolderDSHPersona)
		manifest.DSHPersona = &protocol.BundlePersonaMeta{Name: personaToExport.Name}
		if manifest.Name == "" {
			manifest.Name = personaToExport.Name
		}
	}

	if pluginConfigToExport != nil {
		if err := writePluginConfigToZip(zw, *pluginConfigToExport); err != nil {
			_ = zw.Close()
			return protocol.BundleManifest{}, err
		}
		manifest.Includes = append(manifest.Includes, protocol.BundleFolderDSHPlugins)
	}

	if packID != "" {
		if err := copyZipFileEntriesWithPrefix(zw, packZipPath, protocol.BundleFolderVoicePack); err != nil {
			_ = zw.Close()
			return protocol.BundleManifest{}, err
		}
		manifest.Includes = append(manifest.Includes, protocol.BundleFolderVoicePack)
		packName := packID
		if packView != nil && strings.TrimSpace(packView.Name) != "" {
			packName = packView.Name
		}
		manifest.VoicePack = &protocol.BundleVoicePackMeta{ID: packID, Name: packName}
		if manifest.Name == "" {
			manifest.Name = packName
		}
	}

	if len(minigameExports) > 0 {
		for _, mg := range minigameExports {
			if err := s.minigames.WriteGameToZipLayer(ctx, mg.ID, zw, protocol.BundleFolderMinigames+"/"+mg.ID); err != nil {
				_ = zw.Close()
				return protocol.BundleManifest{}, err
			}
			manifest.Minigames = append(manifest.Minigames, protocol.BundleMinigameMeta{ID: mg.ID, Name: mg.Name, Version: mg.Version})
		}
		manifest.Includes = append(manifest.Includes, protocol.BundleFolderMinigames)
		if manifest.Name == "" && len(minigameExports) == 1 {
			manifest.Name = minigameExports[0].Name
		}
	}

	if manifest.Name == "" {
		manifest.Name = "companion-bundle"
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		_ = zw.Close()
		return protocol.BundleManifest{}, err
	}
	if err := writeZipBytes(zw, manifestFileName, append(manifestBytes, '\n')); err != nil {
		_ = zw.Close()
		return protocol.BundleManifest{}, err
	}
	if err := zw.Close(); err != nil {
		return protocol.BundleManifest{}, fmt.Errorf("finalize bundle zip: %w", err)
	}
	return manifest, nil
}
