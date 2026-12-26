package pack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

const (
	voicePackDirName            = "voice-pack"
	voicePackScriptsFilename    = "scripts.json"
	voicePackAudioDirName       = "audio"
	MaxVoicePackAudioBytes      = 16 * 1024 * 1024
	maxVoicePackScriptsBytes    = 2 * 1024 * 1024
	maxImportVoiceScriptsBytes  = maxVoicePackScriptsBytes
	maxVoicePackSlots           = 128
	maxVoicePackLinesPerSlot    = 32
	maxVoicePackSynthBatch      = 64
	voicePackSynthTotalTimeout  = 15 * time.Minute
	maxVoiceSlotLabelRunes      = 60
	maxVoicePackGroups          = 32
	maxVoicePackGroupsPerSlot   = 8
	maxVoicePackGroupLabelRunes = 32
	maxVoiceLineTextRunes       = 500
	maxVoiceBubbleTextRunes     = 500
	maxVoiceSpeakerRunes        = 64
)

var (
	ErrInvalidVoicePack   = errors.New("invalid voice pack payload")
	ErrVoiceLineNotFound  = errors.New("voice pack line not found")
	ErrVoiceSlotNotFound  = errors.New("voice pack slot not found")
	ErrVoiceAudioMissing  = errors.New("voice pack line audio not found")
	ErrVoicePackSynthBusy = errors.New("voice pack synthesis already in progress")
)

// VoiceSynthFunc abstracts per-line TTS synthesis for voice-pack batch generation.
type VoiceSynthFunc func(ctx context.Context, text, language, speakerSlot string) (audio []byte, mimeType string, err error)

type voicePackLineRecord struct {
	ID            string  `json:"id"`
	Text          string  `json:"text"`
	BubbleText    string  `json:"bubbleText"`
	SpeakerSlot   string  `json:"speakerSlot,omitempty"`
	AudioFilename string  `json:"audioFilename,omitempty"`
	AudioMime     string  `json:"audioMime,omitempty"`
	DurationSec   float64 `json:"durationSec,omitempty"`
	SampleRate    int     `json:"sampleRate,omitempty"`
	SizeBytes     int64   `json:"sizeBytes,omitempty"`
	VersionTag    string  `json:"versionTag,omitempty"`
	UpdatedAt     string  `json:"updatedAt,omitempty"`
}

type voicePackGroupRecord struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type voicePackSlotRecord struct {
	Slot     string                `json:"slot"`
	Label    string                `json:"label"`
	Builtin  bool                  `json:"builtin,omitempty"`
	GroupIDs []string              `json:"groupIds,omitempty"`
	Lines    []voicePackLineRecord `json:"lines"`
}

type voicePackScriptsFile struct {
	Version    int                    `json:"version"`
	VersionTag string                 `json:"versionTag"`
	UpdatedAt  string                 `json:"updatedAt,omitempty"`
	Groups     []voicePackGroupRecord `json:"groups"`
	Slots      []voicePackSlotRecord  `json:"slots"`
}

// GetVoicePack returns the voice-pack script catalog and audio readiness for a character pack.
// When publicMode is true, audio URLs point to `/api/pack/active/voice-pack/audio/{lineId}?v={vTag}`;
// otherwise they point to `/api/studio/packs/{packId}/voice-pack/audio/{lineId}?v={vTag}`.
func (l *Loader) GetVoicePack(ctx context.Context, packID string, publicMode bool) (protocol.VoicePackView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.VoicePackView{}, err
	}
	id := strings.TrimSpace(packID)
	if err := l.ValidatePackID(id); err != nil {
		return protocol.VoicePackView{}, err
	}

	l.mu.RLock()
	defer l.mu.RUnlock()

	_, packDir, err := l.loadManifestLocked(id)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return protocol.VoicePackView{}, fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return protocol.VoicePackView{}, err
	}
	return l.buildVoicePackViewLocked(id, packDir, publicMode)
}

// GetActiveVoicePack returns the public read-only voice-pack view of the active character pack.
func (l *Loader) GetActiveVoicePack(ctx context.Context) (protocol.VoicePackView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.VoicePackView{}, err
	}
	l.mu.RLock()
	defer l.mu.RUnlock()

	packID, _, packDir, err := l.loadActiveManifestLocked(ctx)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return protocol.VoicePackView{}, fmt.Errorf("%w: active pack", ErrPackNotFound)
		}
		return protocol.VoicePackView{}, err
	}
	return l.buildVoicePackViewLocked(packID, packDir, true)
}

// SaveVoicePackScripts validates and atomically persists packs/<id>/voice-pack/scripts.json,
// preserving existing audio metadata for retained line IDs and cleaning up orphan audio files.
func (l *Loader) SaveVoicePackScripts(ctx context.Context, packID string, req protocol.UpdateVoicePackRequest) (protocol.VoicePackView, error) {
	if err := ctx.Err(); err != nil {
		return protocol.VoicePackView{}, err
	}
	id := strings.TrimSpace(packID)
	if err := l.ValidateWritablePackID(id); err != nil {
		return protocol.VoicePackView{}, err
	}
	if len(req.Slots) > maxVoicePackSlots {
		return protocol.VoicePackView{}, fmt.Errorf("%w: 状态槽位数量不能超过 %d 个", ErrInvalidVoicePack, maxVoicePackSlots)
	}
	normalizedGroups, validGroupIDs, err := normalizeAndValidateVoicePackGroups(req.Groups, ErrInvalidVoicePack)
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

	existing, err := l.loadVoicePackScriptsLocked(packDir)
	if err != nil {
		return protocol.VoicePackView{}, err
	}
	existingLines := make(map[string]voicePackLineRecord)
	existingSlotBuiltin := make(map[string]bool)
	for _, sl := range existing.Slots {
		existingSlotBuiltin[strings.ToLower(sl.Slot)] = sl.Builtin
		for _, ln := range sl.Lines {
			existingLines[strings.ToLower(ln.ID)] = ln
		}
	}

	seenSlots := make(map[string]struct{}, len(req.Slots))
	seenLineIDs := make(map[string]struct{})
	keepFilesLower := make(map[string]struct{})
	newSlots := make([]voicePackSlotRecord, 0, len(req.Slots))

	for _, slotIn := range req.Slots {
		slotSlug := strings.TrimSpace(slotIn.Slot)
		if !isValidVoiceSlug(slotSlug) {
			return protocol.VoicePackView{}, fmt.Errorf("%w: 非法槽位标识 %q（仅支持小写字母/数字开头的 1~64 位 slug）", ErrInvalidVoicePack, slotIn.Slot)
		}
		slotKey := strings.ToLower(slotSlug)
		if _, dup := seenSlots[slotKey]; dup {
			return protocol.VoicePackView{}, fmt.Errorf("%w: 槽位标识重复 %q", ErrInvalidVoicePack, slotSlug)
		}
		seenSlots[slotKey] = struct{}{}

		label := strings.TrimSpace(slotIn.Label)
		if label == "" {
			label = slotSlug
		}
		if utf8.RuneCountInString(label) > maxVoiceSlotLabelRunes {
			return protocol.VoicePackView{}, fmt.Errorf("%w: 槽位名称不能超过 %d 字符", ErrInvalidVoicePack, maxVoiceSlotLabelRunes)
		}
		if len(slotIn.Lines) > maxVoicePackLinesPerSlot {
			return protocol.VoicePackView{}, fmt.Errorf("%w: 槽位 %q 的台词数量不能超过 %d 条", ErrInvalidVoicePack, slotSlug, maxVoicePackLinesPerSlot)
		}
		slotGroupIDs, err := normalizeAndValidateSlotGroupIDs(slotIn.GroupIDs, validGroupIDs, ErrInvalidVoicePack)
		if err != nil {
			return protocol.VoicePackView{}, err
		}

		lines := make([]voicePackLineRecord, 0, len(slotIn.Lines))
		for idx, lineIn := range slotIn.Lines {
			lineID := strings.TrimSpace(lineIn.ID)
			if lineID == "" {
				lineID = generateUniqueVoiceLineID(slotSlug, idx+1, seenLineIDs)
			} else if !isValidVoiceSlug(lineID) {
				return protocol.VoicePackView{}, fmt.Errorf("%w: 非法台词标识 %q", ErrInvalidVoicePack, lineIn.ID)
			}
			lineKey := strings.ToLower(lineID)
			if _, dup := seenLineIDs[lineKey]; dup {
				return protocol.VoicePackView{}, fmt.Errorf("%w: 台词标识重复 %q", ErrInvalidVoicePack, lineID)
			}
			seenLineIDs[lineKey] = struct{}{}

			text := strings.TrimSpace(lineIn.Text)
			if text == "" || utf8.RuneCountInString(text) > maxVoiceLineTextRunes {
				return protocol.VoicePackView{}, fmt.Errorf("%w: 台词 %q 的朗读文本需为 1~%d 字符", ErrInvalidVoicePack, lineID, maxVoiceLineTextRunes)
			}
			bubbleText := strings.TrimSpace(lineIn.BubbleText)
			if utf8.RuneCountInString(bubbleText) > maxVoiceBubbleTextRunes {
				return protocol.VoicePackView{}, fmt.Errorf("%w: 台词 %q 的气泡文本不能超过 %d 字符", ErrInvalidVoicePack, lineID, maxVoiceBubbleTextRunes)
			}
			speakerSlot := strings.TrimSpace(lineIn.SpeakerSlot)
			if speakerSlot != "" && !isValidSpeakerSlot(speakerSlot) {
				return protocol.VoicePackView{}, fmt.Errorf("%w: 非法声线槽位 %q", ErrInvalidVoicePack, speakerSlot)
			}

			rec := voicePackLineRecord{
				ID:          lineID,
				Text:        text,
				BubbleText:  bubbleText,
				SpeakerSlot: speakerSlot,
			}
			// Retain existing audio only when spoken text and speaker slot are unchanged;
			// editing bubbleText or slot labels preserves cached audio, while changing text/speaker invalidates it.
			if prev, existed := existingLines[lineKey]; existed {
				if strings.TrimSpace(prev.Text) == text && strings.TrimSpace(prev.SpeakerSlot) == speakerSlot {
					rec.AudioFilename = prev.AudioFilename
					rec.AudioMime = prev.AudioMime
					rec.DurationSec = prev.DurationSec
					rec.SampleRate = prev.SampleRate
					rec.SizeBytes = prev.SizeBytes
					rec.VersionTag = prev.VersionTag
					rec.UpdatedAt = prev.UpdatedAt
					if fn := strings.TrimSpace(prev.AudioFilename); fn != "" {
						keepFilesLower[strings.ToLower(fn)] = struct{}{}
					}
				}
			}
			lines = append(lines, rec)
		}

		newSlots = append(newSlots, voicePackSlotRecord{
			Slot:     slotSlug,
			Label:    label,
			Builtin:  existingSlotBuiltin[slotKey],
			GroupIDs: slotGroupIDs,
			Lines:    lines,
		})
	}

	vpDir, err := l.ensureVoicePackDirLocked(packDir, false)
	if err != nil {
		return protocol.VoicePackView{}, err
	}

	now := time.Now().UTC()
	updated := voicePackScriptsFile{
		Version:    1,
		VersionTag: fmt.Sprintf("%d-%s", now.UnixNano(), randomHex(3)),
		UpdatedAt:  now.Format(time.RFC3339Nano),
		Groups:     normalizedGroups,
		Slots:      newSlots,
	}
	if err := writeVoicePackScriptsAtomic(vpDir, updated); err != nil {
		return protocol.VoicePackView{}, err
	}

	// Best-effort cleanup of orphan and invalidated audio files after scripts.json commits.
	l.cleanupOrphanVoicePackAudioLocked(packDir, keepFilesLower)

	return l.buildVoicePackViewFromScriptsLocked(id, packDir, updated, false), nil
}

func (l *Loader) buildVoicePackViewLocked(packID, packDir string, publicMode bool) (protocol.VoicePackView, error) {
	scripts, err := l.loadVoicePackScriptsLocked(packDir)
	if err != nil {
		return protocol.VoicePackView{}, err
	}
	return l.buildVoicePackViewFromScriptsLocked(packID, packDir, scripts, publicMode), nil
}

func (l *Loader) buildVoicePackViewFromScriptsLocked(packID, packDir string, scripts voicePackScriptsFile, publicMode bool) protocol.VoicePackView {
	var groups []protocol.VoicePackGroup
	validGroupIDs := make(map[string]string, len(scripts.Groups))
	if scripts.Groups != nil {
		groups = make([]protocol.VoicePackGroup, 0, len(scripts.Groups))
		for _, grp := range scripts.Groups {
			gid := strings.TrimSpace(grp.ID)
			glabel := strings.TrimSpace(grp.Label)
			if gid == "" || glabel == "" || !isValidVoiceSlug(gid) || isReservedVoiceGroupID(gid) {
				continue
			}
			key := strings.ToLower(gid)
			if _, dup := validGroupIDs[key]; dup {
				continue
			}
			validGroupIDs[key] = gid
			groups = append(groups, protocol.VoicePackGroup{
				ID:    gid,
				Label: glabel,
			})
		}
	}

	slots := make([]protocol.VoicePackSlotView, 0, len(scripts.Slots))
	for _, sl := range scripts.Slots {
		lines := make([]protocol.VoicePackLineView, 0, len(sl.Lines))
		for _, ln := range sl.Lines {
			lineView := protocol.VoicePackLineView{
				ID:          ln.ID,
				Text:        ln.Text,
				BubbleText:  ln.BubbleText,
				SpeakerSlot: ln.SpeakerSlot,
				UpdatedAt:   ln.UpdatedAt,
			}
			if filename := strings.TrimSpace(ln.AudioFilename); filename != "" {
				if realPath, mimeType, info, ok := l.inspectContainedVoiceAudioLocked(packDir, filename); ok {
					vTag := strings.TrimSpace(ln.VersionTag)
					if vTag == "" {
						vTag = fileVersionTag(info)
					}
					lineView.AudioReady = true
					lineView.AudioFilename = filepath.Base(realPath)
					lineView.AudioMime = mimeType
					lineView.DurationSec = round2(ln.DurationSec)
					lineView.SampleRate = ln.SampleRate
					lineView.SizeBytes = info.Size()
					lineView.VersionTag = vTag
					if publicMode {
						lineView.AudioURL = fmt.Sprintf("/api/pack/active/voice-pack/audio/%s?p=%s&v=%s", url.PathEscape(ln.ID), url.QueryEscape(packID), url.QueryEscape(vTag))
					} else {
						lineView.AudioURL = fmt.Sprintf("/api/studio/packs/%s/voice-pack/audio/%s?v=%s", url.PathEscape(packID), url.PathEscape(ln.ID), url.QueryEscape(vTag))
					}
				}
			}
			lines = append(lines, lineView)
		}
		var groupIDs []string
		if len(sl.GroupIDs) > 0 && len(validGroupIDs) > 0 {
			seenSlotGroups := make(map[string]struct{}, len(sl.GroupIDs))
			for _, rawGID := range sl.GroupIDs {
				key := strings.ToLower(strings.TrimSpace(rawGID))
				canonical, ok := validGroupIDs[key]
				if !ok {
					continue
				}
				if _, dup := seenSlotGroups[key]; dup {
					continue
				}
				seenSlotGroups[key] = struct{}{}
				groupIDs = append(groupIDs, canonical)
			}
		}
		slots = append(slots, protocol.VoicePackSlotView{
			Slot:     sl.Slot,
			Label:    sl.Label,
			Builtin:  sl.Builtin,
			GroupIDs: groupIDs,
			Lines:    lines,
		})
	}
	vTag := strings.TrimSpace(scripts.VersionTag)
	if vTag == "" {
		vTag = "empty"
	}
	return protocol.VoicePackView{
		PackID:     packID,
		ReadOnly:   l.ValidateWritablePackID(packID) != nil,
		VersionTag: vTag,
		Groups:     groups,
		Slots:      slots,
	}
}

func (l *Loader) loadVoicePackScriptsLocked(packDir string) (voicePackScriptsFile, error) {
	empty := voicePackScriptsFile{
		Version:    1,
		VersionTag: "empty",
		Slots:      []voicePackSlotRecord{},
	}
	vpDir, err := safeJoin(packDir, voicePackDirName)
	if err != nil {
		return empty, fmt.Errorf("invalid voice-pack dir: %w", err)
	}
	dirInfo, statErr := os.Lstat(vpDir)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return empty, nil
		}
		return empty, fmt.Errorf("stat voice-pack dir: %w", statErr)
	}
	if !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return empty, fmt.Errorf("%w: 非法语音包目录", ErrInvalidVoicePack)
	}
	scriptsRel := filepath.ToSlash(filepath.Join(voicePackDirName, voicePackScriptsFilename))
	scriptsPath := filepath.Join(vpDir, voicePackScriptsFilename)
	sInfo, sErr := os.Lstat(scriptsPath)
	if sErr != nil {
		if errors.Is(sErr, os.ErrNotExist) {
			return empty, nil
		}
		return empty, fmt.Errorf("stat voice-pack scripts: %w", sErr)
	}
	if sInfo.IsDir() || sInfo.Mode()&os.ModeSymlink != 0 || sInfo.Size() > maxVoicePackScriptsBytes {
		return empty, fmt.Errorf("%w: 语音包脚本文件无效", ErrInvalidVoicePack)
	}
	realScripts, err := resolveContainedFile(l.packsDir, packDir, scriptsRel)
	if err != nil {
		return empty, fmt.Errorf("%w: 语音包脚本路径越界", ErrInvalidVoicePack)
	}
	raw, err := os.ReadFile(realScripts)
	if err != nil {
		return empty, fmt.Errorf("read voice-pack scripts: %w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return empty, nil
	}
	var parsed voicePackScriptsFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return empty, fmt.Errorf("%w: 语音包脚本 JSON 解析失败", ErrInvalidVoicePack)
	}
	if parsed.Version <= 0 {
		parsed.Version = 1
	}
	if parsed.Slots == nil {
		parsed.Slots = []voicePackSlotRecord{}
	}
	for i := range parsed.Slots {
		if parsed.Slots[i].Lines == nil {
			parsed.Slots[i].Lines = []voicePackLineRecord{}
		}
	}
	return parsed, nil
}

func writeVoicePackScriptsAtomic(vpDir string, scripts voicePackScriptsFile) error {
	raw, err := json.MarshalIndent(scripts, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal voice-pack scripts: %w", err)
	}
	raw = append(raw, '\n')
	dstPath := filepath.Join(vpDir, voicePackScriptsFilename)
	return writeBytesAtomic(vpDir, dstPath, raw)
}

func writeBytesAtomic(dir, dstPath string, data []byte) error {
	tmpPath := filepath.Join(dir, ".tmp."+randomHex(4)+".part")
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := fsutil.RenameWithRetry(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace target file: %w", err)
	}
	return nil
}
