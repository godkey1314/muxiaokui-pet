package petassets

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"muxiaokui-companion/internal/fsutil"
	"muxiaokui-companion/internal/protocol"
)

func validateTextLengths(name, desc string) error {
	if utf8.RuneCountInString(strings.TrimSpace(name)) == 0 || utf8.RuneCountInString(strings.TrimSpace(name)) > maxNameRunes {
		return fmt.Errorf("%w: 名称需为 1~%d 字符", ErrInvalidParam, maxNameRunes)
	}
	if utf8.RuneCountInString(strings.TrimSpace(desc)) > maxDescriptionRunes {
		return fmt.Errorf("%w: 简介不能超过 %d 字符", ErrInvalidParam, maxDescriptionRunes)
	}
	return nil
}

func validateItemAnchor(a protocol.PetItemAnchor) error {
	if !isFiniteInRange(a.OffsetX, minOffset, maxOffset) {
		return fmt.Errorf("%w: offsetX 必须在 %.1f ~ %.1f 之间", ErrInvalidParam, minOffset, maxOffset)
	}
	if !isFiniteInRange(a.OffsetY, minOffset, maxOffset) {
		return fmt.Errorf("%w: offsetY 必须在 %.1f ~ %.1f 之间", ErrInvalidParam, minOffset, maxOffset)
	}
	if !isFiniteInRange(a.Scale, minScale, maxScale) {
		return fmt.Errorf("%w: scale 必须在 %.1f ~ %.1f 之间", ErrInvalidParam, minScale, maxScale)
	}
	if !isFiniteInRange(a.Rotation, minRotation, maxRotation) {
		return fmt.Errorf("%w: rotation 必须在 %.0f ~ %.0f 之间", ErrInvalidParam, minRotation, maxRotation)
	}
	return nil
}

func normalizeItemAnchor(a protocol.PetItemAnchor) protocol.PetItemAnchor {
	sc := a.Scale
	if math.IsNaN(sc) || math.IsInf(sc, 0) || sc <= 0 {
		sc = 0.65
	}
	return protocol.PetItemAnchor{
		OffsetX:  round3(clampFinite(a.OffsetX, minOffset, maxOffset)),
		OffsetY:  round3(clampFinite(a.OffsetY, minOffset, maxOffset)),
		Scale:    round2(clampFinite(sc, minScale, maxScale)),
		Rotation: round2(clampFinite(a.Rotation, minRotation, maxRotation)),
	}
}

func validateAndNormalizeEquippable(eq protocol.PetItemEquippable) (protocol.PetItemEquippable, error) {
	slot := strings.TrimSpace(eq.Slot)
	if !isValidEquipSlot(slot) {
		return protocol.PetItemEquippable{}, fmt.Errorf("%w: 不支持的穿戴槽位 %q（仅支持 head / face / back / left_hand / right_hand）", ErrInvalidParam, eq.Slot)
	}
	if err := validateItemAnchor(eq.Anchor); err != nil {
		return protocol.PetItemEquippable{}, err
	}
	return protocol.PetItemEquippable{
		Slot:   slot,
		Anchor: normalizeItemAnchor(eq.Anchor),
	}, nil
}

func maxGregorianDay(month int) int {
	switch month {
	case 2:
		return 29
	case 4, 6, 9, 11:
		return 30
	default:
		return 31
	}
}

func validateAnimationPlacement(p protocol.PetAnimationPlacement) error {
	if !isFiniteInRange(p.OffsetX, minOffset, maxOffset) {
		return fmt.Errorf("%w: placement.offsetX 必须在 %.1f ~ %.1f 之间", ErrInvalidParam, minOffset, maxOffset)
	}
	if !isFiniteInRange(p.OffsetY, minOffset, maxOffset) {
		return fmt.Errorf("%w: placement.offsetY 必须在 %.1f ~ %.1f 之间", ErrInvalidParam, minOffset, maxOffset)
	}
	if !isFiniteInRange(p.Scale, minScale, maxScale) {
		return fmt.Errorf("%w: placement.scale 必须在 %.1f ~ %.1f 之间", ErrInvalidParam, minScale, maxScale)
	}
	if !isFiniteInRange(p.Rotation, minRotation, maxRotation) {
		return fmt.Errorf("%w: placement.rotation 必须在 %.0f ~ %.0f 之间", ErrInvalidParam, minRotation, maxRotation)
	}
	style := strings.TrimSpace(p.MotionStyle)
	if style != "" && !isValidMotionStyle(style) {
		return fmt.Errorf("%w: 不支持的飘动样式 %q（仅支持 none / float / orbit / shake / pop）", ErrInvalidParam, style)
	}
	return nil
}

func normalizeAnimationPlacement(p protocol.PetAnimationPlacement) protocol.PetAnimationPlacement {
	sc := p.Scale
	if math.IsNaN(sc) || math.IsInf(sc, 0) || sc <= 0 {
		sc = 1.0
	}
	style := strings.TrimSpace(p.MotionStyle)
	if !isValidMotionStyle(style) {
		style = "none"
	}
	return protocol.PetAnimationPlacement{
		OffsetX:     round3(clampFinite(p.OffsetX, minOffset, maxOffset)),
		OffsetY:     round3(clampFinite(p.OffsetY, minOffset, maxOffset)),
		Scale:       round2(clampFinite(sc, minScale, maxScale)),
		Rotation:    round2(clampFinite(p.Rotation, minRotation, maxRotation)),
		MotionStyle: style,
	}
}

func validateFPS(fps float64) error {
	if !isFiniteInRange(fps, minFPS, maxFPS) {
		return fmt.Errorf("%w: fps 必须在 %.1f ~ %.0f 之间", ErrInvalidParam, minFPS, maxFPS)
	}
	return nil
}

func validateFadeMS(fadeMS int) error {
	if fadeMS < minFadeMS || fadeMS > maxFadeMS {
		return fmt.Errorf("%w: fadeMs 必须在 %d ~ %d 之间", ErrInvalidParam, minFadeMS, maxFadeMS)
	}
	return nil
}

func isValidMotionStyle(style string) bool {
	switch style {
	case "none", "float", "orbit", "shake", "pop":
		return true
	default:
		return false
	}
}

func resolveNewAssetID(categoryRoot string, existingLower map[string]struct{}, requestedID, name, fallbackPrefix string) (string, error) {
	if reqID := strings.TrimSpace(requestedID); reqID != "" {
		if _, dup := existingLower[strings.ToLower(reqID)]; dup {
			return "", fmt.Errorf("%w: 素材标识 %s 已存在", ErrAssetAlreadyExists, reqID)
		}
		if _, statErr := os.Lstat(filepath.Join(categoryRoot, reqID)); statErr == nil {
			return "", fmt.Errorf("%w: 素材标识 %s 已存在", ErrAssetAlreadyExists, reqID)
		}
		return reqID, nil
	}
	base := slugify(name)
	if base == "" {
		base = fallbackPrefix
	}
	if len(base) > 48 {
		base = strings.TrimRight(base[:48], "-_")
	}
	if base == "" || !isValidAssetID(base) {
		base = fallbackPrefix
	}
	for i := 0; i < 16; i++ {
		cand := fmt.Sprintf("%s-%s", base, randomHex(3))
		if !isValidAssetID(cand) {
			continue
		}
		if _, dup := existingLower[strings.ToLower(cand)]; dup {
			continue
		}
		if _, statErr := os.Lstat(filepath.Join(categoryRoot, cand)); errors.Is(statErr, os.ErrNotExist) {
			return cand, nil
		}
	}
	return "", fmt.Errorf("%w: 无法生成唯一的素材标识", ErrAssetAlreadyExists)
}

func inferNameFromFilename(origFilename, fallback string) string {
	base := filepath.Base(strings.TrimSpace(origFilename))
	if base == "" || base == "." || base == string(os.PathSeparator) {
		return fallback
	}
	stem := strings.TrimSpace(strings.TrimSuffix(base, filepath.Ext(base)))
	if stem == "" {
		return fallback
	}
	runes := []rune(stem)
	if len(runes) > maxNameRunes {
		return string(runes[:maxNameRunes])
	}
	return stem
}

func isValidAssetID(id string) bool {
	if len(id) < 1 || len(id) > 64 {
		return false
	}
	first := id[0]
	if !((first >= 'a' && first <= 'z') || (first >= '0' && first <= '9')) {
		return false
	}
	for i := 1; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return !isWindowsReservedName(id)
}

func isSafeSingleFilename(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	if strings.ContainsAny(name, `/\:`+"\x00") || name == "." || name == ".." || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	if isWindowsReservedName(name) {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"|?*`, r) {
			return false
		}
	}
	return true
}

func isWindowsReservedName(seg string) bool {
	return fsutil.IsWindowsReservedName(seg)
}

func slugify(raw string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-_")
}

func safeJoin(root, rel string) (string, error) {
	return fsutil.SafeJoin(root, rel)
}

func isSubpath(root, target string) bool {
	return fsutil.IsSubpath(root, target)
}

func isFiniteInRange(v, lo, hi float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= lo && v <= hi
}

func clampFinite(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}

func round3(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*1000) / 1000
}

func newVersionTag(t time.Time, size int64) string {
	return fmt.Sprintf("%d-%d", t.UnixNano(), size)
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}
