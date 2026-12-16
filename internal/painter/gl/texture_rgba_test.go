package gl

import (
	"image"
	"image/color"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTextureRGBAOpaqueAndAlpha(t *testing.T) {
	original := image.NewNRGBA(image.Rect(2, 3, 5, 6))
	for y := 3; y < 6; y++ {
		for x := 2; x < 5; x++ {
			original.SetNRGBA(x, y, color.NRGBA{R: 200, G: uint8(x), B: uint8(y), A: 255})
		}
	}
	sub := original.SubImage(image.Rect(3, 4, 5, 6)).(*image.NRGBA)
	var upload textureUpload
	defer upload.release()
	opaque := upload.rgba(sub)
	require.Same(t, &sub.Pix[0], &opaque.Pix[0])
	require.Equal(t, []byte{200, 3, 4, 255, 200, 4, 4, 255, 200, 3, 5, 255, 200, 4, 5, 255},
		upload.pixels(&opaque))

	sub.SetNRGBA(3, 4, color.NRGBA{R: 200, G: 100, B: 240, A: 128})
	converted := upload.rgba(sub)
	require.Equal(t, image.Rect(0, 0, 2, 2), converted.Rect)
	want := color.RGBAModel.Convert(sub.NRGBAAt(3, 4)).(color.RGBA)
	require.Equal(t, want, converted.RGBAAt(0, 0))
	require.Equal(t, color.RGBA{R: 200, G: 4, B: 5, A: 255}, converted.RGBAAt(1, 1))
}

func TestUploadBufferReuse(t *testing.T) {
	var u textureUpload
	defer u.release()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	data, _, _ := u.prepare(img)
	require.Same(t, &img.Pix[0], &data[0])
	require.Nil(t, u.scratch)
	buf := u.buffer(32, 32)
	for i := range buf.Pix {
		buf.Pix[i] = 255
	}
	img2 := image.NewNRGBA(image.Rect(14, 32, 25, 48))
	data, w, h := u.prepare(img2)
	require.Same(t, buf, u.scratch)
	require.Equal(t, 11, w)
	require.Equal(t, 16, h)
	require.Equal(t, make([]byte, 11*16*4), data)
	large := u.buffer(1024, 1024)
	require.NotSame(t, large, u.scratch)
	u.release()
	require.Nil(t, u.scratch)
}

func BenchmarkTextureUpload(b *testing.B) {
	wide := image.NewRGBA(image.Rect(0, 0, 520, 304))
	for _, sample := range []struct {
		name string
		img  image.Image
	}{
		{"Packed", image.NewRGBA(image.Rect(0, 0, 512, 300))},
		{"Stride", wide.SubImage(image.Rect(3, 2, 515, 302))},
		{"Alpha", image.NewNRGBA(image.Rect(0, 0, 512, 300))},
	} {
		b.Run(sample.name, func(b *testing.B) {
			b.ReportAllocs()
			var u textureUpload
			u.prepare(sample.img)
			u.release()
			for b.Loop() {
				u.prepare(sample.img)
				u.release()
			}
		})
	}
}
