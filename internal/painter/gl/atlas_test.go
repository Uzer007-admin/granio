package gl

import (
	"image"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	paint "github.com/Uzer007-admin/granio/v3/internal/painter"
)

func TestPendingQuadBounds(t *testing.T) {
	for _, instances := range []func(int){nil, func(int) {}} {
		p := &painter{drawInstances: instances}
		queue := func(x, y float32) {
			p.pushQuad(paint.GlyphQuad{X1: x, Y1: y, X2: x + 8, Y2: y + 8}, [4]float32{}, 64, 64)
		}
		separate := func(x, y float32) bool {
			return p.glyphBounds.separate([8]float32{x, y, x + .125, y, x, y - .125, x + .125, y - .125})
		}
		queue(16, 16)
		require.True(t, separate(0, 0))
		require.True(t, separate(-1, .5))
		require.True(t, separate(-.5, 1))
		require.True(t, separate(-.5, 0))
		require.False(t, separate(-.25, .25), "touching edge")
		require.False(t, separate(-.5, .5))
		queue(32, 32)
		require.False(t, separate(0, 0))
		require.False(t, separate(-.5, .5))
		p.glyphPending = p.glyphPending[:0]
		queue(32, 32)
		require.True(t, separate(-.5, .5))
	}
}

func TestQuadInstanceLayout(t *testing.T) {
	p := &painter{drawInstances: func(int) {}}
	q := paint.GlyphQuad{X2: 50, Y2: 25, U1: .1, V1: .2, U2: .3, V2: .4}
	col := [4]float32{1, .5, .25, .8}
	for range 2 {
		p.pushQuad(q, col, 100, 50)
	}
	require.Equal(t, []float32{0, 0, 1, 0, 0, 1, 1, 1}, p.glyphPending[:unitQuadFloats])
	require.Len(t, p.glyphPending, unitQuadFloats+2*instanceFloats)
	for i := range 2 {
		pos := unitQuadFloats + i*instanceFloats
		require.Equal(t, []float32{-1, 1, 0, 0, .1, .2, .3, .4, 1, .5, .25, .8}, p.glyphPending[pos:pos+instanceFloats])
	}
	p.resetAtlas()
	require.Empty(t, p.glyphPending)
	require.Nil(t, p.drawInstances)
}

func TestGlyphCoveragePaddedRows(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 9, 5)).SubImage(image.Rect(1, 1, 6, 4)).(*image.RGBA)
	for y := 0; y < 3; y++ {
		for x := 0; x < 5; x++ {
			src.Pix[y*src.Stride+x*4+3] = byte(11*y + x)
		}
	}
	buf := make([]byte, 36)
	for _, alignment := range []int{1, 2, 4, 8} {
		packed := glyphCoverage(buf, src, alignment)
		stride := (5 + alignment - 1) / alignment * alignment
		require.Len(t, packed, stride*3)
		require.Same(t, &buf[0], &packed[0])
		for y := 0; y < 3; y++ {
			for x := 0; x < 5; x++ {
				require.Equal(t, byte(11*y+x), packed[y*stride+x])
			}
		}
	}
}

// TestPushQuad pins the batch vertex layout the glyph shader reads: position,
// then texture coordinate, then colour, six vertices covering the quad.
func TestPushQuad(t *testing.T) {
	p := &painter{}
	q := paint.GlyphQuad{X1: 0, Y1: 0, X2: 50, Y2: 25, U1: 0.1, V1: 0.2, U2: 0.3, V2: 0.4}
	col := [4]float32{1, 0.5, 0.25, 0.8}
	p.pushQuad(q, col, 100, 50)
	require.Len(t, p.glyphPending, 6*glyphVertexFloats)

	// The top-left pixel corner is clip space (-1, 1); the quad spans half of
	// each axis, so its far corner lands on the origin.
	corners := [][4]float32{
		{-1, 1, 0.1, 0.2}, {0, 1, 0.3, 0.2}, {-1, 0, 0.1, 0.4}, // first triangle
		{-1, 0, 0.1, 0.4}, {0, 1, 0.3, 0.2}, {0, 0, 0.3, 0.4}, // second
	}
	for i, want := range corners {
		v := p.glyphPending[i*glyphVertexFloats : (i+1)*glyphVertexFloats]
		assert.Equal(t, want[:], v[:4], "vertex %d position and texture coordinate", i)
		assert.Equal(t, col[:], v[4:], "vertex %d colour", i)
	}

	p.glyphPending = p.glyphPending[:0]
	p.FlushGlyphs() // an empty queue draws nothing, and needs no context to know it
}
