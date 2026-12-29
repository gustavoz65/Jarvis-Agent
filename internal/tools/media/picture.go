package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/bmp"
	scale "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

const (
	maxPixels = 50_000_000 // decoding costs memory by the pixel, whatever the size of the file
	maxSide   = 1536
	maxInline = 180_000 // what the hosted endpoints take inside a request
)

func decode(raw []byte) (image.Image, error) {
	info, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, tools.Failf(tools.KindInvalidArguments, "this is not a PNG, JPEG, GIF, WebP or BMP picture")
	}
	if info.Width <= 0 || info.Height <= 0 || info.Width > maxPixels/info.Height {
		return nil, tools.Failf(tools.KindInvalidArguments, "the picture has %d×%d pixels, which is too much", info.Width, info.Height)
	}
	picture, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, tools.Failf(tools.KindInvalidArguments, "the picture is damaged: %v", err)
	}
	return picture, nil
}

// prepare returns a small JPEG of a picture. Drawing it again also leaves behind what the file says
// about the place, the camera and its owner.
func prepare(raw []byte) ([]byte, error) {
	picture, err := decode(raw)
	if err != nil {
		return nil, err
	}
	picture = upright(picture, orientation(raw))
	for side := maxSide; ; side = side * 3 / 4 {
		b := picture.Bounds()
		w, h := b.Dx(), b.Dy()
		if long := max(w, h); long > side {
			w, h = max(1, w*side/long), max(1, h*side/long)
		}
		small := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(small, small.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src) // JPEG has no transparency
		scale.CatmullRom.Scale(small, small.Bounds(), picture, b, draw.Over, nil)
		for _, quality := range []int{88, 70} {
			var out bytes.Buffer
			if err := jpeg.Encode(&out, small, &jpeg.Options{Quality: quality}); err != nil {
				return nil, err
			}
			if out.Len() <= maxInline || side < 200 {
				return out.Bytes(), nil
			}
		}
	}
}

// orientation reads from a JPEG how the camera was held, from 1 to 8. Phones store the pixels as the
// sensor saw them.
func orientation(raw []byte) int {
	if len(raw) < 4 || raw[0] != 0xFF || raw[1] != 0xD8 {
		return 1
	}
	for p := 2; p+4 <= len(raw) && raw[p] == 0xFF && raw[p+1] != 0xDA; {
		size := int(binary.BigEndian.Uint16(raw[p+2:]))
		end := p + 2 + size
		if size < 2 || end > len(raw) {
			break
		}
		if body := raw[p+4 : end]; raw[p+1] == 0xE1 && bytes.HasPrefix(body, []byte("Exif\x00\x00")) {
			return tiffOrientation(body[6:])
		}
		p = end
	}
	return 1
}

func tiffOrientation(b []byte) int {
	if len(b) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if b[0] == 'I' {
		order = binary.LittleEndian
	}
	at := int(order.Uint32(b[4:]))
	if at < 8 || at+2 > len(b) {
		return 1
	}
	entries := int(order.Uint16(b[at:]))
	for i := range entries {
		e := at + 2 + i*12
		if e+12 > len(b) {
			break
		}
		if v := int(order.Uint16(b[e+8:])); order.Uint16(b[e:]) == 0x0112 && v >= 1 && v <= 8 {
			return v
		}
	}
	return 1
}

// upright turns and mirrors a picture so that its top is up.
func upright(p image.Image, orientation int) image.Image {
	if orientation == 1 {
		return p
	}
	b := p.Bounds()
	w, h := b.Dx(), b.Dy()
	from := map[int]func(x, y int) (int, int){ // where each pixel of the result comes from
		2: func(x, y int) (int, int) { return w - 1 - x, y },
		3: func(x, y int) (int, int) { return w - 1 - x, h - 1 - y },
		4: func(x, y int) (int, int) { return x, h - 1 - y },
		5: func(x, y int) (int, int) { return y, x },
		6: func(x, y int) (int, int) { return y, h - 1 - x },
		7: func(x, y int) (int, int) { return w - 1 - y, h - 1 - x },
		8: func(x, y int) (int, int) { return w - 1 - y, x },
	}[orientation]
	size := image.Rect(0, 0, w, h)
	if orientation >= 5 {
		size = image.Rect(0, 0, h, w)
	}
	out := image.NewRGBA(size)
	for y := range size.Dy() {
		for x := range size.Dx() {
			sx, sy := from(x, y)
			out.Set(x, y, p.At(b.Min.X+sx, b.Min.Y+sy))
		}
	}
	return out
}
