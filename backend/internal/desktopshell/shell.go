//go:build windows

package desktopshell

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"

	"muxiaokui-companion/internal/buildinfo"
)

const (
	petEvalWarnInterval = 5 * time.Second
	crashRestartEnvKey  = "MUXIAOKUI_CRASH_RESTART_AT"
)

type desktopApp struct {
	hwnd           uintptr
	chromium       *edge.Chromium
	webview        *edge.ICoreWebView2
	controller3    *edge.ICoreWebView2Controller3
	logger         *slog.Logger
	baseDir        string
	transparentPet bool
	navReady       bool
	lastEvalWarn   time.Time

	panel    *companionPanelWindow
	tray     *petTray
	hidden   bool
	layout   petStageLayout
	presence petPresenceState
	edge     petEdgeState
	motion   petMotionState
}

func newDesktopApp(cfg desktopConfig, logger *slog.Logger) *desktopApp {
	spec := cfg.Spec
	defaultHabits := DefaultEdgeHabitsConfig()
	defaultBehaviors := DefaultShellBehaviorsConfig()
	nowInit := time.Now()
	return &desktopApp{
		logger:         logger,
		baseDir:        cfg.BaseDir,
		transparentPet: spec.TransparentPet,
		layout:         newPetStageLayout(spec.DefaultWidth, spec.DefaultHeight),
		presence:       newPetPresenceState(defaultBehaviors.FullscreenFadeEnabled, defaultBehaviors.ClickThroughLocked),
		edge:           newPetEdgeState(defaultHabits.EdgeSnapEnabled, defaultHabits.EdgePeekEnabled, spec.TransparentPet, nowInit),
		motion:         newPetMotionState(spec.TransparentPet),
	}
}

func (a *desktopApp) evalNonFatal(script string) {
	if !a.navReady || a.webview == nil {
		return
	}
	err := a.webview.ExecuteScript(script, nil)
	if err != nil && !errors.Is(err, windows.ERROR_IO_PENDING) {
		if a.logger != nil && time.Since(a.lastEvalWarn) >= petEvalWarnInterval {
			a.lastEvalWarn = time.Now()
			a.logger.Warn("non-fatal pet script evaluation failed", "error", err)
		}
	}
}

func (a *desktopApp) releaseCOMRefs() {
	a.stopChase(false)
	a.releasePanelCOMRefs()
	if a.motion.toyCursor != nil {
		a.motion.toyCursor.Destroy()
	}
	if a.webview != nil {
		a.webview.Release()
		a.webview = nil
	}
	if a.controller3 != nil {
		_, _, _ = a.controller3.Vtbl.Release.Call(uintptr(unsafe.Pointer(a.controller3)))
		a.controller3 = nil
	}
}

func (a *desktopApp) emitPhysicsEvent(ev PhysicsEvent) {
	if !a.navReady || a.webview == nil {
		return
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	a.evalNonFatal("window.__muxiaokuiPetPhysics&&window.__muxiaokuiPetPhysics(" + string(raw) + ");")
}

func (a *desktopApp) moveWindowAndUpdateRect(rc *winRect, nextX, nextY int32) {
	if a.hwnd == 0 || rc == nil || (nextX == rc.Left && nextY == rc.Top) {
		return
	}
	_, _, _ = procSetWindowPos.Call(
		a.hwnd,
		0,
		uintptr(nextX),
		uintptr(nextY),
		0,
		0,
		swpNoSize|swpNoZOrder|swpNoActivate,
	)
	dx := nextX - rc.Left
	dy := nextY - rc.Top
	rc.Left = nextX
	rc.Right += dx
	rc.Top = nextY
	rc.Bottom += dy
}

func (a *desktopApp) setTopmost(topmost bool) {
	if a.hwnd == 0 {
		return
	}
	insertAfter := hwndNoTopmost
	if topmost {
		insertAfter = hwndTopmost
	}
	_, _, _ = procSetWindowPos.Call(a.hwnd, insertAfter, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	if a.panel != nil && a.panel.hwnd != 0 {
		_, _, _ = procSetWindowPos.Call(a.panel.hwnd, insertAfter, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}
}

type bestEffortWriter struct {
	primary   io.Writer
	secondary io.Writer
}

func (w bestEffortWriter) Write(p []byte) (int, error) {
	n, err := w.primary.Write(p)
	if w.secondary != nil {
		_, _ = w.secondary.Write(p)
	}
	return n, err
}

func setupDesktopLogger(baseDir, logFilename string) (*slog.Logger, func()) {
	logDir := filepath.Join(baseDir, ".runtime", "logs")
	_ = os.MkdirAll(logDir, 0o755)
	logPath := filepath.Join(logDir, logFilename)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})), func() {}
	}
	w := bestEffortWriter{primary: f, secondary: os.Stderr}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo})), func() {
		_ = f.Close()
	}
}

// Run executes the Windows WebView2 desktop shell for the given launch mode.
func Run(mode LaunchMode) {
	spec := specForMode(mode)
	fs := flag.NewFlagSet(string(mode), flag.ExitOnError)
	showVersion := fs.Bool("version", false, "print build version information and exit")
	checkRuntime := fs.Bool("check-runtime", false, "verify WebView2 runtime, shared backend attach, route contracts, and exit cleanly")
	_ = fs.Parse(os.Args[1:])
	if *showVersion {
		writeCLILine(buildinfo.Current().String() + "\n")
		return
	}

	exePath, err := os.Executable()
	if err != nil {
		exePath = "."
	}
	baseDir := resolveBaseDir(exePath, os.Getenv("MUXIAOKUI_BASE_DIR"))
	debugEnabled := isTruthyEnv(spec.DebugEnv)
	if !debugEnabled && spec.Mode == ModeStudio {
		debugEnabled = isTruthyEnv("MUXIAOKUI_DESKTOP_DEBUG")
	}

	cfg := desktopConfig{
		Spec:          spec,
		ExePath:       exePath,
		BaseDir:       baseDir,
		ServerBinary:  resolveServerBinary(exePath, baseDir, os.Getenv("MUXIAOKUI_SERVER_BIN")),
		DesktopBinary: resolveDesktopBinary(exePath, baseDir),
		PlayerDistDir: resolvePlayerDistDir(exePath, baseDir, os.Getenv("PLAYER_DIST_DIR")),
		StudioDistDir: resolveStudioDistDir(exePath, baseDir, os.Getenv("STUDIO_DIST_DIR")),
		ProfileDir:    filepath.Join(baseDir, ".runtime", spec.ProfileSubdir),
		ExternalURL:   strings.TrimSpace(os.Getenv(spec.ExternalURLEnv)),
		Debug:         debugEnabled,
	}
	cfg.EnableStudio = fileExists(filepath.Join(cfg.StudioDistDir, "index.html"))

	logger, closeLog := setupDesktopLogger(baseDir, spec.LogFilename)
	defer closeLog()

	if *checkRuntime {
		cfg.LeaseGrace = checkRuntimeLeaseGrace
		if err := runRuntimeCheck(cfg, logger); err != nil {
			logger.Error("desktop runtime check failed", "mode", spec.Mode, "error", err)
			os.Exit(1)
		}
		return
	}

	// Avoid spawning duplicate windows/backends of the same app when double-clicked twice.
	if cfg.ExternalURL == "" && focusExistingWindow(spec.WindowClass) {
		logger.Info("brought existing window to foreground", "mode", spec.Mode)
		return
	}

	targetURL := cfg.ExternalURL
	var attached *backendHandle
	if targetURL != "" {
		if !isLoopbackHTTPURL(targetURL) {
			err := fmt.Errorf("仅允许连接本机 HTTP/HTTPS 回环地址：%s", targetURL)
			logger.Error("invalid desktop target url", "mode", spec.Mode, "error", err)
			showErrorDialog(spec.WindowTitle, err.Error())
			os.Exit(1)
		}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), serverStartTimeout+5*time.Second)
		backend, startErr := ensureBackend(ctx, cfg, logger)
		cancel()
		if startErr != nil {
			logger.Error("failed to attach companion desktop backend", "mode", spec.Mode, "error", startErr)
			showErrorDialog(spec.WindowTitle, "启动本地伴侣服务失败：\n"+startErr.Error())
			os.Exit(1)
		}
		attached = backend
		defer attached.Close()
		targetURL = backend.baseURL + spec.StartPath
	}

	if err := runDesktopWindow(targetURL, cfg, logger, func() {
		if attached != nil {
			attached.Close()
		}
	}); err != nil {
		if errors.Is(err, errWebViewBrowserExited) {
			nowSec := time.Now().Unix()
			prevSec, _ := strconv.ParseInt(strings.TrimSpace(os.Getenv(crashRestartEnvKey)), 10, 64)
			if prevSec == 0 || nowSec-prevSec >= 30 {
				logger.Warn("relaunching desktop shell after webview2 browser process exit", "mode", spec.Mode, "exe", exePath)
				cmd := exec.Command(exePath)
				cmd.Dir = filepath.Dir(exePath)
				cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d", crashRestartEnvKey, nowSec))
				if startErr := cmd.Start(); startErr != nil {
					logger.Error("relaunch after webview2 browser crash failed", "mode", spec.Mode, "error", startErr)
				}
			} else {
				logger.Error("skipping auto-relaunch due to repeated webview2 browser crash within 30s", "mode", spec.Mode)
			}
			return
		}
		logger.Error("desktop window exited with error", "mode", spec.Mode, "error", err)
		showErrorDialog(spec.WindowTitle, "桌面端运行失败：\n"+err.Error())
		if attached != nil {
			attached.Close()
		}
		os.Exit(1)
	}
}

// writeCLILine writes CLI output for -H=windowsgui executables so both redirected pipes and
// interactive terminals (via AttachConsole + CONOUT$) receive --version output.
func writeCLILine(line string) {
	if ft, err := windows.GetFileType(windows.Handle(os.Stdout.Fd())); err == nil && ft != windows.FILE_TYPE_UNKNOWN {
		if _, wErr := os.Stdout.WriteString(line); wErr == nil {
			return
		}
	}
	const attachParentProcess = ^uintptr(0) // ATTACH_PARENT_PROCESS (-1)
	procAttachConsole := windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")
	if r1, _, _ := procAttachConsole.Call(attachParentProcess); r1 != 0 {
		if conOut, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			_, _ = conOut.WriteString(line)
			_ = conOut.Close()
			return
		}
	}
	_, _ = os.Stdout.WriteString(line)
}
