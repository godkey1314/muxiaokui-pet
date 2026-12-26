package pack

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
)

// SaveVoicePackLineAudio validates magic bytes (WAV/MP3/OGG), inspects WAV metadata in pure Go,
// atomically writes packs/<id>/voice-pack/audio/<lineID>.<ext>, and cleans up previous extensions.
func (l *Loader) SaveVoicePackLineAudio(ctx context.Context, packID, lineID string, data []byte, origFilename string) (protocol.VoicePackView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.VoicePackView{}, err
	}
	id := strings.TrimSpace(packID)
	if err := l.ValidateWritablePackID(id); err != nil {
		return protocol.VoicePackView{}, err
	}
	cleanLineID := strings.TrimSpace(lineID)
	if !isValidVoiceSlug(cleanLineID) {
		return protocol.VoicePackView{}, fmt.Errorf("%w: 非法台词标识 %q", ErrInvalidVoicePack, lineID)
	}
	if len(data) == 0 {
		return protocol.VoicePackView{}, fmt.Errorf("%w: 音频文件为空", ErrInvalidMedia)
	}
	if int64(len(data)) > MaxVoicePackAudioBytes {
		return protocol.VoicePackView{}, fmt.Errorf("%w: 台词音频超出 16MB 上限", ErrMediaTooLarge)
	}

	ext, mimeType, sampleRate, durationSec, err := validateVoicePackAudioBytes(data, origFilename)
	if err != nil {
		return protocol.VoicePackView{}, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	_, packDir, err := l.loadManifestLocked(id)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return protocol.VoicePackView{}, fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return protocol.VoicePackView{}, err
	}

	scripts, err := l.loadVoicePackScriptsLocked(packDir)
	if err != nil {
		return protocol.VoicePackView{}, err
	}
	slotIdx, lineIdx := findVoiceLineIndices(scripts.Slots, cleanLineID)
	if slotIdx < 0 || lineIdx < 0 {
		return protocol.VoicePackView{}, fmt.Errorf("%w: %s", ErrVoiceLineNotFound, cleanLineID)
	}

	audioDir, err := l.ensureVoicePackDirLocked(packDir, true)
	if err != nil {
		return protocol.VoicePackView{}, err
	}
	vpDir := filepath.Dir(audioDir)

	canonicalID := scripts.Slots[slotIdx].Lines[lineIdx].ID
	prevFilename := strings.TrimSpace(scripts.Slots[slotIdx].Lines[lineIdx].AudioFilename)

	// Write each revision under a versioned filename (<lineID>.<vTag>.<ext>) so active readers
	// on Windows never clash with overwriting an open audio handle.
	now := time.Now().UTC()
	vTag := fmt.Sprintf("%d-%s", now.UnixNano(), randomHex(3))
	newFilename := fmt.Sprintf("%s.%s%s", canonicalID, vTag, ext)
	dstPath, err := safeJoin(audioDir, newFilename)
	if err != nil {
		return protocol.VoicePackView{}, fmt.Errorf("%w: 目标音频路径无效", ErrInvalidVoicePack)
	}

	if err := writeBytesAtomic(audioDir, dstPath, data); err != nil {
		return protocol.VoicePackView{}, fmt.Errorf("write voice pack audio: %w", err)
	}

	line := scripts.Slots[slotIdx].Lines[lineIdx]
	line.AudioFilename = newFilename
	line.AudioMime = mimeType
	line.DurationSec = durationSec
	line.SampleRate = sampleRate
	line.SizeBytes = int64(len(data))
	line.VersionTag = vTag
	line.UpdatedAt = now.Format(time.RFC3339Nano)
	scripts.Slots[slotIdx].Lines[lineIdx] = line
	scripts.VersionTag = fmt.Sprintf("%d-%s", now.UnixNano(), randomHex(3))
	scripts.UpdatedAt = now.Format(time.RFC3339Nano)

	if err := writeVoicePackScriptsAtomic(vpDir, scripts); err != nil {
		_ = os.Remove(dstPath)
		return protocol.VoicePackView{}, err
	}

	// Best-effort cleanup of older audio revisions/extensions for this line.
	l.removeOtherVoiceAudioFilesLocked(packDir, canonicalID, newFilename, prevFilename)

	return l.buildVoicePackViewFromScriptsLocked(id, packDir, scripts, false), nil
}

// DeleteVoicePackLineAudio removes the audio file and clears audio metadata for a specific voice-pack line.
func (l *Loader) DeleteVoicePackLineAudio(ctx context.Context, packID, lineID string) (protocol.VoicePackView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.VoicePackView{}, err
	}
	id := strings.TrimSpace(packID)
	if err := l.ValidateWritablePackID(id); err != nil {
		return protocol.VoicePackView{}, err
	}
	cleanLineID := strings.TrimSpace(lineID)
	if !isValidVoiceSlug(cleanLineID) {
		return protocol.VoicePackView{}, fmt.Errorf("%w: 非法台词标识 %q", ErrInvalidVoicePack, lineID)
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	_, packDir, err := l.loadManifestLocked(id)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return protocol.VoicePackView{}, fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return protocol.VoicePackView{}, err
	}

	scripts, err := l.loadVoicePackScriptsLocked(packDir)
	if err != nil {
		return protocol.VoicePackView{}, err
	}
	slotIdx, lineIdx := findVoiceLineIndices(scripts.Slots, cleanLineID)
	if slotIdx < 0 || lineIdx < 0 {
		return protocol.VoicePackView{}, fmt.Errorf("%w: %s", ErrVoiceLineNotFound, cleanLineID)
	}

	vpDir, err := l.ensureVoicePackDirLocked(packDir, false)
	if err != nil {
		return protocol.VoicePackView{}, err
	}

	line := scripts.Slots[slotIdx].Lines[lineIdx]
	canonicalID := line.ID
	prevFilename := strings.TrimSpace(line.AudioFilename)

	now := time.Now().UTC()
	line.AudioFilename = ""
	line.AudioMime = ""
	line.DurationSec = 0
	line.SampleRate = 0
	line.SizeBytes = 0
	line.VersionTag = ""
	line.UpdatedAt = now.Format(time.RFC3339Nano)
	scripts.Slots[slotIdx].Lines[lineIdx] = line
	scripts.VersionTag = fmt.Sprintf("%d-%s", now.UnixNano(), randomHex(3))
	scripts.UpdatedAt = now.Format(time.RFC3339Nano)

	if err := writeVoicePackScriptsAtomic(vpDir, scripts); err != nil {
		return protocol.VoicePackView{}, err
	}

	l.removeOtherVoiceAudioFilesLocked(packDir, canonicalID, "", prevFilename)

	return l.buildVoicePackViewFromScriptsLocked(id, packDir, scripts, false), nil
}

// ResolveVoicePackAudio securely resolves a line's audio file inside packs/<packID>/voice-pack/audio/.
func (l *Loader) ResolveVoicePackAudio(ctx context.Context, packID, lineID string) (ResolvedMedia, error) {
	if err := ctx.Err(); err != nil {
		return ResolvedMedia{}, err
	}
	id := strings.TrimSpace(packID)
	if err := l.ValidatePackID(id); err != nil {
		return ResolvedMedia{}, err
	}
	cleanLineID := strings.TrimSpace(lineID)
	if !isValidVoiceSlug(cleanLineID) {
		return ResolvedMedia{}, fmt.Errorf("%w: 非法台词标识", ErrInvalidVoicePack)
	}

	l.mu.RLock()
	defer l.mu.RUnlock()

	_, packDir, err := l.loadManifestLocked(id)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return ResolvedMedia{}, fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return ResolvedMedia{}, err
	}
	return l.resolveVoicePackAudioLocked(id, packDir, cleanLineID)
}

// ResolveActiveVoicePackAudio resolves a line's audio file for the currently active character pack.
func (l *Loader) ResolveActiveVoicePackAudio(ctx context.Context, lineID string) (ResolvedMedia, error) {
	if err := ctx.Err(); err != nil {
		return ResolvedMedia{}, err
	}
	cleanLineID := strings.TrimSpace(lineID)
	if !isValidVoiceSlug(cleanLineID) {
		return ResolvedMedia{}, fmt.Errorf("%w: 非法台词标识", ErrInvalidVoicePack)
	}

	l.mu.RLock()
	defer l.mu.RUnlock()

	packID, _, packDir, err := l.loadActiveManifestLocked(ctx)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return ResolvedMedia{}, fmt.Errorf("%w: active pack", ErrPackNotFound)
		}
		return ResolvedMedia{}, err
	}
	return l.resolveVoicePackAudioLocked(packID, packDir, cleanLineID)
}

func (l *Loader) ensureVoicePackDirLocked(packDir string, withAudioDir bool) (string, error) {
	if pInfo, err := os.Lstat(packDir); err != nil || !pInfo.IsDir() || pInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: 角色包目录无效", ErrInvalidPackID)
	}
	vpDir, err := safeJoin(packDir, voicePackDirName)
	if err != nil {
		return "", fmt.Errorf("%w: 语音包目录非法", ErrInvalidVoicePack)
	}
	if err := os.MkdirAll(vpDir, 0o755); err != nil {
		return "", fmt.Errorf("create voice-pack dir: %w", err)
	}
	if info, err := os.Lstat(vpDir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: 语音包目录不允许为符号链接", ErrInvalidVoicePack)
	}
	realPacks, err := filepath.EvalSymlinks(l.packsDir)
	if err != nil {
		return "", fmt.Errorf("resolve packs root: %w", err)
	}
	realPackDir, err := filepath.EvalSymlinks(packDir)
	if err != nil || !isSubpath(realPacks, realPackDir) {
		return "", fmt.Errorf("%w: 角色包目录越界", ErrInvalidPackID)
	}
	realVPDir, err := filepath.EvalSymlinks(vpDir)
	if err != nil || !isSubpath(realPackDir, realVPDir) {
		return "", fmt.Errorf("%w: 语音包目录越界", ErrInvalidVoicePack)
	}
	if !withAudioDir {
		return realVPDir, nil
	}
	audioDir, err := safeJoin(realVPDir, voicePackAudioDirName)
	if err != nil {
		return "", fmt.Errorf("%w: 语音包音频目录非法", ErrInvalidVoicePack)
	}
	if err := os.MkdirAll(audioDir, 0o755); err != nil {
		return "", fmt.Errorf("create voice-pack audio dir: %w", err)
	}
	if info, err := os.Lstat(audioDir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: 语音包音频目录不允许为符号链接", ErrInvalidVoicePack)
	}
	realAudioDir, err := filepath.EvalSymlinks(audioDir)
	if err != nil || !isSubpath(realVPDir, realAudioDir) {
		return "", fmt.Errorf("%w: 语音包音频目录越界", ErrInvalidVoicePack)
	}
	return realAudioDir, nil
}

func (l *Loader) resolveVoicePackAudioLocked(packID, packDir, lineID string) (ResolvedMedia, error) {
	scripts, err := l.loadVoicePackScriptsLocked(packDir)
	if err != nil {
		return ResolvedMedia{}, err
	}
	slotIdx, lineIdx := findVoiceLineIndices(scripts.Slots, lineID)
	if slotIdx < 0 || lineIdx < 0 {
		return ResolvedMedia{}, fmt.Errorf("%w: %s", ErrVoiceLineNotFound, lineID)
	}
	line := scripts.Slots[slotIdx].Lines[lineIdx]
	filename := strings.TrimSpace(line.AudioFilename)
	if filename == "" {
		return ResolvedMedia{}, fmt.Errorf("%w: %s", ErrVoiceAudioMissing, lineID)
	}
	realPath, mimeType, info, ok := l.inspectContainedVoiceAudioLocked(packDir, filename)
	if !ok {
		return ResolvedMedia{}, fmt.Errorf("%w: %s", ErrVoiceAudioMissing, lineID)
	}
	vTag := strings.TrimSpace(line.VersionTag)
	if vTag == "" {
		vTag = fileVersionTag(info)
	}
	return ResolvedMedia{
		PackID:     packID,
		Path:       realPath,
		MimeType:   mimeType,
		Kind:       "audio",
		VersionTag: vTag,
	}, nil
}

func (l *Loader) inspectContainedVoiceAudioLocked(packDir, filename string) (string, string, os.FileInfo, bool) {
	cleanName := strings.TrimSpace(filename)
	if cleanName == "" || strings.ContainsAny(cleanName, `/\:`+"\x00") || cleanName == "." || cleanName == ".." || strings.HasPrefix(cleanName, ".") {
		return "", "", nil, false
	}
	mimeType, allowed := allowedVoicePackAudioMime(cleanName)
	if !allowed {
		return "", "", nil, false
	}

	vpDir, err := safeJoin(packDir, voicePackDirName)
	if err != nil {
		return "", "", nil, false
	}
	if info, err := os.Lstat(vpDir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", "", nil, false
	}
	audioDir, err := safeJoin(vpDir, voicePackAudioDirName)
	if err != nil {
		return "", "", nil, false
	}
	if info, err := os.Lstat(audioDir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", "", nil, false
	}
	target, err := safeJoin(audioDir, cleanName)
	if err != nil {
		return "", "", nil, false
	}
	if info, err := os.Lstat(target); err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", "", nil, false
	}

	rel := voicePackDirName + "/" + voicePackAudioDirName + "/" + cleanName
	realTarget, err := resolveContainedFile(l.packsDir, packDir, rel)
	if err != nil {
		return "", "", nil, false
	}
	realAudioDir, err := filepath.EvalSymlinks(audioDir)
	if err != nil || !isSubpath(realAudioDir, realTarget) {
		return "", "", nil, false
	}
	statInfo, err := os.Stat(realTarget)
	if err != nil || statInfo.IsDir() || statInfo.Size() <= 0 || statInfo.Size() > MaxVoicePackAudioBytes {
		return "", "", nil, false
	}
	return realTarget, mimeType, statInfo, true
}

func (l *Loader) cleanupOrphanVoicePackAudioLocked(packDir string, keepFilesLower map[string]struct{}) {
	audioDir, err := safeJoin(packDir, filepath.Join(voicePackDirName, voicePackAudioDirName))
	if err != nil {
		return
	}
	info, err := os.Lstat(audioDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	realPacks, err := filepath.EvalSymlinks(l.packsDir)
	if err != nil {
		return
	}
	realAudioDir, err := filepath.EvalSymlinks(audioDir)
	if err != nil || !isSubpath(realPacks, realAudioDir) {
		return
	}
	entries, err := os.ReadDir(realAudioDir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() || ent.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := ent.Name()
		if _, allowed := allowedVoicePackAudioMime(name); !allowed {
			continue
		}
		if _, keep := keepFilesLower[strings.ToLower(name)]; !keep {
			candidate := filepath.Join(realAudioDir, name)
			if resolved, evalErr := filepath.EvalSymlinks(candidate); evalErr == nil && isSubpath(realAudioDir, resolved) {
				_ = os.Remove(resolved)
			}
		}
	}
}

func (l *Loader) removeOtherVoiceAudioFilesLocked(packDir, lineID, keepFilename, prevFilename string) {
	audioDir, err := safeJoin(packDir, filepath.Join(voicePackDirName, voicePackAudioDirName))
	if err != nil {
		return
	}
	info, err := os.Lstat(audioDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	realPacks, err := filepath.EvalSymlinks(l.packsDir)
	if err != nil {
		return
	}
	realAudioDir, err := filepath.EvalSymlinks(audioDir)
	if err != nil || !isSubpath(realPacks, realAudioDir) {
		return
	}
	prefixLower := strings.ToLower(lineID) + "."
	prevLower := strings.ToLower(strings.TrimSpace(prevFilename))
	keepLower := strings.ToLower(strings.TrimSpace(keepFilename))

	entries, err := os.ReadDir(realAudioDir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() || ent.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := ent.Name()
		lower := strings.ToLower(name)
		if keepLower != "" && lower == keepLower {
			continue
		}
		if _, allowed := allowedVoicePackAudioMime(name); !allowed {
			continue
		}
		if strings.HasPrefix(lower, prefixLower) || (prevLower != "" && lower == prevLower) {
			candidate := filepath.Join(realAudioDir, name)
			if resolved, evalErr := filepath.EvalSymlinks(candidate); evalErr == nil && isSubpath(realAudioDir, resolved) {
				_ = os.Remove(resolved)
			}
		}
	}
}
