package pack

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	ffmpegDimRegex      = regexp.MustCompile(`\b(\d{2,5})x(\d{2,5})\b`)
	ffmpegTimeRegex     = regexp.MustCompile(`time=(\d+):(\d+):(\d+(?:\.\d+)?)`)
	ffmpegDurationRegex = regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)`)
)

func runIsolatedFFmpeg(ctx context.Context, ffmpegBin, tempDir string, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, ffmpegBin, args...)
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = isolatedFFmpegEnv(filepath.Dir(ffmpegBin), tempDir)
	buf := newHeadTailBuffer(maxFFmpegHeadBytes, maxFFmpegTailBytes)
	cmd.Stderr = buf
	cmd.Stdout = io.Discard
	err := cmd.Run()
	return buf.String(), err
}

func isolatedFFmpegEnv(binDir, tempDir string) []string {
	env := []string{
		"PATH=" + binDir,
	}
	if trimmed := strings.TrimSpace(tempDir); trimmed != "" {
		env = append(env, "TEMP="+trimmed, "TMP="+trimmed)
	}
	for _, key := range []string{"SYSTEMROOT", "WINDIR", "COMSPEC"} {
		if val := os.Getenv(key); val != "" {
			env = append(env, key+"="+val)
		}
	}
	return env
}

// headTailBuffer retains both the first headLimit bytes (Output #0 stream metadata)
// and a rolling tailLimit window (final progress time= lines) so long video transcodes never truncate duration.
type headTailBuffer struct {
	head      bytes.Buffer
	tail      []byte
	headLimit int
	tailLimit int
}

func newHeadTailBuffer(headLimit, tailLimit int) *headTailBuffer {
	return &headTailBuffer{
		headLimit: headLimit,
		tailLimit: tailLimit,
	}
}

func (b *headTailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.head.Len() < b.headLimit {
		remain := b.headLimit - b.head.Len()
		if len(p) <= remain {
			_, _ = b.head.Write(p)
			return n, nil
		}
		_, _ = b.head.Write(p[:remain])
		p = p[remain:]
	}
	if b.tailLimit <= 0 || len(p) == 0 {
		return n, nil
	}
	if len(p) >= b.tailLimit {
		b.tail = append(b.tail[:0], p[len(p)-b.tailLimit:]...)
		return n, nil
	}
	if len(b.tail)+len(p) > b.tailLimit {
		drop := len(b.tail) + len(p) - b.tailLimit
		b.tail = append(b.tail[drop:], p...)
	} else {
		b.tail = append(b.tail, p...)
	}
	return n, nil
}

func (b *headTailBuffer) String() string {
	if len(b.tail) == 0 {
		return b.head.String()
	}
	return b.head.String() + "\n" + string(b.tail)
}

func parseFFmpegProbeMeta(stderrText string) MediaMeta {
	var meta MediaMeta
	for _, line := range strings.Split(stderrText, "\n") {
		if strings.Contains(line, "Stream #0") && strings.Contains(line, "Video:") {
			if m := ffmpegDimRegex.FindStringSubmatch(line); len(m) == 3 {
				w, _ := strconv.Atoi(m[1])
				h, _ := strconv.Atoi(m[2])
				if w > 0 && h > 0 {
					meta.Width = w
					meta.Height = h
					break
				}
			}
		}
	}
	if m := ffmpegDurationRegex.FindStringSubmatch(stderrText); len(m) == 4 {
		hrs, _ := strconv.ParseFloat(m[1], 64)
		mins, _ := strconv.ParseFloat(m[2], 64)
		secs, _ := strconv.ParseFloat(m[3], 64)
		meta.DurationSec = round2(hrs*3600 + mins*60 + secs)
	}
	return meta
}

func parseFFmpegVideoMeta(stderrText string) MediaMeta {
	var meta MediaMeta
	outSection := stderrText
	if idx := strings.Index(stderrText, "Output #0"); idx >= 0 {
		outSection = stderrText[idx:]
	}
	for _, line := range strings.Split(outSection, "\n") {
		if strings.Contains(line, "Stream #0") && strings.Contains(line, "Video:") {
			if m := ffmpegDimRegex.FindStringSubmatch(line); len(m) == 3 {
				w, _ := strconv.Atoi(m[1])
				h, _ := strconv.Atoi(m[2])
				if w > 0 && h > 0 {
					meta.Width = w
					meta.Height = h
					break
				}
			}
		}
	}
	matches := ffmpegTimeRegex.FindAllStringSubmatch(stderrText, -1)
	if len(matches) > 0 {
		last := matches[len(matches)-1]
		if len(last) == 4 {
			hrs, _ := strconv.ParseFloat(last[1], 64)
			mins, _ := strconv.ParseFloat(last[2], 64)
			secs, _ := strconv.ParseFloat(last[3], 64)
			meta.DurationSec = round2(hrs*3600 + mins*60 + secs)
		}
	}
	return meta
}
