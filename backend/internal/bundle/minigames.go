package bundle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"muxiaokui-companion/internal/minigame"
	"muxiaokui-companion/internal/protocol"
)

// minigameExportItem describes one pre-validated private minigame queued for bundle export.
type minigameExportItem struct {
	ID      string
	Name    string
	Version string
}

// validateMinigameExports checks that every requested minigame id names an existing private local-*
// game (built-in games are read-only and never packaged) before any archive bytes are written.
func (s *Service) validateMinigameExports(ctx context.Context, ids []string) ([]minigameExportItem, error) {
	hasAny := false
	for _, rawID := range ids {
		if strings.TrimSpace(rawID) != "" {
			hasAny = true
			break
		}
	}
	if !hasAny {
		return nil, nil
	}
	if s.minigames == nil {
		return nil, fmt.Errorf("%w: 小游戏服务未初始化", ErrInvalidBundle)
	}
	seen := map[string]struct{}{}
	var out []minigameExportItem
	for _, rawID := range ids {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if !strings.HasPrefix(id, minigame.PrivateGamePrefix) {
			return nil, fmt.Errorf("%w: 仅私有小游戏（%s*）可随角色包导出：%q", ErrInvalidBundle, minigame.PrivateGamePrefix, id)
		}
		manifest, _, exists, err := s.minigames.DescribeLocalGame(ctx, id)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, fmt.Errorf("%w: 小游戏 %q 不存在，无法导出", ErrInvalidBundle, id)
		}
		out = append(out, minigameExportItem{ID: id, Name: manifest.Name, Version: manifest.Version})
	}
	return out, nil
}

// stagedMinigameDir is one validated minigames/<id>/ package inside an extracted bundle.
type stagedMinigameDir struct {
	ID          string
	Dir         string
	Manifest    protocol.MinigameManifest
	Fingerprint string
}

// validateMinigamesFolder validates every minigames/<id>/ directory inside an extracted bundle:
// only private local-* ids are allowed, the directory name must equal the game.json id, and each
// package manifest must pass fail-closed validation.
func validateMinigamesFolder(minigamesRoot string) ([]stagedMinigameDir, error) {
	entries, err := os.ReadDir(minigamesRoot)
	if err != nil {
		return nil, fmt.Errorf("%w: minigames/ 目录不可读", ErrInvalidBundle)
	}
	var out []stagedMinigameDir
	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if !ent.IsDir() {
			return nil, fmt.Errorf("%w: minigames/ 目录下只允许小游戏子目录，发现非法文件 %q", ErrInvalidBundle, name)
		}
		if !strings.HasPrefix(name, minigame.PrivateGamePrefix) {
			return nil, fmt.Errorf("%w: minigames/%s 不是私有小游戏目录（须以 %s 开头）", ErrInvalidBundle, name, minigame.PrivateGamePrefix)
		}
		dir := filepath.Join(minigamesRoot, name)
		manifest, fp, iErr := minigame.InspectGameDir(dir)
		if iErr != nil {
			return nil, fmt.Errorf("%w: 小游戏 %q 无效: %v", ErrInvalidBundle, name, iErr)
		}
		if fErr := minigame.ValidateGameDirFiles(dir); fErr != nil {
			return nil, fmt.Errorf("%w: 小游戏 %q 文件不合法: %v", ErrInvalidBundle, name, fErr)
		}
		if manifest.ID != name {
			return nil, fmt.Errorf("%w: 小游戏目录名 %q 与 game.json 内的 id %q 不一致", ErrInvalidBundle, name, manifest.ID)
		}
		out = append(out, stagedMinigameDir{ID: name, Dir: dir, Manifest: manifest, Fingerprint: fp})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// importMinigameFromDir repacks one extracted minigames/<id>/ directory into a zip and installs it
// through MinigameStore.ImportZip (atomic directory swap with overwrite rollback inside the domain).
func (s *Service) importMinigameFromDir(ctx context.Context, sg stagedMinigameDir, modelID string, overwrite bool, tmpDir string) error {
	zipPath := filepath.Join(tmpDir, sg.ID+".zip")
	if err := zipDirectoryToFile(ctx, sg.Dir, zipPath); err != nil {
		return fmt.Errorf("repack minigame %s: %w", sg.ID, err)
	}
	f, err := os.Open(zipPath)
	if err != nil {
		return fmt.Errorf("open repacked minigame zip: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if _, err := s.minigames.ImportZip(ctx, f, info.Size(), sg.ID, modelID, overwrite); err != nil {
		return err
	}
	return nil
}
