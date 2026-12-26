package minigame

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
)

// inspectOverrideImageBytes validates magic header and pixel dimensions for PNG, WebP, GIF, or JPEG uploads.
func inspectOverrideImageBytes(data []byte) (ext string, mimeType string, width int, height int, err error) {
	return inspectImageBytesWithTotalSize(data, int64(len(data)))
}

func inspectImageBytesWithTotalSize(data []byte, totalFileSize int64) (ext string, mimeType string, width int, height int, err error) {
	if len(data) < 12 {
		return "", "", 0, 0, fmt.Errorf("%w: 图片数据不完整或格式不受支持（仅支持 PNG / WebP / GIF / JPEG）", ErrInvalidOverride)
	}
	// WebP: RIFF....WEBP
	if bytes.Equal(data[0:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		w, h, ok := parseWebPDimensionsWithTotalSize(data, totalFileSize)
		if !ok {
			return "", "", 0, 0, fmt.Errorf("%w: 无法解析 WebP 图片尺寸", ErrInvalidOverride)
		}
		return ".webp", "image/webp", w, h, nil
	}
	cfg, format, decErr := image.DecodeConfig(bytes.NewReader(data))
	if decErr != nil {
		return "", "", 0, 0, fmt.Errorf("%w: 仅支持有效的 PNG / WebP / GIF / JPEG 图片", ErrInvalidOverride)
	}
	switch format {
	case "png":
		return ".png", "image/png", cfg.Width, cfg.Height, nil
	case "gif":
		return ".gif", "image/gif", cfg.Width, cfg.Height, nil
	case "jpeg":
		return ".jpg", "image/jpeg", cfg.Width, cfg.Height, nil
	default:
		return "", "", 0, 0, fmt.Errorf("%w: 不支持的图片格式 %q（仅支持 PNG / WebP / GIF / JPEG）", ErrInvalidOverride, format)
	}
}

func parseWebPDimensions(data []byte) (int, int, bool) {
	return parseWebPDimensionsWithTotalSize(data, int64(len(data)))
}

func parseWebPDimensionsWithTotalSize(data []byte, totalFileSize int64) (int, int, bool) {
	if len(data) < 25 || !bytes.Equal(data[0:4], []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WEBP")) {
		return 0, 0, false
	}
	if totalFileSize < int64(len(data)) {
		totalFileSize = int64(len(data))
	}
	chunk := string(data[12:16])
	switch chunk {
	case "VP8X":
		if len(data) < 30 {
			return 0, 0, false
		}
		chunkSize := binary.LittleEndian.Uint32(data[16:20])
		if chunkSize != 10 {
			return 0, 0, false
		}
		hasImageChunk := false
		offset := 30
		for offset+8 <= len(data) {
			cid := string(data[offset : offset+4])
			csz := int64(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
			payloadStart := int64(offset + 8)
			if csz < 0 || payloadStart+csz > totalFileSize {
				return 0, 0, false
			}
			if cid == "VP8 " || cid == "VP8L" || cid == "ANMF" {
				if csz == 0 {
					return 0, 0, false
				}
				hasImageChunk = true
			}
			nextOffset := payloadStart + csz + (csz & 1)
			if nextOffset > int64(len(data)) {
				break
			}
			offset = int(nextOffset)
		}
		if !hasImageChunk {
			return 0, 0, false
		}
		w := int(uint32(data[24])|uint32(data[25])<<8|uint32(data[26])<<16) + 1
		h := int(uint32(data[27])|uint32(data[28])<<8|uint32(data[29])<<16) + 1
		return w, h, w > 0 && h > 0
	case "VP8L":
		if data[20] != 0x2f {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(data[21:25])
		w := int(bits&0x3fff) + 1
		h := int((bits>>14)&0x3fff) + 1
		return w, h, w > 0 && h > 0
	case "VP8 ":
		if len(data) < 30 || (data[20]&1) != 0 || data[23] != 0x9d || data[24] != 0x01 || data[25] != 0x2a {
			return 0, 0, false
		}
		w := int(binary.LittleEndian.Uint16(data[26:28]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(data[28:30]) & 0x3fff)
		return w, h, w > 0 && h > 0
	default:
		return 0, 0, false
	}
}

func probeImageFileMeta(filePath string) (mimeType string, width int, height int, sizeBytes int64) {
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() {
		return "", 0, 0, 0
	}
	sizeBytes = info.Size()
	mimeType, _ = isAllowedStaticFile(filePath)
	f, err := os.Open(filePath)
	if err != nil {
		return mimeType, 0, 0, sizeBytes
	}
	defer f.Close()
	header, err := io.ReadAll(io.LimitReader(f, 64*1024))
	if err != nil || len(header) == 0 {
		return mimeType, 0, 0, sizeBytes
	}
	if _, m, w, h, imgErr := inspectImageBytesWithTotalSize(header, sizeBytes); imgErr == nil {
		return m, w, h, sizeBytes
	}
	return mimeType, 0, 0, sizeBytes
}
