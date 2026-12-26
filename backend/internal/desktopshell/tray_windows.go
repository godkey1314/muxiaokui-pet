//go:build windows

package desktopshell

import (
	"fmt"
	"log/slog"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// petTrayCallbackMessage 为 WM_APP + 1，托盘图标的鼠标事件经此消息回到主窗 wndProc。
	petTrayCallbackMessage = 0x8001
	petTrayIconID          = 1

	notifyIconFlagMessage = 0x0001
	notifyIconFlagIcon    = 0x0002
	notifyIconFlagTip     = 0x0004
	notifyIconAdd         = 0x0000
	notifyIconDelete      = 0x0002

	wmNull          = 0x0000
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205

	menuFlagString        = 0x0000
	menuFlagSeparator     = 0x0800
	trackPopupRightButton = 0x0002
	trackPopupReturnCmd   = 0x0100

	petTrayCmdShow = 1
	petTrayCmdQuit = 2
	petTrayCmdHide = 3
)

var (
	shell32                    = windows.NewLazySystemDLL("shell32.dll")
	procShellNotifyIconW       = shell32.NewProc("Shell_NotifyIconW")
	procCreatePopupMenu        = user32.NewProc("CreatePopupMenu")
	procAppendMenuW            = user32.NewProc("AppendMenuW")
	procDestroyMenu            = user32.NewProc("DestroyMenu")
	procTrackPopupMenu         = user32.NewProc("TrackPopupMenu")
	procRegisterWindowMessageW = user32.NewProc("RegisterWindowMessageW")
)

// notifyIconDataW 与 Win32 NOTIFYICONDATAW（V4，x64 976 字节）布局一致。
type notifyIconDataW struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}

type petTrayCallbacks struct {
	onShow   func()
	onHide   func()
	isHidden func() bool
}

type petTray struct {
	hwnd              uintptr
	data              notifyIconDataW
	taskbarCreatedMsg uint32
	logger            *slog.Logger
	callbacks         petTrayCallbacks
	added             bool
}

func newPetTray(hwnd uintptr, icon windows.Handle, tooltip string, callbacks petTrayCallbacks, logger *slog.Logger) *petTray {
	t := &petTray{hwnd: hwnd, logger: logger, callbacks: callbacks}
	t.data.CbSize = uint32(unsafe.Sizeof(notifyIconDataW{}))
	t.data.HWnd = hwnd
	t.data.UID = petTrayIconID
	t.data.UFlags = notifyIconFlagMessage | notifyIconFlagTip
	t.data.UCallbackMessage = petTrayCallbackMessage
	if icon != 0 {
		t.data.UFlags |= notifyIconFlagIcon
		t.data.HIcon = uintptr(icon)
	}
	if tip, err := windows.UTF16FromString(tooltip); err == nil {
		if len(tip) > len(t.data.SzTip) {
			tip = tip[:len(t.data.SzTip)]
			tip[len(tip)-1] = 0
		}
		copy(t.data.SzTip[:], tip)
	}
	if procRegisterWindowMessageW.Find() == nil {
		if namePtr, err := windows.UTF16PtrFromString("TaskbarCreated"); err == nil {
			if id, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(namePtr))); id != 0 {
				t.taskbarCreatedMsg = uint32(id)
			}
		}
	}
	if t.taskbarCreatedMsg == 0 && logger != nil {
		logger.Warn("failed to register TaskbarCreated message; notification icon will not auto-restore after explorer restart")
	}
	return t
}

func (t *petTray) add() error {
	if t == nil {
		return nil
	}
	if procShellNotifyIconW.Find() != nil {
		return fmt.Errorf("shell32!Shell_NotifyIconW 不可用")
	}
	// Shell_NotifyIcon 失败时不保证设置 LastError，不能把 .Call 的 errno 当根因包装。
	if res, _, _ := procShellNotifyIconW.Call(notifyIconAdd, uintptr(unsafe.Pointer(&t.data))); res == 0 {
		return fmt.Errorf("Shell_NotifyIconW(NIM_ADD) 返回 FALSE")
	}
	t.added = true
	return nil
}

// reAdd 在 Explorer 重启（TaskbarCreated 广播）后重新注册托盘图标；
// 先移除旧注册（广播也可能在图标仍存在时发出），确保 NIM_ADD 幂等成功。
func (t *petTray) reAdd() {
	if t == nil {
		return
	}
	t.added = true
	t.remove()
	if err := t.add(); err != nil && t.logger != nil {
		t.logger.Warn("failed to restore notification area icon", "error", err)
	}
}

func (t *petTray) remove() {
	if t == nil || !t.added || procShellNotifyIconW.Find() != nil {
		return
	}
	_, _, _ = procShellNotifyIconW.Call(notifyIconDelete, uintptr(unsafe.Pointer(&t.data)))
	t.added = false
}

func (t *petTray) isTaskbarCreated(msg uint32) bool {
	return t != nil && t.taskbarCreatedMsg != 0 && msg == t.taskbarCreatedMsg
}

func (t *petTray) handleMouse(lParam uintptr) {
	if t == nil {
		return
	}
	switch uint32(lParam) {
	case wmLButtonUp, wmLButtonDblClk:
		t.showPetWindow()
	case wmRButtonUp:
		t.popupMenu()
	}
}

func (t *petTray) showPetWindow() {
	if t == nil || t.hwnd == 0 || t.callbacks.onShow == nil {
		return
	}
	t.callbacks.onShow()
}

func (t *petTray) hidePetWindow() {
	if t == nil {
		return
	}
	if t.callbacks.onHide != nil {
		t.callbacks.onHide()
	}
}

// trayToggleMenuItem 返回托盘右键菜单首项的（命令 ID、文案）：隐藏态给「显示桌宠」，可见态给「隐藏桌宠」。
func trayToggleMenuItem(hidden bool) (cmd uintptr, label string) {
	if hidden {
		return petTrayCmdShow, "显示桌宠"
	}
	return petTrayCmdHide, "隐藏桌宠"
}

func (t *petTray) popupMenu() {
	if t.hwnd == 0 || procCreatePopupMenu.Find() != nil || procAppendMenuW.Find() != nil || procTrackPopupMenu.Find() != nil {
		return
	}
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	toggleCmd, toggleLabel := trayToggleMenuItem(t.callbacks.isHidden != nil && t.callbacks.isHidden())
	togglePtr, _ := windows.UTF16PtrFromString(toggleLabel)
	quitLabel, _ := windows.UTF16PtrFromString("退出桌宠")
	_, _, _ = procAppendMenuW.Call(menu, menuFlagString, toggleCmd, uintptr(unsafe.Pointer(togglePtr)))
	_, _, _ = procAppendMenuW.Call(menu, menuFlagSeparator, 0, 0)
	_, _, _ = procAppendMenuW.Call(menu, menuFlagString, petTrayCmdQuit, uintptr(unsafe.Pointer(quitLabel)))

	var pt winPoint
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(t.hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(
		menu,
		trackPopupRightButton|trackPopupReturnCmd,
		uintptr(int(pt.X)),
		uintptr(int(pt.Y)),
		0,
		t.hwnd,
		0,
	)
	// MSDN 约定：菜单关闭后向宿主窗投递 WM_NULL，避免首次点击菜单外区域无法关闭。
	_, _, _ = procPostMessageW.Call(t.hwnd, wmNull, 0, 0)
	_, _, _ = procDestroyMenu.Call(menu)

	switch uint32(cmd) {
	case petTrayCmdShow:
		t.showPetWindow()
	case petTrayCmdHide:
		t.hidePetWindow()
	case petTrayCmdQuit:
		_, _, _ = procPostMessageW.Call(t.hwnd, wmClose, 0, 0)
	}
}
