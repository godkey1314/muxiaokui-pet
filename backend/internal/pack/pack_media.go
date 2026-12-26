package pack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

// ResolveActiveVoice resolves and validates the active character pack's reference audio file on disk.
func (l *Loader) ResolveActiveVoice(ctx context.Context) (VoiceRef, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	return l.resolveActiveVoiceLocked(ctx)
}

// ResolveVoiceByPackID resolves and validates a specific character pack's reference audio file on disk.
func (l *Loader) ResolveVoiceByPackID(ctx context.Context, packID string) (VoiceRef, error) {
	if err := ctx.Err(); err != nil {
		return VoiceRef{}, err
	}
	id := strings.TrimSpace(packID)
	if err := l.ValidatePackID(id); err != nil {
		return VoiceRef{}, err
	}

	l.mu.RLock()
	defer l.mu.RUnlock()

	m, packDir, err := l.loadManifestLocked(id)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return VoiceRef{}, fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return VoiceRef{}, err
	}
	resolved, err := l.resolveRefAudioFromManifestLocked(m, packDir)
	if err != nil {
		return VoiceRef{}, err
	}
	return VoiceRef{
		PackID:       id,
		RefAudioPath: resolved.Path,
		RefText:      strings.TrimSpace(m.Voice.RefText),
	}, nil
}

// ResolveActiveBackdrop resolves and validates the active character pack's optional backdrop image or video.
func (l *Loader) ResolveActiveBackdrop(ctx context.Context) (ResolvedMedia, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	_, m, packDir, err := l.loadActiveManifestLocked(ctx)
	if err != nil {
		return ResolvedMedia{}, err
	}
	return l.resolveBackdropFromManifestLocked(m, packDir)
}

// ResolvePackMedia resolves any media slot of a given character pack for Studio preview.
func (l *Loader) ResolvePackMedia(packID, slot string) (ResolvedMedia, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	m, packDir, err := l.loadManifestLocked(packID)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return ResolvedMedia{}, fmt.Errorf("%w: %s", ErrPackNotFound, packID)
		}
		return ResolvedMedia{}, err
	}
	switch strings.TrimSpace(slot) {
	case "backdrop":
		return l.resolveBackdropFromManifestLocked(m, packDir)
	case "refAudio":
		return l.resolveRefAudioFromManifestLocked(m, packDir)
	default:
		return ResolvedMedia{}, fmt.Errorf("%w: %s", ErrInvalidSlot, slot)
	}
}

// UploadMedia validates, normalizes (via portable ffmpeg when required), and atomically installs a pack media file.
// Transcoding executes outside Loader.mu under a bounded concurrency semaphore so active playback reads remain non-blocking.
func (l *Loader) UploadMedia(
	ctx context.Context,
	packID string,
	slot string,
	origFilename string,
	refTextOverride string,
	srcTempPath string,
) (protocol.CharacterPackView, error) {
	id := strings.TrimSpace(packID)
	if err := l.ValidateWritablePackID(id); err != nil {
		return protocol.CharacterPackView{}, err
	}
	slot = strings.TrimSpace(slot)
	if slot != "backdrop" && slot != "refAudio" {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: %s", ErrInvalidSlot, slot)
	}
	if utf8.RuneCountInString(strings.TrimSpace(refTextOverride)) > maxRefTextRunes {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: 参考文案不能超过 %d 字", ErrInvalidMedia, maxRefTextRunes)
	}

	// Pre-verify pack exists before spending CPU on transcoding.
	if _, _, err := l.LoadManifest(id); err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return protocol.CharacterPackView{}, err
	}

	srcInfo, err := os.Stat(srcTempPath)
	if err != nil || srcInfo.IsDir() || srcInfo.Size() <= 0 {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: 上传文件为空或不可读", ErrInvalidMedia)
	}

	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(origFilename)))
	stageDir, err := l.createStagingDir("media-")
	if err != nil {
		return protocol.CharacterPackView{}, err
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	var (
		stagedPath string
		baseName   string
		metaKey    string
		mediaMeta  *MediaMeta
	)

	switch slot {
	case "refAudio":
		stagedPath, mediaMeta, err = l.stageRefAudioUpload(ctx, stageDir, srcTempPath, ext, srcInfo.Size())
		if err != nil {
			return protocol.CharacterPackView{}, err
		}
		baseName = "ref.wav"
		metaKey = "refAudio"

	case "backdrop":
		if _, imgOk := allowedImageMime(ext); imgOk {
			if srcInfo.Size() > MaxBackdropImageBytes {
				return protocol.CharacterPackView{}, fmt.Errorf("%w: 背景图片体积超出 20MB 上限", ErrMediaTooLarge)
			}
			w, h, imgErr := validateImageFile(srcTempPath, ext)
			if imgErr != nil {
				return protocol.CharacterPackView{}, imgErr
			}
			normExt := ext
			if normExt == ".jpeg" {
				normExt = ".jpg"
			}
			outImg := filepath.Join(stageDir, "backdrop"+normExt)
			if err := copyRegularFile(srcTempPath, outImg, MaxBackdropImageBytes); err != nil {
				return protocol.CharacterPackView{}, fmt.Errorf("stage backdrop image: %w", err)
			}
			stagedPath = outImg
			baseName = "backdrop" + normExt
			metaKey = "backdrop"
			mediaMeta = &MediaMeta{Width: w, Height: h}
		} else if isAllowedUploadVideoExt(ext) {
			if srcInfo.Size() > MaxBackdropVideoBytes {
				return protocol.CharacterPackView{}, fmt.Errorf("%w: 背景视频体积超出 128MB 上限", ErrMediaTooLarge)
			}
			if err := validateVideoMagic(srcTempPath); err != nil {
				return protocol.CharacterPackView{}, err
			}
			outMP4 := filepath.Join(stageDir, "backdrop.mp4")
			vMeta, err := l.transcoder.TranscodeStandardVideo(ctx, srcTempPath, outMP4)
			if err != nil {
				return protocol.CharacterPackView{}, err
			}
			stagedPath = outMP4
			baseName = "backdrop.mp4"
			metaKey = "backdrop"
			mediaMeta = &vMeta
		} else {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: 背景仅支持图片（jpg/png/webp）或视频（mp4/webm/mov/mkv）", ErrInvalidMedia)
		}
	}

	return l.installStagedPackMedia(ctx, id, slot, stagedPath, baseName, metaKey, refTextOverride, mediaMeta, false)
}

// installStagedPackMedia commits a validated staged media file into an existing writable pack and
// atomically updates its manifest. overwriteRefText clears stale reference text when the caller
// supplies a new refAudio without an accompanying transcript.
func (l *Loader) installStagedPackMedia(
	ctx context.Context,
	id, slot, stagedPath, baseName, metaKey, refTextOverride string,
	mediaMeta *MediaMeta,
	overwriteRefText bool,
) (protocol.CharacterPackView, error) {
	if err := l.ValidateWritablePackID(id); err != nil {
		return protocol.CharacterPackView{}, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	m, packDir, err := l.loadManifestLocked(id)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return protocol.CharacterPackView{}, err
	}

	var prevRel string
	switch slot {
	case "backdrop":
		prevRel = strings.TrimSpace(m.Media.Backdrop)
	case "refAudio":
		prevRel = strings.TrimSpace(m.Voice.RefAudio)
	}

	installedName, err := commitFileToPackDir(stagedPath, packDir, baseName)
	if err != nil {
		return protocol.CharacterPackView{}, fmt.Errorf("install pack media: %w", err)
	}
	installedFullPath := filepath.Join(packDir, installedName)
	newRel := installedName

	switch slot {
	case "backdrop":
		m.Media.Backdrop = newRel
	case "refAudio":
		m.Voice.RefAudio = newRel
		if trimmedRef := strings.TrimSpace(refTextOverride); trimmedRef != "" || overwriteRefText {
			m.Voice.RefText = trimmedRef
		}
	}
	if mediaMeta != nil {
		if m.Media.Meta == nil {
			m.Media.Meta = map[string]MediaMeta{}
		}
		m.Media.Meta[metaKey] = *mediaMeta
	}

	if err := writeManifestAtomic(packDir, m); err != nil {
		// Roll back newly installed file if manifest commit failed.
		if !strings.EqualFold(filepath.ToSlash(prevRel), filepath.ToSlash(newRel)) {
			_ = os.Remove(installedFullPath)
		}
		return protocol.CharacterPackView{}, err
	}

	// Best-effort cleanup of replaced media file when filename changed (e.g., backdrop.png -> backdrop.mp4).
	if prevRel != "" && !strings.EqualFold(filepath.ToSlash(prevRel), filepath.ToSlash(newRel)) {
		if oldPath, rErr := resolveContainedFile(l.packsDir, packDir, prevRel); rErr == nil {
			_ = os.Remove(oldPath)
		}
	}

	return l.buildPackViewLocked(id, m, packDir, l.activePackIDLocked(ctx)), nil
}

// DeleteMedia removes a media slot from a private character pack and cleans up its file on disk.
func (l *Loader) DeleteMedia(ctx context.Context, packID, slot string) (protocol.CharacterPackView, error) {
	id := strings.TrimSpace(packID)
	if err := l.ValidateWritablePackID(id); err != nil {
		return protocol.CharacterPackView{}, err
	}
	slot = strings.TrimSpace(slot)
	if slot != "backdrop" && slot != "refAudio" {
		return protocol.CharacterPackView{}, fmt.Errorf("%w: %s", ErrInvalidSlot, slot)
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	m, packDir, err := l.loadManifestLocked(id)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return protocol.CharacterPackView{}, fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return protocol.CharacterPackView{}, err
	}

	var prevRel, metaKey string
	switch slot {
	case "backdrop":
		prevRel = strings.TrimSpace(m.Media.Backdrop)
		m.Media.Backdrop = ""
		metaKey = "backdrop"
	case "refAudio":
		prevRel = strings.TrimSpace(m.Voice.RefAudio)
		m.Voice.RefAudio = ""
		metaKey = "refAudio"
	}
	if m.Media.Meta != nil && metaKey != "" {
		delete(m.Media.Meta, metaKey)
	}

	if err := writeManifestAtomic(packDir, m); err != nil {
		return protocol.CharacterPackView{}, err
	}
	if prevRel != "" {
		if oldPath, rErr := resolveContainedFile(l.packsDir, packDir, prevRel); rErr == nil {
			_ = os.Remove(oldPath)
		}
	}
	return l.buildPackViewLocked(id, m, packDir, l.activePackIDLocked(ctx)), nil
}

func (l *Loader) resolveBackdropFromManifestLocked(m Manifest, packDir string) (ResolvedMedia, error) {
	relBg := strings.TrimSpace(m.Media.Backdrop)
	if relBg == "" {
		return ResolvedMedia{}, fmt.Errorf("%w: pack %s has no backdrop configured", ErrBackdropMissing, m.ID)
	}
	mimeType, kind, maxSize, ok := allowedBackdropSpec(relBg)
	if !ok {
		return ResolvedMedia{}, fmt.Errorf("%w: unsupported backdrop extension %q", ErrBackdropMissing, filepath.Ext(relBg))
	}
	bgPath, err := resolveContainedFile(l.packsDir, packDir, relBg)
	if err != nil {
		return ResolvedMedia{}, fmt.Errorf("%w: 场景背景文件缺失或路径越界", ErrBackdropMissing)
	}
	info, statErr := os.Stat(bgPath)
	if statErr != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxSize {
		return ResolvedMedia{}, fmt.Errorf("%w: %s", ErrBackdropMissing, relBg)
	}
	return ResolvedMedia{
		PackID:   m.ID,
		Path:     bgPath,
		MimeType: mimeType,
		Kind:     kind,
	}, nil
}

func (l *Loader) resolveRefAudioFromManifestLocked(m Manifest, packDir string) (ResolvedMedia, error) {
	relAudio := strings.TrimSpace(m.Voice.RefAudio)
	if relAudio == "" {
		return ResolvedMedia{}, fmt.Errorf("%w: pack %s has empty voice.refAudio", ErrRefAudioMissing, m.ID)
	}
	if strings.ToLower(filepath.Ext(relAudio)) != ".wav" {
		return ResolvedMedia{}, fmt.Errorf("%w: unsupported ref audio extension %q", ErrRefAudioMissing, filepath.Ext(relAudio))
	}
	audioPath, err := resolveContainedFile(l.packsDir, packDir, relAudio)
	if err != nil {
		return ResolvedMedia{}, fmt.Errorf("%w: 参考干声文件缺失或路径越界", ErrRefAudioMissing)
	}
	info, statErr := os.Stat(audioPath)
	if statErr != nil || info.IsDir() || info.Size() <= 0 || info.Size() > MaxRefAudioBytes {
		return ResolvedMedia{}, fmt.Errorf("%w: %s", ErrRefAudioMissing, relAudio)
	}
	return ResolvedMedia{
		PackID:   m.ID,
		Path:     audioPath,
		MimeType: "audio/wav",
		Kind:     "audio",
	}, nil
}

func commitFileToPackDir(stagedPath, destDir, preferredName string) (string, error) {
	target := filepath.Join(destDir, preferredName)
	if err := os.Rename(stagedPath, target); err == nil {
		return preferredName, nil
	}
	// On Windows an active video Range read may transiently hold preferredName; fall back immediately
	// to a unique versioned filename without blocking Loader.mu with sleeps.
	ext := filepath.Ext(preferredName)
	stem := strings.TrimSuffix(preferredName, ext)
	altName := fmt.Sprintf("%s_%s%s", stem, randomHex(4), ext)
	if err := os.Rename(stagedPath, filepath.Join(destDir, altName)); err != nil {
		return "", fmt.Errorf("replace %s and fallback failed: %w", preferredName, err)
	}
	return altName, nil
}

func copyRegularFile(srcPath, dstPath string, maxBytes int64) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil || info.IsDir() || info.Size() > maxBytes {
		return fmt.Errorf("%w: file exceeds limit or is invalid", ErrMediaTooLarge)
	}
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, io.LimitReader(in, maxBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return closeErr
	}
	if n > maxBytes {
		_ = os.Remove(dstPath)
		return fmt.Errorf("%w: file exceeds %d bytes", ErrMediaTooLarge, maxBytes)
	}
	return nil
}
