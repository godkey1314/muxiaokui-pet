//go:build windows

package desktopshell

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

const (
	companionPanelWindowClass = "MuxiaokuiCompanionPanelWindow"
	companionPanelWindowTitle = "AI 桌宠 · 面板"
)

type companionPanelWindow struct {
	hwnd        uintptr
	chromium    *edge.Chromium
	webview     *edge.ICoreWebView2
	controller3 *edge.ICoreWebView2Controller3
	navReady    bool
	visible     bool
	inShow      bool
	destroying  bool

	activeKind string
	activeDir  string
	activeSide string
	preferSide string
	anchorY    *int
	logicalW   int
	logicalH   int
	seq        int
}

func buildPanelTargetURL(baseTargetURL string) (string, error) {
	trimmed := strings.TrimSpace(baseTargetURL)
	if !isLoopbackHTTPURL(trimmed) {
		return "", fmt.Errorf("invalid loopback base target url: %q", baseTargetURL)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("view", "panel")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func buildPanelInitScript() string {
	return `(() => {
		Object.defineProperty(window, "__MUXIAOKUI_DESKTOP__", {
			value: Object.freeze({ runtime: "webview2", aec3: true, mode: "pet", role: "panel", transparent: true, topmost: true }),
			writable: false,
			configurable: false,
		});
		window.open = () => null;
		document.addEventListener("click", (ev) => {
			const el = ev.target && typeof ev.target.closest === "function" ? ev.target.closest("a[href]") : null;
			if (!el) return;
			try {
				const u = new URL(el.href, window.location.href);
				if (u.protocol === "blob:") {
					if (u.origin === window.location.origin && el.hasAttribute("download") && el.target !== "_blank") {
						return;
					}
					ev.preventDefault();
					return;
				}
				const okProto = u.protocol === "http:" || u.protocol === "https:";
				const okHost = u.hostname === "127.0.0.1" || u.hostname === "localhost" || u.hostname === "::1" || u.hostname === "[::1]";
				if (!okProto || !okHost || el.target === "_blank") {
					ev.preventDefault();
				}
			} catch {
				ev.preventDefault();
			}
		}, true);
	})();`
}

func (a *desktopApp) isCompanionPanelOpen() bool {
	return a.panel != nil && a.panel.visible && a.panel.hwnd != 0
}

func (a *desktopApp) evalPanelNonFatal(script string) {
	if a.panel == nil || !a.panel.navReady || a.panel.webview == nil {
		return
	}
	err := a.panel.webview.ExecuteScript(script, nil)
	if err != nil && !errors.Is(err, windows.ERROR_IO_PENDING) && a.logger != nil {
		a.logger.Debug("non-fatal companion panel script evaluation failed", "error", err)
	}
}

func (a *desktopApp) releasePanelCOMRefs() {
	if a.panel == nil {
		return
	}
	if a.panel.webview != nil {
		a.panel.webview.Release()
		a.panel.webview = nil
	}
	if a.panel.controller3 != nil {
		_, _, _ = a.panel.controller3.Vtbl.Release.Call(uintptr(unsafe.Pointer(a.panel.controller3)))
		a.panel.controller3 = nil
	}
}

func (a *desktopApp) shutdownCompanionPanel() {
	if a.panel == nil {
		return
	}
	a.panel.destroying = true
	a.panel.navReady = false
	a.panel.visible = false
	a.releasePanelCOMRefs()
	if a.panel.chromium != nil {
		a.panel.chromium.ShuttingDown()
	}
	if a.panel.hwnd != 0 {
		hwnd := a.panel.hwnd
		a.panel.hwnd = 0
		_, _, _ = procDestroyWindow.Call(hwnd)
	}
}

func (a *desktopApp) shouldDismissTransientPanelOnDeactivate(activatedHwnd uintptr) bool {
	if !a.isCompanionPanelOpen() || a.panel.inShow || !isTransientCompanionPanelKind(a.panel.activeKind) {
		return false
	}
	ownPID := queryWindowPID(a.hwnd)
	if activatedHwnd != 0 && (activatedHwnd == a.hwnd || activatedHwnd == a.panel.hwnd || (ownPID != 0 && queryWindowPID(activatedHwnd) == ownPID)) {
		return false
	}
	var cursor winPoint
	var petRC winRect
	if r1, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor))); r1 != 0 {
		if r2, _, _ := procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&petRC))); r2 != 0 {
			insidePet := cursor.X >= petRC.Left && cursor.X < petRC.Right && cursor.Y >= petRC.Top && cursor.Y < petRC.Bottom
			if insidePet {
				clientPt := cursor
				if r3, _, _ := procScreenToClient.Call(a.hwnd, uintptr(unsafe.Pointer(&clientPt))); r3 != 0 {
					dpiScale := queryEffectiveScale(a.hwnd, a.controller3)
					rightCtrlHeld := a.presence.clickThroughLocked && isRightCtrlHeld()
					inter, _ := a.presence.evaluateInteract(
						true,
						clientPt,
						true,
						petRC.Right-petRC.Left,
						petRC.Bottom-petRC.Top,
						dpiScale,
						a.edge.peeking,
						rightCtrlHeld,
					)
					if inter {
						return false
					}
				}
			}
		}
	}
	return true
}

func (a *desktopApp) initCompanionPanelWindow(
	hInstance windows.Handle,
	baseTargetURL string,
	cfg desktopConfig,
	handler petBridgeHandler,
	onBrowserProcessExited func(),
) error {
	panelURL, err := buildPanelTargetURL(baseTargetURL)
	if err != nil {
		return err
	}
	p := &companionPanelWindow{
		logicalW: 280,
		logicalH: 320,
	}
	a.panel = p

	panelWndProc := syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
		switch msg {
		case wmEraseBkgnd:
			return 1
		case wmSize:
			if p.chromium != nil {
				p.chromium.Resize()
			}
			return 0
		case wmMove:
			if p.chromium != nil {
				_ = p.chromium.NotifyParentWindowPositionChanged()
			}
			return 0
		case wmActivate:
			if (wParam&0xFFFF) == waInactive && a.shouldDismissTransientPanelOnDeactivate(lParam) {
				a.closeCompanionPanel("blur")
			}
			return 0
		case wmDpiChanged:
			newDPI := wParam & 0xFFFF
			if newDPI >= 96 && newDPI <= 480 && p.logicalW > 0 && p.logicalH > 0 {
				scale := float64(newDPI) / 96.0
				nw := int32(math.Round(float64(p.logicalW) * scale))
				nh := int32(math.Round(float64(p.logicalH) * scale))
				_, _, _ = procSetWindowPos.Call(hwnd, 0, 0, 0, uintptr(nw), uintptr(nh), swpNoMove|swpNoZOrder|swpNoActivate)
				if p.chromium != nil {
					p.chromium.Resize()
				}
				return 0
			}
		case wmClose:
			if !p.destroying {
				a.closeCompanionPanel("close")
				return 0
			}
			_, _, _ = procDestroyWindow.Call(hwnd)
			return 0
		}
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	})

	classNamePtr, err := windows.UTF16PtrFromString(companionPanelWindowClass)
	if err != nil {
		return err
	}
	titlePtr, err := windows.UTF16PtrFromString(companionPanelWindowTitle)
	if err != nil {
		return err
	}
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	wc := wndClassExW{
		Size:      uint32(unsafe.Sizeof(wndClassExW{})),
		Style:     0,
		WndProc:   panelWndProc,
		Instance:  hInstance,
		Cursor:    windows.Handle(cursor),
		ClassName: classNamePtr,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	initScale := queryWindowDpiScale(a.hwnd)
	initW := int32(math.Round(float64(p.logicalW) * initScale))
	initH := int32(math.Round(float64(p.logicalH) * initScale))
	panelHwnd, _, createErr := procCreateWindowExW.Call(
		wsExTopmost|wsExLayered|wsExToolWindow,
		uintptr(unsafe.Pointer(classNamePtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		wsPopup|wsClipChildren,
		0,
		0,
		uintptr(initW),
		uintptr(initH),
		a.hwnd,
		0,
		uintptr(hInstance),
		0,
	)
	if panelHwnd == 0 {
		return fmt.Errorf("create companion panel window: %w", createErr)
	}
	p.hwnd = panelHwnd
	configureTransparentPetDWM(panelHwnd)

	cr := edge.NewChromium()
	cr.Debug = cfg.Debug
	cr.DataPath = cfg.ProfileDir
	cr.AdditionalBrowserArgs = buildWebView2BrowserArgs()
	cr.SetErrorCallback(func(cbErr error) {
		if a.logger != nil {
			a.logger.Error("companion panel webview2 error", "error", cbErr)
		}
	})
	if cfg.Spec.AllowMicrophone {
		cr.SetPermission(edge.CoreWebView2PermissionKindMicrophone, edge.CoreWebView2PermissionStateAllow)
	} else {
		cr.SetPermission(edge.CoreWebView2PermissionKindMicrophone, edge.CoreWebView2PermissionStateDeny)
	}
	cr.SetPermission(edge.CoreWebView2PermissionKindCamera, edge.CoreWebView2PermissionStateDeny)
	cr.SetPermission(edge.CoreWebView2PermissionKindGeolocation, edge.CoreWebView2PermissionStateDeny)
	cr.SetPermission(edge.CoreWebView2PermissionKindNotifications, edge.CoreWebView2PermissionStateDeny)
	cr.SetPermission(edge.CoreWebView2PermissionKindOtherSensors, edge.CoreWebView2PermissionStateDeny)
	cr.SetPermission(edge.CoreWebView2PermissionKindClipboardRead, edge.CoreWebView2PermissionStateDeny)

	cr.ProcessFailedCallback = func(_ *edge.ICoreWebView2, args *edge.ICoreWebView2ProcessFailedEventArgs) {
		p.navReady = false
		kind := -1
		if args != nil {
			if k, kErr := args.GetProcessFailedKind(); kErr == nil {
				kind = int(k)
			}
		}
		if a.logger != nil {
			a.logger.Error("companion panel webview2 process failed", "kind", kind)
		}
		switch kind {
		case 0:
			if onBrowserProcessExited != nil {
				onBrowserProcessExited()
			}
		case 1, 2:
			cr.Navigate(panelURL)
		}
	}
	cr.NavigationCompletedCallback = func(_ *edge.ICoreWebView2, _ *edge.ICoreWebView2NavigationCompletedEventArgs) {
		p.navReady = true
	}
	cr.WebResourceRequestedCallback = func(req *edge.ICoreWebView2WebResourceRequest, args *edge.ICoreWebView2WebResourceRequestedEventArgs) {
		uri, uErr := req.GetUri()
		if uErr != nil || !isLoopbackNavigationURI(uri) {
			if env := cr.Environment(); env != nil {
				if resp, rErr := env.CreateWebResourceResponse(nil, http.StatusForbidden, "Forbidden", "Content-Type: text/plain"); rErr == nil {
					_ = args.PutResponse(resp)
					resp.Release()
				}
			}
		}
	}
	wireBridgeMessageCallback(cr, cfg.Spec, baseTargetURL, a.logger, nil, handler)

	if !cr.Embed(panelHwnd) {
		return errors.New("embed companion panel webview2 failed")
	}
	p.chromium = cr
	if ctrl := cr.GetController(); ctrl != nil {
		if wv, wErr := ctrl.GetCoreWebView2(); wErr == nil && wv != nil {
			p.webview = wv
		}
		if ctrl3 := ctrl.GetICoreWebView2Controller3(); ctrl3 != nil {
			_ = ctrl3.PutShouldDetectMonitorScaleChanges(true)
			p.controller3 = ctrl3
		}
	}
	cr.SetBackgroundColour(0, 0, 0, 0)
	cr.AddWebResourceRequestedFilter("*", edge.COREWEBVIEW2_WEB_RESOURCE_CONTEXT_DOCUMENT)
	if settings, sErr := cr.GetSettings(); sErr == nil && settings != nil {
		defer settings.Release()
		_ = settings.PutIsStatusBarEnabled(false)
		_ = settings.PutIsZoomControlEnabled(false)
		_ = settings.PutAreDefaultContextMenusEnabled(cfg.Debug)
		_ = settings.PutAreDevToolsEnabled(cfg.Debug)
	}
	cr.Init(buildPanelInitScript())
	cr.Resize()
	cr.Navigate(panelURL)
	_ = cr.Show()
	return nil
}
