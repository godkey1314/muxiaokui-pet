package pack

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"strings"
)

func validateAudioMagic(filePath string) error {
	hdr, err := readMagicHeader(filePath, 16)
	if err != nil {
		return fmt.Errorf("%w: 读取音频文件头失败", ErrInvalidMedia)
	}
	if len(hdr) < 4 {
		return fmt.Errorf("%w: 音频文件过短或损坏", ErrInvalidMedia)
	}
	if len(hdr) >= 12 && string(hdr[0:4]) == "RIFF" && string(hdr[8:12]) == "WAVE" {
		return nil
	}
	if string(hdr[0:3]) == "ID3" || (hdr[0] == 0xFF && (hdr[1]&0xE0) == 0xE0) {
		return nil
	}
	if len(hdr) >= 8 && string(hdr[4:8]) == "ftyp" {
		return nil
	}
	if string(hdr[0:4]) == "OggS" || string(hdr[0:4]) == "fLaC" {
		return nil
	}
	if hdr[0] == 0x1A && hdr[1] == 0x45 && hdr[2] == 0xDF && hdr[3] == 0xA3 {
		return nil
	}
	return fmt.Errorf("%w: 文件内容与音频魔数不匹配，请上传真实音频文件", ErrInvalidMedia)
}

func validateVideoMagic(filePath string) error {
	hdr, err := readMagicHeader(filePath, 16)
	if err != nil {
		return fmt.Errorf("%w: 读取视频文件头失败", ErrInvalidMedia)
	}
	if len(hdr) < 8 {
		return fmt.Errorf("%w: 视频文件过短或损坏", ErrInvalidMedia)
	}
	// MP4 / MOV ISO BMFF boxes
	box := string(hdr[4:8])
	if box == "ftyp" || box == "moov" || box == "wide" || box == "free" || box == "mdat" {
		return nil
	}
	// WebM / Matroska EBML header
	if hdr[0] == 0x1A && hdr[1] == 0x45 && hdr[2] == 0xDF && hdr[3] == 0xA3 {
		return nil
	}
	return fmt.Errorf("%w: 文件内容与视频魔数不匹配，请上传真实视频文件", ErrInvalidMedia)
}

func validateImageFile(filePath, ext string) (int, int, error) {
	w, h, err := readImageDimensions(filePath, ext)
	if err != nil {
		return 0, 0, fmt.Errorf("%w: 图片魔数或图像结构无效（%v）", ErrInvalidMedia, err)
	}
	if w < 16 || h < 16 || w > maxImageDimension || h > maxImageDimension {
		return 0, 0, fmt.Errorf("%w: 图片分辨率须在 16x16 ~ %dx%d 范围内", ErrInvalidMedia, maxImageDimension, maxImageDimension)
	}
	return w, h, nil
}

func readImageDimensions(filePath, ext string) (int, int, error) {
	hdr, err := readMagicHeader(filePath, 32)
	if err != nil {
		return 0, 0, err
	}
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".png":
		if len(hdr) < 8 || !bytes.Equal(hdr[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}) {
			return 0, 0, errors.New("invalid png magic")
		}
		return decodeStdImageDimensions(filePath, "png")
	case ".jpg", ".jpeg":
		if len(hdr) < 3 || hdr[0] != 0xFF || hdr[1] != 0xD8 || hdr[2] != 0xFF {
			return 0, 0, errors.New("invalid jpeg magic")
		}
		return decodeStdImageDimensions(filePath, "jpeg")
	case ".webp":
		info, statErr := os.Stat(filePath)
		if statErr != nil || info.IsDir() || info.Size() < 30 {
			return 0, 0, errors.New("webp file too short")
		}
		w, h, err := parseWebPDimensions(hdr)
		if err != nil {
			return 0, 0, err
		}
		riffSize := int64(binary.LittleEndian.Uint32(hdr[4:8]))
		if riffSize < 22 || riffSize+8 > info.Size() {
			return 0, 0, errors.New("truncated webp riff payload")
		}
		return w, h, nil
	default:
		return 0, 0, errors.New("unsupported image extension")
	}
}

func decodeStdImageDimensions(filePath, expectedFormat string) (int, int, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0, err
	}
	if format != expectedFormat {
		return 0, 0, fmt.Errorf("expected %s image, got %s", expectedFormat, format)
	}
	return cfg.Width, cfg.Height, nil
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
		w := int(uint32(hdr[24])|uint32(hdr[25])<<8|uint32(hdr[26])<<16) + 1
		h := int(uint32(hdr[27])|uint32(hdr[28])<<8|uint32(hdr[29])<<16) + 1
		return w, h, nil
	default:
		return 0, 0, errors.New("unknown webp chunk")
	}
}

func readMagicHeader(filePath string, n int) ([]byte, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	readN, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	return buf[:readN], nil
}
