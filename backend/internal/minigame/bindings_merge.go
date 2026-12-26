package minigame

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

// MergeCharacterBindingsJSON incrementally upserts the selected (`<gameId>/<eventKey>`) bindings from
// a character minigame-bindings.json payload into the character scope. Unselected events, other
// games, and local-only entries are preserved untouched; nothing is deleted. A newly introduced game
// adopts the incoming GlobalThrottleMS, while a game already present locally keeps its local value.
// Returns the canonical `<gameId>/<eventKey>` keys that were actually applied.
func (m *Manager) MergeCharacterBindingsJSON(ctx context.Context, modelID string, raw []byte, selection []string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scopeModelID, err := normalizeModelScope(modelID)
	if err != nil {
		return nil, err
	}
	if _, err := m.store.RequireWriter(); err != nil {
		return nil, err
	}
	srcMap, err := parseAndSanitizeCharacterBindingsJSON(raw)
	if err != nil {
		return nil, err
	}
	sel := make(map[string]bool, len(selection))
	for _, rawKey := range selection {
		if k := strings.ToLower(strings.TrimSpace(rawKey)); k != "" {
			sel[k] = true
		}
	}
	if len(sel) == 0 {
		return nil, nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	curMap, err := m.store.ReadBindingsMap(ctx, scopeModelID)
	if err != nil {
		return nil, err
	}
	if curMap == nil {
		curMap = make(map[string]storedGameBindings)
	}

	srcGames := make([]string, 0, len(srcMap))
	for gameID := range srcMap {
		srcGames = append(srcGames, gameID)
	}
	sort.Strings(srcGames)

	var applied []string
	for _, gameID := range srcGames {
		entry := srcMap[gameID]
		var picked []protocol.MinigameEventBinding
		for _, b := range entry.Bindings {
			if sel[strings.ToLower(gameID+"/"+b.EventKey)] {
				picked = append(picked, b)
			}
		}
		if len(picked) == 0 {
			continue
		}
		target, exists := curMap[gameID]
		if !exists {
			if len(curMap) >= maxBindingsGamesPerCharacter {
				return nil, fmt.Errorf("%w: 小游戏绑定游戏数量超过 %d 上限", ErrInvalidParam, maxBindingsGamesPerCharacter)
			}
			target = storedGameBindings{}
			if entry.GlobalThrottleMS != nil {
				v := *entry.GlobalThrottleMS
				target.GlobalThrottleMS = &v
			}
		}
		if target.Bindings == nil {
			target.Bindings = []protocol.MinigameEventBinding{}
		}
		changed := false
		for _, b := range picked {
			replaced := false
			for i := range target.Bindings {
				if target.Bindings[i].EventKey == b.EventKey {
					target.Bindings[i] = b
					replaced = true
					break
				}
			}
			if !replaced {
				if len(target.Bindings) >= maxEventsCount {
					continue
				}
				target.Bindings = append(target.Bindings, b)
			}
			applied = append(applied, gameID+"/"+b.EventKey)
			changed = true
		}
		if changed {
			curMap[gameID] = target
		}
	}
	if len(applied) == 0 {
		return nil, nil
	}
	if err := m.store.WriteBindingsMap(ctx, scopeModelID, curMap); err != nil {
		return nil, fmt.Errorf("persist minigame bindings for %s: %w", scopeModelID, err)
	}
	return applied, nil
}
