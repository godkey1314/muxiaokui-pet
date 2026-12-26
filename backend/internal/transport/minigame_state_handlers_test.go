package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"muxiaokui-companion/internal/minigame"
	"muxiaokui-companion/internal/protocol"
)

// importTemplateGame downloads the blank template zip through the Studio endpoint and imports it.
func importTemplateGame(t *testing.T, mux http.Handler) string {
	t.Helper()
	tplRec := httptest.NewRecorder()
	mux.ServeHTTP(tplRec, loopbackReq(http.MethodGet, "/api/studio/minigames/template.zip", nil))
	if tplRec.Code != http.StatusOK {
		t.Fatalf("template.zip expected 200, got %d", tplRec.Code)
	}
	var formBuf bytes.Buffer
	mw := multipart.NewWriter(&formBuf)
	part, err := mw.CreateFormFile("file", "template.zip")
	if err != nil {
		t.Fatalf("create multipart file: %v", err)
	}
	if _, err := part.Write(tplRec.Body.Bytes()); err != nil {
		t.Fatalf("write multipart zip: %v", err)
	}
	_ = mw.Close()
	impReq := loopbackReq(http.MethodPost, "/api/studio/minigames/import", &formBuf)
	impReq.Header.Set("Content-Type", mw.FormDataContentType())
	impRec := httptest.NewRecorder()
	mux.ServeHTTP(impRec, impReq)
	if impRec.Code != http.StatusCreated {
		t.Fatalf("import template expected 201, got %d: %s", impRec.Code, impRec.Body.String())
	}
	var impResp protocol.ImportMinigameResponse
	if err := json.NewDecoder(impRec.Body).Decode(&impResp); err != nil {
		t.Fatalf("decode import response: %v", err)
	}
	if impResp.Game.State == nil || len(impResp.Game.State) != 0 {
		t.Fatalf("imported game must expose a non-nil empty state map, got %#v", impResp.Game.State)
	}
	return impResp.Game.ID
}

func putState(mux http.Handler, gameID, body string) *httptest.ResponseRecorder {
	req := loopbackReq(http.MethodPut, "/api/minigames/"+gameID+"/state", strings.NewReader(body))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestMinigameStateHTTPRoundTripAndValidation(t *testing.T) {
	studioMux, _ := setupMinigameTestMux(t, true)
	gameID := importTemplateGame(t, studioMux)

	// 1. Save one key via the public state endpoint and decode the echoed state map.
	rec := putState(studioMux, gameID, `{"key":"progress","value":{"stage":2,"cards":["a","b"]}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT state expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var saved protocol.SetMinigameStateResponse
	if err := json.NewDecoder(rec.Body).Decode(&saved); err != nil {
		t.Fatalf("decode save response: %v", err)
	}
	if saved.GameID != gameID || string(saved.State["progress"]) != `{"stage":2,"cards":["a","b"]}` {
		t.Fatalf("unexpected save response: %+v", saved)
	}

	// 2. The public list carries the state map as a JSON object (never null).
	listRec := httptest.NewRecorder()
	studioMux.ServeHTTP(listRec, loopbackReq(http.MethodGet, "/api/minigames", nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/minigames expected 200, got %d", listRec.Code)
	}
	var list protocol.MinigameListResponse
	listBody := listRec.Body.Bytes()
	if err := json.Unmarshal(listBody, &list); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if len(list.Items) != 1 || string(list.Items[0].State["progress"]) != `{"stage":2,"cards":["a","b"]}` {
		t.Fatalf("list state mismatch: %+v", list.Items)
	}
	if !strings.Contains(string(listBody), `"state":{`) {
		t.Fatalf("list JSON must contain a non-null state object: %s", string(listBody))
	}

	// 3. value=null deletes the key.
	delRec := putState(studioMux, gameID, `{"key":"progress","value":null}`)
	if delRec.Code != http.StatusOK {
		t.Fatalf("PUT delete expected 200, got %d: %s", delRec.Code, delRec.Body.String())
	}
	var deleted protocol.SetMinigameStateResponse
	if err := json.NewDecoder(delRec.Body).Decode(&deleted); err != nil {
		t.Fatalf("decode delete response: %v", err)
	}
	if _, exists := deleted.State["progress"]; exists {
		t.Fatalf("deleted key still present: %+v", deleted.State)
	}

	// 4. Validation and error mapping.
	for _, tc := range []struct {
		name string
		body string
		code int
	}{
		{"invalid key", `{"key":"bad key","value":1}`, http.StatusBadRequest},
		{"missing value", `{"key":"k"}`, http.StatusBadRequest},
		{"unknown field", `{"key":"k","value":1,"extra":true}`, http.StatusBadRequest},
		{"malformed json", `{not-json`, http.StatusBadRequest},
	} {
		r := putState(studioMux, gameID, tc.body)
		if r.Code != tc.code {
			t.Fatalf("%s: expected %d, got %d: %s", tc.name, tc.code, r.Code, r.Body.String())
		}
	}
	if r := putState(studioMux, "local-no-such-game", `{"key":"k","value":1}`); r.Code != http.StatusNotFound {
		t.Fatalf("unknown game expected 404, got %d: %s", r.Code, r.Body.String())
	}
}

func TestMinigameStateSaveIsPublicUnderPlayerOnlyBuild(t *testing.T) {
	playerMux, mgr := setupMinigameTestMux(t, false)
	tplZip, err := minigame.BuildTemplateZip()
	if err != nil {
		t.Fatalf("BuildTemplateZip: %v", err)
	}
	if _, err := mgr.ImportZip(context.Background(), bytes.NewReader(tplZip), int64(len(tplZip)), "", "muxiaokui", false); err != nil {
		t.Fatalf("ImportZip: %v", err)
	}

	// Sanity: studio routes stay 404 in player-only builds while the state route works.
	studioRec := httptest.NewRecorder()
	playerMux.ServeHTTP(studioRec, loopbackReq(http.MethodGet, "/api/studio/minigames", nil))
	if studioRec.Code != http.StatusNotFound {
		t.Fatalf("expected studio list 404 in player-only build, got %d", studioRec.Code)
	}
	saved := putState(playerMux, "local-my-minigame", `{"key":"progress","value":{"stage":3}}`)
	if saved.Code != http.StatusOK {
		t.Fatalf("PUT state in player-only build expected 200, got %d: %s", saved.Code, saved.Body.String())
	}

	listRec := httptest.NewRecorder()
	playerMux.ServeHTTP(listRec, loopbackReq(http.MethodGet, "/api/minigames", nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/minigames expected 200, got %d", listRec.Code)
	}
	var list protocol.MinigameListResponse
	if err := json.NewDecoder(listRec.Body).Decode(&list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Items) != 1 || string(list.Items[0].State["progress"]) != `{"stage":3}` {
		t.Fatalf("player list state mismatch: %+v", list.Items)
	}
}
