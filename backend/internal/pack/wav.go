package pack

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

type wavInspectInfo struct {
	AudioFormat   int
	Channels      int
	SampleRate    int
	BitsPerSample int
	DataSize      int64
	DurationSec   float64
	MaxAbsSample  int
}

func inspectWAVHeaderOnly(wavPath string) (wavInspectInfo, error) {
	return parseWAVFile(wavPath, false)
}

func inspectImportRefWAV(wavPath string) (wavInspectInfo, error) {
	info, err := os.Stat(wavPath)
	if err != nil || info.IsDir() || info.Size() < 44 {
		return wavInspectInfo{}, fmt.Errorf("%w: 参考音频 WAV 文件无效", ErrInvalidMedia)
	}
	if info.Size() > MaxRefAudioBytes {
		return wavInspectInfo{}, fmt.Errorf("%w: 参考音频超出 16MB 上限", ErrMediaTooLarge)
	}
	parsed, err := parseWAVFile(wavPath, true)
	if err != nil {
		return wavInspectInfo{}, fmt.Errorf("%w: %v", ErrInvalidMedia, err)
	}
	if parsed.AudioFormat != 1 || parsed.Channels < 1 || parsed.Channels > 2 || parsed.SampleRate < 8000 || parsed.SampleRate > 48000 || parsed.BitsPerSample != 16 {
		return wavInspectInfo{}, fmt.Errorf("%w: 参考音频格式须为 8~48kHz / 1~2声道 / pcm_s16le", ErrInvalidMedia)
	}
	if parsed.DurationSec < minRefAudioDurationSec || parsed.DurationSec > maxRefAudioDurationSec+0.5 {
		return wavInspectInfo{}, fmt.Errorf("%w: 参考音频时长须在 %.1f~%.0f 秒之间（当前 %.2f 秒）", ErrInvalidMedia, minRefAudioDurationSec, maxRefAudioDurationSec, parsed.DurationSec)
	}
	if parsed.MaxAbsSample < 16 {
		return wavInspectInfo{}, fmt.Errorf("%w: 参考音频为静音或振幅过低，请上传清晰人声", ErrInvalidMedia)
	}
	return parsed, nil
}

func inspectStandardWAV(wavPath string) (wavInspectInfo, error) {
	info, err := os.Stat(wavPath)
	if err != nil || info.IsDir() || info.Size() < 44 {
		return wavInspectInfo{}, fmt.Errorf("%w: 参考音频 WAV 文件无效", ErrInvalidMedia)
	}
	if info.Size() > MaxRefAudioBytes {
		return wavInspectInfo{}, fmt.Errorf("%w: 标准化后的参考音频超出 16MB 上限", ErrMediaTooLarge)
	}
	parsed, err := parseWAVFile(wavPath, true)
	if err != nil {
		return wavInspectInfo{}, fmt.Errorf("%w: %v", ErrInvalidMedia, err)
	}
	if err := validateStandardWAVInfo(parsed); err != nil {
		return wavInspectInfo{}, err
	}
	return parsed, nil
}

func validateStandardWAVInfo(parsed wavInspectInfo) error {
	if parsed.AudioFormat != 1 || parsed.Channels != 1 || parsed.SampleRate != 16000 || parsed.BitsPerSample != 16 {
		return fmt.Errorf("%w: 参考音频格式须为 16kHz / mono / pcm_s16le", ErrInvalidMedia)
	}
	if parsed.DurationSec < minRefAudioDurationSec || parsed.DurationSec > maxRefAudioDurationSec+0.5 {
		return fmt.Errorf("%w: 参考音频时长须在 %.1f~%.0f 秒之间（当前 %.2f 秒）", ErrInvalidMedia, minRefAudioDurationSec, maxRefAudioDurationSec, parsed.DurationSec)
	}
	if parsed.MaxAbsSample < 16 {
		return fmt.Errorf("%w: 参考音频为静音或振幅过低，请上传清晰人声", ErrInvalidMedia)
	}
	return nil
}

func parseWAVFile(wavPath string, checkSilence bool) (wavInspectInfo, error) {
	f, err := os.Open(wavPath)
	if err != nil {
		return wavInspectInfo{}, err
	}
	defer f.Close()

	var hdr [12]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return wavInspectInfo{}, errors.New("not a valid RIFF/WAVE header")
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return wavInspectInfo{}, errors.New("missing RIFF/WAVE signature")
	}

	var (
		out      wavInspectInfo
		byteRate uint32
		hasFmt   bool
		hasData  bool
	)

	var chunkHdr [8]byte
	for {
		if _, err := io.ReadFull(f, chunkHdr[:]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			return wavInspectInfo{}, err
		}
		chunkID := string(chunkHdr[0:4])
		chunkSize := int64(binary.LittleEndian.Uint32(chunkHdr[4:8]))
		if chunkSize < 0 || chunkSize > MaxRefAudioBytes {
			return wavInspectInfo{}, errors.New("wav chunk size out of range")
		}

		switch chunkID {
		case "fmt ":
			if chunkSize < 16 {
				return wavInspectInfo{}, errors.New("wav fmt chunk too short")
			}
			buf := make([]byte, chunkSize)
			if _, err := io.ReadFull(f, buf); err != nil {
				return wavInspectInfo{}, err
			}
			out.AudioFormat = int(binary.LittleEndian.Uint16(buf[0:2]))
			out.Channels = int(binary.LittleEndian.Uint16(buf[2:4]))
			out.SampleRate = int(binary.LittleEndian.Uint32(buf[4:8]))
			byteRate = binary.LittleEndian.Uint32(buf[8:12])
			out.BitsPerSample = int(binary.LittleEndian.Uint16(buf[14:16]))
			hasFmt = true
		case "data":
			out.DataSize = chunkSize
			hasData = true
			if checkSilence && chunkSize >= 2 {
				sampleBuf := make([]byte, 16384)
				remain := chunkSize
				for remain > 0 {
					toRead := int64(len(sampleBuf))
					if remain < toRead {
						toRead = remain
					}
					n, rErr := io.ReadFull(f, sampleBuf[:toRead])
					for i := 0; i+1 < n; i += 2 {
						val := int(int16(binary.LittleEndian.Uint16(sampleBuf[i : i+2])))
						if val < 0 {
							val = -val
						}
						if val > out.MaxAbsSample {
							out.MaxAbsSample = val
						}
					}
					remain -= int64(n)
					if rErr != nil {
						if errors.Is(rErr, io.EOF) || errors.Is(rErr, io.ErrUnexpectedEOF) {
							break
						}
						return wavInspectInfo{}, rErr
					}
				}
			} else {
				if _, err := f.Seek(chunkSize, io.SeekCurrent); err != nil {
					return wavInspectInfo{}, err
				}
			}
		default:
			if _, err := f.Seek(chunkSize, io.SeekCurrent); err != nil {
				return wavInspectInfo{}, err
			}
		}

		if chunkSize%2 == 1 {
			_, _ = f.Seek(1, io.SeekCurrent)
		}
		if hasFmt && hasData {
			break
		}
	}

	if !hasFmt || !hasData || byteRate == 0 || out.DataSize <= 0 {
		return wavInspectInfo{}, errors.New("incomplete wav fmt/data chunks")
	}
	out.DurationSec = round2(float64(out.DataSize) / float64(byteRate))
	return out, nil
}
