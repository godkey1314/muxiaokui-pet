package modelmgr

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/protocol"
)

const (
	maxLocalModelDirNameLen = 96
	staleImportStagingAge   = time.Hour
	importCopyBufferBytes   = 1 << 20
)

// ModelImportError describes a user-fixable local model import problem (bad path, missing files,
// unsupported model type or name conflict). Handlers map it to HTTP 400 with the message verbatim.
type ModelImportError struct {
	Message string
}

func (e *ModelImportError) Error() string { return e.Message }

func importErrorf(format string, args ...any) error {
	return &ModelImportError{Message: fmt.Sprintf(format, args...)}
}

// requiredLocalTTSModelFiles is the Qwen3-TTS 12Hz model layout shipped by official Base/CustomVoice repos.
var requiredLocalTTSModelFiles = []string{
	"config.json",
	"model.safetensors",
	"tokenizer_config.json",
	"vocab.json",
	"merges.txt",
	"generation_config.json",
	"preprocessor_config.json",
	"speech_tokenizer/config.json",
	"speech_tokenizer/model.safetensors",
	"speech_tokenizer/preprocessor_config.json",
}

// ImportLocalTTSModel validates a user-prepared local Qwen3-TTS model folder (Base clone or custom_voice
// fine-tuned) and copies it into <modelsDir>/tts/<folder>/ so the external model scan picks it up.
func (m *Manager) ImportLocalTTSModel(ctx context.Context, sourceDir string) (protocol.ModelView, error) {
	cleaned := strings.Trim(strings.TrimSpace(sourceDir), "\"'")
	if cleaned == "" {
		return protocol.ModelView{}, importErrorf("请填写本地模型文件夹的完整路径")
	}
	if !filepath.IsAbs(cleaned) {
		return protocol.ModelView{}, importErrorf(`请填写本地模型文件夹的绝对路径（例如 D:\models\Qwen3-TTS-12Hz-1.7B-Base）`)
	}
	source := filepath.Clean(cleaned)
	info, statErr := os.Stat(source)
	if statErr != nil || !info.IsDir() {
		return protocol.ModelView{}, importErrorf("找不到模型文件夹：%s", source)
	}
	dirName := filepath.Base(source)
	if dirName == "" || dirName == "." || strings.HasPrefix(dirName, ".") || len(dirName) > maxLocalModelDirNameLen {
		return protocol.ModelView{}, importErrorf("模型文件夹名称不合格：不能以 . 开头，且长度不超过 %d 个字符", maxLocalModelDirNameLen)
	}
	// Use the user path directly: os.Stat/os.ReadDir/os.Open follow symlinks and Windows junctions
	// transparently (filepath.EvalSymlinks fails when a junction is an intermediate path component).
	if err := validateLocalTTSModelDir(source); err != nil {
		return protocol.ModelView{}, err
	}
	if m.catalogTTSDirNameExists(dirName) {
		return protocol.ModelView{}, importErrorf("文件夹名「%s」与内置模型目录冲突，请重命名文件夹后再导入", dirName)
	}
	if !m.importMu.TryLock() {
		return protocol.ModelView{}, importErrorf("已有本地模型导入正在进行，请稍候再试")
	}
	defer m.importMu.Unlock()

	// Resolve modelsDir/target under dirMu.RLock so SetModelsDir cannot interleave (same paradigm as StartDownload).
	m.dirMu.RLock()
	modelsDir, err := m.GetModelsDir(ctx)
	if err != nil {
		m.dirMu.RUnlock()
		return protocol.ModelView{}, fmt.Errorf("resolve models dir: %w", err)
	}
	ttsRoot := filepath.Join(modelsDir, "tts")
	target := filepath.Join(ttsRoot, dirName)
	checkErr := checkImportTarget(source, target, dirName)
	m.dirMu.RUnlock()
	if checkErr != nil {
		return protocol.ModelView{}, checkErr
	}

	if err := os.MkdirAll(ttsRoot, 0o755); err != nil {
		return protocol.ModelView{}, fmt.Errorf("create tts models dir: %w", err)
	}
	removeStaleImportStaging(ttsRoot)
	staging := filepath.Join(ttsRoot, fmt.Sprintf(".importing-%d-%d", os.Getpid(), time.Now().UnixNano()))
	if err := copyLocalModelTree(ctx, source, staging); err != nil {
		_ = os.RemoveAll(staging)
		return protocol.ModelView{}, fmt.Errorf("copy model files: %w", err)
	}
	if err := m.commitImportedModel(ctx, modelsDir, staging, target, dirName); err != nil {
		_ = os.RemoveAll(staging)
		return protocol.ModelView{}, err
	}

	m.localTTS.Invalidate()

	resp, err := m.ListModels(ctx)
	if err != nil {
		_ = os.RemoveAll(target)
		return protocol.ModelView{}, fmt.Errorf("list models after import: %w", err)
	}
	modelID := localTTSIDPrefix + dirName
	for _, item := range resp.Items {
		if item.ID == modelID {
			return item, nil
		}
	}
	// The copy is unusable if the scan cannot see it: roll back so the leftover folder does not block retries.
	_ = os.RemoveAll(target)
	if !sameDirPath(resp.ModelsDir, modelsDir) {
		return protocol.ModelView{}, importErrorf("模型目录在导入过程中被更改，导入已回滚，请重试")
	}
	return protocol.ModelView{}, fmt.Errorf("imported model %s not discovered after copy", modelID)
}

func sameDirPath(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func checkImportTarget(source, target, dirName string) error {
	// os.Stat + os.SameFile compares file identities, so it sees through symlinks and junctions anywhere in
	// either path (a folder that already lives in the model dir must be reported before the same-name check).
	if srcInfo, err := os.Stat(source); err == nil {
		if targetInfo, targetErr := os.Stat(target); targetErr == nil && os.SameFile(srcInfo, targetInfo) {
			return importErrorf("该文件夹已经位于模型目录中，无需重复导入")
		}
	}
	if _, statErr := os.Lstat(target); statErr == nil {
		return importErrorf("模型目录中已存在同名文件夹「%s」，请先删除或重命名后再导入", dirName)
	}
	return nil
}

// commitImportedModel re-validates the target under dirMu.RLock right before the atomic rename so a
// concurrent SetModelsDir or another import cannot be raced.
func (m *Manager) commitImportedModel(ctx context.Context, modelsDir, staging, target, dirName string) error {
	m.dirMu.RLock()
	defer m.dirMu.RUnlock()
	curDir, err := m.GetModelsDir(ctx)
	if err != nil {
		return fmt.Errorf("resolve models dir: %w", err)
	}
	if !sameDirPath(curDir, modelsDir) {
		return importErrorf("模型目录在导入过程中被更改，导入已取消，请重试")
	}
	if _, statErr := os.Lstat(target); statErr == nil {
		return importErrorf("模型目录中已存在同名文件夹「%s」，请先删除或重命名后再导入", dirName)
	}
	if err := os.Rename(staging, target); err != nil {
		if _, statErr := os.Lstat(target); statErr == nil {
			return importErrorf("模型目录中已存在同名文件夹「%s」，请先删除或重命名后再导入", dirName)
		}
		return fmt.Errorf("move imported model into place: %w", err)
	}
	return nil
}

// removeStaleImportStaging clears staging dirs left behind by a crashed import. Imports are serialized by
// importMu and a copy is short-lived, so anything older than staleImportStagingAge is abandoned.
func removeStaleImportStaging(ttsRoot string) {
	entries, err := os.ReadDir(ttsRoot)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-staleImportStagingAge)
	for _, ent := range entries {
		if !ent.IsDir() || !strings.HasPrefix(ent.Name(), ".importing-") {
			continue
		}
		info, infoErr := ent.Info()
		if infoErr != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(ttsRoot, ent.Name()))
	}
}

func (m *Manager) catalogTTSDirNameExists(dirName string) bool {
	for _, cat := range m.modelCatalog {
		if cat.Slot != "tts" {
			continue
		}
		if strings.EqualFold(filepath.Base(filepath.Dir(filepath.FromSlash(cat.RelPath))), dirName) {
			return true
		}
	}
	return false
}

func validateLocalTTSModelDir(dir string) error {
	var missing []string
	for _, rel := range requiredLocalTTSModelFiles {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		info, err := os.Stat(full)
		if err != nil || info.IsDir() || info.Size() == 0 {
			missing = append(missing, rel)
		}
	}
	if len(missing) > 0 {
		return importErrorf("不是完整的 Qwen3-TTS 模型文件夹，缺少文件：%s", strings.Join(missing, "、"))
	}
	cfgInfo, err := os.Stat(filepath.Join(dir, "config.json"))
	if err != nil || cfgInfo.Size() > maxCustomVoiceConfigBytes {
		return importErrorf("config.json 无法读取或体积异常")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return importErrorf("读取 config.json 失败：%v", err)
	}
	var cfg struct {
		TTSModelType string `json:"tts_model_type"`
		TalkerConfig struct {
			SpkID map[string]any `json:"spk_id"`
		} `json:"talker_config"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return importErrorf("config.json 不是有效的 Qwen3-TTS 模型配置")
	}
	modelType := resolveLocalTTSModelType(cfg.TTSModelType)
	if modelType == "" {
		return importErrorf("不支持的模型类型「%s」：目前仅支持 Qwen3-TTS 的 Base 克隆模型与 custom_voice 微调模型", strings.TrimSpace(cfg.TTSModelType))
	}
	if modelType == localTTSModelTypeCustomVoice && len(localTTSSpeakerIDs(cfg.TalkerConfig.SpkID)) == 0 {
		return importErrorf("custom_voice 模型的 config.json 未声明有效音色槽（talker_config.spk_id 需为 音色名→整数 映射）")
	}
	return rejectNestedDirLinks(dir)
}

// rejectNestedDirLinks refuses directory symlinks/junctions inside the model folder. The root folder itself
// may be a link (filepath.WalkDir does not follow links, and Windows junctions are not resolved by
// filepath.EvalSymlinks either), so traversal goes through os.ReadDir/os.Stat which follow the root
// transparently; file-level symlinks stay allowed because the copier follows them.
func rejectNestedDirLinks(dir string) error {
	return scanNestedDirLinks(dir, "")
}

func scanNestedDirLinks(dir, prefix string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == ".git" || name == ".cache" {
			continue
		}
		rel := name
		if prefix != "" {
			rel = prefix + "/" + name
		}
		path := filepath.Join(dir, name)
		info, statErr := os.Stat(path)
		if statErr != nil {
			return importErrorf("模型文件夹内的条目「%s」无法访问，请检查后重试", rel)
		}
		if !info.IsDir() {
			continue
		}
		// On Windows a junction reports as a plain non-directory entry in ReadDir/Lstat and only Stat
		// reveals the directory, so "entry not a dir but Stat is a dir" catches both symlinks and junctions.
		if !entry.IsDir() {
			return importErrorf("模型文件夹内的子目录「%s」是符号链接或目录联接，请改用真实目录后再导入", rel)
		}
		if err := scanNestedDirLinks(path, rel); err != nil {
			return err
		}
	}
	return nil
}

// copyLocalModelTree recursively copies source into dest without following nested directory links
// (validateLocalTTSModelDir rejects those up front). File-level symlinks are followed so HuggingFace
// snapshot checkouts (linked blobs) copy real weights.
func copyLocalModelTree(ctx context.Context, source, dest string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == ".git" || name == ".cache" {
			continue
		}
		srcPath := filepath.Join(source, name)
		dstPath := filepath.Join(dest, name)
		info, statErr := os.Stat(srcPath)
		if statErr != nil {
			return statErr
		}
		if info.IsDir() {
			if !entry.IsDir() {
				return importErrorf("模型文件夹内的子目录「%s」是符号链接或目录联接，请改用真实目录后再导入", name)
			}
			if err := copyLocalModelTree(ctx, srcPath, dstPath); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if err := copyLocalModelFile(ctx, srcPath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

func copyLocalModelFile(ctx context.Context, source, dest string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	buf := make([]byte, importCopyBufferBytes)
	for {
		if err := ctx.Err(); err != nil {
			_ = out.Close()
			return err
		}
		n, readErr := in.Read(buf)
		if n > 0 {
			if _, writeErr := out.Write(buf[:n]); writeErr != nil {
				_ = out.Close()
				return writeErr
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = out.Close()
			return readErr
		}
	}
	return out.Close()
}
