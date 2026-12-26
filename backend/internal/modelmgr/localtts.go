package modelmgr

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

const (
	localTTSModelTypeBase        = "base"
	localTTSModelTypeCustomVoice = "custom_voice"
)

// resolveLocalTTSModelType normalizes config.json tts_model_type using the same default as the voice sidecar
// (a missing type means base). Unsupported model families return "".
func resolveLocalTTSModelType(raw string) string {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	if normalized == "" {
		return localTTSModelTypeBase
	}
	switch normalized {
	case localTTSModelTypeBase, localTTSModelTypeCustomVoice:
		return normalized
	default:
		return ""
	}
}

// localTTSSpeakerIDs returns sorted built-in speaker names whose spk_id value is an integer, matching the
// voice sidecar's validation (blank keys and non-integer / boolean values are ignored).
func localTTSSpeakerIDs(spkID map[string]any) []string {
	speakers := make([]string, 0, len(spkID))
	for key, value := range spkID {
		trimmed := strings.TrimSpace(key)
		if trimmed == "" {
			continue
		}
		num, ok := value.(float64)
		if !ok || math.IsNaN(num) || math.IsInf(num, 0) || math.Trunc(num) != num {
			continue
		}
		speakers = append(speakers, trimmed)
	}
	sort.Strings(speakers)
	return speakers
}

func (m *Manager) scanLocalTTSModels(modelsDir string, catalogTTSDirs, seenIDs map[string]struct{}) []protocol.ModelView {
	dirKey := strings.ToLower(filepath.Clean(modelsDir))
	ttsRoot := filepath.Join(modelsDir, "tts")
	// Capture cache generation before inspecting the filesystem so concurrent mutations + Invalidate()
	// during the lstat/readdir window reject stale writebacks (including initial !ttsExists -> ready).
	cacheGen := m.localTTS.Generation()

	ttsExists := false
	var ttsModTime time.Time
	ttsInfo, lstatErr := os.Lstat(ttsRoot)
	if lstatErr == nil {
		if !ttsInfo.IsDir() || ttsInfo.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		ttsExists = true
		ttsModTime = ttsInfo.ModTime()
	} else if !os.IsNotExist(lstatErr) {
		return nil
	}

	if cached, ok := m.localTTS.Get(dirKey, ttsExists, ttsModTime); ok {
		return cached
	}

	if !ttsExists {
		m.localTTS.SetMissing(cacheGen, dirKey)
		return nil
	}

	realModelsDir, err := evalRealPath(modelsDir)
	if err != nil {
		return nil
	}
	realTTSRoot, err := evalRealPath(ttsRoot)
	if err != nil || !isSubpathWithin(realModelsDir, realTTSRoot) {
		return nil
	}

	entries, err := os.ReadDir(ttsRoot)
	if err != nil {
		return nil
	}

	var discovered []protocol.ModelView
	for _, ent := range entries {
		dirName := ent.Name()
		if dirName == "" || strings.HasPrefix(dirName, ".") {
			continue
		}
		if ent.Type()&os.ModeSymlink != 0 || !ent.IsDir() {
			continue
		}
		subDir, joinErr := safeJoin(ttsRoot, dirName)
		if joinErr != nil {
			continue
		}
		if _, inCatalog := catalogTTSDirs[strings.ToLower(filepath.Clean(subDir))]; inCatalog {
			continue
		}
		modelID := localTTSIDPrefix + dirName
		if _, exists := seenIDs[modelID]; exists {
			continue
		}

		subInfo, statErr := os.Lstat(subDir)
		if statErr != nil || !subInfo.IsDir() || subInfo.Mode()&os.ModeSymlink != 0 {
			continue
		}
		realSubDir, evalErr := evalRealPath(subDir)
		if evalErr != nil || !isSubpathWithin(realModelsDir, realSubDir) {
			continue
		}

		weightsPath, weightsSize, ok := verifyContainedRegularFile(realSubDir, subDir, "model.safetensors", 0)
		if !ok {
			continue
		}
		_, tokSize, ok := verifyContainedRegularFile(realSubDir, subDir, filepath.Join("speech_tokenizer", "model.safetensors"), 0)
		if !ok {
			continue
		}
		cfgPath, _, ok := verifyContainedRegularFile(realSubDir, subDir, "config.json", maxCustomVoiceConfigBytes)
		if !ok {
			continue
		}

		rawCfg, readErr := os.ReadFile(cfgPath)
		if readErr != nil {
			continue
		}
		var cfg struct {
			TTSModelType string `json:"tts_model_type"`
			TTSModelSize string `json:"tts_model_size"`
			TalkerConfig struct {
				SpkID map[string]any `json:"spk_id"`
			} `json:"talker_config"`
		}
		if json.Unmarshal(rawCfg, &cfg) != nil {
			continue
		}
		modelType := resolveLocalTTSModelType(cfg.TTSModelType)
		if modelType == "" {
			continue
		}
		var speakers []string
		if modelType == localTTSModelTypeCustomVoice {
			speakers = localTTSSpeakerIDs(cfg.TalkerConfig.SpkID)
			if len(speakers) == 0 {
				continue
			}
		}

		name := dirName
		version := modelType
		if modelType == localTTSModelTypeCustomVoice {
			version = "custom-voice"
		}
		if sz := strings.TrimSpace(cfg.TTSModelSize); sz != "" {
			version += "-" + sz
		}
		desc := "本地 Qwen3-TTS Base 零样本克隆模型（无内置音色，合成时使用角色包参考音频）"
		hardwareTag := "本地导入"
		if modelType == localTTSModelTypeCustomVoice {
			desc = fmt.Sprintf("本地微调 Qwen3-TTS custom_voice 模型（内置音色槽：%s）", strings.Join(speakers, " / "))
			hardwareTag = "本地微调"
		}
		recommended := false
		defaultSpeaker := ""

		if metaPath, _, hasMeta := verifyContainedRegularFile(realSubDir, subDir, "model-meta.json", maxLocalModelMetaBytes); hasMeta {
			if rawMeta, mErr := os.ReadFile(metaPath); mErr == nil {
				var meta struct {
					Name           string `json:"name"`
					Description    string `json:"description"`
					Version        string `json:"version"`
					Recommended    *bool  `json:"recommended"`
					HardwareTag    string `json:"hardwareTag"`
					DefaultSpeaker string `json:"defaultSpeaker"`
				}
				if json.Unmarshal(rawMeta, &meta) == nil {
					if v := strings.TrimSpace(meta.Name); v != "" {
						name = v
					}
					if v := strings.TrimSpace(meta.Description); v != "" {
						desc = v
					}
					if v := strings.TrimSpace(meta.Version); v != "" {
						version = v
					}
					if meta.Recommended != nil {
						recommended = *meta.Recommended
					}
					if v := strings.TrimSpace(meta.HardwareTag); v != "" {
						hardwareTag = v
					}
					defaultSpeaker = strings.TrimSpace(meta.DefaultSpeaker)
				}
			}
		}

		if defaultSpeaker != "" {
			for i, spk := range speakers {
				if spk == defaultSpeaker && i > 0 {
					copy(speakers[1:i+1], speakers[0:i])
					speakers[0] = spk
					break
				}
			}
		}

		sizeMB := int((weightsSize + tokSize + (1 << 20) - 1) / (1 << 20))
		if sizeMB < 1 {
			sizeMB = 1
		}

		seenIDs[modelID] = struct{}{}
		discovered = append(discovered, protocol.ModelView{
			ID:          modelID,
			Slot:        "tts",
			Name:        name,
			Version:     version,
			Description: desc,
			SizeHintMB:  sizeMB,
			HardwareTag: hardwareTag,
			Recommended: recommended,
			ReadOnly:    true,
			ModelType:   modelType,
			Speakers:    speakers,
			Status:      "ready",
			LocalPath:   weightsPath,
		})
	}

	m.localTTS.SetReady(cacheGen, dirKey, ttsModTime, discovered)

	return discovered
}

func verifyContainedRegularFile(realRoot, baseDir, rel string, maxBytes int64) (string, int64, bool) {
	joined, err := safeJoin(baseDir, rel)
	if err != nil {
		return "", 0, false
	}
	info, err := os.Lstat(joined)
	if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Size() <= 0 {
		return "", 0, false
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return "", 0, false
	}
	realFile, err := evalRealPath(joined)
	if err != nil || !isSubpathWithin(realRoot, realFile) {
		return "", 0, false
	}
	return joined, info.Size(), true
}

// evalRealPath resolves symlinks and Windows junctions component by component. filepath.EvalSymlinks
// fails with "path not found" when a junction sits in an intermediate path component, so link/junction
// components are resolved through os.Readlink here instead.
func evalRealPath(path string) (string, error) {
	return evalRealPathDepth(path, 0)
}

func evalRealPathDepth(path string, depth int) (string, error) {
	if depth > 64 {
		return "", fmt.Errorf("too many links resolving %s", path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	volume := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(abs, volume)
	segments := strings.Split(strings.Trim(rest, `\/`), string(os.PathSeparator))
	resolved := volume + string(os.PathSeparator)
	for i, segment := range segments {
		if segment == "" || segment == "." {
			continue
		}
		next := filepath.Join(resolved, segment)
		info, lstatErr := os.Lstat(next)
		if lstatErr != nil {
			return "", lstatErr
		}
		if info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeIrregular != 0 {
			target, linkErr := os.Readlink(next)
			if linkErr != nil {
				return "", linkErr
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(resolved, target)
			}
			remainder := segments[i+1:]
			if len(remainder) > 0 {
				target = filepath.Join(append([]string{target}, remainder...)...)
			}
			return evalRealPathDepth(target, depth+1)
		}
		if i < len(segments)-1 && !info.IsDir() {
			return "", fmt.Errorf("%s is not a directory", next)
		}
		resolved = next
	}
	return resolved, nil
}

func isSubpathWithin(root, target string) bool {
	return fsutil.IsSubpath(root, target)
}
