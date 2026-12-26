package buildinfo

import (
	"runtime"
	"strings"
	"testing"
)

func TestCurrentReturnsDefaults(t *testing.T) {
	info := Current()
	if info.Version != DefaultVersion {
		t.Fatalf("expected default version %q, got %q", DefaultVersion, info.Version)
	}
	if info.Commit != DefaultCommit {
		t.Fatalf("expected default commit %q, got %q", DefaultCommit, info.Commit)
	}
	if info.Channel != DefaultChannel {
		t.Fatalf("expected default channel %q, got %q", DefaultChannel, info.Channel)
	}
	if info.OS != runtime.GOOS || info.Arch != runtime.GOARCH {
		t.Fatalf("expected platform %s/%s, got %s/%s", runtime.GOOS, runtime.GOARCH, info.OS, info.Arch)
	}
}

func TestNormalizeInfoAndStringFormatting(t *testing.T) {
	fallback := normalizeInfo("  ", "", "   ", "", " ", " ", "")
	if fallback.Version != DefaultVersion || fallback.Commit != DefaultCommit || fallback.Channel != DefaultChannel ||
		fallback.BuildTime != "" || fallback.UpdatePubKey != "" || fallback.UpdatePrimaryURL != "" || fallback.UpdateFallbackURL != "" {
		t.Fatalf("unexpected fallback info: %+v", fallback)
	}
	if strings.Contains(fallback.String(), "built=") {
		t.Fatalf("empty buildTime must omit built= segment: %q", fallback.String())
	}

	release := normalizeInfo(
		" 0.2.0 ",
		" abc1234def ",
		" 2026-12-26T04:00:00Z ",
		" release ",
		" pubKeyB64 ",
		" https://github.com/example/repo/releases/latest/download/latest.json ",
		" https://dl.example.com/releases/latest.json ",
	)
	if release.Version != "0.2.0" || release.Commit != "abc1234def" || release.BuildTime != "2026-12-26T04:00:00Z" ||
		release.Channel != "release" || release.UpdatePubKey != "pubKeyB64" ||
		release.UpdatePrimaryURL != "https://github.com/example/repo/releases/latest/download/latest.json" ||
		release.UpdateFallbackURL != "https://dl.example.com/releases/latest.json" {
		t.Fatalf("unexpected normalized release info: %+v", release)
	}
	banner := release.String()
	for _, want := range []string{"muxiaokui-companion 0.2.0", "commit=abc1234def", "channel=release", "built=2026-12-26T04:00:00Z", runtime.GOOS + "/" + runtime.GOARCH} {
		if !strings.Contains(banner, want) {
			t.Fatalf("expected banner %q to contain %q", banner, want)
		}
	}
}
