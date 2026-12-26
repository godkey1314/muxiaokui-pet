package protocol

// Standard folder names inside the unified companion asset bundle archive.
const (
	BundleFolderLive2D     = "live2d"
	BundleFolderDSHPersona = "dsh-persona"
	BundleFolderDSHPlugins = "dsh-plugins"
	BundleFolderVoicePack  = "voice-pack"
	BundleFolderMinigames  = "minigames"
	BundleSchemaVersion    = 1
)

type BundleManifest struct {
	SchemaVersion int                  `json:"schemaVersion"`
	Name          string               `json:"name"`
	CreatedAt     string               `json:"createdAt,omitempty"`
	Includes      []string             `json:"includes"`
	Live2D        *BundleLive2DMeta    `json:"live2d,omitempty"`
	DSHPersona    *BundlePersonaMeta   `json:"dshPersona,omitempty"`
	VoicePack     *BundleVoicePackMeta `json:"voicePack,omitempty"`
	Minigames     []BundleMinigameMeta `json:"minigames,omitempty"`
}

type BundleLive2DMeta struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Description string              `json:"description,omitempty"`
	Display     Live2DDisplayConfig `json:"display"`
}

type BundlePersonaMeta struct {
	Name string `json:"name"`
}

type BundleVoicePackMeta struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type BundleExportRequest struct {
	Live2DModelID       string   `json:"live2dModelId,omitempty"`
	VoicePackID         string   `json:"voicePackId,omitempty"`
	PersonaName         string   `json:"personaName,omitempty"`
	ArchiveName         string   `json:"archiveName,omitempty"`
	MinigameIDs         []string `json:"minigameIds,omitempty"`
	IncludePluginConfig bool     `json:"includePluginConfig,omitempty"`
}

type BundleImportResult struct {
	DetectedFormat string                `json:"detectedFormat"` // "bundle" | "raw-live2d" | "legacy-pack"
	Includes       []string              `json:"includes"`
	Live2D         *Live2DModelView      `json:"live2d,omitempty"`
	VoicePack      *CharacterPackView    `json:"voicePack,omitempty"`
	PersonaName    string                `json:"personaName,omitempty"`
	PersonaStaged  bool                  `json:"personaStaged,omitempty"`
	Warnings       []string              `json:"warnings,omitempty"`
	Applied        *BundleAppliedSummary `json:"applied,omitempty"`
}

// BundlePluginConfig is the portable DSH companion plugin configuration carried under dsh-plugins/.
type BundlePluginConfig struct {
	FishMemory *BundleFishMemoryConfig `json:"fishMemory,omitempty"`
}

// BundleFishMemoryConfig mirrors the portable subset of dsh-fish-memory's fish-memory-config.json:
// global switch, memory grouping mode, pronouns and tuning policy. Per-session switches, per-workspace
// display names (keyed by workspace directory name) and memory stores are machine-local and never exported.
type BundleFishMemoryConfig struct {
	GlobalSwitch *bool              `json:"全局开关,omitempty"`
	Mode         string             `json:"模式,omitempty"`
	UserPronoun  string             `json:"userPronoun,omitempty"`
	SelfPronoun  string             `json:"selfPronoun,omitempty"`
	Policy       map[string]float64 `json:"policy,omitempty"`
}

// bundleFishMemoryPolicyKeys is the single source of truth for the dsh-fish-memory@1.6.9 policy tuning
// keys accepted by portable plugin configuration (the plugin's DEFAULT_POLICY / POLICY_SPEC keys).
var bundleFishMemoryPolicyKeys = map[string]struct{}{
	"baselineWeight": {}, "activationWeight": {}, "importanceWeight": {}, "emotionWeight": {},
	"baseHalfLifeDays": {}, "emotionHalfLifeDays": {},
	"threshold": {}, "maxItems": {}, "maxChars": {}, "dailyQuota": {}, "rarityK": {}, "queryGate": {},
	"repeatWindow": {}, "factCap": {}, "补上文": {}, "没命中沿用上一条": {}, "unknownActivation": {},
}

// IsBundleFishMemoryPolicyKey reports whether key is a tunable dsh-fish-memory policy field.
func IsBundleFishMemoryPolicyKey(key string) bool {
	_, ok := bundleFishMemoryPolicyKeys[key]
	return ok
}
