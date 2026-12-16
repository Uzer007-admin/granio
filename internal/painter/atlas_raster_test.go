package painter

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"github.com/go-text/typesetting/font"
	"github.com/stretchr/testify/require"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
)

func TestAtlasGlyphPixels(t *testing.T) {
	var a GlyphAtlas
	for _, style := range []granio.TextStyle{{}, {Bold: true}, {Italic: true}, {Monospace: true}} {
		fonts := CachedFontFace(style, nil, nil).Fonts
		for _, scale := range []float32{1, 1.25, 1.5, 1.75, 2, 2.25, 3} {
			const size = 15
			count := 0
			WalkGlyphs(fonts, "Яё08 Mgf e\u0301 ЖлБ", size, scale, style, func(g PlacedGlyph) {
				outline, ok := g.Face.GlyphData(g.Glyph.GlyphID).(font.GlyphOutline)
				if !ok {
					return
				}
				count++
				for _, offset := range []float32{0, .25, .5, .75} {
					w, h := 56+count%3, 60+count%5
					want := image.NewRGBA(image.Rect(0, 0, w, h))
					got := a.glyphBitmap(w, h)
					require.True(t, a.drawOutline(got, outline, g, size, scale, 6, 46, offset))
					RasteriseGlyph(want, g, color.White, size, scale, 6, 46, offset)
					if !bytes.Equal(want.Pix, got.Pix) {
						t.Fatalf("glyph %d scale %v offset %v style %+v: coverage changed", g.Glyph.GlyphID, scale, offset, style)
					}
				}
			})
			require.Positive(t, count)
		}
	}
	require.Nil(t, a.raster.scanner.Dest)
	require.NotSame(t, &a.bitmap, a.glyphBitmap(180, 180))
	require.LessOrEqual(t, cap(a.bitmap.Pix), maxGlyphBitmap)
}

type testGlyphTarget struct{}

func (testGlyphTarget) UploadGlyph(*image.RGBA, int, int) {}
func (testGlyphTarget) FlushGlyphs()                      {}
func (testGlyphTarget) ResizeAtlas(int)                   {}

func TestAtlasShortLabelRetention(t *testing.T) {
	var a GlyphAtlas
	a.BeginFrame()
	label := canvas.NewText("Значение 123", color.White)
	key := atlasShapeKey(label, 1)
	get := func(left float32) []GlyphQuad {
		q, ok := a.TextQuads(nil, label, granio.Position{}, 1, left, 400, testGlyphTarget{})
		require.True(t, ok)
		return q
	}
	q := get(0)
	require.NotEmpty(t, q)
	require.Equal(t, q, get(0))
	require.Empty(t, a.shaped)
	require.NotEmpty(t, a.resolved)
	require.Less(t, len(get(38)), len(q))
	require.Contains(t, a.shaped, key)
	require.Equal(t, q, get(0))
	require.Empty(t, get(398))
	require.Empty(t, get(398))
	require.Equal(t, q, get(0))
}
