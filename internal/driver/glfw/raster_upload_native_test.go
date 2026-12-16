//go:build !no_glfw && !ci && !mobile && !wasm && !test_web_driver

package glfw

import (
	"bytes"
	"image"
	"image/draw"
	"testing"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/stretchr/testify/require"
)

// Compare incremental uploads on the real context with an independent, newly
// defined packed RGBA texture. Both travel through the same scaling shader.
func TestNativeRasterRowUploads(t *testing.T) {
	w := createWindowWithResizeCallback("Raster updates")
	defer w.Close()
	ref := createWindowWithResizeCallback("Raster reference")
	defer ref.Close()
	for _, win := range []*safeWindow{w, ref} {
		win.SetPadded(false)
		win.Resize(granio.NewSize(256, 130))
	}
	var src *image.NRGBA
	var software bool
	runOnMain(func() { software = w.softwareRendering() })
	r := canvas.NewRaster(func(int, int) image.Image { return src })
	r.ScaleMode = canvas.ImageScalePixels
	capture := func(win *safeWindow) []byte {
		img, err := win.glCanvasCaptureForTest()
		require.NoError(t, err)
		out := image.NewRGBA(img.Bounds())
		draw.Draw(out, out.Rect, img, img.Bounds().Min, draw.Src)
		return out.Pix
	}
	// 1024 x 520 ends with eight rows after a 2 MiB staging buffer.
	for _, scale := range []int{1, 4} {
		bounds := image.Rect(0, 0, 256*scale, 130*scale)
		src = image.NewNRGBA(bounds.Inset(-2)).SubImage(bounds).(*image.NRGBA)
		if scale == 1 {
			w.SetContent(r)
		}
		var last []byte
		for i, y := range []int{0, 41, 129, 0, 127, 128, 129, 7, 7} {
			left, right := 0, bounds.Dx()
			if y == 7 {
				// Once the mirror is live, edit off-centre pixels only.
				// At scale one this exercises a nonzero upload X offset.
				left, right = 19*scale, 72*scale
			}
			for row := y * scale; row < (y+1)*scale; row++ {
				for x := left; x < right; x++ {
					p := src.Pix[row*src.Stride+4*x:]
					p[0], p[1], p[2], p[3] = byte((120+i*15)&0xff), byte(x&0xff), byte(y&0xff), byte((120+i*17)&0xff)
				}
			}
			runOnMain(func() { w.canvas.Refresh(r) })
			got := capture(w)
			var packed draw.Image
			if software {
				// CPU blending uses straight alpha at higher precision. A
				// round trip through 8-bit premultiplied channels loses bits.
				packed = image.NewNRGBA(bounds)
			} else {
				packed = image.NewRGBA(bounds)
			}
			draw.Draw(packed, bounds, src, bounds.Min, draw.Src)
			fresh := canvas.NewRaster(func(int, int) image.Image { return packed })
			fresh.ScaleMode = canvas.ImageScalePixels
			ref.SetContent(fresh)
			want := capture(ref)
			require.False(t, bytes.Equal(last, want), "reference unchanged at scale %d, row %d", scale, y)
			require.True(t, bytes.Equal(got, want), "stale pixels at scale %d, row %d", scale, y)
			last = want
		}
	}
}
