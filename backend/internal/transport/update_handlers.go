package transport

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/protocol"
	"muxiaokui-companion/internal/redact"
	"muxiaokui-companion/internal/updater"
)

type updateHandlers struct {
	logger  *slog.Logger
	updater *updater.Service
}

func (h *updateHandlers) handleGetUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if h.updater == nil {
		writeCodedError(w, h.logger, errcode.UpdaterUnavailable, "")
		return
	}
	writeJSON(w, h.logger, http.StatusOK, h.updater.Status(r.Context()))
}

func (h *updateHandlers) handleSaveUpdateConfig(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	if h.updater == nil {
		writeCodedError(w, h.logger, errcode.UpdaterUnavailable, "")
		return
	}
	var req protocol.UpdateConfigPatch
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	saved, err := h.updater.PatchConfig(r.Context(), req)
	if err != nil {
		h.writeUpdateError(w, reqID, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, saved)
}

func (h *updateHandlers) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	if h.updater == nil {
		writeCodedError(w, h.logger, errcode.UpdaterUnavailable, "")
		return
	}
	var req protocol.UpdateCheckRequest
	if err := decodeOptionalJSONBody(w, r, &req, maxJSONBytes); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	status, err := h.updater.Check(r.Context(), req.ManifestURL)
	if err != nil {
		h.writeUpdateError(w, reqID, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, status)
}

func (h *updateHandlers) handleStartUpdateDownload(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	if h.updater == nil {
		writeCodedError(w, h.logger, errcode.UpdaterUnavailable, "")
		return
	}
	if err := h.updater.StartDownload(); err != nil {
		h.writeUpdateError(w, reqID, err)
		return
	}
	writeJSON(w, h.logger, http.StatusAccepted, h.updater.Status(r.Context()))
}

func (h *updateHandlers) handleCancelUpdateDownload(w http.ResponseWriter, r *http.Request) {
	if h.updater == nil {
		writeCodedError(w, h.logger, errcode.UpdaterUnavailable, "")
		return
	}
	cancelled := h.updater.CancelDownload()
	writeJSON(w, h.logger, http.StatusOK, map[string]any{
		"cancelled": cancelled,
		"status":    h.updater.Status(r.Context()),
	})
}

func (h *updateHandlers) handleStageLocalUpdate(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	if h.updater == nil {
		writeCodedError(w, h.logger, errcode.UpdaterUnavailable, "")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, updater.MaxPatchArchiveBytes+(2<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, "请使用 multipart/form-data 上传 .zip 或 .mkupdate 更新包")
		return
	}

	uploadRoot := h.updater.TempUploadDir()
	if err := os.MkdirAll(uploadRoot, 0o755); err != nil {
		h.logger.Error("create update upload root failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.InvalidUpdateArchive, "创建上传临时目录失败")
		return
	}
	stageDir, err := os.MkdirTemp(uploadRoot, "upload-*")
	if err != nil {
		h.logger.Error("create update upload dir failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.InvalidUpdateArchive, "创建上传临时目录失败")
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
				writeCodedError(w, h.logger, errcode.UpdateArchiveTooLarge, "")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "解析更新包上传表单失败")
			return
		}
		if part.FormName() != "file" {
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			_ = part.Close()
			continue
		}
		if zipPath != "" {
			_ = part.Close()
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "单次请求仅允许上传一个更新包")
			return
		}
		ext := strings.ToLower(filepath.Ext(strings.TrimSpace(part.FileName())))
		if ext != ".zip" && ext != ".mkupdate" {
			_ = part.Close()
			writeCodedError(w, h.logger, errcode.InvalidUpdateArchive, "仅支持上传 .zip 或 .mkupdate 格式更新补丁包")
			return
		}
		dst := filepath.Join(stageDir, "patch.zip")
		out, createErr := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if createErr != nil {
			_ = part.Close()
			writeCodedError(w, h.logger, errcode.InvalidUpdateArchive, "创建临时补丁文件失败")
			return
		}
		_, copyErr := io.Copy(out, part)
		closeErr := out.Close()
		_ = part.Close()
		if copyErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(copyErr, &maxBytesErr) {
				writeCodedError(w, h.logger, errcode.UpdateArchiveTooLarge, "")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidUpdateArchive, "读取上传更新包失败")
			return
		}
		if closeErr != nil {
			writeCodedError(w, h.logger, errcode.InvalidUpdateArchive, "保存临时更新包失败")
			return
		}
		zipPath = dst
	}
	if zipPath == "" {
		writeCodedError(w, h.logger, errcode.MissingFile, "请选择要导入的 .zip 或 .mkupdate 更新包")
		return
	}

	opCtx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	status, err := h.updater.StageLocalPatch(opCtx, zipPath)
	if err != nil {
		h.writeUpdateError(w, reqID, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, status)
}

func (h *updateHandlers) handleApplyUpdate(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	if h.updater == nil {
		writeCodedError(w, h.logger, errcode.UpdaterUnavailable, "")
		return
	}
	var req protocol.UpdateApplyRequest
	if err := decodeOptionalJSONBody(w, r, &req, maxJSONBytes); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	status, err := h.updater.Apply(r.Context(), req)
	if err != nil {
		h.writeUpdateError(w, reqID, err)
		return
	}
	writeJSON(w, h.logger, http.StatusAccepted, status)
}

func (h *updateHandlers) writeUpdateError(w http.ResponseWriter, reqID string, err error) {
	h.logger.Warn("update operation rejected", "requestId", reqID, "error", redact.Text(err.Error()))
	switch {
	case errors.Is(err, updater.ErrInvalidConfig):
		writeCodedError(w, h.logger, errcode.InvalidUpdateConfig, safeUpdateErrorDetail(err, updater.ErrInvalidConfig, "更新源配置无效"))
	case errors.Is(err, updater.ErrInvalidManifest):
		writeCodedError(w, h.logger, errcode.InvalidUpdateManifest, safeUpdateErrorDetail(err, updater.ErrInvalidManifest, "远程更新清单格式或校验信息无效"))
	case errors.Is(err, updater.ErrInvalidSignature):
		writeCodedError(w, h.logger, errcode.UpdateSignatureInvalid, safeUpdateErrorDetail(err, updater.ErrInvalidSignature, "更新清单数字签名校验失败"))
	case errors.Is(err, updater.ErrChecksumMismatch):
		writeCodedError(w, h.logger, errcode.UpdateChecksumMismatch, safeUpdateErrorDetail(err, updater.ErrChecksumMismatch, "更新包 SHA-256 校验失败"))
	case errors.Is(err, updater.ErrInvalidArchive):
		writeCodedError(w, h.logger, errcode.InvalidUpdateArchive, safeUpdateErrorDetail(err, updater.ErrInvalidArchive, "更新补丁包格式或白名单路径校验未通过"))
	case errors.Is(err, updater.ErrArchiveTooLarge):
		writeCodedError(w, h.logger, errcode.UpdateArchiveTooLarge, safeUpdateErrorDetail(err, updater.ErrArchiveTooLarge, "更新补丁包体积超出上限"))
	case errors.Is(err, updater.ErrBusy):
		writeCodedError(w, h.logger, errcode.UpdateBusy, "")
	case errors.Is(err, updater.ErrNotStaged):
		writeCodedError(w, h.logger, errcode.UpdateNotStaged, safeUpdateErrorDetail(err, updater.ErrNotStaged, "尚未准备就绪的更新包"))
	case errors.Is(err, updater.ErrCheckFailed):
		writeCodedError(w, h.logger, errcode.UpdateCheckFailed, safeUpdateErrorDetail(err, updater.ErrCheckFailed, "检查新版本失败"))
	case errors.Is(err, updater.ErrDownloadFailed):
		writeCodedError(w, h.logger, errcode.UpdateDownloadFailed, safeUpdateErrorDetail(err, updater.ErrDownloadFailed, "下载更新包失败"))
	case errors.Is(err, updater.ErrApplyFailed):
		writeCodedError(w, h.logger, errcode.UpdateApplyFailed, safeUpdateErrorDetail(err, updater.ErrApplyFailed, "启动原地更新替换失败"))
	default:
		h.logger.Error("update operation failed", "requestId", reqID, "error", redact.Text(err.Error()))
		writeCodedError(w, h.logger, errcode.InternalError, "更新服务发生内部错误")
	}
}

func safeUpdateErrorDetail(err, sentinel error, fallback string) string {
	if err == nil {
		return fallback
	}
	prefix := sentinel.Error() + ": "
	raw := redact.Text(strings.TrimSpace(err.Error()))
	if !strings.HasPrefix(raw, prefix) {
		return fallback
	}
	detail := strings.TrimSpace(strings.TrimPrefix(raw, prefix))
	if detail == "" || containsWindowsPath(detail) {
		return fallback
	}
	return detail
}

func containsWindowsPath(s string) bool {
	if strings.Contains(s, ":\\") || strings.Contains(s, "\\\\") {
		return true
	}
	for i := 1; i+1 < len(s); i++ {
		if s[i] == ':' && s[i+1] == '/' {
			prev := s[i-1]
			isAlpha := (prev >= 'A' && prev <= 'Z') || (prev >= 'a' && prev <= 'z')
			prevIsWord := i >= 2 && ((s[i-2] >= 'a' && s[i-2] <= 'z') || (s[i-2] >= 'A' && s[i-2] <= 'Z') || (s[i-2] >= '0' && s[i-2] <= '9'))
			if isAlpha && !prevIsWord && (i+2 >= len(s) || s[i+2] != '/') {
				return true
			}
		}
	}
	return false
}
