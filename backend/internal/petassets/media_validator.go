package petassets

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/png"
	"path/filepath"
	"strings"
)

type validatedFrame struct {
	filename string
	mimeType string
	width    int
	height   int
	data     []byte
}

func validateUploadedFrames(frames []UploadedFrame, maxFrames int, maxFrameBytes, maxTotalBytes int64, label string, allowVideo bool) ([]validatedFrame, int64, error) {
	if len(frames) == 0 {
		return nil, 0, fmt.Errorf("%w: 至少需要上传 1 帧%s素材", ErrInvalidAsset, label)
	}
	if len(frames) > maxFrames {
		return nil, 0, fmt.Errorf("%w: 单组%s最多支持 %d 帧", ErrInvalidAsset, label, maxFrames)
	}
	validated := make([]validatedFrame, 0, len(frames))
	var totalBytes int64
	hasVideo := false
	for i, f := range frames {
		if len(f.Data) == 0 {
			return nil, 0, fmt.Errorf("%w: 第 %d 帧文件为空", ErrInvalidAsset, i+1)
		}
		if int64(len(f.Data)) > maxFrameBytes {
			return nil, 0, fmt.Errorf("%w: 第 %d 帧超出 16MB 单文件上限", ErrAssetTooLarge, i+1)
		}
		totalBytes += int64(len(f.Data))
		if totalBytes > maxTotalBytes {
			return nil, 0, fmt.Errorf("%w: %s总体积超出 64MB 上限", ErrAssetTooLarge, label)
		}
		ext, mimeType, w, h, valErr := validateMediaFrame(f.Data, f.OrigFilename, allowVideo)
		if valErr != nil {
			return nil, 0, fmt.Errorf("%w: 第 %d 帧校验失败（%v）", ErrInvalidAsset, i+1, valErr)
		}
		if strings.HasPrefix(mimeType, "video/") {
			hasVideo = true
		}
		validated = append(validated, validatedFrame{
			filename: fmt.Sprintf("%03d%s", i+1, ext),
			mimeType: mimeType,
			width:    w,
			height:   h,
			data:     f.Data,
		})
	}
	if hasVideo && len(validated) > 1 {
		return nil, 0, fmt.Errorf("%w: 透明 WebM 循环播片仅支持单文件上传，不能与多帧图片混传", ErrInvalidAsset)
	}
	return validated, totalBytes, nil
}

func validateMediaFrame(data []byte, origFilename string, allowVideo bool) (ext, mimeType string, width, height int, err error) {
	if allowVideo && len(data) >= 4 && bytes.Equal(data[:4], []byte{0x1A, 0x45, 0xDF, 0xA3}) {
		return validateWebMFrame(data, origFilename)
	}
	return validateImageFrame(data, origFilename, allowVideo)
}

const maxEBMLHeaderSize = 64 * 1024

// parseEBMLVINTDataSize decodes an EBML variable-size integer (1..8 bytes) for element data size,
// rejecting malformed zero-prefix, truncated, or unknown (all-ones) lengths.
func parseEBMLVINTDataSize(data []byte, offset int) (size int, nextOffset int, ok bool) {
	if offset < 0 || offset >= len(data) {
		return 0, offset, false
	}
	first := data[offset]
	if first == 0 {
		return 0, offset, false
	}
	width := 1
	mask := byte(0x80)
	for (first & mask) == 0 {
		width++
		mask >>= 1
		if width > 8 {
			return 0, offset, false
		}
	}
	if offset+width > len(data) {
		return 0, offset, false
	}
	val := uint64(first & (mask - 1))
	allOnes := uint64(mask - 1)
	for i := 1; i < width; i++ {
		val = (val << 8) | uint64(data[offset+i])
		allOnes = (allOnes << 8) | 0xFF
	}
	if val == allOnes || val > uint64(len(data)) {
		return 0, offset, false
	}
	return int(val), offset + width, true
}

// parseEBMLVINTElementID decodes an EBML element ID (1..4 bytes), preserving marker bits.
func parseEBMLVINTElementID(data []byte, offset int) (id uint32, nextOffset int, ok bool) {
	if offset < 0 || offset >= len(data) {
		return 0, offset, false
	}
	first := data[offset]
	if first == 0 {
		return 0, offset, false
	}
	width := 1
	mask := byte(0x80)
	for (first & mask) == 0 {
		width++
		mask >>= 1
		if width > 4 {
			return 0, offset, false
		}
	}
	if offset+width > len(data) {
		return 0, offset, false
	}
	var raw uint32
	for i := 0; i < width; i++ {
		raw = (raw << 8) | uint32(data[offset+i])
	}
	return raw, offset + width, true
}

func validateWebMFrame(data []byte, origFilename string) (ext, mimeType string, width, height int, err error) {
	origExt := strings.ToLower(filepath.Ext(strings.TrimSpace(origFilename)))
	if origExt != "" && origExt != ".webm" {
		return "", "", 0, 0, errors.New("文件扩展名与 WebM 视频内容不匹配")
	}
	if len(data) < 16 || !bytes.Equal(data[:4], []byte{0x1A, 0x45, 0xDF, 0xA3}) {
		return "", "", 0, 0, errors.New("WebM 文件头不完整")
	}
	headerSize, pos, ok := parseEBMLVINTDataSize(data, 4)
	if !ok || headerSize <= 0 || headerSize > maxEBMLHeaderSize || pos+headerSize > len(data) {
		return "", "", 0, 0, errors.New("无效的 WebM 容器（EBML Header 长度非法）")
	}
	headerEnd := pos + headerSize

	foundDocType := false
	docType := ""
	for pos < headerEnd {
		elemID, afterID, idOK := parseEBMLVINTElementID(data, pos)
		if !idOK || afterID > headerEnd {
			return "", "", 0, 0, errors.New("无效的 WebM 容器（EBML 子元素头损坏）")
		}
		elemSize, payloadStart, sizeOK := parseEBMLVINTDataSize(data, afterID)
		if !sizeOK || payloadStart+elemSize > headerEnd {
			return "", "", 0, 0, errors.New("无效的 WebM 容器（EBML 子元素越界）")
		}
		if elemID == 0x4282 {
			foundDocType = true
			docType = string(bytes.TrimRight(data[payloadStart:payloadStart+elemSize], "\x00"))
		}
		pos = payloadStart + elemSize
	}
	if !foundDocType {
		return "", "", 0, 0, errors.New("无效的 WebM 容器（缺少 EBML DocType 声明）")
	}
	if docType != "webm" {
		return "", "", 0, 0, errors.New("仅支持 WebM 容器（不支持非 WebM 的 Matroska/MKV）")
	}

	// Skip optional top-level Void (0xEC) / CRC-32 (0xBF) elements before requiring Matroska/WebM Segment (0x18538067).
	segPos := headerEnd
	for segPos < len(data) {
		if segPos+4 <= len(data) && bytes.Equal(data[segPos:segPos+4], []byte{0x18, 0x53, 0x80, 0x67}) {
			return ".webm", "video/webm", 0, 0, nil
		}
		elemID, afterID, idOK := parseEBMLVINTElementID(data, segPos)
		if !idOK || (elemID != 0xEC && elemID != 0xBF) {
			break
		}
		elemSize, payloadStart, sizeOK := parseEBMLVINTDataSize(data, afterID)
		if !sizeOK || payloadStart+elemSize > len(data) {
			break
		}
		segPos = payloadStart + elemSize
	}
	return "", "", 0, 0, errors.New("无效的 WebM 容器（缺少媒体 Segment 段）")
}

func validateImageFrame(data []byte, origFilename string, allowVideo bool) (ext, mimeType string, width, height int, err error) {
	origExt := strings.ToLower(filepath.Ext(strings.TrimSpace(origFilename)))
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}):
		if origExt != "" && origExt != ".png" && origExt != ".apng" {
			return "", "", 0, 0, errors.New("文件扩展名与 PNG 内容不匹配")
		}
		cfg, format, decErr := image.DecodeConfig(bytes.NewReader(data))
		if decErr != nil || format != "png" {
			return "", "", 0, 0, errors.New("无效的 PNG 图像结构")
		}
		if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxImageDimension || cfg.Height > MaxImageDimension {
			return "", "", 0, 0, fmt.Errorf("PNG 分辨率超出 %dx%d 上限", MaxImageDimension, MaxImageDimension)
		}
		return ".png", "image/png", cfg.Width, cfg.Height, nil

	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		if origExt != "" && origExt != ".webp" {
			return "", "", 0, 0, errors.New("文件扩展名与 WebP 内容不匹配")
		}
		if len(data) < 30 {
			return "", "", 0, 0, errors.New("WebP 文件不完整")
		}
		riffSize := int64(binary.LittleEndian.Uint32(data[4:8]))
		if riffSize < 22 || riffSize+8 > int64(len(data)) {
			return "", "", 0, 0, errors.New("WebP RIFF 长度无效或已截断")
		}
		w, h, webpErr := parseWebPDimensions(data[:int(riffSize+8)])
		if webpErr != nil {
			return "", "", 0, 0, webpErr
		}
		if w < 1 || h < 1 || w > MaxImageDimension || h > MaxImageDimension {
			return "", "", 0, 0, fmt.Errorf("WebP 分辨率超出 %dx%d 上限", MaxImageDimension, MaxImageDimension)
		}
		return ".webp", "image/webp", w, h, nil

	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		if origExt != "" && origExt != ".gif" {
			return "", "", 0, 0, errors.New("文件扩展名与 GIF 内容不匹配")
		}
		cfg, format, decErr := image.DecodeConfig(bytes.NewReader(data))
		if decErr != nil || format != "gif" {
			return "", "", 0, 0, errors.New("无效的 GIF 图像结构")
		}
		if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxImageDimension || cfg.Height > MaxImageDimension {
			return "", "", 0, 0, fmt.Errorf("GIF 分辨率超出 %dx%d 上限", MaxImageDimension, MaxImageDimension)
		}
		return ".gif", "image/gif", cfg.Width, cfg.Height, nil

	default:
		if allowVideo {
			return "", "", 0, 0, errors.New("仅支持真实 PNG / WebP / GIF 图片或 WebM 透明循环视频")
		}
		return "", "", 0, 0, errors.New("仅支持真实 PNG / WebP / GIF 图片文件")
	}
}

func parseWebPDimensions(hdr []byte) (int, int, error) {
	if len(hdr) < 30 || string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WEBP" {
		return 0, 0, errors.New("invalid webp magic")
	}
	switch string(hdr[12:16]) {
	case "VP8 ":
		if (hdr[20]&1) != 0 || hdr[23] != 0x9D || hdr[24] != 0x01 || hdr[25] != 0x2A {
			return 0, 0, errors.New("invalid webp vp8 frame")
		}
		w := int(binary.LittleEndian.Uint16(hdr[26:28]) & 0x3FFF)
		h := int(binary.LittleEndian.Uint16(hdr[28:30]) & 0x3FFF)
		return w, h, nil
	case "VP8L":
		if hdr[20] != 0x2F {
			return 0, 0, errors.New("invalid webp vp8l signature")
		}
		bits := binary.LittleEndian.Uint32(hdr[21:25])
		w := int(bits&0x3FFF) + 1
		h := int((bits>>14)&0x3FFF) + 1
		return w, h, nil
	case "VP8X":
		chunkSize := binary.LittleEndian.Uint32(hdr[16:20])
		if chunkSize != 10 {
			return 0, 0, errors.New("invalid webp vp8x chunk size")
		}
		hasImageChunk := false
		offset := 30
		for offset+8 <= len(hdr) {
			cid := string(hdr[offset : offset+4])
			csz := int(binary.LittleEndian.Uint32(hdr[offset+4 : offset+8]))
			payloadStart := offset + 8
			if csz < 0 || payloadStart+csz > len(hdr) {
				return 0, 0, errors.New("truncated webp vp8x subchunk")
			}
			if cid == "VP8 " || cid == "VP8L" || cid == "ANMF" {
				if csz == 0 {
					return 0, 0, errors.New("empty webp image chunk")
				}
				hasImageChunk = true
			}
			offset = payloadStart + csz
			if csz%2 == 1 {
				offset++
			}
		}
		if !hasImageChunk {
			return 0, 0, errors.New("webp vp8x missing image/frame chunk")
		}
		w := int(uint32(hdr[24])|uint32(hdr[25])<<8|uint32(hdr[26])<<16) + 1
		h := int(uint32(hdr[27])|uint32(hdr[28])<<8|uint32(hdr[29])<<16) + 1
		return w, h, nil
	default:
		return 0, 0, errors.New("unknown webp chunk")
	}
}

func allowedFrameMime(filename string) (string, bool) {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(filename))) {
	case ".png":
		return "image/png", true
	case ".webp":
		return "image/webp", true
	case ".gif":
		return "image/gif", true
	default:
		return "", false
	}
}

func allowedAnimationFrameMime(filename string) (string, bool) {
	if mime, ok := allowedFrameMime(filename); ok {
		return mime, true
	}
	if strings.EqualFold(filepath.Ext(strings.TrimSpace(filename)), ".webm") {
		return "video/webm", true
	}
	return "", false
}
