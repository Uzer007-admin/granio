package gl

import (
	"image"
	"image/color"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/internal"
	paint "github.com/Uzer007-admin/granio/v3/internal/painter"
	"github.com/Uzer007-admin/granio/v3/theme"
)

const (
	instanceColorOffset = 8
	unpackAlignment     = 0x0CF5
	verticesPerGlyph    = 6
	maxUnpackAlignment  = 8
)

const (
	maxScratchGlyphBytes = 64 << 10
)

// This file is the GL half of the glyph atlas in internal/painter's atlas.go.
// Text and plain rectangles are queued as quads out of one atlas texture and
// drawn together, so a table of cells and their labels costs one draw call
// instead of two per cell.

// glyphVertexFloats is one batch vertex: position in clip space, atlas texture
// coordinate, and a straight-alpha colour.
const glyphVertexFloats = 2 + 2 + 4

const (
	unitQuadFloats = 4 * 2
	instanceFloats = 4 + 4 + 4 // clip bounds, texture bounds, straight RGBA
	maxQueuedQuads = 2048
)

// lineVertexFloats is one batched line vertex: position and normal in clip
// space, a straight-alpha colour, and the half width and feather the line
// shader fades the edge over, which start at lineStyleOffset. Lines are queued
// like quads, so a gauge's ticks cost one draw call instead of one each.
const (
	lineStyleOffset  = 2 + 2 + 4
	lineVertexFloats = lineStyleOffset + 2
)

// useProgram preserves submission order for a draw of unknown coverage.
func (p *painter) useProgram(prog Program) {
	p.FlushGlyphs()
	p.bindProgram(prog)
}

// FlushGlyphs draws the queued batch, quads or lines, in one draw call. It has
// to run before an overlapping draw, before the scissor rectangle changes, before
// atlas space is reused and at the end of the frame; each of those would
// otherwise reorder, mis-clip or mis-sample the queue. Queuing either kind
// flushes the other first, so at most one of them holds anything.
func (p *painter) FlushGlyphs() {
	p.flushQuads()
	p.flushLines()
}

func (p *painter) flushQuads() {
	if len(p.glyphPending) == 0 {
		return
	}

	prog := p.builtin(builtinGlyph)
	p.bindProgram(prog.ref)
	p.bindArrayBuffer(prog.buff)
	if p.glyphUploaded < len(p.glyphPending) {
		p.ctx.BufferData(arrayBuffer, p.glyphPending, staticDraw)
		p.glyphUploaded = len(p.glyphPending)
	}
	p.blendFunc(srcAlpha, oneMinusSrcAlpha)
	p.bindTexture(texture0, p.atlasTex)
	var quads int
	if p.drawInstances != nil {
		quads = (len(p.glyphPending) - unitQuadFloats) / instanceFloats
		p.UpdateVertexArray(prog, attrVertex, 2, 2, 0)
		p.UpdateVertexArray(prog, "vertRect", 4, instanceFloats, unitQuadFloats)
		p.UpdateVertexArray(prog, attrVertexTextureCoordinates, 4, instanceFloats, unitQuadFloats+4)
		p.UpdateVertexArray(prog, attrVertexColor, 4, instanceFloats, unitQuadFloats+instanceColorOffset)
		p.drawInstances(quads)
		if glDebug {
			p.stats.draws++
		}
	} else {
		vertices := len(p.glyphPending) / glyphVertexFloats
		quads = vertices / verticesPerGlyph
		p.UpdateVertexArray(prog, attrVertex, 2, glyphVertexFloats, 0)
		p.UpdateVertexArray(prog, attrVertexTextureCoordinates, 2, glyphVertexFloats, 2)
		p.UpdateVertexArray(prog, attrVertexColor, 4, glyphVertexFloats, 4)
		p.ctx.DrawArrays(triangles, 0, vertices)
	}
	p.logError()

	if glDebug {
		p.countBatch(quads)
	}
	p.glyphPending = p.glyphPending[:0]
}

func (p *painter) flushLines() {
	vertices := len(p.linePending) / lineVertexFloats
	if vertices == 0 {
		return
	}

	prog := p.builtin(builtinLine)
	p.bindProgram(prog.ref)
	p.bindArrayBuffer(prog.buff)
	p.ctx.BufferData(arrayBuffer, p.linePending, staticDraw)
	p.UpdateVertexArray(prog, attrVertex, 2, lineVertexFloats, 0)
	p.UpdateVertexArray(prog, attrNormal, 2, lineVertexFloats, 2)
	p.UpdateVertexArray(prog, attrVertexColor, 4, lineVertexFloats, 4)
	p.UpdateVertexArray(prog, attrLineStyle, 2, lineVertexFloats, lineStyleOffset)
	p.blendFunc(srcAlpha, oneMinusSrcAlpha)
	p.ctx.DrawArrays(triangles, 0, vertices)
	p.logError()

	if glDebug {
		p.countBatch(vertices / vertexCountLine)
	}
	p.linePending = p.linePending[:0]
}

// UploadGlyph consumes tightly packed pixels before the atlas reuses them.
func (p *painter) UploadGlyph(img *image.RGBA, x, y int) {
	p.bindTexture(texture0, p.atlasTex)
	data := img.Pix
	if p.atlasFormat != colorFormatRGBA {
		if p.atlasAlignment == 0 {
			p.atlasAlignment = p.ctx.GetInteger(unpackAlignment) // GL_UNPACK_ALIGNMENT
		}
		data = glyphCoverage(p.atlasMask, img, p.atlasAlignment)
		if cap(data) <= maxScratchGlyphBytes {
			p.atlasMask = data
		}
	}
	p.ctx.TexSubImage2D(texture2D, 0, x, y, img.Rect.Dx(), img.Rect.Dy(), p.atlasFormat, unsignedByte, data)
	p.logError()
}

// Pack a single channel without changing the caller's pixel-store state.
// Glyphs are white premultiplied images, hence alpha and red are identical.
func glyphCoverage(buf []byte, src *image.RGBA, alignment int) []byte {
	if alignment != 1 && alignment != 2 && alignment != 4 && alignment != maxUnpackAlignment {
		alignment = 4
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	stride := (w + alignment - 1) &^ (alignment - 1)
	if cap(buf) < stride*h {
		buf = make([]byte, stride*h)
	}
	buf = buf[:stride*h]
	for y := 0; y < h; y++ {
		in := src.Pix[y*src.Stride:][:w*4]
		out := buf[y*stride:][:w]
		for x := range out {
			out[x] = in[4*x+3]
		}
	}
	return buf
}

func (p *painter) resetAtlas() {
	p.glyphUploaded = 0
	p.initInstances, p.drawInstances = nil, nil
	p.atlas = paint.GlyphAtlas{}
	p.atlasTexValid = false
	p.atlasAlignment = 0
	p.glyphPending = p.glyphPending[:0]
}

// ResizeAtlas swaps the atlas texture for an empty one of the new size.
func (p *painter) ResizeAtlas(int) {
	if p.atlasTexValid {
		p.deleteTexture(p.atlasTex)
		p.atlasTexValid = false
	}
	p.ensureAtlas()
}

// ensureAtlas allocates the atlas texture the first time anything is batched.
func (p *painter) ensureAtlas() {
	if p.atlasTexValid {
		return
	}
	if p.initInstances != nil {
		p.initInstances()
		p.initInstances = nil
	}
	size := p.atlas.Size()
	p.atlasTex = p.newTexture(canvas.ImageScaleSmooth)
	// Cleared rather than left undefined: nothing samples outside the glyphs,
	// but a driver that hands back stale memory would make any bug in that
	// promise show up as garbage instead of nothing.
	p.atlasFormat = 0
	if compact, ok := p.ctx.(interface{ allocateCompactGlyphAtlas(int) uint32 }); ok {
		p.atlasFormat = compact.allocateCompactGlyphAtlas(size)
	}
	if p.atlasFormat == 0 {
		p.atlasFormat = colorFormatRGBA
		p.ctx.TexImage2D(texture2D, 0, size, size, colorFormatRGBA, unsignedByte, make([]uint8, size*size*4))
	}
	p.logError()
	p.atlasTexValid = true
}

// drawTextFromAtlas queues one quad per visible glyph of the run, reporting
// false when the string has to go down the whole-run texture path instead.
func (p *painter) drawTextFromAtlas(text *canvas.Text, pos granio.Position, frame granio.Size, clip *internal.ClipItem) bool {
	if !glyphAtlasSupported {
		return false
	}
	if !p.textQuads(text, pos, frame, clip) {
		return false
	}

	col := text.Color
	if col == nil {
		col = theme.Color(theme.ColorNameForeground)
	}
	r, g, b, a := getFragmentColor(col)
	fw, fh := p.scaleFrameSize(frame)
	for _, q := range p.quadScratch {
		p.pushQuad(q, [4]float32{r, g, b, a}, fw, fh)
	}
	return true
}

func (p *painter) textQuads(text *canvas.Text, pos granio.Position, frame granio.Size, clip *internal.ClipItem) bool {
	p.ensureAtlas()
	clipPos, clipSize := granio.Position{}, frame
	if clip != nil {
		clipPos, clipSize = clip.Rect()
	}
	minX := max(clipPos.X, 0) * p.pixScale
	maxX := min(clipPos.X+clipSize.Width, frame.Width) * p.pixScale
	var ok bool
	p.quadScratch, ok = p.atlas.TextQuads(p.quadScratch[:0], text, pos, p.pixScale, minX, maxX, p)
	return ok
}

// pushSolidRect queues a plain filled rectangle on the batch instead of drawing
// it on its own. Only the square-cornered, unstroked, unshadowed case
// qualifies: for it the rectangle shader fills exactly the snapped pixels with
// no antialiasing, which a quad on the same pixels reproduces. A nonzero stroke
// always goes to the shader, which draws the rim in the stroke colour even when
// that colour is transparent. Reports false when the shader is needed.
func (p *painter) pushSolidRect(r *canvas.Rectangle, pos granio.Position, frame granio.Size) bool {
	if !glyphAtlasSupported || r.Aspect != 0 || r.StrokeWidth != 0 || paint.IsShadowVisible(r.Shadow) {
		return false
	}
	if r.FillColor == nil || r.FillColor == color.Transparent {
		return true // nothing to draw, and no stroke or shadow either
	}
	p.ensureAtlas()
	u, v, ok := p.atlas.White(p)
	if !ok {
		return false
	}

	// The snapping vecRectCoords applies, without the antialiasing skirt it adds
	// for the shader's quad (which the shader then clips back to bounds).
	size := r.Size()
	x1, x2, y1, y2 := p.scaleRectCoords(
		roundToPixel(pos.X, p.pixScale), roundToPixel(pos.X+size.Width, p.pixScale),
		roundToPixel(pos.Y, p.pixScale), roundToPixel(pos.Y+size.Height, p.pixScale))
	fw, fh := p.scaleFrameSize(frame)
	cr, cg, cb, ca := getFragmentColor(r.FillColor)
	p.pushQuad(paint.GlyphQuad{X1: x1, Y1: y1, X2: x2, Y2: y2, U1: u, V1: v, U2: u, V2: v},
		[4]float32{cr, cg, cb, ca}, fw, fh)
	return true
}

// quadBounds covers every pending quad in clip space. Only a strictly
// disjoint rectangle can draw early. Its vertices already include the
// antialiasing and shadow margins from vecRectCoords.
type quadBounds struct{ left, bottom, right, top float32 }

func (b quadBounds) separate(rect [coordinatesSizeRectangle]float32) bool {
	return max(rect[0], rect[2]) < b.left || min(rect[0], rect[2]) > b.right ||
		max(rect[1], rect[5]) < b.bottom || min(rect[1], rect[5]) > b.top
}

// pushQuad queues q, given in destination pixels, in a straight-alpha colour.
// One unit quad is shared by the batch where instancing is available.
func (p *painter) pushQuad(q paint.GlyphQuad, col [4]float32, fw, fh float32) {
	p.flushLines() // lines queued before this quad belong under it
	// Pixels to clip space: x doubles and shifts, y additionally flips.
	x1, y1 := q.X1/fw*2-1, 1-q.Y1/fh*2
	x2, y2 := q.X2/fw*2-1, 1-q.Y2/fh*2
	r, g, b, a := col[0], col[1], col[2], col[3]
	limit := verticesPerGlyph * glyphVertexFloats * maxQueuedQuads
	if p.drawInstances != nil {
		limit = unitQuadFloats + instanceFloats*maxQueuedQuads
	}
	if len(p.glyphPending) >= limit {
		p.flushQuads()
	}
	box := quadBounds{min(x1, x2), min(y1, y2), max(x1, x2), max(y1, y2)}
	if len(p.glyphPending) != 0 {
		old := p.glyphBounds
		box = quadBounds{min(old.left, box.left), min(old.bottom, box.bottom), max(old.right, box.right), max(old.top, box.top)}
	}
	p.glyphBounds = box
	if p.glyphUploaded != 0 && p.reuseQuad(q, col, x1, y1, x2, y2) {
		return
	}
	if p.drawInstances != nil {
		if len(p.glyphPending) == 0 {
			p.glyphPending = append(p.glyphPending, 0, 0, 1, 0, 0, 1, 1, 1)
		}
		p.glyphPending = append(p.glyphPending, x1, y1, x2, y2, q.U1, q.V1, q.U2, q.V2, r, g, b, a)
		return
	}
	p.glyphPending = append(p.glyphPending,
		x1, y1, q.U1, q.V1, r, g, b, a,
		x2, y1, q.U2, q.V1, r, g, b, a,
		x1, y2, q.U1, q.V2, r, g, b, a,
		x1, y2, q.U1, q.V2, r, g, b, a,
		x2, y1, q.U2, q.V1, r, g, b, a,
		x2, y2, q.U2, q.V2, r, g, b, a,
	)
}

// The pending slice reuses the last upload. As long as its prefix
// matches, the same vertices are already in the context's glyph VBO.
// A shorter batch just draws fewer vertices. The first difference
// invalidates the whole prefix, even if this frame is later abandoned.
func (p *painter) reuseQuad(q paint.GlyphQuad, col [4]float32, x1, y1, x2, y2 float32) bool {
	r, g, b, a := col[0], col[1], col[2], col[3]
	n := len(p.glyphPending)
	if p.drawInstances != nil {
		n = max(n, unitQuadFloats)
		if end := n + instanceFloats; end <= p.glyphUploaded &&
			[instanceFloats]float32(p.glyphPending[n:end]) == [instanceFloats]float32{x1, y1, x2, y2, q.U1, q.V1, q.U2, q.V2, r, g, b, a} {
			p.glyphPending = p.glyphPending[:end]
			return true
		}
	} else if end := n + verticesPerGlyph*glyphVertexFloats; end <= p.glyphUploaded {
		// The first triangle contains every independent component.
		v := p.glyphPending[n:end]
		second, third := v[glyphVertexFloats:], v[2*glyphVertexFloats:]
		if v[0] == x1 && v[1] == y1 && v[2] == q.U1 && v[3] == q.V1 &&
			v[4] == r && v[5] == g && v[glyphVertexFloats-2] == b && v[glyphVertexFloats-1] == a &&
			second[0] == x2 && second[2] == q.U2 && third[1] == y2 && third[3] == q.V2 {
			p.glyphPending = p.glyphPending[:end]
			return true
		}
	}
	p.glyphUploaded = 0
	return false
}
