package pack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

// SynthesizeVoicePack orchestrates single-line, per-slot, or full-pack TTS generation with
// per-pack concurrency protection, batch size limits, total timeout bounds, and atomic persistence.
func (l *Loader) SynthesizeVoicePack(
	ctx context.Context,
	packID string,
	req protocol.SynthesizeVoicePackRequest,
	synthFn VoiceSynthFunc,
) (protocol.SynthesizeVoicePackResponse, error) {
	if err := ctx.Err(); err != nil {
		return protocol.SynthesizeVoicePackResponse{}, err
	}
	id := strings.TrimSpace(packID)
	if err := l.ValidateWritablePackID(id); err != nil {
		return protocol.SynthesizeVoicePackResponse{}, err
	}
	if synthFn == nil {
		return protocol.SynthesizeVoicePackResponse{}, errors.New("voice synthesis callback is nil")
	}

	targetSlot := strings.TrimSpace(req.Slot)
	targetLineID := strings.TrimSpace(req.LineID)
	if targetLineID == "" && targetSlot == "" && !req.SynthesizeAll {
		return protocol.SynthesizeVoicePackResponse{}, fmt.Errorf("%w: 请指定 lineId、slot 或 synthesizeAll: true", ErrInvalidVoicePack)
	}
	reqSpeaker := strings.TrimSpace(req.SpeakerSlot)
	if reqSpeaker != "" && !isValidSpeakerSlot(reqSpeaker) {
		return protocol.SynthesizeVoicePackResponse{}, fmt.Errorf("%w: 非法声线槽位 %q", ErrInvalidVoicePack, reqSpeaker)
	}

	release, err := l.synthGate.Acquire(id)
	if err != nil {
		return protocol.SynthesizeVoicePackResponse{}, err
	}
	defer release()

	view, err := l.GetVoicePack(ctx, id, false)
	if err != nil {
		return protocol.SynthesizeVoicePackResponse{}, err
	}

	type synthTarget struct {
		slot string
		line protocol.VoicePackLineView
	}
	targets := make([]synthTarget, 0)
	slotMatched := false
	for _, sl := range view.Slots {
		if targetSlot != "" && !strings.EqualFold(sl.Slot, targetSlot) {
			continue
		}
		if targetSlot != "" {
			slotMatched = true
		}
		for _, ln := range sl.Lines {
			if targetLineID != "" && !strings.EqualFold(ln.ID, targetLineID) {
				continue
			}
			targets = append(targets, synthTarget{slot: sl.Slot, line: ln})
		}
	}
	if targetLineID != "" && len(targets) == 0 {
		return protocol.SynthesizeVoicePackResponse{}, fmt.Errorf("%w: %s", ErrVoiceLineNotFound, targetLineID)
	}
	if targetLineID == "" && targetSlot != "" && !slotMatched {
		return protocol.SynthesizeVoicePackResponse{}, fmt.Errorf("%w: %s", ErrVoiceSlotNotFound, targetSlot)
	}

	pendingCount := 0
	for _, item := range targets {
		if req.Force || !item.line.AudioReady {
			pendingCount++
		}
	}
	if pendingCount > maxVoicePackSynthBatch {
		return protocol.SynthesizeVoicePackResponse{}, fmt.Errorf("%w: 单次批量合成最多支持 %d 条台词，请按槽位分批合成", ErrInvalidVoicePack, maxVoicePackSynthBatch)
	}

	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = "zh"
	}

	batchCtx, batchCancel := context.WithTimeout(ctx, voicePackSynthTotalTimeout)
	defer batchCancel()

	started := time.Now()
	synthesized := 0
	skipped := 0
	failed := make([]protocol.VoicePackSynthFailure, 0)
	latestView := view

	for _, item := range targets {
		if batchCtx.Err() != nil {
			msg := "请求已取消"
			if errors.Is(batchCtx.Err(), context.DeadlineExceeded) {
				msg = "批量语音合成总耗时超时"
			}
			failed = append(failed, protocol.VoicePackSynthFailure{
				Slot:   item.slot,
				LineID: item.line.ID,
				Error:  msg,
			})
			break
		}
		if !req.Force && item.line.AudioReady {
			skipped++
			continue
		}
		text := strings.TrimSpace(item.line.Text)
		if text == "" {
			failed = append(failed, protocol.VoicePackSynthFailure{
				Slot:   item.slot,
				LineID: item.line.ID,
				Error:  "台词文本为空，无法合成",
			})
			continue
		}
		effectiveSpeaker := reqSpeaker
		if effectiveSpeaker == "" {
			effectiveSpeaker = strings.TrimSpace(item.line.SpeakerSlot)
		}

		lineCtx, lineCancel := context.WithTimeout(batchCtx, 180*time.Second)
		audio, mimeType, synthErr := synthFn(lineCtx, text, lang, effectiveSpeaker)
		lineCancel()
		if synthErr != nil {
			failed = append(failed, protocol.VoicePackSynthFailure{
				Slot:   item.slot,
				LineID: item.line.ID,
				Error:  synthErr.Error(),
			})
			continue
		}
		if len(audio) == 0 {
			failed = append(failed, protocol.VoicePackSynthFailure{
				Slot:   item.slot,
				LineID: item.line.ID,
				Error:  "语音合成返回空音频",
			})
			continue
		}

		synthFilename := detectVoicePackAudioFilename(audio, mimeType)
		updatedView, saveErr := l.SaveVoicePackLineAudio(batchCtx, id, item.line.ID, audio, synthFilename)
		if saveErr != nil {
			errMsg := "保存合成音频失败"
			switch {
			case errors.Is(saveErr, ErrMediaTooLarge):
				errMsg = "合成音频体积超出 16MB 上限"
			case errors.Is(saveErr, ErrInvalidMedia):
				errMsg = "合成返回的音频格式无效"
			case errors.Is(saveErr, ErrVoiceLineNotFound):
				errMsg = "目标台词条目不存在"
			}
			failed = append(failed, protocol.VoicePackSynthFailure{
				Slot:   item.slot,
				LineID: item.line.ID,
				Error:  errMsg,
			})
			continue
		}
		latestView = updatedView
		synthesized++
	}

	return protocol.SynthesizeVoicePackResponse{
		VoicePack:   latestView,
		Synthesized: synthesized,
		Skipped:     skipped,
		Failed:      failed,
		ElapsedMS:   time.Since(started).Milliseconds(),
	}, nil
}

// collectVoicePackExportEntriesLocked returns validated voice-pack/scripts.json and referenced audio entries
// for inclusion in character-pack zip export and demo cloning.
func (l *Loader) collectVoicePackExportEntriesLocked(packDir string) []exportEntry {
	scriptsRel := voicePackDirName + "/" + voicePackScriptsFilename
	vpDir, err := safeJoin(packDir, voicePackDirName)
	if err != nil {
		return nil
	}
	if dirInfo, statErr := os.Lstat(vpDir); statErr != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	scriptsPath := filepath.Join(vpDir, voicePackScriptsFilename)
	sInfo, sErr := os.Lstat(scriptsPath)
	if sErr != nil || sInfo.IsDir() || sInfo.Mode()&os.ModeSymlink != 0 || sInfo.Size() <= 0 || sInfo.Size() > maxImportVoiceScriptsBytes {
		return nil
	}
	realScripts, err := resolveContainedFile(l.packsDir, packDir, scriptsRel)
	if err != nil {
		return nil
	}
	scripts, err := l.loadVoicePackScriptsLocked(packDir)
	if err != nil {
		return nil
	}

	entries := []exportEntry{{relPath: scriptsRel, realPath: realScripts, compress: true}}
	seen := map[string]struct{}{strings.ToLower(scriptsRel): {}}
	for _, sl := range scripts.Slots {
		for _, ln := range sl.Lines {
			fn := strings.TrimSpace(ln.AudioFilename)
			if fn == "" {
				continue
			}
			realAudio, _, _, ok := l.inspectContainedVoiceAudioLocked(packDir, fn)
			if !ok {
				continue
			}
			rel := voicePackDirName + "/" + voicePackAudioDirName + "/" + filepath.Base(realAudio)
			lower := strings.ToLower(rel)
			if _, dup := seen[lower]; dup {
				continue
			}
			seen[lower] = struct{}{}
			entries = append(entries, exportEntry{relPath: rel, realPath: realAudio, compress: true})
		}
	}
	return entries
}

// validateImportedVoicePack verifies optional voice-pack/scripts.json and voice-pack/audio/* inside an imported zip,
// marking valid files in referencedLower so unreferenced orphan files are rejected fail-closed.
func (l *Loader) validateImportedVoicePack(stageRoot, packStageDir string, seenRelLower, referencedLower map[string]struct{}) error {
	scriptsRel := voicePackDirName + "/" + voicePackScriptsFilename
	if _, hasScripts := seenRelLower[scriptsRel]; !hasScripts {
		return nil
	}
	scriptsReal, err := resolveContainedFile(stageRoot, packStageDir, scriptsRel)
	if err != nil {
		return fmt.Errorf("%w: voice-pack/scripts.json 缺失或路径越界", ErrUnsafeArchive)
	}
	sInfo, statErr := os.Stat(scriptsReal)
	if statErr != nil || sInfo.IsDir() || sInfo.Size() <= 0 || sInfo.Size() > maxImportVoiceScriptsBytes {
		return fmt.Errorf("%w: voice-pack/scripts.json 体积超出 1MB 上限或无效", ErrUnsafeArchive)
	}
	raw, err := os.ReadFile(scriptsReal)
	if err != nil {
		return fmt.Errorf("%w: 读取 voice-pack/scripts.json 失败", ErrUnsafeArchive)
	}
	var parsed voicePackScriptsFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("%w: voice-pack/scripts.json JSON 格式无效", ErrUnsafeArchive)
	}
	if len(parsed.Slots) > maxVoicePackSlots {
		return fmt.Errorf("%w: voice-pack 槽位数量超过上限", ErrUnsafeArchive)
	}
	var rawGroups []protocol.VoicePackGroup
	if parsed.Groups != nil {
		rawGroups = make([]protocol.VoicePackGroup, 0, len(parsed.Groups))
		for _, g := range parsed.Groups {
			rawGroups = append(rawGroups, protocol.VoicePackGroup{ID: g.ID, Label: g.Label})
		}
	}
	normalizedGroups, validGroupIDs, err := normalizeAndValidateVoicePackGroups(rawGroups, ErrUnsafeArchive)
	if err != nil {
		return err
	}
	parsed.Groups = normalizedGroups

	seenSlots := make(map[string]struct{}, len(parsed.Slots))
	seenLineIDs := make(map[string]struct{})
	referencedLower[scriptsRel] = struct{}{}

	for i := range parsed.Slots {
		sl := &parsed.Slots[i]
		slotSlug := strings.TrimSpace(sl.Slot)
		if !isValidVoiceSlug(slotSlug) {
			return fmt.Errorf("%w: voice-pack 槽位标识非法 %q", ErrUnsafeArchive, sl.Slot)
		}
		if _, dup := seenSlots[strings.ToLower(slotSlug)]; dup {
			return fmt.Errorf("%w: voice-pack 槽位标识重复 %q", ErrUnsafeArchive, slotSlug)
		}
		seenSlots[strings.ToLower(slotSlug)] = struct{}{}
		sl.Slot = slotSlug
		if utf8.RuneCountInString(strings.TrimSpace(sl.Label)) > maxVoiceSlotLabelRunes {
			return fmt.Errorf("%w: voice-pack 槽位名称超长", ErrUnsafeArchive)
		}
		if len(sl.Lines) > maxVoicePackLinesPerSlot {
			return fmt.Errorf("%w: voice-pack 槽位 %q 台词数超限", ErrUnsafeArchive, slotSlug)
		}
		normGroupIDs, gErr := normalizeAndValidateSlotGroupIDs(sl.GroupIDs, validGroupIDs, ErrUnsafeArchive)
		if gErr != nil {
			return gErr
		}
		sl.GroupIDs = normGroupIDs

		for j := range sl.Lines {
			ln := &sl.Lines[j]
			lineID := strings.TrimSpace(ln.ID)
			if !isValidVoiceSlug(lineID) {
				return fmt.Errorf("%w: voice-pack 台词标识非法 %q", ErrUnsafeArchive, ln.ID)
			}
			if _, dup := seenLineIDs[strings.ToLower(lineID)]; dup {
				return fmt.Errorf("%w: voice-pack 台词标识重复 %q", ErrUnsafeArchive, lineID)
			}
			seenLineIDs[strings.ToLower(lineID)] = struct{}{}
			ln.ID = lineID
			ln.Text = strings.TrimSpace(ln.Text)
			ln.BubbleText = strings.TrimSpace(ln.BubbleText)
			ln.SpeakerSlot = strings.TrimSpace(ln.SpeakerSlot)
			if ln.Text == "" || utf8.RuneCountInString(ln.Text) > maxVoiceLineTextRunes {
				return fmt.Errorf("%w: voice-pack 台词 %q 朗读文本无效", ErrUnsafeArchive, lineID)
			}
			if utf8.RuneCountInString(ln.BubbleText) > maxVoiceBubbleTextRunes {
				return fmt.Errorf("%w: voice-pack 台词 %q 气泡文本超长", ErrUnsafeArchive, lineID)
			}
			if ln.SpeakerSlot != "" && !isValidSpeakerSlot(ln.SpeakerSlot) {
				return fmt.Errorf("%w: voice-pack 台词 %q 声线槽位非法", ErrUnsafeArchive, lineID)
			}

			fn := strings.TrimSpace(ln.AudioFilename)
			if fn == "" {
				ln.AudioMime = ""
				ln.DurationSec = 0
				ln.SampleRate = 0
				ln.SizeBytes = 0
				ln.VersionTag = ""
				continue
			}
			if strings.ContainsAny(fn, `/\:`+"\x00") || fn == "." || fn == ".." || strings.HasPrefix(fn, ".") {
				return fmt.Errorf("%w: voice-pack 音频文件名非法 %q", ErrUnsafeArchive, fn)
			}
			audioRel := voicePackDirName + "/" + voicePackAudioDirName + "/" + fn
			audioReal, aErr := resolveContainedFile(stageRoot, packStageDir, audioRel)
			if aErr != nil {
				return fmt.Errorf("%w: voice-pack 音频文件 %q 缺失或越界", ErrUnsafeArchive, fn)
			}
			aInfo, stErr := os.Stat(audioReal)
			if stErr != nil || aInfo.IsDir() || aInfo.Size() <= 0 || aInfo.Size() > MaxVoicePackAudioBytes {
				return fmt.Errorf("%w: voice-pack 音频文件 %q 体积无效", ErrUnsafeArchive, fn)
			}
			audioBytes, rdErr := os.ReadFile(audioReal)
			if rdErr != nil {
				return fmt.Errorf("%w: 读取 voice-pack 音频文件 %q 失败", ErrUnsafeArchive, fn)
			}
			_, mimeType, sr, dur, valErr := validateVoicePackAudioBytes(audioBytes, fn)
			if valErr != nil {
				return fmt.Errorf("%w: voice-pack 音频文件 %q 魔数校验失败", ErrUnsafeArchive, fn)
			}
			ln.AudioFilename = filepath.Base(audioReal)
			ln.AudioMime = mimeType
			ln.SampleRate = sr
			ln.DurationSec = dur
			ln.SizeBytes = aInfo.Size()
			if strings.TrimSpace(ln.VersionTag) == "" {
				ln.VersionTag = fileVersionTag(aInfo)
			}
			referencedLower[strings.ToLower(audioRel)] = struct{}{}
		}
	}

	if parsed.Version <= 0 {
		parsed.Version = 1
	}
	if strings.TrimSpace(parsed.VersionTag) == "" {
		parsed.VersionTag = fmt.Sprintf("%d-%s", time.Now().UTC().UnixNano(), randomHex(3))
	}
	if err := writeVoicePackScriptsAtomic(filepath.Dir(scriptsReal), parsed); err != nil {
		return fmt.Errorf("rewrite validated voice-pack scripts: %w", err)
	}
	return nil
}
