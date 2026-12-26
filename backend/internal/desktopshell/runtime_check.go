//go:build windows

package desktopshell

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/go-webview2/webviewloader"

	"muxiaokui-companion/internal/buildinfo"
	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/protocol"
)

func probeEndpoint(ctx context.Context, client *http.Client, targetURL string, wantStatus int, wantContentTypeSubstr string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("probe %s: %w", targetURL, err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode != wantStatus {
		return "", fmt.Errorf("endpoint %s expected status %d, got %d", targetURL, wantStatus, resp.StatusCode)
	}
	if wantContentTypeSubstr != "" {
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if !strings.Contains(ct, strings.ToLower(wantContentTypeSubstr)) {
			return "", fmt.Errorf("endpoint %s expected Content-Type containing %q, got %q", targetURL, wantContentTypeSubstr, resp.Header.Get("Content-Type"))
		}
	}
	return resp.Header.Get("Location"), nil
}

// probeLive2DActiveEndpoint accepts either 200 OK (model installed) or 404 LIVE2D_NOT_FOUND
// (empty model library in pure open-source or -AllowEmptySeed builds), rejecting unexpected 404s or 5xx.
func probeLive2DActiveEndpoint(ctx context.Context, client *http.Client, targetURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("probe %s: %w", targetURL, err)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if !strings.Contains(ct, "application/json") {
		return fmt.Errorf("endpoint %s expected Content-Type containing %q, got %q", targetURL, "application/json", resp.Header.Get("Content-Type"))
	}
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	if resp.StatusCode == http.StatusNotFound {
		var errResp protocol.ErrorResponse
		if json.Unmarshal(body, &errResp) == nil && errResp.Error.Code == string(errcode.Live2DNotFound) {
			return nil
		}
		return fmt.Errorf("endpoint %s returned 404 with unexpected error code %q", targetURL, errResp.Error.Code)
	}
	return fmt.Errorf("endpoint %s expected status 200 or 404(%s), got %d", targetURL, errcode.Live2DNotFound, resp.StatusCode)
}

func runRuntimeCheck(cfg desktopConfig, logger *slog.Logger) error {
	wvVer, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	if err != nil {
		return fmt.Errorf("未检测到 Microsoft Edge WebView2 Runtime: %w", err)
	}
	if strings.TrimSpace(wvVer) == "" {
		return errors.New("未检测到 Microsoft Edge WebView2 Runtime（版本字符串为空）")
	}
	logger.Info("desktop runtime check: webview2 ready", "mode", cfg.Spec.Mode, "version", wvVer)

	if cfg.ExternalURL != "" {
		if !isLoopbackHTTPURL(cfg.ExternalURL) {
			return fmt.Errorf("仅允许连接本机 HTTP/HTTPS 回环地址，拒绝：%s", cfg.ExternalURL)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return waitServerHealthy(ctx, cfg.ExternalURL, nil)
	}

	ctx, cancel := context.WithTimeout(context.Background(), serverStartTimeout+5*time.Second)
	defer cancel()
	backend, err := ensureBackend(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer func() {
		backend.Close()
		// A backend spawned by this check retires after LeaseGrace; wait so no process or file lock lingers.
		if backend.startedPID != 0 {
			waitProcessExit(context.Background(), backend.startedPID, retiringServerExit)
		}
	}()

	if backend.enableStudio != cfg.EnableStudio {
		return fmt.Errorf("backend studio flag %v does not match layout (studio-dist present: %v)", backend.enableStudio, cfg.EnableStudio)
	}
	if err := probeBackendRoutes(ctx, backend.baseURL, cfg); err != nil {
		return err
	}
	info := buildinfo.Current()
	logger.Info("desktop runtime check passed",
		"mode", cfg.Spec.Mode,
		"version", info.Version,
		"commit", info.Commit,
		"webview2", wvVer,
		"serverUrl", backend.baseURL,
		"studioEnabled", cfg.EnableStudio,
		"profileDir", cfg.ProfileDir,
		"browserArgs", strings.Join(buildWebView2BrowserArgs(), " "),
	)
	return nil
}

// probeBackendRoutes verifies the shared backend honours the layout: Studio routes exist exactly when
// the Studio build ships, and the Live2D stage assets are always served.
func probeBackendRoutes(ctx context.Context, baseURL string, cfg desktopConfig) error {
	noRedirectClient := &http.Client{
		Timeout: 3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	type route struct {
		path string
		ct   string
	}
	if cfg.EnableStudio {
		loc, err := probeEndpoint(ctx, noRedirectClient, baseURL+"/studio", http.StatusFound, "")
		if err != nil {
			return err
		}
		if loc != "/studio/" {
			return fmt.Errorf("expected /studio redirect to /studio/, got %q", loc)
		}
		for _, tc := range []route{
			{"/studio/", "text/html"},
			{"/studio/vendor/live2dcubismcore.min.js", "javascript"},
			{"/api/studio/live2d", "application/json"},
			{"/api/studio/metrics", "application/json"},
			{"/api/studio/logs", "application/json"},
		} {
			if _, err := probeEndpoint(ctx, noRedirectClient, baseURL+tc.path, http.StatusOK, tc.ct); err != nil {
				return err
			}
		}
	} else {
		for _, p := range []string{"/api/studio/packs", "/api/studio/live2d", "/api/studio/metrics", "/api/studio/logs", "/studio", "/studio/"} {
			if _, err := probeEndpoint(ctx, noRedirectClient, baseURL+p, http.StatusNotFound, ""); err != nil {
				return fmt.Errorf("release studio isolation failed: %w", err)
			}
		}
	}
	player := []route{
		{"/api/app/version", "application/json"},
	}
	if fileExists(filepath.Join(cfg.PlayerDistDir, "index.html")) {
		player = append(player, route{"/", "text/html"}, route{"/vendor/live2dcubismcore.min.js", "javascript"})
	}
	for _, tc := range player {
		if _, err := probeEndpoint(ctx, noRedirectClient, baseURL+tc.path, http.StatusOK, tc.ct); err != nil {
			return err
		}
	}
	if err := probeLive2DActiveEndpoint(ctx, noRedirectClient, baseURL+"/api/live2d/active"); err != nil {
		return err
	}
	return nil
}
