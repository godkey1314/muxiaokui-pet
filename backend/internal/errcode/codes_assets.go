package errcode

import "net/http"

const (
	// Live2D model library codes.
	BuiltinLive2DReadOnly  Code = "BUILTIN_LIVE2D_READONLY"
	InvalidArchive         Code = "INVALID_ARCHIVE"
	InvalidDisplayParam    Code = "INVALID_DISPLAY_PARAM"
	InvalidLive2DID        Code = "INVALID_LIVE2D_ID"
	Live2DAlreadyExists    Code = "LIVE2D_ALREADY_EXISTS"
	Live2DBusy             Code = "LIVE2D_BUSY"
	Live2DFileNotFound     Code = "LIVE2D_FILE_NOT_FOUND"
	Live2DImportFailed     Code = "LIVE2D_IMPORT_FAILED"
	Live2DNotFound         Code = "LIVE2D_NOT_FOUND"
	Live2DOperationFailed  Code = "LIVE2D_OPERATION_FAILED"
	Live2DStoreUnavailable Code = "LIVE2D_STORE_UNAVAILABLE"
	Live2DTimeout          Code = "LIVE2D_TIMEOUT"
	Live2DTooLarge         Code = "LIVE2D_TOO_LARGE"

	// Character pack & voice pack codes.
	FFmpegUnavailable        Code = "FFMPEG_UNAVAILABLE"
	InvalidMedia             Code = "INVALID_MEDIA"
	InvalidPackID            Code = "INVALID_PACK_ID"
	InvalidVoicePack         Code = "INVALID_VOICE_PACK"
	MediaTooLarge            Code = "MEDIA_TOO_LARGE"
	PacksUnavailable         Code = "PACKS_UNAVAILABLE"
	PackAlreadyExists        Code = "PACK_ALREADY_EXISTS"
	PackBusy                 Code = "PACK_BUSY"
	PackExportFailed         Code = "PACK_EXPORT_FAILED"
	PackImportFailed         Code = "PACK_IMPORT_FAILED"
	PackMediaNotFound        Code = "PACK_MEDIA_NOT_FOUND"
	PackNotFound             Code = "PACK_NOT_FOUND"
	PackOperationFailed      Code = "PACK_OPERATION_FAILED"
	PackTimeout              Code = "PACK_TIMEOUT"
	PackUploadFailed         Code = "PACK_UPLOAD_FAILED"
	UnsafeArchive            Code = "UNSAFE_ARCHIVE"
	VoiceAudioNotFound       Code = "VOICE_AUDIO_NOT_FOUND"
	VoiceLineNotFound        Code = "VOICE_LINE_NOT_FOUND"
	VoicePackOperationFailed Code = "VOICE_PACK_OPERATION_FAILED"
	VoicePackSynthBusy       Code = "VOICE_PACK_SYNTH_BUSY"
	VoiceSlotNotFound        Code = "VOICE_SLOT_NOT_FOUND"

	// Pet assets & interaction rules codes.
	BuiltinPetAssetReadOnly  Code = "BUILTIN_PET_ASSET_READONLY"
	InvalidPetAsset          Code = "INVALID_PET_ASSET"
	InvalidPetAssetID        Code = "INVALID_PET_ASSET_ID"
	InvalidPetParam          Code = "INVALID_PET_PARAM"
	InvalidPetRule           Code = "INVALID_PET_RULE"
	PetAssetAlreadyExists    Code = "PET_ASSET_ALREADY_EXISTS"
	PetAssetBusy             Code = "PET_ASSET_BUSY"
	PetAssetNotFound         Code = "PET_ASSET_NOT_FOUND"
	PetAssetOperationFailed  Code = "PET_ASSET_OPERATION_FAILED"
	PetAssetTooLarge         Code = "PET_ASSET_TOO_LARGE"
	PetAssetUnavailable      Code = "PET_ASSET_UNAVAILABLE"
	PetRulesStoreUnavailable Code = "PET_RULES_STORE_UNAVAILABLE"

	// Minigame codes.
	BuiltinMinigameReadOnly  Code = "BUILTIN_MINIGAME_READONLY"
	InvalidMinigameArchive   Code = "INVALID_MINIGAME_ARCHIVE"
	InvalidMinigameID        Code = "INVALID_MINIGAME_ID"
	InvalidMinigameManifest  Code = "INVALID_MINIGAME_MANIFEST"
	InvalidMinigameOverride  Code = "INVALID_MINIGAME_OVERRIDE"
	InvalidMinigameParam     Code = "INVALID_MINIGAME_PARAM"
	MinigameAlreadyExists    Code = "MINIGAME_ALREADY_EXISTS"
	MinigameArchiveTooLarge  Code = "MINIGAME_ARCHIVE_TOO_LARGE"
	MinigameBusy             Code = "MINIGAME_BUSY"
	MinigameCoverNotFound    Code = "MINIGAME_COVER_NOT_FOUND"
	MinigameFileNotFound     Code = "MINIGAME_FILE_NOT_FOUND"
	MinigameNotFound         Code = "MINIGAME_NOT_FOUND"
	MinigameOperationFailed  Code = "MINIGAME_OPERATION_FAILED"
	MinigameOverrideNotFound Code = "MINIGAME_OVERRIDE_NOT_FOUND"
	MinigameOverrideTooLarge Code = "MINIGAME_OVERRIDE_TOO_LARGE"
	MinigameSlotNotFound     Code = "MINIGAME_SLOT_NOT_FOUND"
	MinigameStoreUnavailable Code = "MINIGAME_STORE_UNAVAILABLE"
	MinigameTemplateFailed   Code = "MINIGAME_TEMPLATE_FAILED"

	// Bundle import/export codes.
	BundleExportFailed    Code = "BUNDLE_EXPORT_FAILED"
	BundleImportFailed    Code = "BUNDLE_IMPORT_FAILED"
	BundleOperationFailed Code = "BUNDLE_OPERATION_FAILED"
	BundlePreviewFailed   Code = "BUNDLE_PREVIEW_FAILED"
	BundleTooLarge        Code = "BUNDLE_TOO_LARGE"
	BundleUnavailable     Code = "BUNDLE_UNAVAILABLE"
	InvalidBundle         Code = "INVALID_BUNDLE"
	InvalidBundleParam    Code = "INVALID_BUNDLE_PARAM"
	PersonaNotFound       Code = "PERSONA_NOT_FOUND"

	// Application self-update codes.
	UpdaterUnavailable     Code = "UPDATER_UNAVAILABLE"
	InvalidUpdateConfig    Code = "INVALID_UPDATE_CONFIG"
	InvalidUpdateManifest  Code = "INVALID_UPDATE_MANIFEST"
	InvalidUpdateArchive   Code = "INVALID_UPDATE_ARCHIVE"
	UpdateArchiveTooLarge  Code = "UPDATE_ARCHIVE_TOO_LARGE"
	UpdateCheckFailed      Code = "UPDATE_CHECK_FAILED"
	UpdateDownloadFailed   Code = "UPDATE_DOWNLOAD_FAILED"
	UpdateChecksumMismatch Code = "UPDATE_CHECKSUM_MISMATCH"
	UpdateSignatureInvalid Code = "UPDATE_SIGNATURE_INVALID"
	UpdateBusy             Code = "UPDATE_BUSY"
	UpdateNotStaged        Code = "UPDATE_NOT_STAGED"
	UpdateApplyFailed      Code = "UPDATE_APPLY_FAILED"
)

var assetDefinitions = []Definition{
	{Code: BuiltinLive2DReadOnly, HTTPStatus: http.StatusForbidden, Module: "live2d", DefaultMessage: "内置默认模型受保护不可修改或删除"},
	{Code: InvalidArchive, HTTPStatus: http.StatusBadRequest, Module: "live2d", DefaultMessage: "压缩包格式或内容无效"},
	{Code: InvalidDisplayParam, HTTPStatus: http.StatusBadRequest, Module: "live2d", DefaultMessage: "模型构图或标签参数无效"},
	{Code: InvalidLive2DID, HTTPStatus: http.StatusBadRequest, Module: "live2d", DefaultMessage: "Live2D 模型标识无效"},
	{Code: Live2DAlreadyExists, HTTPStatus: http.StatusConflict, Module: "live2d", DefaultMessage: "目标 Live2D 模型已存在"},
	{Code: Live2DBusy, HTTPStatus: http.StatusConflict, Module: "live2d", DefaultMessage: "Live2D 模型正在被占用，请稍后重试"},
	{Code: Live2DFileNotFound, HTTPStatus: http.StatusNotFound, Module: "live2d", DefaultMessage: "Live2D 模型文件不存在"},
	{Code: Live2DImportFailed, HTTPStatus: http.StatusInternalServerError, Module: "live2d", DefaultMessage: "导入 Live2D 模型失败"},
	{Code: Live2DNotFound, HTTPStatus: http.StatusNotFound, Module: "live2d", DefaultMessage: "Live2D 模型不存在"},
	{Code: Live2DOperationFailed, HTTPStatus: http.StatusInternalServerError, Module: "live2d", DefaultMessage: "Live2D 模型库操作失败"},
	{Code: Live2DStoreUnavailable, HTTPStatus: http.StatusServiceUnavailable, Module: "live2d", DefaultMessage: "模型配置存储服务未就绪"},
	{Code: Live2DTimeout, HTTPStatus: http.StatusGatewayTimeout, Module: "live2d", DefaultMessage: "Live2D 模型操作超时，请缩小体积后重试"},
	{Code: Live2DTooLarge, HTTPStatus: http.StatusRequestEntityTooLarge, Module: "live2d", DefaultMessage: "Live2D 压缩包超出 128MB 限制"},

	{Code: FFmpegUnavailable, HTTPStatus: http.StatusServiceUnavailable, Module: "pack", DefaultMessage: "便携 FFmpeg 未就绪，无法处理媒体文件"},
	{Code: InvalidMedia, HTTPStatus: http.StatusBadRequest, Module: "pack", DefaultMessage: "素材文件格式或内容无效"},
	{Code: InvalidPackID, HTTPStatus: http.StatusBadRequest, Module: "pack", DefaultMessage: "角色包标识无效"},
	{Code: InvalidVoicePack, HTTPStatus: http.StatusBadRequest, Module: "pack", DefaultMessage: "语音包配置参数无效"},
	{Code: MediaTooLarge, HTTPStatus: http.StatusRequestEntityTooLarge, Module: "pack", DefaultMessage: "上传文件体积超出限制"},
	{Code: PacksUnavailable, HTTPStatus: http.StatusServiceUnavailable, Module: "pack", DefaultMessage: "角色包服务未初始化"},
	{Code: PackAlreadyExists, HTTPStatus: http.StatusConflict, Module: "pack", DefaultMessage: "目标角色包标识已存在"},
	{Code: PackBusy, HTTPStatus: http.StatusConflict, Module: "pack", DefaultMessage: "角色包文件正被占用，请稍后重试"},
	{Code: PackExportFailed, HTTPStatus: http.StatusInternalServerError, Module: "pack", DefaultMessage: "写入导出压缩包失败"},
	{Code: PackImportFailed, HTTPStatus: http.StatusInternalServerError, Module: "pack", DefaultMessage: "导入角色包失败"},
	{Code: PackMediaNotFound, HTTPStatus: http.StatusNotFound, Module: "pack", DefaultMessage: "当前角色包未配置对应媒体文件"},
	{Code: PackNotFound, HTTPStatus: http.StatusNotFound, Module: "pack", DefaultMessage: "角色包或对应素材不存在"},
	{Code: PackOperationFailed, HTTPStatus: http.StatusInternalServerError, Module: "pack", DefaultMessage: "角色包操作失败"},
	{Code: PackTimeout, HTTPStatus: http.StatusGatewayTimeout, Module: "pack", DefaultMessage: "媒体标准化处理超时，请缩短视频/音频时长后重试"},
	{Code: PackUploadFailed, HTTPStatus: http.StatusInternalServerError, Module: "pack", DefaultMessage: "处理上传素材失败"},
	{Code: UnsafeArchive, HTTPStatus: http.StatusBadRequest, Module: "pack", DefaultMessage: "压缩包路径或结构不安全"},
	{Code: VoiceAudioNotFound, HTTPStatus: http.StatusNotFound, Module: "voicepack", DefaultMessage: "角色语音包音频不存在"},
	{Code: VoiceLineNotFound, HTTPStatus: http.StatusNotFound, Module: "voicepack", DefaultMessage: "语音包台词条目不存在"},
	{Code: VoicePackOperationFailed, HTTPStatus: http.StatusInternalServerError, Module: "voicepack", DefaultMessage: "语音包操作失败"},
	{Code: VoicePackSynthBusy, HTTPStatus: http.StatusConflict, Module: "voicepack", DefaultMessage: "该角色包正在合成语音，请稍候"},
	{Code: VoiceSlotNotFound, HTTPStatus: http.StatusNotFound, Module: "voicepack", DefaultMessage: "指定的语音槽位不存在"},

	{Code: BuiltinPetAssetReadOnly, HTTPStatus: http.StatusForbidden, Module: "petassets", DefaultMessage: "内置桌宠素材受保护不可删除"},
	{Code: InvalidPetAsset, HTTPStatus: http.StatusBadRequest, Module: "petassets", DefaultMessage: "桌宠素材文件格式或内容无效"},
	{Code: InvalidPetAssetID, HTTPStatus: http.StatusBadRequest, Module: "petassets", DefaultMessage: "桌宠素材标识无效"},
	{Code: InvalidPetParam, HTTPStatus: http.StatusBadRequest, Module: "petassets", DefaultMessage: "桌宠素材参数超出允许范围"},
	{Code: InvalidPetRule, HTTPStatus: http.StatusBadRequest, Module: "petassets", DefaultMessage: "桌宠交互规则配置无效"},
	{Code: PetAssetAlreadyExists, HTTPStatus: http.StatusConflict, Module: "petassets", DefaultMessage: "桌宠素材标识已存在"},
	{Code: PetAssetBusy, HTTPStatus: http.StatusConflict, Module: "petassets", DefaultMessage: "桌宠素材正被占用，请稍后重试"},
	{Code: PetAssetNotFound, HTTPStatus: http.StatusNotFound, Module: "petassets", DefaultMessage: "桌宠素材不存在"},
	{Code: PetAssetOperationFailed, HTTPStatus: http.StatusInternalServerError, Module: "petassets", DefaultMessage: "桌宠素材操作失败"},
	{Code: PetAssetTooLarge, HTTPStatus: http.StatusRequestEntityTooLarge, Module: "petassets", DefaultMessage: "素材文件体积超出上限"},
	{Code: PetAssetUnavailable, HTTPStatus: http.StatusServiceUnavailable, Module: "petassets", DefaultMessage: "桌宠素材库未初始化"},
	{Code: PetRulesStoreUnavailable, HTTPStatus: http.StatusServiceUnavailable, Module: "petassets", DefaultMessage: "交互规则持久化存储未就绪"},

	{Code: BuiltinMinigameReadOnly, HTTPStatus: http.StatusForbidden, Module: "minigame", DefaultMessage: "内置小游戏受保护不可删除"},
	{Code: InvalidMinigameArchive, HTTPStatus: http.StatusBadRequest, Module: "minigame", DefaultMessage: "小游戏压缩包格式或内容无效"},
	{Code: InvalidMinigameID, HTTPStatus: http.StatusBadRequest, Module: "minigame", DefaultMessage: "小游戏标识无效"},
	{Code: InvalidMinigameManifest, HTTPStatus: http.StatusBadRequest, Module: "minigame", DefaultMessage: "小游戏协议清单 game.json 校验未通过"},
	{Code: InvalidMinigameOverride, HTTPStatus: http.StatusBadRequest, Module: "minigame", DefaultMessage: "替换图片格式或内容无效"},
	{Code: InvalidMinigameParam, HTTPStatus: http.StatusBadRequest, Module: "minigame", DefaultMessage: "小游戏参数超出允许范围"},
	{Code: MinigameAlreadyExists, HTTPStatus: http.StatusConflict, Module: "minigame", DefaultMessage: "小游戏标识已存在"},
	{Code: MinigameArchiveTooLarge, HTTPStatus: http.StatusRequestEntityTooLarge, Module: "minigame", DefaultMessage: "小游戏压缩包超出体积上限"},
	{Code: MinigameBusy, HTTPStatus: http.StatusConflict, Module: "minigame", DefaultMessage: "小游戏目录正被占用，请稍后重试"},
	{Code: MinigameCoverNotFound, HTTPStatus: http.StatusNotFound, Module: "minigame", DefaultMessage: "小游戏封面图不存在"},
	{Code: MinigameFileNotFound, HTTPStatus: http.StatusNotFound, Module: "minigame", DefaultMessage: "小游戏静态资源不存在"},
	{Code: MinigameNotFound, HTTPStatus: http.StatusNotFound, Module: "minigame", DefaultMessage: "小游戏不存在"},
	{Code: MinigameOperationFailed, HTTPStatus: http.StatusInternalServerError, Module: "minigame", DefaultMessage: "小游戏操作失败"},
	{Code: MinigameOverrideNotFound, HTTPStatus: http.StatusNotFound, Module: "minigame", DefaultMessage: "小游戏覆写素材不存在"},
	{Code: MinigameOverrideTooLarge, HTTPStatus: http.StatusRequestEntityTooLarge, Module: "minigame", DefaultMessage: "替换图片超出体积上限"},
	{Code: MinigameSlotNotFound, HTTPStatus: http.StatusNotFound, Module: "minigame", DefaultMessage: "指定的素材或文案槽位不存在"},
	{Code: MinigameStoreUnavailable, HTTPStatus: http.StatusServiceUnavailable, Module: "minigame", DefaultMessage: "小游戏配置存储未就绪"},
	{Code: MinigameTemplateFailed, HTTPStatus: http.StatusInternalServerError, Module: "minigame", DefaultMessage: "生成空白小游戏模板失败"},

	{Code: BundleExportFailed, HTTPStatus: http.StatusInternalServerError, Module: "bundle", DefaultMessage: "写入导出压缩包失败"},
	{Code: BundleImportFailed, HTTPStatus: http.StatusInternalServerError, Module: "bundle", DefaultMessage: "导入资产压缩包失败"},
	{Code: BundleOperationFailed, HTTPStatus: http.StatusInternalServerError, Module: "bundle", DefaultMessage: "资产包操作失败"},
	{Code: BundlePreviewFailed, HTTPStatus: http.StatusInternalServerError, Module: "bundle", DefaultMessage: "预览资产压缩包失败"},
	{Code: BundleTooLarge, HTTPStatus: http.StatusRequestEntityTooLarge, Module: "bundle", DefaultMessage: "资产压缩包体积超出上限"},
	{Code: BundleUnavailable, HTTPStatus: http.StatusServiceUnavailable, Module: "bundle", DefaultMessage: "资产包服务未初始化"},
	{Code: InvalidBundle, HTTPStatus: http.StatusBadRequest, Module: "bundle", DefaultMessage: "资产包内容或选项无效"},
	{Code: InvalidBundleParam, HTTPStatus: http.StatusBadRequest, Module: "bundle", DefaultMessage: "资产包参数无效"},
	{Code: PersonaNotFound, HTTPStatus: http.StatusNotFound, Module: "bundle", DefaultMessage: "未找到指定的角色卡"},

	{Code: UpdaterUnavailable, HTTPStatus: http.StatusServiceUnavailable, Module: "updater", DefaultMessage: "应用更新服务未初始化"},
	{Code: InvalidUpdateConfig, HTTPStatus: http.StatusBadRequest, Module: "updater", DefaultMessage: "更新源配置无效"},
	{Code: InvalidUpdateManifest, HTTPStatus: http.StatusBadGateway, Module: "updater", DefaultMessage: "远程更新清单格式或校验信息无效"},
	{Code: InvalidUpdateArchive, HTTPStatus: http.StatusBadRequest, Module: "updater", DefaultMessage: "更新补丁包格式或白名单路径校验未通过"},
	{Code: UpdateArchiveTooLarge, HTTPStatus: http.StatusRequestEntityTooLarge, Module: "updater", DefaultMessage: "本地更新补丁包超出大小限制"},
	{Code: UpdateCheckFailed, HTTPStatus: http.StatusBadGateway, Module: "updater", DefaultMessage: "检查新版本失败，请检查网络或更新源地址"},
	{Code: UpdateDownloadFailed, HTTPStatus: http.StatusBadGateway, Module: "updater", DefaultMessage: "下载更新包失败，可重试或导入网盘本地补丁包"},
	{Code: UpdateChecksumMismatch, HTTPStatus: http.StatusBadGateway, Module: "updater", DefaultMessage: "更新包 SHA-256 完整性校验失败，已自动丢弃"},
	{Code: UpdateSignatureInvalid, HTTPStatus: http.StatusBadGateway, Module: "updater", DefaultMessage: "更新清单数字签名校验失败，已拒绝本次更新"},
	{Code: UpdateBusy, HTTPStatus: http.StatusConflict, Module: "updater", DefaultMessage: "已有更新任务正在进行中，请稍候"},
	{Code: UpdateNotStaged, HTTPStatus: http.StatusConflict, Module: "updater", DefaultMessage: "尚未下载或导入就绪的更新包"},
	{Code: UpdateApplyFailed, HTTPStatus: http.StatusInternalServerError, Module: "updater", DefaultMessage: "启动原地更新替换失败"},
}
