package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
)

// Read only the header before allocating pixels. Go's PNG decoder otherwise
// accepts APNG as a still image, so inspect chunk types, not substrings in IDAT.
func normalizeSkin(data []byte, model string) ([]byte, string) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "skin_png"
	}
	if cfg.Width != 64 || (cfg.Height != 32 && cfg.Height != 64) {
		return nil, "skin_size"
	}
	if model != "classic" && (model != "slim" || cfg.Height == 32) {
		return nil, "skin_model"
	}
	for chunks := data[8:]; len(chunks) > 0; {
		if len(chunks) < 12 || uint64(binary.BigEndian.Uint32(chunks)) > uint64(len(chunks)-12) {
			return nil, "skin_png"
		}
		size := 12 + int(binary.BigEndian.Uint32(chunks))
		switch string(chunks[4:8]) {
		case "acTL", "fcTL", "fdAT":
			return nil, "skin_animated"
		case "IEND":
			if size != len(chunks) {
				return nil, "skin_png"
			}
		}
		chunks = chunks[size:]
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "skin_png"
	}
	arm := 4
	if model == "slim" {
		arm = 3
	}
	// Each UV net consists of two caps and a strip of four sides.
	type box struct{ x, y, w, h, d int }
	base := []box{{0, 0, 8, 8, 8}, {16, 16, 8, 12, 4}, {0, 16, 4, 12, 4}, {40, 16, arm, 12, 4}}
	overlay := []box{{32, 0, 8, 8, 8}}
	if cfg.Height == 64 {
		base = append(base, box{16, 48, 4, 12, 4}, box{32, 48, arm, 12, 4})
		overlay = append(overlay, box{16, 32, 8, 12, 4}, box{0, 32, 4, 12, 4}, box{40, 32, arm, 12, 4}, box{0, 48, 4, 12, 4}, box{48, 48, arm, 12, 4})
	}
	dst := image.NewNRGBA(src.Bounds())
	first := color.NRGBAModel.Convert(src.At(8, 0)).(color.NRGBA)
	blank := true
	for i, b := range append(base, overlay...) {
		caps := image.Rect(b.x+b.d, b.y, b.x+b.d+2*b.w, b.y+b.d)
		sides := image.Rect(b.x, b.y+b.d, b.x+2*(b.w+b.d), b.y+b.d+b.h)
		for _, r := range []image.Rectangle{caps, sides} {
			for y := r.Min.Y; y < r.Max.Y; y++ {
				for x := r.Min.X; x < r.Max.X; x++ {
					c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
					if i < len(base) {
						if c.A != 255 {
							return nil, "skin_base"
						}
						blank = blank && c == first
					}
					if c.A != 0 { // Discard invisible RGB as well as pixels outside UVs.
						dst.SetNRGBA(x, y, c)
					}
				}
			}
		}
	}
	if blank {
		return nil, "skin_blank"
	}
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, "skin_png"
	}
	return out.Bytes(), ""
}
