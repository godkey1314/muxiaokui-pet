package sensory

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"

	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/voice"
	"muxiaokui-companion/internal/store"
)

type defaultSlotSpec struct {
	slot       string
	mode       string
	providerID string
}

func defaultSlotSpecs() []defaultSlotSpec {
	return []defaultSlotSpec{
		{slot: "stt", mode: "local", providerID: protocol.DefaultSTTModelID},
		{slot: "tts", mode: "local", providerID: protocol.DefaultTTSModelID},
	}
}

func defaultSpecForSlot(slot string) defaultSlotSpec {
	for _, spec := range defaultSlotSpecs() {
		if spec.slot == slot {
			return spec
		}
	}
	return defaultSlotSpec{slot: slot, mode: "disabled"}
}

type storedPayload struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	Voice    string `json:"voice,omitempty"`
	APIKey   string `json:"apiKey,omitempty"`
}

type slotRuntimeConfig struct {
	Slot       string
	Mode       string
	ProviderID string
	Endpoint   string
	Model      string
	Voice      string
	APIKey     string
}

// slotConfigStore manages persistent sensory slot configurations in SQLite alongside a
// lock-isolated in-memory mode cache. mu serializes SQLite read-modify-write, while cacheMu
// is a pure memory leaf lock so disk I/O never blocks IsSlotLocalCached, InterruptTTS, or
// VoiceRuntimeStatus. mu and cacheMu are never nested.
type slotConfigStore struct {
	store  *store.Store
	logger *slog.Logger

	mu       sync.Mutex    // serializes SQLite config RMW
	writeGen atomic.Uint64 // monotonic commit sequence incremented under mu

	cacheMu     sync.RWMutex
	cachedModes map[string]string
	cachedGen   map[string]uint64
}

func newSlotConfigStore(st *store.Store, logger *slog.Logger) *slotConfigStore {
	if logger == nil {
		logger = slog.Default()
	}
	return &slotConfigStore{
		store:       st,
		logger:      logger,
		cachedModes: map[string]string{"stt": "local", "tts": "local"},
		cachedGen:   make(map[string]uint64, 2),
	}
}

func (c *slotConfigStore) List(ctx context.Context) (protocol.SensoryListResponse, error) {
	rows, err := c.store.ListSensoryConfigs(ctx)
	if err != nil {
		return protocol.SensoryListResponse{}, err
	}
	rowMap := make(map[string]store.SensoryRecord, len(rows))
	for _, r := range rows {
		rowMap[r.Slot] = r
	}

	defaults := defaultSlotSpecs()
	items := make([]protocol.SensoryConfigView, 0, len(defaults))
	for _, d := range defaults {
		rec, exists := rowMap[d.slot]
		if !exists {
			items = append(items, protocol.SensoryConfigView{
				Slot:       d.slot,
				Mode:       d.mode,
				ProviderID: d.providerID,
			})
			continue
		}
		view, parseErr := recordToView(rec)
		if parseErr != nil {
			c.logger.Warn("corrupted sensory config json in store", "slot", rec.Slot, "error", parseErr)
			items = append(items, protocol.SensoryConfigView{
				Slot:       rec.Slot,
				Mode:       rec.Mode,
				ProviderID: rec.ProviderID,
			})
			continue
		}
		items = append(items, view)
	}
	return protocol.SensoryListResponse{Items: items}, nil
}

func (c *slotConfigStore) Update(ctx context.Context, slot string, req protocol.UpdateSensoryRequest) (protocol.SensoryConfigView, error) {
	if !isValidSlot(slot) {
		return protocol.SensoryConfigView{}, fmt.Errorf("%w: %q (only stt, tts supported; brain belongs to DSH)", ErrInvalidSlot, slot)
	}
	if !isValidMode(req.Mode) {
		return protocol.SensoryConfigView{}, fmt.Errorf("%w: %q", ErrInvalidMode, req.Mode)
	}

	endpoint := strings.TrimSpace(req.Endpoint)
	if endpoint != "" {
		if err := validateHTTPURL(endpoint); err != nil {
			// Do not echo raw URL parse errors which could contain embedded query credentials.
			return protocol.SensoryConfigView{}, fmt.Errorf("%w: must be a valid http/https URL", ErrInvalidEndpoint)
		}
	}

	c.mu.Lock()
	var prevPayload storedPayload
	if prevRec, ok, err := c.store.GetSensoryConfig(ctx, slot); err != nil {
		c.mu.Unlock()
		return protocol.SensoryConfigView{}, err
	} else if ok && prevRec.ConfigJSON != "" {
		if err := json.Unmarshal([]byte(prevRec.ConfigJSON), &prevPayload); err != nil {
			// Allow callers to overwrite and recover corrupted stored JSON instead of bricking the slot.
			c.logger.Warn("overwriting corrupted sensory config json", "slot", slot, "error", err)
			prevPayload = storedPayload{}
		}
	}

	nextPayload := storedPayload{
		Endpoint: endpoint,
		Model:    strings.TrimSpace(req.Model),
		Voice:    strings.TrimSpace(req.Voice),
		APIKey:   prevPayload.APIKey,
	}
	if req.ClearAPIKey {
		nextPayload.APIKey = ""
	} else if trimmedKey := strings.TrimSpace(req.APIKey); trimmedKey != "" {
		nextPayload.APIKey = trimmedKey
	}

	rawJSON, err := json.Marshal(nextPayload)
	if err != nil {
		c.mu.Unlock()
		return protocol.SensoryConfigView{}, fmt.Errorf("marshal sensory config: %w", err)
	}
	rec := store.SensoryRecord{
		Slot:       slot,
		Mode:       req.Mode,
		ProviderID: strings.TrimSpace(req.ProviderID),
		ConfigJSON: string(rawJSON),
	}
	if err := c.store.UpsertSensoryConfig(ctx, rec); err != nil {
		c.mu.Unlock()
		return protocol.SensoryConfigView{}, err
	}
	view, err := recordToView(rec)
	if err != nil {
		c.mu.Unlock()
		return protocol.SensoryConfigView{}, err
	}
	gen := c.writeGen.Add(1)
	c.mu.Unlock()

	// Update in-memory mode cache strictly after releasing mu so cacheMu never nests under mu.
	c.cacheMu.Lock()
	if c.cachedModes == nil {
		c.cachedModes = make(map[string]string, 2)
	}
	if c.cachedGen == nil {
		c.cachedGen = make(map[string]uint64, 2)
	}
	if gen >= c.cachedGen[slot] {
		c.cachedGen[slot] = gen
		c.cachedModes[slot] = req.Mode
	}
	c.cacheMu.Unlock()

	return view, nil
}

func (c *slotConfigStore) GetRuntime(ctx context.Context, slot string) (slotRuntimeConfig, error) {
	genBefore := c.writeGen.Load()
	rec, exists, err := c.store.GetSensoryConfig(ctx, slot)
	if err != nil {
		return slotRuntimeConfig{}, err
	}
	if !exists {
		d := defaultSpecForSlot(slot)
		c.cacheModeIfUnchanged(slot, d.mode, genBefore)
		return slotRuntimeConfig{
			Slot:       d.slot,
			Mode:       d.mode,
			ProviderID: d.providerID,
		}, nil
	}
	c.cacheModeIfUnchanged(slot, rec.Mode, genBefore)

	var payload storedPayload
	if rec.ConfigJSON != "" {
		if parseErr := json.Unmarshal([]byte(rec.ConfigJSON), &payload); parseErr != nil {
			c.logger.Warn("corrupted sensory config json in store", "slot", rec.Slot, "error", parseErr)
			payload = storedPayload{}
		}
	}
	return slotRuntimeConfig{
		Slot:       rec.Slot,
		Mode:       rec.Mode,
		ProviderID: rec.ProviderID,
		Endpoint:   strings.TrimSpace(payload.Endpoint),
		Model:      strings.TrimSpace(payload.Model),
		Voice:      strings.TrimSpace(payload.Voice),
		APIKey:     strings.TrimSpace(payload.APIKey),
	}, nil
}

func (c *slotConfigStore) cacheModeIfUnchanged(slot, mode string, genBefore uint64) {
	c.cacheMu.Lock()
	if c.writeGen.Load() == genBefore && genBefore >= c.cachedGen[slot] {
		if c.cachedModes == nil {
			c.cachedModes = make(map[string]string, 2)
		}
		c.cachedModes[slot] = mode
	}
	c.cacheMu.Unlock()
}

// IsSlotLocalCached returns the last observed slot mode strictly from memory
// (leaf cacheMu.RLock only, safe to call while ChatService.featuresMu or mu is held).
func (c *slotConfigStore) IsSlotLocalCached(slot string) bool {
	c.cacheMu.RLock()
	mode, ok := c.cachedModes[slot]
	c.cacheMu.RUnlock()
	if ok && mode != "" {
		return mode == "local"
	}
	return defaultSpecForSlot(slot).mode == "local"
}

func validateHTTPURL(raw string) error {
	_, err := voice.ValidateExternalHTTPURL(raw)
	return err
}

func sanitizeEndpointForView(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	return voice.SanitizeText(trimmed)
}

func recordToView(rec store.SensoryRecord) (protocol.SensoryConfigView, error) {
	var payload storedPayload
	if rec.ConfigJSON != "" {
		if err := json.Unmarshal([]byte(rec.ConfigJSON), &payload); err != nil {
			return protocol.SensoryConfigView{}, err
		}
	}
	return protocol.SensoryConfigView{
		Slot:       rec.Slot,
		Mode:       rec.Mode,
		ProviderID: rec.ProviderID,
		Endpoint:   sanitizeEndpointForView(payload.Endpoint),
		Model:      payload.Model,
		Voice:      payload.Voice,
		HasAPIKey:  payload.APIKey != "",
		APIKeyMask: maskSecret(payload.APIKey),
	}, nil
}

func maskSecret(secret string) string {
	if secret == "" {
		return ""
	}
	runes := []rune(secret)
	if len(runes) < 12 {
		return "••••"
	}
	return string(runes[:3]) + "••••" + string(runes[len(runes)-4:])
}

func isValidSlot(slot string) bool {
	return slot == "stt" || slot == "tts"
}

func isValidMode(mode string) bool {
	return mode == "local" || mode == "api" || mode == "disabled"
}
