package pack

import (
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

func detectVoicePackAudioFilename(data []byte, mimeType string) string {
	if len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE" {
		return "synth.wav"
	}
	if isValidOGGHeader(data) {
		return "synth.ogg"
	}
	if isValidMP3Bytes(data) {
		return "synth.mp3"
	}
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "audio/mpeg":
		return "synth.mp3"
	case "audio/ogg":
		return "synth.ogg"
	default:
		return "synth.wav"
	}
}

func validateVoicePackAudioBytes(data []byte, origFilename string) (ext, mimeType string, sampleRate int, durationSec float64, err error) {
	origExt := strings.ToLower(filepath.Ext(strings.TrimSpace(origFilename)))
	switch {
	case len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE":
		if origExt != "" && origExt != ".wav" {
			return "", "", 0, 0, fmt.Errorf("%w: 文件扩展名与 WAV 内容不匹配", ErrInvalidMedia)
		}
		sr, dur, parseErr := parseWAVBytesMetadata(data)
		if parseErr != nil {
			return "", "", 0, 0, fmt.Errorf("%w: WAV 音频结构无效（%v）", ErrInvalidMedia, parseErr)
		}
		return ".wav", "audio/wav", sr, dur, nil

	case isValidMP3Bytes(data):
		if origExt != "" && origExt != ".mp3" {
			return "", "", 0, 0, fmt.Errorf("%w: 文件扩展名与 MP3 内容不匹配", ErrInvalidMedia)
		}
		return ".mp3", "audio/mpeg", 0, 0, nil

	case isValidOGGHeader(data):
		if origExt != "" && origExt != ".ogg" {
			return "", "", 0, 0, fmt.Errorf("%w: 文件扩展名与 OGG 内容不匹配", ErrInvalidMedia)
		}
		return ".ogg", "audio/ogg", 0, 0, nil

	default:
		return "", "", 0, 0, fmt.Errorf("%w: 仅支持真实 WAV / MP3 / OGG 音频文件", ErrInvalidMedia)
	}
}

func isValidMPEGFrameHeader(hdr []byte) bool {
	if len(hdr) < 4 {
		return false
	}
	if hdr[0] != 0xFF || (hdr[1]&0xE0) != 0xE0 {
		return false
	}
	// Version bits (01 is reserved), Layer bits (00 is reserved).
	if (hdr[1]&0x18) == 0x08 || (hdr[1]&0x06) == 0x00 {
		return false
	}
	// Bitrate index 1111 is invalid; sample rate index 11 is reserved.
	if (hdr[2]&0xF0) == 0xF0 || (hdr[2]&0x0C) == 0x0C {
		return false
	}
	return true
}

func isValidMP3Bytes(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	if isValidMPEGFrameHeader(data[:4]) {
		return true
	}
	if len(data) < 14 || string(data[0:3]) != "ID3" {
		return false
	}
	// ID3v2 major version 2..4, revision != 0xFF, synchsafe 7-bit size bytes.
	if data[3] < 2 || data[3] > 4 || data[4] == 0xFF {
		return false
	}
	if (data[6]|data[7]|data[8]|data[9])&0x80 != 0 {
		return false
	}
	tagSize := int(data[6])<<21 | int(data[7])<<14 | int(data[8])<<7 | int(data[9])
	payloadOff := 10 + tagSize
	if payloadOff < 10 || payloadOff+4 > len(data) {
		return false
	}
	// Skip bounded zero padding after ID3v2 tag to find the first valid MPEG audio frame.
	limit := payloadOff + 2048
	if limit > len(data)-4 {
		limit = len(data) - 4
	}
	for off := payloadOff; off <= limit; off++ {
		if data[off] == 0x00 {
			continue
		}
		return isValidMPEGFrameHeader(data[off : off+4])
	}
	return false
}

func isValidOGGHeader(data []byte) bool {
	// RFC 3533 Ogg page header is at least 27 bytes: "OggS" + version(0x00) + ... + page_segments(byte 26).
	if len(data) < 27 || string(data[0:4]) != "OggS" || data[4] != 0x00 {
		return false
	}
	pageSegments := int(data[26])
	return 27+pageSegments <= len(data)
}

func parseWAVBytesMetadata(data []byte) (sampleRate int, durationSec float64, err error) {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0, 0, errors.New("missing RIFF/WAVE header")
	}
	var (
		byteRate uint32
		dataSize int64
		hasFmt   bool
		hasData  bool
	)
	offset := 12
	for offset+8 <= len(data) {
		chunkID := string(data[offset : offset+4])
		chunkSize := int64(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		payloadStart := offset + 8
		if chunkSize < 0 || int64(payloadStart)+chunkSize > int64(len(data)) {
			return 0, 0, errors.New("wav chunk truncated")
		}
		switch chunkID {
		case "fmt ":
			if chunkSize < 16 {
				return 0, 0, errors.New("wav fmt chunk too short")
			}
			sampleRate = int(binary.LittleEndian.Uint32(data[payloadStart+4 : payloadStart+8]))
			byteRate = binary.LittleEndian.Uint32(data[payloadStart+8 : payloadStart+12])
			hasFmt = true
		case "data":
			dataSize = chunkSize
			hasData = true
		}
		offset = payloadStart + int(chunkSize)
		if chunkSize%2 == 1 {
			offset++
		}
		if hasFmt && hasData {
			break
		}
	}
	if !hasFmt || !hasData || sampleRate <= 0 || byteRate == 0 || dataSize <= 0 {
		return 0, 0, errors.New("incomplete wav fmt/data chunks")
	}
	return sampleRate, round2(float64(dataSize) / float64(byteRate)), nil
}

func allowedVoicePackAudioMime(filename string) (string, bool) {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(filename))) {
	case ".wav":
		return "audio/wav", true
	case ".mp3":
		return "audio/mpeg", true
	case ".ogg":
		return "audio/ogg", true
	default:
		return "", false
	}
}

func findVoiceLineIndices(slots []voicePackSlotRecord, lineID string) (int, int) {
	for i := range slots {
		for j := range slots[i].Lines {
			if strings.EqualFold(slots[i].Lines[j].ID, lineID) {
				return i, j
			}
		}
	}
	return -1, -1
}

func generateUniqueVoiceLineID(slotSlug string, seq int, usedLower map[string]struct{}) string {
	prefix := slotSlug
	if len(prefix) > 40 {
		prefix = strings.TrimRight(prefix[:40], "-_")
	}
	if prefix == "" {
		prefix = "line"
	}
	base := fmt.Sprintf("%s-%02d", prefix, seq)
	if isValidVoiceSlug(base) {
		if _, dup := usedLower[strings.ToLower(base)]; !dup {
			return base
		}
	}
	for i := 0; i < 32; i++ {
		cand := fmt.Sprintf("%s-%s", prefix, randomHex(3))
		if isValidVoiceSlug(cand) {
			if _, dup := usedLower[strings.ToLower(cand)]; !dup {
				return cand
			}
		}
	}
	return fmt.Sprintf("line-%s", randomHex(6))
}

func isValidVoiceSlug(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	first := s[0]
	if !((first >= 'a' && first <= 'z') || (first >= '0' && first <= '9')) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return !isWindowsReservedDeviceName(s)
}

func isValidSpeakerSlot(s string) bool {
	if len(s) == 0 || len(s) > maxVoiceSpeakerRunes {
		return false
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func isReservedVoiceGroupID(id string) bool {
	lower := strings.ToLower(strings.TrimSpace(id))
	return lower == "all" || lower == "ungrouped"
}

func normalizeAndValidateVoicePackGroups(in []protocol.VoicePackGroup, sentinel error) ([]voicePackGroupRecord, map[string]string, error) {
	if len(in) > maxVoicePackGroups {
		return nil, nil, fmt.Errorf("%w: 语音分组数量不能超过 %d 个", sentinel, maxVoicePackGroups)
	}
	if in == nil {
		return nil, map[string]string{}, nil
	}
	if len(in) == 0 {
		// Preserve non-nil empty slice so explicitly cleared groups serialize as `"groups": []`
		// instead of collapsing into legacy unconfigured (`null`).
		return []voicePackGroupRecord{}, map[string]string{}, nil
	}
	out := make([]voicePackGroupRecord, 0, len(in))
	validIDs := make(map[string]string, len(in))
	for _, grp := range in {
		id := strings.TrimSpace(grp.ID)
		if !isValidVoiceSlug(id) || isReservedVoiceGroupID(id) {
			return nil, nil, fmt.Errorf("%w: 非法语音分组标识 %q", sentinel, grp.ID)
		}
		key := strings.ToLower(id)
		if _, dup := validIDs[key]; dup {
			return nil, nil, fmt.Errorf("%w: 语音分组标识重复 %q", sentinel, id)
		}
		label := strings.TrimSpace(grp.Label)
		if label == "" || utf8.RuneCountInString(label) > maxVoicePackGroupLabelRunes {
			return nil, nil, fmt.Errorf("%w: 语音分组名称需为 1~%d 字符", sentinel, maxVoicePackGroupLabelRunes)
		}
		validIDs[key] = id
		out = append(out, voicePackGroupRecord{
			ID:    id,
			Label: label,
		})
	}
	return out, validIDs, nil
}

func normalizeAndValidateSlotGroupIDs(in []string, validGroupIDs map[string]string, sentinel error) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		gid := strings.TrimSpace(raw)
		if gid == "" {
			continue
		}
		if !isValidVoiceSlug(gid) || isReservedVoiceGroupID(gid) {
			return nil, fmt.Errorf("%w: 槽位包含非法分组标识 %q", sentinel, raw)
		}
		key := strings.ToLower(gid)
		canonical, ok := validGroupIDs[key]
		if !ok {
			return nil, fmt.Errorf("%w: 槽位引用了不存在的语音分组 %q", sentinel, gid)
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, canonical)
		if len(out) > maxVoicePackGroupsPerSlot {
			return nil, fmt.Errorf("%w: 单个场景最多挂载 %d 个分组", sentinel, maxVoicePackGroupsPerSlot)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}
