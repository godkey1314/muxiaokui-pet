package dsh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

type SessionSummary struct {
	SessionID      string `json:"sessionId"`
	UpdatedAt      int64  `json:"updatedAt"`
	Running        bool   `json:"running"`
	Blank          bool   `json:"blank"`
	Cwd            string `json:"cwd,omitempty"`
	AgentAvailable bool   `json:"agentAvailable"`
}

type SessionWireEvent struct {
	Type string          `json:"type"`
	Seq  int             `json:"seq"`
	Time int64           `json:"time"`
	Data json.RawMessage `json:"data"`
}

type SessionHistoryRecord struct {
	Type  string           `json:"type"`
	Event SessionWireEvent `json:"event"`
}

type SessionEventsPage struct {
	Records []SessionHistoryRecord `json:"records"`
	HasMore bool                   `json:"hasMore"`
	Cursor  int                    `json:"cursor"`
}

func (c *Client) ListSessions(ctx context.Context) ([]SessionSummary, error) {
	var out struct {
		Items []SessionSummary `json:"items"`
	}
	if err := c.CallRPC(ctx, "session/list", map[string]any{"request": map[string]any{}}, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

func (c *Client) CreateSession(ctx context.Context, cwd string) (string, error) {
	req := map[string]any{}
	if strings.TrimSpace(cwd) != "" {
		req["cwd"] = cwd
	}
	var out struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.CallRPC(ctx, "session/create", map[string]any{"request": req}, &out); err != nil {
		return "", err
	}
	return out.SessionID, nil
}

func (c *Client) SelectModel(ctx context.Context, sessionID string, sel protocol.DSHModelSelection) (protocol.DSHModelSelection, error) {
	req := map[string]any{
		"sessionId": sessionID,
		"provider":  sel.Provider,
		"model":     sel.Model,
	}
	if strings.TrimSpace(sel.ReasoningEffort) != "" {
		req["reasoningEffort"] = strings.TrimSpace(sel.ReasoningEffort)
	}
	var out struct {
		Selected protocol.DSHModelSelection `json:"selected"`
	}
	if err := c.CallRPC(ctx, "session/selectModel", map[string]any{"request": req}, &out); err != nil {
		return protocol.DSHModelSelection{}, err
	}
	return out.Selected, nil
}

func (c *Client) PromptSession(ctx context.Context, sessionID, requestID, text string) error {
	req := map[string]any{
		"requestId": requestID,
		"sessionId": sessionID,
		"mode":      "queue",
		"content": []map[string]any{
			{"type": "text", "text": text},
		},
		"clientTimeZone": "Asia/Shanghai",
	}
	return c.CallRPC(ctx, "session/prompt", map[string]any{"request": req}, nil)
}

func (c *Client) CancelSession(ctx context.Context, sessionID string) error {
	return c.CallRPC(ctx, "session/cancel", map[string]any{
		"request": map[string]any{
			"sessionId": sessionID,
		},
	}, nil)
}

// RemoveQueueItem removes a pending inbox item via DSH `session/updateQueue` so `session/cancel`
// (which preserves inbox by design) does not immediately resume stale queued turns.
func (c *Client) RemoveQueueItem(ctx context.Context, sessionID, itemID string) error {
	return c.CallRPC(ctx, "session/updateQueue", map[string]any{
		"request": map[string]any{
			"sessionId": sessionID,
			"itemId":    itemID,
			"action": map[string]any{
				"kind": "remove",
			},
		},
	}, nil)
}

func (c *Client) SessionEvents(ctx context.Context, sessionID string, maxMessages int) (SessionEventsPage, error) {
	if maxMessages <= 0 {
		maxMessages = 60
	}
	var out SessionEventsPage
	err := c.CallRPC(ctx, "session/events", map[string]any{
		"request": map[string]any{
			"address": map[string]any{
				"kind":      "session",
				"sessionId": sessionID,
			},
			"maxMessages": maxMessages,
		},
	}, &out)
	return out, err
}

func (c *Client) FollowSession(ctx context.Context, sessionID string) (*StreamHandle, error) {
	return c.OpenStream(ctx, "session/follow", map[string]any{
		"request": map[string]any{
			"address": map[string]any{
				"kind":      "session",
				"sessionId": sessionID,
			},
			"activate":        true,
			"assistantStream": true,
			"maxMessages":     20,
		},
	})
}

// ListPersonas returns all persona cards stored in DSH native `soul-md` namespace and the active card name.
func (c *Client) ListPersonas(ctx context.Context) (active string, cards []protocol.DSHPersonaCardView, err error) {
	desc, err := c.DescribeSettings(ctx)
	if err != nil {
		return "", nil, err
	}
	for _, ns := range desc.Namespaces {
		if ns.Ns != "soul-md" {
			continue
		}
		var val map[string]any
		if len(ns.Value) > 0 {
			if uErr := json.Unmarshal(ns.Value, &val); uErr != nil {
				return "", nil, fmt.Errorf("parse soul-md settings: %w", uErr)
			}
		}
		if val == nil {
			return "", []protocol.DSHPersonaCardView{}, nil
		}
		activeName, _ := val["active"].(string)
		activeName = strings.TrimSpace(activeName)
		rawCards, _ := val["cards"].(map[string]any)
		out := make([]protocol.DSHPersonaCardView, 0, len(rawCards))
		for name, rawContent := range rawCards {
			cleanName := strings.TrimSpace(name)
			content, ok := rawContent.(string)
			if cleanName == "" || !ok || strings.TrimSpace(content) == "" {
				continue
			}
			out = append(out, protocol.DSHPersonaCardView{
				Name:    cleanName,
				Content: content,
				Active:  cleanName == activeName,
			})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Active != out[j].Active {
				return out[i].Active
			}
			return out[i].Name < out[j].Name
		})
		return activeName, out, nil
	}
	return "", []protocol.DSHPersonaCardView{}, nil
}

// UpsertPersona writes or updates a named persona card in DSH native `soul-md` namespace without clobbering
// other cards, keeping `memory.disabledCards` updated so fish-memory remains the sole episodic memory writer.
func (c *Client) UpsertPersona(ctx context.Context, name, content string, activate bool) error {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return fmt.Errorf("%w: 角色卡名称不能为空", ErrInvalidInput)
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return fmt.Errorf("%w: 角色卡正文不能为空", ErrInvalidInput)
	}

	desc, err := c.DescribeSettings(ctx)
	if err != nil {
		return fmt.Errorf("read dsh soul-md settings before persona upsert: %w", err)
	}

	cardsMap := make(map[string]any)
	disabledSet := make(map[string]struct{})
	disabledList := make([]string, 0, 4)
	memoryMap := make(map[string]any)
	activeName := ""

	for _, ns := range desc.Namespaces {
		if ns.Ns != "soul-md" || len(ns.Value) == 0 {
			continue
		}
		var val map[string]any
		if uErr := json.Unmarshal(ns.Value, &val); uErr != nil {
			return fmt.Errorf("parse existing dsh soul-md settings: %w", uErr)
		}
		if val != nil {
			if a, ok := val["active"].(string); ok {
				activeName = strings.TrimSpace(a)
			}
			if existingCards, ok := val["cards"].(map[string]any); ok {
				for k, v := range existingCards {
					if s, ok := v.(string); ok {
						cardsMap[k] = s
					}
				}
			}
			if memMap, ok := val["memory"].(map[string]any); ok {
				for k, v := range memMap {
					memoryMap[k] = v
				}
				if rawDisabled, ok := memMap["disabledCards"].([]any); ok {
					for _, item := range rawDisabled {
						if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
							if _, dup := disabledSet[s]; !dup {
								disabledSet[s] = struct{}{}
								disabledList = append(disabledList, s)
							}
						}
					}
				}
			}
		}
		break
	}

	cardsMap[cleanName] = trimmed
	if _, dup := disabledSet[cleanName]; !dup {
		disabledList = append(disabledList, cleanName)
	}
	if activate || activeName == "" {
		activeName = cleanName
	}
	memoryMap["disabledCards"] = disabledList

	patch := map[string]any{
		"active": activeName,
		"cards":  cardsMap,
		"memory": memoryMap,
	}
	_, err = c.UpdateSettings(ctx, "soul-md", patch, nil)
	return err
}

// savePersona writes Mu Xiaokui's persona card into DSH native `soul-md` namespace
// while keeping `memory.disabledCards: ["沐小葵"]` so fish-memory remains the sole episodic memory writer.
func (c *Client) savePersona(ctx context.Context, content string) error {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return errors.New("persona content must not be empty")
	}
	patch := map[string]any{
		"active": protocol.DSHDefaultPersonaName,
		"cards": map[string]any{
			protocol.DSHDefaultPersonaName: trimmed,
		},
		"memory": map[string]any{
			"disabledCards": []string{protocol.DSHDefaultPersonaName},
		},
	}
	_, err := c.UpdateSettings(ctx, "soul-md", patch, nil)
	return err
}

// EnsureDefaultPersona seeds Mu Xiaokui's persona card if `soul-md` has no saved card yet,
// or upgrades an unmodified prior built-in default card without overwriting user customizations
// or hijacking a custom non-default active persona card.
func (c *Client) EnsureDefaultPersona(ctx context.Context) error {
	desc, err := c.DescribeSettings(ctx)
	if err != nil {
		return err
	}
	for _, ns := range desc.Namespaces {
		if ns.Ns != "soul-md" {
			continue
		}
		var val map[string]any
		if len(ns.Value) > 0 {
			if uErr := json.Unmarshal(ns.Value, &val); uErr != nil {
				return fmt.Errorf("parse soul-md settings: %w", uErr)
			}
		}
		if val != nil {
			cards, _ := val["cards"].(map[string]any)
			if active, ok := val["active"].(string); ok {
				activeName := strings.TrimSpace(active)
				if activeName != "" && activeName != protocol.DSHDefaultPersonaName {
					if activeContent, ok := cards[activeName].(string); ok && strings.TrimSpace(activeContent) != "" {
						return nil
					}
				}
			}
			if existing, ok := cards[protocol.DSHDefaultPersonaName].(string); ok {
				trimmed := strings.TrimSpace(existing)
				if trimmed != "" && !isLegacyDefaultPersona(trimmed) {
					return nil
				}
			}
		}
		return c.savePersona(ctx, DefaultMuXiaokuiPersonaMD)
	}
	return nil
}
