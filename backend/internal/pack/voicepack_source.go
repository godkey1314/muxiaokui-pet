package pack

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

// VoicePackSnapshot is a validated, content-addressed view of a voice pack (normalized scripts plus
// SHA-256 of referenced audio bytes) used by bundle preview to diff an imported voice-pack directory
// against a local pack. Machine-local fields (VersionTag / UpdatedAt / audio filenames) are excluded.
type VoicePackSnapshot struct {
	ID     string
	Name   string
	Groups []VoicePackGroupSnapshot
	Slots  []VoicePackSlotSnapshot
	Lines  []VoicePackLineSnapshot
}

type VoicePackGroupSnapshot struct {
	ID    string
	Label string
}

type VoicePackSlotSnapshot struct {
	Slot     string
	Label    string
	GroupIDs []string
}

type VoicePackLineSnapshot struct {
	Slot        string
	LineID      string
	Text        string
	BubbleText  string
	SpeakerSlot string
	AudioSHA    string
}

// sourceVoicePack is the validated scripts + audio layout of an imported voice-pack directory
// (pack root containing optional manifest.json and voice-pack/scripts.json + voice-pack/audio/*).
type sourceVoicePack struct {
	manifestID   string
	manifestName string
	groups       []voicePackGroupRecord
	slots        []voicePackSlotRecord
	audioDir     string
}

func (sv *sourceVoicePack) readLineAudio(ln voicePackLineRecord) ([]byte, error) {
	fn := strings.TrimSpace(ln.AudioFilename)
	if fn == "" {
		return nil, nil
	}
	if sv.audioDir == "" {
		return nil, fmt.Errorf("%w: 语音包音频目录缺失（%s）", ErrInvalidVoicePack, fn)
	}
	p, err := safeJoin(sv.audioDir, fn)
	if err != nil {
		return nil, fmt.Errorf("%w: 语音包音频文件名非法 %q", ErrInvalidVoicePack, fn)
	}
	info, err := os.Lstat(p)
	if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Size() <= 0 || info.Size() > MaxVoicePackAudioBytes {
		return nil, fmt.Errorf("%w: 语音包音频文件 %q 缺失或无效", ErrInvalidVoicePack, fn)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("read voice-pack audio %q: %w", fn, err)
	}
	return data, nil
}

func (sv *sourceVoicePack) snapshot() (VoicePackSnapshot, error) {
	snap := VoicePackSnapshot{ID: sv.manifestID, Name: sv.manifestName}
	for _, g := range sv.groups {
		snap.Groups = append(snap.Groups, VoicePackGroupSnapshot{ID: g.ID, Label: g.Label})
	}
	for _, sl := range sv.slots {
		snap.Slots = append(snap.Slots, VoicePackSlotSnapshot{
			Slot:     sl.Slot,
			Label:    sl.Label,
			GroupIDs: append([]string(nil), sl.GroupIDs...),
		})
		for _, ln := range sl.Lines {
			audioSHA := ""
			if strings.TrimSpace(ln.AudioFilename) != "" {
				data, err := sv.readLineAudio(ln)
				if err != nil {
					return VoicePackSnapshot{}, err
				}
				if _, _, _, _, vErr := validateVoicePackAudioBytes(data, ln.AudioFilename); vErr != nil {
					return VoicePackSnapshot{}, fmt.Errorf("%w: 语音包音频文件 %q 校验失败: %v", ErrInvalidVoicePack, ln.AudioFilename, vErr)
				}
				sum := sha256.Sum256(data)
				audioSHA = hex.EncodeToString(sum[:])
			}
			snap.Lines = append(snap.Lines, VoicePackLineSnapshot{
				Slot:        sl.Slot,
				LineID:      ln.ID,
				Text:        ln.Text,
				BubbleText:  ln.BubbleText,
				SpeakerSlot: ln.SpeakerSlot,
				AudioSHA:    audioSHA,
			})
		}
	}
	return snap, nil
}

// parseSourceVoicePack parses and validates an extracted voice-pack directory with the same rules
// as SaveVoicePackScripts / validateImportedVoicePack.
func parseSourceVoicePack(packRootDir string) (*sourceVoicePack, error) {
	root := strings.TrimSpace(packRootDir)
	info, err := os.Lstat(root)
	if root == "" || err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: 语音包目录无效", ErrInvalidVoicePack)
	}
	out := &sourceVoicePack{}
	if mInfo, mErr := os.Lstat(filepath.Join(root, "manifest.json")); mErr == nil && !mInfo.IsDir() && mInfo.Mode()&os.ModeSymlink == 0 && mInfo.Size() > 0 && mInfo.Size() <= maxVoicePackScriptsBytes {
		if raw, rErr := os.ReadFile(filepath.Join(root, "manifest.json")); rErr == nil {
			var m Manifest
			if json.Unmarshal(raw, &m) == nil {
				out.manifestID = strings.TrimSpace(m.ID)
				out.manifestName = strings.TrimSpace(m.Name)
			}
		}
	}

	vpDir := filepath.Join(root, voicePackDirName)
	vpInfo, vpErr := os.Lstat(vpDir)
	if vpErr != nil {
		if errors.Is(vpErr, os.ErrNotExist) {
			return out, nil
		}
		return nil, fmt.Errorf("stat voice-pack dir: %w", vpErr)
	}
	if !vpInfo.IsDir() || vpInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: 非法语音包目录", ErrInvalidVoicePack)
	}
	scriptsPath := filepath.Join(vpDir, voicePackScriptsFilename)
	sInfo, sErr := os.Lstat(scriptsPath)
	if sErr != nil {
		if errors.Is(sErr, os.ErrNotExist) {
			return out, nil
		}
		return nil, fmt.Errorf("stat voice-pack scripts: %w", sErr)
	}
	if sInfo.IsDir() || sInfo.Mode()&os.ModeSymlink != 0 || sInfo.Size() <= 0 || sInfo.Size() > maxImportVoiceScriptsBytes {
		return nil, fmt.Errorf("%w: 语音包脚本文件无效或超出大小上限", ErrInvalidVoicePack)
	}
	raw, err := os.ReadFile(scriptsPath)
	if err != nil {
		return nil, fmt.Errorf("read voice-pack scripts: %w", err)
	}
	var parsed voicePackScriptsFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("%w: 语音包脚本 JSON 解析失败", ErrInvalidVoicePack)
	}
	if len(parsed.Slots) > maxVoicePackSlots {
		return nil, fmt.Errorf("%w: voice-pack 槽位数量超过上限", ErrInvalidVoicePack)
	}
	var rawGroups []protocol.VoicePackGroup
	if parsed.Groups != nil {
		rawGroups = make([]protocol.VoicePackGroup, 0, len(parsed.Groups))
		for _, g := range parsed.Groups {
			rawGroups = append(rawGroups, protocol.VoicePackGroup{ID: g.ID, Label: g.Label})
		}
	}
	normalizedGroups, validGroupIDs, err := normalizeAndValidateVoicePackGroups(rawGroups, ErrInvalidVoicePack)
	if err != nil {
		return nil, err
	}
	out.groups = normalizedGroups

	seenSlots := make(map[string]struct{}, len(parsed.Slots))
	seenLineIDs := make(map[string]struct{})
	needsAudioDir := false
	for _, sl := range parsed.Slots {
		slotSlug := strings.TrimSpace(sl.Slot)
		if !isValidVoiceSlug(slotSlug) {
			return nil, fmt.Errorf("%w: 语音包槽位标识非法 %q", ErrInvalidVoicePack, sl.Slot)
		}
		slotKey := strings.ToLower(slotSlug)
		if _, dup := seenSlots[slotKey]; dup {
			return nil, fmt.Errorf("%w: 语音包槽位标识重复 %q", ErrInvalidVoicePack, slotSlug)
		}
		seenSlots[slotKey] = struct{}{}
		label := strings.TrimSpace(sl.Label)
		if label == "" {
			label = slotSlug
		}
		if utf8.RuneCountInString(label) > maxVoiceSlotLabelRunes {
			return nil, fmt.Errorf("%w: 语音包槽位名称不能超过 %d 字符", ErrInvalidVoicePack, maxVoiceSlotLabelRunes)
		}
		if len(sl.Lines) > maxVoicePackLinesPerSlot {
			return nil, fmt.Errorf("%w: 语音包槽位 %q 台词数量超过 %d 条", ErrInvalidVoicePack, slotSlug, maxVoicePackLinesPerSlot)
		}
		groupIDs, gErr := normalizeAndValidateSlotGroupIDs(sl.GroupIDs, validGroupIDs, ErrInvalidVoicePack)
		if gErr != nil {
			return nil, gErr
		}
		lines := make([]voicePackLineRecord, 0, len(sl.Lines))
		for _, ln := range sl.Lines {
			lineID := strings.TrimSpace(ln.ID)
			if !isValidVoiceSlug(lineID) {
				return nil, fmt.Errorf("%w: 语音包台词标识非法 %q", ErrInvalidVoicePack, ln.ID)
			}
			if _, dup := seenLineIDs[strings.ToLower(lineID)]; dup {
				return nil, fmt.Errorf("%w: 语音包台词标识重复 %q", ErrInvalidVoicePack, lineID)
			}
			seenLineIDs[strings.ToLower(lineID)] = struct{}{}
			text := strings.TrimSpace(ln.Text)
			if text == "" || utf8.RuneCountInString(text) > maxVoiceLineTextRunes {
				return nil, fmt.Errorf("%w: 语音包台词 %q 朗读文本需为 1~%d 字符", ErrInvalidVoicePack, lineID, maxVoiceLineTextRunes)
			}
			bubble := strings.TrimSpace(ln.BubbleText)
			if utf8.RuneCountInString(bubble) > maxVoiceBubbleTextRunes {
				return nil, fmt.Errorf("%w: 语音包台词 %q 气泡文本不能超过 %d 字符", ErrInvalidVoicePack, lineID, maxVoiceBubbleTextRunes)
			}
			speaker := strings.TrimSpace(ln.SpeakerSlot)
			if speaker != "" && !isValidSpeakerSlot(speaker) {
				return nil, fmt.Errorf("%w: 语音包台词 %q 声线槽位非法", ErrInvalidVoicePack, lineID)
			}
			fn := strings.TrimSpace(ln.AudioFilename)
			if fn != "" {
				if strings.ContainsAny(fn, `/\:`+"\x00") || fn == "." || fn == ".." || strings.HasPrefix(fn, ".") {
					return nil, fmt.Errorf("%w: 语音包音频文件名非法 %q", ErrInvalidVoicePack, fn)
				}
				needsAudioDir = true
			}
			lines = append(lines, voicePackLineRecord{
				ID:            lineID,
				Text:          text,
				BubbleText:    bubble,
				SpeakerSlot:   speaker,
				AudioFilename: fn,
			})
		}
		out.slots = append(out.slots, voicePackSlotRecord{
			Slot:     slotSlug,
			Label:    label,
			GroupIDs: groupIDs,
			Lines:    lines,
		})
	}
	if needsAudioDir {
		audioDir := filepath.Join(vpDir, voicePackAudioDirName)
		aInfo, aErr := os.Lstat(audioDir)
		if aErr != nil || !aInfo.IsDir() || aInfo.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: 语音包音频目录缺失或非法", ErrInvalidVoicePack)
		}
		out.audioDir = audioDir
	}
	return out, nil
}

// ReadVoicePackSnapshotFromDir parses and validates an extracted bundle voice-pack directory
// (pack root with manifest.json and optional voice-pack/scripts.json + audio) into a snapshot.
func ReadVoicePackSnapshotFromDir(packRootDir string) (VoicePackSnapshot, error) {
	sv, err := parseSourceVoicePack(packRootDir)
	if err != nil {
		return VoicePackSnapshot{}, err
	}
	return sv.snapshot()
}

// VoicePackSnapshotForPack returns a content-addressed snapshot of a local pack's voice-pack scripts.
func (l *Loader) VoicePackSnapshotForPack(ctx context.Context, packID string) (VoicePackSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return VoicePackSnapshot{}, err
	}
	id := strings.TrimSpace(packID)
	if err := l.ValidatePackID(id); err != nil {
		return VoicePackSnapshot{}, err
	}
	l.mu.RLock()
	defer l.mu.RUnlock()

	m, packDir, err := l.loadManifestLocked(id)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return VoicePackSnapshot{}, fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return VoicePackSnapshot{}, err
	}
	scripts, err := l.loadVoicePackScriptsLocked(packDir)
	if err != nil {
		return VoicePackSnapshot{}, err
	}
	audioDir := filepath.Join(packDir, voicePackDirName, voicePackAudioDirName)
	snap := VoicePackSnapshot{ID: id, Name: strings.TrimSpace(m.Name)}
	for _, g := range scripts.Groups {
		snap.Groups = append(snap.Groups, VoicePackGroupSnapshot{ID: g.ID, Label: g.Label})
	}
	for _, sl := range scripts.Slots {
		snap.Slots = append(snap.Slots, VoicePackSlotSnapshot{
			Slot:     sl.Slot,
			Label:    sl.Label,
			GroupIDs: append([]string(nil), sl.GroupIDs...),
		})
		for _, ln := range sl.Lines {
			audioSHA := ""
			if fn := strings.TrimSpace(ln.AudioFilename); fn != "" && !strings.ContainsAny(fn, `/\:`+"\x00") {
				if raw, rErr := os.ReadFile(filepath.Join(audioDir, fn)); rErr == nil {
					sum := sha256.Sum256(raw)
					audioSHA = hex.EncodeToString(sum[:])
				}
			}
			snap.Lines = append(snap.Lines, VoicePackLineSnapshot{
				Slot:        sl.Slot,
				LineID:      ln.ID,
				Text:        ln.Text,
				BubbleText:  ln.BubbleText,
				SpeakerSlot: ln.SpeakerSlot,
				AudioSHA:    audioSHA,
			})
		}
	}
	return snap, nil
}

// stageRefAudioUpload validates an uploaded audio source and normalizes it into a standard
// 16kHz/mono/pcm_s16le ref.wav inside stageDir. Standard WAV inputs are accepted directly so
// recorded samples work without the portable ffmpeg runtime; other formats keep using ffmpeg.
func (l *Loader) stageRefAudioUpload(
	ctx context.Context,
	stageDir, srcTempPath, ext string,
	srcSize int64,
) (string, *MediaMeta, error) {
	if srcSize > MaxUploadAudioBytes {
		return "", nil, fmt.Errorf("%w: 参考音频体积超出 32MB 上限", ErrMediaTooLarge)
	}
	if !isAllowedUploadAudioExt(ext) {
		return "", nil, fmt.Errorf("%w: 不支持的音频扩展名 %q（支持 wav/mp3/m4a/aac/ogg/flac/webm）", ErrInvalidMedia, ext)
	}
	if ext == ".wav" && srcSize > MaxRefAudioBytes {
		return "", nil, fmt.Errorf("%w: 参考音频超出 16MB 上限，请缩短到 60 秒以内", ErrMediaTooLarge)
	}
	if err := validateAudioMagic(srcTempPath); err != nil {
		return "", nil, err
	}
	outWav := filepath.Join(stageDir, "ref.wav")
	if ext == ".wav" {
		if parsed, parseErr := parseWAVFile(srcTempPath, true); parseErr == nil &&
			parsed.AudioFormat == 1 && parsed.Channels == 1 &&
			parsed.SampleRate == 16000 && parsed.BitsPerSample == 16 {
			if err := validateStandardWAVInfo(parsed); err != nil {
				return "", nil, err
			}
			if err := copyRegularFile(srcTempPath, outWav, MaxRefAudioBytes); err != nil {
				return "", nil, err
			}
			return outWav, &MediaMeta{DurationSec: parsed.DurationSec}, nil
		}
	}
	if err := l.transcoder.TranscodeRefAudio(ctx, srcTempPath, outWav); err != nil {
		return "", nil, err
	}
	wavInfo, err := inspectStandardWAV(outWav)
	if err != nil {
		return "", nil, err
	}
	return outWav, &MediaMeta{DurationSec: wavInfo.DurationSec}, nil
}
