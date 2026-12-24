package jellyfin

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

var (
	libraryPNGOnce sync.Once
	libraryPNGData []byte
	itemPNGOnce    sync.Once
	itemPNGData    []byte
	personPNGOnce  sync.Once
	personPNGData  []byte
)

func libraryFallbackPNG() []byte {
	libraryPNGOnce.Do(func() {
		libraryPNGData = buildCardPNG(600, 400, true)
	})
	return libraryPNGData
}

func itemFallbackPNG() []byte {
	itemPNGOnce.Do(func() {
		itemPNGData = buildCardPNG(400, 600, false)
	})
	return itemPNGData
}

func personFallbackPNG() []byte {
	personPNGOnce.Do(func() {
		personPNGData = buildAvatarPNG(300)
	})
	return personPNGData
}

func buildCardPNG(width, height int, withMediaBars bool) []byte {
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	bg := color.RGBA{R: 20, G: 25, B: 36, A: 255}
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)

	marginX := width / 12
	marginY := height / 10
	frameRect := image.Rect(marginX, marginY, width-marginX, height-marginY)
	frameColor := color.RGBA{R: 32, G: 41, B: 58, A: 255}
	borderColor := color.RGBA{R: 58, G: 74, B: 102, A: 255}
	draw.Draw(canvas, frameRect, &image.Uniform{C: borderColor}, image.Point{}, draw.Src)
	innerRect := image.Rect(frameRect.Min.X+3, frameRect.Min.Y+3, frameRect.Max.X-3, frameRect.Max.Y-3)
	draw.Draw(canvas, innerRect, &image.Uniform{C: frameColor}, image.Point{}, draw.Src)

	if withMediaBars {
		barColor := color.RGBA{R: 48, G: 60, B: 84, A: 255}
		barH := height / 18
		bar1 := image.Rect(innerRect.Min.X+28, innerRect.Max.Y-barH*3, innerRect.Max.X-width/4, innerRect.Max.Y-barH*2-6)
		bar2 := image.Rect(innerRect.Min.X+28, innerRect.Max.Y-barH*2, innerRect.Max.X-width/2, innerRect.Max.Y-barH-6)
		draw.Draw(canvas, bar1, &image.Uniform{C: barColor}, image.Point{}, draw.Src)
		draw.Draw(canvas, bar2, &image.Uniform{C: barColor}, image.Point{}, draw.Src)
	}

	cx := width / 2
	cy := height / 2
	if withMediaBars {
		cy = height*45/100
	}
	badgeR := width / 9
	if height < width {
		badgeR = height / 6
	}
	fillCircle(canvas, cx, cy, badgeR, color.RGBA{R: 59, G: 130, B: 246, A: 255})
	fillTriangleRight(canvas, cx-badgeR/4, cy-badgeR*2/5, cx-badgeR/4, cy+badgeR*2/5, cx+badgeR/2, cy, color.RGBA{R: 248, G: 250, B: 252, A: 255})

	var buf bytes.Buffer
	_ = png.Encode(&buf, canvas)
	return buf.Bytes()
}

func buildAvatarPNG(size int) []byte {
	canvas := image.NewRGBA(image.Rect(0, 0, size, size))
	bg := color.RGBA{R: 24, G: 31, B: 44, A: 255}
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)

	cx := size / 2
	fillCircle(canvas, cx, cx, size*42/100, color.RGBA{R: 41, G: 52, B: 74, A: 255})
	fillCircle(canvas, cx, size*37/100, size*15/100, color.RGBA{R: 148, G: 163, B: 184, A: 255})
	fillCircle(canvas, cx, size*78/100, size*26/100, color.RGBA{R: 148, G: 163, B: 184, A: 255})

	var buf bytes.Buffer
	_ = png.Encode(&buf, canvas)
	return buf.Bytes()
}

func fillCircle(img *image.RGBA, cx, cy, r int, c color.RGBA) {
	r2 := r * r
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			dx := x - cx
			dy := y - cy
			if dx*dx+dy*dy <= r2 && image.Pt(x, y).In(img.Bounds()) {
				img.SetRGBA(x, y, c)
			}
		}
	}
}

func fillTriangleRight(img *image.RGBA, x1, y1, x2, y2, x3, y3 int, c color.RGBA) {
	if y1 > y2 {
		y1, y2 = y2, y1
	}
	if y2 <= y1 {
		return
	}
	for y := y1; y <= y2; y++ {
		var progress float64
		if y <= y3 && y3 > y1 {
			progress = float64(y-y1) / float64(y3-y1)
		} else if y > y3 && y2 > y3 {
			progress = float64(y2-y) / float64(y2-y3)
		} else if y == y3 {
			progress = 1
		}
		maxX := x1 + int(float64(x3-x1)*progress)
		for x := x1; x <= maxX; x++ {
			if image.Pt(x, y).In(img.Bounds()) {
				img.SetRGBA(x, y, c)
			}
		}
	}
}

func isRasterImageMime(mimeType string) bool {
	base := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	if base == "" || !strings.HasPrefix(base, "image/") {
		return false
	}
	return base != "image/svg+xml"
}

func writeImageBytes(w http.ResponseWriter, r *http.Request, mimeType string, data []byte) {
	if !isRasterImageMime(mimeType) {
		mimeType = http.DetectContentType(data)
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
	w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
