package transport

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"muxiaokui-companion/internal/errcode"
	"muxiaokui-companion/internal/live2d"
	"muxiaokui-companion/internal/petassets"
	"muxiaokui-companion/internal/protocol"
)

type petHandlers struct {
	logger    *slog.Logger
	live2d    *live2d.Manager
	petAssets *petassets.Manager
	petSync   *PetSyncHub
}

func (h *petHandlers) resolveScopedPetAssets(w http.ResponseWriter, r *http.Request) (*petassets.Manager, string, bool) {
	if h.petAssets == nil {
		writeCodedError(w, h.logger, errcode.PetAssetUnavailable, "")
		return nil, "", false
	}
	modelID := strings.TrimSpace(r.URL.Query().Get("modelId"))
	if modelID == "" && h.live2d != nil {
		modelID = strings.TrimSpace(h.live2d.EffectiveActiveModelID(r.Context()))
	}
	scoped, err := h.petAssets.ForCharacter(modelID)
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return nil, "", false
	}
	eventModelID := scoped.CharacterID()
	if eventModelID == "" {
		eventModelID = modelID
	}
	return scoped, eventModelID, true
}

func (h *petHandlers) handleListPetItems(w http.ResponseWriter, r *http.Request) {
	if h.petAssets == nil {
		writeJSON(w, h.logger, http.StatusOK, protocol.PetItemListResponse{
			Categories: petassets.DefaultBuiltinItemCategories(),
			Items:      []protocol.PetItemView{},
		})
		return
	}
	scoped, _, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	resp, err := scoped.ListItems(r.Context())
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *petHandlers) handleGetPetItemFrame(w http.ResponseWriter, r *http.Request) {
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
	resolved, err := scoped.ResolveItemFrame(id, filename)
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	cacheControl := versionedCacheControl(vTag == resolved.VersionTag)
	serveStaticMediaFile(w, r, h.logger, resolved.Path, resolved.MimeType, cacheControl, errcode.PetAssetNotFound, "物品素材")
}

func (h *petHandlers) handleStudioCreatePetItem(w http.ResponseWriter, r *http.Request) {
	reqID := requestIDFromContext(r.Context())
	scoped, eventModelID, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, petassets.MaxItemTotalBytes+(2<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		writeCodedError(w, h.logger, errcode.InvalidMultipart, "请使用 multipart/form-data 上传物品图片素材")
		return
	}

	var (
		input      petassets.CreateItemInput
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
				writeCodedError(w, h.logger, errcode.PetAssetTooLarge, "物品总体积超出 64MB 限制")
				return
			}
			writeCodedError(w, h.logger, errcode.InvalidMultipart, "解析物品上传表单失败")
			return
		}

		formName := part.FormName()
		switch formName {
		case "files", "file", "frames":
			if len(input.Frames) >= petassets.MaxItemFrames {
				_ = part.Close()
				writeCodedError(w, h.logger, errcode.InvalidPetAsset, "单个物品最多支持 32 帧")
				return
			}
			origFilename := strings.TrimSpace(part.FileName())
			remaining := petassets.MaxItemTotalBytes - totalBytes
			limit := int64(petassets.MaxItemFrameBytes)
			if remaining < limit {
				limit = remaining
			}
			raw, readErr := readBoundedPart(part, limit)
			_ = part.Close()
			if readErr != nil {
				writeMultipartReadError(w, h.logger, readErr, "物品单帧超出 16MB 或总体积超出 64MB 限制")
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
			val, ok := h.readFormString(w, part, 512, "物品名称")
			if !ok {
				return
			}
			input.Name = val
		case "description":
			val, ok := h.readFormString(w, part, 2048, "物品简介")
			if !ok {
				return
			}
			input.Description = val
		case "category":
			val, ok := h.readFormString(w, part, 64, "category")
			if !ok {
				return
			}
			input.Category = val
		case "preferredZone":
			val, ok := h.readFormString(w, part, 64, "preferredZone")
			if !ok {
				return
			}
			input.PreferredZone = val
		case "equippable":
			val, ok := h.readFormString(w, part, 2048, "equippable")
			if !ok {
				return
			}
			if val != "" {
				var parsed protocol.PetItemEquippable
				if err := decodeStrictJSONString(val, &parsed); err != nil {
					writeCodedError(w, h.logger, errcode.InvalidPetParam, "equippable 字段 JSON 格式无效")
					return
				}
				input.Equippable = &parsed
			}
		case "enabled":
			val, ok := h.readFormString(w, part, 32, "enabled")
			if !ok {
				return
			}
			if val != "" {
				b, parseErr := strconv.ParseBool(val)
				if parseErr != nil {
					writeCodedError(w, h.logger, errcode.InvalidPetParam, "enabled 必须为布尔值")
					return
				}
				input.Enabled = &b
			}
		case "draggable":
			val, ok := h.readFormString(w, part, 32, "draggable")
			if !ok {
				return
			}
			if val != "" {
				b, parseErr := strconv.ParseBool(val)
				if parseErr != nil {
					writeCodedError(w, h.logger, errcode.InvalidPetParam, "draggable 必须为布尔值")
					return
				}
				input.Draggable = &b
			}
		case "inventoryOrder":
			val, ok := h.readFormString(w, part, 32, "inventoryOrder")
			if !ok {
				return
			}
			if val != "" {
				n, parseErr := strconv.Atoi(val)
				if parseErr != nil {
					writeCodedError(w, h.logger, errcode.InvalidPetParam, "inventoryOrder 必须为整数")
					return
				}
				input.InventoryOrder = &n
			}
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
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 4096))
			_ = part.Close()
		}
	}

	if len(input.Frames) == 0 {
		writeCodedError(w, h.logger, errcode.MissingFile, "请至少上传 1 帧 PNG / WebP / GIF 物品图片")
		return
	}

	view, err := scoped.CreateItem(r.Context(), input)
	if err != nil {
		h.writePetAssetError(w, reqID, err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", eventModelID, nil)
	writeJSON(w, h.logger, http.StatusCreated, view)
}

func (h *petHandlers) handleStudioUpdatePetItem(w http.ResponseWriter, r *http.Request) {
	scoped, eventModelID, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	var req protocol.UpdatePetItemRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	view, err := scoped.UpdateItem(r.Context(), id, req)
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", eventModelID, nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *petHandlers) handleStudioReplacePetItemFrames(w http.ResponseWriter, r *http.Request) {
	scoped, eventModelID, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	frames, ok := h.readFramesOnlyMultipart(w, r, petassets.MaxItemFrames, petassets.MaxItemFrameBytes, petassets.MaxItemTotalBytes, "物品")
	if !ok {
		return
	}
	view, err := scoped.ReplaceItemFrames(r.Context(), id, frames)
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", eventModelID, nil)
	writeJSON(w, h.logger, http.StatusOK, view)
}

func (h *petHandlers) handleStudioDeletePetItem(w http.ResponseWriter, r *http.Request) {
	scoped, eventModelID, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	resp, err := scoped.DeleteItem(r.Context(), id)
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", eventModelID, nil)
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *petHandlers) handleListPetRules(w http.ResponseWriter, r *http.Request) {
	if h.petAssets == nil {
		writeJSON(w, h.logger, http.StatusOK, protocol.PetRuleListResponse{
			StateVars: []protocol.PetStateVarSpec{},
			Rules:     []protocol.PetInteractionRule{},
		})
		return
	}
	scoped, _, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	resp, err := scoped.ListRules(r.Context())
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *petHandlers) handleStudioUpdatePetRules(w http.ResponseWriter, r *http.Request) {
	if h.petAssets == nil {
		writeCodedError(w, h.logger, errcode.PetRulesStoreUnavailable, "")
		return
	}
	scoped, eventModelID, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	var req protocol.UpdatePetRulesRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	resp, err := scoped.SaveRules(r.Context(), req)
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", eventModelID, nil)
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *petHandlers) handleStudioResetPetRules(w http.ResponseWriter, r *http.Request) {
	if h.petAssets == nil {
		writeCodedError(w, h.logger, errcode.PetRulesStoreUnavailable, "")
		return
	}
	scoped, eventModelID, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	resp, err := scoped.ResetRules(r.Context())
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", eventModelID, nil)
	writeJSON(w, h.logger, http.StatusOK, resp)
}

func (h *petHandlers) handleStudioUpdatePetItemCategories(w http.ResponseWriter, r *http.Request) {
	scoped, eventModelID, ok := h.resolveScopedPetAssets(w, r)
	if !ok {
		return
	}
	var req protocol.UpdatePetItemCategoriesRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeDecodeError(w, h.logger, err)
		return
	}
	resp, err := scoped.SaveItemCategories(r.Context(), req)
	if err != nil {
		h.writePetAssetError(w, requestIDFromContext(r.Context()), err)
		return
	}
	publishPetSyncEvent(h.petSync, "pet_assets_updated", eventModelID, nil)
	writeJSON(w, h.logger, http.StatusOK, resp)
}
