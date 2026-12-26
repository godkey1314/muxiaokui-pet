package transport

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/petassets"
)

func (h *petHandlers) readFramesOnlyMultipart(w http.ResponseWriter, r *http.Request, maxFrames int, maxFrameBytes, maxTotalBytes int64, label string) ([]petassets.UploadedFrame, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxTotalBytes+(2<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, "请使用 multipart/form-data 上传"+label+"图片帧")
		return nil, false
	}
	var (
		frames     []petassets.UploadedFrame
		totalBytes int64
	)
	for {
		part, nextErr := mr.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(nextErr, &maxBytesErr) {
				writeCodedError(w, h.logger, errcode.PetAssetTooLarge, label+"总体积超出 64MB 限制")
				return nil, false
			}
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "解析"+label+"换图表单失败")
			return nil, false
		}
		switch part.FormName() {
		case "files", "file", "frames":
			if len(frames) >= maxFrames {
				_ = part.Close()
				writeCodedError(w, h.logger, errcode.InvalidPetAsset, label+"最多支持 32 帧")
				return nil, false
			}
			origFilename := strings.TrimSpace(part.FileName())
			remaining := maxTotalBytes - totalBytes
			limit := maxFrameBytes
			if remaining < limit {
				limit = remaining
			}
			raw, readErr := readBoundedPart(part, limit)
			_ = part.Close()
			if readErr != nil {
				writeMultipartReadError(w, h.logger, readErr, label+"单帧超出 16MB 或总体积超出 64MB 限制")
				return nil, false
			}
			totalBytes += int64(len(raw))
			frames = append(frames, petassets.UploadedFrame{
				OrigFilename: origFilename,
				Data:         raw,
			})
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			_ = part.Close()
		}
	}
	if len(frames) == 0 {
		writeCodedError(w, h.logger, errcode.MissingFile, "请至少上传 1 帧 PNG / WebP / GIF 图片")
		return nil, false
	}
	return frames, true
}

func (h *petHandlers) readFormString(w http.ResponseWriter, part io.ReadCloser, maxLen int64, label string) (string, bool) {
	raw, err := io.ReadAll(io.LimitReader(part, maxLen+1))
	_ = part.Close()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, "读取"+label+"字段失败")
		return "", false
	}
	if int64(len(raw)) > maxLen {
		writeCodedError(w, h.logger, errcode.InvalidPetParam, label+"字段长度超出上限")
		return "", false
	}
	return strings.TrimSpace(string(raw)), true
}

func writeMultipartReadError(w http.ResponseWriter, logger *slog.Logger, err error, tooLargeMsg string) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) || errors.Is(err, errPartTooLarge) {
		writeCodedError(w, logger, errcode.MediaTooLarge, tooLargeMsg)
		return
	}
	writeCodedError(w, logger, errcode.InvalidMultipart, "读取上传文件流失败")
}

func (h *petHandlers) writePetAssetError(w http.ResponseWriter, reqID string, err error) {
	switch {
	case errors.Is(err, petassets.ErrInvalidAssetID):
		writeCodedError(w, h.logger, errcode.InvalidPetAssetID, publicPackErrorDetail(err, petassets.ErrInvalidAssetID, "桌宠素材标识无效"))
	case errors.Is(err, petassets.ErrInvalidAsset):
		writeCodedError(w, h.logger, errcode.InvalidPetAsset, publicPackErrorDetail(err, petassets.ErrInvalidAsset, "桌宠素材文件格式或内容无效"))
	case errors.Is(err, petassets.ErrInvalidParam):
		writeCodedError(w, h.logger, errcode.InvalidPetParam, publicPackErrorDetail(err, petassets.ErrInvalidParam, "桌宠素材参数超出允许范围"))
	case errors.Is(err, petassets.ErrInvalidFilePath):
		writeCodedError(w, h.logger, errcode.InvalidFilePath, publicPackErrorDetail(err, petassets.ErrInvalidFilePath, "桌宠素材路径无效"))
	case errors.Is(err, petassets.ErrBuiltinReadOnly):
		writeCodedError(w, h.logger, errcode.BuiltinPetAssetReadOnly, publicPackErrorDetail(err, petassets.ErrBuiltinReadOnly, "内置素材受保护只读"))
	case errors.Is(err, petassets.ErrAssetNotFound):
		writeCodedError(w, h.logger, errcode.PetAssetNotFound, publicPackErrorDetail(err, petassets.ErrAssetNotFound, "桌宠素材不存在"))
	case errors.Is(err, petassets.ErrAssetAlreadyExists):
		writeCodedError(w, h.logger, errcode.PetAssetAlreadyExists, publicPackErrorDetail(err, petassets.ErrAssetAlreadyExists, "桌宠素材标识已存在"))
	case errors.Is(err, petassets.ErrAssetBusy):
		writeCodedError(w, h.logger, errcode.PetAssetBusy, publicPackErrorDetail(err, petassets.ErrAssetBusy, "桌宠素材正被占用，请稍后重试"))
	case errors.Is(err, petassets.ErrAssetTooLarge):
		writeCodedError(w, h.logger, errcode.PetAssetTooLarge, publicPackErrorDetail(err, petassets.ErrAssetTooLarge, "素材文件体积超出上限"))
	case errors.Is(err, petassets.ErrInvalidRule):
		writeCodedError(w, h.logger, errcode.InvalidPetRule, publicPackErrorDetail(err, petassets.ErrInvalidRule, "桌宠交互规则配置无效"))
	case errors.Is(err, petassets.ErrRulesStoreUnavailable):
		writeCodedError(w, h.logger, errcode.PetRulesStoreUnavailable, "")
	default:
		h.logger.Error("pet assets operation failed", "requestId", reqID, "error", err)
		writeCodedError(w, h.logger, errcode.PetAssetOperationFailed, "")
	}
}

var errPartTooLarge = errors.New("multipart part exceeds size limit")

func readBoundedPart(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		return nil, errPartTooLarge
	}
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errPartTooLarge
	}
	return raw, nil
}

func decodeStrictJSONString(raw string, dst any) error {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing json content")
	}
	return nil
}

func isSafeVersionTag(vTag string) bool {
	trimmed := strings.TrimSpace(vTag)
	if len(trimmed) < 1 || len(trimmed) > 64 {
		return false
	}
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return trimmed != "." && trimmed != ".."
}

func versionedCacheControl(immutable bool) string {
	if immutable {
		return "public, max-age=31536000, immutable"
	}
	return "public, max-age=0, must-revalidate"
}
