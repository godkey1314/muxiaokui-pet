//go:build windows

package desktopshell

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/lifecycle"
)

// LaunchMode selects whether the native WebView2 shell launches the release-isolated Live2D Player
// or the Studio management console.
type LaunchMode string

const (
	ModePlayer LaunchMode = "player"
	ModeStudio LaunchMode = "studio"
)

const (
	serverStartTimeout = 20 * time.Second
	healthPollInterval = 40 * time.Millisecond

	// checkRuntimeLeaseGrace lets a backend spawned by --check-runtime retire quickly after the check.
	checkRuntimeLeaseGrace = 300 * time.Millisecond
)

type modeSpec struct {
	Mode                  LaunchMode
	WindowTitle           string
	WindowClass           string
	DefaultWidth          int
	DefaultHeight         int
	TransparentPet        bool
	ProfileSubdir         string
	LogFilename           string
	StartPath             string
	AllowMicrophone       bool
	AllowOpenPlayerBridge bool
	AllowPetBridge        bool
	ExternalURLEnv        string
	DebugEnv              string
	BgR, BgG, BgB, BgA    uint8
	BgColorRef            uintptr
}

func specForMode(mode LaunchMode) modeSpec {
	if mode == ModeStudio {
		return modeSpec{
			Mode:                  ModeStudio,
			WindowTitle:           "AI 桌宠 Studio · 管理控制台",
			WindowClass:           "MuxiaokuiCompanionStudioWindow",
			DefaultWidth:          1440,
			DefaultHeight:         900,
			TransparentPet:        false,
			ProfileSubdir:         "webview2-studio-profile",
			LogFilename:           "studio.log",
			StartPath:             "/studio/",
			AllowMicrophone:       false,
			AllowOpenPlayerBridge: true,
			AllowPetBridge:        false,
			ExternalURLEnv:        "MUXIAOKUI_STUDIO_URL",
			DebugEnv:              "MUXIAOKUI_STUDIO_DEBUG",
			BgR:                   18,
			BgG:                   19,
			BgB:                   26,
			BgA:                   255,
			BgColorRef:            0x001A1312, // COLORREF 0x00BBGGRR
		}
	}
	return modeSpec{
		Mode:                  ModePlayer,
		WindowTitle:           "AI 桌宠",
		WindowClass:           "MuxiaokuiCompanionDesktopWindow",
		DefaultWidth:          460,
		DefaultHeight:         620,
		TransparentPet:        true,
		ProfileSubdir:         "webview2-profile",
		LogFilename:           "desktop.log",
		StartPath:             "/",
		AllowMicrophone:       true,
		AllowOpenPlayerBridge: false,
		AllowPetBridge:        true,
		ExternalURLEnv:        "MUXIAOKUI_DESKTOP_URL",
		DebugEnv:              "MUXIAOKUI_DESKTOP_DEBUG",
		BgR:                   0,
		BgG:                   0,
		BgB:                   0,
		BgA:                   0,
		BgColorRef:            0,
	}
}

type desktopConfig struct {
	Spec          modeSpec
	ExePath       string
	BaseDir       string
	ServerBinary  string
	DesktopBinary string
	PlayerDistDir string
	StudioDistDir string
	ProfileDir    string
	ExternalURL   string
	Debug         bool
	// EnableStudio is decided by layout: Studio is served only when its static build ships next to the
	// executables, so a distributed Player package (no studio-dist) can never expose Studio.
	EnableStudio bool
	// LeaseGrace overrides how long the shared backend lingers after the last frontend leaves (0 = default).
	LeaseGrace time.Duration
}

// buildWebView2BrowserArgs returns Chromium flags enabling native WebRTC AEC3,
// user-gesture-free audio playback for streaming TTS, and disabling media-key hijacking.
func buildWebView2BrowserArgs() []string {
	return []string{
		"--autoplay-policy=no-user-gesture-required",
		"--enable-features=ChromeWideEchoCancellation,WebRtcAllowInputVolumeAdjustment",
		"--disable-features=HardwareMediaKeyHandling",
	}
}

func resolveBaseDir(exePath, override string) string {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		if abs, err := filepath.Abs(trimmed); err == nil {
			return abs
		}
		return trimmed
	}
	exeDir := filepath.Dir(exePath)
	if strings.EqualFold(filepath.Base(exeDir), "dist") {
		parent := filepath.Dir(exeDir)
		if dirExists(filepath.Join(parent, "packs")) || dirExists(filepath.Join(parent, "live2d")) || dirExists(filepath.Join(parent, "frontend")) {
			return parent
		}
	}
	return exeDir
}

func resolveServerBinary(exePath, baseDir, override string) string {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return trimmed
	}
	exeDir := filepath.Dir(exePath)
	candidates := []string{
		filepath.Join(exeDir, "app", "muxiaokui-server.exe"),
		filepath.Join(exeDir, "muxiaokui-server.exe"),
		filepath.Join(baseDir, "app", "muxiaokui-server.exe"),
		filepath.Join(baseDir, "dist", "muxiaokui-server.exe"),
		filepath.Join(baseDir, "muxiaokui-server.exe"),
	}
	for _, p := range candidates {
		if fileExists(p) {
			return p
		}
	}
	return candidates[0]
}

func resolveDesktopBinary(exePath, baseDir string) string {
	exeDir := filepath.Dir(exePath)
	candidates := []string{
		filepath.Join(exeDir, "沐小葵桌宠.exe"),
		filepath.Join(exeDir, "muxiaokui-desktop.exe"),
		filepath.Join(baseDir, "沐小葵桌宠.exe"),
		filepath.Join(baseDir, "dist", "muxiaokui-desktop.exe"),
		filepath.Join(baseDir, "muxiaokui-desktop.exe"),
	}
	for _, p := range candidates {
		if fileExists(p) {
			return p
		}
	}
	return candidates[0]
}

func resolvePlayerDistDir(exePath, baseDir, override string) string {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return trimmed
	}
	exeDir := filepath.Dir(exePath)
	candidates := []string{
		filepath.Join(exeDir, "app", "player-dist"),
		filepath.Join(exeDir, "player-dist"),
		filepath.Join(baseDir, "app", "player-dist"),
		filepath.Join(baseDir, "frontend", "apps", "player", "dist"),
		filepath.Join(baseDir, "player-dist"),
		filepath.Join(baseDir, "web", "player"),
	}
	for _, p := range candidates {
		if fileExists(filepath.Join(p, "index.html")) {
			return p
		}
	}
	return candidates[0]
}

func resolveStudioDistDir(exePath, baseDir, override string) string {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return trimmed
	}
	exeDir := filepath.Dir(exePath)
	candidates := []string{
		filepath.Join(exeDir, "app", "studio-dist"),
		filepath.Join(exeDir, "studio-dist"),
		filepath.Join(baseDir, "app", "studio-dist"),
		filepath.Join(baseDir, "frontend", "apps", "studio", "dist"),
		filepath.Join(baseDir, "studio-dist"),
		filepath.Join(baseDir, "web", "studio"),
	}
	for _, p := range candidates {
		if fileExists(filepath.Join(p, "index.html")) {
			return p
		}
	}
	return candidates[0]
}

func resolveLogsDirectory(baseDir string) (string, error) {
	trimmed := strings.TrimSpace(baseDir)
	if trimmed == "" {
		return "", errors.New("empty base directory")
	}
	absBase, err := filepath.Abs(filepath.Clean(trimmed))
	if err != nil {
		return "", fmt.Errorf("resolve base directory: %w", err)
	}
	return filepath.Join(absBase, ".runtime", "logs"), nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isTruthyEnv(key string) bool {
	val := strings.TrimSpace(os.Getenv(key))
	return strings.EqualFold(val, "true") || val == "1"
}

// buildBackendEnv filters out conflicting inherited keys case-insensitively before injecting
// layout-authoritative values so the shared backend can never inherit a stale ENABLE_STUDIO or STUDIO_DIST_DIR.
func buildBackendEnv(baseEnv []string, cfg desktopConfig) []string {
	managedKeys := map[string]struct{}{
		"ENABLE_STUDIO":         {},
		"SERVER_ADDR":           {},
		lifecycle.EnvLeaseMode:  {},
		lifecycle.EnvLeaseGrace: {},
		"PLAYER_DIST_DIR":       {},
		"STUDIO_DIST_DIR":       {},
		"DATA_DIR":              {},
		"RUNTIME_DIR":           {},
		"DSH_HOME":              {},
		"PACKS_DIR":             {},
		"LIVE2D_DIR":            {},
		"PET_ASSETS_DIR":        {},
		"MINIGAMES_DIR":         {},
		"DEFAULTS_DIR":          {},
		"MODELS_DIR":            {},
	}
	out := make([]string, 0, len(baseEnv)+len(managedKeys))
	for _, kv := range baseEnv {
		if k, _, ok := strings.Cut(kv, "="); ok {
			if _, drop := managedKeys[strings.ToUpper(strings.TrimSpace(k))]; drop {
				continue
			}
		}
		out = append(out, kv)
	}

	enableStudioVal := "false"
	if cfg.EnableStudio {
		enableStudioVal = "true"
	}
	out = append(out,
		"ENABLE_STUDIO="+enableStudioVal,
		"SERVER_ADDR=127.0.0.1:0",
		lifecycle.EnvLeaseMode+"=1",
		"DATA_DIR="+filepath.Join(cfg.BaseDir, "data"),
		"RUNTIME_DIR="+filepath.Join(cfg.BaseDir, ".runtime"),
		"DSH_HOME="+filepath.Join(cfg.BaseDir, ".dsh-home"),
		"PACKS_DIR="+filepath.Join(cfg.BaseDir, "packs"),
		"LIVE2D_DIR="+filepath.Join(cfg.BaseDir, "live2d"),
		"PET_ASSETS_DIR="+filepath.Join(cfg.BaseDir, "pet-assets"),
		"MINIGAMES_DIR="+filepath.Join(cfg.BaseDir, "minigames"),
		"DEFAULTS_DIR="+filepath.Join(cfg.BaseDir, "defaults"),
		"MODELS_DIR="+filepath.Join(cfg.BaseDir, "models"),
	)
	if cfg.PlayerDistDir != "" && fileExists(filepath.Join(cfg.PlayerDistDir, "index.html")) {
		out = append(out, "PLAYER_DIST_DIR="+cfg.PlayerDistDir)
	}
	if cfg.EnableStudio {
		out = append(out, "STUDIO_DIST_DIR="+cfg.StudioDistDir)
	}
	if cfg.LeaseGrace > 0 {
		out = append(out, lifecycle.EnvLeaseGrace+"="+cfg.LeaseGrace.String())
	}
	return out
}
