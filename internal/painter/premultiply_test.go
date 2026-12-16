package painter

import (
	"bytes"
	"image"
	"image/draw"
	"testing"
)

func TestPremultiplyNRGBA(t *testing.T) {
	// Alternate alpha lanes within each block. Test all byte pairs as
	// well as short, padded and unaligned rows with a scalar tail.
	for _, w := range []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 15, 16, 17, 256, 259} {
		src := image.NewNRGBA(image.Rect(-2, -3, w+5, 260))
		part := src.SubImage(image.Rect(1, 1, w+1, 257)).(*image.NRGBA)
		for y := range 256 {
			for x := range w {
				i := y*part.Stride + x*4
				part.Pix[i], part.Pix[i+1], part.Pix[i+2], part.Pix[i+3] = byte(y), byte(255-y), byte(x+y), byte(x)
			}
		}
		before := bytes.Clone(src.Pix)
		a, b := image.NewRGBA(image.Rect(0, 0, w+9, 263)), image.NewRGBA(image.Rect(0, 0, w+9, 263))
		for i := range a.Pix {
			a.Pix[i], b.Pix[i] = 71, 71
		}
		rect := image.Rect(1, 3, w+1, 259)
		draw.Draw(a, rect, part, part.Rect.Min, draw.Src)
		PremultiplyNRGBA(b.SubImage(rect).(*image.RGBA), part)
		if !bytes.Equal(a.Pix, b.Pix) || !bytes.Equal(src.Pix, before) {
			t.Fatalf("premultiplied bytes or padding changed at width %d", w)
		}
	}
}

func BenchmarkPremultiplyNRGBA(b *testing.B) {
	src := image.NewNRGBA(image.Rect(0, 0, 512, 300))
	dst := image.NewRGBA(src.Rect)
	for i := range src.Pix {
		src.Pix[i] = byte((i * 31) & 0xff)
	}
	for _, tc := range []struct {
		name string
		copy func(*image.RGBA, *image.NRGBA)
	}{
		{"Draw", func(dst *image.RGBA, src *image.NRGBA) { draw.Draw(dst, dst.Rect, src, src.Rect.Min, draw.Src) }},
		{"Upload", PremultiplyNRGBA},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(src.Pix)))
			for b.Loop() {
				tc.copy(dst, src)
			}
		})
	}
}
