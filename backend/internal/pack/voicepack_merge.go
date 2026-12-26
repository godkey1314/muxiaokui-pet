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

// MergeVoicePackFromDir incrementally upserts the BundleSelection voice-pack entries from an
// extracted bundle voice-pack directory into the local pack's scripts.json. Unselected and local-only
// groups / slots / lines are preserved untouched; nothing is deleted. Line audio is re-written under
// fresh versioned filenames and stale revisions of upserted lines are removed.
func (l *Loader) MergeVoicePackFromDir(ctx context.Context, packID, packRootDir string, sel protocol.BundleSelection) (protocol.BundleAppliedSummary, error) {
	var summary protocol.BundleAppliedSummary
	if err := ctx.Err(); err != nil {
		return summary, err
	}
	id := strings.TrimSpace(packID)
	if err := l.ValidateWritablePackID(id); err != nil {
		return summary, err
	}
	src, err := parseSourceVoicePack(packRootDir)
	if err != nil {
		return summary, err
	}
	groupSel := lowerVoiceKeySet(sel.VoiceGroups)
	slotSel := lowerVoiceKeySet(sel.VoiceSlots)
	lineSel := lowerVoiceKeySet(sel.VoiceLines)

	l.mu.Lock()
	defer l.mu.Unlock()

	_, packDir, err := l.loadManifestLocked(id)
	if err != nil {
		if errors.Is(err, ErrManifestMissing) {
			return summary, fmt.Errorf("%w: %s", ErrPackNotFound, id)
		}
		return summary, err
	}
	scripts, err := l.loadVoicePackScriptsLocked(packDir)
	if err != nil {
		return summary, err
	}

	adjacentGroupIDs := func(in []string) []string {
		known := make(map[string]string, len(scripts.Groups))
		for _, g := range scripts.Groups {
			known[strings.ToLower(g.ID)] = g.ID
		}
		for _, g := range src.groups {
			if groupSel[strings.ToLower(g.ID)] {
				known[strings.ToLower(g.ID)] = g.ID
			}
		}
		var out []string
		seen := map[string]struct{}{}
		for _, raw := range in {
			canonical, ok := known[strings.ToLower(strings.TrimSpace(raw))]
			if !ok {
				continue
			}
			key := strings.ToLower(canonical)
			if _, dup := seen[key]; dup {
				continue
			}
			if len(out) >= maxVoicePackGroupsPerSlot {
				break
			}
			seen[key] = struct{}{}
			out = append(out, canonical)
		}
		return out
	}

	// 1. Upsert selected groups.
	for _, g := range src.groups {
		if !groupSel[strings.ToLower(g.ID)] {
			continue
		}
		replaced := false
		for i := range scripts.Groups {
			if strings.EqualFold(scripts.Groups[i].ID, g.ID) {
				scripts.Groups[i].Label = g.Label
				replaced = true
				break
			}
		}
		if !replaced {
			if len(scripts.Groups) >= maxVoicePackGroups {
				return summary, fmt.Errorf("%w: 语音分组数量不能超过 %d 个", ErrInvalidVoicePack, maxVoicePackGroups)
			}
			scripts.Groups = append(scripts.Groups, g)
		}
		summary.VoiceGroups = append(summary.VoiceGroups, g.ID)
	}

	now := time.Now().UTC()
	type writtenAudio struct {
		lineID     string
		newFile    string
		prevFile   string
		data       []byte
		hasNewFile bool
	}
	var pendingAudio []writtenAudio
	slotIdxByKey := make(map[string]int, len(scripts.Slots))
	for i := range scripts.Slots {
		slotIdxByKey[strings.ToLower(scripts.Slots[i].Slot)] = i
	}

	for _, sSlot := range src.slots {
		slotKey := strings.ToLower(sSlot.Slot)
		slotSelected := slotSel[slotKey]
		var selectedLines []voicePackLineRecord
		for _, ln := range sSlot.Lines {
			if lineSel[slotKey+"/"+strings.ToLower(ln.ID)] {
				selectedLines = append(selectedLines, ln)
			}
		}
		if !slotSelected && len(selectedLines) == 0 {
			continue
		}
		targetIdx, exists := slotIdxByKey[slotKey]
		if !exists {
			if len(scripts.Slots) >= maxVoicePackSlots {
				return summary, fmt.Errorf("%w: 状态槽位数量不能超过 %d 个", ErrInvalidVoicePack, maxVoicePackSlots)
			}
			scripts.Slots = append(scripts.Slots, voicePackSlotRecord{
				Slot:     sSlot.Slot,
				Label:    sSlot.Label,
				GroupIDs: adjacentGroupIDs(sSlot.GroupIDs),
				Lines:    []voicePackLineRecord{},
			})
			targetIdx = len(scripts.Slots) - 1
			slotIdxByKey[slotKey] = targetIdx
			summary.VoiceSlots = append(summary.VoiceSlots, sSlot.Slot)
		} else if slotSelected {
			scripts.Slots[targetIdx].Label = sSlot.Label
			scripts.Slots[targetIdx].GroupIDs = adjacentGroupIDs(sSlot.GroupIDs)
			summary.VoiceSlots = append(summary.VoiceSlots, scripts.Slots[targetIdx].Slot)
		}

		for _, ln := range selectedLines {
			// Load and validate source audio up front so nothing is written on invalid input.
			data, aErr := src.readLineAudio(ln)
			if aErr != nil {
				return summary, aErr
			}
			newRec := voicePackLineRecord{
				ID:          ln.ID,
				Text:        ln.Text,
				BubbleText:  ln.BubbleText,
				SpeakerSlot: ln.SpeakerSlot,
				UpdatedAt:   now.Format(time.RFC3339Nano),
			}
			wa := writtenAudio{lineID: ln.ID}
			if len(data) > 0 {
				ext, mimeType, sampleRate, durationSec, vErr := validateVoicePackAudioBytes(data, ln.AudioFilename)
				if vErr != nil {
					return summary, fmt.Errorf("%w: 语音包台词 %q 音频校验失败: %v", ErrInvalidVoicePack, ln.ID, vErr)
				}
				vTag := fmt.Sprintf("%d-%s", now.UnixNano(), randomHex(3))
				newRec.AudioFilename = fmt.Sprintf("%s.%s%s", ln.ID, vTag, ext)
				newRec.AudioMime = mimeType
				newRec.DurationSec = durationSec
				newRec.SampleRate = sampleRate
				newRec.SizeBytes = int64(len(data))
				newRec.VersionTag = vTag
				wa.newFile = newRec.AudioFilename
				wa.data = data
				wa.hasNewFile = true
			}

			// Locate any existing line with the same ID (line IDs are pack-global).
			existedSlotIdx, existedLineIdx := -1, -1
			for i := range scripts.Slots {
				for j := range scripts.Slots[i].Lines {
					if strings.EqualFold(scripts.Slots[i].Lines[j].ID, ln.ID) {
						existedSlotIdx, existedLineIdx = i, j
						break
					}
				}
				if existedSlotIdx >= 0 {
					break
				}
			}
			if existedSlotIdx >= 0 {
				prev := scripts.Slots[existedSlotIdx].Lines[existedLineIdx]
				wa.prevFile = strings.TrimSpace(prev.AudioFilename)
				if existedSlotIdx == targetIdx {
					scripts.Slots[targetIdx].Lines[existedLineIdx] = newRec
				} else {
					scripts.Slots[existedSlotIdx].Lines = append(
						scripts.Slots[existedSlotIdx].Lines[:existedLineIdx],
						scripts.Slots[existedSlotIdx].Lines[existedLineIdx+1:]...,
					)
					if len(scripts.Slots[targetIdx].Lines) >= maxVoicePackLinesPerSlot {
						return summary, fmt.Errorf("%w: 槽位 %q 的台词数量不能超过 %d 条", ErrInvalidVoicePack, scripts.Slots[targetIdx].Slot, maxVoicePackLinesPerSlot)
					}
					scripts.Slots[targetIdx].Lines = append(scripts.Slots[targetIdx].Lines, newRec)
				}
			} else {
				if len(scripts.Slots[targetIdx].Lines) >= maxVoicePackLinesPerSlot {
					return summary, fmt.Errorf("%w: 槽位 %q 的台词数量不能超过 %d 条", ErrInvalidVoicePack, scripts.Slots[targetIdx].Slot, maxVoicePackLinesPerSlot)
				}
				scripts.Slots[targetIdx].Lines = append(scripts.Slots[targetIdx].Lines, newRec)
			}
			pendingAudio = append(pendingAudio, wa)
			summary.VoiceLines = append(summary.VoiceLines, scripts.Slots[targetIdx].Slot+"/"+ln.ID)
		}
	}

	if len(summary.VoiceGroups) == 0 && len(summary.VoiceSlots) == 0 && len(summary.VoiceLines) == 0 {
		return protocol.BundleAppliedSummary{}, nil
	}

	// 2. Write new audio revisions, then commit scripts.json atomically; remove written audio on failure.
	var writtenPaths []string
	cleanupWritten := func() {
		for _, p := range writtenPaths {
			_ = os.Remove(p)
		}
	}
	hasNewAudio := false
	for _, wa := range pendingAudio {
		if wa.hasNewFile {
			hasNewAudio = true
			break
		}
	}
	var vpDir string
	if hasNewAudio {
		audioDir, dErr := l.ensureVoicePackDirLocked(packDir, true)
		if dErr != nil {
			return protocol.BundleAppliedSummary{}, dErr
		}
		vpDir = filepath.Dir(audioDir)
		for _, wa := range pendingAudio {
			if !wa.hasNewFile {
				continue
			}
			dstPath, jErr := safeJoin(audioDir, wa.newFile)
			if jErr != nil {
				cleanupWritten()
				return protocol.BundleAppliedSummary{}, fmt.Errorf("%w: 目标音频路径无效", ErrInvalidVoicePack)
			}
			if wErr := writeBytesAtomic(audioDir, dstPath, wa.data); wErr != nil {
				cleanupWritten()
				return protocol.BundleAppliedSummary{}, fmt.Errorf("write voice pack audio: %w", wErr)
			}
			writtenPaths = append(writtenPaths, dstPath)
		}
	} else {
		dir, dErr := l.ensureVoicePackDirLocked(packDir, false)
		if dErr != nil {
			return protocol.BundleAppliedSummary{}, dErr
		}
		vpDir = dir
	}

	scripts.Version = 1
	scripts.VersionTag = fmt.Sprintf("%d-%s", now.UnixNano(), randomHex(3))
	scripts.UpdatedAt = now.Format(time.RFC3339Nano)
	if err := writeVoicePackScriptsAtomic(vpDir, scripts); err != nil {
		cleanupWritten()
		return protocol.BundleAppliedSummary{}, err
	}

	// 3. Best-effort cleanup of superseded audio revisions for upserted lines.
	for _, wa := range pendingAudio {
		keep := ""
		if wa.hasNewFile {
			keep = wa.newFile
		}
		l.removeOtherVoiceAudioFilesLocked(packDir, wa.lineID, keep, wa.prevFile)
	}
	return summary, nil
}

func lowerVoiceKeySet(keys []string) map[string]bool {
	out := make(map[string]bool, len(keys))
	for _, raw := range keys {
		if k := strings.ToLower(strings.TrimSpace(raw)); k != "" {
			out[k] = true
		}
	}
	return out
}
