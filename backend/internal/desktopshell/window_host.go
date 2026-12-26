//go:build windows

package desktopshell

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

var errWebViewBrowserExited = errors.New("webview2 browser process exited")

type petBridgeAdapter struct {
	app               *desktopApp
	onOpenLogs        func()
	onRequestQuit     func()
	onOpenExternalURL func(string)
}

func (p petBridgeAdapter) setHitRects(rects []hitRect, lockExpand bool, vb *PetVisualBounds) {
	p.app.setHitRects(rects, lockExpand, vb)
}

func (p petBridgeAdapter) startDrag() {
	p.app.startDrag()
}

func (p petBridgeAdapter) setTopmost(topmost bool) {
	p.app.setTopmost(topmost)
}

func (p petBridgeAdapter) setEdgeHabits(edgeSnap, edgePeek *bool) {
	p.app.setEdgeHabits(edgeSnap, edgePeek)
}

func (p petBridgeAdapter) setShellBehaviors(fullscreenFade, clickThroughLock *bool) {
	p.app.setShellBehaviors(fullscreenFade, clickThroughLock)
}

func (p petBridgeAdapter) openCompanionPanel(req PanelOpenRequest) {
	p.app.openCompanionPanel(req)
}

func (p petBridgeAdapter) resizeCompanionPanel(logicalW, logicalH, seq int) {
	p.app.resizeCompanionPanel(logicalW, logicalH, seq)
}

func (p petBridgeAdapter) closeCompanionPanel(seq int) {
	p.app.closeCompanionPanelFromBridge(seq)
}

func (p petBridgeAdapter) setStageSize(logicalW, logicalH int) {
	p.app.setStageSize(logicalW, logicalH)
}

func (p petBridgeAdapter) setChaseMode(enabled bool, sessionID string, speedLogical, catchRadiusLogical float64, cursorImageRel string) {
	p.app.setChaseMode(enabled, sessionID, speedLogical, catchRadiusLogical, cursorImageRel)
}

func (p petBridgeAdapter) setMoveMode(enabled bool, cfg PetMoveConfig) {
	p.app.setMoveMode(enabled, cfg)
}

func (p petBridgeAdapter) openLogs() {
	if p.onOpenLogs != nil {
		p.onOpenLogs()
	}
}

func (p petBridgeAdapter) openExternalURL(rawURL string) {
	if p.onOpenExternalURL != nil {
		p.onOpenExternalURL(rawURL)
	}
}

func (p petBridgeAdapter) requestQuit() {
	if p.onRequestQuit != nil {
		p.onRequestQuit()
	}
}

func runDesktopWindow(targetURL string, cfg desktopConfig, logger *slog.Logger, onFatalCleanup func()) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Initialize OLE STA before WebView2 creation so drag-and-drop, clipboard, and native file dialogs work reliably.
	if hr, _, _ := procOleInitialize.Call(0); hr == 0 || hr == 1 {
		defer procOleUninitialize.Call()
	}

	spec := cfg.Spec
	wvVer, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	if err != nil || strings.TrimSpace(wvVer) == "" {
		return errors.New("未检测到 Microsoft Edge WebView2 Runtime，请安装 Evergreen WebView2 Runtime 后重新启动")
	}
	logger.Info("webview2 runtime detected", "mode", spec.Mode, "version", wvVer)

	enableDPIAwareness()

	if err := os.MkdirAll(cfg.ProfileDir, 0o755); err != nil {
		return fmt.Errorf("create webview2 profile dir: %w", err)
	}

	var bgWG sync.WaitGroup
	defer bgWG.Wait()
	winCtx, winCancel := context.WithCancel(context.Background())
	defer winCancel()

	app := newDesktopApp(cfg, logger)

	wndProc := syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
		switch msg {
		case wmEraseBkgnd:
			if app != nil && app.transparentPet {
				return 1
			}
		case wmTimer:
			if app != nil && wParam == petPollTimerID {
				app.onPetPollTick()
				return 0
			}
		case petTrayCallbackMessage:
			if app != nil && app.tray != nil {
				app.tray.handleMouse(lParam)
			}
			return 0
		case wmSize:
			if app != nil && app.chromium != nil {
				app.chromium.Resize()
			}
			return 0
		case wmMove:
			if app != nil {
				if app.chromium != nil {
					_ = app.chromium.NotifyParentWindowPositionChanged()
				}
				if !app.motion.dragging && app.isCompanionPanelOpen() {
					app.reanchorCompanionPanelToPet()
				}
			}
			return 0
		case wmDpiChanged:
			if app != nil && app.transparentPet {
				if app.handleDpiChanged(hwnd, wParam, lParam) {
					return 0
				}
			}
			ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
			if app != nil && app.chromium != nil {
				app.chromium.Resize()
				app.syncViewportMetrics()
			}
			return ret
		case wmClose:
			winCancel()
			if app != nil {
				app.navReady = false
				app.tray.remove()
				if app.transparentPet {
					_, _, _ = procKillTimer.Call(hwnd, petPollTimerID)
				}
				app.shutdownCompanionPanel()
				app.releaseCOMRefs()
				if app.chromium != nil {
					app.chromium.ShuttingDown()
				}
			}
			_, _, _ = procDestroyWindow.Call(hwnd)
			return 0
		case wmDestroy:
			_, _, _ = procPostQuitMessage.Call(0)
			return 0
		case wmShowWindow:
			// 外部 ShowWindow/Restore（再次双击桌宠 exe、管理端唤起等）需要把隐藏态与轮询计时器一并恢复。
			if app != nil && app.hidden && wParam != 0 {
				app.resumePetAfterExternalShow()
			}
		}
		if app != nil && app.tray != nil && app.tray.isTaskbarCreated(msg) {
			app.tray.reAdd()
			return 0
		}
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	})

	classNamePtr, err := windows.UTF16PtrFromString(spec.WindowClass)
	if err != nil {
		return err
	}
	titlePtr, err := windows.UTF16PtrFromString(spec.WindowTitle)
	if err != nil {
		return err
	}

	var hInstance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &hInstance); err != nil {
		return fmt.Errorf("get module handle: %w", err)
	}
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	appIcon, appIconSmall := loadAppIcon(hInstance)

	var bgBrush uintptr
	if !spec.TransparentPet {
		bgBrush, _, _ = procCreateSolidBrush.Call(spec.BgColorRef)
		if bgBrush != 0 {
			defer procDeleteObject.Call(bgBrush)
		}
	}

	wcStyle := uint32(csHRedraw | csVRedraw)
	if spec.TransparentPet {
		wcStyle = 0
	}
	wc := wndClassExW{
		Size:       uint32(unsafe.Sizeof(wndClassExW{})),
		Style:      wcStyle,
		WndProc:    wndProc,
		Instance:   hInstance,
		Icon:       appIcon,
		Cursor:     windows.Handle(cursor),
		Background: windows.Handle(bgBrush),
		ClassName:  classNamePtr,
		IconSm:     appIconSmall,
	}
	if atom, _, regErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		return fmt.Errorf("register window class: %w", regErr)
	}

	var dwExStyle uintptr
	var dwStyle uintptr
	var posX, posY, winW, winH int32
	if spec.TransparentPet {
		dwExStyle = wsExTopmost | wsExLayered | wsExToolWindow
		dwStyle = wsPopup | wsClipChildren
		work := queryPrimaryWorkArea()
		posX, posY, winW, winH = computePetAnchorRect(int(work.Left), int(work.Top), int(work.Right), int(work.Bottom), spec.DefaultWidth, spec.DefaultHeight, 1.0)
	} else {
		dwExStyle = 0
		dwStyle = wsOverlappedWindow | wsClipChildren
		screenW, _, _ := procGetSystemMetrics.Call(smCxScreen)
		screenH, _, _ := procGetSystemMetrics.Call(smCyScreen)
		posX, posY, winW, winH = computeWindowRect(int(screenW), int(screenH), spec.DefaultWidth, spec.DefaultHeight)
	}

	// Keep window hidden until WebView2 Embed finishes so early close cannot race with nil webview initialization.
	hwnd, _, createErr := procCreateWindowExW.Call(
		dwExStyle,
		uintptr(unsafe.Pointer(classNamePtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		dwStyle,
		uintptr(posX),
		uintptr(posY),
		uintptr(winW),
		uintptr(winH),
		0,
		0,
		uintptr(hInstance),
		0,
	)
	if hwnd == 0 {
		return fmt.Errorf("create desktop window: %w", createErr)
	}
	app.hwnd = hwnd

	if spec.TransparentPet {
		// Re-anchor cleanly using actual monitor DPI once HWND exists and sync clamped logical size.
		initScale := queryWindowDpiScale(hwnd)
		actualW, actualH := winW, winH
		if initScale > 1.01 {
			work := queryPrimaryWorkArea()
			rx, ry, rw, rh := computePetAnchorRect(int(work.Left), int(work.Top), int(work.Right), int(work.Bottom), spec.DefaultWidth, spec.DefaultHeight, initScale)
			actualW, actualH = rw, rh
			_, _, _ = procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(rx), uintptr(ry), uintptr(rw), uintptr(rh), swpNoActivate|swpFrameChanged)
		}
		initRec := ReconcileDpiClampedLogicalSize(actualW, actualH, spec.DefaultWidth, spec.DefaultHeight, initScale)
		app.layout.baseLogicalW = initRec.BaseLogicalW
		app.layout.baseLogicalH = initRec.BaseLogicalH
		configureTransparentPetDWM(hwnd)
		_ = os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", "0")
	}

	cr := edge.NewChromium()
	cr.Debug = cfg.Debug
	cr.DataPath = cfg.ProfileDir
	cr.AdditionalBrowserArgs = buildWebView2BrowserArgs()
	cr.SetErrorCallback(func(cbErr error) {
		logger.Error("webview2 runtime error", "mode", spec.Mode, "error", cbErr)
		if onFatalCleanup != nil {
			onFatalCleanup()
		}
		app.tray.remove()
		showErrorDialog(spec.WindowTitle, "桌面视图运行异常：\n"+cbErr.Error())
		os.Exit(1)
	})

	if spec.AllowMicrophone {
		cr.SetPermission(edge.CoreWebView2PermissionKindMicrophone, edge.CoreWebView2PermissionStateAllow)
	} else {
		cr.SetPermission(edge.CoreWebView2PermissionKindMicrophone, edge.CoreWebView2PermissionStateDeny)
	}
	cr.SetPermission(edge.CoreWebView2PermissionKindCamera, edge.CoreWebView2PermissionStateDeny)
	cr.SetPermission(edge.CoreWebView2PermissionKindGeolocation, edge.CoreWebView2PermissionStateDeny)
	cr.SetPermission(edge.CoreWebView2PermissionKindNotifications, edge.CoreWebView2PermissionStateDeny)
	cr.SetPermission(edge.CoreWebView2PermissionKindOtherSensors, edge.CoreWebView2PermissionStateDeny)
	cr.SetPermission(edge.CoreWebView2PermissionKindClipboardRead, edge.CoreWebView2PermissionStateDeny)

	browserProcessExited := false
	cr.ProcessFailedCallback = func(_ *edge.ICoreWebView2, args *edge.ICoreWebView2ProcessFailedEventArgs) {
		app.navReady = false
		kind := -1
		if args != nil {
			if k, kErr := args.GetProcessFailedKind(); kErr == nil {
				kind = int(k)
			}
		}
		logger.Error("webview2 browser/renderer process failed", "mode", spec.Mode, "kind", kind)
		switch kind {
		case 0:
			// COREWEBVIEW2_PROCESS_FAILED_KIND_BROWSER_PROCESS_EXITED: controller is permanently dead.
			// Close the dead transparent ghost window immediately so Run() can self-relaunch cleanly.
			browserProcessExited = true
			_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
		case 1, 2:
			// Renderer exited or became unresponsive: recover in-place by re-navigating.
			app.stopChase(false)
			app.stopMove(false, true)
			app.stopAir(false)
			cr.Navigate(targetURL)
		}
	}

	cr.NavigationCompletedCallback = func(_ *edge.ICoreWebView2, _ *edge.ICoreWebView2NavigationCompletedEventArgs) {
		app.navReady = true
		app.stopChase(false)
		app.stopMove(false, true)
		app.stopAir(false)
		app.edge.invalidateSync()
		app.presence.invalidateShellStatus()
		if app.isCompanionPanelOpen() {
			app.closeCompanionPanel("reload")
		}
	}

	// Restrict top-level documents strictly to loopback origins so microphone permission and bridge cannot leak.
	cr.WebResourceRequestedCallback = func(req *edge.ICoreWebView2WebResourceRequest, args *edge.ICoreWebView2WebResourceRequestedEventArgs) {
		uri, uErr := req.GetUri()
		if uErr != nil || !isLoopbackNavigationURI(uri) {
			logger.Warn("blocked non-loopback document navigation in desktop shell", "mode", spec.Mode, "uri", uri)
			if env := cr.Environment(); env != nil {
				if resp, rErr := env.CreateWebResourceResponse(nil, http.StatusForbidden, "Forbidden", "Content-Type: text/plain"); rErr == nil {
					_ = args.PutResponse(resp)
					resp.Release()
				}
			}
		}
	}

	var openLogsMu sync.Mutex
	var lastOpenLogs time.Time
	bridgeAdapter := petBridgeAdapter{
		app: app,
		onOpenLogs: func() {
			if winCtx.Err() != nil {
				return
			}
			openLogsMu.Lock()
			if time.Since(lastOpenLogs) < openLogsDebounce {
				openLogsMu.Unlock()
				return
			}
			lastOpenLogs = time.Now()
			openLogsMu.Unlock()
			bgWG.Add(1)
			go func() {
				defer bgWG.Done()
				openLogsDirectory(winCtx, cfg.BaseDir, logger)
			}()
		},
		onRequestQuit: func() {
			_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
		},
		onOpenExternalURL: func(rawURL string) {
			bgWG.Add(1)
			go func() {
				defer bgWG.Done()
				openExternalURL(winCtx, rawURL, logger)
			}()
		},
	}
	wireBridgeMessageCallback(
		cr,
		spec,
		targetURL,
		logger,
		func() {
			bgWG.Add(1)
			go func() {
				defer bgWG.Done()
				launchSiblingPlayer(winCtx, cfg, logger)
			}()
		},
		bridgeAdapter,
	)

	if !cr.Embed(hwnd) {
		return errors.New("初始化 Edge WebView2 桌面视图失败")
	}
	app.chromium = cr
	defer app.releaseCOMRefs()
	if ctrl := cr.GetController(); ctrl != nil {
		if wv, wErr := ctrl.GetCoreWebView2(); wErr == nil && wv != nil {
			app.webview = wv
		}
		if ctrl3 := ctrl.GetICoreWebView2Controller3(); ctrl3 != nil {
			// Re-enable WebView2 automatic monitor DPI scale tracking (go-webview2 disables it during Embed)
			// so multi-monitor drags keep DOM CSS coordinates synchronized with GetRasterizationScale().
			_ = ctrl3.PutShouldDetectMonitorScaleChanges(true)
			app.controller3 = ctrl3
			app.layout.lastSyncedScale = queryEffectiveScale(hwnd, ctrl3)
		}
	}

	cr.SetBackgroundColour(spec.BgR, spec.BgG, spec.BgB, spec.BgA)
	cr.AddWebResourceRequestedFilter("*", edge.COREWEBVIEW2_WEB_RESOURCE_CONTEXT_DOCUMENT)
	if settings, sErr := cr.GetSettings(); sErr == nil && settings != nil {
		defer settings.Release()
		_ = settings.PutIsStatusBarEnabled(false)
		_ = settings.PutIsZoomControlEnabled(false)
		_ = settings.PutAreDefaultContextMenusEnabled(cfg.Debug)
		_ = settings.PutAreDevToolsEnabled(cfg.Debug)
	}
	cr.Init(buildInitScript(spec))
	cr.Resize()
	cr.Navigate(targetURL)
	_ = cr.Show()
	cr.Focus()

	if spec.TransparentPet {
		if err := app.initCompanionPanelWindow(hInstance, targetURL, cfg, bridgeAdapter, func() {
			browserProcessExited = true
			_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
		}); err != nil {
			return fmt.Errorf("初始化桌宠伴随面板窗口失败: %w", err)
		}
		// 托盘图标在 WebView2/伴随面板初始化成功后再注册，避免初始化失败退出时在通知栏残留幽灵图标。
		trayIcon := appIconSmall
		if trayIcon == 0 {
			trayIcon = appIcon
		}
		app.tray = newPetTray(hwnd, trayIcon, spec.WindowTitle, petTrayCallbacks{
			onShow:   app.revealPetWindow,
			onHide:   app.hidePetWindow,
			isHidden: app.isPetHidden,
		}, logger)
		if tErr := app.tray.add(); tErr != nil && logger != nil {
			logger.Warn("failed to add notification area icon", "mode", spec.Mode, "error", tErr)
		}
	}

	_, _, _ = procShowWindow.Call(hwnd, swShow)
	_, _, _ = procUpdateWindow.Call(hwnd)

	if spec.TransparentPet {
		_, _, _ = procSetTimer.Call(hwnd, petPollTimerID, petPollIntervalMs, 0)
	}

	var msg winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	if browserProcessExited {
		return errWebViewBrowserExited
	}
	return nil
}
