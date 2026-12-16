package software

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/internal/painter"
	"golang.org/x/image/draw"
)

func TestFrameBitmapsMatchUncachedDrawing(t *testing.T) {
	p := NewFramePainter(benchCanvas{})
	p.SetOutputSize(150, 100)
	rect := canvas.NewRectangle(color.NRGBA{R: 220, G: 35, A: 160})
	rect.Resize(granio.NewSize(88, 42))
	rect.StrokeColor, rect.StrokeWidth, rect.CornerRadius = color.White, 2, 8
	label := canvas.NewText("Контроль", color.NRGBA{G: 192, A: 161})
	label.Resize(rect.Size())
	clip := image.Rect(11, 12, 118, 83)
	check := func(x float32) {
		t.Helper()
		p.Clear()
		p.clip = clip
		reference := image.NewNRGBA(p.frame.Rect)
		copy(reference.Pix, p.frame.Pix)
		pos := granio.NewPos(x, 6)
		for _, obj := range []granio.CanvasObject{rect, label} {
			paintObject(benchCanvas{}, obj, pos, reference, clip)
			p.Paint(obj, pos, rect.Size(), nil)
		}
		if !bytes.Equal(reference.Pix, p.frame.Pix) {
			t.Fatal("cached drawing changed clipped window pixels")
		}
	}
	check(3)
	check(45)
	if len(p.canvas.bitmaps.items) != 2 {
		t.Fatal("moving an object should reuse the label and background")
	}
	rect.SetCornerRadii(&granio.CornerRadii{TopRight: 13, BottomLeft: 5})
	check(10)
	rect.FillColor = color.NRGBA{B: 200, A: 80}
	check(10)
	rect.StrokeColor = color.Black
	check(10)
	rect.StrokeWidth = 3
	check(10)
	rect.Resize(granio.NewSize(53, 29))
	check(10)
	painter.ClearFontCache()
	p.Clear()
	if p.canvas.bitmaps.bytes != 0 || p.canvas.bitmaps.order.Len() != 0 {
		t.Fatal("old theme bitmaps still in use")
	}
	p.SetOutputSize(0, 0)
	if p.canvas.opaque.Pix != nil {
		t.Fatal("the opaque view retained a closed framebuffer")
	}
	p.SetOutputSize(117, 80)
	clip = clip.Intersect(p.frame.Rect)
	check(20)
}

func TestFrameGradientsMatchUncachedDrawing(t *testing.T) {
	p := NewFramePainter(benchCanvas{})
	p.SetOutputSize(138, 72)
	ink := &color.NRGBA{R: 217, G: 124, B: 12, A: 175}
	end := color.NRGBA{B: 255, A: 57}
	linear := canvas.NewVerticalGradient(ink, end)
	radial := canvas.NewRadialGradient(ink, end)
	linear.Resize(granio.NewSize(121, 55))
	radial.Resize(linear.Size())
	check := func(obj granio.CanvasObject, x float32, count int) {
		t.Helper()
		p.Clear()
		p.clip = image.Rect(6, 9, 133, 60)
		ref := image.NewNRGBA(p.frame.Rect)
		copy(ref.Pix, p.frame.Pix)
		pos := granio.NewPos(x, 4)
		paintObject(benchCanvas{}, obj, pos, ref, p.clip)
		p.Paint(obj, pos, obj.Size(), nil)
		if !bytes.Equal(ref.Pix, p.frame.Pix) || len(p.canvas.bitmaps.items) != count {
			t.Fatalf("%T, x=%g: match %t, %d cache entries, want %d", obj, x,
				bytes.Equal(ref.Pix, p.frame.Pix), len(p.canvas.bitmaps.items), count)
		}
	}
	check(linear, -8, 1)
	check(linear, 17, 1)
	check(radial, 17, 2)
	radial.CenterOffsetY = .25
	check(radial, -6, 3)
	radial.CenterOffsetX = -.15
	check(radial, -6, 4)
	ink.R = 15
	check(linear, 15, 5)
	linear.Angle = 90
	check(linear, 15, 6)
	linear.Resize(granio.NewSize(104, 35))
	check(linear, 15, 7)
	linear.EndColor = nil
	check(linear, 15, 8)
}

func TestBitmapCacheSharedLimit(t *testing.T) {
	var c bitmapCache
	img := image.NewRGBA(image.Rect(0, 0, 512, 256))
	c.add(textBitmapKey{text: "row"}, img)
	for i := range 12 {
		c.add(rectangleBitmapKey{width: float32(i)}, img)
	}
	if c.bytes > bitmapCacheBytes || len(c.items) != 8 || c.get(textBitmapKey{text: "row"}) != nil {
		t.Fatal("rectangles and labels must share one LRU budget")
	}
	key := rectangleBitmapKey{width: 999}
	c.add(key, image.NewRGBA(image.Rect(0, 0, 513, 256)))
	if c.get(key) != nil {
		t.Fatal("oversized rectangle displaced small controls")
	}
}

func genericFill(base *image.NRGBA, bounds image.Rectangle, fill color.Color) {
	draw.Draw(base, bounds, image.NewUniform(fill), image.Point{}, draw.Over)
}

func TestFillRectFastPath_MatchesGenericPath(t *testing.T) {
	const w, h = 40, 30
	fillColor := color.NRGBA{R: 0x11, G: 0x22, B: 0x33, A: 0xff}

	cases := map[string]image.Rectangle{
		"full":          image.Rect(0, 0, w, h),
		"interior":      image.Rect(5, 5, 20, 18),
		"clipped-right": image.Rect(35, 5, 60, 20),
		"clipped-left":  image.Rect(-10, 5, 10, 20),
		"empty":         image.Rect(10, 10, 10, 20),
	}

	for name, r := range cases {
		t.Run(name, func(t *testing.T) {
			bounds := image.Rect(0, 0, w, h).Intersect(r)

			want := image.NewNRGBA(image.Rect(0, 0, w, h))
			genericFill(want, bounds, fillColor)

			got := image.NewNRGBA(image.Rect(0, 0, w, h))
			applied := fillRectFastPath(got, bounds, fillColor)

			if bounds.Empty() {
				if applied {
					t.Fatalf("fillRectFastPath reported success on an empty bounds %v", bounds)
				}
				return
			}

			if !applied {
				t.Fatalf("fillRectFastPath declined an opaque fill for bounds %v", bounds)
			}

			for i := range want.Pix {
				if want.Pix[i] != got.Pix[i] {
					t.Fatalf("pixel byte %d differs: generic=%d fastpath=%d (bounds=%v)", i, want.Pix[i], got.Pix[i], bounds)
				}
			}
		})
	}
}

func TestFillRectFastPath_DeclinesNonOpaque(t *testing.T) {
	base := image.NewNRGBA(image.Rect(0, 0, 10, 10))
	translucent := color.NRGBA{R: 0x11, G: 0x22, B: 0x33, A: 0x80}

	if fillRectFastPath(base, base.Rect, translucent) {
		t.Fatal("fillRectFastPath accepted a non-opaque fill")
	}

	if fillRectFastPath(base, base.Rect, nil) {
		t.Fatal("fillRectFastPath accepted a nil fill")
	}
}
