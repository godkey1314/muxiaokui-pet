package transport

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"muxiaokui-companion/internal/bundle"
	"muxiaokui-companion/internal/engine"
	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/minigame"
	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/petassets"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/provider/tts"
	"muxiaokui-companion/internal/sensory"
	"muxiaokui-companion/internal/store"
)

type stubPetModelChecker struct {
	ttsModelPath string
}

func (c stubPetModelChecker) FindReadyModelForSlot(_ context.Context, slot, _ string) (string, bool, error) {
	if slot == "tts" && c.ttsModelPath != "" {
		return c.ttsModelPath, true, nil
	}
	return "", false, nil
}

type stubPetTTSProvider struct {
	mu    sync.Mutex
	calls []tts.SynthesizeRequest
	fn    func(ctx context.Context, req tts.SynthesizeRequest) (tts.SynthesizeResult, error)
}

func (p *stubPetTTSProvider) Synthesize(ctx context.Context, req tts.SynthesizeRequest) (tts.SynthesizeResult, error) {
	p.mu.Lock()
	p.calls = append(p.calls, req)
	fn := p.fn
	p.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return tts.SynthesizeResult{
		Audio:      makeTransportTestWAV(24000, 12000),
		MimeType:   "audio/wav",
		SampleRate: 24000,
	}, nil
}

func makeTransportTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 80, B: 120, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeTransportTestGIF(t *testing.T, w, h int) []byte {
	t.Helper()
	pal := color.Palette{color.Transparent, color.RGBA{R: 64, G: 200, B: 255, A: 255}}
	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	img.SetColorIndex(0, 0, 1)
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatalf("encode gif: %v", err)
	}
	return buf.Bytes()
}

func makeTransportTestWebP(w, h int) []byte {
	vp8lPayload := []byte{0x2F, 0x00, 0x00, 0x00, 0x00, 0x00}
	totalLen := 12 + (8 + 10) + (8 + len(vp8lPayload))
	buf := make([]byte, totalLen)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(totalLen-8))
	copy(buf[8:12], "WEBP")
	copy(buf[12:16], "VP8X")
	binary.LittleEndian.PutUint32(buf[16:20], 10)
	wm1 := uint32(w - 1)
	hm1 := uint32(h - 1)
	buf[24] = byte(wm1)
	buf[25] = byte(wm1 >> 8)
	buf[26] = byte(wm1 >> 16)
	buf[27] = byte(hm1)
	buf[28] = byte(hm1 >> 8)
	buf[29] = byte(hm1 >> 16)
	copy(buf[30:34], "VP8L")
	binary.LittleEndian.PutUint32(buf[34:38], uint32(len(vp8lPayload)))
	copy(buf[38:], vp8lPayload)
	return buf
}

func makeTransportTestMP3() []byte {
	buf := make([]byte, 0, 64)
	buf = append(buf, 'I', 'D', '3', 0x03, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00)
	buf = append(buf, 0xFF, 0xFB, 0x90, 0x00)
	buf = append(buf, make([]byte, 32)...)
	return buf
}

func makeTransportTestWAV(sampleRate, numSamples int) []byte {
	byteRate := sampleRate * 2
	dataSize := numSamples * 2
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(byteRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataSize))
	for i := 0; i < numSamples; i++ {
		_ = binary.Write(&buf, binary.LittleEndian, int16(800))
	}
	return buf.Bytes()
}

type petTestEnv struct {
	mux       http.Handler
	petAssets *petassets.Manager
	packs     *pack.Loader
	chat      *engine.ChatService
	ttsStub   *stubPetTTSProvider
	root      string
}

func setupPetTransportTestEnv(t *testing.T, enableStudio bool) *petTestEnv {
	t.Helper()
	root := t.TempDir()

	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	packsDir := filepath.Join(root, "packs")
	seedDir := filepath.Join(packsDir, "local-seed-voice")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatalf("mkdir seed pack: %v", err)
	}
	if err := os.WriteFile(filepath.Join(seedDir, "manifest.json"), []byte(`{"id":"local-seed-voice","name":"Seed","version":"0.1.0"}`), 0o644); err != nil {
		t.Fatalf("write seed manifest: %v", err)
	}

	// Prepare a minimal custom_voice TTS model directory so sensory.Service.Synthesize uses speaker slots cleanly.
	ttsModelDir := filepath.Join(root, "models", "tts-custom")
	if err := os.MkdirAll(ttsModelDir, 0o755); err != nil {
		t.Fatalf("mkdir tts model dir: %v", err)
	}
	modelCfg := `{"tts_model_type":"custom_voice","talker_config":{"spk_id":{"voice_calm":0,"voice_lively":1}}}`
	if err := os.WriteFile(filepath.Join(ttsModelDir, "config.json"), []byte(modelCfg), 0o644); err != nil {
		t.Fatalf("write tts config.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ttsModelDir, "model-meta.json"), []byte(`{"defaultSpeaker":"voice_calm"}`), 0o644); err != nil {
		t.Fatalf("write tts model-meta.json: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	packLoader := pack.NewLoader(packsDir, st)
	if _, err := packLoader.SetActivePack(context.Background(), "local-seed-voice"); err != nil {
		t.Fatalf("SetActivePack(local-seed-voice): %v", err)
	}
	petMgr := petassets.NewManager(filepath.Join(root, "pet-assets"))
	petMgr.SetSettingsStore(st)
	chatSvc := engine.NewChatService(&stubTransportHost{client: &stubTransportDSHClient{}}, st, logger)
	t.Cleanup(chatSvc.Shutdown)
	ttsStub := &stubPetTTSProvider{}

	sensorySvc := sensory.NewService(st, stubPetModelChecker{ttsModelPath: filepath.Join(ttsModelDir, "config.json")}, nil, logger)
	sensorySvc.SetVoiceRuntime(packLoader, nil, nil, ttsStub, nil)

	mux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: enableStudio,
		Packs:        packLoader,
		PetAssets:    petMgr,
		Sensory:      sensorySvc,
		Chat:         chatSvc,
	})
	return &petTestEnv{
		mux:       mux,
		petAssets: petMgr,
		packs:     packLoader,
		chat:      chatSvc,
		ttsStub:   ttsStub,
		root:      root,
	}
}

func TestPetAssetsAndVoicePackStudioRoutesStrippedInReleaseMode(t *testing.T) {
	env := setupPetTransportTestEnv(t, false)

	// Seed one item and one animation directly via manager so public read endpoints return 200.
	item, err := env.petAssets.CreateItem(context.Background(), petassets.CreateItemInput{
		ID:       "ribbon_01",
		Name:     "红丝带",
		Category: "headwear",
		Frames: []petassets.UploadedFrame{
			{OrigFilename: "ribbon.png", Data: makeTransportTestPNG(t, 40, 40)},
		},
	})
	if err != nil {
		t.Fatalf("seed item: %v", err)
	}
	anim, err := env.petAssets.CreateAnimation(context.Background(), petassets.CreateAnimationInput{
		ID:   "float_star",
		Name: "星星",
		Kind: "prop_overlay",
		Frames: []petassets.UploadedFrame{
			{OrigFilename: "star.png", Data: makeTransportTestPNG(t, 32, 32)},
		},
	})
	if err != nil {
		t.Fatalf("seed animation: %v", err)
	}

	// All public read routes must return 200 even when EnableStudio=false.
	for _, path := range []string{
		"/api/pet/items",
		item.Frames[0].URL,
		"/api/pet/animations",
		anim.Frames[0].URL,
		"/api/pet/rules",
		"/api/pack/active/voice-pack",
	} {
		rec := httptest.NewRecorder()
		env.mux.ServeHTTP(rec, loopbackReq(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for public route %s when EnableStudio=false, got %d: %s", path, rec.Code, rec.Body.String())
		}
	}

	// Every Studio write/synth/preview route & retired accessories route must return physical 404.
	studioCases := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/pet/accessories"},
		{http.MethodPost, "/api/studio/pet/accessories"},
		{http.MethodPost, "/api/studio/pet/items"},
		{http.MethodPut, "/api/studio/pet/items/ribbon_01"},
		{http.MethodPut, "/api/studio/pet/items/ribbon_01/frames"},
		{http.MethodDelete, "/api/studio/pet/items/ribbon_01"},
		{http.MethodPost, "/api/studio/pet/animations"},
		{http.MethodPut, "/api/studio/pet/animations/float_star"},
		{http.MethodPut, "/api/studio/pet/animations/float_star/frames"},
		{http.MethodDelete, "/api/studio/pet/animations/float_star"},
		{http.MethodPut, "/api/studio/pet/rules"},
		{http.MethodPost, "/api/studio/pet/rules/reset"},
		{http.MethodGet, "/api/studio/packs/demo/voice-pack"},
		{http.MethodPut, "/api/studio/packs/demo/voice-pack"},
		{http.MethodPost, "/api/studio/packs/demo/voice-pack/synthesize"},
		{http.MethodPost, "/api/studio/packs/demo/voice-pack/lines/line_1/audio"},
		{http.MethodDelete, "/api/studio/packs/demo/voice-pack/lines/line_1/audio"},
		{http.MethodGet, "/api/studio/packs/demo/voice-pack/audio/line_1"},
	}
	for _, tc := range studioCases {
		rec := httptest.NewRecorder()
		env.mux.ServeHTTP(rec, loopbackReq(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %s %s when EnableStudio=false, got %d", tc.method, tc.path, rec.Code)
		}
	}
}

func TestPetItemAndAnimationHTTPFlow(t *testing.T) {
	env := setupPetTransportTestEnv(t, true)
	pngBytes := makeTransportTestPNG(t, 96, 64)
	pngBytesAlt := makeTransportTestPNG(t, 48, 48)

	// Retired /api/pet/accessories route returns 404 even when EnableStudio=true.
	retiredRec := httptest.NewRecorder()
	env.mux.ServeHTTP(retiredRec, loopbackReq(http.MethodGet, "/api/pet/accessories", nil))
	if retiredRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for retired /api/pet/accessories, got %d", retiredRec.Code)
	}

	// 1. Upload headwear item PNG via multipart.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("id", "xmas_hat")
	_ = mw.WriteField("name", "圣诞帽")
	_ = mw.WriteField("category", "headwear")
	_ = mw.WriteField("equippable", `{"slot":"head","anchor":{"offsetX":0.02,"offsetY":-0.4,"scale":0.75,"rotation":-3}}`)
	fw, _ := mw.CreateFormFile("files", "hat.png")
	_, _ = fw.Write(pngBytes)
	_ = mw.Close()

	req := loopbackReq(http.MethodPost, "/api/studio/pet/items", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	env.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 uploading item, got %d: %s", rec.Code, rec.Body.String())
	}
	var item protocol.PetItemView
	if err := json.NewDecoder(rec.Body).Decode(&item); err != nil {
		t.Fatalf("decode item: %v", err)
	}
	if item.ID != "xmas_hat" || item.Category != "headwear" || item.PreferredZone != "head" || item.Equippable == nil || item.Equippable.Slot != "head" || len(item.Frames) != 1 {
		t.Fatalf("unexpected item response: %+v", item)
	}

	// Fetch public frame with matching vTag -> immutable; mismatched vTag -> must-revalidate.
	fileRec := httptest.NewRecorder()
	env.mux.ServeHTTP(fileRec, loopbackReq(http.MethodGet, item.Frames[0].URL, nil))
	if fileRec.Code != http.StatusOK {
		t.Fatalf("expected 200 fetching item frame, got %d", fileRec.Code)
	}
	if fileRec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("unexpected Cache-Control: %q", fileRec.Header().Get("Cache-Control"))
	}
	if !bytes.Equal(fileRec.Body.Bytes(), pngBytes) {
		t.Fatalf("downloaded item png mismatch")
	}
	staleRec := httptest.NewRecorder()
	env.mux.ServeHTTP(staleRec, loopbackReq(http.MethodGet, "/api/pet/items/xmas_hat/stale-vtag/001.png", nil))
	if staleRec.Code != http.StatusOK || staleRec.Header().Get("Cache-Control") != "public, max-age=0, must-revalidate" {
		t.Fatalf("expected must-revalidate for mismatched vTag, got code=%d cc=%q", staleRec.Code, staleRec.Header().Get("Cache-Control"))
	}

	// Forged PNG upload -> 400.
	var badBody bytes.Buffer
	bmw := multipart.NewWriter(&badBody)
	bfw, _ := bmw.CreateFormFile("files", "bad.png")
	_, _ = bfw.Write([]byte("not a png"))
	_ = bmw.Close()
	badReq := loopbackReq(http.MethodPost, "/api/studio/pet/items", &badBody)
	badReq.Header.Set("Content-Type", bmw.FormDataContentType())
	badRec := httptest.NewRecorder()
	env.mux.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for forged png upload, got %d", badRec.Code)
	}

	// Update item metadata & anchor -> 200.
	updRec := httptest.NewRecorder()
	env.mux.ServeHTTP(updRec, loopbackReq(http.MethodPut, "/api/studio/pet/items/xmas_hat", strings.NewReader(`{"equippable":{"slot":"head","anchor":{"offsetX":0.2,"offsetY":-0.3,"scale":0.75,"rotation":10}},"inventoryOrder":15}`)))
	if updRec.Code != http.StatusOK {
		t.Fatalf("expected 200 updating item, got %d: %s", updRec.Code, updRec.Body.String())
	}

	// Replace item frames via PUT /api/studio/pet/items/{id}/frames -> 200 + new VersionTag.
	var replBody bytes.Buffer
	rmw := multipart.NewWriter(&replBody)
	rfw, _ := rmw.CreateFormFile("files", "new_hat.png")
	_, _ = rfw.Write(pngBytesAlt)
	_ = rmw.Close()
	replReq := loopbackReq(http.MethodPut, "/api/studio/pet/items/xmas_hat/frames", &replBody)
	replReq.Header.Set("Content-Type", rmw.FormDataContentType())
	replRec := httptest.NewRecorder()
	env.mux.ServeHTTP(replRec, replReq)
	if replRec.Code != http.StatusOK {
		t.Fatalf("expected 200 replacing item frames, got %d: %s", replRec.Code, replRec.Body.String())
	}
	var replItem protocol.PetItemView
	if err := json.NewDecoder(replRec.Body).Decode(&replItem); err != nil {
		t.Fatalf("decode replaced item: %v", err)
	}
	if replItem.VersionTag == item.VersionTag || replItem.Frames[0].Width != 48 {
		t.Fatalf("expected new versionTag and 48px width, got %+v", replItem)
	}

	// 2. Upload multi-frame animation (PNG + WebP + GIF); retired "snack" kind rejected with 400.
	webpBytes := makeTransportTestWebP(64, 48)
	gifBytes := makeTransportTestGIF(t, 48, 48)
	var snackAnimBody bytes.Buffer
	smw := multipart.NewWriter(&snackAnimBody)
	_ = smw.WriteField("id", "snack_cake")
	_ = smw.WriteField("kind", "snack")
	sf1, _ := smw.CreateFormFile("files", "1.png")
	_, _ = sf1.Write(pngBytes)
	_ = smw.Close()
	snackReq := loopbackReq(http.MethodPost, "/api/studio/pet/animations", &snackAnimBody)
	snackReq.Header.Set("Content-Type", smw.FormDataContentType())
	snackRec := httptest.NewRecorder()
	env.mux.ServeHTTP(snackRec, snackReq)
	if snackRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting retired snack animation kind, got %d", snackRec.Code)
	}

	var animBody bytes.Buffer
	amw := multipart.NewWriter(&animBody)
	_ = amw.WriteField("id", "prop_sparkle")
	_ = amw.WriteField("name", "闪亮星光")
	_ = amw.WriteField("kind", "prop_overlay")
	_ = amw.WriteField("fps", "10")
	_ = amw.WriteField("fadeMs", "180")
	_ = amw.WriteField("placement", `{"offsetX":0.1,"offsetY":0.2,"scale":0.9,"rotation":0,"motionStyle":"pop"}`)
	af1, _ := amw.CreateFormFile("files", "1.png")
	_, _ = af1.Write(pngBytes)
	af2, _ := amw.CreateFormFile("files", "2.webp")
	_, _ = af2.Write(webpBytes)
	af3, _ := amw.CreateFormFile("files", "3.gif")
	_, _ = af3.Write(gifBytes)
	_ = amw.Close()

	animReq := loopbackReq(http.MethodPost, "/api/studio/pet/animations", &animBody)
	animReq.Header.Set("Content-Type", amw.FormDataContentType())
	animRec := httptest.NewRecorder()
	env.mux.ServeHTTP(animRec, animReq)
	if animRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 uploading animation, got %d: %s", animRec.Code, animRec.Body.String())
	}
	var anim protocol.PetAnimationView
	if err := json.NewDecoder(animRec.Body).Decode(&anim); err != nil {
		t.Fatalf("decode animation: %v", err)
	}
	if anim.FrameCount != 3 || anim.Frames[0].Filename != "001.png" || anim.Frames[1].Filename != "002.webp" || anim.Frames[2].Filename != "003.gif" {
		t.Fatalf("unexpected animation frames: %+v", anim)
	}

	// Fetch frame 2 (WebP) and verify bytes + immutable cache header.
	f2Rec := httptest.NewRecorder()
	env.mux.ServeHTTP(f2Rec, loopbackReq(http.MethodGet, anim.Frames[1].URL, nil))
	if f2Rec.Code != http.StatusOK || f2Rec.Header().Get("Content-Type") != "image/webp" || f2Rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("unexpected frame 2 response: code=%d ct=%q cc=%q", f2Rec.Code, f2Rec.Header().Get("Content-Type"), f2Rec.Header().Get("Cache-Control"))
	}
	if !bytes.Equal(f2Rec.Body.Bytes(), webpBytes) {
		t.Fatalf("frame 2 webp bytes mismatch")
	}

	// Replace animation frames -> 200 + updated frame count.
	var animReplBody bytes.Buffer
	armw := multipart.NewWriter(&animReplBody)
	arf, _ := armw.CreateFormFile("files", "only_one.png")
	_, _ = arf.Write(pngBytesAlt)
	_ = armw.Close()
	animReplReq := loopbackReq(http.MethodPut, "/api/studio/pet/animations/prop_sparkle/frames", &animReplBody)
	animReplReq.Header.Set("Content-Type", armw.FormDataContentType())
	animReplRec := httptest.NewRecorder()
	env.mux.ServeHTTP(animReplRec, animReplReq)
	if animReplRec.Code != http.StatusOK {
		t.Fatalf("expected 200 replacing animation frames, got %d: %s", animReplRec.Code, animReplRec.Body.String())
	}
	var animReplaced protocol.PetAnimationView
	if err := json.NewDecoder(animReplRec.Body).Decode(&animReplaced); err != nil {
		t.Fatalf("decode replaced animation: %v", err)
	}
	if animReplaced.FrameCount != 1 || animReplaced.VersionTag == anim.VersionTag {
		t.Fatalf("expected 1 replaced frame with new versionTag, got %+v", animReplaced)
	}

	// Delete item and animation -> 200.
	delItemRec := httptest.NewRecorder()
	env.mux.ServeHTTP(delItemRec, loopbackReq(http.MethodDelete, "/api/studio/pet/items/xmas_hat", nil))
	if delItemRec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting item, got %d", delItemRec.Code)
	}
	delAnimRec := httptest.NewRecorder()
	env.mux.ServeHTTP(delAnimRec, loopbackReq(http.MethodDelete, "/api/studio/pet/animations/prop_sparkle", nil))
	if delAnimRec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting animation, got %d", delAnimRec.Code)
	}
}

func TestVoicePackHTTPLegacyIdRejectedAndSynthesizeEndToEnd(t *testing.T) {
	env := setupPetTransportTestEnv(t, true)
	ctx := context.Background()

	// 1. Missing valid pack IDs return 404; invalid pack IDs return 400 INVALID_PACK_ID.
	missingPutRec := httptest.NewRecorder()
	env.mux.ServeHTTP(missingPutRec, loopbackReq(http.MethodPut, "/api/studio/packs/demo/voice-pack", strings.NewReader(`{"slots":[]}`)))
	if missingPutRec.Code != http.StatusNotFound || !strings.Contains(missingPutRec.Body.String(), `"PACK_NOT_FOUND"`) {
		t.Fatalf("expected 404 PACK_NOT_FOUND putting missing demo voice pack, got %d: %s", missingPutRec.Code, missingPutRec.Body.String())
	}
	missingSynthRec := httptest.NewRecorder()
	env.mux.ServeHTTP(missingSynthRec, loopbackReq(http.MethodPost, "/api/studio/packs/demo/voice-pack/synthesize", strings.NewReader(`{"synthesizeAll":true}`)))
	if missingSynthRec.Code != http.StatusNotFound || !strings.Contains(missingSynthRec.Body.String(), `"PACK_NOT_FOUND"`) {
		t.Fatalf("expected 404 PACK_NOT_FOUND synthesizing missing demo voice pack, got %d: %s", missingSynthRec.Code, missingSynthRec.Body.String())
	}
	for _, badID := range []string{"Demo", "DEMO", "con", "-bad"} {
		putRec := httptest.NewRecorder()
		env.mux.ServeHTTP(putRec, loopbackReq(http.MethodPut, "/api/studio/packs/"+badID+"/voice-pack", strings.NewReader(`{"slots":[]}`)))
		if putRec.Code != http.StatusBadRequest || !strings.Contains(putRec.Body.String(), `"INVALID_PACK_ID"`) {
			t.Fatalf("expected 400 INVALID_PACK_ID putting %q voice pack, got %d: %s", badID, putRec.Code, putRec.Body.String())
		}
		synthRec := httptest.NewRecorder()
		env.mux.ServeHTTP(synthRec, loopbackReq(http.MethodPost, "/api/studio/packs/"+badID+"/voice-pack/synthesize", strings.NewReader(`{"synthesizeAll":true}`)))
		if synthRec.Code != http.StatusBadRequest || !strings.Contains(synthRec.Body.String(), `"INVALID_PACK_ID"`) {
			t.Fatalf("expected 400 INVALID_PACK_ID synthesizing %q voice pack, got %d: %s", badID, synthRec.Code, synthRec.Body.String())
		}
	}

	// 2. Create and activate private pack.
	if _, err := env.packs.CreatePack(ctx, protocol.CreatePackRequest{ID: "local-pet-vp", Name: "语音测试包"}); err != nil {
		t.Fatalf("CreatePack: %v", err)
	}
	if _, err := env.packs.SetActivePack(ctx, "local-pet-vp"); err != nil {
		t.Fatalf("SetActivePack: %v", err)
	}

	// 3. Save scripts via PUT.
	scriptPayload := `{
		"slots": [
			{
				"slot": "greet",
				"label": "问候",
				"lines": [
					{"id": "line_1", "text": "第一句你好", "bubbleText": "你好", "speakerSlot": "voice_calm"},
					{"id": "line_2", "text": "第二句开心", "bubbleText": "开心", "speakerSlot": "voice_lively"},
					{"id": "line_fail", "text": "触发失败句", "bubbleText": "失败", "speakerSlot": "voice_calm"}
				]
			}
		]
	}`
	putRec := httptest.NewRecorder()
	env.mux.ServeHTTP(putRec, loopbackReq(http.MethodPut, "/api/studio/packs/local-pet-vp/voice-pack", strings.NewReader(scriptPayload)))
	if putRec.Code != http.StatusOK {
		t.Fatalf("expected 200 saving scripts, got %d: %s", putRec.Code, putRec.Body.String())
	}

	wavLine1 := makeTransportTestWAV(24000, 12000)
	wavLine2 := makeTransportTestWAV(24000, 24000)
	env.ttsStub.fn = func(_ context.Context, req tts.SynthesizeRequest) (tts.SynthesizeResult, error) {
		switch req.Text {
		case "第一句你好":
			return tts.SynthesizeResult{Audio: wavLine1, MimeType: "audio/wav", SampleRate: 24000}, nil
		case "第二句开心":
			return tts.SynthesizeResult{Audio: wavLine2, MimeType: "audio/wav", SampleRate: 24000}, nil
		default:
			return tts.SynthesizeResult{}, errors.New(`POST https://api.example.com/v1/audio/speech failed reading C:\secret\private\weights.bin and H:/local/cache/model.pt and /home/alice/key.pem`)
		}
	}

	// 4. Single-line synthesize -> persists WAV & readable via public active endpoint.
	singleRec := httptest.NewRecorder()
	env.mux.ServeHTTP(singleRec, loopbackReq(http.MethodPost, "/api/studio/packs/local-pet-vp/voice-pack/synthesize", strings.NewReader(`{"lineId":"line_1"}`)))
	if singleRec.Code != http.StatusOK {
		t.Fatalf("expected 200 single synthesize, got %d: %s", singleRec.Code, singleRec.Body.String())
	}
	var singleResp protocol.SynthesizeVoicePackResponse
	if err := json.NewDecoder(singleRec.Body).Decode(&singleResp); err != nil {
		t.Fatalf("decode single synthesize response: %v", err)
	}
	if singleResp.Synthesized != 1 || singleResp.Skipped != 0 || len(singleResp.Failed) != 0 {
		t.Fatalf("unexpected single synth counters: %+v", singleResp)
	}
	if !singleResp.VoicePack.Slots[0].Lines[0].AudioReady || singleResp.VoicePack.Slots[0].Lines[0].SampleRate != 24000 {
		t.Fatalf("expected line_1 audioReady after synth: %+v", singleResp.VoicePack.Slots[0].Lines[0])
	}

	// Verify public active voice-pack & public audio endpoint cache headers and exact bytes.
	pubVPRec := httptest.NewRecorder()
	env.mux.ServeHTTP(pubVPRec, loopbackReq(http.MethodGet, "/api/pack/active/voice-pack", nil))
	if pubVPRec.Code != http.StatusOK {
		t.Fatalf("expected 200 getting active voice pack, got %d", pubVPRec.Code)
	}
	var pubVP protocol.VoicePackView
	if err := json.NewDecoder(pubVPRec.Body).Decode(&pubVP); err != nil {
		t.Fatalf("decode active voice pack: %v", err)
	}
	pubAudioURL := pubVP.Slots[0].Lines[0].AudioURL
	if !strings.HasPrefix(pubAudioURL, "/api/pack/active/voice-pack/audio/line_1?p=local-pet-vp&v=") {
		t.Fatalf("unexpected public audioUrl: %q", pubAudioURL)
	}
	pubAudioRec := httptest.NewRecorder()
	env.mux.ServeHTTP(pubAudioRec, loopbackReq(http.MethodGet, pubAudioURL, nil))
	if pubAudioRec.Code != http.StatusOK || pubAudioRec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("unexpected versioned public audio response: code=%d cc=%q", pubAudioRec.Code, pubAudioRec.Header().Get("Cache-Control"))
	}
	if !bytes.Equal(pubAudioRec.Body.Bytes(), wavLine1) {
		t.Fatalf("public synthesized audio bytes mismatch")
	}

	// Mismatched pack query parameter (?p=demo) must return 404 to prevent cross-pack cache poisoning.
	wrongPackRec := httptest.NewRecorder()
	env.mux.ServeHTTP(wrongPackRec, loopbackReq(http.MethodGet, "/api/pack/active/voice-pack/audio/line_1?p=demo&v="+pubVP.Slots[0].Lines[0].VersionTag, nil))
	if wrongPackRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for mismatched ?p= pack query, got %d", wrongPackRec.Code)
	}

	// Without ?v= or with mismatched ?v=, Cache-Control must revalidate.
	unverRec := httptest.NewRecorder()
	env.mux.ServeHTTP(unverRec, loopbackReq(http.MethodGet, "/api/pack/active/voice-pack/audio/line_1", nil))
	if unverRec.Code != http.StatusOK || unverRec.Header().Get("Cache-Control") != "public, max-age=0, must-revalidate" {
		t.Fatalf("unexpected unversioned public audio Cache-Control: code=%d cc=%q", unverRec.Code, unverRec.Header().Get("Cache-Control"))
	}
	staleVRec := httptest.NewRecorder()
	env.mux.ServeHTTP(staleVRec, loopbackReq(http.MethodGet, "/api/pack/active/voice-pack/audio/line_1?p=local-pet-vp&v=wrong-tag", nil))
	if staleVRec.Code != http.StatusOK || staleVRec.Header().Get("Cache-Control") != "public, max-age=0, must-revalidate" {
		t.Fatalf("expected must-revalidate on mismatched ?v=, got code=%d cc=%q", staleVRec.Code, staleVRec.Header().Get("Cache-Control"))
	}

	// 5. Batch synthesizeAll (force=false): skips line_1, synthesizes line_2, records sanitized failure for line_fail.
	batchRec := httptest.NewRecorder()
	env.mux.ServeHTTP(batchRec, loopbackReq(http.MethodPost, "/api/studio/packs/local-pet-vp/voice-pack/synthesize", strings.NewReader(`{"synthesizeAll":true}`)))
	if batchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 batch synthesize, got %d: %s", batchRec.Code, batchRec.Body.String())
	}
	var batchResp protocol.SynthesizeVoicePackResponse
	if err := json.NewDecoder(batchRec.Body).Decode(&batchResp); err != nil {
		t.Fatalf("decode batch synth response: %v", err)
	}
	if batchResp.Skipped != 1 || batchResp.Synthesized != 1 || len(batchResp.Failed) != 1 {
		t.Fatalf("unexpected batch synth result: %+v", batchResp)
	}
	failErr := batchResp.Failed[0].Error
	if batchResp.Failed[0].LineID != "line_fail" ||
		strings.Contains(failErr, `C:\secret`) ||
		strings.Contains(failErr, "H:/local") ||
		strings.Contains(failErr, "/home/alice") ||
		!strings.Contains(failErr, "https://api.example.com/v1/audio/speech") {
		t.Fatalf("expected local paths sanitized while preserving HTTP URL, got %+v", batchResp.Failed[0])
	}

	// Verify speaker slot passed into TTS provider matches each line's speakerSlot.
	env.ttsStub.mu.Lock()
	calls := append([]tts.SynthesizeRequest(nil), env.ttsStub.calls...)
	env.ttsStub.mu.Unlock()
	if len(calls) < 2 || calls[0].Voice != "voice_calm" || calls[1].Voice != "voice_lively" {
		t.Fatalf("unexpected TTS speaker calls: %+v", calls)
	}

	// 6. Force re-synthesize single line.
	forceRec := httptest.NewRecorder()
	env.mux.ServeHTTP(forceRec, loopbackReq(http.MethodPost, "/api/studio/packs/local-pet-vp/voice-pack/synthesize", strings.NewReader(`{"lineId":"line_1","force":true,"speakerSlot":"voice_lively"}`)))
	if forceRec.Code != http.StatusOK {
		t.Fatalf("expected 200 force synthesize, got %d", forceRec.Code)
	}
	var forceResp protocol.SynthesizeVoicePackResponse
	_ = json.NewDecoder(forceRec.Body).Decode(&forceResp)
	if forceResp.Synthesized != 1 || forceResp.Skipped != 0 {
		t.Fatalf("expected force synthesize count=1, got %+v", forceResp)
	}

	// 7. Manual MP3 upload override and delete.
	mp3Bytes := makeTransportTestMP3()
	var upBody bytes.Buffer
	umw := multipart.NewWriter(&upBody)
	ufw, _ := umw.CreateFormFile("file", "override.mp3")
	_, _ = ufw.Write(mp3Bytes)
	_ = umw.Close()
	upReq := loopbackReq(http.MethodPost, "/api/studio/packs/local-pet-vp/voice-pack/lines/line_1/audio", &upBody)
	upReq.Header.Set("Content-Type", umw.FormDataContentType())
	upRec := httptest.NewRecorder()
	env.mux.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusOK {
		t.Fatalf("expected 200 uploading manual mp3, got %d: %s", upRec.Code, upRec.Body.String())
	}

	delAudioRec := httptest.NewRecorder()
	env.mux.ServeHTTP(delAudioRec, loopbackReq(http.MethodDelete, "/api/studio/packs/local-pet-vp/voice-pack/lines/line_1/audio", nil))
	if delAudioRec.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting line audio, got %d", delAudioRec.Code)
	}
	missingRec := httptest.NewRecorder()
	env.mux.ServeHTTP(missingRec, loopbackReq(http.MethodGet, "/api/studio/packs/local-pet-vp/voice-pack/audio/line_1", nil))
	if missingRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 reading deleted line audio, got %d", missingRec.Code)
	}
}

func TestVoicePackSynthesizeBaseModelUsesTargetPackRefAudioAndBlocksConcurrent409(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	packsDir := filepath.Join(root, "packs")
	writePack := func(id, refText string) string {
		dir := filepath.Join(packsDir, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir pack %s: %v", id, err)
		}
		refPath := filepath.Join(dir, "ref.wav")
		if err := os.WriteFile(refPath, makeTransportTestWAV(16000, 16000), 0o644); err != nil {
			t.Fatalf("write ref.wav for %s: %v", id, err)
		}
		manifest := `{"id":"` + id + `","name":"` + id + `","version":"0.1.0","voice":{"refAudio":"ref.wav","refText":"` + refText + `"}}`
		if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0o644); err != nil {
			t.Fatalf("write manifest for %s: %v", id, err)
		}
		return refPath
	}
	writePack("local-other-pack", "其他参考句")
	writePack("local-active-pack", "全局激活包参考句")
	targetRefPath := writePack("local-target-pack", "目标非激活包专属参考句")

	// Prepare a base (non-custom_voice) local TTS model directory so SynthesizeForPack must resolve ref.wav.
	ttsModelDir := filepath.Join(root, "models", "tts-base")
	if err := os.MkdirAll(ttsModelDir, 0o755); err != nil {
		t.Fatalf("mkdir tts base model dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ttsModelDir, "config.json"), []byte(`{"tts_model_type":"base"}`), 0o644); err != nil {
		t.Fatalf("write base config.json: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	packLoader := pack.NewLoader(packsDir, st)
	if _, err := packLoader.SetActivePack(ctx, "local-active-pack"); err != nil {
		t.Fatalf("SetActivePack: %v", err)
	}
	if _, err := packLoader.SaveVoicePackScripts(ctx, "local-target-pack", protocol.UpdateVoicePackRequest{
		Slots: []protocol.VoicePackSlotInput{
			{
				Slot:  "greet",
				Label: "问候",
				Lines: []protocol.VoicePackLineInput{
					{ID: "t_line_1", Text: "目标包专属台词"},
				},
			},
		},
	}); err != nil {
		t.Fatalf("seed target scripts: %v", err)
	}

	startedCh := make(chan struct{})
	releaseCh := make(chan struct{})
	var firstOnce sync.Once
	ttsStub := &stubPetTTSProvider{
		fn: func(_ context.Context, req tts.SynthesizeRequest) (tts.SynthesizeResult, error) {
			firstOnce.Do(func() {
				close(startedCh)
				<-releaseCh
			})
			return tts.SynthesizeResult{
				Audio:      makeTransportTestWAV(24000, 12000),
				MimeType:   "audio/wav",
				SampleRate: 24000,
			}, nil
		},
	}

	sensorySvc := sensory.NewService(st, stubPetModelChecker{ttsModelPath: filepath.Join(ttsModelDir, "config.json")}, nil, logger)
	sensorySvc.SetVoiceRuntime(packLoader, nil, nil, ttsStub, nil)
	mux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: true,
		Packs:        packLoader,
		Sensory:      sensorySvc,
	})

	// Launch first synthesis request on the NON-active pack; while in-flight, a concurrent request must get 409.
	firstRec := httptest.NewRecorder()
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		mux.ServeHTTP(firstRec, loopbackReq(http.MethodPost, "/api/studio/packs/local-target-pack/voice-pack/synthesize", strings.NewReader(`{"lineId":"t_line_1"}`)))
	}()

	<-startedCh
	conflictRec := httptest.NewRecorder()
	mux.ServeHTTP(conflictRec, loopbackReq(http.MethodPost, "/api/studio/packs/local-target-pack/voice-pack/synthesize", strings.NewReader(`{"lineId":"t_line_1","force":true}`)))
	if conflictRec.Code != http.StatusConflict {
		close(releaseCh)
		<-firstDone
		t.Fatalf("expected 409 Conflict for concurrent same-pack synthesize, got %d: %s", conflictRec.Code, conflictRec.Body.String())
	}

	close(releaseCh)
	<-firstDone
	if firstRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for first target pack synthesize, got %d: %s", firstRec.Code, firstRec.Body.String())
	}

	// Verify TTS provider strictly received the target (non-active) pack's ref.wav & refText, never the active pack's.
	ttsStub.mu.Lock()
	calls := append([]tts.SynthesizeRequest(nil), ttsStub.calls...)
	ttsStub.mu.Unlock()
	if len(calls) != 1 {
		t.Fatalf("expected exactly 1 TTS call, got %d", len(calls))
	}
	evalTargetRef, _ := filepath.EvalSymlinks(targetRefPath)
	evalGotRef, _ := filepath.EvalSymlinks(calls[0].RefAudioPath)
	if evalGotRef != evalTargetRef || calls[0].RefText != "目标非激活包专属参考句" {
		t.Fatalf("base TTS used wrong pack reference! want ref=%q text=%q, got ref=%q text=%q", evalTargetRef, "目标非激活包专属参考句", evalGotRef, calls[0].RefText)
	}
}

func TestPetRulesAndMoodSimulatorHTTPEndToEnd(t *testing.T) {
	env := setupPetTransportTestEnv(t, true)

	// 1. Public GET /api/pet/rules starts empty with non-nil rules array.
	initRec := httptest.NewRecorder()
	env.mux.ServeHTTP(initRec, loopbackReq(http.MethodGet, "/api/pet/rules", nil))
	if initRec.Code != http.StatusOK {
		t.Fatalf("GET /api/pet/rules expected 200, got %d: %s", initRec.Code, initRec.Body.String())
	}
	var initResp protocol.PetRuleListResponse
	if err := json.Unmarshal(initRec.Body.Bytes(), &initResp); err != nil {
		t.Fatalf("decode initial rules: %v", err)
	}
	if initResp.Rules == nil || len(initResp.Rules) != 0 || initResp.VersionTag == "" {
		t.Fatalf("unexpected initial rules response: %+v", initResp)
	}

	// 2. Invalid rule payloads return 400 INVALID_PET_RULE.
	invalidPayloads := []string{
		`{"rules":[{"id":"bad_rule","name":"非法时间","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"schedule_time","times":["25:99"]}],"steps":[{"durationMs":1500}]}]}`,
		`{"rules":[{"id":"bad_toy_trig","name":"废弃触发器","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"toy_session_complete"}],"steps":[{"durationMs":1500}]}]}`,
		`{"rules":[{"id":"bad_after_inter","name":"触发后禁持续互动","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"poke"}],"afterSteps":[{"kind":"interactive","interactive":{"mode":"timed_performance","exitConditions":[{"metric":"elapsed_sec","op":"gte","value":10}]}}]}]}`,
		`{"rules":[{"id":"bad_chase_metric","name":"追逐非法指标","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"item_drop","itemId":"toy_kite"}],"steps":[{"kind":"interactive","interactive":{"mode":"cursor_chase","exitConditions":[{"metric":"tap_count","op":"gte","value":5}]}}]}]}`,
		`{"rules":[{"id":"bad_zero_fps","name":"显式零帧率拒绝","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"item_drop","itemId":"toy_kite"}],"steps":[{"kind":"interactive","interactive":{"mode":"cursor_chase","baseFps":0,"exitConditions":[{"metric":"catch_count","op":"gte","value":3}]}}]}]}`,
		`{"rules":[{"id":"bad_frac_tap","name":"小数点击次数拒绝","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"item_drop","itemId":"toy_hula_hoop"}],"steps":[{"kind":"interactive","interactive":{"mode":"tap_accelerate","exitConditions":[{"metric":"tap_count","op":"gte","value":2.5}]}}]}]}`,
		`{"rules":[{"id":"bad_inter_dur","name":"持续步骤禁非零时长","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"item_drop","itemId":"toy_hula_hoop"}],"steps":[{"kind":"interactive","durationMs":1200,"interactive":{"mode":"tap_accelerate","exitConditions":[{"metric":"energy","op":"gte","value":10}]}}]}]}`,
		`{"rules":[{"id":"bad_inter_qa","name":"持续步骤禁快捷按钮","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"item_drop","itemId":"toy_hula_hoop"}],"steps":[{"kind":"interactive","quickAction":{"type":"dismiss","label":"关"},"interactive":{"mode":"tap_accelerate","exitConditions":[{"metric":"energy","op":"gte","value":10}]}}]}]}`,
		`{"rules":[{"id":"bad_trigger_rule_empty","name":"跳转规则缺ruleId拒绝","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"poke"}],"steps":[{"durationMs":1200,"quickAction":{"type":"trigger_rule","label":"去触发"}}]}]}`,
		`{"rules":[{"id":"bad_trigger_rule_slug","name":"跳转规则非法ruleId拒绝","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"poke"}],"steps":[{"durationMs":1200,"quickAction":{"type":"trigger_rule","ruleId":"BAD RULE!","label":"去触发"}}]}]}`,
	}
	for i, badRuleBody := range invalidPayloads {
		badRec := httptest.NewRecorder()
		env.mux.ServeHTTP(badRec, loopbackReq(http.MethodPut, "/api/studio/pet/rules", strings.NewReader(badRuleBody)))
		if badRec.Code != http.StatusBadRequest || !strings.Contains(badRec.Body.String(), `"INVALID_PET_RULE"`) {
			t.Fatalf("case[%d] expected 400 INVALID_PET_RULE, got %d: %s", i, badRec.Code, badRec.Body.String())
		}
	}

	// Removed legacy fields (locomotionRunAnimationId, armSwingSpeed, and the 5 deleted step visual fields)
	// must be rejected by strict JSON decoding on PUT.
	for _, legacyBody := range []string{
		`{"stateVars":[],"rules":[],"locomotionRunAnimationId":"pose_run_side"}`,
		`{"stateVars":[],"rules":[{"id":"legacy_arm_swing","name":"旧挥臂字段拒绝","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"manual_play"}],"steps":[{"kind":"interactive","interactive":{"mode":"timed_performance","exitMode":"any","exitConditions":[{"metric":"elapsed_sec","op":"gte","value":3}],"armSwingSpeed":1.5}}]}]}`,
		`{"stateVars":[],"rules":[{"id":"legacy_expr","name":"旧表情拒绝","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"manual_play"}],"steps":[{"kind":"perform","durationMs":1000,"expression":"happy"}]}]}`,
		`{"stateVars":[],"rules":[{"id":"legacy_motion","name":"旧动作拒绝","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"manual_play"}],"steps":[{"kind":"perform","durationMs":1000,"motionGroup":"TapBody"}]}]}`,
		`{"stateVars":[],"rules":[{"id":"legacy_pose","name":"旧2D演出拒绝","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"manual_play"}],"steps":[{"kind":"perform","durationMs":1000,"poseAnimationId":"pose_wave"}]}]}`,
		`{"stateVars":[],"rules":[{"id":"legacy_props","name":"旧贴纸拒绝","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"manual_play"}],"steps":[{"kind":"perform","durationMs":1000,"propOverlayIds":["prop_star"]}]}]}`,
		`{"stateVars":[],"rules":[{"id":"legacy_stage","name":"旧动效拒绝","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"manual_play"}],"steps":[{"kind":"perform","durationMs":1000,"stageEffect":"bounce"}]}]}`,
	} {
		legacyPutRec := httptest.NewRecorder()
		env.mux.ServeHTTP(legacyPutRec, loopbackReq(http.MethodPut, "/api/studio/pet/rules", strings.NewReader(legacyBody)))
		if legacyPutRec.Code != http.StatusBadRequest {
			t.Fatalf("PUT /api/studio/pet/rules with removed legacy field expected 400, got %d: %s", legacyPutRec.Code, legacyPutRec.Body.String())
		}
	}

	// 3. Valid 4-stage multi-trigger & interactive rule bundle persists (including explicit decayPerSec=0)
	// and is visible via public GET /api/pet/rules.
	validRuleBody := `{
		"stateVars": [
			{"key": "feed_count", "label": "饱腹次数", "type": "number", "defaultValue": 0, "min": 0, "max": 3}
		],
		"rules": [
			{
				"id": "dizzy_orbit_chain",
				"name": "鼠标绕圈转晕三段式",
				"enabled": true,
				"cooldownMs": 8000,
				"weight": 20,
				"triggers": [
					{"type": "cursor_orbit", "minTurns": 3, "windowMs": 4000},
					{"type": "manual_play", "panelLabel": "转晕", "panelIcon": "💫"}
				],
				"conditionMode": "any",
				"conditions": [
					{"varKey": "feed_count", "op": "gte", "value": 0}
				],
				"steps": [
					{"kind": "perform", "durationMs": 2000, "performanceId": "perf_dizzy", "bubbleText": "呜哇转晕啦..."},
					{"kind": "interactive", "performanceId": "pose_hula_hoop", "interactive": {"mode": "tap_accelerate", "exitMode": "all", "exitConditions": [{"metric": "energy", "op": "gte", "value": 12}, {"metric": "tap_count", "op": "gte", "value": 4}], "baseFps": 5, "maxFps": 16, "tapBoost": 2.5, "decayPerSec": 0}}
				],
				"afterEffects": [
					{"type": "reset_var", "varKey": "feed_count"}
				],
				"afterSteps": [
					{"kind": "perform", "durationMs": 1800, "performanceId": "pose_faint", "quickAction": {"type": "open_inventory", "category": "food", "label": "喂颗糖清醒"}}
				]
			},
			{
				"id": "manual_minimal_jump",
				"name": "纯手动跳转测试",
				"enabled": true,
				"cooldownMs": 1000,
				"weight": 10,
				"triggers": [
					{"type": "manual_play"}
				],
				"steps": [
					{"kind": "perform", "durationMs": 1200, "bubbleText": "再来一次？", "quickAction": {"type": "trigger_rule", "ruleId": "dizzy_orbit_chain", "label": "去转晕"}}
				]
			}
		]
	}`
	putRec := httptest.NewRecorder()
	env.mux.ServeHTTP(putRec, loopbackReq(http.MethodPut, "/api/studio/pet/rules", strings.NewReader(validRuleBody)))
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/studio/pet/rules expected 200, got %d: %s", putRec.Code, putRec.Body.String())
	}
	var savedResp protocol.PetRuleListResponse
	if err := json.Unmarshal(putRec.Body.Bytes(), &savedResp); err != nil {
		t.Fatalf("decode saved rules: %v", err)
	}
	if len(savedResp.Rules) != 2 || savedResp.Rules[0].ID != "dizzy_orbit_chain" ||
		len(savedResp.Rules[0].Triggers) != 2 || savedResp.Rules[0].ConditionMode != "any" ||
		len(savedResp.Rules[0].Steps) != 2 || len(savedResp.Rules[0].AfterEffects) != 1 ||
		len(savedResp.Rules[0].AfterSteps) != 1 || len(savedResp.StateVars) != 1 ||
		savedResp.Rules[1].ID != "manual_minimal_jump" ||
		savedResp.Rules[0].Steps[0].PerformanceID != "perf_dizzy" ||
		savedResp.Rules[0].Steps[1].PerformanceID != "pose_hula_hoop" ||
		savedResp.Rules[0].AfterSteps[0].PerformanceID != "pose_faint" ||
		savedResp.Rules[1].Steps[0].QuickAction == nil ||
		savedResp.Rules[1].Steps[0].QuickAction.RuleID != "dizzy_orbit_chain" {
		t.Fatalf("unexpected saved rules: %+v", savedResp)
	}
	if savedResp.Rules[0].Steps[1].Interactive == nil || savedResp.Rules[0].Steps[1].Interactive.DecayPerSec == nil || *savedResp.Rules[0].Steps[1].Interactive.DecayPerSec != 0 {
		t.Fatalf("expected explicit decayPerSec=0 preserved over HTTP, got %+v", savedResp.Rules[0].Steps[1].Interactive)
	}

	pubRec := httptest.NewRecorder()
	env.mux.ServeHTTP(pubRec, loopbackReq(http.MethodGet, "/api/pet/rules", nil))
	if pubRec.Code != http.StatusOK {
		t.Fatalf("GET /api/pet/rules after save expected 200, got %d", pubRec.Code)
	}
	var pubResp protocol.PetRuleListResponse
	if err := json.Unmarshal(pubRec.Body.Bytes(), &pubResp); err != nil {
		t.Fatalf("decode public rules: %v", err)
	}
	if pubResp.VersionTag != savedResp.VersionTag || len(pubResp.Rules) != 2 ||
		pubResp.Rules[0].AfterSteps[0].QuickAction.Type != "open_inventory" ||
		pubResp.Rules[1].Steps[0].QuickAction.Type != "trigger_rule" ||
		pubResp.Rules[1].Steps[0].QuickAction.RuleID != "dizzy_orbit_chain" ||
		pubResp.Rules[0].Steps[1].Interactive.DecayPerSec == nil || *pubResp.Rules[0].Steps[1].Interactive.DecayPerSec != 0 {
		t.Fatalf("public rules mismatch after save: %+v", pubResp)
	}

	// 3b. POST /api/studio/pet/rules/reset restores default-rules.json when present.
	seedRulesJSON := `{"stateVars":[{"key":"feed_count","label":"饱腹次数","type":"number","defaultValue":0}],"rules":[{"id":"seed_poke","name":"默认戳一戳","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"poke"}],"steps":[{"durationMs":1200,"bubbleText":"嘿！"}]}]}`
	if err := os.MkdirAll(filepath.Join(env.root, "pet-assets"), 0o755); err != nil {
		t.Fatalf("mkdir pet-assets: %v", err)
	}
	if err := os.WriteFile(filepath.Join(env.root, "pet-assets", "default-rules.json"), []byte(seedRulesJSON), 0o644); err != nil {
		t.Fatalf("write seed default-rules.json: %v", err)
	}
	resetRec := httptest.NewRecorder()
	env.mux.ServeHTTP(resetRec, loopbackReq(http.MethodPost, "/api/studio/pet/rules/reset", nil))
	if resetRec.Code != http.StatusOK {
		t.Fatalf("POST /api/studio/pet/rules/reset expected 200, got %d: %s", resetRec.Code, resetRec.Body.String())
	}
	var resetResp protocol.PetRuleListResponse
	if err := json.Unmarshal(resetRec.Body.Bytes(), &resetResp); err != nil {
		t.Fatalf("decode reset rules: %v", err)
	}
	if len(resetResp.Rules) != 1 || resetResp.Rules[0].ID != "seed_poke" {
		t.Fatalf("expected reset rules to restore seed_poke, got %+v", resetResp)
	}

	// 4. CompanionFeatures sessionRolloverMode validation and persistence over HTTP.
	badFeatRec := httptest.NewRecorder()
	env.mux.ServeHTTP(badFeatRec, loopbackReq(http.MethodPut, "/api/companion/features", strings.NewReader(`{"sessionRolloverMode":"hourly"}`)))
	if badFeatRec.Code != http.StatusBadRequest || !strings.Contains(badFeatRec.Body.String(), `"INVALID_ARGUMENT"`) {
		t.Fatalf("expected 400 INVALID_ARGUMENT for invalid sessionRolloverMode, got %d: %s", badFeatRec.Code, badFeatRec.Body.String())
	}
	okFeatRec := httptest.NewRecorder()
	env.mux.ServeHTTP(okFeatRec, loopbackReq(http.MethodPut, "/api/companion/features", strings.NewReader(`{"sessionRolloverMode":"on_launch"}`)))
	if okFeatRec.Code != http.StatusOK {
		t.Fatalf("expected 200 updating sessionRolloverMode, got %d: %s", okFeatRec.Code, okFeatRec.Body.String())
	}
	var featResp protocol.CompanionFeatures
	if err := json.Unmarshal(okFeatRec.Body.Bytes(), &featResp); err != nil || featResp.SessionRolloverMode != protocol.SessionRolloverOnLaunch {
		t.Fatalf("unexpected companion features response: %+v err=%v", featResp, err)
	}

	// 5. Retired DSH mood routes must return 404 even when Studio is enabled.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/dsh/mood"},
		{http.MethodPost, "/api/studio/dsh/mood/simulate"},
	} {
		rec := httptest.NewRecorder()
		env.mux.ServeHTTP(rec, loopbackReq(tc.method, tc.path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected retired route %s %s to return 404, got %d", tc.method, tc.path, rec.Code)
		}
	}
}

func TestTransportPerCharacterIsolationAndBundleEndpoints(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "data", "app.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	l2dDir := filepath.Join(root, "live2d")
	packsDir := filepath.Join(root, "packs")
	paDir := filepath.Join(root, "pet-assets")

	// Seed two Live2D models: default muxiaokui and custom local-beta.
	pngBytes := makeTransportTestPNG(t, 16, 16)
	for _, m := range []struct{ id, name string }{{"muxiaokui", "沐小葵"}, {"local-beta", "测试角色B"}} {
		dir := filepath.Join(l2dDir, m.id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "m.model3.json"), []byte(`{"Version":3,"FileReferences":{"Moc":"m.moc3","Textures":["t.png"]}}`), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "m.moc3"), []byte("MOC3stub"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "t.png"), pngBytes, 0o644)
		_ = os.WriteFile(filepath.Join(dir, "live2d-meta.json"), []byte(`{"id":"`+m.id+`","name":"`+m.name+`","entryFile":"m.model3.json"}`), 0o644)
	}
	packDir := filepath.Join(packsDir, "local-vp")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(packDir, "manifest.json"), []byte(`{"id":"local-vp","name":"测试音色","version":"0.1.0","voice":{"refAudio":"ref.wav","refText":"你好"}}`), 0o644)
	_ = os.WriteFile(filepath.Join(packDir, "ref.wav"), makeTransportTestWAV(16000, 16000), 0o644)

	l2dMgr := live2d.NewManager(l2dDir, st)
	if _, err := l2dMgr.SetActiveModel(ctx, "muxiaokui"); err != nil {
		t.Fatalf("SetActiveModel(muxiaokui): %v", err)
	}
	paMgr := petassets.NewManager(paDir)
	paMgr.SetSettingsStore(st)
	pkLoader := pack.NewLoader(packsDir, st)
	mgMgr := minigame.NewManager(filepath.Join(root, "minigames"), st)
	bundleSvc := bundle.NewService(l2dMgr, paMgr, pkLoader, mgMgr, nil, nil, st, logger)

	mux := NewMux(RouterConfig{
		Logger:       logger,
		EnableStudio: true,
		Live2D:       l2dMgr,
		PetAssets:    paMgr,
		Packs:        pkLoader,
		Bundle:       bundleSvc,
	})

	// 1. Save a rule strictly for local-beta via ?modelId=local-beta and verify default muxiaokui stays empty.
	betaRuleBody := `{"stateVars":[],"rules":[{"id":"beta_only","name":"B专属规则","enabled":true,"cooldownMs":1000,"weight":10,"triggers":[{"type":"poke"}],"steps":[{"durationMs":1000,"bubbleText":"我是B"}]}]}`
	putRec := httptest.NewRecorder()
	mux.ServeHTTP(putRec, loopbackReq(http.MethodPut, "/api/studio/pet/rules?modelId=local-beta", strings.NewReader(betaRuleBody)))
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT beta rules failed: %d %s", putRec.Code, putRec.Body.String())
	}

	getDefault := httptest.NewRecorder()
	mux.ServeHTTP(getDefault, loopbackReq(http.MethodGet, "/api/pet/rules", nil))
	var defaultRules protocol.PetRuleListResponse
	if err := json.Unmarshal(getDefault.Body.Bytes(), &defaultRules); err != nil || len(defaultRules.Rules) != 0 {
		t.Fatalf("expected active default muxiaokui rules empty, got err=%v rules=%+v", err, defaultRules.Rules)
	}

	getBeta := httptest.NewRecorder()
	mux.ServeHTTP(getBeta, loopbackReq(http.MethodGet, "/api/pet/rules?modelId=local-beta", nil))
	var betaRules protocol.PetRuleListResponse
	if err := json.Unmarshal(getBeta.Body.Bytes(), &betaRules); err != nil || len(betaRules.Rules) != 1 || betaRules.Rules[0].ID != "beta_only" {
		t.Fatalf("expected local-beta rule beta_only, got err=%v rules=%+v", err, betaRules.Rules)
	}

	// Switching active Live2D to local-beta makes public /api/pet/rules (no query param) serve beta's isolated rules.
	if _, err := l2dMgr.SetActiveModel(ctx, "local-beta"); err != nil {
		t.Fatalf("SetActiveModel: %v", err)
	}
	getActiveAfterSwitch := httptest.NewRecorder()
	mux.ServeHTTP(getActiveAfterSwitch, loopbackReq(http.MethodGet, "/api/pet/rules", nil))
	var activeRules protocol.PetRuleListResponse
	if err := json.Unmarshal(getActiveAfterSwitch.Body.Bytes(), &activeRules); err != nil || len(activeRules.Rules) != 1 || activeRules.Rules[0].ID != "beta_only" {
		t.Fatalf("expected public /api/pet/rules to follow active model local-beta, got err=%v rules=%+v", err, activeRules.Rules)
	}

	// 2. GET /api/studio/dsh/personas returns valid JSON even when ChatService is nil.
	persRec := httptest.NewRecorder()
	mux.ServeHTTP(persRec, loopbackReq(http.MethodGet, "/api/studio/dsh/personas", nil))
	if persRec.Code != http.StatusOK {
		t.Fatalf("GET /api/studio/dsh/personas expected 200, got %d", persRec.Code)
	}

	// 3. POST /api/studio/bundle/export -> POST /api/studio/bundle/import HTTP round-trip.
	expRec := httptest.NewRecorder()
	mux.ServeHTTP(expRec, loopbackReq(http.MethodPost, "/api/studio/bundle/export", strings.NewReader(`{"live2dModelId":"local-beta","voicePackId":"local-vp","archiveName":"beta-share"}`)))
	if expRec.Code != http.StatusOK || expRec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("bundle export expected 200 zip, got %d ct=%q body=%s", expRec.Code, expRec.Header().Get("Content-Type"), expRec.Body.String())
	}

	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, err := mw.CreateFormFile("file", "beta-share.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(expRec.Body.Bytes()); err != nil {
		t.Fatal(err)
	}
	_ = mw.Close()

	impReq := loopbackReq(http.MethodPost, "/api/studio/bundle/import", &mpBuf)
	impReq.Header.Set("Content-Type", mw.FormDataContentType())
	impRec := httptest.NewRecorder()
	mux.ServeHTTP(impRec, impReq)
	if impRec.Code != http.StatusCreated {
		t.Fatalf("bundle import expected 201, got %d: %s", impRec.Code, impRec.Body.String())
	}
	var impResp protocol.BundleImportResult
	if err := json.Unmarshal(impRec.Body.Bytes(), &impResp); err != nil {
		t.Fatalf("decode import result: %v", err)
	}
	if impResp.DetectedFormat != "bundle" || impResp.Live2D == nil || impResp.VoicePack == nil {
		t.Fatalf("unexpected HTTP bundle import response: %+v", impResp)
	}

	// 4. Empty export selection must return 400 with clean Chinese error (no internal English sentinel prefix).
	emptyExp := httptest.NewRecorder()
	mux.ServeHTTP(emptyExp, loopbackReq(http.MethodPost, "/api/studio/bundle/export", strings.NewReader(`{}`)))
	if emptyExp.Code != http.StatusBadRequest || strings.Contains(emptyExp.Body.String(), "at least one asset module") {
		t.Fatalf("expected 400 clean Chinese error for empty export selection, got %d: %s", emptyExp.Code, emptyExp.Body.String())
	}

	// 5. Corrupted live2d/minigame-bindings.json in uploaded bundle must return HTTP 400 INVALID_BUNDLE (never 500).
	var badZipBuf bytes.Buffer
	bzw := zip.NewWriter(&badZipBuf)
	bw, _ := bzw.Create("live2d/minigame-bindings.json")
	_, _ = bw.Write([]byte(`{"BAD_GAME":{"globalThrottleMs":4000,"bindings":[]}}`))
	_ = bzw.Close()

	var badMP bytes.Buffer
	bmw := multipart.NewWriter(&badMP)
	bfw, err := bmw.CreateFormFile("file", "bad-bindings.zip")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = bfw.Write(badZipBuf.Bytes())
	_ = bmw.Close()

	badImpReq := loopbackReq(http.MethodPost, "/api/studio/bundle/import", &badMP)
	badImpReq.Header.Set("Content-Type", bmw.FormDataContentType())
	badImpRec := httptest.NewRecorder()
	mux.ServeHTTP(badImpRec, badImpReq)
	if badImpRec.Code != http.StatusBadRequest || !strings.Contains(badImpRec.Body.String(), "INVALID_BUNDLE") {
		t.Fatalf("expected 400 INVALID_BUNDLE for malformed live2d/minigame-bindings.json, got %d: %s", badImpRec.Code, badImpRec.Body.String())
	}
}

func TestStudioItemCategoriesEndpointAndReleaseStrip(t *testing.T) {
	// Release mode must strip PUT /api/studio/pet/item-categories (404).
	relEnv := setupPetTransportTestEnv(t, false)
	relRec := httptest.NewRecorder()
	relEnv.mux.ServeHTTP(relRec, loopbackReq(http.MethodPut, "/api/studio/pet/item-categories", strings.NewReader(`{"categories":[]}`)))
	if relRec.Code != http.StatusNotFound {
		t.Fatalf("release mode expected 404 for /api/studio/pet/item-categories, got %d", relRec.Code)
	}

	// Studio mode supports saving and reading dynamic custom categories.
	env := setupPetTransportTestEnv(t, true)
	putBody := `{"categories":[{"id":"headwear","label":"头饰","icon":"🎀","builtin":true},{"id":"food","label":"食物","icon":"🍙","builtin":true},{"id":"toy","label":"玩具","icon":"🪁","builtin":true},{"id":"weapon","label":"兵器","icon":"⚔️"}]}`
	putRec := httptest.NewRecorder()
	env.mux.ServeHTTP(putRec, loopbackReq(http.MethodPut, "/api/studio/pet/item-categories", strings.NewReader(putBody)))
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/studio/pet/item-categories expected 200, got %d: %s", putRec.Code, putRec.Body.String())
	}

	getRec := httptest.NewRecorder()
	env.mux.ServeHTTP(getRec, loopbackReq(http.MethodGet, "/api/pet/items", nil))
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/pet/items expected 200, got %d", getRec.Code)
	}
	var resp protocol.PetItemListResponse
	if err := json.Unmarshal(getRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode items response: %v", err)
	}
	if len(resp.Categories) != 4 || resp.Categories[3].ID != "weapon" {
		t.Fatalf("expected 4 categories ending with weapon, got %+v", resp.Categories)
	}

	// Invalid category slug must return 400.
	badRec := httptest.NewRecorder()
	env.mux.ServeHTTP(badRec, loopbackReq(http.MethodPut, "/api/studio/pet/item-categories", strings.NewReader(`{"categories":[{"id":"BAD SLUG!","label":"坏分类"}]}`)))
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid category slug, got %d: %s", badRec.Code, badRec.Body.String())
	}
}

func TestStudioLive2DPerformanceAndPoseMirrorEndpoints(t *testing.T) {
	env := setupPetTransportTestEnv(t, true)

	// 1. POST application/json creates 0-frame live2d_performance (201).
	createBody := `{"id":"perf_dance","name":"循环跳舞","kind":"live2d_performance","live2d":{"expression":"happy","motionGroup":"Dance","motionLoop":true},"stageEffect":"bounce","propOverlayIds":["prop_star"]}`
	req := loopbackReq(http.MethodPost, "/api/studio/pet/animations", strings.NewReader(createBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	env.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST live2d_performance expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created protocol.PetAnimationView
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created live2d_performance: %v", err)
	}
	if created.Kind != "live2d_performance" || created.FrameCount != 0 || created.Live2D == nil || !created.Live2D.MotionLoop || created.StageEffect != "bounce" {
		t.Fatalf("unexpected created live2d_performance: %+v", created)
	}

	// 2. POST application/json empty shell returns 400.
	emptyReq := loopbackReq(http.MethodPost, "/api/studio/pet/animations", strings.NewReader(`{"name":"空壳","kind":"live2d_performance"}`))
	emptyReq.Header.Set("Content-Type", "application/json")
	emptyRec := httptest.NewRecorder()
	env.mux.ServeHTTP(emptyRec, emptyReq)
	if emptyRec.Code != http.StatusBadRequest {
		t.Fatalf("POST empty live2d_performance expected 400, got %d: %s", emptyRec.Code, emptyRec.Body.String())
	}

	// 3. PUT updates live2d/stageEffect/propOverlayIds; rejects cross-kind switch.
	updReq := loopbackReq(http.MethodPut, "/api/studio/pet/animations/perf_dance", strings.NewReader(`{"live2d":{"expression":"shy","motionGroup":"Wave","motionLoop":false},"stageEffect":"shake","propOverlayIds":[]}`))
	updRec := httptest.NewRecorder()
	env.mux.ServeHTTP(updRec, updReq)
	if updRec.Code != http.StatusOK {
		t.Fatalf("PUT live2d_performance expected 200, got %d: %s", updRec.Code, updRec.Body.String())
	}
	var updated protocol.PetAnimationView
	if err := json.Unmarshal(updRec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated live2d_performance: %v", err)
	}
	if updated.StageEffect != "shake" || len(updated.PropOverlayIDs) != 0 || updated.Live2D == nil || updated.Live2D.Expression != "shy" || updated.Live2D.MotionLoop {
		t.Fatalf("unexpected updated live2d_performance: %+v", updated)
	}

	badKindReq := loopbackReq(http.MethodPut, "/api/studio/pet/animations/perf_dance", strings.NewReader(`{"kind":"pose_override"}`))
	badKindRec := httptest.NewRecorder()
	env.mux.ServeHTTP(badKindRec, badKindReq)
	if badKindRec.Code != http.StatusBadRequest {
		t.Fatalf("PUT cross-kind expected 400, got %d: %s", badKindRec.Code, badKindRec.Body.String())
	}

	// 4. PUT .../frames on live2d_performance returns 400.
	var frameBuf bytes.Buffer
	fmw := multipart.NewWriter(&frameBuf)
	fw, err := fmw.CreateFormFile("files", "f.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(makeTransportTestPNG(t, 16, 16))
	_ = fmw.Close()
	repReq := loopbackReq(http.MethodPut, "/api/studio/pet/animations/perf_dance/frames", &frameBuf)
	repReq.Header.Set("Content-Type", fmw.FormDataContentType())
	repRec := httptest.NewRecorder()
	env.mux.ServeHTTP(repRec, repReq)
	if repRec.Code != http.StatusBadRequest {
		t.Fatalf("PUT frames on live2d_performance expected 400, got %d: %s", repRec.Code, repRec.Body.String())
	}

	// 5. POST multipart/form-data pose_override with mirrorOnMove=false & stageEffect=bounce.
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	_ = mw.WriteField("id", "pose_fixed")
	_ = mw.WriteField("name", "不镜像跑步")
	_ = mw.WriteField("kind", "pose_override")
	_ = mw.WriteField("mirrorOnMove", "false")
	_ = mw.WriteField("stageEffect", "bounce")
	pfw, err := mw.CreateFormFile("files", "run.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = pfw.Write(makeTransportTestPNG(t, 16, 16))
	_ = mw.Close()
	poseReq := loopbackReq(http.MethodPost, "/api/studio/pet/animations", &mpBuf)
	poseReq.Header.Set("Content-Type", mw.FormDataContentType())
	poseRec := httptest.NewRecorder()
	env.mux.ServeHTTP(poseRec, poseReq)
	if poseRec.Code != http.StatusCreated {
		t.Fatalf("POST multipart pose_override expected 201, got %d: %s", poseRec.Code, poseRec.Body.String())
	}
	var poseView protocol.PetAnimationView
	if err := json.Unmarshal(poseRec.Body.Bytes(), &poseView); err != nil {
		t.Fatalf("decode pose_override: %v", err)
	}
	if poseView.MirrorOnMove == nil || *poseView.MirrorOnMove || poseView.StageEffect != "bounce" {
		t.Fatalf("expected mirrorOnMove=false and stageEffect=bounce, got %+v", poseView)
	}
}
