package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
)

func skinFixture(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestSkinNormalization(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	check := func(model, want string) []byte {
		t.Helper()
		out, code := normalizeSkin(skinFixture(t, img), model)
		if code != want {
			t.Fatalf("%s: got %q, want %q", model, code, want)
		}
		return out
	}
	check("classic", "skin_blank")
	img.Set(8, 0, color.Black)
	normal := check("classic", "")
	img.Set(0, 0, color.Black) // Outside every UV face.
	if !bytes.Equal(normal, check("classic", "")) {
		t.Fatal("unused pixel changed normalized bytes")
	}
	img.Set(55, 24, color.Transparent)
	check("classic", "skin_base")
	check("slim", "")
	img.Set(55, 24, color.White)
	img = img.SubImage(image.Rect(0, 0, 64, 32)).(*image.NRGBA)
	check("classic", "")
	check("slim", "skin_model")
	if _, code := normalizeSkin(append(normal, 0), "classic"); code != "skin_png" {
		t.Fatal("accepted trailing data")
	}
	img = image.NewNRGBA(image.Rect(0, 0, 64, 63))
	check("classic", "skin_size")
}
