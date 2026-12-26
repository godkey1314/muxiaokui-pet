//go:build windows

package desktopshell

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	gwlStyle                 = ^uintptr(15) // int32(-16)
	wsCaption                = 0x00C00000
	wsThickFrame             = 0x00040000
	dwmwaExtendedFrameBounds = 9
	dwmwaCloaked             = 14
	vkRControl               = 0xA3
)

var (
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procIsZoomed                 = user32.NewProc("IsZoomed")
	procGetClassNameW            = user32.NewProc("GetClassNameW")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procDwmGetWindowAttribute    = dwmapi.NewProc("DwmGetWindowAttribute")
)

func queryWindowClassName(hwnd uintptr) string {
	if hwnd == 0 || procGetClassNameW.Find() != nil {
		return ""
	}
	var buf [128]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func queryWindowPID(hwnd uintptr) uint32 {
	if hwnd == 0 || procGetWindowThreadProcessId.Find() != nil {
		return 0
	}
	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func isWindowCloaked(hwnd uintptr) bool {
	if hwnd == 0 || procDwmGetWindowAttribute.Find() != nil {
		return false
	}
	var cloaked uint32
	hr, _, _ := procDwmGetWindowAttribute.Call(
		hwnd,
		dwmwaCloaked,
		uintptr(unsafe.Pointer(&cloaked)),
		unsafe.Sizeof(cloaked),
	)
	return hr == 0 && cloaked != 0
}

func queryWindowFrameRect(hwnd uintptr) (winRect, bool) {
	if hwnd == 0 {
		return winRect{}, false
	}
	if procDwmGetWindowAttribute.Find() == nil {
		var rc winRect
		hr, _, _ := procDwmGetWindowAttribute.Call(
			hwnd,
			dwmwaExtendedFrameBounds,
			uintptr(unsafe.Pointer(&rc)),
			unsafe.Sizeof(rc),
		)
		if hr == 0 && rc.Right > rc.Left && rc.Bottom > rc.Top {
			return rc, true
		}
	}
	var rc winRect
	if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r != 0 && rc.Right > rc.Left && rc.Bottom > rc.Top {
		return rc, true
	}
	return winRect{}, false
}

func isForegroundFullscreen(ownHWND uintptr, monRect winRect) bool {
	if procGetForegroundWindow.Find() != nil {
		return false
	}
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 || fg == ownHWND {
		return false
	}
	ownPID := queryWindowPID(ownHWND)
	if ownPID != 0 && queryWindowPID(fg) == ownPID {
		return false
	}
	if vis, _, _ := procIsWindowVisible.Call(fg); vis == 0 {
		return false
	}
	if iconic, _, _ := procIsIconic.Call(fg); iconic != 0 {
		return false
	}
	if isWindowCloaked(fg) {
		return false
	}
	rc, ok := queryWindowFrameRect(fg)
	if !ok {
		return false
	}
	style, _, _ := procGetWindowLongPtrW.Call(fg, gwlStyle)
	zoomed, _, _ := procIsZoomed.Call(fg)
	isMaximizedTitled := zoomed != 0 && (style&wsCaption) == wsCaption && (style&wsThickFrame) == wsThickFrame
	return IsRectFullscreen(rc, monRect, queryWindowClassName(fg), false, isMaximizedTitled)
}

func isRightCtrlHeld() bool {
	state, _, _ := procGetAsyncKeyState.Call(vkRControl)
	return (state & 0x8000) != 0
}
