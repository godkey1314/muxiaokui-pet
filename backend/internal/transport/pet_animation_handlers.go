package transport

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/petassets"
	"muxiaokui-companion/internal/protocol"
)

func (h *petHandlers) handleListPetAnimations(w http.ResponseWriter, r *http.Request) {
	if h.petAssets == nil {
		writeJSON(w, h.logger, http.StatusOK, protocol.PetAnimationListResponse{Items: []protocol.PetAnimationView{}})
		return
	}
	scoped, _, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	resp, err := scoped.ListAnimations(r.Context())
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *petHandlers) handleGetPetAnimationFrame(w http.ResponseWriter, r *http.Request) {
	if h.petAssets == nil {
		writeCodedError(w, h.logger, errcode.PetAssetNotFound, "桌宠素材库未初始化")
		return
	}
	scoped, _, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	vTag := r.PathValue("vTag")
	filename := r.PathValue("filename")
	if !isSafeVersionTag(vTag) {
		writeCodedError(w, h.logger, errcode.InvalidFilePath, "非法的资源版本标识")
		return
	}
	resolved, err := scoped.ResolveAnimationFrame(id, filename)
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	cacheControl := versionedCacheControl(vTag == resolved.VersionTag)
	serveStaticMediaFile(w, r, h.logger, resolved.Path, resolved.MimeType, cacheControl, errcode.PetAssetNotFound, "扩展动画帧")
}

func (h *petHandlers) handleStudioCreatePetAnimation(w http.ResponseWriter, r *http.Request) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if strings.EqualFold(mediaType, "application/json") {
		h.handleStudioCreateLive2DPerformance(w, r)
		return
	}

	reqID := requestIDFromContext(r.Context())
	scoped, eventModelID, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, petassets.MaxAnimationTotalBytes+(2<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, "请使用 multipart/form-data 上传扩展动画素材或 application/json 创建 Live2D 演出")
		return
	}

	var (
		input      petassets.CreateAnimationInput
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
				writeCodedError(w, h.logger, errcode.PetAssetTooLarge, "扩展动画总体积超出 64MB 限制")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "解析扩展动画上传表单失败")
			return
		}

		formName := part.FormName()
		switch formName {
		case "files", "file", "frames":
			if len(input.Frames) >= petassets.MaxAnimationFrames {
				_ = part.Close()
				writeCodedError(w, h.logger, errcode.InvalidPetAsset, "单组动画最多支持 32 帧")
				return
			}
			origFilename := strings.TrimSpace(part.FileName())
			remaining := petassets.MaxAnimationTotalBytes - totalBytes
			limit := int64(petassets.MaxAnimationFrameBytes)
			if remaining < limit {
				limit = remaining
			}
			raw, readErr := readBoundedPart(part, limit)
			_ = part.Close()
			if readErr != nil {
				writeMultipartReadError(w, h.logger, readErr, "扩展动画单帧超出 16MB 或总体积超出 64MB 限制")
				return
			}
			totalBytes += int64(len(raw))
			input.Frames = append(input.Frames, petassets.UploadedFrame{
				OrigFilename: origFilename,
				Data:         raw,
			})
		case "id":
			val, ok := h.readFormString(w, part, 128, "素材标识")
			if !ok {
				return
			}
			input.ID = val
		case "name":
			val, ok := h.readFormString(w, part, 512, "素材名称")
			if !ok {
				return
			}
			input.Name = val
		case "description":
			val, ok := h.readFormString(w, part, 2048, "素材简介")
			if !ok {
				return
			}
			input.Description = val
		case "kind":
			val, ok := h.readFormString(w, part, 64, "kind")
			if !ok {
				return
			}
			input.Kind = val
		case "fps":
			val, ok := h.readFormString(w, part, 64, "fps")
			if !ok {
				return
			}
			if val != "" {
				f, parseErr := strconv.ParseFloat(val, 64)
				if parseErr != nil {
					writeCodedError(w, h.logger, errcode.InvalidPetParam, "fps 必须为有效数字")
					return
				}
				input.FPS = &f
			}
		case "loop":
			val, ok := h.readFormString(w, part, 32, "loop")
			if !ok {
				return
			}
			if val != "" {
				b, parseErr := strconv.ParseBool(val)
				if parseErr != nil {
					writeCodedError(w, h.logger, errcode.InvalidPetParam, "loop 必须为布尔值")
					return
				}
				input.Loop = &b
			}
		case "fadeMs":
			val, ok := h.readFormString(w, part, 32, "fadeMs")
			if !ok {
				return
			}
			if val != "" {
				n, parseErr := strconv.Atoi(val)
				if parseErr != nil {
					writeCodedError(w, h.logger, errcode.InvalidPetParam, "fadeMs 必须为整数")
					return
				}
				input.FadeMS = &n
			}
		case "placement":
			val, ok := h.readFormString(w, part, 2048, "placement")
			if !ok {
				return
			}
			if val != "" {
				var parsed protocol.PetAnimationPlacement
				if err := decodeStrictJSONString(val, &parsed); err != nil {
					writeCodedError(w, h.logger, errcode.InvalidPetParam, "placement 字段 JSON 格式无效")
					return
				}
				input.Placement = &parsed
			}
		case "stageEffect":
			val, ok := h.readFormString(w, part, 64, "stageEffect")
			if !ok {
				return
			}
			input.StageEffect = val
		case "propOverlayIds":
			val, ok := h.readFormString(w, part, 2048, "propOverlayIds")
			if !ok {
				return
			}
			if val != "" {
				var parsed []string
				if err := decodeStrictJSONString(val, &parsed); err != nil {
					writeCodedError(w, h.logger, errcode.InvalidPetParam, "propOverlayIds 字段 JSON 格式无效")
					return
				}
				input.PropOverlayIDs = parsed
			}
		case "mirrorOnMove":
			val, ok := h.readFormString(w, part, 32, "mirrorOnMove")
			if !ok {
				return
			}
			if val != "" {
				b, parseErr := strconv.ParseBool(val)
				if parseErr != nil {
					writeCodedError(w, h.logger, errcode.InvalidPetParam, "mirrorOnMove 必须为布尔值")
					return
				}
				input.MirrorOnMove = &b
			}
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			_ = part.Close()
		}
	}

	if len(input.Frames) == 0 {
		writeCodedError(w, h.logger, errcode.MissingFile, "请至少上传 1 帧 PNG / WebP / GIF 素材文件")
		return
	}

	view, err := scoped.CreateAnimation(r.Context(), input)
	if err != nil {
		h.writePetAssetError(w, reqID, err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", eventModelID, nil)
	writeJSON(w, h.logger, http.StatusCreated, view)
}

func (h *petHandlers) handleStudioCreateLive2DPerformance(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	scoped, eventModelID, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	var req protocol.CreateLive2DPerformanceRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	if strings.TrimSpace(req.Kind) != petassets.AnimationKindLive2DPerformance {
		writeCodedError(w, h.logger, errcode.InvalidPetParam, "JSON 创建接口仅支持 kind = live2d_performance")
		return
	}
	view, err := scoped.CreateAnimation(r.Context(), petassets.CreateAnimationInput{
		ID:             req.ID,
		Name:           req.Name,
		Description:    req.Description,
		Kind:           petassets.AnimationKindLive2DPerformance,
		Live2D:         req.Live2D,
		StageEffect:    req.StageEffect,
		PropOverlayIDs: req.PropOverlayIDs,
	})
	if err != nil {
		h.writePetAssetError(w, reqID, err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", eventModelID, nil)
	writeJSON(w, h.logger, http.StatusCreated, view)
}

func (h *petHandlers) handleStudioUpdatePetAnimation(w http.ResponseWriter, r *http.Request) {
	scoped, eventModelID, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	var req protocol.UpdatePetAnimationRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	view, err := scoped.UpdateAnimation(r.Context(), id, req)
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", eventModelID, nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *petHandlers) handleStudioReplacePetAnimationFrames(w http.ResponseWriter, r *http.Request) {
	scoped, eventModelID, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	frames, ok := h.readFramesOnlyMultipart(w, r, petassets.MaxAnimationFrames, petassets.MaxAnimationFrameBytes, petassets.MaxAnimationTotalBytes, "扩展动画")
	if !ok {
		return
	}
	view, err := scoped.ReplaceAnimationFrames(r.Context(), id, frames)
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", eventModelID, nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *petHandlers) handleStudioDeletePetAnimation(w http.ResponseWriter, r *http.Request) {
	scoped, eventModelID, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	resp, err := scoped.DeleteAnimation(r.Context(), id)
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", eventModelID, nil)
	writeJSON(w, h.logger, http.StatusOK, resp)
}
