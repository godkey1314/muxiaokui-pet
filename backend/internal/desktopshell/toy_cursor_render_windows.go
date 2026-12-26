//go:build windows

package desktopshell

import (
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxToyCursorImageDim   = 4096
	maxToyCursorImageBytes = 16 * 1024 * 1024
	toyCursorInnerFitRatio = 0.88
)

// resolveSafeToyCursorImagePath strictly confines cursorImage relative paths inside <baseDir>/pet-assets/
// and allows only standard raster image extensions (.png/.jpg/.jpeg/.gif).
func resolveSafeToyCursorImagePath(baseDir, relPath string) (string, bool) {
	cleanedRel := strings.TrimSpace(strings.ReplaceAll(relPath, "\\", "/"))
	cleanedRel = strings.TrimPrefix(cleanedRel, "/")
	if cleanedRel == "" || strings.Contains(cleanedRel, "..") || strings.ContainsRune(cleanedRel, ':') {
		return "", false
	}
	ext := strings.ToLower(filepath.Ext(cleanedRel))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif":
	default:
		return "", false
	}
	root := filepath.Join(strings.TrimSpace(baseDir), "pet-assets")
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil || realRoot == "" {
		return "", false
	}
	candidate := filepath.Join(realRoot, filepath.FromSlash(cleanedRel))
	realCandidate, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", false
	}
	relCheck, err := filepath.Rel(realRoot, realCandidate)
	if err != nil || relCheck == "." || strings.HasPrefix(relCheck, "..") || filepath.IsAbs(relCheck) {
		return "", false
	}
	info, err := os.Stat(realCandidate)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxToyCursorImageBytes {
		return "", false
	}
	return realCandidate, true
}

func quantizeTiltIndex(deg float64) int {
	switch {
	case deg <= -11.5:
		return 0
	case deg <= -3.5:
		return 1
	case deg < 3.5:
		return 2
	case deg < 11.5:
		return 3
	default:
		return 4
	}
}

func decodeToyCursorImage(absPath string) image.Image {
	if strings.TrimSpace(absPath) == "" {
		return nil
	}
	cfgFile, err := os.Open(absPath)
	if err != nil {
		return nil
	}
	cfg, _, cfgErr := image.DecodeConfig(cfgFile)
	_ = cfgFile.Close()
	if cfgErr != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxToyCursorImageDim || cfg.Height > maxToyCursorImageDim {
		return nil
	}
	f, openErr := os.Open(absPath)
	if openErr != nil {
		return nil
	}
	decoded, _, decErr := image.Decode(f)
	_ = f.Close()
	if decErr != nil {
		return nil
	}
	return decoded
}

func loadTiltedPremultipliedFrames(absPath string, dstW, dstH int) [5][]byte {
	var frames [5][]byte
	src := decodeToyCursorImage(absPath)
	if src == nil {
		neutral := renderFallbackKiteBGRA(dstW, dstH)
		for i := range frames {
			frames[i] = neutral
		}
		return frames
	}
	premul, srcW, srcH := extractPremultipliedRGBA(src)
	for i, angle := range toyCursorTiltAngles {
		frames[i] = renderRotatedScaledPremultipliedBGRA(premul, srcW, srcH, dstW, dstH, angle)
	}
	return frames
}

func loadScaledPremultipliedBGRA(absPath string, dstW, dstH int) []byte {
	src := decodeToyCursorImage(absPath)
	if src == nil {
		return renderFallbackKiteBGRA(dstW, dstH)
	}
	return scaleImageToPremultipliedBGRA(src, dstW, dstH)
}

func extractPremultipliedRGBA(src image.Image) (buf []byte, w, h int) {
	b := src.Bounds()
	w = b.Dx()
	h = b.Dy()
	if w <= 0 || h <= 0 {
		return nil, 0, 0
	}
	buf = make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r16, g16, b16, a16 := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			idx := (y*w + x) * 4
			buf[idx+0] = byte(r16 >> 8)
			buf[idx+1] = byte(g16 >> 8)
			buf[idx+2] = byte(b16 >> 8)
			buf[idx+3] = byte(a16 >> 8)
		}
	}
	return buf, w, h
}

func samplePremulBilinear(buf []byte, w, h int, fx, fy float64) (r, g, b, a float64) {
	if fx < -0.5 || fy < -0.5 || fx > float64(w)-0.5 || fy > float64(h)-0.5 {
		return 0, 0, 0, 0
	}
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)

	readPx := func(x, y int) (pr, pg, pb, pa float64) {
		if x < 0 || x >= w || y < 0 || y >= h {
			return 0, 0, 0, 0
		}
		idx := (y*w + x) * 4
		return float64(buf[idx+0]), float64(buf[idx+1]), float64(buf[idx+2]), float64(buf[idx+3])
	}

	r00, g00, b00, a00 := readPx(x0, y0)
	r10, g10, b10, a10 := readPx(x0+1, y0)
	r01, g01, b01, a01 := readPx(x0, y0+1)
	r11, g11, b11, a11 := readPx(x0+1, y0+1)

	w00 := (1 - tx) * (1 - ty)
	w10 := tx * (1 - ty)
	w01 := (1 - tx) * ty
	w11 := tx * ty
	return r00*w00 + r10*w10 + r01*w01 + r11*w11,
		g00*w00 + g10*w10 + g01*w01 + g11*w11,
		b00*w00 + b10*w10 + b01*w01 + b11*w11,
		a00*w00 + a10*w10 + a01*w01 + a11*w11
}

// renderRotatedScaledPremultipliedBGRA performs supersampled bilinear filtering with optional wind tilt,
// producing smooth anti-aliased premultiplied BGRA output safe for Win32 UpdateLayeredWindow.
func renderRotatedScaledPremultipliedBGRA(premul []byte, srcW, srcH, dstW, dstH int, angleDeg float64) []byte {
	if srcW <= 0 || srcH <= 0 || len(premul) < srcW*srcH*4 {
		return renderFallbackKiteBGRA(dstW, dstH)
	}
	out := make([]byte, dstW*dstH*4)

	// Uniform inner fit keeps visual size identical across all tilt angles without clipping corners.
	fitW := float64(dstW) * toyCursorInnerFitRatio
	fitH := float64(dstH) * toyCursorInnerFitRatio
	scale := math.Min(fitW/float64(srcW), fitH/float64(srcH))
	if scale <= 0 {
		return out
	}
	invScale := 1.0 / scale
	ss := 1
	if invScale > 1.35 {
		ss = int(math.Ceil(invScale * 0.75))
		if ss < 2 {
			ss = 2
		} else if ss > 4 {
			ss = 4
		}
	}

	rad := -angleDeg * math.Pi / 180.0
	cosA := math.Cos(rad)
	sinA := math.Sin(rad)
	dstCx := float64(dstW) * 0.5
	dstCy := float64(dstH) * 0.5
	srcCx := float64(srcW) * 0.5
	srcCy := float64(srcH) * 0.5
	invCount := 1.0 / float64(ss*ss)

	for y := 0; y < dstH; y++ {
		for x := 0; x < dstW; x++ {
			var sumR, sumG, sumB, sumA float64
			for sy := 0; sy < ss; sy++ {
				py := float64(y) + (float64(sy)+0.5)/float64(ss) - dstCy
				for sx := 0; sx < ss; sx++ {
					px := float64(x) + (float64(sx)+0.5)/float64(ss) - dstCx
					rx := (px*cosA - py*sinA) * invScale
					ry := (px*sinA + py*cosA) * invScale
					r, g, b, a := samplePremulBilinear(premul, srcW, srcH, rx+srcCx-0.5, ry+srcCy-0.5)
					sumR += r
					sumG += g
					sumB += b
					sumA += a
				}
			}
			aVal := int(math.Round(sumA * invCount))
			if aVal <= 0 {
				continue
			}
			if aVal > 255 {
				aVal = 255
			}
			clampPremul := func(v float64) byte {
				iv := int(math.Round(v * invCount))
				if iv < 0 {
					return 0
				}
				if iv > aVal {
					return byte(aVal)
				}
				return byte(iv)
			}
			idx := (y*dstW + x) * 4
			out[idx+0] = clampPremul(sumB)
			out[idx+1] = clampPremul(sumG)
			out[idx+2] = clampPremul(sumR)
			out[idx+3] = byte(aVal)
		}
	}
	return out
}

func scaleImageToPremultipliedBGRA(src image.Image, dstW, dstH int) []byte {
	premul, srcW, srcH := extractPremultipliedRGBA(src)
	return renderRotatedScaledPremultipliedBGRA(premul, srcW, srcH, dstW, dstH, 0)
}

// renderFallbackKiteBGRA draws a crisp diamond toy kite sprite when no custom PNG is available.
func renderFallbackKiteBGRA(w, h int) []byte {
	out := make([]byte, w*h*4)
	cx := float64(w) * 0.5
	cy := float64(h) * 0.44
	rx := float64(w) * 0.34
	ry := float64(h) * 0.36
	setPx := func(x, y int, c color.NRGBA) {
		if x < 0 || x >= w || y < 0 || y >= h || c.A == 0 {
			return
		}
		a := uint32(c.A)
		idx := (y*w + x) * 4
		out[idx+0] = byte((uint32(c.B) * a) / 255)
		out[idx+1] = byte((uint32(c.G) * a) / 255)
		out[idx+2] = byte((uint32(c.R) * a) / 255)
		out[idx+3] = c.A
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			nx := (float64(x) - cx) / rx
			ny := (float64(y) - cy) / ry
			d := math.Abs(nx) + math.Abs(ny)
			if d <= 1.0 {
				if d >= 0.86 {
					setPx(x, y, color.NRGBA{R: 90, G: 62, B: 43, A: 245})
				} else if (nx < 0 && ny < 0) || (nx >= 0 && ny >= 0) {
					setPx(x, y, color.NRGBA{R: 245, G: 184, B: 65, A: 240})
				} else {
					setPx(x, y, color.NRGBA{R: 235, G: 107, B: 96, A: 240})
				}
			} else if float64(y) > cy+ry*0.95 && float64(y) < float64(h)*0.94 {
				wave := cx + math.Sin(float64(y)*0.22)*float64(w)*0.08
				if math.Abs(float64(x)-wave) <= 2.2 {
					setPx(x, y, color.NRGBA{R: 235, G: 107, B: 96, A: 235})
				}
			}
		}
	}
	return out
}
