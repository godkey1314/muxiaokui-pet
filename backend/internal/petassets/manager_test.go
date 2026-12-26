package petassets

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 7), G: uint8(y * 11), B: 220, A: 200})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func makeTestGIF(t *testing.T, w, h int) []byte {
	t.Helper()
	pal := color.Palette{color.Transparent, color.RGBA{R: 255, G: 128, B: 64, A: 255}}
	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	img.SetColorIndex(0, 0, 1)
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatalf("encode gif: %v", err)
	}
	return buf.Bytes()
}

// makeTestWebPVP8X constructs a valid RIFF/WEBP VP8X payload (chunkSize=10) followed by a VP8L chunk.
func makeTestWebPVP8X(w, h int) []byte {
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

func TestEmptyRootReturnsEmptyArraysNotNull(t *testing.T) {
	ctx := context.Background()
	missingRoot := filepath.Join(t.TempDir(), "does-not-exist-yet")
	mgr := NewManager(missingRoot)

	itemResp, err := mgr.ListItems(ctx)
	if err != nil {
		t.Fatalf("ListItems on missing dir failed: %v", err)
	}
	if itemResp.Items == nil || len(itemResp.Items) != 0 {
		t.Fatalf("expected non-nil empty items slice, got %#v", itemResp.Items)
	}
	rawItems, _ := json.Marshal(itemResp)
	if !bytes.Contains(rawItems, []byte(`"items":[]`)) {
		t.Fatalf("expected JSON items:[], got %s", string(rawItems))
	}

	animResp, err := mgr.ListAnimations(ctx)
	if err != nil {
		t.Fatalf("ListAnimations on missing dir failed: %v", err)
	}
	if animResp.Items == nil || len(animResp.Items) != 0 {
		t.Fatalf("expected non-nil empty animations slice, got %#v", animResp.Items)
	}
	rawAnim, _ := json.Marshal(animResp)
	if !bytes.Contains(rawAnim, []byte(`"items":[]`)) {
		t.Fatalf("expected JSON items:[], got %s", string(rawAnim))
	}
}

func TestItemCRUDReplaceFramesAndBuiltinProtection(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	pngBytes := makeTestPNG(t, 128, 96)
	pngBytes2 := makeTestPNG(t, 64, 64)

	// Pre-seed built-in item and built-in animation directly on disk before constructing Manager.
	builtinItemID := "builtin_ribbon"
	builtinAnimID := "builtin_pose"
	if err := os.MkdirAll(filepath.Join(root, itemsDirName, builtinItemID), 0o755); err != nil {
		t.Fatalf("mkdir builtin item: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, itemsDirName, builtinItemID, "frame_001.png"), pngBytes, 0o644); err != nil {
		t.Fatalf("write builtin item png: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, animationsDirName, builtinAnimID), 0o755); err != nil {
		t.Fatalf("mkdir builtin animation: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, animationsDirName, builtinAnimID, "001.png"), pngBytes, 0o644); err != nil {
		t.Fatalf("write builtin animation frame: %v", err)
	}
	seedCatalog := fmt.Sprintf(`{
  "version": 2,
  "items": [
    {
      "id": %q,
      "name": "内置丝带",
      "builtin": true,
      "enabled": true,
      "category": "headwear",
      "draggable": true,
      "preferredZone": "head",
      "inventoryOrder": 10,
      "equippable": {"slot": "head", "anchor": {"offsetX": 0, "offsetY": -0.35, "scale": 0.65, "rotation": 0}},
      "fps": 1,
      "frames": [
        {"filename": "frame_001.png", "mimeType": "image/png", "width": 128, "height": 96, "sizeBytes": %d}
      ],
      "versionTag": "builtin-v1"
    }
  ],
  "animations": [
    {
      "id": %q,
      "name": "内置动作",
      "builtin": true,
      "kind": "pose_override",
      "fps": 8,
      "loop": true,
      "fadeMs": 220,
      "placement": {"offsetX": 0, "offsetY": 0, "scale": 1, "rotation": 0, "motionStyle": "none"},
      "frames": [
        {"filename": "001.png", "mimeType": "image/png", "width": 128, "height": 96, "sizeBytes": %d}
      ],
      "versionTag": "anim-v1"
    }
  ]
}`, builtinItemID, len(pngBytes), builtinAnimID, len(pngBytes))
	if err := os.WriteFile(filepath.Join(root, catalogFileName), []byte(seedCatalog), 0o644); err != nil {
		t.Fatalf("write seed catalog: %v", err)
	}

	mgr := NewManager(root)

	created, err := mgr.CreateItem(ctx, CreateItemInput{
		Name:        "圣诞绒帽",
		Description: "节日头饰测试",
		Category:    "headwear",
		Frames: []UploadedFrame{
			{OrigFilename: "santa_hat.png", Data: pngBytes},
		},
	})
	if err != nil {
		t.Fatalf("CreateItem failed: %v", err)
	}
	if created.ID == "" || created.Category != "headwear" || created.PreferredZone != "head" || !created.Draggable || !created.Enabled {
		t.Fatalf("unexpected created item defaults: %+v", created)
	}
	if created.Equippable == nil || created.Equippable.Slot != "head" || created.Equippable.Anchor != DefaultItemAnchor() {
		t.Fatalf("expected default headwear equippable, got %+v", created.Equippable)
	}
	if created.FrameCount != 1 || created.Frames[0].Width != 128 || created.Frames[0].Height != 96 {
		t.Fatalf("unexpected created item frames: %+v", created.Frames)
	}
	expectedURL := fmt.Sprintf("/api/pet/items/%s/%s/001.png", created.ID, created.VersionTag)
	if created.Frames[0].URL != expectedURL {
		t.Fatalf("expected frame url %q, got %q", expectedURL, created.Frames[0].URL)
	}

	resolved, err := mgr.ResolveItemFrame(created.ID, "001.png")
	if err != nil {
		t.Fatalf("ResolveItemFrame failed: %v", err)
	}
	if resolved.VersionTag != created.VersionTag {
		t.Fatalf("expected resolved VersionTag %q, got %q", created.VersionTag, resolved.VersionTag)
	}
	diskBytes, err := os.ReadFile(resolved.Path)
	if err != nil || !bytes.Equal(diskBytes, pngBytes) {
		t.Fatalf("resolved item file content mismatch")
	}

	// Update metadata and equippable anchor.
	newName := "春节醒狮帽"
	newOrder := 5
	updated, err := mgr.UpdateItem(ctx, created.ID, protocol.UpdatePetItemRequest{
		Name:           &newName,
		InventoryOrder: &newOrder,
		Equippable: &protocol.PetItemEquippable{
			Slot:   "head",
			Anchor: protocol.PetItemAnchor{OffsetX: 0.125, OffsetY: -0.45, Scale: 0.85, Rotation: -12.5},
		},
	})
	if err != nil {
		t.Fatalf("UpdateItem failed: %v", err)
	}
	if updated.Name != newName || updated.InventoryOrder != 5 || updated.Equippable == nil || updated.Equippable.Anchor.Scale != 0.85 {
		t.Fatalf("unexpected updated item: %+v", updated)
	}

	// Replace item frames atomically and verify VersionTag changes & new bytes served.
	prevTag := updated.VersionTag
	replaced, err := mgr.ReplaceItemFrames(ctx, created.ID, []UploadedFrame{
		{OrigFilename: "new_hat.png", Data: pngBytes2},
	})
	if err != nil {
		t.Fatalf("ReplaceItemFrames failed: %v", err)
	}
	if replaced.VersionTag == prevTag || replaced.Frames[0].Width != 64 || replaced.Frames[0].Height != 64 {
		t.Fatalf("expected new versionTag and 64x64 frame after replace, got %+v", replaced)
	}
	resAfter, err := mgr.ResolveItemFrame(created.ID, replaced.Frames[0].Filename)
	if err != nil {
		t.Fatalf("ResolveItemFrame after replace: %v", err)
	}
	if gotBytes, _ := os.ReadFile(resAfter.Path); !bytes.Equal(gotBytes, pngBytes2) {
		t.Fatalf("replaced frame bytes mismatch on disk")
	}

	// ClearEquippable clears equippable cleanly.
	clearEq := true
	catToy := "toy"
	zoneBody := "body"
	cleared, err := mgr.UpdateItem(ctx, created.ID, protocol.UpdatePetItemRequest{
		Category:        &catToy,
		PreferredZone:   &zoneBody,
		ClearEquippable: &clearEq,
	})
	if err != nil {
		t.Fatalf("UpdateItem clearEquippable failed: %v", err)
	}
	if cleared.Equippable != nil || cleared.Category != "toy" || cleared.PreferredZone != "body" {
		t.Fatalf("expected cleared equippable toy, got %+v", cleared)
	}

	// Out-of-range anchor & invalid category/zone/slot must be rejected.
	badAnchors := []protocol.PetItemAnchor{
		{OffsetX: 1.5, OffsetY: 0, Scale: 1, Rotation: 0},
		{OffsetX: 0, OffsetY: -1.2, Scale: 1, Rotation: 0},
		{OffsetX: 0, OffsetY: 0, Scale: 0.05, Rotation: 0},
		{OffsetX: 0, OffsetY: 0, Scale: 3.5, Rotation: 0},
		{OffsetX: 0, OffsetY: 0, Scale: 1, Rotation: 181},
		{OffsetX: math.NaN(), OffsetY: 0, Scale: 1, Rotation: 0},
	}
	for _, ba := range badAnchors {
		eq := protocol.PetItemEquippable{Slot: "head", Anchor: ba}
		if _, err := mgr.UpdateItem(ctx, created.ID, protocol.UpdatePetItemRequest{Equippable: &eq}); !errors.Is(err, ErrInvalidParam) {
			t.Fatalf("expected ErrInvalidParam for anchor %+v, got %v", ba, err)
		}
	}
	badCat := "snack"
	if _, err := mgr.UpdateItem(ctx, created.ID, protocol.UpdatePetItemRequest{Category: &badCat}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for invalid category, got %v", err)
	}
	badZone := "foot"
	if _, err := mgr.UpdateItem(ctx, created.ID, protocol.UpdatePetItemRequest{PreferredZone: &badZone}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for invalid zone, got %v", err)
	}
	for _, validSlot := range []string{"head", "face", "back", "left_hand", "right_hand"} {
		eq := protocol.PetItemEquippable{Slot: validSlot, Anchor: DefaultItemAnchor()}
		got, err := mgr.UpdateItem(ctx, created.ID, protocol.UpdatePetItemRequest{Equippable: &eq})
		if err != nil {
			t.Fatalf("expected valid slot %q to succeed, got %v", validSlot, err)
		}
		if got.Equippable == nil || got.Equippable.Slot != validSlot {
			t.Fatalf("expected persisted slot %q, got %+v", validSlot, got.Equippable)
		}
	}
	for _, invalidSlot := range []string{"wing", "hand"} {
		badSlot := protocol.PetItemEquippable{Slot: invalidSlot, Anchor: DefaultItemAnchor()}
		if _, err := mgr.UpdateItem(ctx, created.ID, protocol.UpdatePetItemRequest{Equippable: &badSlot}); !errors.Is(err, ErrInvalidParam) {
			t.Fatalf("expected ErrInvalidParam for invalid slot %q, got %v", invalidSlot, err)
		}
	}

	// Previously-marked builtin items and animations are editable and deletable uniformly (no read-only lockout).
	if _, err := mgr.UpdateItem(ctx, builtinItemID, protocol.UpdatePetItemRequest{
		Equippable: &protocol.PetItemEquippable{
			Slot:   "head",
			Anchor: protocol.PetItemAnchor{OffsetX: 0.1, OffsetY: -0.2, Scale: 0.9, Rotation: 5},
		},
	}); err != nil {
		t.Fatalf("expected item update to succeed, got %v", err)
	}
	if _, err := mgr.ReplaceItemFrames(ctx, builtinItemID, []UploadedFrame{{OrigFilename: "alt.png", Data: pngBytes2}}); err != nil {
		t.Fatalf("expected item frame replacement to succeed, got %v", err)
	}
	if _, err := mgr.DeleteItem(ctx, builtinItemID); err != nil {
		t.Fatalf("expected DeleteItem on legacy builtin item to succeed uniformly, got %v", err)
	}

	tunedFPS := 12.0
	if _, err := mgr.UpdateAnimation(ctx, builtinAnimID, protocol.UpdatePetAnimationRequest{FPS: &tunedFPS}); err != nil {
		t.Fatalf("expected animation update to succeed, got %v", err)
	}
	if _, err := mgr.ReplaceAnimationFrames(ctx, builtinAnimID, []UploadedFrame{{OrigFilename: "alt.png", Data: pngBytes2}}); err != nil {
		t.Fatalf("expected animation frame replacement to succeed, got %v", err)
	}
	if _, err := mgr.DeleteAnimation(ctx, builtinAnimID); err != nil {
		t.Fatalf("expected DeleteAnimation on legacy builtin animation to succeed uniformly, got %v", err)
	}

	// Custom item can be deleted cleanly and catalog cache invalidates immediately.
	delResp, err := mgr.DeleteItem(ctx, created.ID)
	if err != nil {
		t.Fatalf("DeleteItem failed: %v", err)
	}
	if delResp.Status != "deleted" || delResp.ID != created.ID {
		t.Fatalf("unexpected delete response: %+v", delResp)
	}
	if _, err := mgr.ResolveItemFrame(created.ID, "001.png"); !errors.Is(err, ErrAssetNotFound) {
		t.Fatalf("expected ErrAssetNotFound after delete, got %v", err)
	}
}

func TestAnimationMultiFrameOrderingMagicAndSecurity(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	mgr := NewManager(root)

	f1 := makeTestPNG(t, 64, 64)
	f2 := makeTestWebPVP8X(80, 60)
	f3 := makeTestGIF(t, 48, 48)
	fps := 12.0
	loop := false
	fadeMS := 300

	created, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
		ID:          "pose_cry_loop",
		Name:        "委屈大哭",
		Description: "三帧混合格式测试",
		Kind:        "pose_override",
		FPS:         &fps,
		Loop:        &loop,
		FadeMS:      &fadeMS,
		Placement: &protocol.PetAnimationPlacement{
			OffsetX:     0.05,
			OffsetY:     -0.1,
			Scale:       1.1,
			Rotation:    0,
			MotionStyle: "float",
		},
		Frames: []UploadedFrame{
			{OrigFilename: "frame_a.png", Data: f1},
			{OrigFilename: "frame_b.webp", Data: f2},
			{OrigFilename: "frame_c.gif", Data: f3},
		},
	})
	if err != nil {
		t.Fatalf("CreateAnimation failed: %v", err)
	}
	if created.FrameCount != 3 || len(created.Frames) != 3 {
		t.Fatalf("expected 3 frames, got %+v", created)
	}
	wantFiles := []struct {
		name string
		mime string
		w, h int
	}{
		{"001.png", "image/png", 64, 64},
		{"002.webp", "image/webp", 80, 60},
		{"003.gif", "image/gif", 48, 48},
	}
	for i, want := range wantFiles {
		got := created.Frames[i]
		if got.Filename != want.name || got.MimeType != want.mime || got.Width != want.w || got.Height != want.h {
			t.Fatalf("frame %d mismatch: want %+v, got %+v", i, want, got)
		}
		wantURL := fmt.Sprintf("/api/pet/animations/%s/%s/%s", created.ID, created.VersionTag, want.name)
		if got.URL != wantURL {
			t.Fatalf("frame %d url mismatch: want %q, got %q", i, wantURL, got.URL)
		}
		res, err := mgr.ResolveAnimationFrame(created.ID, want.name)
		if err != nil {
			t.Fatalf("ResolveAnimationFrame(%s) failed: %v", want.name, err)
		}
		if res.MimeType != want.mime || res.VersionTag != created.VersionTag {
			t.Fatalf("resolved frame mismatch: want mime=%q vTag=%q, got %+v", want.mime, created.VersionTag, res)
		}
	}

	// Retired "snack" kind must be rejected on both create and update; prop_overlay succeeds.
	retiredKind := "snack"
	if _, err := mgr.UpdateAnimation(ctx, created.ID, protocol.UpdatePetAnimationRequest{
		Kind: &retiredKind,
	}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for retired snack animation kind, got %v", err)
	}
	newKind := "prop_overlay"
	newFPS := 6.0
	updated, err := mgr.UpdateAnimation(ctx, created.ID, protocol.UpdatePetAnimationRequest{
		Kind: &newKind,
		FPS:  &newFPS,
	})
	if err != nil {
		t.Fatalf("UpdateAnimation failed: %v", err)
	}
	if updated.Kind != "prop_overlay" || updated.FPS != 6.0 {
		t.Fatalf("unexpected updated animation: %+v", updated)
	}

	// Forged magic bytes and header-only VP8X without image chunk must be rejected.
	if _, err := mgr.CreateItem(ctx, CreateItemInput{
		Name:     "假PNG",
		Category: "food",
		Frames:   []UploadedFrame{{OrigFilename: "fake.png", Data: []byte("not a real png file at all")}},
	}); !errors.Is(err, ErrInvalidAsset) {
		t.Fatalf("expected ErrInvalidAsset for forged png item, got %v", err)
	}
	if _, err := mgr.CreateItem(ctx, CreateItemInput{
		Name:     "GIF冒充PNG",
		Category: "headwear",
		Frames:   []UploadedFrame{{OrigFilename: "fake.png", Data: f3}},
	}); !errors.Is(err, ErrInvalidAsset) {
		t.Fatalf("expected ErrInvalidAsset for gif masquerading as png item, got %v", err)
	}
	headerOnlyVP8X := make([]byte, 30)
	copy(headerOnlyVP8X[0:4], "RIFF")
	binary.LittleEndian.PutUint32(headerOnlyVP8X[4:8], 22)
	copy(headerOnlyVP8X[8:12], "WEBP")
	copy(headerOnlyVP8X[12:16], "VP8X")
	binary.LittleEndian.PutUint32(headerOnlyVP8X[16:20], 10)
	if _, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
		Name: "空壳VP8X",
		Frames: []UploadedFrame{
			{OrigFilename: "empty.webp", Data: headerOnlyVP8X},
		},
	}); !errors.Is(err, ErrInvalidAsset) {
		t.Fatalf("expected ErrInvalidAsset for header-only VP8X without image chunk, got %v", err)
	}
	if _, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
		Name: "假WebP",
		Frames: []UploadedFrame{
			{OrigFilename: "bad.webp", Data: []byte("RIFFxxxxWEBPtruncated")},
		},
	}); !errors.Is(err, ErrInvalidAsset) {
		t.Fatalf("expected ErrInvalidAsset for truncated webp, got %v", err)
	}

	// Invalid IDs and path traversal attempts must be rejected.
	for _, badID := range []string{"../escape", "UpperCase", "-leading", "con", "bad/slash", ""} {
		if _, err := mgr.ResolveItemFrame(badID, "001.png"); !errors.Is(err, ErrInvalidAssetID) {
			t.Fatalf("expected ErrInvalidAssetID for %q, got %v", badID, err)
		}
	}
	for _, badFile := range []string{"../catalog.json", "sub/001.png", "..\\001.png", ".hidden.png", "001.exe"} {
		if _, err := mgr.ResolveAnimationFrame(created.ID, badFile); !errors.Is(err, ErrInvalidFilePath) {
			t.Fatalf("expected ErrInvalidFilePath for %q, got %v", badFile, err)
		}
	}

	t.Run("symlink_escape", func(t *testing.T) {
		outsideSecret := filepath.Join(t.TempDir(), "secret.png")
		if err := os.WriteFile(outsideSecret, f1, 0o644); err != nil {
			t.Fatalf("write outside file: %v", err)
		}
		frame1Path := filepath.Join(root, animationsDirName, created.ID, "001.png")
		if err := os.Remove(frame1Path); err != nil {
			t.Fatalf("remove real frame: %v", err)
		}
		if symErr := os.Symlink(outsideSecret, frame1Path); symErr != nil {
			t.Skipf("symlink creation unavailable in this environment: %v", symErr)
		}
		if _, err := mgr.ResolveAnimationFrame(created.ID, "001.png"); err == nil {
			t.Fatalf("expected symlink frame escape to be blocked")
		}
	})
}

func TestConcurrentItemCreatesStayConsistent(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(t.TempDir())
	pngBytes := makeTestPNG(t, 32, 32)

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := mgr.CreateItem(ctx, CreateItemInput{
				ID:       fmt.Sprintf("hat-%02d", idx),
				Name:     fmt.Sprintf("测试帽子 %d", idx),
				Category: "headwear",
				Frames:   []UploadedFrame{{OrigFilename: "hat.png", Data: pngBytes}},
			})
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent CreateItem error: %v", err)
	}

	list, err := mgr.ListItems(ctx)
	if err != nil {
		t.Fatalf("ListItems failed: %v", err)
	}
	if len(list.Items) != 8 {
		t.Fatalf("expected 8 items, got %d", len(list.Items))
	}
}

func makeTestWebM() []byte {
	// Valid EBML header (15-byte payload: EBMLVersion=1, DocType="webm", DocTypeVersion=2) + Segment ID.
	hdr := []byte{
		0x1A, 0x45, 0xDF, 0xA3, // EBML ID
		0x8F,                   // EBML payload size = 15 (0x80 | 15)
		0x42, 0x86, 0x81, 0x01, // EBMLVersion = 1 (4 bytes)
		0x42, 0x82, 0x84, 'w', 'e', 'b', 'm', // DocType = "webm" (7 bytes)
		0x42, 0x87, 0x81, 0x02, // DocTypeVersion = 2 (4 bytes)
		0x18, 0x53, 0x80, 0x67, // Segment ID
	}
	return append(hdr, make([]byte, 32)...)
}

func TestAnimationWebMUploadAndValidation(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(t.TempDir())
	webmData := makeTestWebM()
	pngData := makeTestPNG(t, 32, 32)

	t.Run("accepts valid single-file webm clip for animation and serves video/webm", func(t *testing.T) {
		created, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
			ID:     "pose_smooth_loop",
			Name:   "丝滑透明播片",
			Kind:   "pose_override",
			Frames: []UploadedFrame{{OrigFilename: "dance.webm", Data: webmData}},
		})
		if err != nil {
			t.Fatalf("CreateAnimation webm failed: %v", err)
		}
		if created.FrameCount != 1 || created.Frames[0].MimeType != "video/webm" || created.Frames[0].Filename != "001.webm" {
			t.Fatalf("unexpected webm frame metadata: %+v", created.Frames)
		}
		resolved, err := mgr.ResolveAnimationFrame(created.ID, "001.webm")
		if err != nil {
			t.Fatalf("ResolveAnimationFrame webm failed: %v", err)
		}
		if resolved.MimeType != "video/webm" {
			t.Fatalf("expected video/webm mime, got %q", resolved.MimeType)
		}
	})

	t.Run("accepts valid webm with preceding decoy 0x42 0x82 bytes inside Void element", func(t *testing.T) {
		// Void element (0xEC, size 6) containing decoy bytes 0x42 0x82 "mkv", followed by real DocType="webm" + Segment.
		payload := []byte{
			0xEC, 0x86, 0x42, 0x82, 0x83, 'm', 'k', 'v', // 8 bytes Void
			0x42, 0x82, 0x84, 'w', 'e', 'b', 'm', // 7 bytes real DocType
		}
		validWithVoid := append([]byte{0x1A, 0x45, 0xDF, 0xA3, byte(0x80 | len(payload))}, payload...)
		validWithVoid = append(validWithVoid, 0x18, 0x53, 0x80, 0x67, 0x01, 0x00, 0x00, 0x00)
		if _, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
			ID:     "pose_void_webm",
			Name:   "含填充头WebM",
			Kind:   "pose_override",
			Frames: []UploadedFrame{{OrigFilename: "void.webm", Data: validWithVoid}},
		}); err != nil {
			t.Fatalf("expected valid WebM with Void decoy bytes to pass structural parser, got: %v", err)
		}
	})

	t.Run("rejects webm upload on items warehouse", func(t *testing.T) {
		_, err := mgr.CreateItem(ctx, CreateItemInput{
			ID:       "hat_video_bad",
			Name:     "非法视频帽子",
			Category: "headwear",
			Frames:   []UploadedFrame{{OrigFilename: "hat.webm", Data: webmData}},
		})
		if !errors.Is(err, ErrInvalidAsset) {
			t.Fatalf("expected ErrInvalidAsset when uploading webm to item, got %v", err)
		}
	})

	t.Run("rejects mismatched extension, mkv doctype, missing segment, truncated VINT, and mixed frames", func(t *testing.T) {
		if _, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
			ID:     "bad_ext",
			Name:   "错误后缀",
			Kind:   "pose_override",
			Frames: []UploadedFrame{{OrigFilename: "clip.png", Data: webmData}},
		}); !errors.Is(err, ErrInvalidAsset) {
			t.Fatalf("expected ErrInvalidAsset for mismatched extension, got %v", err)
		}

		// Matroska DocType followed by trailing "webm" decoy string must still be rejected.
		mkvPayload := []byte{
			0x42, 0x82, 0x88, 'm', 'a', 't', 'r', 'o', 's', 'k', 'a',
			0xEC, 0x84, 'w', 'e', 'b', 'm',
		}
		mkvData := append([]byte{0x1A, 0x45, 0xDF, 0xA3, byte(0x80 | len(mkvPayload))}, mkvPayload...)
		mkvData = append(mkvData, 0x18, 0x53, 0x80, 0x67, 0x00, 0x00)
		if _, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
			ID:     "bad_mkv",
			Name:   "非WebM容器",
			Kind:   "pose_override",
			Frames: []UploadedFrame{{OrigFilename: "clip.webm", Data: mkvData}},
		}); !errors.Is(err, ErrInvalidAsset) {
			t.Fatalf("expected ErrInvalidAsset for non-webm EBML doctype with decoy string, got %v", err)
		}

		// EBML header without Segment element must be rejected.
		noSegment := append([]byte(nil), webmData[:20]...)
		noSegment = append(noSegment, make([]byte, 24)...)
		if _, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
			ID:     "bad_no_seg",
			Name:   "缺少Segment",
			Kind:   "pose_override",
			Frames: []UploadedFrame{{OrigFilename: "noseg.webm", Data: noSegment}},
		}); !errors.Is(err, ErrInvalidAsset) {
			t.Fatalf("expected ErrInvalidAsset when Segment element is missing, got %v", err)
		}

		// Truncated / overflowing EBML VINT size must be rejected.
		truncated := []byte{0x1A, 0x45, 0xDF, 0xA3, 0xFE, 0x42, 0x82, 0x84, 'w', 'e', 'b', 'm', 0, 0, 0, 0}
		if _, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
			ID:     "bad_vint",
			Name:   "截断头",
			Kind:   "pose_override",
			Frames: []UploadedFrame{{OrigFilename: "trunc.webm", Data: truncated}},
		}); !errors.Is(err, ErrInvalidAsset) {
			t.Fatalf("expected ErrInvalidAsset for overflowing VINT header, got %v", err)
		}

		if _, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
			ID:   "bad_mixed",
			Name: "混传视频与图片",
			Kind: "pose_override",
			Frames: []UploadedFrame{
				{OrigFilename: "01.webm", Data: webmData},
				{OrigFilename: "02.png", Data: pngData},
			},
		}); !errors.Is(err, ErrInvalidAsset) {
			t.Fatalf("expected ErrInvalidAsset for mixed video+image frames, got %v", err)
		}
	})
}

type memPetSettings struct {
	mu   sync.Mutex
	data map[string]string
}

func (s *memPetSettings) GetSetting(_ context.Context, key string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data[key]
	return v, ok, nil
}

func (s *memPetSettings) SetSetting(_ context.Context, key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil {
		s.data = make(map[string]string)
	}
	s.data[key] = value
	return nil
}

func TestPerCharacterAssetAndRulesIsolationAndRoundTrip(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	settings := &memPetSettings{data: map[string]string{}}
	rootMgr := NewManager(root)
	rootMgr.SetSettingsStore(settings)

	pngData := makeTestPNG(t, 24, 24)

	// 1. Seed default character ("muxiaokui") with 1 item, 1 animation, and 1 rule.
	if _, err := rootMgr.CreateItem(ctx, CreateItemInput{
		ID:       "default_cake",
		Name:     "小葵蛋糕",
		Category: "food",
		Frames:   []UploadedFrame{{OrigFilename: "cake.png", Data: pngData}},
	}); err != nil {
		t.Fatalf("create default item: %v", err)
	}
	if _, err := rootMgr.CreateAnimation(ctx, CreateAnimationInput{
		ID:     "default_wave",
		Name:   "小葵招手",
		Kind:   "pose_override",
		Frames: []UploadedFrame{{OrigFilename: "wave.png", Data: pngData}},
	}); err != nil {
		t.Fatalf("create default anim: %v", err)
	}
	if _, err := rootMgr.SaveRules(ctx, protocol.UpdatePetRulesRequest{
		StateVars: []protocol.PetStateVarSpec{{Key: "kui_var", Label: "小葵值", Type: "number", DefaultValue: 1}},
		Rules: []protocol.PetInteractionRule{{
			ID: "kui_rule", Name: "小葵规则", Enabled: true, CooldownMS: 1000, Weight: 10,
			Triggers: []protocol.PetRuleTrigger{{Type: "poke"}},
			Steps:    []protocol.PetRuleStep{{DurationMS: 1000, BubbleText: "我是小葵"}},
		}},
	}); err != nil {
		t.Fatalf("save default rules: %v", err)
	}

	// 2. New character "local-alice" MUST start completely empty (items, animations, rules).
	aliceMgr, err := rootMgr.ForCharacter("local-alice")
	if err != nil {
		t.Fatalf("ForCharacter(local-alice): %v", err)
	}
	aliceItems, err := aliceMgr.ListItems(ctx)
	if err != nil || len(aliceItems.Items) != 0 {
		t.Fatalf("expected new character items completely empty, got err=%v items=%+v", err, aliceItems.Items)
	}
	aliceAnims, err := aliceMgr.ListAnimations(ctx)
	if err != nil || len(aliceAnims.Items) != 0 {
		t.Fatalf("expected new character animations completely empty, got err=%v anims=%+v", err, aliceAnims.Items)
	}
	aliceRules, err := aliceMgr.ListRules(ctx)
	if err != nil || len(aliceRules.Rules) != 0 || len(aliceRules.StateVars) != 0 {
		t.Fatalf("expected new character rules completely empty, got err=%v rules=%+v", err, aliceRules)
	}

	// 3. Populate local-alice and verify frame URL carries ?modelId=local-alice and muxiaokui stays untouched.
	aliceItem, err := aliceMgr.CreateItem(ctx, CreateItemInput{
		ID:       "alice_tea",
		Name:     "爱丽丝红茶",
		Category: "food",
		Frames:   []UploadedFrame{{OrigFilename: "tea.png", Data: pngData}},
	})
	if err != nil {
		t.Fatalf("create alice item: %v", err)
	}
	if len(aliceItem.Frames) == 0 || !strings.Contains(aliceItem.Frames[0].URL, "?modelId=local-alice") {
		t.Fatalf("expected alice frame URL to carry ?modelId=local-alice, got %+v", aliceItem.Frames)
	}
	if _, err := aliceMgr.SaveRules(ctx, protocol.UpdatePetRulesRequest{
		StateVars: []protocol.PetStateVarSpec{{Key: "tea_cups", Label: "喝茶杯数", Type: "number", DefaultValue: 0}},
		Rules: []protocol.PetInteractionRule{{
			ID: "alice_rule", Name: "爱丽丝规则", Enabled: true, CooldownMS: 1000, Weight: 10,
			Triggers: []protocol.PetRuleTrigger{{Type: "poke"}},
			Steps:    []protocol.PetRuleStep{{DurationMS: 1000, BubbleText: "喝茶时间"}},
		}},
	}); err != nil {
		t.Fatalf("save alice rules: %v", err)
	}

	defaultItemsAfter, _ := rootMgr.ListItems(ctx)
	defaultRulesAfter, _ := rootMgr.ListRules(ctx)
	if len(defaultItemsAfter.Items) != 1 || defaultItemsAfter.Items[0].ID != "default_cake" {
		t.Fatalf("default items polluted by local-alice: %+v", defaultItemsAfter.Items)
	}
	if len(defaultRulesAfter.Rules) != 1 || defaultRulesAfter.Rules[0].ID != "kui_rule" {
		t.Fatalf("default rules polluted by local-alice: %+v", defaultRulesAfter.Rules)
	}

	// 4. Export local-alice to zip, unpack into temp dir, and import into local-bob -> round-trip must preserve everything.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	if err := aliceMgr.ExportCharacterAssetsToZip(ctx, zw, "pet-assets"); err != nil {
		t.Fatalf("ExportCharacterAssetsToZip: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}

	unpackDir := t.TempDir()
	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	if err != nil {
		t.Fatalf("open exported zip: %v", err)
	}
	for _, zf := range zr.File {
		dst := filepath.Join(unpackDir, filepath.FromSlash(zf.Name))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		rc, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	bobMgr, err := rootMgr.ForCharacter("local-bob")
	if err != nil {
		t.Fatalf("ForCharacter(local-bob): %v", err)
	}
	if err := bobMgr.ImportCharacterAssetsFromDir(ctx, filepath.Join(unpackDir, "pet-assets")); err != nil {
		t.Fatalf("ImportCharacterAssetsFromDir: %v", err)
	}
	bobItems, err := bobMgr.ListItems(ctx)
	if err != nil || len(bobItems.Items) != 1 || bobItems.Items[0].ID != "alice_tea" || bobItems.Items[0].Builtin {
		t.Fatalf("expected bob imported non-builtin alice_tea, got err=%v items=%+v", err, bobItems.Items)
	}
	bobRules, err := bobMgr.ListRules(ctx)
	if err != nil || len(bobRules.Rules) != 1 || bobRules.Rules[0].ID != "alice_rule" {
		t.Fatalf("expected bob imported alice_rule, got err=%v rules=%+v", err, bobRules.Rules)
	}

	// 5. DeleteCharacter cleans up directory and rules key without affecting muxiaokui or local-bob.
	if err := rootMgr.DeleteCharacter(ctx, "local-alice"); err != nil {
		t.Fatalf("DeleteCharacter(local-alice): %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "characters", "local-alice")); !os.IsNotExist(statErr) {
		t.Fatalf("expected local-alice dir removed, stat err=%v", statErr)
	}
	aliceAfterDel, _ := rootMgr.ForCharacter("local-alice")
	aliceRulesAfterDel, _ := aliceAfterDel.ListRules(ctx)
	if len(aliceRulesAfterDel.Rules) != 0 {
		t.Fatalf("expected local-alice rules cleared after DeleteCharacter, got %+v", aliceRulesAfterDel.Rules)
	}
}

func TestImportRollbackFailureRestoresOldAssetsAndStaleStagingPruning(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "pet-assets")
	mgr := NewManager(root)

	// 1. Create a real existing custom item via public API.
	oldPNG := makeTestPNG(t, 24, 24)
	oldItem, err := mgr.CreateItem(ctx, CreateItemInput{
		ID:            "old_tea",
		Name:          "旧清茶",
		Category:      "food",
		PreferredZone: "mouth",
		Frames:        []UploadedFrame{{OrigFilename: "tea.png", Data: oldPNG}},
	})
	if err != nil {
		t.Fatalf("CreateItem(old_tea): %v", err)
	}
	oldFramePath := filepath.Join(root, itemsDirName, oldItem.ID, oldItem.Frames[0].Filename)

	// 2. Prepare a valid import source directory containing a different item.
	srcRoot := filepath.Join(t.TempDir(), "src-assets")
	srcMgr := NewManager(srcRoot)
	if _, err := srcMgr.CreateItem(ctx, CreateItemInput{
		ID:            "new_cake",
		Name:          "新糕点",
		Category:      "food",
		PreferredZone: "mouth",
		Frames:        []UploadedFrame{{OrigFilename: "cake.png", Data: makeTestPNG(t, 32, 32)}},
	}); err != nil {
		t.Fatalf("src CreateItem(new_cake): %v", err)
	}
	// Copy valid exported source layout (catalog.json + items/).
	importSrc := filepath.Join(t.TempDir(), "bundle-pet-assets")
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	if err := srcMgr.ExportCharacterAssetsToZip(ctx, zw, "pet-assets"); err != nil {
		t.Fatalf("ExportCharacterAssetsToZip: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close export zip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBuf.Bytes()), int64(zipBuf.Len()))
	if err != nil {
		t.Fatalf("open export zip: %v", err)
	}
	for _, zf := range zr.File {
		rel := strings.TrimPrefix(zf.Name, "pet-assets/")
		dst := filepath.Join(importSrc, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		rc, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 3. Replace target catalog.json with a non-empty blocker directory so writeCatalogAtomicLocked fails AFTER
	//    items/ and animations/ have been swapped, forcing real public ImportCharacterAssetsFromDir rollback.
	catalogPath := filepath.Join(root, catalogFileName)
	savedCatalog, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatalf("read original catalog.json: %v", err)
	}
	if err := os.Remove(catalogPath); err != nil {
		t.Fatalf("remove catalog.json: %v", err)
	}
	if err := os.MkdirAll(catalogPath, 0o755); err != nil {
		t.Fatalf("mkdir blocker catalog.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(catalogPath, "lock.txt"), []byte("block-rename"), 0o644); err != nil {
		t.Fatalf("write blocker: %v", err)
	}

	if err := mgr.ImportCharacterAssetsFromDir(ctx, importSrc); err == nil {
		t.Fatalf("expected ImportCharacterAssetsFromDir to fail when catalog.json is blocked by a directory")
	}

	// Old item frames must be restored cleanly and uncommitted new_cake directory must be rolled back.
	gotOld, err := os.ReadFile(oldFramePath)
	if err != nil || !bytes.Equal(gotOld, oldPNG) {
		t.Fatalf("expected old_tea frame restored intact after rollback, err=%v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, itemsDirName, "new_cake")); !os.IsNotExist(statErr) {
		t.Fatalf("expected uncommitted new_cake removed by rollback, stat err=%v", statErr)
	}

	// 4. Restore catalog.json, then verify public CreateItem triggers stale staging pruning while protecting
	//    both preserved-* and sentinel-marked unrenamed staging folders.
	if err := os.RemoveAll(catalogPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalogPath, savedCatalog, 0o644); err != nil {
		t.Fatal(err)
	}
	stageRoot := filepath.Join(root, ".staging")
	staleBundle := filepath.Join(stageRoot, "bundle-assets-old")
	preservedDir := filepath.Join(stageRoot, "preserved-backup-items-test")
	stuckDelete := filepath.Join(stageRoot, "delete-stuck-test")
	for _, d := range []string{staleBundle, preservedDir, stuckDelete} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "keep.txt"), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := fsutil.MarkDirPreserved(stuckDelete); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	for _, d := range []string{staleBundle, preservedDir, stuckDelete} {
		if err := os.Chtimes(d, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := mgr.CreateItem(ctx, CreateItemInput{
		ID:            "prune_trigger",
		Name:          "触发清理物品",
		Category:      "toy",
		PreferredZone: "body",
		Frames:        []UploadedFrame{{OrigFilename: "toy.png", Data: makeTestPNG(t, 16, 16)}},
	}); err != nil {
		t.Fatalf("CreateItem(prune_trigger): %v", err)
	}

	if _, err := os.Stat(staleBundle); !os.IsNotExist(err) {
		t.Fatalf("expected stale bundle-assets-old pruned, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(preservedDir, "keep.txt")); err != nil {
		t.Fatalf("aged preserved-* backup must survive pruning: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stuckDelete, "keep.txt")); err != nil {
		t.Fatalf("aged sentinel-protected delete-* backup must survive pruning: %v", err)
	}
}

func TestLive2DPerformanceCRUDAndValidation(t *testing.T) {
	ctx := context.Background()
	mgr := NewManager(t.TempDir())

	// 1. Only expression is valid.
	exprOnly, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
		ID:   "perf_expr",
		Name: "开心表情",
		Kind: AnimationKindLive2DPerformance,
		Live2D: &protocol.PetLive2DPerformanceSpec{
			Expression: "happy",
		},
	})
	if err != nil {
		t.Fatalf("CreateAnimation(expr only): %v", err)
	}
	if exprOnly.Kind != AnimationKindLive2DPerformance || exprOnly.FrameCount != 0 || exprOnly.Frames == nil || len(exprOnly.Frames) != 0 {
		t.Fatalf("unexpected exprOnly view: %+v", exprOnly)
	}
	if exprOnly.Live2D == nil || exprOnly.Live2D.Expression != "happy" || exprOnly.Live2D.MotionLoop {
		t.Fatalf("unexpected exprOnly.Live2D: %+v", exprOnly.Live2D)
	}

	// 2. Only motionGroup is valid.
	motionOnly, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
		ID:   "perf_motion",
		Name: "挥手动作",
		Kind: AnimationKindLive2DPerformance,
		Live2D: &protocol.PetLive2DPerformanceSpec{
			MotionGroup: "Wave",
			MotionLoop:  true,
		},
	})
	if err != nil {
		t.Fatalf("CreateAnimation(motion only): %v", err)
	}
	if motionOnly.Live2D == nil || motionOnly.Live2D.MotionGroup != "Wave" || !motionOnly.Live2D.MotionLoop {
		t.Fatalf("unexpected motionOnly.Live2D: %+v", motionOnly.Live2D)
	}

	// 3. Full combo with motionLoop + stageEffect + propOverlayIds (deduplicated).
	full, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
		ID:   "perf_full",
		Name: "全套演出",
		Kind: AnimationKindLive2DPerformance,
		Live2D: &protocol.PetLive2DPerformanceSpec{
			Expression:  "starry",
			MotionGroup: "Dance",
			MotionLoop:  true,
		},
		StageEffect:    "bounce",
		PropOverlayIDs: []string{"prop_star", "prop_heart", "prop_star"},
	})
	if err != nil {
		t.Fatalf("CreateAnimation(full): %v", err)
	}
	if full.StageEffect != "bounce" || len(full.PropOverlayIDs) != 2 || full.PropOverlayIDs[0] != "prop_star" || full.PropOverlayIDs[1] != "prop_heart" {
		t.Fatalf("unexpected full accompaniment fields: stageEffect=%q props=%v", full.StageEffect, full.PropOverlayIDs)
	}

	// 4. Reject empty shell live2d_performance.
	if _, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
		ID:   "perf_empty",
		Name: "空壳演出",
		Kind: AnimationKindLive2DPerformance,
	}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for empty live2d_performance, got %v", err)
	}

	// 5. Reject >4 propOverlayIds and invalid stageEffect.
	if _, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
		ID:             "perf_too_many_props",
		Name:           "贴纸超限",
		Kind:           AnimationKindLive2DPerformance,
		PropOverlayIDs: []string{"p1", "p2", "p3", "p4", "p5"},
	}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for >4 propOverlayIds, got %v", err)
	}
	if _, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
		ID:          "perf_bad_effect",
		Name:        "非法动效",
		Kind:        AnimationKindLive2DPerformance,
		StageEffect: "spin_wildly",
	}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for invalid stageEffect, got %v", err)
	}

	// 6. Reject ReplaceAnimationFrames on live2d_performance.
	if _, err := mgr.ReplaceAnimationFrames(ctx, "perf_full", []UploadedFrame{
		{OrigFilename: "f.png", Data: makeTestPNG(t, 16, 16)},
	}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for ReplaceAnimationFrames on live2d_performance, got %v", err)
	}

	// 7. Reject cross-kind UpdateAnimation (live2d_performance -> pose_override).
	poseKind := AnimationKindPoseOverride
	if _, err := mgr.UpdateAnimation(ctx, "perf_full", protocol.UpdatePetAnimationRequest{
		Kind: &poseKind,
	}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for cross-kind update live2d_performance->pose_override, got %v", err)
	}

	// 8. Update live2d_performance: clear propOverlayIds with explicit empty slice.
	emptyProps := []string{}
	updated, err := mgr.UpdateAnimation(ctx, "perf_full", protocol.UpdatePetAnimationRequest{
		PropOverlayIDs: &emptyProps,
	})
	if err != nil {
		t.Fatalf("UpdateAnimation(clear props): %v", err)
	}
	if len(updated.PropOverlayIDs) != 0 {
		t.Fatalf("expected propOverlayIds cleared, got %v", updated.PropOverlayIDs)
	}

	// 9. pose_override defaults mirrorOnMove=true, can toggle to false, and rejects cross-kind to live2d_performance.
	pose, err := mgr.CreateAnimation(ctx, CreateAnimationInput{
		ID:          "pose_walk",
		Name:        "走路",
		Kind:        AnimationKindPoseOverride,
		StageEffect: "head_wobble",
		Frames:      []UploadedFrame{{OrigFilename: "w.png", Data: makeTestPNG(t, 16, 16)}},
	})
	if err != nil {
		t.Fatalf("CreateAnimation(pose_walk): %v", err)
	}
	if pose.MirrorOnMove == nil || !*pose.MirrorOnMove {
		t.Fatalf("expected pose_override default mirrorOnMove=true, got %v", pose.MirrorOnMove)
	}
	mirrorFalse := false
	poseUpdated, err := mgr.UpdateAnimation(ctx, "pose_walk", protocol.UpdatePetAnimationRequest{
		MirrorOnMove: &mirrorFalse,
	})
	if err != nil {
		t.Fatalf("UpdateAnimation(mirrorOnMove=false): %v", err)
	}
	if poseUpdated.MirrorOnMove == nil || *poseUpdated.MirrorOnMove {
		t.Fatalf("expected pose_override mirrorOnMove=false after update, got %v", poseUpdated.MirrorOnMove)
	}
	l2dKind := AnimationKindLive2DPerformance
	if _, err := mgr.UpdateAnimation(ctx, "pose_walk", protocol.UpdatePetAnimationRequest{
		Kind: &l2dKind,
	}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("expected ErrInvalidParam for cross-kind update pose_override->live2d_performance, got %v", err)
	}
}

func TestDeleteCharacterMuxiaokuiCleansRootWithoutHarmingOtherCharacters(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	settings := &memPetSettings{data: map[string]string{}}
	mgr := NewManager(root)
	mgr.SetSettingsStore(settings)
	pngBytes := makeTestPNG(t, 32, 32)

	muxMgr, err := mgr.ForCharacter("muxiaokui")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := muxMgr.CreateItem(ctx, CreateItemInput{
		ID: "root_bun", Name: "根包子", Category: "food",
		Frames: []UploadedFrame{{OrigFilename: "bun.png", Data: pngBytes}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := muxMgr.SaveRules(ctx, protocol.UpdatePetRulesRequest{
		Rules: []protocol.PetInteractionRule{{
			ID: "root_rule", Name: "根规则", Enabled: true, CooldownMS: 1000, Weight: 10,
			Triggers: []protocol.PetRuleTrigger{{Type: "poke"}},
			Steps:    []protocol.PetRuleStep{{DurationMS: 1000, BubbleText: "根"}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	bobMgr, err := mgr.ForCharacter("local-bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bobMgr.CreateItem(ctx, CreateItemInput{
		ID: "bob_hat", Name: "Bob帽", Category: "headwear",
		Frames: []UploadedFrame{{OrigFilename: "hat.png", Data: pngBytes}},
	}); err != nil {
		t.Fatal(err)
	}

	if err := mgr.DeleteCharacter(ctx, "muxiaokui"); err != nil {
		t.Fatalf("DeleteCharacter(muxiaokui): %v", err)
	}

	// Root muxiaokui assets & rules must be cleared cleanly.
	muxItems, err := muxMgr.ListItems(ctx)
	if err != nil || len(muxItems.Items) != 0 {
		t.Fatalf("expected muxiaokui items cleared, got %+v err=%v", muxItems.Items, err)
	}
	muxRules, err := muxMgr.ListRules(ctx)
	if err != nil || len(muxRules.Rules) != 0 {
		t.Fatalf("expected muxiaokui rules cleared, got %+v err=%v", muxRules.Rules, err)
	}

	// Sibling character under characters/local-bob must remain untouched, and muxiaokui lives under characters/muxiaokui/.
	bobItems, err := bobMgr.ListItems(ctx)
	if err != nil || len(bobItems.Items) != 1 || bobItems.Items[0].ID != "bob_hat" {
		t.Fatalf("expected local-bob items intact after DeleteCharacter(muxiaokui), got %+v err=%v", bobItems.Items, err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "characters", "muxiaokui")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected characters/muxiaokui removed, stat err=%v", statErr)
	}

	// Concurrent ListRules during DeleteCharacter("muxiaokui") must never leave stale rules cached.
	for i := 0; i < 8; i++ {
		charMgr, err := mgr.ForCharacter("muxiaokui")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := charMgr.SaveRules(ctx, protocol.UpdatePetRulesRequest{
			Rules: []protocol.PetInteractionRule{{
				ID: fmt.Sprintf("race_rule_%d", i), Name: "并发规则", Enabled: true, CooldownMS: 1000, Weight: 10,
				Triggers: []protocol.PetRuleTrigger{{Type: "poke"}},
				Steps:    []protocol.PetRuleStep{{DurationMS: 1000, BubbleText: "并发"}},
			}},
		}); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_, _ = charMgr.ListRules(ctx)
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				_, _ = charMgr.SaveRules(ctx, protocol.UpdatePetRulesRequest{
					Rules: []protocol.PetInteractionRule{{
						ID: fmt.Sprintf("race_write_%d_%d", i, j), Name: "并发写入", Enabled: true, CooldownMS: 1000, Weight: 10,
						Triggers: []protocol.PetRuleTrigger{{Type: "poke"}},
						Steps:    []protocol.PetRuleStep{{DurationMS: 1000, BubbleText: "并发写"}},
					}},
				})
			}
		}()
		if err := mgr.DeleteCharacter(ctx, "muxiaokui"); err != nil {
			t.Fatalf("DeleteCharacter race iter %d: %v", i, err)
		}
		wg.Wait()
		afterMgr, err := mgr.ForCharacter("muxiaokui")
		if err != nil {
			t.Fatal(err)
		}
		after, err := afterMgr.ListRules(ctx)
		if err != nil || len(after.Rules) != 0 {
			t.Fatalf("iter %d: stale rules resurrected after DeleteCharacter: %+v err=%v", i, after.Rules, err)
		}
	}

	// SetSetting failure during DeleteCharacter must be returned (not silently swallowed).
	failMgr := NewManager(t.TempDir())
	failMgr.SetSettingsStore(&failingRuleSettings{err: errors.New("db locked")})
	if err := failMgr.DeleteCharacter(ctx, "muxiaokui"); err == nil || !strings.Contains(err.Error(), "db locked") {
		t.Fatalf("expected DeleteCharacter(muxiaokui) to surface SetSetting error, got %v", err)
	}
	if err := failMgr.DeleteCharacter(ctx, "local-bob"); err == nil || !strings.Contains(err.Error(), "db locked") {
		t.Fatalf("expected DeleteCharacter(local-bob) to surface SetSetting error, got %v", err)
	}
}

type failingRuleSettings struct{ err error }

func (f *failingRuleSettings) GetSetting(_ context.Context, _ string) (string, bool, error) {
	return "", false, nil
}

func (f *failingRuleSettings) SetSetting(_ context.Context, _, _ string) error {
	return f.err
}
