package minigame

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"muxiaokui-companion/internal/protocol"
)

const (
	settingStateMapKey  = "minigame_state_json"
	maxStateKeyLength   = 64
	maxStateKeysPerGame = 32
	maxStateValueBytes  = 256 * 1024
	maxStateTotalBytes  = 1024 * 1024
)

// isValidStateKey reports whether key is 1..64 chars of ASCII letters, digits, '.', '_' or '-'.
func isValidStateKey(key string) bool {
	if len(key) == 0 || len(key) > maxStateKeyLength {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// stateForGame returns the non-nil state view of one game from the global state map.
func stateForGame(stateMap map[string]map[string]json.RawMessage, gameID string) map[string]json.RawMessage {
	if state := stateMap[gameID]; state != nil {
		return state
	}
	return map[string]json.RawMessage{}
}

// SaveState writes or deletes one key in the host-persisted state of one minigame.
// A JSON null value (or Go nil RawMessage field is rejected) deletes the key.
func (m *Manager) SaveState(ctx context.Context, gameID string, req protocol.SetMinigameStateRequest) (protocol.SetMinigameStateResponse, error) {
	id := strings.TrimSpace(gameID)
	if !isValidGameID(id) {
		return protocol.SetMinigameStateResponse{}, fmt.Errorf("%w: 非法的小游戏标识", ErrInvalidGameID)
	}
	if !isValidStateKey(req.Key) {
		return protocol.SetMinigameStateResponse{}, fmt.Errorf("%w: 存档键名需为 1~%d 位字母、数字、点、短横线或下划线", ErrInvalidParam, maxStateKeyLength)
	}
	if req.Value == nil {
		return protocol.SetMinigameStateResponse{}, fmt.Errorf("%w: 缺少存档内容 value（删除该键请传 null）", ErrInvalidParam)
	}
	rawValue := bytes.TrimSpace(req.Value)
	if !json.Valid(rawValue) {
		return protocol.SetMinigameStateResponse{}, fmt.Errorf("%w: 存档内容不是合法的 JSON", ErrInvalidParam)
	}
	deleting := bytes.Equal(rawValue, []byte("null"))
	if !deleting && len(rawValue) > maxStateValueBytes {
		return protocol.SetMinigameStateResponse{}, fmt.Errorf("%w: 单个存档值超过 %d 字节上限", ErrInvalidParam, maxStateValueBytes)
	}
	if _, err := m.store.RequireWriter(); err != nil {
		return protocol.SetMinigameStateResponse{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, err := m.loadGameLocked(id); err != nil {
		return protocol.SetMinigameStateResponse{}, err
	}
	stateMap, err := m.store.ReadStateMap(ctx)
	if err != nil {
		return protocol.SetMinigameStateResponse{}, err
	}
	gameState := stateMap[id]
	if gameState == nil {
		gameState = make(map[string]json.RawMessage)
	}
	if deleting {
		delete(gameState, req.Key)
	} else {
		if _, exists := gameState[req.Key]; !exists && len(gameState) >= maxStateKeysPerGame {
			return protocol.SetMinigameStateResponse{}, fmt.Errorf("%w: 单游戏存档键数量超过 %d 个上限", ErrInvalidParam, maxStateKeysPerGame)
		}
		gameState[req.Key] = append(json.RawMessage(nil), rawValue...)
	}
	if !deleting {
		total := 0
		for _, v := range gameState {
			total += len(v)
		}
		if total > maxStateTotalBytes {
			return protocol.SetMinigameStateResponse{}, fmt.Errorf("%w: 整份存档超过 %d 字节上限", ErrInvalidParam, maxStateTotalBytes)
		}
	}
	if len(gameState) == 0 {
		delete(stateMap, id)
	} else {
		stateMap[id] = gameState
	}
	if err := m.store.WriteStateMap(ctx, stateMap); err != nil {
		return protocol.SetMinigameStateResponse{}, fmt.Errorf("persist minigame state: %w", err)
	}
	return protocol.SetMinigameStateResponse{
		GameID: id,
		State:  stateForGame(stateMap, id),
	}, nil
}

// attachStateForGame sets view.State from an already-read state map (no extra settings read).
func attachStateForGame(view *protocol.MinigameView, stateMap map[string]map[string]json.RawMessage) {
	view.State = stateForGame(stateMap, view.ID)
}

// buildGameViewWithStateLocked builds the standard view and attaches the game's host-persisted state map; caller holds m.mu.
func (m *Manager) buildGameViewWithStateLocked(
	ctx context.Context,
	g loadedGame,
	enabled bool,
	scopeModelID string,
	storedBindings storedGameBindings,
	record protocol.MinigameRecordView,
) (protocol.MinigameView, error) {
	view, err := m.buildGameViewLocked(g, enabled, scopeModelID, storedBindings, record)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	stateMap, err := m.store.ReadStateMap(ctx)
	if err != nil {
		return protocol.MinigameView{}, err
	}
	attachStateForGame(&view, stateMap)
	return view, nil
}
