//go:build windows && !wasm && !test_web_driver && !mobile

package gl

import (
	"image"
	"image/color"
	"testing"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/internal"
	"github.com/Uzer007-admin/granio/v3/internal/cache"
	"github.com/stretchr/testify/require"
)

func TestDamageTracksOldAndNewInk(t *testing.T) {
	f := DamageFrame{size: granio.NewSize(400, 200), bounds: image.Rect(0, 0, 500, 250), scale: 1.25}
	ink := &color.NRGBA{R: 150, A: 255}
	r := canvas.NewRectangle(ink)
	r.Resize(granio.NewSize(64, 40))
	var stack internal.ClipStack
	clip := stack.Push(granio.NewPos(12, 13), granio.NewSize(20, 18))
	pos := granio.NewPos(8, 10)
	f.Paint(r, pos, f.size, clip)
	old := image.Rect(15, 16, 40, 39)
	require.Equal(t, old, f.dirty)

	f.next, f.dirty = 0, image.Rectangle{}
	f.Paint(r, pos, f.size, clip)
	area, ok := f.Render()
	require.True(t, ok)
	require.True(t, area.Empty(), "no GL work for identical visuals")

	f.next = 0
	ink.G = 15
	f.Paint(r, pos, f.size, clip)
	require.Equal(t, old, f.dirty, "snapshot color values even for mutable pointers")

	f.next, f.dirty = 0, image.Rectangle{}
	newClip := stack.Pop().Intersect(granio.NewPos(14, 15), granio.NewSize(15, 10))
	f.Paint(r, pos, f.size, newClip)
	require.Equal(t, old, f.dirty, "a shrinking clip must erase the uncovered pixels")

	f.next, f.dirty = 0, image.Rectangle{}
	moved := granio.NewPos(120, 50)
	f.Paint(r, moved, f.size, nil)
	require.True(t, image.Pt(18, 19).In(f.dirty))
	require.True(t, image.Pt(210, 90).In(f.dirty))
	require.False(t, image.Pt(390, 190).In(f.dirty))
}

func TestDamageUsesUploadInsteadOfGLName(t *testing.T) {
	obj := canvas.NewRasterWithPixels(func(x, y, width, height int) color.Color { return color.White })
	obj.Resize(granio.NewSize(30, 20))
	defer cache.DeleteTexture(obj)
	cache.SetTexture(obj, 17, nil)
	p := &painter{rasters: map[*canvas.Raster]rasterStorage{obj: {width: 30, height: 20}}}
	f := DamageFrame{p: p, size: granio.NewSize(90, 60), bounds: image.Rect(0, 0, 90, 60), scale: 1}
	f.Paint(obj, granio.Position{}, f.size, nil)
	f.next, f.dirty = 0, image.Rectangle{}
	f.Paint(obj, granio.Position{}, f.size, nil)
	require.True(t, f.dirty.Empty())
	p.InvalidateRaster(obj)
	f.next = 0
	f.Paint(obj, granio.Position{}, f.size, nil)
	require.False(t, f.dirty.Empty(), "retaining storage must not skip the next draw")
	delete(p.rasters, obj)
	f.next, f.dirty = 0, image.Rectangle{}
	f.Paint(obj, granio.Position{}, f.size, nil)
	f.dirty = image.Rectangle{}
	cache.DeleteTexture(obj)
	cache.SetTexture(obj, 17, nil)
	f.next = 0
	f.Paint(obj, granio.Position{}, f.size, nil)
	require.False(t, f.dirty.Empty())
}

func TestDamageSustainedFullFrames(t *testing.T) {
	f := DamageFrame{bounds: image.Rect(0, 0, 400, 320), valid: true}
	f.dirty = image.Rect(0, 0, 300, 320)
	for range 2 {
		require.Equal(t, f.bounds, f.renderRegion())
	}
	f.dirty = image.Rect(0, 0, 22, 10)
	require.Equal(t, f.dirty, f.renderRegion())
	f.dirty = f.bounds
	for range 3 {
		require.Zero(t, f.cooldown)
		require.Equal(t, f.bounds, f.renderRegion())
	}
	require.Equal(t, 8, f.cooldown)
	for range 8 {
		require.False(t, f.Begin(nil, granio.Size{}, 1, 400, 320))
	}
	require.Zero(t, f.cooldown)
	require.False(t, f.valid, "a new scan must establish a complete frame")
}

func TestDamageStableGradientAfterEviction(t *testing.T) {
	f := DamageFrame{size: granio.NewSize(500, 250), bounds: image.Rect(0, 0, 500, 250), scale: 1}
	g := canvas.NewLinearGradient(color.White, color.Black, 0)
	g.Resize(f.size)
	f.Paint(g, granio.Position{}, f.size, nil)
	f.next, f.dirty = 0, image.Rectangle{}
	f.Paint(g, granio.Position{}, f.size, nil)
	require.True(t, f.dirty.Empty())
	f.next = 0
	g.Angle = 90
	f.Paint(g, granio.Position{}, f.size, nil)
	require.Equal(t, f.bounds, f.dirty)
}

func TestDamageOrderAndLimits(t *testing.T) {
	f := DamageFrame{size: granio.NewSize(500, 250), bounds: image.Rect(0, 0, 500, 250), scale: 1}
	a := canvas.NewRectangle(color.White)
	b := canvas.NewRectangle(color.Black)
	for _, obj := range []*canvas.Rectangle{a, b} {
		obj.Resize(granio.NewSize(40, 20))
		f.Paint(obj, granio.NewPos(20, 20), f.size, nil)
	}
	f.next, f.dirty = 0, image.Rectangle{}
	for _, obj := range []*canvas.Rectangle{b, a} {
		f.Paint(obj, granio.NewPos(20, 20), f.size, nil)
	}
	require.True(t, image.Pt(35, 25).In(f.dirty))
	for range 1024 {
		f.Paint(a, granio.Position{}, f.size, nil)
	}
	require.LessOrEqual(t, len(f.items), 1024)
	_, ok := f.Render()
	require.False(t, ok)
	require.Nil(t, f.items)
	require.False(t, f.Begin(nil, granio.Size{}, 1, 100, 100))
}

func TestDamageRejectsUnknownGeometryAndRefreshesPixels(t *testing.T) {
	f := DamageFrame{size: granio.NewSize(500, 250), bounds: image.Rect(0, 0, 500, 250), scale: 1}
	r := canvas.NewRasterWithPixels(func(x, y, w, h int) color.Color { return color.White })
	r.Resize(granio.NewSize(16, 16))
	f.Paint(r, granio.Position{}, f.size, nil)
	f.next, f.dirty = 0, image.Rectangle{}
	f.Paint(r, granio.Position{}, f.size, nil)
	require.False(t, f.dirty.Empty(), "raster content can change in place")
	f.Paint(&canvas.Material{}, granio.Position{}, f.size, nil)
	_, ok := f.Render()
	require.False(t, ok, "backdrop reads must use the full renderer")
	require.False(t, f.valid)
}

func TestTranslationRequiresCleanSourceAndDestination(t *testing.T) {
	for _, tc := range []struct {
		name                string
		step                float32
		sibling             int
		restyle, clip, want bool
	}{
		{"integral physical shift", 4, 0, false, false, true},
		{"subpixel shift", 1, 0, false, false, false},
		{"source only", 8, 1, false, false, false},
		{"destination only", 8, 2, false, false, false},
		{"sibling removed", 4, 3, false, false, false},
		{"sibling added", 4, 4, false, false, false},
		{"shape changed", 4, 0, true, false, false},
		{"clip", 4, 0, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := DamageFrame{bounds: image.Rect(0, 0, 500, 250), size: granio.NewSize(400, 200), scale: 1.25}
			circle := canvas.NewCircle(color.White)
			circle.Resize(granio.NewSize(16, 16))
			mark := canvas.NewRectangle(color.Black)
			mark.Resize(granio.NewSize(2, 8))
			other := granio.NewPos(71, 50)
			if tc.sibling == 2 {
				other.X = 103
			}
			var clip *internal.ClipItem
			if tc.clip {
				var stack internal.ClipStack
				clip = stack.Push(granio.NewPos(82, 40), granio.NewSize(30, 40))
			}
			f.Paint(circle, granio.NewPos(80, 48), f.size, clip)
			if tc.sibling > 0 && tc.sibling != 4 {
				f.Paint(mark, other, f.size, nil)
			}
			f.next, f.dirty = 0, image.Rectangle{}
			if tc.restyle {
				circle.FillColor = color.Black
			}
			f.Paint(circle, granio.NewPos(80+tc.step, 48), f.size, clip)
			if tc.sibling > 0 && tc.sibling != 3 {
				f.Paint(mark, other, f.size, nil)
			}
			dst, delta := f.TakeTranslation()
			require.Equal(t, tc.want, !dst.Empty())
			if tc.want {
				require.Equal(t, image.Pt(5, 0), delta)
				require.Equal(t, f.dirty, dst)
				require.True(t, f.valid)
			}
		})
	}
}

func TestTranslationRepairChecksExtraPixels(t *testing.T) {
	f := DamageFrame{bounds: image.Rect(0, 0, 500, 250), size: granio.NewSize(500, 250), scale: 1}
	item := canvas.NewRectangle(color.White)
	item.Resize(granio.NewSize(16, 16))
	sibling := canvas.NewRectangle(color.Black)
	sibling.Resize(granio.NewSize(3, 5))
	for _, x := range []float32{100, 110} {
		f.next, f.dirty = 0, image.Rectangle{}
		f.Paint(item, granio.NewPos(x, 50), f.size, nil)
		f.Paint(sibling, granio.NewPos(60, 55), f.size, nil)
	}
	dst, delta := f.TakeTranslation()
	require.Equal(t, image.Pt(10, 0), delta)
	require.True(t, f.CanTranslate(dst.Union(image.Rect(80, 52, 98, 60))))
	require.False(t, f.CanTranslate(dst.Union(image.Rect(69, 52, 98, 60))), "sibling in extended source")
	require.False(t, f.CanTranslate(dst.Union(image.Rect(60, 52, 98, 60))), "sibling in extended destination")
	require.False(t, f.CanTranslate(dst.Union(image.Rect(4, 52, 98, 60))), "outside source")
	require.False(t, f.CanTranslate(dst.Inset(1)))
}
