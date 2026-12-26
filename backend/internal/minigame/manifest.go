package minigame

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"muxiaokui-companion/internal/protocol"
)

const (
	ProtocolVersionV1 = 1
	PrivateGamePrefix = "local-"
	ManifestFileName  = "game.json"
	SDKScriptRoute    = "/minigames/sdk/pet-game-sdk.js"
	SDKFileName       = "pet-game-sdk.js"

	DefaultGlobalThrottleMS = 4000
	MinGlobalThrottleMS     = 0
	MaxGlobalThrottleMS     = 60000
	MaxEventCooldownMS      = 600000

	MaxImportZipBytes        = 32 * 1024 * 1024
	MaxImportUnpackedBytes   = 64 * 1024 * 1024
	MaxImportSingleFileBytes = 16 * 1024 * 1024
	MaxImportZipFiles        = 1024
	MaxImportRawZipEntries   = MaxImportZipFiles * 4
	MaxManifestBytes         = 256 * 1024
	MaxOverrideAssetBytes    = 8 * 1024 * 1024
	MaxImageDimension        = 4096

	PortraitMinWidth  = 240
	PortraitMaxWidth  = 460
	PortraitMinHeight = 320
	PortraitMaxHeight = 600

	LandscapeMinWidth  = 360
	LandscapeMaxWidth  = 640
	LandscapeMinHeight = 220
	LandscapeMaxHeight = 420

	maxControlsCount = 12
	maxControlRunes  = 80
	maxEventsCount   = 64
	maxAssetsCount   = 32
	maxTextsCount    = 32
	maxTextSlotRunes = 500
	defaultTextRunes = 120
	maxNameRunes     = 80
	maxVersionRunes  = 32
	maxAuthorRunes   = 64
	maxDescRunes     = 500
	maxLabelRunes    = 48
	maxBubbleRunes   = 240
	minCustomDurMS   = 500
	maxCustomDurMS   = 30000
	maxReportedScore = 1_000_000_000
)

// ValidationError carries structured Chinese protocol diagnostics alongside ErrInvalidManifest (or Base when specified).
type ValidationError struct {
	Base   error
	Issues []protocol.MinigameDiagnosticIssue
}

func (e *ValidationError) baseErr() error {
	if e != nil && e.Base != nil {
		return e.Base
	}
	return ErrInvalidManifest
}

func (e *ValidationError) Error() string {
	base := e.baseErr()
	var parts []string
	for _, issue := range e.Issues {
		if issue.Level == "error" {
			if issue.Field != "" {
				parts = append(parts, fmt.Sprintf("%s: %s", issue.Field, issue.Message))
			} else {
				parts = append(parts, issue.Message)
			}
		}
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%s: game.json 协议校验未通过", base.Error())
	}
	if len(parts) > 4 {
		parts = append(parts[:4], fmt.Sprintf("另有 %d 项错误", len(parts)-4))
	}
	return fmt.Sprintf("%s: %s", base.Error(), strings.Join(parts, "；"))
}

func (e *ValidationError) Unwrap() error {
	return e.baseErr()
}

// ParseAndValidateManifest decodes and validates a game.json v1 manifest and checks referenced files.
func ParseAndValidateManifest(raw []byte, fileExists func(relPath string) bool) (protocol.MinigameManifest, []protocol.MinigameDiagnosticIssue, error) {
	if len(raw) == 0 {
		issues := []protocol.MinigameDiagnosticIssue{{
			Level:   "error",
			Field:   "game.json",
			Message: "game.json 内容为空",
		}}
		return protocol.MinigameManifest{}, issues, &ValidationError{Issues: issues}
	}
	if len(raw) > MaxManifestBytes {
		issues := []protocol.MinigameDiagnosticIssue{{
			Level:   "error",
			Field:   "game.json",
			Message: "game.json 文件体积超过 256KB 上限",
		}}
		return protocol.MinigameManifest{}, issues, &ValidationError{Issues: issues}
	}

	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		issues := []protocol.MinigameDiagnosticIssue{{
			Level:   "error",
			Field:   "game.json",
			Message: "game.json 不是合法的 JSON 格式，请检查括号与逗号",
		}}
		return protocol.MinigameManifest{}, issues, &ValidationError{Issues: issues}
	}
	if rawMap == nil {
		issues := []protocol.MinigameDiagnosticIssue{{
			Level:   "error",
			Field:   "game.json",
			Message: "game.json 顶层必须为 JSON 对象",
		}}
		return protocol.MinigameManifest{}, issues, &ValidationError{Issues: issues}
	}

	type rawEventSpec struct {
		Key               string `json:"key"`
		LegacyID          string `json:"id"`
		Label             string `json:"label"`
		Description       string `json:"description,omitempty"`
		Priority          *int   `json:"priority"`
		DefaultCooldownMS int    `json:"defaultCooldownMs,omitempty"`
		PayloadHint       string `json:"payloadHint,omitempty"`
	}
	type rawManifest struct {
		ProtocolVersion int                              `json:"protocolVersion"`
		ID              string                           `json:"id"`
		Name            string                           `json:"name"`
		Version         string                           `json:"version"`
		Entry           string                           `json:"entry"`
		Cover           string                           `json:"cover,omitempty"`
		Description     string                           `json:"description,omitempty"`
		Author          string                           `json:"author,omitempty"`
		Controls        []string                         `json:"controls"`
		Frame           protocol.MinigameFrameSpec       `json:"frame"`
		Events          []rawEventSpec                   `json:"events"`
		Assets          []protocol.MinigameAssetSlotSpec `json:"assets,omitempty"`
		Texts           []protocol.MinigameTextSlotSpec  `json:"texts,omitempty"`
	}

	var decoded rawManifest
	if err := json.Unmarshal(raw, &decoded); err != nil {
		issues := []protocol.MinigameDiagnosticIssue{{
			Level:   "error",
			Field:   "game.json",
			Message: "game.json 字段类型不符合协议 v1 定义",
		}}
		return protocol.MinigameManifest{}, issues, &ValidationError{Issues: issues}
	}

	manifest := protocol.MinigameManifest{
		ProtocolVersion: decoded.ProtocolVersion,
		ID:              decoded.ID,
		Name:            decoded.Name,
		Version:         decoded.Version,
		Entry:           decoded.Entry,
		Cover:           decoded.Cover,
		Description:     decoded.Description,
		Author:          decoded.Author,
		Controls:        decoded.Controls,
		Frame:           decoded.Frame,
		Assets:          decoded.Assets,
		Texts:           decoded.Texts,
	}

	var issues []protocol.MinigameDiagnosticIssue
	addErr := func(field, msg string) {
		issues = append(issues, protocol.MinigameDiagnosticIssue{
			Level:   "error",
			Field:   field,
			Message: msg,
		})
	}
	addWarn := func(field, msg string) {
		issues = append(issues, protocol.MinigameDiagnosticIssue{
			Level:   "warning",
			Field:   field,
			Message: msg,
		})
	}

	if manifest.ProtocolVersion != ProtocolVersionV1 {
		addErr("protocolVersion", fmt.Sprintf("必须为 %d（当前为 %d）", ProtocolVersionV1, manifest.ProtocolVersion))
	}

	manifest.ID = strings.TrimSpace(manifest.ID)
	if !isValidGameID(manifest.ID) {
		addErr("id", "必须为 1~64 位小写字母、数字、短横线或下划线，且不能为 Windows 保留名")
	}

	manifest.Name = strings.TrimSpace(manifest.Name)
	if manifest.Name == "" || utf8.RuneCountInString(manifest.Name) > maxNameRunes {
		addErr("name", fmt.Sprintf("游戏名称必填且不超过 %d 字符", maxNameRunes))
	}

	manifest.Version = strings.TrimSpace(manifest.Version)
	if manifest.Version == "" || utf8.RuneCountInString(manifest.Version) > maxVersionRunes {
		addErr("version", fmt.Sprintf("版本号必填且不超过 %d 字符（如 1.0.0）", maxVersionRunes))
	}

	manifest.Description = strings.TrimSpace(manifest.Description)
	if utf8.RuneCountInString(manifest.Description) > maxDescRunes {
		addErr("description", fmt.Sprintf("简介不能超过 %d 字符", maxDescRunes))
	}

	manifest.Author = strings.TrimSpace(manifest.Author)
	if utf8.RuneCountInString(manifest.Author) > maxAuthorRunes {
		addErr("author", fmt.Sprintf("作者名不能超过 %d 字符", maxAuthorRunes))
	}

	entryClean, entryOK := normalizeRelativePath(manifest.Entry)
	if !entryOK || !isValidMinigameRelPath(entryClean) || !strings.EqualFold(path.Ext(entryClean), ".html") {
		addErr("entry", "入口文件必须为安全小写 ASCII 相对路径（仅允许 a-z、0-9、.、-、_）且以 .html 结尾（例如 index.html）")
	} else {
		manifest.Entry = entryClean
		if fileExists != nil && !fileExists(entryClean) {
			addErr("entry", fmt.Sprintf("压缩包中缺少声明的入口文件 %q", entryClean))
		}
	}

	manifest.Cover = strings.TrimSpace(manifest.Cover)
	if manifest.Cover != "" {
		coverClean, coverOK := normalizeRelativePath(manifest.Cover)
		if !coverOK || !isValidMinigameRelPath(coverClean) || !isAllowedManifestImageExt(coverClean) {
			addErr("cover", "封面路径必须为安全小写 ASCII 相对路径（仅允许 a-z、0-9、.、-、_）且为 PNG/WebP/JPG/GIF 图片")
		} else {
			manifest.Cover = coverClean
			if fileExists != nil && !fileExists(coverClean) {
				addErr("cover", fmt.Sprintf("压缩包中缺少声明的封面图 %q", coverClean))
			}
		}
	} else {
		addWarn("cover", "未配置封面图，列表将展示默认游戏图标")
	}

	manifest.Frame.Orientation = strings.TrimSpace(manifest.Frame.Orientation)
	switch manifest.Frame.Orientation {
	case "portrait":
		if manifest.Frame.BaseWidth < PortraitMinWidth || manifest.Frame.BaseWidth > PortraitMaxWidth {
			addErr("frame.baseWidth", fmt.Sprintf("竖屏基准宽度必须在 %d~%d 像素之间", PortraitMinWidth, PortraitMaxWidth))
		}
		if manifest.Frame.BaseHeight < PortraitMinHeight || manifest.Frame.BaseHeight > PortraitMaxHeight {
			addErr("frame.baseHeight", fmt.Sprintf("竖屏基准高度必须在 %d~%d 像素之间", PortraitMinHeight, PortraitMaxHeight))
		}
		if manifest.Frame.BaseHeight < manifest.Frame.BaseWidth {
			addErr("frame", "竖屏游戏的基准高度必须大于或等于基准宽度")
		}
	case "landscape":
		if manifest.Frame.BaseWidth < LandscapeMinWidth || manifest.Frame.BaseWidth > LandscapeMaxWidth {
			addErr("frame.baseWidth", fmt.Sprintf("横屏基准宽度必须在 %d~%d 像素之间", LandscapeMinWidth, LandscapeMaxWidth))
		}
		if manifest.Frame.BaseHeight < LandscapeMinHeight || manifest.Frame.BaseHeight > LandscapeMaxHeight {
			addErr("frame.baseHeight", fmt.Sprintf("横屏基准高度必须在 %d~%d 像素之间", LandscapeMinHeight, LandscapeMaxHeight))
		}
		if manifest.Frame.BaseWidth < manifest.Frame.BaseHeight {
			addErr("frame", "横屏游戏的基准宽度必须大于或等于基准高度")
		}
	default:
		addErr("frame.orientation", "必须为 \"portrait\"（竖屏）或 \"landscape\"（横屏）")
	}

	controlsToInspect := manifest.Controls
	if len(controlsToInspect) > maxControlsCount {
		addErr("controls", fmt.Sprintf("操作提示最多填写 %d 条", maxControlsCount))
		controlsToInspect = controlsToInspect[:maxControlsCount]
	}
	cleanedControls := make([]string, 0, len(controlsToInspect))
	for i, c := range controlsToInspect {
		trimmed := strings.TrimSpace(c)
		if trimmed == "" {
			continue
		}
		if utf8.RuneCountInString(trimmed) > maxControlRunes {
			addErr(fmt.Sprintf("controls[%d]", i), fmt.Sprintf("单条操作提示不能超过 %d 字符", maxControlRunes))
			continue
		}
		cleanedControls = append(cleanedControls, trimmed)
	}
	manifest.Controls = cleanedControls

	eventsToInspect := decoded.Events
	if len(eventsToInspect) == 0 {
		addWarn("events", "未声明任何陪玩事件：该小游戏可正常游玩与计分，桌宠不会随局内节点触发联动反应")
	} else if len(eventsToInspect) > maxEventsCount {
		addErr("events", fmt.Sprintf("最多声明 %d 个事件", maxEventsCount))
		eventsToInspect = eventsToInspect[:maxEventsCount]
	}

	seenEvents := make(map[string]struct{}, len(eventsToInspect))
	normalizedEvents := make([]protocol.MinigameEventSpec, 0, len(eventsToInspect))
	for i, rawEv := range eventsToInspect {
		key := strings.TrimSpace(rawEv.Key)
		legacyID := strings.TrimSpace(rawEv.LegacyID)
		label := strings.TrimSpace(rawEv.Label)
		desc := strings.TrimSpace(rawEv.Description)
		payloadHint := strings.TrimSpace(rawEv.PayloadHint)
		fieldPrefix := fmt.Sprintf("events[%d]", i)

		if key != "" && legacyID != "" && key != legacyID {
			addErr(fieldPrefix+".key", fmt.Sprintf("同时填写了不同的 key (%q) 与旧字段 id (%q)，请统一仅使用 key", key, legacyID))
		}
		eventKey := key
		if eventKey == "" {
			eventKey = legacyID
		}

		if !isValidEventKey(eventKey) {
			addErr(fieldPrefix+".key", "事件标识 key 须为 1~64 位小写字母、数字、点、短横线或下划线（如 catch_goldfish）")
		} else if _, dup := seenEvents[eventKey]; dup {
			addErr(fieldPrefix+".key", fmt.Sprintf("存在重复事件标识 %q", eventKey))
		} else {
			seenEvents[eventKey] = struct{}{}
		}

		if label == "" || utf8.RuneCountInString(label) > maxLabelRunes {
			addErr(fieldPrefix+".label", fmt.Sprintf("事件显示名必填且不超过 %d 字符", maxLabelRunes))
		}
		if utf8.RuneCountInString(desc) > maxDescRunes {
			addErr(fieldPrefix+".description", fmt.Sprintf("事件说明不能超过 %d 字符", maxDescRunes))
		}
		if utf8.RuneCountInString(payloadHint) > maxControlRunes {
			addErr(fieldPrefix+".payloadHint", fmt.Sprintf("载荷提示不能超过 %d 字符", maxControlRunes))
		}
		// Default omitted priority to 1 (normal P1) so minimal custom event declarations never spam P0 preempts.
		priority := 1
		if rawEv.Priority != nil {
			priority = *rawEv.Priority
		}
		if priority < 0 || priority > 2 {
			addErr(fieldPrefix+".priority", "优先级必须为 0（高优紧急）、1（常规，默认）或 2（低优）")
		}
		if rawEv.DefaultCooldownMS < 0 || rawEv.DefaultCooldownMS > MaxEventCooldownMS {
			addErr(fieldPrefix+".defaultCooldownMs", fmt.Sprintf("默认冷却时间须在 0~%d 毫秒之间", MaxEventCooldownMS))
		}

		normalizedEvents = append(normalizedEvents, protocol.MinigameEventSpec{
			Key:               eventKey,
			Label:             label,
			Description:       desc,
			Priority:          priority,
			DefaultCooldownMS: rawEv.DefaultCooldownMS,
			PayloadHint:       payloadHint,
		})
	}
	manifest.Events = normalizedEvents

	// L2 optional replaceable assets
	assetsLimit := len(manifest.Assets)
	if assetsLimit > maxAssetsCount {
		addErr("assets", fmt.Sprintf("可替换素材槽位最多声明 %d 个", maxAssetsCount))
		assetsLimit = maxAssetsCount
	}
	seenAssets := make(map[string]struct{}, assetsLimit)
	for i := 0; i < assetsLimit; i++ {
		slot := &manifest.Assets[i]
		slot.Key = strings.TrimSpace(slot.Key)
		slot.Label = strings.TrimSpace(slot.Label)
		slot.RecommendedSize = strings.TrimSpace(slot.RecommendedSize)
		slot.Description = strings.TrimSpace(slot.Description)
		fieldPrefix := fmt.Sprintf("assets[%d]", i)

		if !isValidSlotKey(slot.Key) {
			addErr(fieldPrefix+".key", "素材槽位 key 须为 1~48 位小写字母、数字、短横线或下划线")
		} else if _, dup := seenAssets[slot.Key]; dup {
			addErr(fieldPrefix+".key", fmt.Sprintf("存在重复素材槽位 key %q", slot.Key))
		} else {
			seenAssets[slot.Key] = struct{}{}
		}

		if slot.Label == "" || utf8.RuneCountInString(slot.Label) > maxLabelRunes {
			addErr(fieldPrefix+".label", fmt.Sprintf("素材槽位名称必填且不超过 %d 字符", maxLabelRunes))
		}
		if utf8.RuneCountInString(slot.RecommendedSize) > 48 {
			addErr(fieldPrefix+".recommendedSize", "建议尺寸说明不能超过 48 字符")
		}
		if utf8.RuneCountInString(slot.Description) > maxDescRunes {
			addErr(fieldPrefix+".description", fmt.Sprintf("素材说明不能超过 %d 字符", maxDescRunes))
		}
		defClean, defOK := normalizeRelativePath(slot.Default)
		if !defOK || !isValidMinigameRelPath(defClean) || !isAllowedManifestImageExt(defClean) {
			addErr(fieldPrefix+".default", "默认素材必须为安全小写 ASCII 相对路径（仅允许 a-z、0-9、.、-、_）且为 PNG/WebP/JPG/GIF 图片")
		} else {
			slot.Default = defClean
			if fileExists != nil && !fileExists(defClean) {
				addErr(fieldPrefix+".default", fmt.Sprintf("压缩包中缺少默认素材文件 %q", defClean))
			}
		}
	}

	// L2 optional replaceable texts
	textsLimit := len(manifest.Texts)
	if textsLimit > maxTextsCount {
		addErr("texts", fmt.Sprintf("可替换文案槽位最多声明 %d 个", maxTextsCount))
		textsLimit = maxTextsCount
	}
	seenTexts := make(map[string]struct{}, textsLimit)
	for i := 0; i < textsLimit; i++ {
		slot := &manifest.Texts[i]
		slot.Key = strings.TrimSpace(slot.Key)
		slot.Label = strings.TrimSpace(slot.Label)
		slot.Default = strings.TrimSpace(slot.Default)
		fieldPrefix := fmt.Sprintf("texts[%d]", i)

		if !isValidSlotKey(slot.Key) {
			addErr(fieldPrefix+".key", "文案槽位 key 须为 1~48 位小写字母、数字、短横线或下划线")
		} else if _, dup := seenTexts[slot.Key]; dup {
			addErr(fieldPrefix+".key", fmt.Sprintf("存在重复文案槽位 key %q", slot.Key))
		} else {
			seenTexts[slot.Key] = struct{}{}
		}

		if slot.Label == "" || utf8.RuneCountInString(slot.Label) > maxLabelRunes {
			addErr(fieldPrefix+".label", fmt.Sprintf("文案槽位名称必填且不超过 %d 字符", maxLabelRunes))
		}
		if slot.MaxRunes == 0 {
			slot.MaxRunes = defaultTextRunes
		}
		if slot.MaxRunes < 1 || slot.MaxRunes > maxTextSlotRunes {
			addErr(fieldPrefix+".maxRunes", fmt.Sprintf("文案字数上限须在 1~%d 之间", maxTextSlotRunes))
		} else if utf8.RuneCountInString(slot.Default) > slot.MaxRunes {
			addErr(fieldPrefix+".default", fmt.Sprintf("默认文案超出设定的 %d 字上限", slot.MaxRunes))
		}
	}

	for _, issue := range issues {
		if issue.Level == "error" {
			return protocol.MinigameManifest{}, issues, &ValidationError{Issues: issues}
		}
	}
	return manifest, issues, nil
}

// ExtractDiagnostics unwraps structured protocol diagnostics from a ValidationError if present.
func ExtractDiagnostics(err error) []protocol.MinigameDiagnosticIssue {
	var vErr *ValidationError
	if errors.As(err, &vErr) && len(vErr.Issues) > 0 {
		out := make([]protocol.MinigameDiagnosticIssue, len(vErr.Issues))
		copy(out, vErr.Issues)
		return out
	}
	return nil
}
