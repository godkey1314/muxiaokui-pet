package pack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"muxiaokui-companion/internal/fsutil"
)

const (
	PrivatePackPrefix      = "local-"
	settingActivePackID    = "active_pack_id"
	maxManifestBytes       = 256 * 1024
	MaxRefAudioBytes       = 16 * 1024 * 1024
	MaxUploadAudioBytes    = 32 * 1024 * 1024
	MaxBackdropImageBytes  = 20 * 1024 * 1024
	MaxBackdropVideoBytes  = 128 * 1024 * 1024
	MaxImportZipBytes      = 256 * 1024 * 1024
	MaxImportUnpackedBytes = 300 * 1024 * 1024
	maxImportZipFiles      = 512
	maxImageDimension      = 8192
	minRefAudioDurationSec = 0.5
	maxRefAudioDurationSec = 60.0
	maxVideoDurationSec    = 60.0
	maxFFmpegHeadBytes     = 16 * 1024
	maxFFmpegTailBytes     = 16 * 1024
	maxConcurrentTranscode = 2
	maxNameRunes           = 80
	maxDescriptionRunes    = 500
	maxPromptRunes         = 8000
	maxRefTextRunes        = 500
)

var (
	ErrInvalidPackID     = errors.New("invalid character pack id")
	ErrPackNotFound      = errors.New("character pack not found")
	ErrPackAlreadyExists = errors.New("character pack already exists")
	ErrPackBusy          = errors.New("character pack files are currently in use")
	ErrManifestMissing   = errors.New("character pack manifest not found")
	ErrRefAudioMissing   = errors.New("character pack reference audio not configured or missing")
	ErrBackdropMissing   = errors.New("character pack backdrop media not configured or missing")
	ErrInvalidSlot       = errors.New("invalid character pack media slot")
	ErrInvalidMedia      = errors.New("invalid media file")
	ErrMediaTooLarge     = errors.New("media file exceeds size limit")
	ErrUnsafeArchive     = errors.New("unsafe or invalid character pack zip archive")
	ErrFFmpegUnavailable = errors.New("portable ffmpeg binary not ready")
	ErrSettingsReadOnly  = errors.New("active pack persistence store unavailable")
)

// SettingReader is the minimal store surface needed to read the active character pack pointer.
type SettingReader interface {
	GetSetting(ctx context.Context, key string) (string, bool, error)
}

// SettingWriter is optionally implemented by stores supporting active pack persistence.
type SettingWriter interface {
	SetSetting(ctx context.Context, key, value string) error
}

type MediaMeta struct {
	Width       int     `json:"width,omitempty"`
	Height      int     `json:"height,omitempty"`
	DurationSec float64 `json:"durationSec,omitempty"`
}

type MediaSpec struct {
	Backdrop string               `json:"backdrop,omitempty"`
	Meta     map[string]MediaMeta `json:"meta,omitempty"`
}

type VoiceSpec struct {
	RefAudio string `json:"refAudio"`
	RefText  string `json:"refText"`
}

type Manifest struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Version      string    `json:"version"`
	Description  string    `json:"description"`
	SystemPrompt string    `json:"systemPrompt"`
	Media        MediaSpec `json:"media"`
	Voice        VoiceSpec `json:"voice"`
	DouyinURL    string    `json:"douyinUrl,omitempty"`
}

// VoiceRef carries a validated absolute local reference audio path and transcript for zero-shot voice cloning.
type VoiceRef struct {
	PackID       string
	RefAudioPath string
	RefText      string
}

// ResolvedMedia carries a validated local media file path and metadata for streaming responses.
type ResolvedMedia struct {
	PackID     string
	Path       string
	MimeType   string
	Kind       string // video | image | audio
	VersionTag string
}

type Loader struct {
	packsDir   string
	settings   SettingReader
	transcoder *mediaTranscoder
	synthGate  *voiceSynthGate

	mu           sync.RWMutex
	testVoiceDir string
}

func NewLoader(packsDir string, settings SettingReader) *Loader {
	cleaned := strings.TrimSpace(packsDir)
	if cleaned == "" {
		cleaned = "./packs"
	}
	if abs, err := filepath.Abs(filepath.Clean(cleaned)); err == nil {
		cleaned = abs
	}
	return &Loader{
		packsDir:   cleaned,
		settings:   settings,
		transcoder: newMediaTranscoder(maxConcurrentTranscode),
		synthGate:  newVoiceSynthGate(),
	}
}

func (l *Loader) SetRuntimeDir(runtimeDir string) {
	l.transcoder.SetRuntimeDir(runtimeDir)
}

func (l *Loader) SetFFmpegPath(binPath string) {
	l.transcoder.SetFFmpegPath(binPath)
}

func (l *Loader) PacksDir() string {
	return l.packsDir
}

func (l *Loader) ResolveFFmpegBinary() (string, error) {
	return l.transcoder.ResolveFFmpegBinary()
}

// ValidatePackID verifies a character pack identifier is syntactically safe for read/export operations.
func (l *Loader) ValidatePackID(packID string) error {
	id := strings.TrimSpace(packID)
	if !isValidPackID(id) {
		return fmt.Errorf("%w: 角色包标识仅支持小写字母、数字、短横线与下划线（1~64 字符）", ErrInvalidPackID)
	}
	return nil
}

// ValidateWritablePackID restricts all write/delete operations strictly to private local-* directories ignored by .gitignore.
func (l *Loader) ValidateWritablePackID(packID string) error {
	id := strings.TrimSpace(packID)
	if !isValidPrivatePackID(id) {
		return fmt.Errorf("%w: 写操作仅允许针对私有角色包（须以 %q 开头且仅含小写字母/数字/短横线/下划线）", ErrInvalidPackID, PrivatePackPrefix)
	}
	return nil
}

func (l *Loader) ActivePackID(ctx context.Context) string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.activePackIDLocked(ctx)
}

func (l *Loader) activePackIDLocked(ctx context.Context) string {
	if l.settings != nil {
		if raw, ok, err := l.settings.GetSetting(ctx, settingActivePackID); err == nil && ok {
			candidate := strings.TrimSpace(raw)
			if isValidPackID(candidate) {
				if _, _, loadErr := l.loadManifestLocked(candidate); loadErr == nil {
					return candidate
				}
			}
		}
	}
	return ""
}

func (l *Loader) LoadManifest(packID string) (Manifest, string, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.loadManifestLocked(packID)
}

func (l *Loader) loadManifestLocked(packID string) (Manifest, string, error) {
	id := strings.TrimSpace(packID)
	if !isValidPackID(id) {
		return Manifest{}, "", fmt.Errorf("%w: %q", ErrInvalidPackID, packID)
	}
	packDir, err := safeJoin(l.packsDir, id)
	if err != nil {
		return Manifest{}, "", fmt.Errorf("%w: %w", ErrInvalidPackID, err)
	}
	manifestPath, err := resolveContainedFile(l.packsDir, packDir, "manifest.json")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Manifest{}, "", fmt.Errorf("%w: %s", ErrManifestMissing, id)
		}
		return Manifest{}, "", fmt.Errorf("resolve manifest path: %w", err)
	}
	info, statErr := os.Stat(manifestPath)
	if statErr != nil {
		return Manifest{}, "", fmt.Errorf("stat manifest: %w", statErr)
	}
	if info.IsDir() || info.Size() > maxManifestBytes {
		return Manifest{}, "", fmt.Errorf("invalid manifest file for pack %s", id)
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return Manifest{}, "", fmt.Errorf("read manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, "", fmt.Errorf("parse manifest %s: %w", id, err)
	}
	if strings.TrimSpace(m.ID) == "" {
		m.ID = id
	}
	return m, packDir, nil
}

func (l *Loader) loadActiveManifestLocked(ctx context.Context) (string, Manifest, string, error) {
	packID := l.activePackIDLocked(ctx)
	if packID == "" {
		return "", Manifest{}, "", fmt.Errorf("%w: 当前没有激活的角色包", ErrPackNotFound)
	}
	m, packDir, err := l.loadManifestLocked(packID)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return "", Manifest{}, "", fmt.Errorf("%w: %s", ErrPackNotFound, packID)
		}
		return "", Manifest{}, "", err
	}
	return packID, m, packDir, nil
}

func (l *Loader) nextAvailablePackIDLocked(excludeID string) string {
	entries, err := os.ReadDir(l.packsDir)
	if err != nil {
		return ""
	}
	candidates := make([]string, 0, len(entries))
	for _, ent := range entries {
		name := ent.Name()
		if strings.EqualFold(name, excludeID) || strings.HasPrefix(name, ".") || !isValidPrivatePackID(name) {
			continue
		}
		if _, _, loadErr := l.loadManifestLocked(name); loadErr != nil {
			continue
		}
		candidates = append(candidates, name)
	}
	if len(candidates) == 0 {
		return ""
	}
	sort.Strings(candidates)
	return candidates[0]
}

// CreateStagingDir creates an isolated temporary directory inside packsDir (same volume for atomic rename).
func (l *Loader) CreateStagingDir(prefix string) (string, error) {
	return l.createStagingDir(prefix)
}

func (l *Loader) createStagingDir(prefix string) (string, error) {
	if err := os.MkdirAll(l.packsDir, 0o755); err != nil {
		return "", fmt.Errorf("ensure packs dir: %w", err)
	}
	if rootInfo, err := os.Lstat(l.packsDir); err != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: packs root dir is invalid or symlink", ErrInvalidPackID)
	}
	realPacks, err := filepath.EvalSymlinks(l.packsDir)
	if err != nil {
		return "", fmt.Errorf("resolve packs dir: %w", err)
	}
	fsutil.PruneStaleStagingDirs(realPacks, fsutil.StaleStagingAge, []string{".staging-"})
	token := randomHex(8)
	dir := filepath.Join(realPacks, ".staging-"+prefix+token)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create staging dir: %w", err)
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("invalid staging dir")
	}
	return dir, nil
}

func writeManifestAtomic(packDir string, m Manifest) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}
	raw = append(raw, '\n')
	tmpPath := filepath.Join(packDir, ".manifest."+randomHex(4)+".tmp")
	if err := os.WriteFile(tmpPath, raw, 0o644); err != nil {
		return fmt.Errorf("write temp manifest: %w", err)
	}
	dstPath := filepath.Join(packDir, "manifest.json")
	if err := fsutil.RenameWithRetry(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace manifest: %w", err)
	}
	return nil
}
