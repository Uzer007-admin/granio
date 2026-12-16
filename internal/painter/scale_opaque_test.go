package painter_test

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"github.com/Uzer007-admin/granio/v3/internal/painter"
	"golang.org/x/image/draw"
)

func TestScaleOpaqueRows(t *testing.T) {
	for _, sz := range [][4]int{{800, 520, 792, 512}, {1024, 512, 512, 256}, {367, 256, 514, 267}, {512, 599, 512, 300}, {1, 1, 512, 256}, {1025, 512, 512, 256}} {
		sw, sh, dw, dh := sz[0], sz[1], sz[2], sz[3]
		src := image.NewRGBA(image.Rect(-17, 5, sw+23, sh+19))
		crop := src.SubImage(image.Rect(-5, 9, sw-5, sh+9)).(*image.RGBA)
		for y := range sh {
			for x := range sw {
				crop.SetRGBA(x-5, y+9, color.RGBA{R: uint8((x * y) & 0xff), G: uint8((71*x - y) & 0xff), B: uint8(((x + y) % 2 * 255) & 0xff), A: 255})
			}
		}
		nr := &image.NRGBA{Pix: crop.Pix, Stride: crop.Stride, Rect: crop.Rect}
		for _, in := range []image.Image{crop, nr} {
			outer := image.Rect(-2, -3, dw+8, dh+7)
			bounds := image.Rect(2, -1, dw+2, dh-1)
			got, want := image.NewNRGBA(outer), image.NewNRGBA(outer)
			for i := range got.Pix {
				got.Pix[i] = 63
				want.Pix[i] = 63
			}
			painter.ScaleImageSmooth(got.SubImage(bounds).(*image.NRGBA), in)
			draw.CatmullRom.Scale(want, bounds, in, in.Bounds(), draw.Over, nil)
			if !bytes.Equal(want.Pix, got.Pix) {
				for k, b := range want.Pix {
					if b != got.Pix[k] {
						t.Fatalf("%T %v byte %d: want %d got %d", in, sz, k, b, got.Pix[k])
					}
				}
			}
		}
	}
}

func BenchmarkScaleOpaquePreview(b *testing.B) {
	src := image.NewRGBA(image.Rect(0, 0, 800, 520))
	for i := 3; i < len(src.Pix); i += 4 {
		src.Pix[i] = 255
	}
	dst := image.NewNRGBA(image.Rect(0, 0, 792, 512))
	b.Run("reference", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
		}
	})
	b.Run("preview", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			painter.ScaleImageSmooth(dst, src)
		}
	})
}
