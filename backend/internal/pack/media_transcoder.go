package pack

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// mediaTranscoder encapsulates portable FFmpeg binary configuration, bounded transcode concurrency,
// and media transcode/probe orchestration under its own leaf RWMutex, independent of Loader.mu.
type mediaTranscoder struct {
	mu         sync.RWMutex
	runtimeDir string
	ffmpegPath string
	sem        chan struct{}
}

func newMediaTranscoder(maxConcurrent int) *mediaTranscoder {
	var sem chan struct{}
	if maxConcurrent > 0 {
		sem = make(chan struct{}, maxConcurrent)
	}
	return &mediaTranscoder{
		sem: sem,
	}
}

func (t *mediaTranscoder) SetRuntimeDir(runtimeDir string) {
	cleaned := strings.TrimSpace(runtimeDir)
	if cleaned != "" {
		if abs, err := filepath.Abs(filepath.Clean(cleaned)); err == nil {
			cleaned = abs
		}
	}
	t.mu.Lock()
	t.runtimeDir = cleaned
	t.mu.Unlock()
}

func (t *mediaTranscoder) SetFFmpegPath(binPath string) {
	cleaned := strings.TrimSpace(binPath)
	if cleaned != "" {
		if abs, err := filepath.Abs(filepath.Clean(cleaned)); err == nil {
			cleaned = abs
		}
	}
	t.mu.Lock()
	t.ffmpegPath = cleaned
	t.mu.Unlock()
}

// ResolveFFmpegBinary snapshots path settings under RLock and performs filesystem stat checks
// outside the lock so concurrent path reads/writes never block on disk I/O.
func (t *mediaTranscoder) ResolveFFmpegBinary() (string, error) {
	t.mu.RLock()
	ffmpegPath := t.ffmpegPath
	runtimeDir := t.runtimeDir
	t.mu.RUnlock()

	if ffmpegPath != "" {
		if info, err := os.Stat(ffmpegPath); err == nil && !info.IsDir() {
			return ffmpegPath, nil
		}
		return "", fmt.Errorf("%w: 便携 FFmpeg 不可用", ErrFFmpegUnavailable)
	}
	if runtimeDir == "" {
		return "", fmt.Errorf("%w: 未配置便携运行时目录", ErrFFmpegUnavailable)
	}
	binName := "ffmpeg"
	if runtime.GOOS == "windows" {
		binName = "ffmpeg.exe"
	}
	candidate := filepath.Join(runtimeDir, "bin", binName)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate, nil
	}
	return "", fmt.Errorf("%w: 请先在环境监控中补齐便携 FFmpeg", ErrFFmpegUnavailable)
}

func (t *mediaTranscoder) acquireSlot(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sem := t.sem
	if sem == nil {
		return func() {}, nil
	}
	select {
	case sem <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() {
				<-sem
			})
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (t *mediaTranscoder) TranscodeRefAudio(ctx context.Context, inputPath, outputWavPath string) error {
	ffmpegBin, err := t.ResolveFFmpegBinary()
	if err != nil {
		return err
	}
	release, err := t.acquireSlot(ctx)
	if err != nil {
		return err
	}
	defer release()

	runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	args := []string{
		"-y",
		"-hide_banner",
		"-loglevel", "error",
		"-nostdin",
		"-protocol_whitelist", "file",
		"-i", inputPath,
		"-vn", "-sn", "-dn",
		"-map", "0:a:0",
		"-ac", "1",
		"-ar", "16000",
		"-c:a", "pcm_s16le",
		"-t", strconv.FormatFloat(maxRefAudioDurationSec, 'f', 0, 64),
		outputWavPath,
	}
	_, err = runIsolatedFFmpeg(runCtx, ffmpegBin, filepath.Dir(outputWavPath), args)
	if err != nil {
		if runCtx.Err() != nil {
			return fmt.Errorf("参考音频转码超时或已取消: %w", runCtx.Err())
		}
		return fmt.Errorf("%w: 参考音频无法解码或不包含有效音轨，请上传标准人声音频文件", ErrInvalidMedia)
	}
	return nil
}

func (t *mediaTranscoder) TranscodeStandardVideo(ctx context.Context, inputPath, outputMP4Path string) (MediaMeta, error) {
	ffmpegBin, err := t.ResolveFFmpegBinary()
	if err != nil {
		return MediaMeta{}, err
	}
	release, err := t.acquireSlot(ctx)
	if err != nil {
		return MediaMeta{}, err
	}
	defer release()

	runCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()

	vf := "scale='min(1920,iw)':'min(1920,ih)':force_original_aspect_ratio=decrease,scale=trunc(iw/2)*2:trunc(ih/2)*2"
	args := []string{
		"-y",
		"-hide_banner",
		"-loglevel", "info",
		"-nostdin",
		"-protocol_whitelist", "file",
		"-i", inputPath,
		"-an", "-sn", "-dn",
		"-map", "0:v:0",
		"-vf", vf,
		"-c:v", "libx264",
		"-pix_fmt", "yuv420p",
		"-preset", "veryfast",
		"-crf", "22",
		"-movflags", "+faststart",
		"-t", strconv.FormatFloat(maxVideoDurationSec, 'f', 0, 64),
		outputMP4Path,
	}
	stderrText, err := runIsolatedFFmpeg(runCtx, ffmpegBin, filepath.Dir(outputMP4Path), args)
	if err != nil {
		if runCtx.Err() != nil {
			return MediaMeta{}, fmt.Errorf("视频标准化超时或已取消: %w", runCtx.Err())
		}
		return MediaMeta{}, fmt.Errorf("%w: 视频标准化失败，请确认文件包含有效视频画面", ErrInvalidMedia)
	}
	info, statErr := os.Stat(outputMP4Path)
	if statErr != nil || info.IsDir() || info.Size() <= 32 {
		return MediaMeta{}, fmt.Errorf("%w: 标准化后的视频为空", ErrInvalidMedia)
	}
	if info.Size() > MaxBackdropVideoBytes {
		return MediaMeta{}, fmt.Errorf("%w: 标准化后的视频体积超出 128MB 上限", ErrMediaTooLarge)
	}
	if err := validateVideoMagic(outputMP4Path); err != nil {
		return MediaMeta{}, err
	}
	return parseFFmpegVideoMeta(stderrText), nil
}

// ProbeVideoMeta best-effort reads width/height/duration from a local video using portable ffmpeg without decoding frames.
func (t *mediaTranscoder) ProbeVideoMeta(ctx context.Context, videoPath string) (MediaMeta, bool) {
	ffmpegBin, err := t.ResolveFFmpegBinary()
	if err != nil {
		return MediaMeta{}, false
	}
	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stderrText, _ := runIsolatedFFmpeg(runCtx, ffmpegBin, filepath.Dir(videoPath), []string{
		"-hide_banner",
		"-nostdin",
		"-protocol_whitelist", "file",
		"-i", videoPath,
	})
	meta := parseFFmpegProbeMeta(stderrText)
	if meta.Width > 0 && meta.Height > 0 {
		return meta, true
	}
	return MediaMeta{}, false
}
