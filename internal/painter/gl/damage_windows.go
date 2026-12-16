//go:build windows && !wasm && !test_web_driver

package gl

import (
	"image"
	"image/color"
	"math"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/internal"
	"github.com/Uzer007-admin/granio/v3/internal/cache"
	paint "github.com/Uzer007-admin/granio/v3/internal/painter"
	"github.com/Uzer007-admin/granio/v3/theme"
)

// DamageFrame compares consecutive opaque DXGI frames. A single ordered list
// doubles as the replay queue and the previous frame. Replacing a primitive,
// moving it, reordering it or changing its clip damages both old and new ink.
type DamageFrame struct {
	Painter
	p                         *painter
	items                     []damageItem
	next, changedRuns, moving int
	shift                     image.Point
	bounds, dirty             image.Rectangle
	size                      granio.Size
	scale                     float32
	background                [4]float32
	fonts                     uint64
	valid, unsupported        bool
	cooldown, consecutiveFull int
}

// No resource interfaces or mutable color pointers in the comparison.
// Only known concrete pointer types are admitted to obj.
type damageItem struct {
	obj                 granio.CanvasObject
	pos                 granio.Position
	size                granio.Size
	clip                internal.ClipItem
	clipped, measureInk bool
	ink                 image.Rectangle
	fill, stroke        uint64
	width, aspect       float32
	parameters          [2]float64
	texture             cache.TextureStamp
	radii               granio.CornerRadii
	text                string
	style               granio.TextStyle
	align               granio.TextAlign
}

// Invalidate forces the next eligible frame to repaint the entire surface.
func (f *DamageFrame) Invalidate() {
	f.valid = false
}

// Begin checks the frame geometry and selects the retained opaque path.
func (f *DamageFrame) Begin(target Painter, size granio.Size, texScale float32, width, height int) bool {
	if f.cooldown > 0 {
		f.valid = false
		f.cooldown--
		return false
	}
	p, ok := target.(*painter)
	if !ok || glDebug || p.windowSurface != WindowSurfaceLegacy || texScale <= 0 || width <= 0 || height <= 0 {
		f.Invalidate()
		return false
	}
	p.SetFrameBufferScale(texScale)
	fw, fh := p.scaleFrameSize(size)
	if fw != float32(width) || fh != float32(height) || p.fbHeight != height {
		f.Invalidate()
		return false
	}
	bg := [4]float32{}
	bg[0], bg[1], bg[2], bg[3] = p.windowClearColor()
	fonts := paint.FontGeneration()
	bounds := image.Rect(0, 0, width, height)
	f.dirty = image.Rectangle{}
	if !f.valid || f.p != p || f.size != size || f.bounds != bounds || f.scale != p.pixScale || f.background != bg || f.fonts != fonts {
		f.dirty = bounds
		clear(f.items)
		f.items = f.items[:0]
	}
	// A new glyph can upload during bounds calculation, before Clear.
	p.bindings.reset()
	p.atlasAlignment = 0
	p.atlas.BeginFrame()
	f.p, f.Painter, f.size, f.bounds, f.scale, f.background, f.fonts = p, p, size, bounds, p.pixScale, bg, fonts
	f.next, f.unsupported, f.valid = 0, false, false
	f.changedRuns = 0
	f.shift = image.Point{}
	return true
}

func (f *DamageFrame) vectorInk(box image.Rectangle, pos granio.Position, size granio.Size) image.Rectangle {
	// Match vecRectCoordsWithPad, including the antialias skirt and snapping.
	pad := 2 + int(math.Ceil(math.Round(float64(edgeSoftness*f.scale))*float64(f.scale)))
	return box.Intersect(f.pixels(pos, size).Inset(-pad))
}

// ClipItem already carries the intersection of all ancestor clips.
func (*DamageFrame) Clear()                                     {}
func (*DamageFrame) StartClipping(granio.Position, granio.Size) {}
func (*DamageFrame) StopClipping()                              {}

func damageColor(c color.Color) uint64 {
	if c == nil {
		return 0
	}
	r, g, b, a := c.RGBA()
	return uint64(r)<<48 | uint64(g)<<32 | uint64(b)<<16 | uint64(a)
}

func (f *DamageFrame) pixels(pos granio.Position, size granio.Size) image.Rectangle {
	return image.Rect(int(math.Round(float64(pos.X*f.scale))), int(math.Round(float64(pos.Y*f.scale))),
		int(math.Round(float64((pos.X+size.Width)*f.scale))), int(math.Round(float64((pos.Y+size.Height)*f.scale))))
}

// Paint records a primitive and accumulates old and new ink in device pixels.
func (f *DamageFrame) Paint(obj granio.CanvasObject, pos granio.Position, _ granio.Size, clip *internal.ClipItem) {
	if f.unsupported || !obj.Visible() {
		return
	}
	switch obj.(type) {
	case granio.Widget, *granio.Container:
		return
	}
	item := damageItem{obj: obj, pos: pos, size: obj.Size()}
	if !inPaintClip(pos, item.size, f.size, clip) {
		return
	}
	box := f.bounds
	if clip != nil {
		item.clipped = true
		item.clip = *clip
		box = box.Intersect(f.pixels(clip.Rect()))
		if box.Empty() {
			return
		}
	}
	textured := false
	switch o := obj.(type) {
	case *canvas.Rectangle:
		if paint.IsShadowVisible(o.Shadow) || o.Aspect < 0 {
			f.unsupported = true
			return
		}
		item.fill, item.stroke = damageColor(o.FillColor), damageColor(o.StrokeColor)
		item.width, item.aspect, item.radii = o.StrokeWidth, o.Aspect, o.EffectiveCornerRadii(item.size)
		item.ink = f.vectorInk(box, pos, item.size)
	case *canvas.Circle:
		if paint.IsShadowVisible(o.Shadow) {
			f.unsupported = true
			return
		}
		item.fill, item.stroke, item.width = damageColor(o.FillColor), damageColor(o.StrokeColor), o.StrokeWidth
		item.ink = f.vectorInk(box, pos, item.size)
	case *canvas.Text:
		if o.FontSource != nil || len(o.Text) > 16<<10 {
			f.unsupported = true
			return
		}
		ink := o.Color
		if ink == nil {
			ink = theme.Color(theme.ColorNameForeground)
		}
		item.fill, item.text, item.style, item.align, item.width = damageColor(ink), o.Text, o.TextStyle, o.Alignment, o.TextSize
		// The actual atlas quads include negative bearings and combining marks.
		// Reuse the exact extent while layout, clip, text and font are stable.
		if f.next < len(f.items) {
			old := &f.items[f.next]
			item.ink = old.ink
			if item == *old {
				f.next++
				return
			}
			// A sibling appearing or disappearing shifts later indices.
			// Those mismatches do not indicate mass text replacement.
			if old.obj == o {
				f.changedRuns++
			}
		}
		if f.dirty == f.bounds || f.changedRuns > 4 {
			// A full frame or a list scroll should shape each run only once.
			// Cover its clip now, then learn the precise ink during replay.
			item.ink, item.measureInk = box, true
		} else {
			item.ink = f.textBounds(o, pos, clip, box)
		}
	case *canvas.Line:
		item.stroke, item.width = damageColor(o.StrokeColor), o.StrokeWidth
		item.parameters = [2]float64{float64(o.Position2.X - o.Position1.X), float64(o.Position2.Y - o.Position1.Y)}
		item.ink = box.Intersect(f.pixels(pos, item.size).Inset(-3 - int(math.Ceil(float64(o.StrokeWidth*f.scale)))))
	case *canvas.LinearGradient:
		// Gradients are determined by their geometry and colors. Refreshing
		// a list can evict both edge gradients without changing either.
		item.fill, item.stroke = damageColor(o.StartColor), damageColor(o.EndColor)
		item.parameters[0] = o.Angle
		item.ink = box.Intersect(f.pixels(pos, item.size).Inset(-3))
	case *canvas.RadialGradient:
		item.fill, item.stroke = damageColor(o.StartColor), damageColor(o.EndColor)
		item.parameters = [2]float64{o.CenterOffsetX, o.CenterOffsetY}
		item.ink = box.Intersect(f.pixels(pos, item.size).Inset(-3))
	case *canvas.Image:
		item.width, item.aspect = o.CornerRadius, o.Aspect()
		item.parameters = [2]float64{o.Alpha(), float64(o.FillMode)}
		textured = true
	case *canvas.Raster:
		item.parameters[0] = o.Alpha()
		textured = true
	default:
		// Never infer damage for shaders, filters, shadows or unknown geometry.
		f.unsupported = true
		return
	}
	if textured {
		item.ink = box.Intersect(f.pixels(pos, item.size).Inset(-3))
		// A pending subimage update keeps the name, but the prior pixels
		// are no longer valid for damage suppression.
		if r, ok := obj.(*canvas.Raster); !ok || f.p == nil || !f.p.rasters[r].dirty {
			item.texture = cache.ObjectTextureStamp(obj)
		}
	}
	if f.next >= 1024 {
		f.unsupported = true
		return
	}
	if f.next == len(f.items) {
		f.shift = image.Point{}
		f.items = append(f.items, item)
		f.dirty = f.dirty.Union(item.ink)
	} else {
		old := &f.items[f.next]
		if textured && item.texture == (cache.TextureStamp{}) || *old != item {
			f.recordMove(old, &item)
			f.dirty = f.dirty.Union(old.ink).Union(item.ink)
			*old = item
		}
	}
	f.next++
}

// A translation is safe only when the old rasterized shape fits the new
// pixels exactly. A fractional pixel shift, a cut edge or a style change
// needs another draw, even when the dirty rectangles have the same size.
func (f *DamageFrame) recordMove(old, item *damageItem) {
	f.shift = image.Point{}
	if !f.dirty.Empty() || old.obj != item.obj || old.pos == item.pos || old.ink.Empty() || item.ink.Empty() {
		return
	}
	switch item.obj.(type) {
	case *canvas.Rectangle, *canvas.Circle:
	default:
		return
	}
	if item.aspect != 0 || item.clipped || old.clipped {
		return
	}
	dx, dy := float64((item.pos.X-old.pos.X)*f.scale), float64((item.pos.Y-old.pos.Y)*f.scale)
	if dx != math.Round(dx) || dy != math.Round(dy) {
		return
	}
	delta := image.Pt(int(dx), int(dy))
	if old.ink.Add(delta) != item.ink || f.pixels(old.pos, old.size).Add(delta) != f.pixels(item.pos, item.size) {
		return
	}
	translated := *old
	translated.pos, translated.ink = item.pos, item.ink
	if translated == *item {
		f.shift, f.moving = delta, f.next
	}
}

// TakeTranslation completes an isolated move on a uniform background.
// Copying the union from one step behind includes both the shape and the
// clean background to erase its trail. Otherwise Render must replay the ink.
func (f *DamageFrame) TakeTranslation() (image.Rectangle, image.Point) {
	if !f.CanTranslate(f.dirty) {
		return image.Rectangle{}, image.Point{}
	}
	f.valid, f.consecutiveFull = true, 0
	return f.dirty, f.shift
}

// CanTranslate checks an optional larger copy against this frame's actual
// ink. Stale regions in a rotating buffer can include unrelated siblings.
func (f *DamageFrame) CanTranslate(r image.Rectangle) bool {
	delta := f.shift
	if delta == (image.Point{}) || f.unsupported || f.next != len(f.items) ||
		r.Empty() || !f.dirty.In(r) || !r.In(f.bounds) || r.Dx()*r.Dy() > f.bounds.Dx()*f.bounds.Dy()/8 {
		return false
	}
	source := r.Sub(delta)
	if !source.In(f.bounds) {
		return false
	}
	for i := range f.items {
		other := &f.items[i]
		if i == f.moving || (!other.ink.Overlaps(r) && !other.ink.Overlaps(source)) {
			continue
		}
		// A solid panel behind the object is equivalent to the clear
		// color away from its frame. Never move a foreground sibling.
		if _, ok := other.obj.(*canvas.Rectangle); ok && i < f.moving && other.aspect == 0 &&
			other.width == 0 && other.radii == (granio.CornerRadii{}) && uint16(other.fill) == 0xffff {
			inner := f.pixels(other.pos, other.size).Inset(2).Intersect(other.ink)
			if r.In(inner) && source.In(inner) {
				continue
			}
		}
		return false
	}
	return true
}

func (f *DamageFrame) textBounds(o *canvas.Text, pos granio.Position, clip *internal.ClipItem, box image.Rectangle) image.Rectangle {
	if o.Text == "" {
		return image.Rectangle{}
	}
	if o.TextStyle.Underline || o.TextStyle.Strikethrough || !glyphAtlasSupported {
		return box
	}
	f.p.requireContext()
	pos, _ = textOrigin(o, pos)
	if !f.p.textQuads(o, pos, f.size, clip) {
		return box
	}
	return f.glyphBounds(box)
}

func (f *DamageFrame) glyphBounds(box image.Rectangle) image.Rectangle {
	var bounds image.Rectangle
	for _, q := range f.p.quadScratch {
		bounds = bounds.Union(image.Rect(int(q.X1), int(q.Y1), int(q.X2), int(q.Y2)))
	}
	if bounds.Empty() {
		return bounds
	}
	return box.Intersect(bounds.Inset(-1))
}

// WithDeferredContext lets an unchanged DXGI frame run entirely on the CPU.
// Binding is required before texture destruction, glyph uploads or rendering.
func WithDeferredContext(target Painter, bind, frame func()) {
	p, ok := target.(*painter)
	if !ok || p.bindContext != nil {
		bind()
		frame()
		return
	}
	p.bindContext = bind
	defer func() { p.bindContext = nil }()
	frame()
}

func (f *DamageFrame) renderRegion() image.Rectangle {
	r := f.dirty
	if r.Empty() || r.Dx()*r.Dy()*4 < f.bounds.Dx()*f.bounds.Dy()*3 {
		f.consecutiveFull = 0
		return r
	}
	// A sustained full-window scroll pays for the scan but cannot use the
	// partial blit. Take the normal path for a short run of requested frames
	// before sampling again. Never schedule an extra refresh for this.
	f.consecutiveFull++
	if f.consecutiveFull >= 3 {
		f.cooldown, f.consecutiveFull = 8, 0
	}
	return f.bounds
}

// Render returns the exact physical scissor written, or false to request
// normal full rendering. No retained pixels are read by the GL painter.
func (f *DamageFrame) Render() (image.Rectangle, bool) {
	if f.unsupported {
		*f = DamageFrame{cooldown: 32}
		return image.Rectangle{}, false
	}
	for _, old := range f.items[f.next:] {
		f.dirty = f.dirty.Union(old.ink)
	}
	clear(f.items[f.next:])
	f.items = f.items[:f.next]
	f.valid = true
	r := f.renderRegion()
	if r.Empty() {
		return r, true
	}
	p := f.p
	p.requireContext()
	// Even a redundant glViewport can wake the GPU on context release.
	p.SetOutputSize(f.bounds.Dx(), f.bounds.Dy())
	full := r == f.bounds
	if full {
		p.Clear()
	} else {
		p.clearFrame(r)
	}
	for i := range f.items {
		item := &f.items[i]
		if !item.ink.Overlaps(r) {
			continue
		}
		box := r
		var clip *internal.ClipItem
		if item.clipped {
			clip = &item.clip
			box = box.Intersect(f.pixels(clip.Rect()))
		}
		if box == f.bounds {
			p.StopClipping()
		} else {
			p.scissorRect(box)
		}
		// Visibility and clipping were checked while recording. Debug mode
		// always uses the normal painter so its counters stay meaningful.
		if item.measureInk {
			p.quadScratch = p.quadScratch[:0]
		}
		p.drawObject(item.obj, item.pos, f.size, clip)
		if item.measureInk {
			item.measureInk = false
			// Whole-run textures don't use atlas quads. Keep their clip.
			if len(p.quadScratch) > 0 {
				item.ink = f.glyphBounds(item.ink)
			}
		}
		// A Refresh or eviction removed the previous texture. Record the
		// actual upload made by this draw, never the source object's identity.
		if item.texture == (cache.TextureStamp{}) {
			switch item.obj.(type) {
			case *canvas.Image, *canvas.Raster:
				item.texture = cache.ObjectTextureStamp(item.obj)
			}
		}
	}
	p.FlushGlyphs()
	p.StopClipping()
	return r, true
}
