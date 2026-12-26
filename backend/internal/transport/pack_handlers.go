package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/pack"
	"muxiaokui-companion/internal/protocol"
)

type packHandlers struct {
	logger  *slog.Logger
	packs   *pack.Loader
	petSync *PetSyncHub
}

func (h *packHandlers) handleGetActivePack(w http.ResponseWriter, r *http.Request) {
	if h.packs == nil {
		writeCodedError(w, h.logger, errcode.PackNotFound, "角色包服务未初始化")
		return
	}
	view, err := h.packs.GetActivePackView(r.Context())
	if err != nil {
		writePackError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *packHandlers) handleActivePackBackdropMedia(w http.ResponseWriter, r *http.Request) {
	if h.packs == nil {
		writeCodedError(w, h.logger, errcode.PackMediaNotFound, "当前角色包未配置场景背景")
		return
	}
	ref, err := h.packs.ResolveActiveBackdrop(r.Context())
	if err != nil {
		writeCodedError(w, h.logger, errcode.PackMediaNotFound, "当前角色包未配置场景背景")
		return
	}
	h.servePackMediaFile(w, r, ref.Path, ref.MimeType, "场景背景")
}

func (h *packHandlers) handleStudioListPacks(w http.ResponseWriter, r *http.Request) {
	resp, err := h.packs.ListPacks(r.Context())
	if err != nil {
		writePackError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *packHandlers) handleStudioCreatePack(w http.ResponseWriter, r *http.Request) {
	var req protocol.CreatePackRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	view, err := h.packs.CreatePack(r.Context(), req)
	if err != nil {
		writePackError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusCreated, view)
}

func (h *packHandlers) handleStudioUpdatePack(w http.ResponseWriter, r *http.Request) {
	id, req := r.PathValue("id"), protocol.UpdatePackRequest{}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	view, err := h.packs.UpdatePack(r.Context(), id, req)
	if err != nil {
		writePackError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *packHandlers) handleStudioSetActivePack(w http.ResponseWriter, r *http.Request) {
	var req protocol.SetActivePackRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	view, err := h.packs.SetActivePack(r.Context(), req.PackID)
	if err != nil {
		writePackError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *packHandlers) handleStudioDeletePack(w http.ResponseWriter, r *http.Request) {
	resp, err := h.packs.DeletePack(r.Context(), r.PathValue("id"))
	if err != nil {
		writePackError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", "", nil)
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *packHandlers) handleStudioGetPackMedia(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	slot := r.PathValue("slot")
	ref, err := h.packs.ResolvePackMedia(id, slot)
	if err != nil {
		writePackError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	h.servePackMediaFile(w, r, ref.Path, ref.MimeType, "角色包素材")
}

func (h *packHandlers) handleStudioUploadPackMedia(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	id := r.PathValue("id")
	slot := r.PathValue("slot")

	if err := h.packs.ValidateWritablePackID(id); err != nil {
		writePackError(w, h.logger, reqID, err)
		return
	}

	var maxBody int64 = pack.MaxBackdropVideoBytes + (2 << 20)
	timeout := 210 * time.Second
	switch slot {
	case "refAudio":
		maxBody = pack.MaxUploadAudioBytes + (2 << 20)
		timeout = 90 * time.Second
	case "backdrop":
		// Keep default video/image limit and timeout.
	default:
		writeCodedError(w, h.logger, errcode.InvalidSlot, "不支持的素材槽位（仅支持 backdrop / refAudio）")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	mr, err := r.MultipartReader()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, "请使用 multipart/form-data 上传素材文件")
		return
	}

	stageDir, err := h.packs.CreateStagingDir("http-upload-")
	if err != nil {
		h.logger.Error("create upload staging dir failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.PackUploadFailed, "准备上传暂存目录失败")
		return
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	var (
		filePath     string
		origFilename string
		refText      string
	)

	for {
		part, nextErr := mr.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(nextErr, &maxBytesErr) {
				writeCodedError(w, h.logger, errcode.MediaTooLarge, "")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "解析上传表单失败")
			return
		}

		formName := part.FormName()
		switch formName {
		case "file":
			if filePath != "" {
				_ = part.Close()
				writeCodedError(w, h.logger, errcode.InvalidMultipart, "单次请求仅允许上传一个文件")
				return
			}
			origFilename = strings.TrimSpace(part.FileName())
			dst := filepath.Join(stageDir, "upload.bin")
			out, createErr := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if createErr != nil {
				_ = part.Close()
				h.logger.Error("create staged upload file failed", "requestId", reqID, "error", createErr)
				writeCodedError(w, h.logger, errcode.PackUploadFailed, "创建上传临时文件失败")
				return
			}
			_, copyErr := io.Copy(out, part)
			closeErr := out.Close()
			_ = part.Close()
			if copyErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(copyErr, &maxBytesErr) {
					writeCodedError(w, h.logger, errcode.MediaTooLarge, "")
					return
				}
				writeCodedErrorWithStatus(w, h.logger, http.StatusBadRequest, errcode.PackUploadFailed, "读取上传文件流失败")
				return
			}
			if closeErr != nil {
				writeCodedError(w, h.logger, errcode.PackUploadFailed, "保存上传临时文件失败")
				return
			}
			filePath = dst
		case "refText":
			raw, readErr := io.ReadAll(io.LimitReader(part, 8192))
			_ = part.Close()
			if readErr != nil {
				writeCodedError(w, h.logger, errcode.InvalidMultipart, "读取参考文案字段失败")
				return
			}
			refText = strings.TrimSpace(string(raw))
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			_ = part.Close()
		}
	}

	if filePath == "" || origFilename == "" {
		writeCodedError(w, h.logger, errcode.MissingFile, "请选择要上传的素材文件")
		return
	}

	opCtx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	view, err := h.packs.UploadMedia(opCtx, id, slot, origFilename, refText, filePath)
	if err != nil {
		writePackError(w, h.logger, reqID, err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *packHandlers) handleStudioDeletePackMedia(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	slot := r.PathValue("slot")
	view, err := h.packs.DeleteMedia(r.Context(), id, slot)
	if err != nil {
		writePackError(w, h.logger, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *packHandlers) handleStudioExportPack(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	id := strings.TrimSpace(r.PathValue("id"))
	if err := h.packs.ValidatePackID(id); err != nil {
		writePackError(w, h.logger, reqID, err)
		return
	}

	stageDir, err := h.packs.CreateStagingDir("http-export-")
	if err != nil {
		h.logger.Error("create export staging dir failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.PackExportFailed, "准备导出暂存目录失败")
		return
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	zipPath := filepath.Join(stageDir, "export.zip")
	out, err := os.OpenFile(zipPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		h.logger.Error("create export zip failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.PackExportFailed, "创建导出压缩包失败")
		return
	}
	exportErr := h.packs.ExportPackZip(r.Context(), id, out)
	closeErr := out.Close()
	if exportErr != nil {
		writePackError(w, h.logger, reqID, exportErr)
		return
	}
	if closeErr != nil {
		h.logger.Error("close export zip failed", "requestId", reqID, "error", closeErr)
		writeCodedError(w, h.logger, errcode.PackExportFailed, "")
		return
	}

	in, err := os.Open(zipPath)
	if err != nil {
		h.logger.Error("reopen export zip failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.PackExportFailed, "读取导出压缩包失败")
		return
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		writeCodedError(w, h.logger, errcode.PackExportFailed, "读取导出文件信息失败")
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, id))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, id+".zip", info.ModTime(), in)
}

func (h *packHandlers) handleStudioImportPack(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	requestedID := strings.TrimSpace(r.URL.Query().Get("id"))
	if requestedID != "" {
		if err := h.packs.ValidateWritablePackID(requestedID); err != nil {
			writePackError(w, h.logger, reqID, err)
			return
		}
	}

	r.Body = http.MaxBytesReader(w, r.Body, pack.MaxImportZipBytes+(2<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, "请使用 multipart/form-data 上传 .zip 角色包")
		return
	}

	stageDir, err := h.packs.CreateStagingDir("http-import-")
	if err != nil {
		h.logger.Error("create import staging dir failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.PackImportFailed, "准备导入暂存目录失败")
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
				writeCodedError(w, h.logger, errcode.MediaTooLarge, "导入压缩包体积超出 256MB 限制")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "解析导入表单失败")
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
				writeCodedError(w, h.logger, errcode.UnsafeArchive, "仅支持导入 .zip 格式角色包")
				return
			}
			dst := filepath.Join(stageDir, "import.zip")
			out, createErr := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if createErr != nil {
				_ = part.Close()
				writeCodedError(w, h.logger, errcode.PackImportFailed, "创建导入临时文件失败")
				return
			}
			_, copyErr := io.Copy(out, part)
			closeErr := out.Close()
			_ = part.Close()
			if copyErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(copyErr, &maxBytesErr) {
					writeCodedError(w, h.logger, errcode.MediaTooLarge, "导入压缩包体积超出 256MB 限制")
					return
				}
				writeCodedErrorWithStatus(w, h.logger, http.StatusBadRequest, errcode.PackImportFailed, "读取导入压缩包失败")
				return
			}
			if closeErr != nil {
				writeCodedError(w, h.logger, errcode.PackImportFailed, "保存导入临时文件失败")
				return
			}
			zipPath = dst
		case "id":
			raw, readErr := io.ReadAll(io.LimitReader(part, 128))
			_ = part.Close()
			if readErr != nil {
				writeCodedError(w, h.logger, errcode.InvalidMultipart, "读取目标 ID 字段失败")
				return
			}
			if v := strings.TrimSpace(string(raw)); v != "" {
				requestedID = v
			}
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			_ = part.Close()
		}
	}

	if zipPath == "" {
		writeCodedError(w, h.logger, errcode.MissingFile, "请选择要导入的 .zip 角色包")
		return
	}

	opCtx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	view, err := h.packs.ImportPackZip(opCtx, zipPath, requestedID)
	if err != nil {
		writePackError(w, h.logger, reqID, err)
		return
	}
	writeJSON(w, h.logger, http.StatusCreated, view)
}

func (h *packHandlers) servePackMediaFile(w http.ResponseWriter, r *http.Request, filePath, mimeType, label string) {
	serveStaticMediaFile(w, r, h.logger, filePath, mimeType, "", errcode.PackMediaNotFound, label)
}

func publicPackErrorDetail(err, sentinel error, fallback string) string {
	raw := strings.TrimSpace(err.Error())
	prefix := sentinel.Error() + ":"
	if strings.HasPrefix(raw, prefix) {
		detail := strings.TrimSpace(strings.TrimPrefix(raw, prefix))
		if detail != "" {
			return detail
		}
	}
	return fallback
}

func writePackError(w http.ResponseWriter, logger *slog.Logger, reqID string, err error) {
	switch {
	case errors.Is(err, pack.ErrInvalidPackID):
		writeCodedError(w, logger, errcode.InvalidPackID, publicPackErrorDetail(err, pack.ErrInvalidPackID, "角色包标识无效"))
	case errors.Is(err, pack.ErrInvalidSlot):
		writeCodedError(w, logger, errcode.InvalidSlot, publicPackErrorDetail(err, pack.ErrInvalidSlot, "不支持的素材槽位"))
	case errors.Is(err, pack.ErrInvalidMedia):
		writeCodedError(w, logger, errcode.InvalidMedia, publicPackErrorDetail(err, pack.ErrInvalidMedia, "素材文件格式或内容无效"))
	case errors.Is(err, pack.ErrUnsafeArchive):
		writeCodedError(w, logger, errcode.UnsafeArchive, publicPackErrorDetail(err, pack.ErrUnsafeArchive, "压缩包校验未通过或包含不安全路径"))
	case errors.Is(err, pack.ErrPackNotFound),
		errors.Is(err, pack.ErrManifestMissing),
		errors.Is(err, pack.ErrBackdropMissing),
		errors.Is(err, pack.ErrRefAudioMissing):
		writeCodedError(w, logger, errcode.PackNotFound, "")
	case errors.Is(err, pack.ErrPackAlreadyExists):
		writeCodedError(w, logger, errcode.PackAlreadyExists, publicPackErrorDetail(err, pack.ErrPackAlreadyExists, "目标角色包已存在"))
	case errors.Is(err, pack.ErrPackBusy):
		writeCodedError(w, logger, errcode.PackBusy, publicPackErrorDetail(err, pack.ErrPackBusy, "角色包文件正被占用，请稍后重试"))
	case errors.Is(err, pack.ErrMediaTooLarge):
		writeCodedError(w, logger, errcode.MediaTooLarge, publicPackErrorDetail(err, pack.ErrMediaTooLarge, "文件体积超出上限"))
	case errors.Is(err, pack.ErrFFmpegUnavailable):
		writeCodedError(w, logger, errcode.FFmpegUnavailable, publicPackErrorDetail(err, pack.ErrFFmpegUnavailable, "便携 FFmpeg 运行时未就绪"))
	case errors.Is(err, context.DeadlineExceeded):
		writeCodedError(w, logger, errcode.PackTimeout, "")
	default:
		logger.Error("pack operation failed", "requestId", reqID, "error", err)
		writeCodedError(w, logger, errcode.PackOperationFailed, "")
	}
}
