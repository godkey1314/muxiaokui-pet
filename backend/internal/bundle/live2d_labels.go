package bundle

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"muxiaokui-companion/internal/protocol"
)

const labelsFileName = "labels.json"

func writeLive2DBundlePrefs(zw *zip.Writer, view protocol.Live2DModelView) error {
	dispRaw, err := json.MarshalIndent(view.Display, "", "  ")
	if err != nil {
		return err
	}
	if err := writeZipBytes(zw, protocol.BundleFolderLive2D+"/"+displayFileName, append(dispRaw, '\n')); err != nil {
		return err
	}

	labels := view.Labels
	if labels.Expressions == nil {
		labels.Expressions = map[string]string{}
	}
	if labels.MotionGroups == nil {
		labels.MotionGroups = map[string]string{}
	}
	labelsRaw, err := json.MarshalIndent(labels, "", "  ")
	if err != nil {
		return err
	}
	return writeZipBytes(zw, protocol.BundleFolderLive2D+"/"+labelsFileName, append(labelsRaw, '\n'))
}

func applyBundledLive2DPrefs(
	ctx context.Context,
	s *Service,
	live2dRoot string,
	manifest protocol.BundleManifest,
	importedModel protocol.Live2DModelView,
	warnings *[]string,
) protocol.Live2DModelView {
	updated := false

	var bundledDisplay *protocol.Live2DDisplayConfig
	if dispRaw, rErr := os.ReadFile(filepath.Join(live2dRoot, displayFileName)); rErr == nil {
		var d protocol.Live2DDisplayConfig
		if json.Unmarshal(dispRaw, &d) == nil && d.Scale > 0 {
			bundledDisplay = &d
		}
	} else if manifest.Live2D != nil && manifest.Live2D.Display.Scale > 0 {
		d := manifest.Live2D.Display
		bundledDisplay = &d
	}
	if bundledDisplay != nil {
		if err := s.live2d.SetDisplayPref(ctx, importedModel.ID, *bundledDisplay); err != nil {
			*warnings = append(*warnings, "模型缩放参数保存失败："+err.Error())
		} else {
			updated = true
		}
	}

	labelsPath := filepath.Join(live2dRoot, labelsFileName)
	if info, statErr := os.Stat(labelsPath); statErr == nil {
		if info.IsDir() {
			*warnings = append(*warnings, "模型标签映射文件 live2d/labels.json 不能为目录，已跳过")
		} else if info.Size() > maxBundleJSONBytes {
			*warnings = append(*warnings, fmt.Sprintf("模型标签映射文件 live2d/labels.json 超过 %d 字节上限，已跳过", maxBundleJSONBytes))
		} else if labelsRaw, rErr := os.ReadFile(labelsPath); rErr != nil {
			*warnings = append(*warnings, "模型标签映射读取失败："+rErr.Error())
		} else {
			var bundledLabels protocol.Live2DModelLabels
			if uErr := json.Unmarshal(labelsRaw, &bundledLabels); uErr != nil {
				*warnings = append(*warnings, "模型标签映射解析失败："+uErr.Error())
			} else if err := s.live2d.SetModelLabels(ctx, importedModel.ID, bundledLabels); err != nil {
				*warnings = append(*warnings, "模型标签映射保存失败："+err.Error())
			} else {
				updated = true
			}
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		*warnings = append(*warnings, "模型标签映射检查失败："+statErr.Error())
	}

	if updated {
		if refreshed, rErr := s.live2d.GetModelView(ctx, importedModel.ID); rErr == nil {
			return refreshed
		}
	}
	return importedModel
}
