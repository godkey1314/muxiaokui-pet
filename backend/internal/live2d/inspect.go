package live2d

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type cubismModel3JSON struct {
	Version        int `json:"Version"`
	FileReferences struct {
		Moc         string   `json:"Moc"`
		Textures    []string `json:"Textures"`
		Physics     string   `json:"Physics"`
		Pose        string   `json:"Pose"`
		DisplayInfo string   `json:"DisplayInfo"`
		UserData    string   `json:"UserData"`
		Expressions []struct {
			Name string `json:"Name"`
			File string `json:"File"`
		} `json:"Expressions"`
		Motions map[string][]struct {
			File string `json:"File"`
		} `json:"Motions"`
	} `json:"FileReferences"`
	Groups []struct {
		Target string   `json:"Target"`
		Name   string   `json:"Name"`
		Ids    []string `json:"Ids"`
	} `json:"Groups"`
}

type inspectedModel struct {
	entryRel      string
	expressions   []string
	motionGroups  []string
	lipSyncParams []string
	fileCount     int
	totalBytes    int64
	versionTag    string
}

type inspectedCacheEntry struct {
	dirModTime   time.Time
	entryAbs     string
	entryModTime time.Time
	entrySize    int64
	mocAbs       string
	mocModTime   time.Time
	mocSize      int64
	cachedAt     time.Time
	model        inspectedModel
}

func inspectModelDir(rootDir, modelDir string) (inspectedModel, error) {
	detailed, err := inspectModelDirDetailed(rootDir, modelDir)
	if err != nil {
		return inspectedModel{}, err
	}
	return detailed.model, nil
}

func inspectModelDirDetailed(rootDir, modelDir string) (inspectedCacheEntry, error) {
	dirInfo, dirStatErr := os.Lstat(modelDir)
	if dirStatErr != nil || !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return inspectedCacheEntry{}, errors.New("模型目录不存在或无效")
	}

	var (
		modelJSONRel   string
		modelJSONDepth = 999
		fileCount      int
		totalBytes     int64
		latestMod      time.Time
	)

	err := filepath.WalkDir(modelDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == modelDir {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("模型目录不允许包含符号链接")
		}
		rel, err := filepath.Rel(modelDir, p)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || strings.EqualFold(d.Name(), "__MACOSX") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(slashRel, metaFileName) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fileCount++
		totalBytes += info.Size()
		if info.ModTime().After(latestMod) {
			latestMod = info.ModTime()
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".model3.json") {
			depth := strings.Count(slashRel, "/")
			if depth < modelJSONDepth || (depth == modelJSONDepth && slashRel < modelJSONRel) {
				modelJSONDepth = depth
				modelJSONRel = slashRel
			}
		}
		return nil
	})
	if err != nil {
		return inspectedCacheEntry{}, err
	}
	if modelJSONRel == "" {
		return inspectedCacheEntry{}, errors.New("未找到 Cubism 4 入口文件 (*.model3.json)")
	}

	entryAbs, err := resolveContainedFile(rootDir, modelDir, modelJSONRel)
	if err != nil {
		return inspectedCacheEntry{}, errors.New("入口文件 *.model3.json 路径越界")
	}
	entryInfo, err := os.Stat(entryAbs)
	if err != nil || entryInfo.IsDir() || entryInfo.Size() <= 0 || entryInfo.Size() > maxModelJSONBytes {
		return inspectedCacheEntry{}, errors.New("入口文件 *.model3.json 体积无效")
	}
	raw, err := os.ReadFile(entryAbs)
	if err != nil {
		return inspectedCacheEntry{}, fmt.Errorf("读取 %s 失败: %w", modelJSONRel, err)
	}
	var parsed cubismModel3JSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return inspectedCacheEntry{}, fmt.Errorf("解析 %s 失败，JSON 格式无效", modelJSONRel)
	}

	entryBaseDir := path.Dir(modelJSONRel)
	resolveRef := func(ref string) (string, string, error) {
		trimmed := strings.TrimSpace(ref)
		if trimmed == "" {
			return "", "", errors.New("引用路径为空")
		}
		joined := trimmed
		if entryBaseDir != "." && entryBaseDir != "" {
			joined = path.Join(entryBaseDir, trimmed)
		}
		norm, ok := normalizeZipRelPath(joined)
		if !ok {
			return "", "", fmt.Errorf("引用路径非法 %q", ref)
		}
		abs, err := resolveContainedFile(rootDir, modelDir, norm)
		if err != nil {
			return "", "", fmt.Errorf("引用文件缺失或越界: %s", ref)
		}
		info, sErr := os.Stat(abs)
		if sErr != nil || info.IsDir() || info.Size() <= 0 {
			return "", "", fmt.Errorf("引用文件为空或缺失: %s", ref)
		}
		return norm, abs, nil
	}

	if strings.TrimSpace(parsed.FileReferences.Moc) == "" {
		return inspectedCacheEntry{}, errors.New("model3.json 缺少 FileReferences.Moc 字段")
	}
	if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(parsed.FileReferences.Moc)), ".moc3") {
		return inspectedCacheEntry{}, errors.New("model3.json 引用的 Moc 文件必须是 .moc3 格式（Cubism 4/5）")
	}
	_, mocAbs, err := resolveRef(parsed.FileReferences.Moc)
	if err != nil {
		return inspectedCacheEntry{}, fmt.Errorf("核心模型文件校验失败: %w", err)
	}
	if err := validateMoc3Magic(mocAbs); err != nil {
		return inspectedCacheEntry{}, fmt.Errorf("核心模型文件格式校验失败: %w", err)
	}
	mocInfo, err := os.Stat(mocAbs)
	if err != nil {
		return inspectedCacheEntry{}, fmt.Errorf("读取核心模型文件状态失败: %w", err)
	}

	if len(parsed.FileReferences.Textures) == 0 {
		return inspectedCacheEntry{}, errors.New("model3.json 缺少 FileReferences.Textures 贴图声明")
	}
	for _, tex := range parsed.FileReferences.Textures {
		normTex, texAbs, err := resolveRef(tex)
		if err != nil {
			return inspectedCacheEntry{}, fmt.Errorf("贴图文件校验失败: %w", err)
		}
		ext := strings.ToLower(filepath.Ext(normTex))
		if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".webp" {
			return inspectedCacheEntry{}, fmt.Errorf("不支持的贴图格式 %q", tex)
		}
		if err := validateTextureMagic(texAbs, ext); err != nil {
			return inspectedCacheEntry{}, fmt.Errorf("贴图文件 %q 校验失败: %w", tex, err)
		}
	}

	expressions := make([]string, 0, len(parsed.FileReferences.Expressions))
	seenExp := map[string]struct{}{}
	for _, exp := range parsed.FileReferences.Expressions {
		name := strings.TrimSpace(exp.Name)
		if name == "" {
			name = strings.TrimSuffix(path.Base(strings.TrimSpace(exp.File)), ".exp3.json")
		}
		if name == "" {
			continue
		}
		if _, _, err := resolveRef(exp.File); err != nil {
			continue
		}
		if _, dup := seenExp[name]; !dup {
			seenExp[name] = struct{}{}
			expressions = append(expressions, name)
		}
	}

	motionGroups := make([]string, 0, len(parsed.FileReferences.Motions))
	for groupName, items := range parsed.FileReferences.Motions {
		trimmed := strings.TrimSpace(groupName)
		if trimmed == "" || len(items) == 0 {
			continue
		}
		valid := false
		for _, it := range items {
			if _, _, err := resolveRef(it.File); err == nil {
				valid = true
				break
			}
		}
		if valid {
			motionGroups = append(motionGroups, trimmed)
		}
	}
	sort.Strings(motionGroups)

	lipSyncParams := []string{}
	seenParam := map[string]struct{}{}
	for _, g := range parsed.Groups {
		if !strings.EqualFold(strings.TrimSpace(g.Name), "LipSync") {
			continue
		}
		for _, pid := range g.Ids {
			clean := strings.TrimSpace(pid)
			if clean == "" {
				continue
			}
			if _, dup := seenParam[clean]; !dup {
				seenParam[clean] = struct{}{}
				lipSyncParams = append(lipSyncParams, clean)
			}
		}
	}

	vTag := fmt.Sprintf("%d-%d", latestMod.UnixNano(), totalBytes)
	return inspectedCacheEntry{
		dirModTime:   dirInfo.ModTime(),
		entryAbs:     entryAbs,
		entryModTime: entryInfo.ModTime(),
		entrySize:    entryInfo.Size(),
		mocAbs:       mocAbs,
		mocModTime:   mocInfo.ModTime(),
		mocSize:      mocInfo.Size(),
		cachedAt:     time.Now(),
		model: inspectedModel{
			entryRel:      modelJSONRel,
			expressions:   expressions,
			motionGroups:  motionGroups,
			lipSyncParams: lipSyncParams,
			fileCount:     fileCount,
			totalBytes:    totalBytes,
			versionTag:    vTag,
		},
	}, nil
}

func validateMoc3Magic(absPath string) error {
	f, err := os.Open(absPath)
	if err != nil {
		return errors.New("无法读取 .moc3 文件")
	}
	defer f.Close()
	var head [4]byte
	if _, err := io.ReadFull(f, head[:]); err != nil {
		return errors.New(".moc3 文件不完整")
	}
	if string(head[:]) != "MOC3" {
		return errors.New(".moc3 文件头无效（不是有效的 Cubism 4 模型文件）")
	}
	return nil
}

func validateTextureMagic(absPath, ext string) error {
	f, err := os.Open(absPath)
	if err != nil {
		return errors.New("无法读取贴图文件")
	}
	defer f.Close()
	var head [12]byte
	n, err := io.ReadFull(f, head[:])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return errors.New("读取贴图文件头失败")
	}
	switch ext {
	case ".png":
		if n < 8 || string(head[:8]) != "\x89PNG\r\n\x1a\n" {
			return errors.New("PNG 文件头无效")
		}
	case ".jpg", ".jpeg":
		if n < 3 || head[0] != 0xff || head[1] != 0xd8 || head[2] != 0xff {
			return errors.New("JPEG 文件头无效")
		}
	case ".webp":
		if n < 12 || string(head[:4]) != "RIFF" || string(head[8:12]) != "WEBP" {
			return errors.New("WebP 文件头无效")
		}
	}
	return nil
}
