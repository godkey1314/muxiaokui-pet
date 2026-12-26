package minigame

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"muxiaokui-companion/internal/protocol"
)

func buildStateGameZip(t *testing.T, id string) []byte {
	t.Helper()
	manifest := []byte(`{"protocolVersion":1,"id":"` + id + `","name":"存档测试","version":"1.0.0","entry":"index.html","controls":[],"frame":{"orientation":"portrait","baseWidth":360,"baseHeight":560},"events":[]}`)
	return buildCustomZip(t, map[string][]byte{
		"game.json":  manifest,
		"index.html": []byte("<!doctype html><html><body>state</body></html>"),
	}, nil)
}

func seedLocalStateGame(t *testing.T, mgr *Manager, id string) []byte {
	t.Helper()
	zipBytes := buildStateGameZip(t, id)
	if _, err := mgr.ImportZip(context.Background(), bytes.NewReader(zipBytes), int64(len(zipBytes)), "", "muxiaokui", false); err != nil {
		t.Fatalf("import state test game %s: %v", id, err)
	}
	return zipBytes
}

func TestMinigameStateSaveReadDeleteAndPersistence(t *testing.T) {
	mgr, _ := setupTestManager(t)
	ctx := context.Background()
	seedLocalStateGame(t, mgr, "local-state-a")

	// 1. Write two keys and read them back through the response.
	resp, err := mgr.SaveState(ctx, "local-state-a", protocol.SetMinigameStateRequest{Key: "progress", Value: json.RawMessage(`{"stage":2,"cards":["a","b"]}`)})
	if err != nil {
		t.Fatalf("SaveState(progress) failed: %v", err)
	}
	if resp.GameID != "local-state-a" || string(resp.State["progress"]) != `{"stage":2,"cards":["a","b"]}` {
		t.Fatalf("unexpected SaveState response: %+v", resp)
	}
	if _, err := mgr.SaveState(ctx, "local-state-a", protocol.SetMinigameStateRequest{Key: "settings", Value: json.RawMessage(`{"muted":true}`)}); err != nil {
		t.Fatalf("SaveState(settings) failed: %v", err)
	}

	// 2. Views carry the state map (GetGame / ListGames); missing state serializes as an object, never null.
	view, err := mgr.GetGame(ctx, "local-state-a", "muxiaokui")
	if err != nil {
		t.Fatalf("GetGame failed: %v", err)
	}
	if len(view.State) != 2 || string(view.State["progress"]) != `{"stage":2,"cards":["a","b"]}` || string(view.State["settings"]) != `{"muted":true}` {
		t.Fatalf("GetGame state mismatch: %+v", view.State)
	}
	list, err := mgr.ListGames(ctx, "muxiaokui", false)
	if err != nil {
		t.Fatalf("ListGames failed: %v", err)
	}
	if len(list.Items) != 1 || len(list.Items[0].State) != 2 {
		t.Fatalf("ListGames state mismatch: %+v", list.Items)
	}
	rawView, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal view: %v", err)
	}
	if !strings.Contains(string(rawView), `"state":{`) {
		t.Fatalf("view JSON must contain a non-null state object, got: %s", string(rawView))
	}

	// 3. A fresh Manager over the same SQLite store still reads the persisted state.
	fresh := NewManager(mgr.RootDir(), mgr.store.settings)
	freshView, err := fresh.GetGame(ctx, "local-state-a", "muxiaokui")
	if err != nil || string(freshView.State["progress"]) != `{"stage":2,"cards":["a","b"]}` {
		t.Fatalf("persisted state not reloaded by fresh manager: err=%v state=%+v", err, freshView.State)
	}

	// 4. Overwrite an existing key, then delete keys with JSON null; deleting the last key drops the game entry.
	if _, err := mgr.SaveState(ctx, "local-state-a", protocol.SetMinigameStateRequest{Key: "progress", Value: json.RawMessage(`[1,2,3]`)}); err != nil {
		t.Fatalf("SaveState overwrite failed: %v", err)
	}
	afterOverwrite, err := mgr.GetGame(ctx, "local-state-a", "muxiaokui")
	if err != nil || string(afterOverwrite.State["progress"]) != `[1,2,3]` {
		t.Fatalf("overwrite not applied: err=%v state=%+v", err, afterOverwrite.State)
	}
	delResp, err := mgr.SaveState(ctx, "local-state-a", protocol.SetMinigameStateRequest{Key: "progress", Value: json.RawMessage(`null`)})
	if err != nil {
		t.Fatalf("SaveState delete failed: %v", err)
	}
	if _, exists := delResp.State["progress"]; exists {
		t.Fatalf("deleted key still present: %+v", delResp.State)
	}
	if _, err := mgr.SaveState(ctx, "local-state-a", protocol.SetMinigameStateRequest{Key: "settings", Value: json.RawMessage(`null`)}); err != nil {
		t.Fatalf("SaveState delete last key failed: %v", err)
	}
	stateMap, err := mgr.store.ReadStateMap(ctx)
	if err != nil {
		t.Fatalf("ReadStateMap: %v", err)
	}
	if _, exists := stateMap["local-state-a"]; exists {
		t.Fatalf("empty game state entry should be removed from the setting map")
	}
	emptyView, err := mgr.GetGame(ctx, "local-state-a", "muxiaokui")
	if err != nil || emptyView.State == nil || len(emptyView.State) != 0 {
		t.Fatalf("expected non-nil empty state after deleting all keys, got err=%v state=%#v", err, emptyView.State)
	}
}

func TestMinigameStateValidationAndLimits(t *testing.T) {
	mgr, _ := setupTestManager(t)
	ctx := context.Background()
	seedLocalStateGame(t, mgr, "local-state-limits")

	// Invalid key / value shapes are rejected as ErrInvalidParam.
	bad := []struct {
		name  string
		key   string
		value json.RawMessage
	}{
		{"empty key", "", json.RawMessage(`1`)},
		{"long key", strings.Repeat("k", 65), json.RawMessage(`1`)},
		{"space in key", "bad key", json.RawMessage(`1`)},
		{"slash in key", "a/b", json.RawMessage(`1`)},
		{"missing value", "ok", nil},
		{"invalid value", "ok", json.RawMessage(`{not-json`)},
	}
	for _, tc := range bad {
		if _, err := mgr.SaveState(ctx, "local-state-limits", protocol.SetMinigameStateRequest{Key: tc.key, Value: tc.value}); !errors.Is(err, ErrInvalidParam) {
			t.Fatalf("%s: expected ErrInvalidParam, got %v", tc.name, err)
		}
	}

	// Exact boundaries: 1-char and 64-char keys pass; a 256KiB value passes and one byte more is rejected.
	if _, err := mgr.SaveState(ctx, "local-state-limits", protocol.SetMinigameStateRequest{Key: "k", Value: json.RawMessage(`1`)}); err != nil {
		t.Fatalf("1-char key should pass: %v", err)
	}
	if _, err := mgr.SaveState(ctx, "local-state-limits", protocol.SetMinigameStateRequest{Key: strings.Repeat("a", 64), Value: json.RawMessage(`1`)}); err != nil {
		t.Fatalf("64-char key should pass: %v", err)
	}
	exactValue := json.RawMessage(`"` + strings.Repeat("x", maxStateValueBytes-2) + `"`)
	if len(exactValue) != maxStateValueBytes {
		t.Fatalf("test fixture size mismatch: %d", len(exactValue))
	}
	if _, err := mgr.SaveState(ctx, "local-state-limits", protocol.SetMinigameStateRequest{Key: "big", Value: exactValue}); err != nil {
		t.Fatalf("exactly 256KiB value should pass: %v", err)
	}
	tooBig := json.RawMessage(`"` + strings.Repeat("x", maxStateValueBytes-1) + `"`)
	if _, err := mgr.SaveState(ctx, "local-state-limits", protocol.SetMinigameStateRequest{Key: "big2", Value: tooBig}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("over-limit value should be rejected, got %v", err)
	}

	// Total cap: current total is 256KiB + 1 + 1 bytes; pad to exactly 1MiB, then one more byte must fail.
	chunk := func(n int) json.RawMessage {
		return json.RawMessage(`"` + strings.Repeat("y", n-2) + `"`)
	}
	remaining := maxStateTotalBytes - maxStateValueBytes - 2
	for i, size := range []int{maxStateValueBytes, maxStateValueBytes, remaining - 2*maxStateValueBytes} {
		if _, err := mgr.SaveState(ctx, "local-state-limits", protocol.SetMinigameStateRequest{Key: "pad" + string(rune('a'+i)), Value: chunk(size)}); err != nil {
			t.Fatalf("padding to total cap should pass (chunk %d): %v", i, err)
		}
	}
	if _, err := mgr.SaveState(ctx, "local-state-limits", protocol.SetMinigameStateRequest{Key: "tiny", Value: json.RawMessage(`0`)}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("value exceeding total cap should be rejected, got %v", err)
	}

	// Key count cap on a clean game: 32 keys pass, the 33rd is rejected, overwriting an existing key still passes.
	seedLocalStateGame(t, mgr, "local-state-many")
	for i := 0; i < maxStateKeysPerGame; i++ {
		key := "k" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		if _, err := mgr.SaveState(ctx, "local-state-many", protocol.SetMinigameStateRequest{Key: key, Value: json.RawMessage(`1`)}); err != nil {
			t.Fatalf("key #%d should pass: %v", i+1, err)
		}
	}
	if _, err := mgr.SaveState(ctx, "local-state-many", protocol.SetMinigameStateRequest{Key: "overflow", Value: json.RawMessage(`1`)}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("33rd key should be rejected, got %v", err)
	}
	if _, err := mgr.SaveState(ctx, "local-state-many", protocol.SetMinigameStateRequest{Key: "kaa", Value: json.RawMessage(`2`)}); err != nil {
		t.Fatalf("overwriting an existing key at the key-count cap should pass: %v", err)
	}

	// Deleting a key must still succeed when persisted data is already over the total cap (self-healing),
	// while writing new data into that over-cap state stays rejected.
	seedLocalStateGame(t, mgr, "local-state-oversize")
	rawWriter, err := mgr.store.RequireWriter()
	if err != nil {
		t.Fatalf("test store does not expose SetSetting: %v", err)
	}
	bigRaw := `"` + strings.Repeat("z", maxStateValueBytes-2) + `"`
	oversize := `{"local-state-oversize":{` +
		`"k1":` + bigRaw + `,"k2":` + bigRaw + `,"k3":` + bigRaw + `,"k4":` + bigRaw + `,"k5":` + bigRaw + `}}`
	if err := rawWriter.SetSetting(ctx, settingStateMapKey, oversize); err != nil {
		t.Fatalf("seed oversize state setting: %v", err)
	}
	delResp, err := mgr.SaveState(ctx, "local-state-oversize", protocol.SetMinigameStateRequest{Key: "k1", Value: json.RawMessage(`null`)})
	if err != nil {
		t.Fatalf("deleting a key from over-cap stored state should succeed: %v", err)
	}
	if _, exists := delResp.State["k1"]; exists || len(delResp.State) != 4 {
		t.Fatalf("unexpected state after oversize delete: %+v", delResp.State)
	}
	if _, err := mgr.SaveState(ctx, "local-state-oversize", protocol.SetMinigameStateRequest{Key: "k1", Value: json.RawMessage(`1`)}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("writing into over-cap state should be rejected, got %v", err)
	}

	// Unknown game and read-only store error semantics.
	if _, err := mgr.SaveState(ctx, "local-state-missing", protocol.SetMinigameStateRequest{Key: "k", Value: json.RawMessage(`1`)}); !errors.Is(err, ErrGameNotFound) {
		t.Fatalf("unknown game: expected ErrGameNotFound, got %v", err)
	}
	roMgr := NewManager(mgr.RootDir(), nil)
	if _, err := roMgr.SaveState(ctx, "local-state-limits", protocol.SetMinigameStateRequest{Key: "k", Value: json.RawMessage(`1`)}); !errors.Is(err, ErrSettingsReadOnly) {
		t.Fatalf("read-only store: expected ErrSettingsReadOnly, got %v", err)
	}
}

func TestMinigameStateDeleteGameCleanupAndOverwriteKeep(t *testing.T) {
	mgr, _ := setupTestManager(t)
	ctx := context.Background()
	seedLocalStateGame(t, mgr, "local-state-a")
	seedLocalStateGame(t, mgr, "local-state-b")
	save := func(id, key, value string) {
		t.Helper()
		if _, err := mgr.SaveState(ctx, id, protocol.SetMinigameStateRequest{Key: key, Value: json.RawMessage(value)}); err != nil {
			t.Fatalf("SaveState(%s, %s) failed: %v", id, key, err)
		}
	}
	save("local-state-a", "profile", `{"rounds":3}`)
	save("local-state-b", "profile", `{"rounds":7}`)

	// Same-name overwrite update keeps the persisted state of the game.
	zipA := buildStateGameZip(t, "local-state-a")
	if _, err := mgr.ImportZip(ctx, bytes.NewReader(zipA), int64(len(zipA)), "", "muxiaokui", true); err != nil {
		t.Fatalf("overwrite import failed: %v", err)
	}
	kept, err := mgr.GetGame(ctx, "local-state-a", "muxiaokui")
	if err != nil || string(kept.State["profile"]) != `{"rounds":3}` {
		t.Fatalf("overwrite import must keep state, got err=%v state=%+v", err, kept.State)
	}

	// DeleteGame removes only the deleted game's state entry.
	if _, err := mgr.DeleteGame(ctx, "local-state-a"); err != nil {
		t.Fatalf("DeleteGame failed: %v", err)
	}
	stateMap, err := mgr.store.ReadStateMap(ctx)
	if err != nil {
		t.Fatalf("ReadStateMap: %v", err)
	}
	if _, exists := stateMap["local-state-a"]; exists {
		t.Fatalf("deleted game state must be cleaned from the setting map")
	}
	if string(stateMap["local-state-b"]["profile"]) != `{"rounds":7}` {
		t.Fatalf("other games' state must remain untouched, got %+v", stateMap)
	}
}
