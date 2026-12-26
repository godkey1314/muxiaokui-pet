package buildinfo

import (
	"fmt"
	"runtime"
	"strings"
)

const (
	DefaultVersion = "0.1.0-dev"
	DefaultCommit  = "unknown"
	DefaultChannel = "dev"
)

// Link-time injected build metadata via:
// -ldflags "-X muxiaokui-companion/internal/buildinfo.version=... ..."
var (
	version           = DefaultVersion
	commit            = DefaultCommit
	buildTime         = ""
	channel           = DefaultChannel
	updatePubKey      = ""
	updatePrimaryURL  = ""
	updateFallbackURL = ""
)

// Info is an immutable snapshot of the compiled binary's build metadata.
type Info struct {
	Version           string
	Commit            string
	BuildTime         string
	Channel           string
	UpdatePubKey      string
	UpdatePrimaryURL  string
	UpdateFallbackURL string
	OS                string
	Arch              string
}

// Current returns a normalized, read-only copy of the current binary build metadata.
func Current() Info {
	return normalizeInfo(version, commit, buildTime, channel, updatePubKey, updatePrimaryURL, updateFallbackURL)
}

func normalizeInfo(rawVersion, rawCommit, rawBuildTime, rawChannel, rawUpdatePubKey, rawPrimaryURL, rawFallbackURL string) Info {
	v := strings.TrimSpace(rawVersion)
	if v == "" {
		v = DefaultVersion
	}
	c := strings.TrimSpace(rawCommit)
	if c == "" {
		c = DefaultCommit
	}
	ch := strings.TrimSpace(rawChannel)
	if ch == "" {
		ch = DefaultChannel
	}
	return Info{
		Version:           v,
		Commit:            c,
		BuildTime:         strings.TrimSpace(rawBuildTime),
		Channel:           ch,
		UpdatePubKey:      strings.TrimSpace(rawUpdatePubKey),
		UpdatePrimaryURL:  strings.TrimSpace(rawPrimaryURL),
		UpdateFallbackURL: strings.TrimSpace(rawFallbackURL),
		OS:                runtime.GOOS,
		Arch:              runtime.GOARCH,
	}
}

// String renders a concise single-line banner suitable for CLI --version output and logs.
func (i Info) String() string {
	parts := []string{
		"commit=" + i.Commit,
		"channel=" + i.Channel,
	}
	if i.BuildTime != "" {
		parts = append(parts, "built="+i.BuildTime)
	}
	parts = append(parts, i.OS+"/"+i.Arch)
	return fmt.Sprintf("muxiaokui-companion %s (%s)", i.Version, strings.Join(parts, ", "))
}
