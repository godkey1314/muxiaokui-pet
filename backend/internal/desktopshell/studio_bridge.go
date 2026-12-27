//go:build windows

package desktopshell

import (
	"encoding/json"
	"net/url"
	"strings"
)

type studioBridgePayload struct {
	Type string `json:"type"`
	URL  string `json:"url,omitempty"`
}

func isVerifiedStudioSource(mode LaunchMode, expectedBaseURL, sourceURI string) bool {
	if mode != ModeStudio {
		return false
	}
	expectedOrigin, okExp := extractLoopbackOrigin(expectedBaseURL)
	srcOrigin, okSrc := extractLoopbackOrigin(sourceURI)
	if !okExp || !okSrc || srcOrigin != expectedOrigin {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(sourceURI))
	if err != nil {
		return false
	}
	return u.Path == "/studio" || strings.HasPrefix(u.Path, "/studio/")
}

// parseStudioBridgeAction validates WebView2 bridge messages originating from the Studio management UI.
func parseStudioBridgeAction(mode LaunchMode, expectedBaseURL, sourceURI, raw string) (string, string, bool) {
	if !isVerifiedStudioSource(mode, expectedBaseURL, sourceURI) {
		return "", "", false
	}
	if raw == "open-player" {
		return "open-player", "", true
	}
	if len(raw) == 0 || len(raw) > 4096 || raw[0] != '{' {
		return "", "", false
	}
	var msg studioBridgePayload
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		return "", "", false
	}
	if msg.Type == "open-external-url" && isAllowedExternalURL(msg.URL) {
		return "open-external-url", msg.URL, true
	}
	return "", "", false
}
