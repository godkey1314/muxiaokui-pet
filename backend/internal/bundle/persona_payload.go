package bundle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func readPersonaFromDir(dir string) (personaPayload, error) {
	jsonPath := filepath.Join(dir, personaFileName)
	if info, err := os.Stat(jsonPath); err == nil && !info.IsDir() && info.Size() <= maxBundleJSONBytes {
		raw, err := os.ReadFile(jsonPath)
		if err != nil {
			return personaPayload{}, fmt.Errorf("read persona.json: %w", err)
		}
		var p personaPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return personaPayload{}, fmt.Errorf("%w: persona.json 格式无效", ErrInvalidBundle)
		}
		return validatePersonaPayload(p)
	}
	// Fallback: accept a single .md file inside dsh-persona/.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return personaPayload{}, fmt.Errorf("%w: dsh-persona 目录不可读", ErrInvalidBundle)
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.EqualFold(filepath.Ext(ent.Name()), ".md") {
			continue
		}
		mdPath := filepath.Join(dir, ent.Name())
		info, sErr := os.Lstat(mdPath)
		if sErr != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return personaPayload{}, fmt.Errorf("%w: dsh-persona 文件类型非法", ErrInvalidBundle)
		}
		if info.Size() > maxBundleJSONBytes {
			return personaPayload{}, fmt.Errorf("%w: dsh-persona 文件超出体积上限", ErrBundleTooLarge)
		}
		raw, rErr := os.ReadFile(mdPath)
		if rErr != nil {
			return personaPayload{}, rErr
		}
		name := strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name()))
		return validatePersonaPayload(personaPayload{Name: name, Content: string(raw)})
	}
	return personaPayload{}, fmt.Errorf("%w: dsh-persona 目录缺少 persona.json", ErrInvalidBundle)
}

func validatePersonaPayload(p personaPayload) (personaPayload, error) {
	p.Name = strings.TrimSpace(p.Name)
	p.Content = strings.TrimSpace(p.Content)
	if p.Name == "" || utf8.RuneCountInString(p.Name) > maxPersonaNameRunes {
		return personaPayload{}, fmt.Errorf("%w: DSH 角色卡名称需为 1~%d 字符", ErrInvalidBundle, maxPersonaNameRunes)
	}
	if p.Content == "" || utf8.RuneCountInString(p.Content) > maxPersonaContentRunes {
		return personaPayload{}, fmt.Errorf("%w: DSH 角色卡内容为空或超出长度上限", ErrInvalidBundle)
	}
	return p, nil
}
