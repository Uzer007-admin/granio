package painter

import (
	"bytes"
	"image"
	"testing"
)

func TestOpaquePixels(t *testing.T) {
	for _, w := range []int{0, 1, 2, 7, 8, 9, 15, 16, 17, 31, 32, 33, 65, 257} {
		parent := image.NewNRGBA(image.Rect(-5, -1, w+7, 5))
		view := parent.SubImage(image.Rect(-3, 1, w-3, 4)).(*image.NRGBA)
		for y := range view.Rect.Dy() {
			for x := range w {
				view.Pix[y*view.Stride+x*4+3] = 255
			}
		}
		if !OpaquePixels(view.Pix, view.Stride, view.Rect.Size()) {
			t.Fatalf("width %d: included padding or color bytes", w)
		}
		for y := range view.Rect.Dy() {
			for x := range w {
				i := y*view.Stride + x*4 + 3
				view.Pix[i] = 254
				if OpaquePixels(view.Pix, view.Stride, view.Rect.Size()) {
					t.Fatalf("width %d: missed alpha at %d,%d", w, x, y)
				}
				view.Pix[i] = 255
			}
		}
	}
}

func BenchmarkOpaquePixels(b *testing.B) {
	img := image.NewNRGBA(image.Rect(0, 0, 1440, 900))
	img.Pix = bytes.Repeat([]byte{0, 100, 10, 255}, 1440*900)
	b.Run("Image", func(b *testing.B) {
		for b.Loop() {
			if !img.Opaque() {
				b.Fatal()
			}
		}
	})
	b.Run("Upload", func(b *testing.B) {
		for b.Loop() {
			if !OpaquePixels(img.Pix, img.Stride, img.Rect.Size()) {
				b.Fatal()
			}
		}
	})
}
