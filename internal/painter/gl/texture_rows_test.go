//go:build !wasm && !test_web_driver && !android && !ios && !mobile

package gl

import (
	"bytes"
	"image"
	"image/draw"
	"testing"

	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/internal/cache"
	"github.com/stretchr/testify/require"
)

// Reconstruct storage as a GL driver would. Saving the upload slice itself
// would miss incorrect offsets and the subsequent reuse of the staging area.
type rowRecorder struct {
	samplerCounter
	t      *testing.T
	pixels *image.RGBA
	writes []image.Rectangle
}

func (c *rowRecorder) TexImage2D(_ uint32, _, w, h int, _, _ uint32, data []byte) {
	c.pixels = image.NewRGBA(image.Rect(0, 0, w, h))
	if data != nil {
		require.Len(c.t, data, len(c.pixels.Pix))
		copy(c.pixels.Pix, data)
	}
}

func (c *rowRecorder) TexSubImage2D(_ uint32, _, x, y, w, h int, _, _ uint32, data []byte) {
	rect := image.Rect(x, y, x+w, y+h)
	require.True(c.t, rect.In(c.pixels.Rect))
	require.Len(c.t, data, 4*w*h)
	c.writes = append(c.writes, rect)
	draw.Draw(c.pixels, rect, &image.RGBA{Pix: data, Stride: 4 * w, Rect: rect}, rect.Min, draw.Src)
}

func (c *rowRecorder) check(img image.Image, writes ...image.Rectangle) {
	c.t.Helper()
	want := image.NewRGBA(img.Bounds().Sub(img.Bounds().Min))
	draw.Draw(want, want.Rect, img, img.Bounds().Min, draw.Src)
	if c.pixels.Rect != want.Rect || !bytes.Equal(c.pixels.Pix, want.Pix) {
		c.t.Fatalf("texture %v differs from %T %v after writes %v", c.pixels.Rect, img, img.Bounds(), c.writes)
	}
	require.Equal(c.t, writes, c.writes)
	c.writes = nil
}

func TestRasterRowUpdates(t *testing.T) {
	ctx := &rowRecorder{t: t}
	p := &painter{ctx: ctx, pixScale: 1}
	const w, h = 37, 11
	full := image.Rect(0, 0, w, h)
	parent := image.NewNRGBA(image.Rect(-5, -1, w+7, h+2))
	img := parent.SubImage(image.Rect(-2, 1, w-2, h+1)).(*image.NRGBA)
	for i := range img.Pix {
		img.Pix[i] = byte(7 * i)
	}
	var source image.Image = img
	r := canvas.NewRaster(func(int, int) image.Image { return source })
	defer p.Free(r)
	refresh := func(writes ...image.Rectangle) {
		p.InvalidateRaster(r)
		p.rasterTexture(r)
		ctx.check(source, writes...)
	}
	refresh()
	refresh(full)
	before := cache.ObjectTextureStamp(r)
	img.Pix[w*4]++ // only padding
	refresh()
	require.True(t, before != cache.ObjectTextureStamp(r))
	for _, y := range []int{h - 1, 0, 4, 4} {
		i := y*img.Stride + (w-1)*4
		img.Pix[i]++
		img.Pix[i+3] ^= 255
		old := bytes.Clone(img.Pix)
		refresh(image.Rect(w-1, y, w, y+1))
		require.Equal(t, old, img.Pix)
	}
	img.Pix[3*img.Stride]++
	img.Pix[8*img.Stride+3]++
	refresh(image.Rect(0, 3, w, 9))
	packed := image.NewNRGBA(full)
	draw.Draw(packed, full, img, img.Rect.Min, draw.Src)
	source = packed
	refresh()
	source = &image.RGBA{Pix: packed.Pix, Stride: packed.Stride, Rect: full}
	refresh(full) // same bytes, different alpha convention
	packed.Pix[packed.Stride*6]++
	refresh(image.Rect(0, 6, 1, 7))
	source = image.NewGray(full)
	refresh(full)
	source = packed
	refresh(full)
	r.ScaleMode = canvas.ImageScalePixels
	refresh()
	refresh(full)
	source = image.NewNRGBA(image.Rect(0, 0, h, w))
	refresh()
	refresh(image.Rect(0, 0, h, w))
}

func TestRasterRowOwnership(t *testing.T) {
	ctx := &rowRecorder{t: t}
	p := &painter{ctx: ctx, pixScale: 1}
	full := image.Rect(0, 0, 71, 35)
	img := image.NewRGBA(full)
	gen := func(int, int) image.Image { return img }
	r, s := canvas.NewRaster(gen), canvas.NewRaster(gen)
	defer p.Free(r)
	defer p.Free(s)
	p.rasterTexture(r)
	p.rasterTexture(s)
	for _, obj := range []*canvas.Raster{r, s, r} {
		p.InvalidateRaster(obj)
		p.rasterTexture(obj)
		ctx.check(img, full)
	}
	p.Free(r)
	require.Nil(t, p.rasterUpload.owner)
	p.rasterTexture(r)
	ctx.check(img)
	p.InvalidateRaster(r)
	p.rasterTexture(r)
	ctx.check(img, full)
	cache.DeleteTexture(r)
	img.Pix[0]++
	p.rasterTexture(r)
	ctx.check(img)
	img.Pix[0]--
	p.InvalidateRaster(r)
	p.rasterTexture(r)
	ctx.check(img, full)
}

func TestTextureUploadBands(t *testing.T) {
	const w = 1024
	const rows = maxUploadBuffer / (w * 4)
	const h = 2*rows + 1
	full := image.Rect(0, 0, w, h)
	parent := image.Rect(-2, 0, w+3, h)
	for _, src := range []image.Image{
		image.NewNRGBA(parent).SubImage(full),
		image.NewRGBA(parent).SubImage(full),
		image.NewNRGBA(full),
	} {
		ctx := &rowRecorder{t: t}
		p := &painter{ctx: ctx, pixScale: 1}
		raw := sourceRows(src)
		for i := range raw.pix {
			raw.pix[i] = byte(i / 11)
		}
		bands := []image.Rectangle{image.Rect(0, 0, w, rows), image.Rect(0, rows, w, rows*2), image.Rect(0, rows*2, w, h)}
		p.imgToTexture(src, canvas.ImageScaleSmooth)
		ctx.check(src, bands...)
		r := canvas.NewRaster(func(int, int) image.Image { return src })
		p.rasterTexture(r)
		ctx.check(src, bands...)
		for i := range 2 {
			raw.pix[(h-1)*raw.stride+3] = byte(20 + i)
			p.InvalidateRaster(r)
			p.rasterTexture(r)
			ctx.check(src, bands...)
			require.LessOrEqual(t, cap(p.rasterUpload.scratch.Pix), maxUploadBuffer)
		}
		p.Free(r)
	}
}

func TestDistantRasterEdits(t *testing.T) {
	const w, h = 512, 300
	full := image.Rect(0, 0, w, h)
	for _, img := range []image.Image{
		image.NewRGBA(full),
		image.NewRGBA(full.Inset(-2)).SubImage(full),
		image.NewNRGBA(full.Inset(-2)).SubImage(full),
	} {
		ctx := &rowRecorder{t: t}
		p := &painter{ctx: ctx, pixScale: 1}
		r := canvas.NewRaster(func(int, int) image.Image { return img })
		raw := sourceRows(img)
		refresh := func(writes ...image.Rectangle) {
			t.Helper()
			p.InvalidateRaster(r)
			p.rasterTexture(r)
			ctx.check(img, writes...)
		}
		change := func(rows ...int) {
			for _, y := range rows {
				raw.pix[y*raw.stride+3] ^= 0x7f
			}
		}
		refresh()
		refresh(full)
		change(0, 90, 299)
		refresh(image.Rect(0, 0, 1, 1), image.Rect(0, 90, 1, 91), image.Rect(0, 299, 1, 300))
		change(22, 267)
		refresh(image.Rect(0, 22, 1, 23), image.Rect(0, 267, 1, 268))
		// The probe row is unchanged even though most of the image changed.
		for y := 0; y < h; y++ {
			if y != h/2 {
				change(y)
			}
		}
		refresh(full)
		change(44)
		if raw.straight || raw.stride == w*4 {
			refresh(full) // the dense path only retained the edges
		} else {
			refresh(image.Rect(0, 44, 1, 45))
		}
		refresh()
		p.Free(r)
	}
}

func TestRasterStreamToSparse(t *testing.T) {
	full := image.Rect(0, 0, 15, 7)
	for _, img := range []image.Image{
		image.NewRGBA(full),
		image.NewNRGBA(full),
		image.NewNRGBA(full.Inset(-2)).SubImage(full),
	} {
		ctx := &rowRecorder{t: t}
		p := &painter{ctx: ctx, pixScale: 1}
		raw := sourceRows(img)
		r := canvas.NewRaster(func(int, int) image.Image { return img })
		update := func(writes ...image.Rectangle) {
			p.InvalidateRaster(r)
			p.rasterTexture(r)
			ctx.check(img, writes...)
		}
		update()
		update(full)
		for frame := 1; frame <= 3; frame++ {
			// Both edge rows change, including the transition to full opacity.
			for i := range raw.pix {
				raw.pix[i] = byte(frame * 85)
			}
			update(full)
		}
		// The middle was modified while streaming. Neither edge changes now.
		raw.pix[2*raw.stride+3] = 100
		update(full)
		raw.pix[4*raw.stride+3] = 3
		update(image.Rect(0, 4, 1, 5))
		update()
		p.Free(r)
	}
}

func TestLargeRasterHistory(t *testing.T) {
	const w, h = 1024, 523
	full := image.Rect(0, 0, w, h)
	first, tail := image.Rect(0, 0, w, 512), image.Rect(0, 512, w, h)
	for _, img := range []image.Image{image.NewRGBA(full), image.NewNRGBA(full.Inset(-2)).SubImage(full)} {
		ctx := &rowRecorder{t: t}
		p := &painter{ctx: ctx, pixScale: 1}
		raw := sourceRows(img)
		for i := range raw.pix {
			raw.pix[i] = byte(i / 11)
		}
		r := canvas.NewRaster(func(int, int) image.Image { return img })
		refresh := func(writes ...image.Rectangle) {
			p.InvalidateRaster(r)
			p.rasterTexture(r)
			ctx.check(img, writes...)
		}
		// The initial packed RGBA upload may be direct.
		p.rasterTexture(r)
		ctx.writes = nil
		for range 4 {
			raw.pix[2]++
			p.InvalidateRaster(r)
			p.rasterTexture(r)
			ctx.writes = nil
		}
		history := p.rasterUpload.history
		require.NotNil(t, history)
		require.Len(t, history.pixels, 4*w*h)
		require.Nil(t, p.rasterUpload.scratch)
		original := &history.pixels[0]
		refresh()
		raw.pix[3]++
		raw.pix[203*raw.stride+5]++
		raw.pix[(h-1)*raw.stride+4*w-1]++
		refresh(image.Rect(0, 0, 1, 1), image.Rect(1, 203, 2, 204), image.Rect(w-1, h-1, w, h))
		// Two edits across a block boundary in one padded row must
		// preserve the intervening pixels and the original alpha bytes.
		raw.pix[70*raw.stride+4*15+2] ^= 57
		raw.pix[70*raw.stride+4*79+3] ^= 75
		unchanged := bytes.Clone(raw.pix)
		refresh(image.Rect(15, 70, 80, 71))
		require.Equal(t, unchanged, raw.pix)
		refresh()
		// More than four separate spans must also update the last one.
		for _, y := range []int{1, 17, 45, 65, 108, 149} {
			raw.pix[y*raw.stride]++
		}
		refresh(image.Rect(0, 1, 1, 2), image.Rect(0, 17, 1, 18), image.Rect(0, 45, 1, 46), image.Rect(0, 65, w, 150))
		for y := range h {
			raw.pix[y*raw.stride]++
		}
		refresh(first, tail)
		require.Same(t, original, &history.pixels[0])
		refresh()
		for range 2 {
			for i := range raw.pix {
				raw.pix[i] ^= 0x7f
			}
			p.InvalidateRaster(r)
			p.rasterTexture(r)
			ctx.writes = nil
			ctx.check(img)
		}
		require.Nil(t, history.pixels)
		p.Free(r)
		require.Nil(t, p.rasterUpload.history)
	}
}

func TestLargeRasterVideoDoesNotAllocateSnapshot(t *testing.T) {
	const w, h = 1440, 900
	a, b := image.NewNRGBA(image.Rect(0, 0, w, h)), image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range b.Pix {
		b.Pix[i] = 63
	}
	var u textureUpload
	defer u.release()
	m, r := &uploadMeter{}, &canvas.Raster{}
	for range 8 {
		for _, img := range []*image.NRGBA{a, b} {
			m.bytes = 0
			u.upload(m, img, w, h, r)
			require.Equal(t, len(img.Pix), m.bytes)
			require.Nil(t, u.history.pixels)
			require.LessOrEqual(t, cap(u.scratch.Pix), maxUploadBuffer)
		}
	}
}

type uploadMeter struct {
	context
	bytes int
}

func (m *uploadMeter) TexSubImage2D(_ uint32, _, _, _, _, _ int, _, _ uint32, data []byte) {
	m.bytes += len(data)
}

func BenchmarkRasterUpload(b *testing.B) {
	for _, tc := range []struct {
		name   string
		w, h   int
		sparse bool
	}{
		{"OneRow", 512, 300, true},
		{"SmallEdges", 512, 300, false},
		{"Full", 512, 300, false},
		{"Edges", 1440, 900, false},
		{"Video", 1440, 900, false},
	} {
		b.Run(tc.name, func(b *testing.B) {
			img := image.NewNRGBA(image.Rect(0, 0, tc.w, tc.h))
			var u textureUpload
			defer u.release()
			m := &uploadMeter{}
			r := &canvas.Raster{}
			var alternate *image.NRGBA
			if tc.name == "Full" || tc.name == "Video" {
				alternate = image.NewNRGBA(img.Rect)
				for i := range alternate.Pix {
					alternate.Pix[i] = 63
				}
			}
			for range 6 {
				if alternate != nil {
					img, alternate = alternate, img
				}
				u.upload(m, img, tc.w, tc.h, r)
			}
			m.bytes = 0
			b.ReportAllocs()
			for b.Loop() {
				if alternate != nil {
					img, alternate = alternate, img
				}
				img.Pix[3]++
				if !tc.sparse {
					img.Pix[len(img.Pix)-1]++
				}
				u.upload(m, img, tc.w, tc.h, r)
			}
			b.ReportMetric(float64(m.bytes)/float64(b.N), "upload-B/op")
		})
	}
}
