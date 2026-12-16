package painter

import (
	"image/color"
	"image/draw"
	"unsafe"

	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/shaping"
	"github.com/srwiley/rasterx"
	"golang.org/x/image/math/fixed"
)

const (
	maxOutlineCount = 1024
)

const (
	outlinePixelLimit = 64 << 10
)

// TextRasterizer belongs to one software canvas. Changing rows can reuse
// vector outlines and scanner storage even on a full-string bitmap miss.
// The owner discards it together with the bitmaps on a font change.
type TextRasterizer struct {
	outlineRasterizer
	outlines map[outlineKey][]font.Segment
	bytes    int
}

type outlineKey struct {
	face  *font.Face
	glyph font.GID
}

const outlineBudget = 256 << 10

func (r *TextRasterizer) outline(key outlineKey) ([]font.Segment, bool) {
	if path, found := r.outlines[key]; found {
		return path, true
	}
	glyph, ok := key.face.GlyphData(key.glyph).(font.GlyphOutline)
	if !ok {
		return nil, false
	}
	// Faces may recycle their segment slices. Only retain our own copy.
	cost := len(glyph.Segments)*int(unsafe.Sizeof(font.Segment{})) + int(unsafe.Sizeof(key)+unsafe.Sizeof(glyph.Segments))
	if cost > outlineBudget/4 {
		return glyph.Segments, true
	}
	if r.outlines == nil {
		r.outlines = make(map[outlineKey][]font.Segment)
	}
	if r.bytes+cost > outlineBudget || len(r.outlines) >= maxOutlineCount {
		clear(r.outlines)
		r.bytes = 0
	}
	path := make([]font.Segment, len(glyph.Segments))
	copy(path, glyph.Segments)
	r.outlines[key] = path
	r.bytes += cost
	return path, true
}

// The atlas already has the outline for the current glyph. It only needs
// the scanner and path, without a second per-window cache of font data.
type outlineRasterizer struct {
	scanner *rasterx.ScannerGV
	path    *rasterx.Filler
}

func (r *outlineRasterizer) begin(dst draw.Image, scale float32) bool {
	bounds := dst.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 || width > outlinePixelLimit/height || scale <= 0 {
		return false
	}
	if r.scanner == nil {
		r.scanner = rasterx.NewScannerGV(width, height, dst, bounds)
		r.path = rasterx.NewFiller(width, height, r.scanner)
	} else if r.scanner.Targ.Size() != bounds.Size() {
		r.path.SetBounds(width, height)
	} else {
		r.path.Clear()
	}
	r.scanner.Dest, r.scanner.Targ = dst, bounds
	return true
}

func (r *outlineRasterizer) add(segments []font.Segment, factor, x, y float32) bool {
	// Keep the entire run in one coverage mask. Converting to 26.6 only
	// after translation preserves kerning and overlapping combining marks.
	point := func(pt opentype.SegmentPoint) fixed.Point26_6 {
		return fixed.Point26_6{X: float32ToFixed266(pt.X*factor + x), Y: float32ToFixed266(-pt.Y*factor + y)}
	}
	for _, seg := range segments {
		a := point(seg.Args[0])
		switch seg.Op {
		case opentype.SegmentOpMoveTo:
			r.path.Start(a)
		case opentype.SegmentOpLineTo:
			r.path.Line(a)
		case opentype.SegmentOpQuadTo:
			r.path.QuadBezier(a, point(seg.Args[1]))
		case opentype.SegmentOpCubeTo:
			r.path.CubeBezier(a, point(seg.Args[1]), point(seg.Args[2]))
		default:
			return false
		}
	}
	r.path.Stop(true)
	return true
}

func (r *outlineRasterizer) paint(ink color.Color) {
	r.path.SetColor(ink)
	r.path.Draw()
	r.path.SetColor(color.Transparent)
}

// drawRun only commits after all outlines are available. Mixed bitmap,
// vector and colour runs are left intact for the general renderer.
func (r *TextRasterizer) drawRun(dst draw.Image, run shaping.Output, ink color.Color, size, scale float32, startX, startY int) bool {
	if !r.begin(dst, scale) {
		return false
	}
	defer func() { r.scanner.Dest = nil }()
	factor := size * scale / float32(run.Face.Upem())
	pen := float32(startX)
	for _, g := range run.Glyphs {
		segments, ok := r.outline(outlineKey{run.Face, g.GlyphID})
		if !ok {
			return false
		}
		x := pen + fixed266ToFloat32(g.XOffset)*scale
		y := float32(startY) - fixed266ToFloat32(g.YOffset)*scale
		if !r.add(segments, factor, x, y) {
			return false
		}
		pen += fixed266ToFloat32(g.Advance) * scale
	}
	r.paint(ink)
	return true
}
