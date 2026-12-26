package protocol

// BundleSelection is the incremental-update checklist returned by the Studio import preview panel.
// Incremental import applies only the listed new/changed entries and leaves everything else untouched.
type BundleSelection struct {
	Model          bool     `json:"model,omitempty"`
	Items          []string `json:"items,omitempty"`
	Animations     []string `json:"animations,omitempty"`
	Rules          []string `json:"rules,omitempty"`
	StateVars      []string `json:"stateVars,omitempty"`
	ItemCategories []string `json:"itemCategories,omitempty"`
	VoiceGroups    []string `json:"voiceGroups,omitempty"`
	VoiceSlots     []string `json:"voiceSlots,omitempty"`
	VoiceLines     []string `json:"voiceLines,omitempty"` // "<slot>/<lineId>"
	Minigames      []string `json:"minigames,omitempty"`
	Bindings       []string `json:"bindings,omitempty"` // "<gameId>/<eventKey>"
	Persona        bool     `json:"persona,omitempty"`
	Plugins        bool     `json:"plugins,omitempty"`
}

// BundlePreviewEntryStatus values: a preview only lists entries that are new or changed.
const (
	BundlePreviewStatusNew     = "new"
	BundlePreviewStatusChanged = "changed"
)

type BundlePreviewEntry struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Status string `json:"status"` // "new" | "changed"
}

type BundlePreviewBinding struct {
	GameID      string   `json:"gameId"`
	EventKey    string   `json:"eventKey"`
	Mode        string   `json:"mode"`
	Status      string   `json:"status"` // "new" | "changed"
	MissingRefs []string `json:"missingRefs,omitempty"`
}

type BundlePreviewLive2D struct {
	ID             string                 `json:"id"`
	Name           string                 `json:"name"`
	Exists         bool                   `json:"exists"`
	Builtin        bool                   `json:"builtin,omitempty"` // Retained as false for wire compatibility with existing clients.
	ModelChanged   bool                   `json:"modelChanged,omitempty"`
	Items          []BundlePreviewEntry   `json:"items,omitempty"`
	Animations     []BundlePreviewEntry   `json:"animations,omitempty"`
	Rules          []BundlePreviewEntry   `json:"rules,omitempty"`
	StateVars      []BundlePreviewEntry   `json:"stateVars,omitempty"`
	ItemCategories []BundlePreviewEntry   `json:"itemCategories,omitempty"`
	Bindings       []BundlePreviewBinding `json:"bindings,omitempty"`
}

type BundlePreviewVoiceSlot struct {
	Slot   string `json:"slot"`
	Label  string `json:"label"`
	Status string `json:"status"` // "new" | "changed"
}

type BundlePreviewVoiceLine struct {
	SlotID string `json:"slotId"`
	LineID string `json:"lineId"`
	Text   string `json:"text"`
	Status string `json:"status"` // "new" | "changed"
}

type BundlePreviewVoicePack struct {
	ID     string                   `json:"id"`
	Name   string                   `json:"name"`
	Exists bool                     `json:"exists"`
	Groups []BundlePreviewEntry     `json:"groups,omitempty"`
	Slots  []BundlePreviewVoiceSlot `json:"slots,omitempty"`
	Lines  []BundlePreviewVoiceLine `json:"lines,omitempty"`
}

type BundlePreviewMinigame struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Version    string `json:"version"`
	EventCount int    `json:"eventCount"`
	Exists     bool   `json:"exists"`
	Changed    bool   `json:"changed,omitempty"`
}

type BundlePreviewPersona struct {
	Name   string `json:"name"`
	Exists bool   `json:"exists"`
}

// BundlePreviewPluginConfig reports whether applying the bundled fish-memory plugin config
// would change any effective local value.
type BundlePreviewPluginConfig struct {
	Changed bool `json:"changed"`
}

type BundlePreviewPlugins struct {
	FishMemory *BundlePreviewPluginConfig `json:"fishMemory,omitempty"`
}

type BundlePreviewResponse struct {
	DetectedFormat string                  `json:"detectedFormat"` // "bundle" | "raw-live2d" | "legacy-pack"
	Manifest       *BundleManifest         `json:"manifest,omitempty"`
	Live2D         *BundlePreviewLive2D    `json:"live2d,omitempty"`
	VoicePack      *BundlePreviewVoicePack `json:"voicePack,omitempty"`
	Minigames      []BundlePreviewMinigame `json:"minigames,omitempty"`
	Persona        *BundlePreviewPersona   `json:"persona,omitempty"`
	Plugins        *BundlePreviewPlugins   `json:"plugins,omitempty"`
	Warnings       []string                `json:"warnings,omitempty"`
}

type BundleMinigameMeta struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// BundleAppliedSummary reports which entries an incremental import actually applied.
type BundleAppliedSummary struct {
	ModelUpdated    bool     `json:"modelUpdated,omitempty"`
	Items           []string `json:"items,omitempty"`
	Animations      []string `json:"animations,omitempty"`
	Rules           []string `json:"rules,omitempty"`
	StateVars       []string `json:"stateVars,omitempty"`
	ItemCategories  []string `json:"itemCategories,omitempty"`
	VoiceGroups     []string `json:"voiceGroups,omitempty"`
	VoiceSlots      []string `json:"voiceSlots,omitempty"`
	VoiceLines      []string `json:"voiceLines,omitempty"`
	Minigames       []string `json:"minigames,omitempty"`
	Bindings        []string `json:"bindings,omitempty"`
	SkippedBindings []string `json:"skippedBindings,omitempty"`
	PersonaApplied  bool     `json:"personaApplied,omitempty"`
	PluginsApplied  bool     `json:"pluginsApplied,omitempty"`
}
