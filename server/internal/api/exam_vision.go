package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/disintegration/imaging"
	xdraw "golang.org/x/image/draw"

	"badseed.local/internal/store"
)

// 服务端视觉预处理：不依赖模型能力，先把老师/学生拍出来的照片整理成更适合阅卷模型读取的形态。
// 步骤：EXIF 方向校正 → 质量检测（模糊/反光/亮度/对比度/倾斜/分辨率）→ 自动裁边 →
// 对比度拉伸 → 倾斜纠偏 → 限制最大边 2000 → JPEG 压缩；结果按 file_id 缓存在磁盘，重批/重试不重复计算。

const (
	examVisionMaxSide   = 2000
	examVisionJPEGQual  = 86
	examVisionCacheVer  = "v1"
	examVisionMaxPixels = 60_000_000
)

type examImageStats struct {
	width, height int
	blur          float64
	skew          float64
	brightness    float64
	contrast      float64
	glareRatio    float64
	darkRatio     float64
	hasInk        bool
	bbox          image.Rectangle
}

// decodeExamImage 解码图片并应用 JPEG EXIF 方向。
func decodeExamImage(data []byte) (*image.RGBA, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("无法读取图片，请确认是 JPG/PNG 格式")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("图片尺寸无效")
	}
	if int64(cfg.Width)*int64(cfg.Height) > examVisionMaxPixels {
		return nil, errors.New("图片分辨率过大（超过 6000 万像素），请压缩后再上传")
	}
	img, err := imaging.Decode(bytes.NewReader(data), imaging.AutoOrientation(true))
	if err != nil {
		return nil, errors.New("图片解码失败，文件可能已损坏")
	}
	return toRGBA(img), nil
}

func toRGBA(img image.Image) *image.RGBA {
	b := img.Bounds()
	if r, ok := img.(*image.RGBA); ok && r.Rect.Min.X == 0 && r.Rect.Min.Y == 0 {
		cp := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		copy(cp.Pix, r.Pix)
		return cp
	}
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			dst.Set(x, y, color.RGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)))
		}
	}
	return dst
}

// resizeExamImage 使用 Go 官方 x/image/draw 的 Catmull-Rom 高质量缩放。
func resizeExamImage(src *image.RGBA, dw, dh int) *image.RGBA {
	if dw < 0 {
		dw = 0
	}
	if dh < 0 {
		dh = 0
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	if src == nil || dw == 0 || dh == 0 || src.Rect.Dx() == 0 || src.Rect.Dy() == 0 {
		return dst
	}
	if dw == src.Rect.Dx() && dh == src.Rect.Dy() {
		xdraw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, xdraw.Src)
		return dst
	}
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return dst
}

func scaleToMaxSide(src *image.RGBA, maxSide int) *image.RGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	if w <= maxSide && h <= maxSide {
		return src
	}
	if w >= h {
		nh := int(math.Round(float64(h) * float64(maxSide) / float64(w)))
		if nh < 1 {
			nh = 1
		}
		return resizeExamImage(src, maxSide, nh)
	}
	nw := int(math.Round(float64(w) * float64(maxSide) / float64(h)))
	if nw < 1 {
		nw = 1
	}
	return resizeExamImage(src, nw, maxSide)
}

func examGray(img *image.RGBA) []float64 {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	gray := make([]float64, w*h)
	for y := 0; y < h; y++ {
		si := y * img.Stride
		for x := 0; x < w; x++ {
			r := float64(img.Pix[si])
			g := float64(img.Pix[si+1])
			b := float64(img.Pix[si+2])
			gray[y*w+x] = 0.299*r + 0.587*g + 0.114*b
			si += 4
		}
	}
	return gray
}

// estimateExamSkew 返回把图片纠直需要顺时针旋转的角度（度）。通过暗像素行投影集中度搜索最佳角度。
func estimateExamSkew(gray []float64, w, h int) float64 {
	if len(gray) != w*h || w < 40 || h < 40 {
		return 0
	}
	// Otsu 阈值
	var hist [256]int
	for _, v := range gray {
		idx := int(v)
		if idx < 0 {
			idx = 0
		} else if idx > 255 {
			idx = 255
		}
		hist[idx]++
	}
	total := len(gray)
	sumAll := 0.0
	for i, c := range hist {
		sumAll += float64(i * c)
	}
	sumB, wB, bestVar, thr := 0.0, 0, -1.0, 160
	for i := 0; i < 256; i++ {
		wB += hist[i]
		if wB == 0 {
			continue
		}
		wF := total - wB
		if wF == 0 {
			break
		}
		sumB += float64(i * hist[i])
		mB := sumB / float64(wB)
		mF := (sumAll - sumB) / float64(wF)
		d := mB - mF
		v := float64(wB) * float64(wF) * d * d
		if v > bestVar {
			bestVar = v
			thr = i
		}
	}
	if thr > 200 || thr < 40 {
		return 0
	}
	// 收集暗像素坐标（跳过边缘，限制数量）
	step := 1
	if w*h > 200_000 {
		step = 2
	}
	type pt struct{ x, y float64 }
	pts := make([]pt, 0, 16000)
	for y := 0; y < h; y += step {
		for x := 0; x < w; x += step {
			if gray[y*w+x] < float64(thr) {
				// 去掉整片深色背景：如果画面暗像素超过 45%，认为是背景图而不是卷面
				pts = append(pts, pt{float64(x), float64(y)})
			}
		}
	}
	sampledTotal := (w/step + 1) * (h/step + 1)
	if len(pts) < 40 {
		return 0
	}
	// 暗像素占比太高通常是深色桌面背景，倾斜估计不可靠
	if len(pts) > sampledTotal*45/100 {
		return 0
	}
	if len(pts) > 18000 {
		stride := len(pts)/18000 + 1
		comp := make([]pt, 0, 18000)
		for i := 0; i < len(pts); i += stride {
			comp = append(comp, pts[i])
		}
		pts = comp
	}
	// 暗像素不能几乎占满整个画面（Photoshop 式深色底）
	if float64(len(pts)*step*step) > float64(w*h)*0.45 {
		return 0
	}
	binSize := 2.0
	// 旋转后 y 的范围约为 [-0.18(w+h), 1.2(w+h)]，offset 要覆盖负值。
	offset := float64(w+h) * 0.25
	maxBin := int(float64(w+h)*1.5/binSize) + 16
	counts := make([]int, maxBin)
	bestAngle := 0.0
	bestScore := -1.0
	for a := -10.0; a <= 10.0001; a += 0.5 {
		rad := a * math.Pi / 180
		s, c := math.Sin(rad), math.Cos(rad)
		// 避免每轮清空大数组：记录用到的 bin 并在结束时归零
		used := make([]int, 0, 512)
		for _, p := range pts {
			y := p.x*s + p.y*c
			b := int((y + offset) / binSize)
			if b < 0 || b >= maxBin {
				continue
			}
			if counts[b] == 0 {
				used = append(used, b)
			}
			counts[b]++
		}
		score := 0.0
		for _, b := range used {
			v := float64(counts[b])
			score += v * v
			counts[b] = 0
		}
		// 轻微惩罚偏离 0 的角度，防止噪声图上乱转
		score *= 1 - 0.004*math.Abs(a)
		if score > bestScore {
			bestScore = score
			bestAngle = a
		}
	}
	return math.Round(bestAngle*10) / 10
}

func examMeanBorderLuma(img *image.RGBA) float64 {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w == 0 || h == 0 {
		return 0
	}
	sum, n := 0.0, 0
	border := w/12 + h/12
	if border < 2 {
		border = 2
	}
	sample := func(x, y int) {
		i := y*img.Stride + x*4
		sum += 0.299*float64(img.Pix[i]) + 0.587*float64(img.Pix[i+1]) + 0.114*float64(img.Pix[i+2])
		n++
	}
	for y := 0; y < h; y++ {
		for x := 0; x < border && x < w; x++ {
			sample(x, y)
			sample(w-1-x, y)
		}
	}
	for x := 0; x < w; x++ {
		for y := 0; y < border && y < h; y++ {
			sample(x, y)
			sample(x, h-1-y)
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

// examInkBBox 在 RGBA 图上找内容包围盒（按缩略图坐标）。
func examInkBBox(img *image.RGBA, threshold float64) (image.Rectangle, bool) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w == 0 || h == 0 {
		return image.Rectangle{}, false
	}
	rowCnt := make([]int, h)
	colCnt := make([]int, w)
	any := false
	step := 1
	if w*h > 500_000 {
		step = 2
	}
	for y := 0; y < h; y += step {
		si := y * img.Stride
		for x := 0; x < w; x += step {
			r := float64(img.Pix[si])
			g := float64(img.Pix[si+1])
			b := float64(img.Pix[si+2])
			lum := 0.299*r + 0.587*g + 0.114*b
			// 低亮度或明显彩色标记都算内容
			chroma := math.Max(r, math.Max(g, b)) - math.Min(r, math.Min(g, b))
			if lum < threshold || chroma > 55 {
				rowCnt[y] += step
				colCnt[x] += step
				any = true
			}
			si += 4 * step
		}
	}
	if !any {
		return image.Rectangle{}, false
	}
	minX, minY, maxX, maxY := w, h, -1, -1
	rowNeed := int(float64(w) * 0.012)
	if rowNeed < 2 {
		rowNeed = 2
	}
	colNeed := int(float64(h) * 0.012)
	if colNeed < 2 {
		colNeed = 2
	}
	for y := 0; y < h; y += step {
		if rowCnt[y] >= rowNeed {
			if y < minY {
				minY = y
			}
			if y+step-1 > maxY {
				maxY = y + step - 1
			}
		}
	}
	for x := 0; x < w; x += step {
		if colCnt[x] >= colNeed {
			if x < minX {
				minX = x
			}
			if x+step-1 > maxX {
				maxX = x + step - 1
			}
		}
	}
	if maxX <= minX || maxY <= minY {
		return image.Rectangle{}, false
	}
	return image.Rect(minX, minY, maxX+1, maxY+1), true
}

func computeExamImageStats(src *image.RGBA) examImageStats {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	st := examImageStats{width: w, height: h}
	// 统一到最大边 720 做统计，使阈值与拍摄分辨率无关
	small := scaleToMaxSide(src, 720)
	sw, sh := small.Rect.Dx(), small.Rect.Dy()
	gray := examGray(small)
	n := float64(len(gray))
	if n == 0 {
		return st
	}
	sum := 0.0
	over, dark := 0, 0
	for _, v := range gray {
		sum += v
		if v >= 248 {
			over++
		}
		if v <= 55 {
			dark++
		}
	}
	st.brightness = sum / n
	st.glareRatio = float64(over) / n
	st.darkRatio = float64(dark) / n
	variance := 0.0
	for _, v := range gray {
		d := v - st.brightness
		variance += d * d
	}
	st.contrast = math.Sqrt(variance / n)
	// 拉普拉斯方差：边缘越清晰值越高
	if sw >= 3 && sh >= 3 {
		lapSum, lapCnt := 0.0, 0
		for y := 1; y < sh-1; y++ {
			row := y * sw
			for x := 1; x < sw-1; x++ {
				idx := row + x
				lap := 4*gray[idx] - gray[idx-1] - gray[idx+1] - gray[idx-sw] - gray[idx+sw]
				lapSum += lap * lap
				lapCnt++
			}
		}
		if lapCnt > 0 {
			st.blur = lapSum / float64(lapCnt)
		}
	}
	// 倾斜和内容框用再小一档，速度更快
	skewSrc := scaleToMaxSide(src, 480)
	skewGray := examGray(skewSrc)
	st.skew = estimateExamSkew(skewGray, skewSrc.Rect.Dx(), skewSrc.Rect.Dy())
	if bg := examMeanBorderLuma(small); bg > 130 {
		threshold := math.Min(212, bg-28)
		if rect, ok := examInkBBox(small, threshold); ok {
			// 映射回原图坐标
			sx := float64(w) / float64(sw)
			sy := float64(h) / float64(sh)
			st.bbox = image.Rect(
				int(float64(rect.Min.X)*sx), int(float64(rect.Min.Y)*sy),
				int(math.Ceil(float64(rect.Max.X)*sx)), int(math.Ceil(float64(rect.Max.Y)*sy)),
			)
			st.hasInk = true
		}
	}
	return st
}

func examQualityLevel(score int) string {
	if score >= 85 {
		return "good"
	}
	if score >= 65 {
		return "fair"
	}
	return "poor"
}

func scoreExamImageStats(st examImageStats) store.ExamPageQuality {
	score := 100
	warnings := []string{}
	add := func(deduct int, msg string) {
		score -= deduct
		warnings = append(warnings, msg)
	}
	if st.contrast < 8 {
		// 几乎空白或纯色图，不把“缺边缘”误报成模糊；仍提示内容过空
		if st.contrast < 3 {
			add(35, "图片内容过空或对比度过低，请确认拍到完整答题卡")
		}
	} else {
		if st.blur < 12 {
			add(35, "照片明显模糊，文字可能无法辨认，建议重拍")
		} else if st.blur < 38 {
			add(20, "照片清晰度一般，细小字迹可能识别不稳")
		}
	}
	// 答题卡本身就大面积白底，不能把“白色像素多”直接当成反光；
	// 只有白底被冲成一片（高亮比例极高且对比度低到字迹发灰）才提示，
	// 否则纯白扫描件和光线充足的翻拍都会被误报“过曝”。
	if st.glareRatio > 0.55 && st.contrast < 26 && st.darkRatio < 0.04 {
		add(18, "反光或过曝区域偏多，建议避开灯光反光重拍")
	} else if st.brightness > 236 && st.contrast < 30 {
		add(10, "画面整体偏白，字迹对比不足")
	}
	if st.brightness < 95 || st.darkRatio > 0.48 {
		add(20, "照片光线偏暗，建议在明亮处重拍或开启补光")
	}
	if st.contrast < 28 && st.contrast >= 8 {
		add(10, "对比度偏低，字迹较淡")
	}
	maxDim, minDim := st.width, st.height
	if maxDim < minDim {
		maxDim, minDim = minDim, maxDim
	}
	if maxDim < 1000 || minDim < 650 {
		add(18, "分辨率偏低，建议靠近一些重拍")
	}
	if math.Abs(st.skew) >= 7 {
		add(8, fmt.Sprintf("拍摄倾斜约 %.1f°（已自动校正）", math.Abs(st.skew)))
	}
	if score < 5 {
		score = 5
	}
	if score > 100 {
		score = 100
	}
	return store.ExamPageQuality{
		Score: score, Level: examQualityLevel(score), Warnings: warnings,
		Width: st.width, Height: st.height,
		Blur:       math.Round(st.blur*10) / 10,
		Skew:       math.Round(st.skew*10) / 10,
		Brightness: math.Round(st.brightness*10) / 10,
		Contrast:   math.Round(st.contrast*10) / 10,
	}
}

// analyzeExamImageQuality 只做质量检测（上传时调用，延迟低）。
func analyzeExamImageQuality(data []byte) (*store.ExamPageQuality, error) {
	img, err := decodeExamImage(data)
	if err != nil {
		return nil, err
	}
	st := computeExamImageStats(img)
	q := scoreExamImageStats(st)
	return &q, nil
}

// rotateExamImage 将图片顺时针旋转 angleDeg 度，空白区域填白。
func rotateExamImage(src *image.RGBA, angleDeg float64) *image.RGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	rad := angleDeg * math.Pi / 180
	c, s := math.Cos(rad), math.Sin(rad)
	dw := int(math.Ceil(math.Abs(float64(w)*c) + math.Abs(float64(h)*s)))
	dh := int(math.Ceil(math.Abs(float64(w)*s) + math.Abs(float64(h)*c)))
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for i := 0; i < len(dst.Pix); i += 4 {
		dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = 255, 255, 255, 255
	}
	cxS, cyS := (float64(w)-1)/2, (float64(h)-1)/2
	cxD, cyD := (float64(dw)-1)/2, (float64(dh)-1)/2
	for y := 0; y < dh; y++ {
		dy := float64(y) - cyD
		for x := 0; x < dw; x++ {
			dx := float64(x) - cxD
			sx := dx*c + dy*s + cxS
			sy := -dx*s + dy*c + cyS
			if sx < 0 || sy < 0 || sx > float64(w-1) || sy > float64(h-1) {
				continue
			}
			x0, y0 := int(sx), int(sy)
			x1, y1 := x0+1, y0+1
			if x1 >= w {
				x1 = w - 1
			}
			if y1 >= h {
				y1 = h - 1
			}
			wx, wy := sx-float64(x0), sy-float64(y0)
			o00 := y0*src.Stride + x0*4
			o10 := y0*src.Stride + x1*4
			o01 := y1*src.Stride + x0*4
			o11 := y1*src.Stride + x1*4
			di := y*dst.Stride + x*4
			for ch := 0; ch < 3; ch++ {
				t0 := float64(src.Pix[o00+ch])*(1-wx) + float64(src.Pix[o10+ch])*wx
				t1 := float64(src.Pix[o01+ch])*(1-wx) + float64(src.Pix[o11+ch])*wx
				dst.Pix[di+ch] = uint8(math.Round(t0*(1-wy) + t1*wy))
			}
			dst.Pix[di+3] = 255
		}
	}
	return dst
}

func cropExamImage(src *image.RGBA, rect image.Rectangle) *image.RGBA {
	b := src.Bounds()
	rect = rect.Intersect(b)
	if rect.Empty() || (rect.Dx() == b.Dx() && rect.Dy() == b.Dy()) {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	for y := 0; y < rect.Dy(); y++ {
		si := (rect.Min.Y+y)*src.Stride + rect.Min.X*4
		di := y * dst.Stride
		copy(dst.Pix[di:di+rect.Dx()*4], src.Pix[si:si+rect.Dx()*4])
	}
	return dst
}

// autoCropExamImage 保守裁掉纯色边框：每边最多裁 10%，避免把答题内容或桌边裁进去。
func autoCropExamImage(img *image.RGBA) (*image.RGBA, bool) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w < 300 || h < 300 {
		return img, false
	}
	small := scaleToMaxSide(img, 640)
	sw, sh := small.Rect.Dx(), small.Rect.Dy()
	bg := examMeanBorderLuma(small)
	if bg < 135 {
		return img, false
	}
	threshold := math.Min(215, bg-24)
	rect, ok := examInkBBox(small, threshold)
	if !ok {
		return img, false
	}
	if rect.Dx() < sw*3/10 || rect.Dy() < sh*3/10 {
		return img, false
	}
	// 映射回原图并加 1.2% 安全边距
	padX := int(math.Round(float64(sw) * 0.012))
	padY := int(math.Round(float64(sh) * 0.012))
	r := rect.Inset(-padX).Inset(-padY)
	x0 := int(math.Floor(float64(r.Min.X) * float64(w) / float64(sw)))
	y0 := int(math.Floor(float64(r.Min.Y) * float64(h) / float64(sh)))
	x1 := int(math.Ceil(float64(r.Max.X) * float64(w) / float64(sw)))
	y1 := int(math.Ceil(float64(r.Max.Y) * float64(h) / float64(sh)))
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > w {
		x1 = w
	}
	if y1 > h {
		y1 = h
	}
	// 每边最多裁 10%
	maxTrimX, maxTrimY := w/10, h/10
	if x0 > maxTrimX {
		x0 = maxTrimX
	}
	if y0 > maxTrimY {
		y0 = maxTrimY
	}
	if w-x1 > maxTrimX {
		x1 = w - maxTrimX
	}
	if h-y1 > maxTrimY {
		y1 = h - maxTrimY
	}
	if x1-x0 < w*5/10 || y1-y0 < h*5/10 {
		return img, false
	}
	if x0 == 0 && y0 == 0 && x1 == w && y1 == h {
		return img, false
	}
	return cropExamImage(img, image.Rect(x0, y0, x1, y1)), true
}

// enhanceExamContrast 按 1%/99% 亮度分位做温和线性拉伸，把灰暗照片拉回白底黑字。
func enhanceExamContrast(img *image.RGBA) bool {
	small := scaleToMaxSide(img, 480)
	gray := examGray(small)
	if len(gray) == 0 {
		return false
	}
	sorted := append([]float64(nil), gray...)
	sort.Float64s(sorted)
	p1 := sorted[len(sorted)/100]
	p99 := sorted[len(sorted)*99/100]
	if p99-p1 < 35 {
		return false
	}
	if p1 <= 24 && p99 >= 236 {
		return false
	}
	low, high := 12.0, 240.0
	gain := (high - low) / (p99 - p1)
	if gain > 2.4 {
		gain = 2.4
	}
	if gain < 0.8 {
		gain = 0.8
	}
	offset := low - p1*gain
	lookup := make([]uint8, 256)
	for i := 0; i < 256; i++ {
		v := float64(i)*gain + offset
		if v < 0 {
			v = 0
		} else if v > 255 {
			v = 255
		}
		lookup[i] = uint8(math.Round(v))
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	for y := 0; y < h; y++ {
		i := y * img.Stride
		for x := 0; x < w; x++ {
			img.Pix[i] = lookup[img.Pix[i]]
			img.Pix[i+1] = lookup[img.Pix[i+1]]
			img.Pix[i+2] = lookup[img.Pix[i+2]]
			i += 4
		}
	}
	return true
}

func encodeExamJPEG(img *image.RGBA) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: examVisionJPEGQual}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// preprocessExamImage 执行完整预处理并返回适合模型的 JPEG 与质量报告。
func preprocessExamImage(data []byte) ([]byte, store.ExamPageQuality, error) {
	img, err := decodeExamImage(data)
	if err != nil {
		return nil, store.ExamPageQuality{}, err
	}
	stats := computeExamImageStats(img)
	q := scoreExamImageStats(stats)
	// 旋转/裁切等重操作前先压到 2400 内，控制内存与耗时
	img = scaleToMaxSide(img, 2400)
	if math.Abs(stats.skew) >= 1.0 && math.Abs(stats.skew) <= 10 {
		img = rotateExamImage(img, stats.skew)
		q.Corrected = true
	}
	if enhanced := enhanceExamContrast(img); enhanced {
		q.Corrected = true
	}
	if cropped, ok := autoCropExamImage(img); ok {
		img = cropped
		q.Cropped = true
	}
	img = scaleToMaxSide(img, examVisionMaxSide)
	out, err := encodeExamJPEG(img)
	if err != nil {
		return nil, q, err
	}
	return out, q, nil
}

func aggregateExamQuality(pages []store.ExamPageQuality) *store.ExamQuality {
	clean := make([]store.ExamPageQuality, 0, len(pages))
	for _, p := range pages {
		if p.Score > 0 {
			clean = append(clean, p)
		}
	}
	if len(clean) == 0 {
		return nil
	}
	minScore := 100
	allWarn := []string{}
	for i, p := range clean {
		if p.Score < minScore {
			minScore = p.Score
		}
		for _, w := range p.Warnings {
			if len(clean) > 1 {
				allWarn = append(allWarn, fmt.Sprintf("第%d页：%s", i+1, w))
			} else {
				allWarn = append(allWarn, w)
			}
		}
		if len(clean) > 1 {
			clean[i].Page = i + 1
		}
	}
	return &store.ExamQuality{Score: minScore, Level: examQualityLevel(minScore), Warnings: allWarn, Pages: clean}
}

func (a *API) examVisionCacheBase(uID int64, fileID string) string {
	return filepath.Join(a.cfg.DataDir, "exam_vision", fmt.Sprintf("%d", uID), fileID+"_"+examVisionCacheVer)
}

// processedExamImage 读取或生成缓存后的预处理图片。
func (a *API) processedExamImage(uID int64, fileID string, data []byte) ([]byte, error) {
	base := a.examVisionCacheBase(uID, fileID)
	if b, err := os.ReadFile(base + ".jpg"); err == nil && len(b) > 0 {
		return b, nil
	}
	out, q, err := preprocessExamImage(data)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(base), 0o755); err == nil {
		_ = os.WriteFile(base+".jpg", out, 0o644)
		if qb, jerr := json.Marshal(q); jerr == nil {
			_ = os.WriteFile(base+".json", qb, 0o644)
		}
	}
	return out, nil
}

// handleExamPaperPageImage 返回与模型批改坐标一致的整页图片（优先使用已缓存的预处理结果）。
func (a *API) handleExamPaperPageImage(w http.ResponseWriter, r *http.Request, u store.User) {
	p, err := a.st.GetExamPaper(u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, 404, "试卷不存在")
		return
	}
	pages := p.Pages
	if len(pages) == 0 && p.FileID != "" {
		pages = []store.ExamPage{{FileID: p.FileID, Name: p.FileName}}
	}
	idx, err := strconv.Atoi(r.PathValue("page"))
	if err != nil || idx < 0 || idx >= len(pages) {
		writeErr(w, 404, "页面不存在")
		return
	}
	f, err := a.st.GetFile(u.ID, pages[idx].FileID)
	if err != nil || f.Kind != "image" {
		writeErr(w, 404, "页面图片不存在")
		return
	}
	data, err := os.ReadFile(filepath.Join(a.cfg.DataDir, "files", f.RelPath))
	if err != nil {
		writeErr(w, 404, "读取页面图片失败")
		return
	}
	out := data
	if processed, perr := a.processedExamImage(u.ID, f.ID, data); perr == nil && len(processed) > 0 {
		out = processed
	}
	w.Header().Set("Content-Type", http.DetectContentType(out))
	w.Header().Set("Cache-Control", "private, max-age=600")
	_, _ = w.Write(out)
}

func (a *API) removeExamVisionCache(uID int64, fileID string) {
	if fileID == "" {
		return
	}
	base := a.examVisionCacheBase(uID, fileID)
	_ = os.Remove(base + ".jpg")
	_ = os.Remove(base + ".json")
}

// syncExamQualityFromCache 用预处理阶段写下的质量报告补齐/更新试卷质量（含已纠偏/裁边标记）。
func (a *API) syncExamQualityFromCache(uID int64, p *store.ExamPaper) {
	if p == nil {
		return
	}
	pages := p.Pages
	if len(pages) == 0 && p.FileID != "" {
		pages = []store.ExamPage{{FileID: p.FileID, Name: p.FileName}}
	}
	if len(pages) == 0 {
		return
	}
	out := make([]store.ExamPageQuality, 0, len(pages))
	for i, pg := range pages {
		if strings.ToLower(filepath.Ext(pg.Name)) == ".pdf" {
			continue
		}
		base := a.examVisionCacheBase(uID, pg.FileID)
		if raw, err := os.ReadFile(base + ".json"); err == nil {
			var q store.ExamPageQuality
			if json.Unmarshal(raw, &q) == nil && q.Score > 0 {
				out = append(out, q)
				continue
			}
		}
		if p.Quality != nil && i < len(p.Quality.Pages) && p.Quality.Pages[i].Score > 0 {
			out = append(out, p.Quality.Pages[i])
		}
	}
	if len(out) > 0 {
		p.Quality = aggregateExamQuality(out)
	}
}

// withExamQualityHint 把本页质量与预处理提示放入系统消息，让模型对模糊/反光处保守给分。
func withExamQualityHint(msgs []map[string]any, q *store.ExamQuality) []map[string]any {
	if q == nil || len(msgs) == 0 {
		return msgs
	}
	hints := []string{}
	corrected := false
	for _, pg := range q.Pages {
		if pg.Corrected || pg.Cropped {
			corrected = true
			break
		}
	}
	if corrected {
		hints = append(hints, "图片已由服务端自动做方向/对比度/倾斜校正")
	}
	if len(q.Warnings) > 0 {
		hints = append(hints, "检测到："+strings.Join(q.Warnings, "；"))
	}
	if len(hints) == 0 {
		return msgs
	}
	if s, ok := msgs[0]["content"].(string); ok {
		msgs[0]["content"] = s + "\n\n原图质量提示（系统预处理检测）：" + strings.Join(hints, "。") + "。对确实看不清的作答要保守给分、降低 confidence，并在 reason 里注明。"
	}
	return msgs
}
