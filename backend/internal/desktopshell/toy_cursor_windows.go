//go:build windows

package desktopshell

import (
	"math"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var toyCursorTiltAngles = [5]float64{-16, -8, 0, 8, 16}

const (
	toyCursorNeutralTiltIdx = 2
	toyCursorTiltSwapMinMs  = 45
	toyCursorTiltVelGain    = 0.014
	toyCursorMaxTiltDeg     = 16.0
	toyCursorTiltSmoothRate = 12.0
)

const (
	wsExNoActivate = 0x08000000
	ulwAlpha       = 0x00000002
	acSrcOver      = 0x00
	acSrcAlpha     = 0x01
	biRGB          = 0
	dibRGBColors   = 0
	swHide         = 0
	swShowNA       = 8
	vkEscape       = 0x1B

	toyCursorLogicalSize = 84
	toyCursorMinPx       = 48
	toyCursorMaxPx       = 192
)

var (
	procUpdateLayeredWindow = user32.NewProc("UpdateLayeredWindow")
	procGetDC               = user32.NewProc("GetDC")
	procReleaseDC           = user32.NewProc("ReleaseDC")
	procCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC            = gdi32.NewProc("DeleteDC")
	procSelectObject        = gdi32.NewProc("SelectObject")
	procCreateDIBSection    = gdi32.NewProc("CreateDIBSection")
)

type winSize struct {
	CX int32
	CY int32
}

type blendFunction struct {
	BlendOp             byte
	BlendFlags          byte
	SourceConstantAlpha byte
	AlphaFormat         byte
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type bitmapInfo struct {
	BmiHeader bitmapInfoHeader
	BmiColors [1]uint32
}

// toyCursorOverlay renders a lightweight click-through Win32 layered window (zero WebView2 / zero WebGL)
// following the global cursor during cross-screen cursor_chase toy sessions (e.g. kite chasing).
// All methods must be invoked strictly on the main Win32 UI thread.
type toyCursorOverlay struct {
	hwnd            uintptr
	className       string
	classReg        bool
	visible         bool
	width           int32
	height          int32
	loadedPath      string
	loadedDpiScale  float64
	tiltFrames      [5][]byte
	activeTiltIdx   int
	smoothTiltDeg   float64
	hasLastCursor   bool
	lastCursorX     int32
	lastCursorY     int32
	lastMoveAt      time.Time
	lastTiltSwapped time.Time
}

func newToyCursorOverlay() *toyCursorOverlay {
	return &toyCursorOverlay{
		className:     "MuXiaokuiToyCursorOverlay",
		activeTiltIdx: toyCursorNeutralTiltIdx,
	}
}

func (o *toyCursorOverlay) ensureWindow() error {
	if o.hwnd != 0 {
		return nil
	}
	var hInstance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &hInstance); err != nil {
		return err
	}
	classPtr, err := windows.UTF16PtrFromString(o.className)
	if err != nil {
		return err
	}
	if !o.classReg {
		wndProc := syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
			r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
			return r
		})
		wc := wndClassExW{
			Size:      uint32(unsafe.Sizeof(wndClassExW{})),
			WndProc:   wndProc,
			Instance:  hInstance,
			ClassName: classPtr,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		o.classReg = true
	}

	titlePtr, _ := windows.UTF16PtrFromString("ToyCursor")
	exStyle := uintptr(wsExLayered | wsExTransparent | wsExTopmost | wsExToolWindow | wsExNoActivate)
	hwnd, _, createErr := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(classPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		wsPopup,
		0, 0, toyCursorLogicalSize, toyCursorLogicalSize,
		0, 0, uintptr(hInstance), 0,
	)
	if hwnd == 0 {
		return createErr
	}
	o.hwnd = hwnd
	return nil
}

// Show displays the click-through layered toy sprite centered near (cursorX, cursorY).
func (o *toyCursorOverlay) Show(imageAbsPath string, cursorX, cursorY int32, dpiScale float64) {
	if err := o.ensureWindow(); err != nil {
		return
	}
	scale := normalizeEdgeDpiScale(dpiScale)
	sizePx := int32(math.Round(toyCursorLogicalSize * scale))
	if sizePx < toyCursorMinPx {
		sizePx = toyCursorMinPx
	} else if sizePx > toyCursorMaxPx {
		sizePx = toyCursorMaxPx
	}

	needRedraw := !o.visible || o.loadedPath != imageAbsPath || math.Abs(o.loadedDpiScale-scale) > 0.05 || o.width != sizePx
	if needRedraw {
		o.tiltFrames = loadTiltedPremultipliedFrames(imageAbsPath, int(sizePx), int(sizePx))
		o.activeTiltIdx = toyCursorNeutralTiltIdx
		o.smoothTiltDeg = 0
		if !o.applyBitmap(o.tiltFrames[toyCursorNeutralTiltIdx], sizePx, sizePx, cursorX-sizePx/2, cursorY-sizePx/2) {
			return
		}
		o.width = sizePx
		o.height = sizePx
		o.loadedPath = imageAbsPath
		o.loadedDpiScale = scale
		o.hasLastCursor = true
		o.lastCursorX = cursorX
		o.lastCursorY = cursorY
		now := time.Now()
		o.lastMoveAt = now
		o.lastTiltSwapped = now
	}
	_, _, _ = procShowWindow.Call(o.hwnd, swShowNA)
	o.visible = true
	o.Move(cursorX, cursorY)
}

func (o *toyCursorOverlay) Move(cursorX, cursorY int32) {
	if !o.visible || o.hwnd == 0 {
		return
	}
	now := time.Now()
	dtSec := now.Sub(o.lastMoveAt).Seconds()
	if dtSec < 0.008 {
		dtSec = 0.008
	} else if dtSec > 0.25 {
		dtSec = 0.25
	}

	var vx float64
	moved := !o.hasLastCursor || cursorX != o.lastCursorX || cursorY != o.lastCursorY
	if o.hasLastCursor {
		vx = float64(cursorX-o.lastCursorX) / dtSec
	}
	o.hasLastCursor = true
	o.lastCursorX = cursorX
	o.lastCursorY = cursorY
	o.lastMoveAt = now

	targetTilt := vx * toyCursorTiltVelGain
	if targetTilt > toyCursorMaxTiltDeg {
		targetTilt = toyCursorMaxTiltDeg
	} else if targetTilt < -toyCursorMaxTiltDeg {
		targetTilt = -toyCursorMaxTiltDeg
	}
	alpha := 1.0 - math.Exp(-dtSec*toyCursorTiltSmoothRate)
	o.smoothTiltDeg += (targetTilt - o.smoothTiltDeg) * alpha
	if math.Abs(o.smoothTiltDeg) < 0.5 && math.Abs(targetTilt) < 0.5 {
		o.smoothTiltDeg = 0
	}

	desiredIdx := quantizeTiltIndex(o.smoothTiltDeg)
	x := cursorX - o.width/2
	y := cursorY - o.height/2
	if desiredIdx != o.activeTiltIdx && now.Sub(o.lastTiltSwapped) >= toyCursorTiltSwapMinMs*time.Millisecond && len(o.tiltFrames[desiredIdx]) >= int(o.width*o.height*4) {
		if o.applyBitmap(o.tiltFrames[desiredIdx], o.width, o.height, x, y) {
			o.activeTiltIdx = desiredIdx
			o.lastTiltSwapped = now
			return
		}
	}
	if !moved {
		return
	}
	_, _, _ = procSetWindowPos.Call(
		o.hwnd,
		hwndTopmost,
		uintptr(x),
		uintptr(y),
		0,
		0,
		swpNoSize|swpNoActivate,
	)
}

func (o *toyCursorOverlay) Hide() {
	if o.hwnd == 0 || !o.visible {
		return
	}
	_, _, _ = procShowWindow.Call(o.hwnd, swHide)
	o.visible = false
	o.hasLastCursor = false
}

func (o *toyCursorOverlay) Destroy() {
	if o.hwnd != 0 {
		_, _, _ = procDestroyWindow.Call(o.hwnd)
		o.hwnd = 0
	}
	o.visible = false
	o.loadedPath = ""
	o.hasLastCursor = false
}

func (o *toyCursorOverlay) applyBitmap(bgra []byte, w, h, dstX, dstY int32) bool {
	if o.hwnd == 0 || w <= 0 || h <= 0 || len(bgra) < int(w*h*4) {
		return false
	}
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return false
	}
	defer procReleaseDC.Call(0, screenDC)

	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return false
	}
	defer procDeleteDC.Call(memDC)

	bmi := bitmapInfo{
		BmiHeader: bitmapInfoHeader{
			BiSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			BiWidth:       w,
			BiHeight:      -h, // top-down DIB
			BiPlanes:      1,
			BiBitCount:    32,
			BiCompression: biRGB,
		},
	}
	var bits unsafe.Pointer
	hBitmap, _, _ := procCreateDIBSection.Call(
		screenDC,
		uintptr(unsafe.Pointer(&bmi)),
		dibRGBColors,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hBitmap == 0 {
		return false
	}
	defer procDeleteObject.Call(hBitmap)
	if bits == nil {
		return false
	}

	dstSlice := unsafe.Slice((*byte)(bits), int(w*h*4))
	copy(dstSlice, bgra[:int(w*h*4)])

	oldObj, _, _ := procSelectObject.Call(memDC, hBitmap)
	defer procSelectObject.Call(memDC, oldObj)

	ptDst := winPoint{X: dstX, Y: dstY}
	ptSrc := winPoint{X: 0, Y: 0}
	sz := winSize{CX: w, CY: h}
	blend := blendFunction{
		BlendOp:             acSrcOver,
		BlendFlags:          0,
		SourceConstantAlpha: 255,
		AlphaFormat:         acSrcAlpha,
	}
	ret, _, _ := procUpdateLayeredWindow.Call(
		o.hwnd,
		screenDC,
		uintptr(unsafe.Pointer(&ptDst)),
		uintptr(unsafe.Pointer(&sz)),
		memDC,
		uintptr(unsafe.Pointer(&ptSrc)),
		0,
		uintptr(unsafe.Pointer(&blend)),
		ulwAlpha,
	)
	return ret != 0
}

func isEscapeHeld() bool {
	state, _, _ := procGetAsyncKeyState.Call(vkEscape)
	return (state & 0x8000) != 0
}
