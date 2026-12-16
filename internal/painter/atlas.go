package painter

import (
	"image"
	"image/color"
	"math"
	"unsafe"

	"github.com/go-text/typesetting/font"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
)

const (
	maxCachedTextBytes = 2048
	maxRetainedGlyphs  = 8192
	maxResolvedGlyphs  = 128
)

const (
	maxExactPixel = 1 << 20
)

// This file is the renderer-neutral half of the glyph atlas the GPU painters
// draw text through. It decides where glyphs live, rasterises them and lays
// strings out as one quad per glyph; each painter owns the texture itself and
// turns the quads into its own vertex format.
//
// Caching whole rasterised strings costs one texture per distinct string, which
// for a UI whose labels change - a dashboard, a log player, anything counting -
// is unbounded. Caching glyphs instead bounds the whole thing at one texture,
// because an app draws from a fixed set of characters however much its text
// changes. One texture is also what lets consecutive text draw as one batch.

const (
	// Most widget windows only need a fraction of a megapixel of glyphs.
	// Double the side on demand, retaining the high-DPI working set limit.
	AtlasSize    = 512
	AtlasMaxSize = 2048
	// atlasPad separates neighbouring glyphs so linear sampling at the edge of
	// one cannot pick up the next.
	atlasPad = 1
	// The per-window cache duplicates glyph positions, not font data.
	shapedCacheMax = 4096
	resolvedBudget = 512 << 10
	shapedBudget   = (2 << 20) - resolvedBudget
	// whiteBlock is the side of the solid block plain rectangles sample, and
	// whiteCentre the offset of its centre texel from the block's corner.
	whiteBlock  = 3
	whiteCentre = whiteBlock / 2.0
	// subpixelUnits is the precision a glyph's horizontal sub-pixel offset is
	// keyed at: 64ths of a pixel, the 26.6 fixed point the shaper works in.
	subpixelUnits = 64
	// subpixelPerPoint is how many horizontal sub-pixel positions a glyph is
	// cached at per logical pixel; see subpixelSteps.
	subpixelPerPoint = 4
)

// AtlasTexture is a painter's GPU half of a GlyphAtlas.
type AtlasTexture interface {
	// FlushGlyphs draws every quad queued so far. The atlas calls it before it
	// reuses space, while the queued quads still point at the old contents.
	FlushGlyphs()
	// UploadGlyph copies a rasterised bitmap into the texture with its top-left
	// at x, y. Only the alpha channel carries anything: glyphs are coverage, and
	// their colour comes with each quad. Copy before returning, as the
	// bitmap may be reused by the next glyph.
	UploadGlyph(img *image.RGBA, x, y int)
	// ResizeAtlas replaces the texture with an empty one size texels square.
	// Everything queued against the old one has been flushed first.
	ResizeAtlas(size int)
}

// GlyphQuad is one glyph to draw: its rectangle in destination pixels and the
// matching rectangle of the atlas in texture coordinates.
type GlyphQuad struct {
	X1, Y1, X2, Y2 float32
	U1, V1, U2, V2 float32
}

// GlyphAtlas tracks what is where in a painter's atlas texture. The zero value
// is an empty atlas.
type GlyphAtlas struct {
	fontGeneration uint64
	packer         atlasPacker
	entries        map[glyphKey]glyphEntry
	// shaped caches the result of shaping one string, keyed by everything the
	// shaper reads. Shaping (segmenting plus HarfBuzz) is the dominant cost of
	// text once rasterisation and draws are cached and batched, and a UI's
	// strings mostly repeat frame over frame.
	shaped      map[shapedKey]shapedEntry
	shapedBytes int64
	// resets counts atlas resets, which is how a string being resolved notices
	// that the slots it already has went stale.
	resets int

	// whiteX and whiteY locate a solid 3x3 block, which lets a plain filled
	// rectangle ride the glyph batch as a quad with a constant texture
	// coordinate: coverage samples 1 and the quad colour is the fill. whiteOK
	// is false until the block is packed, and again after every reset.
	whiteX, whiteY int
	whiteOK        bool

	// Resolved coordinates live only until the next atlas reset.
	resolved      map[shapedKey]resolvedRun
	resolvedBytes int
	glyphScratch  []PlacedGlyph
	bitmap        image.RGBA
	raster        outlineRasterizer
}

// BeginFrame releases obsolete font references when the theme changes.
// The previous batch has been discarded. Keep the texture at its current
// size and overwrite each slot before handing out its new coordinates.
func (a *GlyphAtlas) BeginFrame() {
	if generation := FontGeneration(); generation != a.fontGeneration {
		a.fontGeneration = generation
		clear(a.shaped)
		a.shapedBytes = 0
		clear(a.resolved)
		a.resolvedBytes = 0
		clear(a.entries)
		clear(a.glyphScratch[:cap(a.glyphScratch)])
		a.packer.reset()
		a.whiteOK = false
	}
}

// TextQuads appends a quad per inked glyph of text, whose top-left is at pos, to
// dst. Glyphs wholly outside the device pixel columns minX to maxX are left
// out, so a string far wider than the screen costs what is visible of it. It
// reports false with dst unchanged when the string has to take the whole-run
// texture path instead: a character the shaper found no glyph for, or a glyph
// a coverage atlas cannot hold, such as a colour emoji.
func (a *GlyphAtlas) TextQuads(dst []GlyphQuad, text *canvas.Text, pos granio.Position, pixScale, minX, maxX float32, tex AtlasTexture) ([]GlyphQuad, bool) {
	originX := float32(math.Round(float64(pos.X * pixScale)))
	originY := float32(math.Round(float64(pos.Y * pixScale)))
	key := atlasShapeKey(text, pixScale)
	run, hit := a.resolved[key]
	if hit && run.x == originX && run.left == minX && run.right == maxX {
		if run.fallback {
			return dst, false
		}
		if run.y == originY {
			return append(dst, run.quads...), true
		}
		// Integral baselines translate exactly during vertical scrolling.
		// Reposition fractional combining marks via the original rounding path.
		if run.integral && exactPixelRange(originY) && exactPixelRange(run.y) {
			return appendShiftedQuads(dst, run, originY), true
		}
	}

	var glyphs []PlacedGlyph
	if len(key.text) > maxCachedTextBytes {
		// Keep only visible placements. Even off-screen .notdef glyphs
		// require the whole-run fallback, so inspect the complete input.
		a.glyphScratch = a.glyphScratch[:0]
		valid, anyGlyph := true, false
		WalkGlyphs(key.face.Fonts, key.text, key.size, pixScale, key.style, func(g PlacedGlyph) {
			anyGlyph = true
			if g.Face == nil || g.Glyph.GlyphID == 0 {
				valid = false
			} else if valid && g.inColumns(originX+g.X, pixScale, minX, maxX) {
				a.glyphScratch = append(a.glyphScratch, g)
			}
		})
		glyphs = a.glyphScratch
		if cap(glyphs) > maxRetainedGlyphs {
			a.glyphScratch = nil
		}
		if !valid || !anyGlyph {
			return dst, false
		}
	} else {
		var ok bool
		glyphs, ok = a.shape(key)
		if !ok {
			return dst, false
		}
	}

	steps, start := subpixelSteps(pixScale), len(dst)
	retriedFull := false
	for {
		side, resets := a.Size(), a.resets
		integral := true
		for _, pg := range glyphs {
			x := originX + pg.X
			if !pg.inColumns(x, pixScale, minX, maxX) {
				continue
			}
			ix, sub := snapX(x, steps)
			e, ok := a.glyph(pg, sub, text.TextSize, pixScale, tex)
			if !ok {
				// A colour glyph may leave the visible span after scrolling.
				a.keepQuads(key, resolvedRun{x: originX, left: minX, right: maxX, fallback: true})
				return dst[:start], false
			}
			if a.resets != resets {
				break // queued quads refer to a previous texture
			}
			if e.empty() {
				continue
			}
			integral = integral && exactPixelRange(pg.Y) && pg.Y == float32(int(pg.Y))
			x1 := float32(ix + e.bearX)
			y1 := float32(math.Round(float64(originY+pg.Y))) + float32(e.bearY)
			size := float32(side)
			dst = append(dst, GlyphQuad{
				X1: x1, Y1: y1, X2: x1 + float32(e.width), Y2: y1 + float32(e.height),
				U1: float32(e.x) / size, V1: float32(e.y) / size,
				U2: float32(e.x+e.width) / size, V2: float32(e.y+e.height) / size,
			})
		}
		if a.resets == resets {
			a.keepQuads(key, resolvedRun{x: originX, y: originY, left: minX, right: maxX, integral: integral, quads: dst[start:]})
			return dst, true
		}
		dst = dst[:start]
		if a.Size() == side {
			if retriedFull {
				return dst, false
			}
			retriedFull = true
		}
	}
}

func appendShiftedQuads(dst []GlyphQuad, run resolvedRun, originY float32) []GlyphQuad {
	dy := originY - run.y
	for _, q := range run.quads {
		q.Y1 += dy
		q.Y2 += dy
		dst = append(dst, q)
	}
	return dst
}

// Keep coordinates well inside float32's exact integer range after addition.
func exactPixelRange(v float32) bool { return v >= -maxExactPixel && v <= maxExactPixel }

type resolvedRun struct {
	x, y, left, right float32
	integral          bool
	fallback          bool
	quads             []GlyphQuad
}

func (a *GlyphAtlas) keepQuads(key shapedKey, r resolvedRun) {
	cost := len(key.text) + int(unsafe.Sizeof(key)+unsafe.Sizeof(r)) + len(r.quads)*int(unsafe.Sizeof(GlyphQuad{}))
	if cost > resolvedBudget/4 {
		return
	}
	if a.resolved == nil {
		a.resolved = make(map[shapedKey]resolvedRun)
	}
	prev, exists := a.resolved[key]
	if exists {
		// Horizontal scrolling must replace the old span, not accumulate views.
		a.resolvedBytes -= len(key.text) + int(unsafe.Sizeof(key)+unsafe.Sizeof(r)) + cap(prev.quads)*int(unsafe.Sizeof(GlyphQuad{}))
	}
	if a.resolvedBytes+cost > resolvedBudget {
		clear(a.resolved)
		a.resolvedBytes = 0
	}
	if cap(prev.quads) != len(r.quads) {
		prev.quads = make([]GlyphQuad, len(r.quads))
	}
	copy(prev.quads, r.quads)
	r.quads = prev.quads
	a.resolved[key] = r
	a.resolvedBytes += cost
}

// White returns the texture coordinate at the centre of the solid block plain
// rectangles sample, packing it first if need be. Sampling the centre of a 3x3
// keeps every bilinear neighbour inside the block, so the empty pad the packer
// leaves around it can never bleed in.
func (a *GlyphAtlas) White(tex AtlasTexture) (u, v float32, ok bool) {
	if !a.whiteOK {
		x, y, ok := a.place(whiteBlock, whiteBlock, tex)
		if !ok {
			return 0, 0, false
		}
		img := image.NewRGBA(image.Rect(0, 0, whiteBlock, whiteBlock))
		for i := range img.Pix {
			img.Pix[i] = 0xff
		}
		tex.UploadGlyph(img, x, y)
		a.whiteX, a.whiteY, a.whiteOK = x, y, true
	}
	size := float32(a.Size())
	return (float32(a.whiteX) + whiteCentre) / size, (float32(a.whiteY) + whiteCentre) / size, true
}

// Size is the side of the square texture the atlas packs into, which a
// painter allocates before anything is uploaded.
func (a *GlyphAtlas) Size() int {
	return a.packer.side()
}

func atlasShapeKey(text *canvas.Text, pixScale float32) shapedKey {
	face := CachedFontFace(text.TextStyle, text.FontSource, text)
	return shapedKey{text: text.Text, face: face, size: text.TextSize, scale: pixScale, style: text.TextStyle}
}

func (a *GlyphAtlas) shape(key shapedKey) ([]PlacedGlyph, bool) {
	if e, ok := a.shaped[key]; ok {
		return e.glyphs, e.ok
	}

	a.glyphScratch = a.glyphScratch[:0]
	WalkGlyphs(key.face.Fonts, key.text, key.size, key.scale, key.style,
		func(g PlacedGlyph) { a.glyphScratch = append(a.glyphScratch, g) })
	var e shapedEntry
	e.ok = len(a.glyphScratch) > 0 && shapeable(a.glyphScratch)
	cost := int64(len(key.text)) + int64(unsafe.Sizeof(key)+unsafe.Sizeof(e))
	if e.ok {
		cost += int64(len(a.glyphScratch)) * int64(unsafe.Sizeof(PlacedGlyph{}))
	}
	if cost > shapedBudget/4 || cap(a.glyphScratch) > maxRetainedGlyphs {
		// Avoid a second copy, and release oversized scratch space after use.
		glyphs := a.glyphScratch
		a.glyphScratch = nil
		if !e.ok {
			return nil, false
		}
		return glyphs, true
	}
	if e.ok {
		// New short labels normally need only the resolved quads. Retain
		// placements if a second view needs them, e.g. on horizontal scroll.
		if _, seen := a.resolved[key]; !seen && len(a.glyphScratch) <= maxResolvedGlyphs {
			return a.glyphScratch, true
		}
		e.glyphs = make([]PlacedGlyph, len(a.glyphScratch))
		copy(e.glyphs, a.glyphScratch)
	}
	if a.shaped == nil {
		a.shaped = make(map[shapedKey]shapedEntry)
	} else if len(a.shaped) >= shapedCacheMax || a.shapedBytes+cost > shapedBudget {
		clear(a.shaped)
		a.shapedBytes = 0
	}
	a.shaped[key] = e
	a.shapedBytes += cost
	return e.glyphs, e.ok
}

// glyph returns where a glyph lives in the atlas when drawn sub/64 of a pixel
// right of a whole pixel, rasterising and uploading it on first use. The second
// result is false when the glyph could not be placed at all, which sends the
// caller to the whole-run fallback.
func (a *GlyphAtlas) glyph(pg PlacedGlyph, sub int, fontSize, pixScale float32, tex AtlasTexture) (glyphEntry, bool) {
	key := newGlyphKey(pg.Face, pg.Glyph.GlyphID, fontSize, pixScale, sub)
	if e, ok := a.entries[key]; ok {
		return e, !e.unsupported
	}
	if a.entries == nil {
		a.entries = make(map[glyphKey]glyphEntry)
	}

	// Colour glyphs - emoji, in practice - carry bitmap or SVG data a coverage
	// atlas cannot represent. The answer is cached along with everything else,
	// because GlyphData is far too expensive to ask once a frame.
	outline, ok := pg.Face.GlyphData(pg.Glyph.GlyphID).(font.GlyphOutline)
	if !ok {
		a.entries[key] = glyphEntry{unsupported: true}
		return glyphEntry{}, false
	}

	// Ink bounds in destination pixels, relative to the pen position and
	// baseline. Height is measured downwards from YBearing, so it is negative.
	relX := fixed266ToFloat32(pg.Glyph.XBearing) * pixScale
	relY := fixed266ToFloat32(pg.Glyph.YBearing) * pixScale
	inkW := fixed266ToFloat32(pg.Glyph.Width) * pixScale
	inkH := -fixed266ToFloat32(pg.Glyph.Height) * pixScale
	if inkW <= 0 || inkH <= 0 { // a space, or anything else with no ink
		a.entries[key] = glyphEntry{}
		return glyphEntry{}, true
	}

	// Rasterise at an origin chosen so the ink, shifted right by the sub-pixel
	// offset and with a pixel of room for the antialiased edge, lands inside the
	// bitmap. The offset is under a pixel and folded into the floor, so the
	// width below still has room for it.
	subX := float32(sub) / subpixelUnits
	originX := 1 - int(math.Floor(float64(relX+subX)))
	originY := 1 + int(math.Ceil(float64(relY)))
	w := int(math.Ceil(float64(inkW))) + 3
	h := int(math.Ceil(float64(inkH))) + 3

	x, y, ok := a.place(w, h, tex)
	if !ok {
		return glyphEntry{}, false // larger than the atlas itself
	}
	img := a.glyphBitmap(w, h)
	if !a.drawOutline(img, outline, pg, fontSize, pixScale, originX, originY, subX) {
		RasteriseGlyph(img, pg, color.White, fontSize, pixScale, originX, originY, subX)
	}
	tex.UploadGlyph(img, x, y)

	e := glyphEntry{x: x, y: y, width: w, height: h, bearX: -originX, bearY: -originY}
	a.entries[key] = e
	return e, true
}

const maxGlyphBitmap = 64 << 10

// Only called for sizes which fit the atlas. Clear reused pixels including
// the transparent border sampled by the texture filter.
func (a *GlyphAtlas) glyphBitmap(w, h int) *image.RGBA {
	n := w * h * 4
	if n > maxGlyphBitmap {
		return image.NewRGBA(image.Rect(0, 0, w, h))
	}
	if cap(a.bitmap.Pix) < n {
		a.bitmap.Pix = make([]byte, n, min(maxGlyphBitmap, 2*n))
	} else {
		a.bitmap.Pix = a.bitmap.Pix[:n]
		clear(a.bitmap.Pix)
	}
	a.bitmap.Stride = w * 4
	a.bitmap.Rect = image.Rect(0, 0, w, h)
	return &a.bitmap
}

func (a *GlyphAtlas) drawOutline(img *image.RGBA, outline font.GlyphOutline, pg PlacedGlyph, size, scale float32, x, y int, subX float32) bool {
	if len(img.Pix) > maxGlyphBitmap || !a.raster.begin(img, scale) {
		return false
	}
	defer func() { a.raster.scanner.Dest = nil }()
	// Match the 26.6 offset conversion performed by RasteriseGlyph.
	left := float32(x) + fixed266ToFloat32(float32ToFixed266(subX/scale))*scale
	if !a.raster.add(outline.Segments, size*scale/float32(pg.Face.Upem()), left, float32(y)) {
		return false
	}
	a.raster.paint(color.White)
	return true
}

// place reserves w by h texels, emptying a full atlas first, and growing it
// if it has not grown yet. Quads already queued point at the old contents, so
// they are drawn before anything is overwritten.
func (a *GlyphAtlas) place(w, h int, tex AtlasTexture) (x, y int, ok bool) {
	if w <= 0 || h <= 0 || w > AtlasMaxSize-atlasPad || h > AtlasMaxSize-atlasPad {
		return 0, 0, false
	}
	if x, y, ok = a.packer.add(w, h); ok {
		return x, y, true
	}
	tex.FlushGlyphs()
	if side := a.packer.side(); side < AtlasMaxSize {
		a.packer.size = side * 2
		for a.packer.size < max(w, h)+atlasPad {
			a.packer.size *= 2
		}
		tex.ResizeAtlas(a.packer.size)
	}
	a.packer.reset()
	clear(a.entries)
	clear(a.resolved)
	a.resolvedBytes = 0
	a.whiteOK = false
	a.resets++
	return a.packer.add(w, h)
}

// shapedKey identifies one shaped string: the text and everything else the
// shaper reads. The face is the cached *FontCacheItem pointer, whose identity
// is stable until the font caches are cleared - a theme or font change hands
// out new pointers, orphaning (not corrupting) old entries.
type shapedKey struct {
	text  string
	face  *FontCacheItem
	size  float32
	scale float32
	style granio.TextStyle
}

// shapedEntry is one cached shaping result. ok is false when the string has to
// take the whole-run texture path (an emoji, in practice), cached so the
// losing shape is not re-run every frame just to fail again.
type shapedEntry struct {
	glyphs []PlacedGlyph
	ok     bool
}

// inColumns reports whether any of the glyph's ink, with its pen at x, can land
// between the device pixel columns minX and maxX. The pad covers the bitmap's
// antialiased border and the sub-pixel shift it is rasterised at.
func (pg PlacedGlyph) inColumns(x, pixScale, minX, maxX float32) bool {
	const pad = 2
	left := x + fixed266ToFloat32(pg.Glyph.XBearing)*pixScale
	right := left + fixed266ToFloat32(pg.Glyph.Width)*pixScale
	if right < left {
		left, right = right, left
	}
	return right+pad >= minX && left-pad <= maxX
}

// shapeable reports whether a shaped string is a candidate for the atlas at
// all. Glyph 0 means the shaper found nothing, which DrawString renders by
// substituting a replacement character from another face - a second shaping
// path this deliberately does not grow. Whether the glyphs themselves fit is
// the atlas's answer, and a cached one.
//
// Such strings fall back whole rather than getting a second colour atlas beside
// this one. Mixed emoji and text then costs one texture per such label, which is
// what every label cost before this existed; a colour atlas is only worth
// building for an app that is mostly emoji.
func shapeable(glyphs []PlacedGlyph) bool {
	for _, pg := range glyphs {
		if pg.Glyph.GlyphID == 0 || pg.Face == nil {
			return false
		}
	}
	return true
}

// glyphKey identifies one rasterised glyph. The size folds in the canvas scale
// because that is what the rasteriser is given, and it is fixed point so two
// sizes a hair apart cannot collide through float rounding. The sub-pixel
// offset is kept in 64ths rather than as a phase index, because the number of
// phases depends on the scale and the same index would mean different offsets.
type glyphKey struct {
	face *font.Face
	gid  font.GID
	size int32 // fontSize * pixScale in 26.6 fixed point
	sub  int   // horizontal offset the bitmap was rasterised at, in 64ths of a pixel
}

func newGlyphKey(face *font.Face, gid font.GID, fontSize, pixScale float32, sub int) glyphKey {
	return glyphKey{face: face, gid: gid, size: int32(fontSize * pixScale * subpixelUnits), sub: sub}
}

// subpixelSteps is how many horizontal positions within a device pixel a glyph
// is cached at. Snapping each glyph to the nearest one keeps spacing within an
// eighth of a logical pixel of where the shaper put it. Denser screens need
// fewer steps for that, and their glyphs cover more texels, so the steps
// shrink as the scale grows and the atlas holds about as much text at any
// density: four at 1x, two at 2x and 3x, one from 4x.
func subpixelSteps(pixScale float32) int {
	return max(1, min(subpixelPerPoint, int(math.Ceil(float64(subpixelPerPoint/pixScale)))))
}

// snapX splits a pen position in device pixels into the whole pixel its quad
// is placed at and the offset, in 64ths of a pixel, its bitmap is rasterised
// at: the nearest of steps evenly spaced positions. Rounding up past the last
// position moves on to the next whole pixel, and negative positions (text
// scrolled off the left edge) floor like any other.
func snapX(x float32, steps int) (pixel, sub int) {
	n := int(math.Round(float64(x) * float64(steps)))
	pixel, phase := n/steps, n%steps
	if phase < 0 {
		pixel, phase = pixel-1, phase+steps
	}
	return pixel, phase * subpixelUnits / steps
}

// glyphEntry is where a glyph landed in the atlas and how its bitmap sits
// relative to the pen position and baseline it was rasterised from.
type glyphEntry struct {
	x, y          int // top-left in atlas pixels
	width, height int
	// bearX and bearY offset the quad from the whole pixel the pen position was
	// snapped to and the baseline; any fraction is inside the bitmap.
	bearX, bearY int
	// unsupported marks a glyph a coverage atlas cannot hold - a colour emoji,
	// in practice. It is cached like any other entry so the decision is made
	// once per glyph rather than once per glyph per frame.
	unsupported bool
}

// empty reports a glyph with no ink - a space, most often - which needs no quad.
func (e glyphEntry) empty() bool { return e.width == 0 || e.height == 0 }

// atlasPacker fills the atlas with the shelf algorithm: rectangles are laid
// left to right in a row whose height is set by the tallest one placed in it,
// and a full row starts a new one below.
//
// Shelves rather than a skyline or a full bin packer, because glyphs of one font
// size are all much the same height, so a shelf wastes very little, and the
// whole structure is three ints. If mixed body and heading sizes ever fragment
// this badly enough to matter, the atlas simply resets and repacks - the
// upgrade path is a skyline packer, not a rewrite of the callers.
type atlasPacker struct {
	size        int // side of the square being filled; zero means AtlasSize
	penX        int // left edge of the next free slot on the current shelf
	shelfY      int // top of the current shelf
	shelfHeight int
}

// add reserves a w by h slot, reporting where it went. It fails only when the
// atlas is full, which the caller answers by resetting and starting again.
//
// The reservation is a pixel wider and taller than asked for, so neighbours are
// always separated whether they sit side by side or on adjacent shelves.
func (p *atlasPacker) add(w, h int) (x, y int, ok bool) {
	side := p.side()
	slotW, slotH := w+atlasPad, h+atlasPad
	if w <= 0 || h <= 0 || slotW > side || slotH > side {
		return 0, 0, false
	}
	if p.penX+slotW > side { // shelf full, open the next one
		p.shelfY += p.shelfHeight
		p.shelfHeight = 0
		p.penX = 0
	}
	if slotH > p.shelfHeight {
		// A taller glyph grows the shelf rather than opening a new one, which
		// would waste everything already placed on this one. Glyphs already on
		// the shelf start at its top, so growing it downwards cannot disturb them.
		if p.shelfY+slotH > side {
			return 0, 0, false
		}
		p.shelfHeight = slotH
	}
	x, y = p.penX, p.shelfY
	p.penX += slotW
	return x, y, true
}

// reset empties the atlas, keeping its size. Callers must draw anything
// already queued against the old contents first, and forget every glyphEntry
// they hold.
func (p *atlasPacker) reset() {
	p.penX, p.shelfY, p.shelfHeight = 0, 0, 0
}

func (p *atlasPacker) side() int {
	if p.size == 0 {
		return AtlasSize
	}
	return p.size
}
