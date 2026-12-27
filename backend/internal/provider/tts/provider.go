package tts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"muxiaokui-companion/internal/provider/voice"
)

const (
	maxModelConfigBytes  = 2 * 1024 * 1024
	customVoiceModelType = "custom_voice"
)

var (
	ErrEmptyText       = errors.New("待合成文本不能为空")
	ErrInvalidEndpoint = errors.New("无效的语音合成 API 地址")
)

type SynthesizeRequest struct {
	Text         string
	Language     string
	Voice        string // Used by OpenAIProvider and LocalProvider (custom_voice speaker)
	ModelDir     string // Used by LocalProvider
	ModelType    string // Optional model type hint ("custom_voice" | "base") to avoid redundant config.json reads
	RefAudioPath string // Used by LocalProvider
	RefText      string // Used by LocalProvider
	Endpoint     string // Used by OpenAIProvider
	Model        string // Used by OpenAIProvider
	APIKey       string // Used by OpenAIProvider
	ChunkSize    int    // Optional streaming chunk size in 12Hz frames (2..16)
}

type localModelConfigFile struct {
	TTSModelType string `json:"tts_model_type"`
	TalkerConfig struct {
		SpkID map[string]any `json:"spk_id"`
	} `json:"talker_config"`
}

type localModelMetaFile struct {
	DefaultSpeaker string `json:"defaultSpeaker"`
}

// InspectCustomVoiceModelDir reads <modelDir>/config.json and optional <modelDir>/model-meta.json,
// returning whether the directory is a custom_voice model, its preferred default speaker, and all sorted speaker keys.
func InspectCustomVoiceModelDir(modelDir string) (bool, string, []string) {
	trimmed := strings.TrimSpace(modelDir)
	if trimmed == "" {
		return false, "", nil
	}
	cfgPath := filepath.Join(trimmed, "config.json")
	info, err := os.Stat(cfgPath)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxModelConfigBytes {
		return false, "", nil
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return false, "", nil
	}
	var parsed localModelConfigFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return false, "", nil
	}
	if !strings.EqualFold(strings.TrimSpace(parsed.TTSModelType), customVoiceModelType) {
		return false, "", nil
	}
	seen := make(map[string]struct{}, len(parsed.TalkerConfig.SpkID))
	speakers := make([]string, 0, len(parsed.TalkerConfig.SpkID))
	for k := range parsed.TalkerConfig.SpkID {
		if name := strings.TrimSpace(k); name != "" {
			if _, ok := seen[name]; !ok {
				seen[name] = struct{}{}
				speakers = append(speakers, name)
			}
		}
	}
	sort.Strings(speakers)
	if len(speakers) == 0 {
		return true, "", nil
	}

	defaultSpeaker := preferredBuiltinSpeaker(speakers)
	metaPath := filepath.Join(trimmed, "model-meta.json")
	if metaInfo, statErr := os.Stat(metaPath); statErr == nil && !metaInfo.IsDir() && metaInfo.Size() > 0 && metaInfo.Size() <= maxModelConfigBytes {
		if metaBytes, readErr := os.ReadFile(metaPath); readErr == nil {
			var meta localModelMetaFile
			if json.Unmarshal(metaBytes, &meta) == nil {
				if candidate := strings.TrimSpace(meta.DefaultSpeaker); candidate != "" {
					for _, spk := range speakers {
						if spk == candidate {
							defaultSpeaker = spk
							break
						}
					}
					if defaultSpeaker != candidate {
						for _, spk := range speakers {
							if strings.EqualFold(spk, candidate) {
								defaultSpeaker = spk
								break
							}
						}
					}
				}
			}
		}
	}
	return true, defaultSpeaker, speakers
}

// IsCustomVoiceModelDir returns true when <modelDir>/config.json declares tts_model_type == "custom_voice".
func IsCustomVoiceModelDir(modelDir string) bool {
	isCustom, _, _ := InspectCustomVoiceModelDir(modelDir)
	return isCustom
}

// DefaultCustomVoiceSpeaker returns the preferred built-in speaker slot from <modelDir>/model-meta.json
// when valid, falling back to preferredBuiltinSpeaker (Serena/Vivian/Ono_Anna) or the first sorted key.
func DefaultCustomVoiceSpeaker(modelDir string) string {
	_, defaultSpeaker, _ := InspectCustomVoiceModelDir(modelDir)
	return defaultSpeaker
}

func preferredBuiltinSpeaker(speakers []string) string {
	for _, preferred := range []string{"serena", "vivian", "ono_anna"} {
		for _, spk := range speakers {
			if strings.EqualFold(spk, preferred) {
				return spk
			}
		}
	}
	return speakers[0]
}

func isRequestCustomVoice(req SynthesizeRequest, modelDir string) bool {
	switch strings.ToLower(strings.TrimSpace(req.ModelType)) {
	case customVoiceModelType:
		return true
	case "base":
		return false
	default:
		return IsCustomVoiceModelDir(modelDir)
	}
}

type SynthesizeResult struct {
	Audio           []byte
	MimeType        string
	SampleRate      int
	AudioDurationMS int64
	FirstAudioMS    int64
	LatencyMS       int64
	Device          string
}

type StreamSynthesizeResult struct {
	Body         io.ReadCloser
	MimeType     string
	SampleRate   int
	Channels     int
	SampleFormat string
	Device       string
}

// Provider defines the unified text-to-speech capability boundary for local and API adapters.
type Provider interface {
	Synthesize(ctx context.Context, req SynthesizeRequest) (SynthesizeResult, error)
}

// StreamProvider is optionally implemented by TTS adapters capable of chunked low-latency PCM streaming.
type StreamProvider interface {
	SynthesizeStream(ctx context.Context, req SynthesizeRequest) (StreamSynthesizeResult, error)
}

// LocalSidecarClient is the narrow subset of voice.SidecarSupervisor needed by LocalProvider.
type LocalSidecarClient interface {
	Synthesize(ctx context.Context, payload voice.SynthesizePayload) (voice.SynthesizeOutcome, error)
}

type localStreamSidecarClient interface {
	SynthesizeStream(ctx context.Context, payload voice.SynthesizePayload) (voice.SynthesizeStreamOutcome, error)
}

type LocalProvider struct {
	sidecar LocalSidecarClient
}

func NewLocalProvider(sidecar LocalSidecarClient) *LocalProvider {
	return &LocalProvider{sidecar: sidecar}
}

func (p *LocalProvider) Synthesize(ctx context.Context, req SynthesizeRequest) (SynthesizeResult, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return SynthesizeResult{}, ErrEmptyText
	}
	if p.sidecar == nil {
		return SynthesizeResult{}, errors.New("本地语音合成托管器未初始化")
	}
	modelDir := strings.TrimSpace(req.ModelDir)
	if modelDir == "" {
		return SynthesizeResult{}, errors.New("本地 Qwen3-TTS 模型目录未就绪")
	}
	customVoice := isRequestCustomVoice(req, modelDir)
	refAudioPath := strings.TrimSpace(req.RefAudioPath)
	if !customVoice && refAudioPath == "" {
		return SynthesizeResult{}, errors.New("缺少角色参考干声 ref.wav")
	}
	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = "zh"
	}

	payload := voice.SynthesizePayload{
		ModelDir:     modelDir,
		Text:         text,
		RefAudioPath: refAudioPath,
		RefText:      strings.TrimSpace(req.RefText),
		Language:     lang,
	}
	if customVoice {
		payload.Speaker = strings.TrimSpace(req.Voice)
	}

	started := time.Now()
	out, err := p.sidecar.Synthesize(ctx, payload)
	if err != nil {
		return SynthesizeResult{}, err
	}
	totalMS := time.Since(started).Milliseconds()
	inferMS := out.InferenceMS
	if inferMS <= 0 {
		inferMS = totalMS
	}
	sr := out.SampleRate
	durMS := out.AudioDurationMS
	if sr <= 0 || durMS <= 0 {
		parsedSR, parsedDur := InspectWAVMetadata(out.AudioWAV)
		if sr <= 0 {
			sr = parsedSR
		}
		if durMS <= 0 {
			durMS = parsedDur
		}
	}
	return SynthesizeResult{
		Audio:           out.AudioWAV,
		MimeType:        "audio/wav",
		SampleRate:      sr,
		AudioDurationMS: durMS,
		FirstAudioMS:    inferMS,
		LatencyMS:       totalMS,
		Device:          out.Device,
	}, nil
}

func (p *LocalProvider) SynthesizeStream(ctx context.Context, req SynthesizeRequest) (StreamSynthesizeResult, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return StreamSynthesizeResult{}, ErrEmptyText
	}
	if p.sidecar == nil {
		return StreamSynthesizeResult{}, errors.New("本地语音合成托管器未初始化")
	}
	modelDir := strings.TrimSpace(req.ModelDir)
	if modelDir == "" {
		return StreamSynthesizeResult{}, errors.New("本地 Qwen3-TTS 模型目录未就绪")
	}
	customVoice := isRequestCustomVoice(req, modelDir)
	refAudioPath := strings.TrimSpace(req.RefAudioPath)
	if !customVoice && refAudioPath == "" {
		return StreamSynthesizeResult{}, errors.New("缺少角色参考干声 ref.wav")
	}
	lang := strings.TrimSpace(req.Language)
	if lang == "" {
		lang = "zh"
	}

	streamer, ok := p.sidecar.(localStreamSidecarClient)
	if !ok {
		res, err := p.Synthesize(ctx, req)
		if err != nil {
			return StreamSynthesizeResult{}, err
		}
		return StreamSynthesizeResult{
			Body:       io.NopCloser(bytes.NewReader(res.Audio)),
			MimeType:   res.MimeType,
			SampleRate: res.SampleRate,
			Channels:   1,
			Device:     res.Device,
		}, nil
	}

	payload := voice.SynthesizePayload{
		ModelDir:     modelDir,
		Text:         text,
		RefAudioPath: refAudioPath,
		RefText:      strings.TrimSpace(req.RefText),
		Language:     lang,
		ChunkSize:    req.ChunkSize,
	}
	if customVoice {
		payload.Speaker = strings.TrimSpace(req.Voice)
	}

	out, err := streamer.SynthesizeStream(ctx, payload)
	if err != nil {
		return StreamSynthesizeResult{}, err
	}
	return StreamSynthesizeResult{
		Body:         out.Body,
		MimeType:     "audio/pcm",
		SampleRate:   out.SampleRate,
		Channels:     out.Channels,
		SampleFormat: out.SampleFormat,
		Device:       out.Device,
	}, nil
}

// InspectWAVMetadata extracts sample rate and duration in milliseconds from a RIFF/WAVE buffer.
func InspectWAVMetadata(data []byte) (sampleRate int, durationMS int64) {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0, 0
	}
	var byteRate uint32
	offset := 12
	for offset+8 <= len(data) {
		chunkID := string(data[offset : offset+4])
		chunkSize := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		payloadStart := offset + 8
		if chunkSize < 0 || payloadStart+chunkSize > len(data) {
			break
		}
		switch chunkID {
		case "fmt ":
			if chunkSize >= 16 {
				sampleRate = int(binary.LittleEndian.Uint32(data[payloadStart+4 : payloadStart+8]))
				byteRate = binary.LittleEndian.Uint32(data[payloadStart+8 : payloadStart+12])
			}
		case "data":
			if byteRate > 0 {
				durationMS = (int64(chunkSize) * 1000) / int64(byteRate)
			}
			return sampleRate, durationMS
		}
		offset = payloadStart + chunkSize
		if chunkSize%2 == 1 {
			offset++
		}
	}
	return sampleRate, durationMS
}
