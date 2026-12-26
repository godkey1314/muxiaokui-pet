//go:build windows

package desktopshell

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	monitorDefaultToNull    = 0x00000000
	monitorDefaultToNearest = 0x00000002

	wsOverlappedWindow = 0x00CF0000
	wsPopup            = 0x80000000
	wsClipChildren     = 0x02000000
	wsExTopmost        = 0x00000008
	wsExTransparent    = 0x00000020
	wsExLayered        = 0x00080000
	wsExToolWindow     = 0x00000080
	lwaAlpha           = 0x00000002
	gwlExStyle         = ^uintptr(19) // int32(-20)
	hwndTopmost        = ^uintptr(0)  // HWND_TOPMOST (-1)
	hwndNoTopmost      = ^uintptr(1)  // HWND_NOTOPMOST (-2)
	swpNoSize          = 0x0001
	swpNoMove          = 0x0002
	swpNoZOrder        = 0x0004
	swpNoActivate      = 0x0010
	swpFrameChanged    = 0x0020
	spiGetWorkArea     = 0x0030
	vkLButton          = 0x01
	vkRButton          = 0x02
	smSwapButton       = 23

	dwmwaWindowCornerPreference = 33
	dwmwcpDoNotRound            = 1
	dwmwaBorderColor            = 34
	dwmwaColorNone              = 0xFFFFFFFE

	csHRedraw        = 0x0002
	csVRedraw        = 0x0001
	swShowNoActivate = 4
	swShow           = 5
	swRestore        = 9
	smCxScreen       = 0
	smCyScreen       = 1
	smCxIcon         = 11
	smCyIcon         = 12
	smCxSmIcon       = 49
	smCySmIcon       = 50
	imageIcon        = 1
	lrDefaultColor   = 0x0000
	// appIconResourceID 对应 backend/resources/winres/*.rc 中 ICON 资源编号，由 cmd/*/rsrc_windows_amd64.syso 链接进 exe。
	appIconResourceID = 1
	idcArrow          = 32512

	wmDestroy    = 0x0002
	wmMove       = 0x0003
	wmSize       = 0x0005
	wmActivate   = 0x0006
	wmShowWindow = 0x0018
	waInactive   = 0
	wmClose      = 0x0010
	wmEraseBkgnd = 0x0014
	wmTimer      = 0x0113
	wmDpiChanged = 0x02E0

	dpiAwarenessContextPerMonitorAwareV2 = ^uintptr(3) // (DPI_AWARENESS_CONTEXT)-4
)

var (
	user32                           = windows.NewLazySystemDLL("user32.dll")
	gdi32                            = windows.NewLazySystemDLL("gdi32.dll")
	ole32                            = windows.NewLazySystemDLL("ole32.dll")
	dwmapi                           = windows.NewLazySystemDLL("dwmapi.dll")
	procRegisterClassExW             = user32.NewProc("RegisterClassExW")
	procCreateWindowExW              = user32.NewProc("CreateWindowExW")
	procDefWindowProcW               = user32.NewProc("DefWindowProcW")
	procDestroyWindow                = user32.NewProc("DestroyWindow")
	procShowWindow                   = user32.NewProc("ShowWindow")
	procUpdateWindow                 = user32.NewProc("UpdateWindow")
	procFindWindowW                  = user32.NewProc("FindWindowW")
	procIsIconic                     = user32.NewProc("IsIconic")
	procSetForegroundWindow          = user32.NewProc("SetForegroundWindow")
	procGetMessageW                  = user32.NewProc("GetMessageW")
	procPostMessageW                 = user32.NewProc("PostMessageW")
	procTranslateMessage             = user32.NewProc("TranslateMessage")
	procDispatchMessageW             = user32.NewProc("DispatchMessageW")
	procPostQuitMessage              = user32.NewProc("PostQuitMessage")
	procLoadCursorW                  = user32.NewProc("LoadCursorW")
	procLoadImageW                   = user32.NewProc("LoadImageW")
	procGetSystemMetrics             = user32.NewProc("GetSystemMetrics")
	procSystemParametersInfoW        = user32.NewProc("SystemParametersInfoW")
	procMonitorFromWindow            = user32.NewProc("MonitorFromWindow")
	procMonitorFromPoint             = user32.NewProc("MonitorFromPoint")
	procMonitorFromRect              = user32.NewProc("MonitorFromRect")
	procGetMonitorInfoW              = user32.NewProc("GetMonitorInfoW")
	procMessageBoxW                  = user32.NewProc("MessageBoxW")
	procSetProcessDpiAwarenessCtx    = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware           = user32.NewProc("SetProcessDPIAware")
	procGetDpiForWindow              = user32.NewProc("GetDpiForWindow")
	procSetLayeredWindowAttributes   = user32.NewProc("SetLayeredWindowAttributes")
	procGetWindowLongPtrW            = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW            = user32.NewProc("SetWindowLongPtrW")
	procSetWindowPos                 = user32.NewProc("SetWindowPos")
	procGetWindowRect                = user32.NewProc("GetWindowRect")
	procGetCursorPos                 = user32.NewProc("GetCursorPos")
	procScreenToClient               = user32.NewProc("ScreenToClient")
	procGetAsyncKeyState             = user32.NewProc("GetAsyncKeyState")
	procSetTimer                     = user32.NewProc("SetTimer")
	procKillTimer                    = user32.NewProc("KillTimer")
	procCreateSolidBrush             = gdi32.NewProc("CreateSolidBrush")
	procDeleteObject                 = gdi32.NewProc("DeleteObject")
	procOleInitialize                = ole32.NewProc("OleInitialize")
	procOleUninitialize              = ole32.NewProc("OleUninitialize")
	procDwmExtendFrameIntoClientArea = dwmapi.NewProc("DwmExtendFrameIntoClientArea")
	procDwmSetWindowAttribute        = dwmapi.NewProc("DwmSetWindowAttribute")
)

type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

type winPoint struct {
	X int32
	Y int32
}

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type monitorInfo struct {
	Size    uint32
	Monitor winRect
	Work    winRect
	Flags   uint32
}

type dwmMargins struct {
	Left   int32
	Right  int32
	Top    int32
	Bottom int32
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

func computeWindowRect(screenW, screenH, defaultW, defaultH int) (x, y, w, h int32) {
	wVal := defaultW
	hVal := defaultH
	if screenW > 0 && wVal > screenW-80 {
		wVal = screenW - 80
		if wVal < 800 {
			wVal = screenW
		}
	}
	if screenH > 0 && hVal > screenH-80 {
		hVal = screenH - 80
		if hVal < 560 {
			hVal = screenH
		}
	}
	posX := (screenW - wVal) / 2
	posY := (screenH - hVal) / 2
	if posX < 0 {
		posX = 40
	}
	if posY < 0 {
		posY = 40
	}
	return int32(posX), int32(posY), int32(wVal), int32(hVal)
}

// computePetAnchorRect places the transparent desktop pet cleanly above the taskbar in the
// bottom-right corner of the primary monitor work area, scaled to the display DPI.
func computePetAnchorRect(workLeft, workTop, workRight, workBottom, logicalW, logicalH int, dpiScale float64) (x, y, w, h int32) {
	scale := normalizeEdgeDpiScale(dpiScale)
	if scale < 1 {
		scale = 1
	}
	wVal := int(math.Round(float64(logicalW) * scale))
	hVal := int(math.Round(float64(logicalH) * scale))
	workW := workRight - workLeft
	workH := workBottom - workTop
	if workW > 0 && wVal > workW-24 {
		wVal = workW - 24
	}
	if workH > 0 && hVal > workH-24 {
		hVal = workH - 24
	}
	if wVal < 260 {
		wVal = 260
	}
	if hVal < 340 {
		hVal = 340
	}
	marginX := int(math.Round(20 * scale))
	posX := workRight - wVal - marginX
	posY := workBottom - hVal
	if posX < workLeft {
		posX = workLeft
	}
	if posY < workTop {
		posY = workTop
	}
	return int32(posX), int32(posY), int32(wVal), int32(hVal)
}

func enableDPIAwareness() {
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		_, _, _ = procSetProcessDpiAwarenessCtx.Call(dpiAwarenessContextPerMonitorAwareV2)
		return
	}
	if procSetProcessDPIAware.Find() == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
}

func showErrorDialog(title, msg string) {
	tPtr, _ := windows.UTF16PtrFromString(title)
	mPtr, _ := windows.UTF16PtrFromString(msg)
	const mbIconError = 0x00000010
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), mbIconError)
}

func showInfoDialog(title, msg string) {
	tPtr, _ := windows.UTF16PtrFromString(title)
	mPtr, _ := windows.UTF16PtrFromString(msg)
	const mbIconInfo = 0x00000040
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), mbIconInfo)
}

func focusExistingWindow(className string) bool {
	if strings.TrimSpace(className) == "" {
		return false
	}
	classPtr, err := windows.UTF16PtrFromString(className)
	if err != nil {
		return false
	}
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(classPtr)), 0)
	if hwnd == 0 {
		return false
	}
	if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
		_, _, _ = procShowWindow.Call(hwnd, swShow)
	} else if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	}
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	return true
}

func launchSiblingPlayer(ctx context.Context, cfg desktopConfig, logger *slog.Logger) {
	if ctx.Err() != nil {
		return
	}
	if focusExistingWindow(specForMode(ModePlayer).WindowClass) {
		logger.Info("brought existing live2d pet window to foreground")
		return
	}
	if !fileExists(cfg.DesktopBinary) {
		logger.Warn("sibling player desktop binary missing", "path", cfg.DesktopBinary)
		if ctx.Err() == nil {
			showInfoDialog(cfg.Spec.WindowTitle, fmt.Sprintf("未找到同目录 Live2D 桌宠端程序：\n%s\n\n请先运行 scripts/build-desktop.ps1 编译双端启动包。", cfg.DesktopBinary))
		}
		return
	}
	cmd := exec.Command(cfg.DesktopBinary)
	cmd.Dir = cfg.BaseDir
	if err := cmd.Start(); err != nil {
		logger.Warn("failed to launch sibling player desktop binary", "path", cfg.DesktopBinary, "error", err)
		if ctx.Err() == nil {
			showErrorDialog(cfg.Spec.WindowTitle, "启动 Live2D 桌宠端失败：\n"+err.Error())
		}
		return
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	logger.Info("launched sibling live2d pet window", "path", cfg.DesktopBinary, "pid", pid)
}

func openLogsDirectory(ctx context.Context, baseDir string, logger *slog.Logger) {
	if ctx != nil && ctx.Err() != nil {
		return
	}
	logsDir, err := resolveLogsDirectory(baseDir)
	if err != nil {
		if logger != nil {
			logger.Warn("failed to resolve diagnostic logs directory", "error", err)
		}
		return
	}
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		if logger != nil {
			logger.Warn("failed to create diagnostic logs directory", "dir", logsDir, "error", err)
		}
		return
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}
	cmd := exec.Command("explorer.exe", logsDir)
	if err := cmd.Start(); err != nil {
		if logger != nil {
			logger.Warn("failed to open diagnostic logs directory", "dir", logsDir, "error", err)
		}
		return
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	if logger != nil {
		logger.Info("opened diagnostic logs directory", "dir", logsDir)
	}
}

func queryWindowDpiScale(hwnd uintptr) float64 {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi >= 96 && dpi <= 480 {
			return float64(dpi) / 96.0
		}
	}
	return 1.0
}

func queryPrimaryWorkArea() winRect {
	var rc winRect
	if r, _, _ := procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&rc)), 0); r != 0 && rc.Right > rc.Left && rc.Bottom > rc.Top {
		return rc
	}
	screenW, _, _ := procGetSystemMetrics.Call(smCxScreen)
	screenH, _, _ := procGetSystemMetrics.Call(smCyScreen)
	return winRect{Left: 0, Top: 0, Right: int32(screenW), Bottom: int32(screenH)}
}

func packWinPointArg(x, y int32) uintptr {
	return uintptr(uint32(x)) | (uintptr(uint32(y)) << 32)
}

func monitorFromPoint(x, y int32) uintptr {
	if procMonitorFromPoint.Find() != nil {
		return 0
	}
	var hmon uintptr
	if unsafe.Sizeof(uintptr(0)) == 8 {
		hmon, _, _ = procMonitorFromPoint.Call(packWinPointArg(x, y), monitorDefaultToNull)
	} else {
		hmon, _, _ = procMonitorFromPoint.Call(uintptr(uint32(x)), uintptr(uint32(y)), monitorDefaultToNull)
	}
	return hmon
}

func queryWindowMonitorInfo(hwnd uintptr) (hmon uintptr, monRect, workRect winRect, ok bool) {
	if hwnd != 0 && procMonitorFromWindow.Find() == nil && procGetMonitorInfoW.Find() == nil {
		if m, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultToNearest); m != 0 {
			var mi monitorInfo
			mi.Size = uint32(unsafe.Sizeof(mi))
			if res, _, _ := procGetMonitorInfoW.Call(m, uintptr(unsafe.Pointer(&mi))); res != 0 &&
				mi.Work.Right > mi.Work.Left && mi.Work.Bottom > mi.Work.Top {
				return m, mi.Monitor, mi.Work, true
			}
		}
	}
	primary := queryPrimaryWorkArea()
	return 0, primary, primary, false
}

func queryMonitorInfoFromPoint(x, y int32) (monRect, workRect winRect, ok bool) {
	if procGetMonitorInfoW.Find() == nil {
		if m := monitorFromPoint(x, y); m != 0 {
			var mi monitorInfo
			mi.Size = uint32(unsafe.Sizeof(mi))
			if res, _, _ := procGetMonitorInfoW.Call(m, uintptr(unsafe.Pointer(&mi))); res != 0 &&
				mi.Work.Right > mi.Work.Left && mi.Work.Bottom > mi.Work.Top {
				return mi.Monitor, mi.Work, true
			}
		}
	}
	return winRect{}, winRect{}, false
}

// queryMonitorInfoFromRectPtr queries the authoritative destination monitor for a Win32 RECT*
// (such as WM_DPICHANGED's lParam) without converting uintptr to unsafe.Pointer.
func queryMonitorInfoFromRectPtr(rectPtr uintptr) (monRect, workRect winRect, ok bool) {
	if rectPtr != 0 && procMonitorFromRect.Find() == nil && procGetMonitorInfoW.Find() == nil {
		if m, _, _ := procMonitorFromRect.Call(rectPtr, monitorDefaultToNearest); m != 0 {
			var mi monitorInfo
			mi.Size = uint32(unsafe.Sizeof(mi))
			if res, _, _ := procGetMonitorInfoW.Call(m, uintptr(unsafe.Pointer(&mi))); res != 0 &&
				mi.Work.Right > mi.Work.Left && mi.Work.Bottom > mi.Work.Top {
				return mi.Monitor, mi.Work, true
			}
		}
	}
	return winRect{}, winRect{}, false
}

func queryWindowWorkArea(hwnd uintptr) winRect {
	_, _, work, _ := queryWindowMonitorInfo(hwnd)
	return work
}

func queryAdjacentMonitorSides(winTop, winH int32, curMon uintptr, monRect, work winRect) (hasLeft, hasRight bool) {
	if curMon == 0 {
		return false, false
	}
	midY := winTop + winH/2
	if midY < work.Top {
		midY = work.Top
	}
	if work.Bottom > work.Top && midY >= work.Bottom {
		midY = work.Bottom - 1
	}
	isOtherMon := func(px, py int32) bool {
		other := monitorFromPoint(px, py)
		return other != 0 && other != curMon
	}
	hasLeft = isOtherMon(work.Left-2, midY) || (monRect.Left < work.Left && isOtherMon(monRect.Left-2, midY))
	hasRight = isOtherMon(work.Right+2, midY) || (monRect.Right > work.Right && isOtherMon(monRect.Right+2, midY))
	return hasLeft, hasRight
}

func configureTransparentPetDWM(hwnd uintptr) {
	// Keep WS_EX_LAYERED alpha at 255 permanently so toggling only WS_EX_TRANSPARENT avoids DWM black flashes.
	_, _, _ = procSetLayeredWindowAttributes.Call(hwnd, 0, 255, lwaAlpha)
	margins := dwmMargins{Left: -1, Right: -1, Top: -1, Bottom: -1}
	_, _, _ = procDwmExtendFrameIntoClientArea.Call(hwnd, uintptr(unsafe.Pointer(&margins)))
	// Remove Windows 11 default rounded corner stroke & 1px border outline around frameless popup windows.
	cornerPref := uint32(dwmwcpDoNotRound)
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaWindowCornerPreference, uintptr(unsafe.Pointer(&cornerPref)), unsafe.Sizeof(cornerPref))
	borderNone := uint32(dwmwaColorNone)
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaBorderColor, uintptr(unsafe.Pointer(&borderNone)), unsafe.Sizeof(borderNone))
}

func primaryMouseButtonVK() uintptr {
	if swapped, _, _ := procGetSystemMetrics.Call(smSwapButton); swapped != 0 {
		return vkRButton
	}
	return vkLButton
}

func loadAppIcon(hInstance windows.Handle) (big windows.Handle, small windows.Handle) {
	if procLoadImageW.Find() != nil {
		return 0, 0
	}
	cx, _, _ := procGetSystemMetrics.Call(smCxIcon)
	cy, _, _ := procGetSystemMetrics.Call(smCyIcon)
	if h, _, _ := procLoadImageW.Call(uintptr(hInstance), appIconResourceID, imageIcon, cx, cy, lrDefaultColor); h != 0 {
		big = windows.Handle(h)
	}
	smCx, _, _ := procGetSystemMetrics.Call(smCxSmIcon)
	smCy, _, _ := procGetSystemMetrics.Call(smCySmIcon)
	if h, _, _ := procLoadImageW.Call(uintptr(hInstance), appIconResourceID, imageIcon, smCx, smCy, lrDefaultColor); h != 0 {
		small = windows.Handle(h)
	}
	return big, small
}
