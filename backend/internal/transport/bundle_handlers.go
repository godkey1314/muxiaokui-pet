package transport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/bundle"
	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/minigame"
	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/petassets"
	"muxiaokui-companion/internal/protocol"
)

type bundleHandlers struct {
	logger  *slog.Logger
	bundle  *bundle.Service
	petSync *PetSyncHub
}

func (h *bundleHandlers) handleStudioExportBundle(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	if h.bundle == nil {
		writeCodedError(w, h.logger, errcode.BundleUnavailable, "资产包导出服务未初始化")
		return
	}
	var req protocol.BundleExportRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}

	stageDir, err := os.MkdirTemp("", "muxiaokui-bundle-export-")
	if err != nil {
		writeCodedError(w, h.logger, errcode.BundleExportFailed, "创建导出临时目录失败")
		return
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	zipPath := filepath.Join(stageDir, "bundle.zip")
	out, err := os.OpenFile(zipPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		writeCodedError(w, h.logger, errcode.BundleExportFailed, "创建导出压缩包失败")
		return
	}
	manifest, exportErr := h.bundle.ExportBundle(r.Context(), req, out)
	closeErr := out.Close()
	if exportErr != nil {
		h.writeBundleError(w, reqID, exportErr)
		return
	}
	if closeErr != nil {
		writeCodedError(w, h.logger, errcode.BundleExportFailed, "")
		return
	}

	in, err := os.Open(zipPath)
	if err != nil {
		writeCodedError(w, h.logger, errcode.BundleExportFailed, "读取导出压缩包失败")
		return
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		writeCodedError(w, h.logger, errcode.BundleExportFailed, "读取导出文件信息失败")
		return
	}

	dlName := sanitizeDownloadASCIIFilename(manifest.Name)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, dlName))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, dlName+".zip", info.ModTime(), in)
}

func (h *bundleHandlers) handleStudioPreviewBundle(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	if h.bundle == nil {
		writeCodedError(w, h.logger, errcode.BundleUnavailable, "资产包预览服务未初始化")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, bundle.MaxImportBundleZipBytes+(2<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, "请使用 multipart/form-data 上传 .zip 资产压缩包")
		return
	}

	stageDir, err := os.MkdirTemp("", "muxiaokui-bundle-http-preview-")
	if err != nil {
		writeCodedError(w, h.logger, errcode.BundlePreviewFailed, "创建预览临时目录失败")
		return
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	var zipPath string
	for {
		part, nextErr := mr.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(nextErr, &maxBytesErr) {
				writeCodedError(w, h.logger, errcode.BundleTooLarge, "")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "解析资产预览表单失败")
			return
		}
		if part.FormName() != "file" {
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			_ = part.Close()
			continue
		}
		if zipPath != "" {
			_ = part.Close()
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "单次请求仅允许上传一个压缩包")
			return
		}
		if !strings.EqualFold(filepath.Ext(strings.TrimSpace(part.FileName())), ".zip") {
			_ = part.Close()
			writeCodedError(w, h.logger, errcode.InvalidArchive, "仅支持预览 .zip 格式压缩包")
			return
		}
		dst := filepath.Join(stageDir, "preview.zip")
		out, createErr := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if createErr != nil {
			_ = part.Close()
			writeCodedError(w, h.logger, errcode.BundlePreviewFailed, "创建预览临时文件失败")
			return
		}
		_, copyErr := io.Copy(out, part)
		closeErr := out.Close()
		_ = part.Close()
		if copyErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(copyErr, &maxBytesErr) {
				writeCodedError(w, h.logger, errcode.BundleTooLarge, "")
				return
			}
			writeCodedErrorWithStatus(w, h.logger, http.StatusBadRequest, errcode.BundlePreviewFailed, "读取上传压缩包失败")
			return
		}
		if closeErr != nil {
			writeCodedError(w, h.logger, errcode.BundlePreviewFailed, "保存预览临时文件失败")
			return
		}
		zipPath = dst
	}
	if zipPath == "" {
		writeCodedError(w, h.logger, errcode.MissingFile, "请选择要预览的 .zip 压缩包")
		return
	}

	opCtx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	res, err := h.bundle.PreviewBundle(opCtx, zipPath)
	if err != nil {
		h.writeBundleError(w, reqID, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, res)
}

func (h *bundleHandlers) handleStudioImportBundle(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	if h.bundle == nil {
		writeCodedError(w, h.logger, errcode.BundleUnavailable, "资产包导入服务未初始化")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, bundle.MaxImportBundleZipBytes+(2<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, "请使用 multipart/form-data 上传 .zip 资产压缩包")
		return
	}

	stageDir, err := os.MkdirTemp("", "muxiaokui-bundle-http-import-")
	if err != nil {
		writeCodedError(w, h.logger, errcode.BundleImportFailed, "创建导入临时目录失败")
		return
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	var (
		zipPath           string
		opts              bundle.ImportOptions
		hasActivate       bool
		mode              string
		selectionRaw      string
		hasSelection      bool
		selectionTooLarge bool
	)

	for {
		part, nextErr := mr.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(nextErr, &maxBytesErr) {
				writeCodedError(w, h.logger, errcode.BundleTooLarge, "")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "解析资产导入表单失败")
			return
		}
		switch part.FormName() {
		case "file":
			if zipPath != "" {
				_ = part.Close()
				writeCodedError(w, h.logger, errcode.InvalidMultipart, "单次请求仅允许上传一个压缩包")
				return
			}
			origName := strings.TrimSpace(part.FileName())
			if !strings.EqualFold(filepath.Ext(origName), ".zip") {
				_ = part.Close()
				writeCodedError(w, h.logger, errcode.InvalidArchive, "仅支持导入 .zip 格式压缩包")
				return
			}
			dst := filepath.Join(stageDir, "import.zip")
			out, createErr := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if createErr != nil {
				_ = part.Close()
				writeCodedError(w, h.logger, errcode.BundleImportFailed, "创建导入临时文件失败")
				return
			}
			_, copyErr := io.Copy(out, part)
			closeErr := out.Close()
			_ = part.Close()
			if copyErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(copyErr, &maxBytesErr) {
					writeCodedError(w, h.logger, errcode.BundleTooLarge, "")
					return
				}
				writeCodedErrorWithStatus(w, h.logger, http.StatusBadRequest, errcode.BundleImportFailed, "读取上传压缩包失败")
				return
			}
			if closeErr != nil {
				writeCodedError(w, h.logger, errcode.BundleImportFailed, "保存导入临时文件失败")
				return
			}
			zipPath = dst
		case "name":
			raw, _ := io.ReadAll(io.LimitReader(part, 512))
			_ = part.Close()
			opts.OverrideName = strings.TrimSpace(string(raw))
		case "description":
			raw, _ := io.ReadAll(io.LimitReader(part, 2048))
			_ = part.Close()
			opts.OverrideDescription = strings.TrimSpace(string(raw))
		case "overwrite":
			parsed, parseErr := parseStrictMultipartBool(part)
			if parseErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(parseErr, &maxBytesErr) {
					writeCodedError(w, h.logger, errcode.BundleTooLarge, "")
					return
				}
				writeCodedError(w, h.logger, errcode.InvalidBundleParam, "overwrite 参数必须为 true/false 或 1/0")
				return
			}
			opts.OverwriteExisting = parsed
		case "activate":
			parsed, parseErr := parseStrictMultipartBool(part)
			if parseErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(parseErr, &maxBytesErr) {
					writeCodedError(w, h.logger, errcode.BundleTooLarge, "")
					return
				}
				writeCodedError(w, h.logger, errcode.InvalidBundleParam, "activate 参数必须为 true/false 或 1/0")
				return
			}
			opts.Activate = parsed
			hasActivate = true
		case "mode":
			raw, _ := io.ReadAll(io.LimitReader(part, 32))
			_ = part.Close()
			mode = strings.ToLower(strings.TrimSpace(string(raw)))
		case "selection":
			raw, _ := io.ReadAll(io.LimitReader(part, 64*1024+1))
			_ = part.Close()
			if len(raw) > 64*1024 {
				selectionTooLarge = true
				continue
			}
			selectionRaw = string(raw)
			hasSelection = true
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			_ = part.Close()
		}
	}

	if mode == "incremental" && selectionTooLarge {
		writeCodedError(w, h.logger, errcode.InvalidBundleParam, "selection 参数超过 64KB 上限，请减少勾选条目后重试")
		return
	}

	if zipPath == "" {
		writeCodedError(w, h.logger, errcode.MissingFile, "请选择要导入的 .zip 压缩包")
		return
	}
	if !hasActivate {
		opts.AutoActivateEmpty = true
	}

	opCtx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()
	var res protocol.BundleImportResult
	switch mode {
	case "":
		res, err = h.bundle.ImportBundle(opCtx, zipPath, opts)
	case "overwrite":
		opts.OverwriteExisting = true
		res, err = h.bundle.ImportBundle(opCtx, zipPath, opts)
	case "incremental":
		incOpts := bundle.IncrementalImportOptions{ImportOptions: opts}
		if hasSelection && strings.TrimSpace(selectionRaw) != "" {
			var sel protocol.BundleSelection
			if uErr := json.Unmarshal([]byte(selectionRaw), &sel); uErr != nil {
				writeCodedError(w, h.logger, errcode.InvalidBundleParam, "selection 参数必须为合法的选择清单 JSON")
				return
			}
			incOpts.Selection = &sel
		}
		res, err = h.bundle.ImportBundleIncremental(opCtx, zipPath, incOpts)
	default:
		writeCodedError(w, h.logger, errcode.InvalidBundleParam, "mode 参数仅支持 incremental 或 overwrite")
		return
	}
	if err != nil {
		h.writeBundleError(w, reqID, err)
		return
	}
	if res.Live2D != nil {
		publishPetSyncEvent(h.petSync, "live2d_updated", res.Live2D.ID, &res.Live2D.Display)
		publishPetSyncEvent(h.petSync, "pet_assets_updated", res.Live2D.ID, nil)
		publishPetSyncEvent(h.petSync, "minigames_updated", res.Live2D.ID, nil)
	} else if res.VoicePack != nil {
		publishPetSyncEvent(h.petSync, "pet_assets_updated", "", nil)
	}
	writeJSON(w, h.logger, http.StatusCreated, res)
}

var errInvalidBoolParam = errors.New("invalid strict boolean parameter")

func parseStrictMultipartBool(part io.ReadCloser) (bool, error) {
	raw, readErr := io.ReadAll(io.LimitReader(part, 17))
	_ = part.Close()
	if readErr != nil {
		return false, readErr
	}
	if len(raw) > 16 {
		return false, errInvalidBoolParam
	}
	val := strings.TrimSpace(string(raw))
	switch {
	case val == "" || val == "0" || strings.EqualFold(val, "false"):
		return false, nil
	case val == "1" || strings.EqualFold(val, "true"):
		return true, nil
	default:
		return false, errInvalidBoolParam
	}
}

func (h *bundleHandlers) writeBundleError(w http.ResponseWriter, reqID string, err error) {
	if diags := minigame.ExtractDiagnostics(err); len(diags) > 0 {
		code := errcode.InvalidMinigameManifest
		msg := publicPackErrorDetail(err, minigame.ErrInvalidManifest, "小游戏 game.json 协议校验未通过")
		if errors.Is(err, minigame.ErrInvalidArchive) {
			code = errcode.InvalidMinigameArchive
			msg = publicPackErrorDetail(err, minigame.ErrInvalidArchive, "小游戏压缩包或文件内容不合法")
		}
		def := errcode.MustLookup(code)
		writeJSON(w, h.logger, def.HTTPStatus, minigameErrorResponse{
			Error:       protocol.ErrorBody{Code: string(def.Code), Message: msg},
			Diagnostics: diags,
		})
		return
	}
	switch {
	case errors.Is(err, bundle.ErrEmptyExportSelection):
		writeCodedError(w, h.logger, errcode.InvalidBundle, publicPackErrorDetail(err, bundle.ErrEmptyExportSelection, "请至少选择一项要导出的内容"))
	case errors.Is(err, bundle.ErrInvalidBundle):
		writeCodedError(w, h.logger, errcode.InvalidBundle, publicPackErrorDetail(err, bundle.ErrInvalidBundle, "资产压缩包格式或内容无效"))
	case errors.Is(err, bundle.ErrBundleTooLarge):
		writeCodedError(w, h.logger, errcode.BundleTooLarge, publicPackErrorDetail(err, bundle.ErrBundleTooLarge, "压缩包体积超出限制"))
	case errors.Is(err, bundle.ErrDSHNotInstalled) || errors.Is(err, bundle.ErrPluginConfigNotFound):
		writeCodedErrorWithStatus(w, h.logger, http.StatusConflict, errcode.DSHNotInstalled, publicPackErrorDetail(err, bundle.ErrPluginConfigNotFound, publicPackErrorDetail(err, bundle.ErrDSHNotInstalled, "尚未安装或启动 DSH 运行环境")))
	case errors.Is(err, bundle.ErrPersonaNotFound):
		writeCodedError(w, h.logger, errcode.PersonaNotFound, publicPackErrorDetail(err, bundle.ErrPersonaNotFound, "未找到指定的 DSH 角色卡"))
	case errors.Is(err, live2d.ErrInvalidModelID), errors.Is(err, live2d.ErrInvalidArchive), errors.Is(err, live2d.ErrModelNotFound), errors.Is(err, live2d.ErrModelAlreadyExists), errors.Is(err, live2d.ErrArchiveTooLarge):
		writeLive2DError(w, h.logger, reqID, err)
	case errors.Is(err, pack.ErrInvalidPackID), errors.Is(err, pack.ErrPackNotFound), errors.Is(err, pack.ErrPackAlreadyExists), errors.Is(err, pack.ErrUnsafeArchive), errors.Is(err, pack.ErrMediaTooLarge), errors.Is(err, pack.ErrInvalidMedia), errors.Is(err, pack.ErrInvalidVoicePack), errors.Is(err, pack.ErrPackBusy):
		writePackError(w, h.logger, reqID, err)
	case errors.Is(err, petassets.ErrInvalidAssetID):
		writeCodedError(w, h.logger, errcode.InvalidPetAssetID, publicPackErrorDetail(err, petassets.ErrInvalidAssetID, "桌宠素材标识无效"))
	case errors.Is(err, minigame.ErrInvalidArchive), errors.Is(err, minigame.ErrInvalidManifest), errors.Is(err, minigame.ErrInvalidFilePath):
		writeCodedError(w, h.logger, errcode.InvalidMinigameManifest, publicPackErrorDetail(err, minigame.ErrInvalidManifest, "小游戏内容校验未通过"))
	case errors.Is(err, minigame.ErrArchiveTooLarge):
		writeCodedError(w, h.logger, errcode.MinigameArchiveTooLarge, publicPackErrorDetail(err, minigame.ErrArchiveTooLarge, "小游戏压缩包体积超出上限"))
	case errors.Is(err, petassets.ErrInvalidAsset):
		writeCodedError(w, h.logger, errcode.InvalidPetAsset, publicPackErrorDetail(err, petassets.ErrInvalidAsset, "桌宠素材文件格式或内容无效"))
	case errors.Is(err, petassets.ErrInvalidParam):
		writeCodedError(w, h.logger, errcode.InvalidPetParam, publicPackErrorDetail(err, petassets.ErrInvalidParam, "桌宠素材参数超出允许范围"))
	case errors.Is(err, petassets.ErrInvalidRule):
		writeCodedError(w, h.logger, errcode.InvalidPetRule, publicPackErrorDetail(err, petassets.ErrInvalidRule, "桌宠交互规则配置无效"))
	case errors.Is(err, petassets.ErrAssetTooLarge):
		writeCodedError(w, h.logger, errcode.PetAssetTooLarge, publicPackErrorDetail(err, petassets.ErrAssetTooLarge, "素材文件体积超出上限"))
	case errors.Is(err, petassets.ErrInvalidFilePath):
		writeCodedError(w, h.logger, errcode.InvalidFilePath, publicPackErrorDetail(err, petassets.ErrInvalidFilePath, "桌宠素材路径无效"))
	case errors.Is(err, minigame.ErrInvalidParam):
		writeCodedError(w, h.logger, errcode.InvalidMinigameParam, publicPackErrorDetail(err, minigame.ErrInvalidParam, "小游戏绑定参数无效"))
	case errors.Is(err, minigame.ErrSettingsReadOnly):
		writeCodedError(w, h.logger, errcode.SettingsReadOnly, "")
	default:
		h.logger.Error("bundle operation failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.BundleOperationFailed, "")
	}
}

func sanitizeDownloadASCIIFilename(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		return "companion-bundle"
	}
	if len(out) > 48 {
		return out[:48]
	}
	return out
}
