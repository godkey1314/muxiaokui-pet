package bundle

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/protocol"
)

// EnsureFactorySeedApplied imports seedZipPath exactly once on a fresh empty database,
// never overwriting existing developer or user configurations.
func (s *Service) EnsureFactorySeedApplied(ctx context.Context, seedZipPath string) (bool, error) {
	if s.settings == nil {
		return false, nil
	}
	if applied, ok, err := s.settings.GetSetting(ctx, settingKeyFactorySeeded); err == nil && ok && strings.TrimSpace(applied) == "1" {
		return false, nil
	}
	// Protect any already-configured database (such as the creator's working repo) from being overwritten.
	for _, existingKey := range []string{"active_live2d_id", "active_pack_id", "live2d_display_prefs_json", "pet_interaction_rules_json"} {
		if val, ok, err := s.settings.GetSetting(ctx, existingKey); err == nil && ok && strings.TrimSpace(val) != "" {
			_ = s.settings.SetSetting(ctx, settingKeyFactorySeeded, "1")
			return false, nil
		}
	}
	info, err := os.Stat(seedZipPath)
	if err != nil || info.IsDir() || info.Size() <= 0 {
		return false, nil
	}
	res, err := s.ImportBundle(ctx, seedZipPath, ImportOptions{
		OverwriteExisting:   true,
		AllowBuiltinTarget:  true,
		Activate:            true,
		PreserveBuiltinFlag: true,
	})
	if err != nil {
		return false, fmt.Errorf("apply factory seed bundle %s: %w", seedZipPath, err)
	}
	if err := s.settings.SetSetting(ctx, settingKeyFactorySeeded, "1"); err != nil {
		return true, err
	}
	s.logger.Info("applied factory seed bundle", "includes", strings.Join(res.Includes, ","), "personaStaged", res.PersonaStaged)
	return true, nil
}

// ExportFactorySeed writes a clean self-contained factory seed ZIP using the currently active Live2D model,
// active voice pack, and persona markdown (containing zero chat logs, memories, or API credentials).
func (s *Service) ExportFactorySeed(ctx context.Context, outZipPath string, fallbackPersonaName, fallbackPersonaContent string) (protocol.BundleManifest, error) {
	if err := os.MkdirAll(filepath.Dir(outZipPath), 0o755); err != nil {
		return protocol.BundleManifest{}, err
	}
	activeModelID := live2d.DefaultModelID
	if s.live2d != nil {
		activeModelID = s.live2d.EffectiveActiveModelID(ctx)
		if activeModelID == "" {
			activeModelID = live2d.DefaultModelID
		}
	}
	activePackID := ""
	if s.packs != nil {
		activePackID = s.packs.ActivePackID(ctx)
	}

	personaName := strings.TrimSpace(fallbackPersonaName)
	personaContent := strings.TrimSpace(fallbackPersonaContent)
	if s.personas != nil {
		list := s.personas.ListPersonas(ctx)
		for _, c := range list.Cards {
			if c.Active && strings.TrimSpace(c.Content) != "" {
				personaName = c.Name
				personaContent = c.Content
				break
			}
		}
		if personaContent == "" && len(list.Cards) > 0 {
			personaName = list.Cards[0].Name
			personaContent = list.Cards[0].Content
		}
	}
	if personaName == "" {
		personaName = protocol.DSHDefaultPersonaName
	}

	seedStage, mkErr := os.MkdirTemp("", "muxiaokui-seed-export-")
	if mkErr != nil {
		return protocol.BundleManifest{}, fmt.Errorf("create seed export staging dir: %w", mkErr)
	}
	defer func() { _ = os.RemoveAll(seedStage) }()

	baseZipPath := filepath.Join(seedStage, "base.zip")
	baseFile, err := os.OpenFile(baseZipPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return protocol.BundleManifest{}, err
	}

	// Build via ExportBundle for Live2D + VoicePack on disk, then stream into final archive with persona.
	exportReq := protocol.BundleExportRequest{
		Live2DModelID: activeModelID,
		VoicePackID:   activePackID,
		ArchiveName:   "default-character-seed",
	}
	manifest, exportErr := s.ExportBundle(ctx, exportReq, baseFile)
	baseCloseErr := baseFile.Close()
	if exportErr != nil {
		return protocol.BundleManifest{}, exportErr
	}
	if baseCloseErr != nil {
		return protocol.BundleManifest{}, baseCloseErr
	}

	tmpPath := outZipPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return protocol.BundleManifest{}, err
	}

	zw := zip.NewWriter(f)
	zr, err := zip.OpenReader(baseZipPath)
	if err != nil {
		_ = zw.Close()
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return protocol.BundleManifest{}, err
	}
	for _, zf := range zr.File {
		if strings.EqualFold(zf.Name, manifestFileName) {
			continue
		}
		if err := copySingleZipEntry(zw, zf, zf.Name); err != nil {
			_ = zr.Close()
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return protocol.BundleManifest{}, err
		}
	}
	_ = zr.Close()
	if personaContent != "" {
		raw, err := json.MarshalIndent(personaPayload{Name: personaName, Content: personaContent}, "", "  ")
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return protocol.BundleManifest{}, err
		}
		if err := writeZipBytes(zw, protocol.BundleFolderDSHPersona+"/"+personaFileName, append(raw, '\n')); err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return protocol.BundleManifest{}, err
		}
		manifest.Includes = append(manifest.Includes, protocol.BundleFolderDSHPersona)
		manifest.DSHPersona = &protocol.BundlePersonaMeta{Name: personaName}
	}
	mRaw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		_ = zw.Close()
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return protocol.BundleManifest{}, err
	}
	if err := writeZipBytes(zw, manifestFileName, append(mRaw, '\n')); err != nil {
		_ = zw.Close()
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return protocol.BundleManifest{}, err
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return protocol.BundleManifest{}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return protocol.BundleManifest{}, err
	}
	if err := fsutil.RenameWithRetry(tmpPath, outZipPath); err != nil {
		_ = os.Remove(tmpPath)
		return protocol.BundleManifest{}, err
	}
	return manifest, nil
}
