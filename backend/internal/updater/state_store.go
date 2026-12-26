package updater

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/redact"
)

const (
	settingKeyUpdateConfig = "app_update_config_json"
	installedStateFilename = "installed-state.json"
	lastResultFilename     = "last-result.json"
	maxChannelLen          = 32
)

// SettingsStore is the narrow persistence contract injected from store.Store.
type SettingsStore interface {
	GetSetting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
}

// StateStore encapsulates update config, runtime staging/backup directories,
// installed-state.json, and last-result.json persistence.
type StateStore struct {
	runtimeDir          string
	defaultManifestURL  string
	fallbackManifestURL string
	settings            SettingsStore
	logger              *slog.Logger
}

type storedUpdateConfig struct {
	ManifestURL     string `json:"manifestUrl"`
	ManifestCleared bool   `json:"manifestCleared,omitempty"`
	Channel         string `json:"channel"`
	AutoCheck       bool   `json:"autoCheck"`
}

func NewStateStore(runtimeDir, defaultManifestURL, fallbackManifestURL string, settings SettingsStore, logger *slog.Logger) *StateStore {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &StateStore{
		runtimeDir:          mustAbsClean(runtimeDir),
		defaultManifestURL:  strings.TrimSpace(defaultManifestURL),
		fallbackManifestURL: strings.TrimSpace(fallbackManifestURL),
		settings:            settings,
		logger:              logger,
	}
}

func (s *StateStore) TempUploadDir() string {
	return filepath.Join(s.runtimeDir, "updates", "uploads")
}

func (s *StateStore) DownloadDir(version string) string {
	return filepath.Join(s.runtimeDir, "updates", "downloads", sanitizePathToken(version))
}

func (s *StateStore) PrepareFreshStageDir(label string) (string, string, error) {
	tag := fmt.Sprintf("%s-%d-%s", sanitizePathToken(label), time.Now().UnixNano(), randomShortHex(4))
	stageDir := filepath.Join(s.runtimeDir, "updates", "staged", tag)
	payloadDir := filepath.Join(stageDir, "payload")
	if err := os.MkdirAll(payloadDir, 0o755); err != nil {
		return "", "", err
	}
	return stageDir, payloadDir, nil
}

func (s *StateStore) CreateBackupDir(fromVersion string) (string, error) {
	tag := fmt.Sprintf("%s-%s-%s", sanitizePathToken(fromVersion), time.Now().Format("20060102-150405"), randomShortHex(4))
	dir := filepath.Join(s.runtimeDir, "update-backup", tag)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

func (s *StateStore) WriteApplyPlan(plan ApplyPlanSpec) (string, error) {
	planPath := filepath.Join(plan.StagedDir, "plan.json")
	rawPlan, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return "", err
	}
	if err := fsutil.WriteFileAtomic(planPath, append(rawPlan, '\n'), 0o600); err != nil {
		return "", err
	}
	return planPath, nil
}

func (s *StateStore) StageUpdaterBinary(selfExe string) (string, error) {
	updaterExe := filepath.Join(s.runtimeDir, "updates", "bin", "updater.exe")
	if err := copyFileAtomic(selfExe, updaterExe, 0o755); err != nil {
		return "", err
	}
	return updaterExe, nil
}

func (s *StateStore) loadRawConfig(ctx context.Context) (storedUpdateConfig, bool) {
	if s.settings == nil {
		return storedUpdateConfig{}, false
	}
	raw, ok, err := s.settings.GetSetting(ctx, settingKeyUpdateConfig)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return storedUpdateConfig{}, false
	}
	var saved storedUpdateConfig
	if json.Unmarshal([]byte(raw), &saved) != nil {
		return storedUpdateConfig{}, false
	}
	return saved, true
}

func validConfiguredURL(raw string) string {
	if raw == "" {
		return ""
	}
	if _, err := ValidateUpdateURL(raw); err != nil {
		return ""
	}
	return raw
}

func (s *StateStore) LoadConfig(ctx context.Context) protocol.UpdateConfig {
	cfg := protocol.UpdateConfig{
		ManifestURL: validConfiguredURL(s.defaultManifestURL),
		Channel:     "release",
		AutoCheck:   true,
	}
	saved, ok := s.loadRawConfig(ctx)
	if !ok {
		return cfg
	}
	trimmedURL := strings.TrimSpace(saved.ManifestURL)
	if trimmedURL != "" {
		if _, err := ValidateUpdateURL(trimmedURL); err == nil {
			cfg.ManifestURL = trimmedURL
		}
	} else if saved.ManifestCleared {
		cfg.ManifestURL = ""
	}
	if ch := strings.TrimSpace(saved.Channel); isValidChannel(ch) {
		cfg.Channel = ch
	}
	cfg.AutoCheck = saved.AutoCheck
	return cfg
}

// ResolveManifestURLs returns the ordered, deduplicated list of validated manifest URLs to try during Check.
// An explicit overrideURL is validated strictly (fail-closed); configured default/fallback URLs are validated
// individually so one misconfigured source logs a warning without blocking another valid source.
func (s *StateStore) ResolveManifestURLs(ctx context.Context, overrideURL string) ([]string, error) {
	if trimmed := strings.TrimSpace(overrideURL); trimmed != "" {
		if _, err := ValidateUpdateURL(trimmed); err != nil {
			return nil, err
		}
		return []string{trimmed}, nil
	}
	saved, hasSaved := s.loadRawConfig(ctx)
	if hasSaved && saved.ManifestCleared && strings.TrimSpace(saved.ManifestURL) == "" {
		return nil, nil
	}

	candidates := make([]string, 0, 2)
	if hasSaved && strings.TrimSpace(saved.ManifestURL) != "" {
		candidates = append(candidates, strings.TrimSpace(saved.ManifestURL))
	} else if s.defaultManifestURL != "" {
		candidates = append(candidates, s.defaultManifestURL)
	}
	if s.fallbackManifestURL != "" {
		candidates = append(candidates, s.fallbackManifestURL)
	}

	out := make([]string, 0, len(candidates))
	for _, raw := range candidates {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		if _, err := ValidateUpdateURL(u); err != nil {
			s.logger.Warn("ignoring invalid configured update source url", "url", redact.Text(u), "error", redact.Text(err.Error()))
			continue
		}
		duplicate := false
		for _, existing := range out {
			if existing == u {
				duplicate = true
				break
			}
		}
		if !duplicate {
			out = append(out, u)
		}
	}
	return out, nil
}

func (s *StateStore) SaveConfig(ctx context.Context, cfg protocol.UpdateConfig) (protocol.UpdateConfig, error) {
	return s.PatchConfig(ctx, protocol.UpdateConfigPatch{
		ManifestURL: &cfg.ManifestURL,
		Channel:     &cfg.Channel,
		AutoCheck:   &cfg.AutoCheck,
	})
}

// PatchConfig updates only the fields explicitly present in patch so toggling autoCheck
// never pins a default URL or clears a fallback-only built-in update source.
func (s *StateStore) PatchConfig(ctx context.Context, patch protocol.UpdateConfigPatch) (protocol.UpdateConfig, error) {
	rawSaved, hasSaved := s.loadRawConfig(ctx)
	current := s.LoadConfig(ctx)

	storedURL := strings.TrimSpace(rawSaved.ManifestURL)
	manifestCleared := hasSaved && rawSaved.ManifestCleared
	if patch.ManifestURL != nil {
		nextURL := strings.TrimSpace(*patch.ManifestURL)
		if nextURL != "" {
			if _, err := ValidateUpdateURL(nextURL); err != nil {
				return protocol.UpdateConfig{}, err
			}
			manifestCleared = false
			if validDef := validConfiguredURL(s.defaultManifestURL); validDef != "" && nextURL == validDef {
				// Avoid pinning the current release's default URL when callers echo it back,
				// so future upgrades or environment overrides can switch the primary source seamlessly.
				storedURL = ""
			} else {
				storedURL = nextURL
			}
			current.ManifestURL = nextURL
		} else {
			storedURL = ""
			// Only record an explicit clear when at least one valid built-in source exists,
			// so clearing on a source-less or misconfigured build never locks out future valid upgrades.
			manifestCleared = validConfiguredURL(s.defaultManifestURL) != "" || validConfiguredURL(s.fallbackManifestURL) != ""
			current.ManifestURL = ""
		}
	}

	if patch.Channel != nil {
		nextCh := strings.TrimSpace(*patch.Channel)
		if nextCh == "" {
			nextCh = "release"
		}
		if !isValidChannel(nextCh) {
			return protocol.UpdateConfig{}, fmt.Errorf("%w: 更新通道仅允许 1~32 位字母、数字与 . _ + -", ErrInvalidConfig)
		}
		current.Channel = nextCh
	}

	if patch.AutoCheck != nil {
		current.AutoCheck = *patch.AutoCheck
	}

	if s.settings != nil {
		stored := storedUpdateConfig{
			ManifestURL:     storedURL,
			ManifestCleared: manifestCleared,
			Channel:         current.Channel,
			AutoCheck:       current.AutoCheck,
		}
		raw, err := json.Marshal(stored)
		if err != nil {
			return protocol.UpdateConfig{}, err
		}
		if err := s.settings.SetSetting(ctx, settingKeyUpdateConfig, string(raw)); err != nil {
			return protocol.UpdateConfig{}, err
		}
	}
	return current, nil
}

func (s *StateStore) LoadInstalledState() InstalledState {
	return loadInstalledState(s.runtimeDir)
}

// EffectiveCurrentVersion resolves the active logical version: when an incremental update only
// replaced web.zip (leaving server.exe untouched), installed-state.json carries the newer version
// so subsequent checks do not enter an infinite re-update loop.
func (s *StateStore) EffectiveCurrentVersion(binaryVersion string) string {
	binVer := strings.TrimSpace(binaryVersion)
	installed := s.LoadInstalledState()
	instVer := strings.TrimSpace(installed.Version)
	if instVer != "" && IsValidSemVer(instVer) && IsValidSemVer(binVer) {
		if CompareVersions(instVer, binVer) > 0 {
			return instVer
		}
	}
	return binVer
}

func (s *StateStore) LoadLastResult() *protocol.UpdateLastResult {
	return loadLastResult(s.runtimeDir)
}

func loadInstalledState(runtimeDir string) InstalledState {
	raw, err := os.ReadFile(filepath.Join(runtimeDir, "updates", installedStateFilename))
	if err != nil {
		return InstalledState{}
	}
	var st InstalledState
	if json.Unmarshal(raw, &st) != nil {
		return InstalledState{}
	}
	return st
}

func saveInstalledStateAfterApply(runtimeDir, version string, appliedComponents []string, patchHashes map[string]string) error {
	statePath := filepath.Join(runtimeDir, "updates", installedStateFilename)
	cur := loadInstalledState(runtimeDir)
	if cur.ComponentHashes == nil {
		cur.ComponentHashes = make(map[string]string)
	}
	// Clear cached hashes for every package kind touched by this apply before recording new ones,
	// so local patches without componentHashes never leave stale hashes behind.
	for _, kind := range kindsTouchedByComponents(appliedComponents) {
		delete(cur.ComponentHashes, kind)
	}
	for k, v := range patchHashes {
		kk := strings.ToLower(strings.TrimSpace(k))
		vv := strings.ToLower(strings.TrimSpace(v))
		if kk != "" && isValidSHA256Hex(vv) {
			cur.ComponentHashes[kk] = vv
		}
	}
	if v := strings.TrimSpace(version); IsValidSemVer(v) {
		cur.Version = v
	}
	cur.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.MarshalIndent(cur, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(statePath, append(raw, '\n'), 0o644)
}

func kindsTouchedByComponents(components []string) []string {
	seen := make(map[string]struct{}, 3)
	for _, comp := range components {
		switch comp {
		case TargetPlayerDist, TargetStudioDist, TargetVoiceSidecar, TargetUsageDoc:
			seen[protocol.UpdatePackageKindWeb] = struct{}{}
		case TargetServerBinary:
			seen[protocol.UpdatePackageKindServer] = struct{}{}
		case TargetPetLauncher, TargetStudioLauncher:
			seen[protocol.UpdatePackageKindLaunchers] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	return out
}

func loadLastResult(runtimeDir string) *protocol.UpdateLastResult {
	raw, err := os.ReadFile(filepath.Join(runtimeDir, "updates", lastResultFilename))
	if err != nil {
		return nil
	}
	var res protocol.UpdateLastResult
	if json.Unmarshal(raw, &res) != nil || res.Status == "" {
		return nil
	}
	return &res
}

func writeLastResult(runtimeDir string, plan ApplyPlanSpec, status string, rolledBack bool, msg string) {
	res := protocol.UpdateLastResult{
		Status:        status,
		FromVersion:   plan.FromVersion,
		TargetVersion: plan.TargetVersion,
		RolledBack:    rolledBack,
		Message:       msg,
		BackupDir:     plan.BackupDir,
		FinishedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	raw, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return
	}
	_ = fsutil.WriteFileAtomic(filepath.Join(runtimeDir, "updates", lastResultFilename), append(raw, '\n'), 0o644)
}

func isValidChannel(ch string) bool {
	if len(ch) == 0 || len(ch) > maxChannelLen {
		return false
	}
	for i := 0; i < len(ch); i++ {
		c := ch[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '+' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func mustAbsClean(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	abs, err := filepath.Abs(filepath.Clean(trimmed))
	if err != nil {
		return filepath.Clean(trimmed)
	}
	return abs
}

func randomShortHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func sanitizePathToken(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "._")
	if out == "" {
		return "unknown"
	}
	return out
}

func safeErrorSummary(err error, fallback string) string {
	if err == nil {
		return fallback
	}
	msg := redact.Text(strings.TrimSpace(err.Error()))
	if msg == "" || containsLocalFilesystemPath(msg) {
		return fallback
	}
	if idx := strings.LastIndex(msg, ": "); idx >= 0 && idx+2 < len(msg) {
		msg = strings.TrimSpace(msg[idx+2:])
	}
	if msg == "" {
		return fallback
	}
	return msg
}

// containsLocalFilesystemPath detects Windows drive/UNC paths (e.g. C:\..., C:/..., \\host\share)
// without false-matching URL scheme prefixes such as "https://".
func containsLocalFilesystemPath(s string) bool {
	if strings.Contains(s, ":\\") || strings.Contains(s, "\\\\") {
		return true
	}
	for i := 1; i+1 < len(s); i++ {
		if s[i] == ':' && s[i+1] == '/' {
			prev := s[i-1]
			isDrive := ((prev >= 'A' && prev <= 'Z') || (prev >= 'a' && prev <= 'z')) &&
				(i == 1 || !isASCIIAlphaNum(s[i-2]))
			if isDrive && (i+2 >= len(s) || s[i+2] != '/') {
				return true
			}
		}
	}
	return false
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}
