//go:build windows

package desktopshell

import (
	"strings"
	"testing"
)

type recordingBridgeHandler struct {
	calls        []string
	hitRects     []hitRect
	lockExpand   bool
	visualBounds *PetVisualBounds
	topmost      bool
	edgeSnap     *bool
	edgePeek     *bool
	fullFade     *bool
	clickLock    *bool
	panelOpenReq PanelOpenRequest
	panelResizeW int
	panelResizeH int
	panelSeq     int
	panelCloseSq int
	stageW       int
	stageH       int
	chaseEnabled bool
	chaseSession string
	chaseSpeed   float64
	chaseRadius  float64
	chaseImage   string
	moveEnabled  bool
	moveCfg      PetMoveConfig
	openedURL    string
}

func (r *recordingBridgeHandler) setHitRects(rects []hitRect, lockExpand bool, vb *PetVisualBounds) {
	r.calls = append(r.calls, "hit-rects")
	r.hitRects = rects
	r.lockExpand = lockExpand
	r.visualBounds = vb
}
func (r *recordingBridgeHandler) startDrag() { r.calls = append(r.calls, "drag-start") }
func (r *recordingBridgeHandler) setTopmost(v bool) {
	r.calls = append(r.calls, "topmost")
	r.topmost = v
}
func (r *recordingBridgeHandler) setEdgeHabits(s, p *bool) {
	r.calls = append(r.calls, "edge-habits")
	r.edgeSnap = s
	r.edgePeek = p
}
func (r *recordingBridgeHandler) setShellBehaviors(fade, lock *bool) {
	r.calls = append(r.calls, "shell-behaviors")
	r.fullFade = fade
	r.clickLock = lock
}
func (r *recordingBridgeHandler) openCompanionPanel(req PanelOpenRequest) {
	r.calls = append(r.calls, "panel-open")
	r.panelOpenReq = req
}
func (r *recordingBridgeHandler) resizeCompanionPanel(w, h, seq int) {
	r.calls = append(r.calls, "panel-resize")
	r.panelResizeW = w
	r.panelResizeH = h
	r.panelSeq = seq
}
func (r *recordingBridgeHandler) closeCompanionPanel(seq int) {
	r.calls = append(r.calls, "panel-close")
	r.panelCloseSq = seq
}
func (r *recordingBridgeHandler) setStageSize(w, h int) {
	r.calls = append(r.calls, "stage-size")
	r.stageW = w
	r.stageH = h
}
func (r *recordingBridgeHandler) setChaseMode(enabled bool, sid string, spd, rad float64, img string) {
	r.calls = append(r.calls, "chase-mode")
	r.chaseEnabled = enabled
	r.chaseSession = sid
	r.chaseSpeed = spd
	r.chaseRadius = rad
	r.chaseImage = img
}
func (r *recordingBridgeHandler) setMoveMode(enabled bool, cfg PetMoveConfig) {
	r.calls = append(r.calls, "move-mode")
	r.moveEnabled = enabled
	r.moveCfg = cfg
}
func (r *recordingBridgeHandler) openLogs() { r.calls = append(r.calls, "open-logs") }
func (r *recordingBridgeHandler) openExternalURL(rawURL string) {
	r.calls = append(r.calls, "open-url")
	r.openedURL = rawURL
}
func (r *recordingBridgeHandler) requestQuit() { r.calls = append(r.calls, "quit") }

func TestDispatchPetBridgeMessageRoutesAllCommandsAndDefaults(t *testing.T) {
	const base = "http://127.0.0.1:51234/"
	h := &recordingBridgeHandler{}

	// Nil handler must be safely ignored.
	dispatchPetBridgeMessage(petBridgeMessage{Type: "pet-quit"}, nil)

	raws := []string{
		`{"type":"pet-hit-rects","rects":[{"x":1,"y":2,"w":30,"h":40}],"lockExpand":true}`,
		`{"type":"pet-drag-start"}`,
		`{"type":"pet-set-topmost","value":false}`,
		`{"type":"pet-set-edge-habits","edgeSnap":false,"edgePeek":true}`,
		`{"type":"pet-set-shell-behaviors","fullscreenFadeEnabled":true,"clickThroughLocked":true}`,
		`{"type":"pet-panel-open","panel":"minigame","direction":"vertical","width":620,"height":380}`,
		`{"type":"pet-panel-resize","width":268,"height":312,"seq":5}`,
		`{"type":"pet-panel-close","seq":5}`,
		`{"type":"pet-set-stage-size","width":520,"height":680}`,
		`{"type":"pet-set-chase-mode","enabled":true,"sessionId":"kite_1","cursorImage":"items/kite/01.png"}`,
		`{"type":"pet-set-move-mode","enabled":true,"moveId":"mv_idle_1","mode":"plane_2d","minDistance":120,"maxDistance":360}`,
		`{"type":"pet-open-logs"}`,
		`{"type":"pet-open-url","url":"https://v.douyin.com/DXybEuGJYG0/"}`,
		`{"type":"pet-quit"}`,
	}
	for i, raw := range raws {
		src := base
		if i == 5 || i == 6 {
			src = base + "?view=panel"
		}
		parsed, ok := parsePetBridgeMessage(ModePlayer, base, src, raw)
		if !ok {
			t.Fatalf("failed to parse %s", raw)
		}
		dispatchPetBridgeMessage(parsed, h)
	}

	wantCalls := []string{
		"hit-rects",
		"drag-start",
		"topmost",
		"edge-habits",
		"shell-behaviors",
		"panel-open",
		"panel-resize",
		"panel-close",
		"stage-size",
		"chase-mode",
		"move-mode",
		"open-logs",
		"open-url",
		"quit",
	}
	if len(h.calls) != len(wantCalls) {
		t.Fatalf("expected %d calls (%v), got %v", len(wantCalls), wantCalls, h.calls)
	}
	for i, w := range wantCalls {
		if h.calls[i] != w {
			t.Fatalf("call[%d]: expected %q, got %q", i, w, h.calls[i])
		}
	}
	if !h.lockExpand || len(h.hitRects) != 1 || h.topmost {
		t.Fatalf("unexpected hitRects/topmost state: lock=%v len=%d topmost=%v", h.lockExpand, len(h.hitRects), h.topmost)
	}
	if h.edgeSnap == nil || *h.edgeSnap || h.edgePeek == nil || !*h.edgePeek {
		t.Fatalf("unexpected edge habits: snap=%v peek=%v", h.edgeSnap, h.edgePeek)
	}
	if h.fullFade == nil || !*h.fullFade || h.clickLock == nil || !*h.clickLock {
		t.Fatalf("unexpected shell behaviors: fade=%v lock=%v", h.fullFade, h.clickLock)
	}
	// Omitted seq must default to -1 and omitted focus to true.
	if h.panelOpenReq.Seq != -1 || !h.panelOpenReq.Focus || h.panelOpenReq.Panel != PanelKindMinigame ||
		h.panelOpenReq.Direction != PanelDirectionVertical || h.panelOpenReq.Width != 620 || h.panelOpenReq.Height != 380 {
		t.Fatalf("unexpected panel open defaults: %+v", h.panelOpenReq)
	}
	if h.panelResizeW != 268 || h.panelResizeH != 312 || h.panelSeq != 5 || h.panelCloseSq != 5 {
		t.Fatalf("unexpected panel resize/close args: w=%d h=%d seq=%d closeSeq=%d", h.panelResizeW, h.panelResizeH, h.panelSeq, h.panelCloseSq)
	}
	if h.stageW != 520 || h.stageH != 680 {
		t.Fatalf("unexpected stage size: %dx%d", h.stageW, h.stageH)
	}
	if h.openedURL != "https://v.douyin.com/DXybEuGJYG0/" {
		t.Fatalf("unexpected opened url: %q", h.openedURL)
	}
	// Omitted chase speed and catch radius must use package defaults.
	if !h.chaseEnabled || h.chaseSession != "kite_1" || h.chaseSpeed != chaseDefaultSpeedLogical || h.chaseRadius != chaseDefaultCatchRadiusLogical || h.chaseImage != "items/kite/01.png" {
		t.Fatalf("unexpected chase defaults: enabled=%v sid=%q spd=%v rad=%v img=%q", h.chaseEnabled, h.chaseSession, h.chaseSpeed, h.chaseRadius, h.chaseImage)
	}
	// Omitted move speed and duration must use package defaults, and plane_2d clears direction.
	if !h.moveEnabled || h.moveCfg.MoveID != "mv_idle_1" || h.moveCfg.Mode != MoveModePlane2D || h.moveCfg.Direction != "" ||
		h.moveCfg.MotionStyle != MoveMotionStyleGlide ||
		h.moveCfg.SpeedLogical != moveDefaultSpeedLogical || h.moveCfg.DurationMS != moveDefaultDurationMS ||
		h.moveCfg.MinDistanceLogical == nil || *h.moveCfg.MinDistanceLogical != 120 ||
		h.moveCfg.MaxDistanceLogical == nil || *h.moveCfg.MaxDistanceLogical != 360 {
		t.Fatalf("unexpected move defaults: enabled=%v cfg=%+v", h.moveEnabled, h.moveCfg)
	}
}

func TestParsePetBridgeMessageOpenURLWhitelist(t *testing.T) {
	const base = "http://127.0.0.1:51234/"
	maxLenURL := "https://v.douyin.com/" + strings.Repeat("a", 2048-len("https://v.douyin.com/"))
	allowed := []string{
		`{"type":"pet-open-url","url":"https://v.douyin.com/DXybEuGJYG0/"}`,
		`{"type":"pet-open-url","url":"https://www.douyin.com/user/MS4wLjABAAAA?from=share"}`,
		`{"type":"pet-open-url","url":"` + maxLenURL + `"}`,
	}
	for _, raw := range allowed {
		if _, ok := parsePetBridgeMessage(ModePlayer, base, base, raw); !ok {
			t.Fatalf("expected allowed pet-open-url: %s", raw[:110])
		}
	}
	tooLongURL := "https://v.douyin.com/" + strings.Repeat("a", 2048-len("https://v.douyin.com/")+1)
	blocked := []string{
		`{"type":"pet-open-url"}`,
		`{"type":"pet-open-url","url":""}`,
		`{"type":"pet-open-url","url":"http://v.douyin.com/DXybEuGJYG0/"}`,
		`{"type":"pet-open-url","url":"javascript:alert(1)"}`,
		`{"type":"pet-open-url","url":"file:///C:/Windows/System32/cmd.exe"}`,
		`{"type":"pet-open-url","url":"https://user:pass@v.douyin.com/x"}`,
		`{"type":"pet-open-url","url":"https://localhost/x"}`,
		`{"type":"pet-open-url","url":"https://example.com/x"}`,
		`{"type":"pet-open-url","url":"https://douyin.com.evil.cn/x"}`,
		`{"type":"pet-open-url","url":"https://v.douyin.com/a b"}`,
		`{"type":"pet-open-url","url":"` + tooLongURL + `"}`,
	}
	for _, raw := range blocked {
		if _, ok := parsePetBridgeMessage(ModePlayer, base, base, raw); ok {
			t.Fatalf("expected blocked pet-open-url: %s", raw)
		}
	}
	if _, ok := parsePetBridgeMessage(ModeStudio, base, base, allowed[0]); ok {
		t.Fatalf("studio mode must not accept pet-open-url")
	}
	if _, ok := parsePetBridgeMessage(ModePlayer, base, "http://127.0.0.1:59999/", allowed[0]); ok {
		t.Fatalf("cross-origin pet-open-url must be rejected")
	}

	ghMsg := `{"type":"pet-open-url","url":"https://"` + ` + ""`
	_ = ghMsg
	for _, hostPath := range []string{"github.com/godkey1314/muxiaokui-pet", "pet.mengdaidai.cn/download"} {
		u := "https:" + "//" + hostPath
		petRaw := `{"type":"pet-open-url","url":"` + u + `"}`
		if _, ok := parsePetBridgeMessage(ModePlayer, base, base, petRaw); !ok {
			t.Fatalf("expected allowed project url in player: %s", hostPath)
		}
		studioSrc := base + "studio/"
		studioRaw := `{"type":"open-external-url","url":"` + u + `"}`
		act, gotURL, ok := parseStudioBridgeAction(ModeStudio, base+"studio/", studioSrc, studioRaw)
		if !ok || act != "open-external-url" || gotURL != u {
			t.Fatalf("expected studio open-external-url for %s, got act=%q url=%q ok=%v", hostPath, act, gotURL, ok)
		}
		if _, _, ok := parseStudioBridgeAction(ModeStudio, base+"studio/", base, studioRaw); ok {
			t.Fatalf("non-studio path must not be accepted by parseStudioBridgeAction")
		}
	}
	badSpoof := `{"type":"open-external-url","url":"https:` + `//github.com.evil.cn/repo"}`
	if _, _, ok := parseStudioBridgeAction(ModeStudio, base+"studio/", base+"studio/", badSpoof); ok {
		t.Fatalf("spoofed suffix domain must be blocked")
	}
}
