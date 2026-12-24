package api

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"math"
	"testing"
)

func makeSyntheticExamPage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 250, 250, 250, 255
	}
	fill := func(x0, y0, x1, y1 int, c uint8) {
		for y := y0; y < y1 && y < h; y++ {
			for x := x0; x < x1 && x < w; x++ {
				if x < 0 || y < 0 {
					continue
				}
				i := y*img.Stride + x*4
				img.Pix[i], img.Pix[i+1], img.Pix[i+2] = c, c, c
			}
		}
	}
	// 顶部标题栏 + 多行模拟文字（长短不一的黑色横条）
	fill(w/6, h/12, w*5/6, h/12+24, 25)
	rows := 12
	for r := 0; r < rows; r++ {
		y := h/7 + r*(h/16)
		if y+14 >= h {
			break
		}
		xEnd := w*3/4 + (r%3)*(w/20)
		fill(w/7, y, xEnd, y+14, 30)
		if r%4 == 0 {
			fill(w/7, y+26, w/7+w/3, y+36, 55)
		}
	}
	// 黑色外框（模拟答题卡边框）
	fill(w/12, h/24, w-w/12, h/24+8, 20)
	fill(w/12, h-h/24-8, w-w/12, h-h/24, 20)
	fill(w/12, h/24, w/12+8, h-h/24, 20)
	fill(w-w/12-8, h/24, w-w/12, h-h/24, 20)
	return img
}

func encodeTestJPEG(t *testing.T, img image.Image, quality int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatalf("jpeg encode: %v", err)
	}
	return buf.Bytes()
}

func boxBlurExamImage(src *image.RGBA, r int) *image.RGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	tmp := image.NewRGBA(src.Bounds())
	dst := image.NewRGBA(src.Bounds())
	avg := func(m *image.RGBA, x, y int) uint8 {
		sum, n := 0, 0
		for dy := -r; dy <= r; dy++ {
			for dx := -r; dx <= r; dx++ {
				xx, yy := x+dx, y+dy
				if xx < 0 || yy < 0 || xx >= w || yy >= h {
					continue
				}
				sum += int(m.Pix[yy*m.Stride+xx*4])
				n++
			}
		}
		return uint8(sum / n)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := avg(src, x, y)
			i := y*tmp.Stride + x*4
			tmp.Pix[i], tmp.Pix[i+1], tmp.Pix[i+2], tmp.Pix[i+3] = v, v, v, 255
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := avg(tmp, x, y)
			i := y*dst.Stride + x*4
			dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = v, v, v, 255
		}
	}
	return dst
}

func TestExamVisionSharpImageQualityAndPreprocess(t *testing.T) {
	img := makeSyntheticExamPage(1400, 1800)
	q, err := analyzeExamImageQuality(encodeTestJPEG(t, img, 92))
	if err != nil {
		t.Fatalf("analyze sharp image: %v", err)
	}
	if q.Level != "good" || q.Score < 85 {
		t.Fatalf("sharp image should be good, got %+v", q)
	}
	if len(q.Warnings) != 0 {
		t.Fatalf("sharp clean image should have no warning, got %v (blur=%.1f contrast=%.1f skew=%.1f)", q.Warnings, q.Blur, q.Contrast, q.Skew)
	}
	out, pq, err := preprocessExamImage(encodeTestJPEG(t, img, 92))
	if err != nil {
		t.Fatalf("preprocess: %v", err)
	}
	if len(out) == 0 || len(out) > 3<<20 {
		t.Fatalf("processed jpeg size unexpected: %d", len(out))
	}
	dec, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("processed output not valid jpeg: %v", err)
	}
	if dec.Bounds().Dx() > examVisionMaxSide || dec.Bounds().Dy() > examVisionMaxSide {
		t.Fatalf("processed image too large: %dx%d", dec.Bounds().Dx(), dec.Bounds().Dy())
	}
	if pq.Score < 80 {
		t.Fatalf("preprocessed quality dropped: %+v", pq)
	}
}

func TestExamVisionSkewDetectionAndCorrection(t *testing.T) {
	img := makeSyntheticExamPage(1200, 1500)
	skewed := rotateExamImage(img, 6)
	raw := encodeTestJPEG(t, skewed, 92)
	q, err := analyzeExamImageQuality(raw)
	if err != nil {
		t.Fatalf("analyze skewed: %v", err)
	}
	if math.Abs(q.Skew-(-6)) > 1.6 {
		t.Fatalf("expected detected skew about -6 (correction angle), got %.2f", q.Skew)
	}
	out, pq, err := preprocessExamImage(raw)
	if err != nil {
		t.Fatalf("preprocess skewed: %v", err)
	}
	if !pq.Corrected {
		t.Fatalf("expected Corrected=true, got %+v", pq)
	}
	dec, _ := jpeg.Decode(bytes.NewReader(out))
	remaining := estimateExamSkew(examGray(toRGBA(dec)), dec.Bounds().Dx(), dec.Bounds().Dy())
	// 校正后残余倾斜应明显变小
	decRGBA := scaleToMaxSide(toRGBA(dec), 480)
	remaining = estimateExamSkew(examGray(decRGBA), decRGBA.Rect.Dx(), decRGBA.Rect.Dy())
	if math.Abs(remaining) > 2.0 {
		t.Fatalf("skew not corrected, remaining %.2f (before %.2f)", remaining, q.Skew)
	}
}

func TestExamVisionBlurryAndDarkWarnings(t *testing.T) {
	sharp := makeSyntheticExamPage(1200, 1500)
	blurred := boxBlurExamImage(sharp, 7)
	q, err := analyzeExamImageQuality(encodeTestJPEG(t, blurred, 85))
	if err != nil {
		t.Fatalf("analyze blurred: %v", err)
	}
	joined := ""
	for _, w := range q.Warnings {
		joined += w
	}
	if q.Score >= 85 {
		t.Fatalf("blurred image should score lower, got %+v", q)
	}
	if !bytes.Contains([]byte(joined), []byte("模糊")) && !bytes.Contains([]byte(joined), []byte("清晰度一般")) {
		t.Fatalf("blurred image should warn blur, got %v (blur=%.1f)", q.Warnings, q.Blur)
	}
	// 偏暗图片
	dark := image.NewRGBA(sharp.Bounds())
	for y := 0; y < sharp.Rect.Dy(); y++ {
		for x := 0; x < sharp.Rect.Dx(); x++ {
			si := y*sharp.Stride + x*4
			di := y*dark.Stride + x*4
			for c := 0; c < 3; c++ {
				dark.Pix[di+c] = uint8(int(sharp.Pix[si+c]) * 35 / 100)
			}
			dark.Pix[di+3] = 255
		}
	}
	qd, err := analyzeExamImageQuality(encodeTestJPEG(t, dark, 85))
	if err != nil {
		t.Fatalf("analyze dark: %v", err)
	}
	foundDark := false
	for _, w := range qd.Warnings {
		if bytes.Contains([]byte(w), []byte("偏暗")) {
			foundDark = true
		}
	}
	if !foundDark {
		t.Fatalf("dark image should warn low light, got %v brightness=%.1f", qd.Warnings, qd.Brightness)
	}
}

func TestExamVisionOrientationAndAutoCrop(t *testing.T) {
	// orientation 6（顺时针 90°）应把 4x2 宽图转为 2x4 竖图
	src := image.NewRGBA(image.Rect(0, 0, 4, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 4; x++ {
			i := y*src.Stride + x*4
			src.Pix[i], src.Pix[i+3] = uint8(x*50+20+y*10), 255
		}
	}
	// 编码成 JPEG 后插入 EXIF orientation=6，验证自动方向校正（4x2 宽图转为 2x4 竖图）
	raw := encodeTestJPEG(t, src, 90)
	var tiff bytes.Buffer
	tiff.WriteString("II")
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(42))
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(8))
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(1))
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(0x0112))
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(3))
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(1))
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(6))
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(0))
	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	segLen := len(payload) + 2
	var jpg bytes.Buffer
	jpg.Write(raw[:2])
	jpg.Write([]byte{0xFF, 0xE1, byte(segLen >> 8), byte(segLen)})
	jpg.Write(payload)
	jpg.Write(raw[2:])
	dst, err := decodeExamImage(jpg.Bytes())
	if err != nil {
		t.Fatalf("decode oriented jpeg: %v", err)
	}
	if dst.Rect.Dx() != 2 || dst.Rect.Dy() != 4 {
		t.Fatalf("orientation 6 dims want 2x4, got %dx%d", dst.Rect.Dx(), dst.Rect.Dy())
	}

	// 白底中央内容图应被裁掉大部分留白
	canvas := image.NewRGBA(image.Rect(0, 0, 1200, 1500))
	for i := 0; i < len(canvas.Pix); i += 4 {
		canvas.Pix[i], canvas.Pix[i+1], canvas.Pix[i+2], canvas.Pix[i+3] = 252, 252, 252, 255
	}
	for y := 300; y < 1100; y++ {
		for x := 260; x < 940; x++ {
			if (x/24+y/24)%2 == 0 {
				i := y*canvas.Stride + x*4
				canvas.Pix[i], canvas.Pix[i+1], canvas.Pix[i+2] = 30, 30, 30
			}
		}
	}
	cropped, ok := autoCropExamImage(canvas)
	if !ok {
		t.Fatalf("expected auto crop to trigger")
	}
	if cropped.Rect.Dx() >= 1100 || cropped.Rect.Dy() >= 1400 {
		t.Fatalf("crop did not trim enough: %dx%d", cropped.Rect.Dx(), cropped.Rect.Dy())
	}
	if cropped.Rect.Dx() < 650 || cropped.Rect.Dy() < 750 {
		t.Fatalf("crop removed content: %dx%d", cropped.Rect.Dx(), cropped.Rect.Dy())
	}
}

func TestExamVisionPureWhitePaperNotFlaggedAsGlare(t *testing.T) {
	// 常见场景：扫描件或光线充足的答题卡底接近纯白（RGB 255），黑字清晰。
	// 这类图片高亮像素占比必然很高，但不应被误报为“反光或过曝”。
	img := makeSyntheticExamPage(1400, 1800)
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i] >= 240 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2] = 255, 255, 255
		}
	}
	q, err := analyzeExamImageQuality(encodeTestJPEG(t, img, 92))
	if err != nil {
		t.Fatalf("analyze pure white paper: %v", err)
	}
	for _, w := range q.Warnings {
		if bytes.Contains([]byte(w), []byte("反光")) || bytes.Contains([]byte(w), []byte("过曝")) || bytes.Contains([]byte(w), []byte("偏白")) {
			t.Fatalf("pure white clean paper should not be flagged as overexposed, got %v (contrast=%.1f)", q.Warnings, q.Contrast)
		}
	}
	if q.Score < 85 {
		t.Fatalf("pure white clean paper should still score good, got %+v", q)
	}
	// 被强光冲淡的低对比白底图仍需给出提示。
	wash := image.NewRGBA(img.Bounds())
	for i := 0; i < len(wash.Pix); i += 4 {
		wash.Pix[i], wash.Pix[i+1], wash.Pix[i+2], wash.Pix[i+3] = 247, 247, 247, 255
	}
	qw, err := analyzeExamImageQuality(encodeTestJPEG(t, wash, 92))
	if err != nil {
		t.Fatalf("analyze washed image: %v", err)
	}
	if qw.Score >= 90 {
		t.Fatalf("washed-out blank page should score lower, got %+v", qw)
	}
}
