package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// MinigameFrameSpec declares the locked viewport aspect ratio and orientation for a minigame sandbox frame.
type MinigameFrameSpec struct {
	Orientation string `json:"orientation"` // "portrait" | "landscape"
	BaseWidth   int    `json:"baseWidth"`
	BaseHeight  int    `json:"baseHeight"`
}

// MinigameEventSpec declares one event that a minigame can emit to trigger desktop-pet companion reactions (L1).
type MinigameEventSpec struct {
	Key               string `json:"key"`
	Label             string `json:"label"`
	Description       string `json:"description,omitempty"`
	Priority          int    `json:"priority"` // 0 (urgent) | 1 (normal, default) | 2 (low)
	DefaultCooldownMS int    `json:"defaultCooldownMs,omitempty"`
	PayloadHint       string `json:"payloadHint,omitempty"`
}

// MinigameAssetSlotSpec declares an optional replaceable image asset slot (L2).
type MinigameAssetSlotSpec struct {
	Key             string `json:"key"`
	Label           string `json:"label"`
	Default         string `json:"default"`
	RecommendedSize string `json:"recommendedSize,omitempty"`
	Description     string `json:"description,omitempty"`
}

// MinigameTextSlotSpec declares an optional replaceable text copy slot (L2).
type MinigameTextSlotSpec struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Default  string `json:"default"`
	MaxRunes int    `json:"maxRunes,omitempty"`
}

// MinigameManifest represents the validated game.json v1 contract inside each minigame package.
type MinigameManifest struct {
	ProtocolVersion int                     `json:"protocolVersion"`
	ID              string                  `json:"id"`
	Name            string                  `json:"name"`
	Version         string                  `json:"version"`
	Entry           string                  `json:"entry"`
	Cover           string                  `json:"cover,omitempty"`
	Description     string                  `json:"description,omitempty"`
	Author          string                  `json:"author,omitempty"`
	Controls        []string                `json:"controls"`
	Frame           MinigameFrameSpec       `json:"frame"`
	Events          []MinigameEventSpec     `json:"events"`
	Assets          []MinigameAssetSlotSpec `json:"assets,omitempty"`
	Texts           []MinigameTextSlotSpec  `json:"texts,omitempty"`
}

// MinigameDiagnosticIssue reports one structured validation finding from the protocol inspector.
type MinigameDiagnosticIssue struct {
	Level   string `json:"level"` // "error" | "warning"
	Field   string `json:"field"`
	Message string `json:"message"`
}

// MinigameAssetSlotView combines an L2 asset slot declaration with its active default/overridden URL and metadata.
type MinigameAssetSlotView struct {
	Key             string `json:"key"`
	Label           string `json:"label"`
	DefaultPath     string `json:"defaultPath"`
	DefaultURL      string `json:"defaultUrl"`
	EffectiveURL    string `json:"effectiveUrl"`
	Overridden      bool   `json:"overridden"`
	RecommendedSize string `json:"recommendedSize,omitempty"`
	Description     string `json:"description,omitempty"`
	MimeType        string `json:"mimeType,omitempty"`
	Width           int    `json:"width,omitempty"`
	Height          int    `json:"height,omitempty"`
	SizeBytes       int64  `json:"sizeBytes,omitempty"`
}

// MinigameTextSlotView combines an L2 text slot declaration with its current effective value.
type MinigameTextSlotView struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	Default    string `json:"default"`
	Value      string `json:"value"`
	Overridden bool   `json:"overridden"`
	MaxRunes   int    `json:"maxRunes,omitempty"`
}

// MinigameOverridesView summarizes L2 asset and text overrides for a minigame.
type MinigameOverridesView struct {
	VersionTag string                  `json:"versionTag"`
	Assets     []MinigameAssetSlotView `json:"assets"`
	Texts      []MinigameTextSlotView  `json:"texts"`
}

// MinigameCustomReaction configures a single-step companion reaction when binding mode is "custom".
type MinigameCustomReaction struct {
	VoiceSlot     string `json:"voiceSlot,omitempty"`
	PerformanceID string `json:"performanceId,omitempty"`
	BubbleText    string `json:"bubbleText,omitempty"`
	DurationMS    int    `json:"durationMs,omitempty"`
}

// MinigameEventBinding maps one game event to either an existing pet rule or a custom reaction.
type MinigameEventBinding struct {
	EventKey   string                  `json:"eventKey"`
	Enabled    bool                    `json:"enabled"`
	Mode       string                  `json:"mode"` // "rule" | "custom"
	RuleID     string                  `json:"ruleId,omitempty"`
	Custom     *MinigameCustomReaction `json:"custom,omitempty"`
	CooldownMS *int                    `json:"cooldownMs,omitempty"`
	MinScore   *int                    `json:"minScore,omitempty"`
}

// UnmarshalJSON accepts the canonical `eventKey` field and safely falls back to legacy `eventId`
// when reading historical persisted bindings or older share bundles, rejecting conflicting values.
func (b *MinigameEventBinding) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return fmt.Errorf("minigame event binding must be a JSON object")
	}
	type bindingAlias MinigameEventBinding
	var raw struct {
		bindingAlias
		LegacyEventID string `json:"eventId"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("unexpected trailing data in minigame event binding")
	}
	key := strings.TrimSpace(raw.EventKey)
	legacy := strings.TrimSpace(raw.LegacyEventID)
	if key != "" && legacy != "" && key != legacy {
		return fmt.Errorf("conflicting eventKey %q and legacy eventId %q", key, legacy)
	}
	if key == "" {
		key = legacy
	}
	*b = MinigameEventBinding(raw.bindingAlias)
	b.EventKey = key
	return nil
}

// MinigameBindingsConfig stores per-character companion bindings and anti-spam throttling for one minigame.
type MinigameBindingsConfig struct {
	GameID           string                 `json:"gameId"`
	ModelID          string                 `json:"modelId"`
	GlobalThrottleMS int                    `json:"globalThrottleMs"`
	Bindings         []MinigameEventBinding `json:"bindings"`
}

// MinigameRecordView stores global local play count and high score statistics for one minigame.
type MinigameRecordView struct {
	BestScore int    `json:"bestScore"`
	PlayCount int    `json:"playCount"`
	LastScore int    `json:"lastScore"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// MinigameView is the complete read model returned to Player and Studio clients.
type MinigameView struct {
	ID              string                 `json:"id"`
	Name            string                 `json:"name"`
	Version         string                 `json:"version"`
	Description     string                 `json:"description"`
	Author          string                 `json:"author,omitempty"`
	Builtin         bool                   `json:"builtin"`
	Enabled         bool                   `json:"enabled"`
	Entry           string                 `json:"entry"`
	EntryURL        string                 `json:"entryUrl"`
	CoverURL        string                 `json:"coverUrl,omitempty"`
	CoverOverridden bool                   `json:"coverOverridden,omitempty"`
	VersionTag      string                 `json:"versionTag"`
	Controls        []string               `json:"controls"`
	Frame           MinigameFrameSpec      `json:"frame"`
	Events          []MinigameEventSpec    `json:"events"`
	Overrides       MinigameOverridesView  `json:"overrides"`
	Bindings        MinigameBindingsConfig `json:"bindings"`
	Record          MinigameRecordView     `json:"record"`
	// State is the host-persisted per-game key-value store (key -> raw JSON value); always a non-nil map.
	State      map[string]json.RawMessage `json:"state"`
	FileCount  int                        `json:"fileCount"`
	TotalBytes int64                      `json:"totalBytes"`
}

// MinigameListResponse lists discovered minigames with per-character bindings attached.
type MinigameListResponse struct {
	MinigamesDir string         `json:"minigamesDir"`
	ModelID      string         `json:"modelId"`
	SDKURL       string         `json:"sdkUrl"`
	Items        []MinigameView `json:"items"`
}

type UpdateMinigameRequest struct {
	Enabled *bool `json:"enabled,omitempty"`
}

type UpdateMinigameBindingsRequest struct {
	GlobalThrottleMS *int                   `json:"globalThrottleMs,omitempty"`
	Bindings         []MinigameEventBinding `json:"bindings"`
}

type UpdateMinigameTextsRequest struct {
	Texts map[string]string `json:"texts"`
}

type ReportMinigameScoreRequest struct {
	Score int            `json:"score"`
	Meta  map[string]any `json:"meta,omitempty"`
}

type ReportMinigameScoreResponse struct {
	GameID      string             `json:"gameId"`
	IsNewRecord bool               `json:"isNewRecord"`
	Record      MinigameRecordView `json:"record"`
}

// SetMinigameStateRequest writes (or deletes, when Value is JSON null) one key of a game's host-persisted state.
type SetMinigameStateRequest struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

// SetMinigameStateResponse echoes the game id and the full state map after the write.
type SetMinigameStateResponse struct {
	GameID string                     `json:"gameId"`
	State  map[string]json.RawMessage `json:"state"`
}

type ImportMinigameResponse struct {
	Game        MinigameView              `json:"game"`
	Diagnostics []MinigameDiagnosticIssue `json:"diagnostics"`
}

type MinigameDeleteResponse struct {
	Status string `json:"status"`
	ID     string `json:"id"`
}
