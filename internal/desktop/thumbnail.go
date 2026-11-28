package desktop

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	_ "image/png"
	"os"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

func thumbnail(path string) (uri string, width, height int) {
	// A failed/oversized thumbnail never blocks labelling the original file.
	defer func() {
		if recover() != nil {
			uri = ""
		}
	}()
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return
	}
	width, height = cfg.Width, cfg.Height
	if width <= 0 || height <= 0 || int64(width)*int64(height) > 50_000_000 {
		return
	}
	info, err := f.Stat()
	if err != nil || info.Size() > 100<<20 {
		return
	}
	if _, err = f.Seek(0, 0); err != nil {
		return
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return
	}
	w, h := 600, 600*height/width
	if h > 400 {
		h = 400
		w = 400 * width / height
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Src, nil)
	var b bytes.Buffer
	if jpeg.Encode(&b, dst, &jpeg.Options{Quality: 84}) != nil {
		return
	}
	uri = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
	return
}
