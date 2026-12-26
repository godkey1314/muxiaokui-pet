package protocol

// PetItemAnchor defines normalized positioning of an equippable pet item relative to the Live2D anchor.
// Valid bounds: OffsetX/OffsetY in [-1, 1], Scale in [0.1, 3.0], Rotation in [-180, 180].
type PetItemAnchor struct {
	OffsetX  float64 `json:"offsetX"`
	OffsetY  float64 `json:"offsetY"`
	Scale    float64 `json:"scale"`
	Rotation float64 `json:"rotation"`
}

// PetItemEquippable configures slot and Live2D anchor positioning for wearable items (e.g. headwear).
type PetItemEquippable struct {
	Slot   string        `json:"slot"` // "head" | "face" | "back" | "left_hand" | "right_hand"
	Anchor PetItemAnchor `json:"anchor"`
}

type PetItemView struct {
	ID             string              `json:"id"`
	Name           string              `json:"name"`
	Description    string              `json:"description"`
	Builtin        bool                `json:"builtin"`
	Enabled        bool                `json:"enabled"`
	Category       string              `json:"category"` // built-in ("headwear" | "food" | "toy") or custom category slug
	Draggable      bool                `json:"draggable"`
	PreferredZone  string              `json:"preferredZone"` // "head" | "mouth" | "body" | "any"
	InventoryOrder int                 `json:"inventoryOrder"`
	Equippable     *PetItemEquippable  `json:"equippable,omitempty"`
	FPS            float64             `json:"fps"`
	FrameCount     int                 `json:"frameCount"`
	Frames         []PetAssetFrameView `json:"frames"`
	VersionTag     string              `json:"versionTag"`
}

// PetItemCategorySpec defines a character-scoped inventory category tab (3 built-ins + custom categories).
type PetItemCategorySpec struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Icon    string `json:"icon"`
	Builtin bool   `json:"builtin,omitempty"`
}

type PetItemListResponse struct {
	PetAssetsDir string                `json:"petAssetsDir"`
	Categories   []PetItemCategorySpec `json:"categories"`
	Items        []PetItemView         `json:"items"`
}

type UpdatePetItemCategoriesRequest struct {
	Categories []PetItemCategorySpec `json:"categories"`
}

type UpdatePetItemRequest struct {
	Name            *string            `json:"name,omitempty"`
	Description     *string            `json:"description,omitempty"`
	Enabled         *bool              `json:"enabled,omitempty"`
	Category        *string            `json:"category,omitempty"`
	Draggable       *bool              `json:"draggable,omitempty"`
	PreferredZone   *string            `json:"preferredZone,omitempty"`
	InventoryOrder  *int               `json:"inventoryOrder,omitempty"`
	Equippable      *PetItemEquippable `json:"equippable,omitempty"`
	ClearEquippable *bool              `json:"clearEquippable,omitempty"`
	FPS             *float64           `json:"fps,omitempty"`
}

type PetAnimationPlacement struct {
	OffsetX     float64 `json:"offsetX"`
	OffsetY     float64 `json:"offsetY"`
	Scale       float64 `json:"scale"`
	Rotation    float64 `json:"rotation"`
	MotionStyle string  `json:"motionStyle,omitempty"` // "none" | "float" | "orbit" | "shake" | "pop"
}

type PetAssetFrameView struct {
	Filename  string `json:"filename"`
	URL       string `json:"url"`
	MimeType  string `json:"mimeType"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	SizeBytes int64  `json:"sizeBytes"`
}

type PetLive2DPerformanceSpec struct {
	Expression  string `json:"expression,omitempty"`
	MotionGroup string `json:"motionGroup,omitempty"`
	MotionLoop  bool   `json:"motionLoop,omitempty"`
}

type CreateLive2DPerformanceRequest struct {
	ID             string                    `json:"id,omitempty"`
	Name           string                    `json:"name"`
	Description    string                    `json:"description,omitempty"`
	Kind           string                    `json:"kind"` // must be "live2d_performance"
	Live2D         *PetLive2DPerformanceSpec `json:"live2d,omitempty"`
	StageEffect    string                    `json:"stageEffect,omitempty"`
	PropOverlayIDs []string                  `json:"propOverlayIds,omitempty"`
}

type PetAnimationView struct {
	ID             string                    `json:"id"`
	Name           string                    `json:"name"`
	Description    string                    `json:"description"`
	Builtin        bool                      `json:"builtin"`
	Kind           string                    `json:"kind"` // "pose_override" | "prop_overlay" | "live2d_performance"
	FPS            float64                   `json:"fps"`
	Loop           bool                      `json:"loop"`
	FadeMS         int                       `json:"fadeMs"`
	Placement      PetAnimationPlacement     `json:"placement"`
	Live2D         *PetLive2DPerformanceSpec `json:"live2d,omitempty"`
	StageEffect    string                    `json:"stageEffect,omitempty"`
	PropOverlayIDs []string                  `json:"propOverlayIds,omitempty"`
	MirrorOnMove   *bool                     `json:"mirrorOnMove,omitempty"`
	FrameCount     int                       `json:"frameCount"`
	Frames         []PetAssetFrameView       `json:"frames"`
	VersionTag     string                    `json:"versionTag"`
}

type PetAnimationListResponse struct {
	PetAssetsDir string             `json:"petAssetsDir"`
	Items        []PetAnimationView `json:"items"`
}

type UpdatePetAnimationRequest struct {
	Name           *string                   `json:"name,omitempty"`
	Description    *string                   `json:"description,omitempty"`
	Kind           *string                   `json:"kind,omitempty"`
	FPS            *float64                  `json:"fps,omitempty"`
	Loop           *bool                     `json:"loop,omitempty"`
	FadeMS         *int                      `json:"fadeMs,omitempty"`
	Placement      *PetAnimationPlacement    `json:"placement,omitempty"`
	Live2D         *PetLive2DPerformanceSpec `json:"live2d,omitempty"`
	StageEffect    *string                   `json:"stageEffect,omitempty"`
	PropOverlayIDs *[]string                 `json:"propOverlayIds,omitempty"`
	MirrorOnMove   *bool                     `json:"mirrorOnMove,omitempty"`
}
type PetAssetDeleteResponse struct {
	Status string `json:"status"`
	ID     string `json:"id"`
}

type VoicePackLineView struct {
	ID            string  `json:"id"`
	Text          string  `json:"text"`
	BubbleText    string  `json:"bubbleText"`
	SpeakerSlot   string  `json:"speakerSlot"`
	AudioReady    bool    `json:"audioReady"`
	AudioFilename string  `json:"audioFilename,omitempty"`
	AudioMime     string  `json:"audioMime,omitempty"`
	AudioURL      string  `json:"audioUrl,omitempty"`
	DurationSec   float64 `json:"durationSec,omitempty"`
	SampleRate    int     `json:"sampleRate,omitempty"`
	SizeBytes     int64   `json:"sizeBytes,omitempty"`
	VersionTag    string  `json:"versionTag,omitempty"`
	UpdatedAt     string  `json:"updatedAt,omitempty"`
}

type VoicePackGroup struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type VoicePackSlotView struct {
	Slot     string              `json:"slot"`
	Label    string              `json:"label"`
	Builtin  bool                `json:"builtin,omitempty"`
	GroupIDs []string            `json:"groupIds,omitempty"`
	Lines    []VoicePackLineView `json:"lines"`
}

type VoicePackView struct {
	PackID     string              `json:"packId"`
	ReadOnly   bool                `json:"readonly"`
	VersionTag string              `json:"versionTag"`
	Groups     []VoicePackGroup    `json:"groups"`
	Slots      []VoicePackSlotView `json:"slots"`
}

type VoicePackLineInput struct {
	ID          string `json:"id"`
	Text        string `json:"text"`
	BubbleText  string `json:"bubbleText"`
	SpeakerSlot string `json:"speakerSlot"`
}

type VoicePackSlotInput struct {
	Slot     string               `json:"slot"`
	Label    string               `json:"label"`
	GroupIDs []string             `json:"groupIds,omitempty"`
	Lines    []VoicePackLineInput `json:"lines"`
}

type UpdateVoicePackRequest struct {
	Groups []VoicePackGroup     `json:"groups"`
	Slots  []VoicePackSlotInput `json:"slots"`
}

type SynthesizeVoicePackRequest struct {
	Slot          string `json:"slot,omitempty"`
	LineID        string `json:"lineId,omitempty"`
	SynthesizeAll bool   `json:"synthesizeAll,omitempty"`
	Force         bool   `json:"force,omitempty"`
	SpeakerSlot   string `json:"speakerSlot,omitempty"`
	Language      string `json:"language,omitempty"`
}

type VoicePackSynthFailure struct {
	Slot   string `json:"slot"`
	LineID string `json:"lineId"`
	Error  string `json:"error"`
}

type SynthesizeVoicePackResponse struct {
	VoicePack   VoicePackView           `json:"voicePack"`
	Synthesized int                     `json:"synthesized"`
	Skipped     int                     `json:"skipped"`
	Failed      []VoicePackSynthFailure `json:"failed"`
	ElapsedMS   int64                   `json:"elapsedMs"`
}

// PetStateVarHud configures optional live HUD display in Player's inventory tray for a gameplay state variable.
type PetStateVarHud struct {
	Category       string `json:"category"` // built-in or custom category slug
	Icon           string `json:"icon"`
	FullFlagKey    string `json:"fullFlagKey,omitempty"`
	FullPromptText string `json:"fullPromptText,omitempty"`
}

// PetStateVarSpec declares a local desktop-pet gameplay state variable (no mood system).
type PetStateVarSpec struct {
	Key          string          `json:"key"`
	Label        string          `json:"label"`
	Type         string          `json:"type"` // "number" | "boolean" | "string"
	DefaultValue any             `json:"defaultValue"`
	Min          *float64        `json:"min,omitempty"`
	Max          *float64        `json:"max,omitempty"`
	Persist      bool            `json:"persist,omitempty"`
	DecayAfterMS int             `json:"decayAfterMs,omitempty"`
	Hud          *PetStateVarHud `json:"hud,omitempty"`
}

// PetRuleCondition checks a local gameplay state variable before a rule fires.
type PetRuleCondition struct {
	VarKey string `json:"varKey"`
	Op     string `json:"op"` // "eq" | "neq" | "gte" | "lte" | "gt" | "lt"
	Value  any    `json:"value"`
}

// PetRuleEffect mutates local gameplay state or equipped slots when a rule fires.
type PetRuleEffect struct {
	Type   string   `json:"type"` // "set_var" | "inc_var" | "reset_var" | "equip_dropped_item" | "equip_item" | "unequip_slot"
	VarKey string   `json:"varKey,omitempty"`
	Value  any      `json:"value,omitempty"`
	Delta  *float64 `json:"delta,omitempty"`
	Slot   string   `json:"slot,omitempty"`   // "head" | "face" | "back" | "left_hand" | "right_hand"
	ItemID string   `json:"itemId,omitempty"` // target PetItem ID for equip_item
	Mode   string   `json:"mode,omitempty"`   // "manual" | "day"
}

// PetRuleTrigger describes one trigger source for a configurable desktop-pet interaction rule.
type PetRuleTrigger struct {
	Type         string   `json:"type"` // "item_drop" | "item_tease" | "cursor_orbit" | "poke" | "hover_duration" | "manual_play" | "idle_interval" | "schedule_time" | "holiday_date" | "ai_chat_state" | "desktop_state"
	ItemID       string   `json:"itemId,omitempty"`
	ItemCategory string   `json:"itemCategory,omitempty"` // built-in or custom category slug
	Zone         string   `json:"zone,omitempty"`         // "head" | "mouth" | "body" | "any"
	WindowMS     int      `json:"windowMs,omitempty"`
	MinTurns     float64  `json:"minTurns,omitempty"`
	MinMS        int      `json:"minMs,omitempty"`
	IntervalMS   int      `json:"intervalMs,omitempty"`
	Times        []string `json:"times,omitempty"`
	Calendar     string   `json:"calendar,omitempty"` // "gregorian" | "lunar"
	Month        int      `json:"month,omitempty"`
	Day          int      `json:"day,omitempty"`
	PanelLabel   string   `json:"panelLabel,omitempty"`
	PanelIcon    string   `json:"panelIcon,omitempty"`
	AIState      string   `json:"aiState,omitempty"`      // "thinking" | "speaking" | "listening"
	DesktopState string   `json:"desktopState,omitempty"` // "edge_peek" | "snapped_bottom" | "airborne" | "landed" | "landed_hard"
}

// PetQuickAction defines an open interactive button embedded inside a desktop-pet comic speech bubble.
type PetQuickAction struct {
	Type     string `json:"type"` // "open_inventory" | "trigger_rule" | "dismiss"
	Label    string `json:"label"`
	Category string `json:"category,omitempty"` // optional PetItemCategory for open_inventory
	RuleID   string `json:"ruleId,omitempty"`   // required target rule ID for trigger_rule
}

// PetInteractiveExitCondition checks a step-local runtime metric to exit a sustained interactive gameplay step.
type PetInteractiveExitCondition struct {
	Metric string  `json:"metric"` // "elapsed_sec" | "tap_count" | "energy" | "catch_count"
	Op     string  `json:"op"`     // "gte"
	Value  float64 `json:"value"`
}

// PetInteractiveStepConfig configures one sustained interactive gameplay step inside a rule's active phase.
type PetInteractiveStepConfig struct {
	Mode           string                        `json:"mode"`               // "tap_accelerate" | "timed_performance" | "cursor_chase"
	ExitMode       string                        `json:"exitMode,omitempty"` // "any" | "all" (default "any")
	ExitConditions []PetInteractiveExitCondition `json:"exitConditions"`
	BaseFPS        *float64                      `json:"baseFps,omitempty"`
	MaxFPS         *float64                      `json:"maxFps,omitempty"`
	TapBoost       *float64                      `json:"tapBoost,omitempty"`
	DecayPerSec    *float64                      `json:"decayPerSec,omitempty"`
	AllowTapCombo  bool                          `json:"allowTapCombo,omitempty"`
	ChaseSpeedPx   *float64                      `json:"chaseSpeedPx,omitempty"`
	CatchRadiusPx  *float64                      `json:"catchRadiusPx,omitempty"`
	CursorItemID   string                        `json:"cursorItemId,omitempty"`
}

// PetMoveStepConfig configures one rule-driven desktop movement step.
type PetMoveStepConfig struct {
	Mode          string   `json:"mode"`                    // "horizontal" | "plane_2d"
	Direction     string   `json:"direction,omitempty"`     // "random" | "left" | "right" (horizontal only)
	MotionStyle   string   `json:"motionStyle,omitempty"`   // "glide" | "hop" (default "glide")
	SpeedPx       *float64 `json:"speedPx,omitempty"`       // 40..420 (runtime default 115)
	DurationMS    int      `json:"durationMs,omitempty"`    // 0 (runtime default 3600) or 1000..30000
	MinDistancePx *float64 `json:"minDistancePx,omitempty"` // 40..2000
	MaxDistancePx *float64 `json:"maxDistancePx,omitempty"` // 40..2000, >= minDistancePx
}

// PetRuleStep configures one sequential stage in a desktop-pet rule's active or after phase.
type PetRuleStep struct {
	Kind          string                    `json:"kind,omitempty"`         // "" | "perform" | "interactive" | "move" (default "perform")
	DurationMode  string                    `json:"durationMode,omitempty"` // "" | "fixed" | "until_state_exit"
	DurationMS    int                       `json:"durationMs,omitempty"`
	PerformanceID string                    `json:"performanceId,omitempty"`
	EquipItemIDs  []string                  `json:"equipItemIds,omitempty"`
	VoiceSlot     string                    `json:"voiceSlot,omitempty"`
	BubbleText    string                    `json:"bubbleText,omitempty"`
	QuickAction   *PetQuickAction           `json:"quickAction,omitempty"`
	Interactive   *PetInteractiveStepConfig `json:"interactive,omitempty"`
	Move          *PetMoveStepConfig        `json:"move,omitempty"`
}

// PetInteractionRule defines one configurable desktop-pet rule in the unified 4-stage linear model:
// triggers (OR) -> conditions (all/any) -> steps (perform/interactive/move) -> afterEffects + afterSteps (perform/move).
type PetInteractionRule struct {
	ID            string             `json:"id"`
	Name          string             `json:"name"`
	Enabled       bool               `json:"enabled"`
	CooldownMS    int                `json:"cooldownMs"`
	Weight        int                `json:"weight"`
	Triggers      []PetRuleTrigger   `json:"triggers"`
	ConditionMode string             `json:"conditionMode,omitempty"` // "all" | "any" (default "all")
	Conditions    []PetRuleCondition `json:"conditions,omitempty"`
	Steps         []PetRuleStep      `json:"steps,omitempty"`
	AfterEffects  []PetRuleEffect    `json:"afterEffects,omitempty"`
	AfterSteps    []PetRuleStep      `json:"afterSteps,omitempty"`
}

// PetRuleListResponse carries the full validated rule bundle (stateVars + rules) and its deterministic content hash tag.
type PetRuleListResponse struct {
	VersionTag string               `json:"versionTag"`
	StateVars  []PetStateVarSpec    `json:"stateVars"`
	Rules      []PetInteractionRule `json:"rules"`
}

// UpdatePetRulesRequest replaces the persisted desktop-pet rule bundle after full validation.
type UpdatePetRulesRequest struct {
	StateVars []PetStateVarSpec    `json:"stateVars"`
	Rules     []PetInteractionRule `json:"rules"`
}

// PetSyncEvent represents a lightweight Studio/Backend-to-Client live synchronization message sent over SSE.
type PetSyncEvent struct {
	Type        string               `json:"type"` // "live2d_display_preview" | "live2d_updated" | "pet_assets_updated" | "runtime_changed" | "companion_state_changed" | "minigames_updated" | "app_update_changed"
	ModelID     string               `json:"modelId,omitempty"`
	Display     *Live2DDisplayConfig `json:"display,omitempty"`
	TimestampMS int64                `json:"timestampMs"`
}
