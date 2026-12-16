package painter

import (
	"bytes"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/go-text/render"
	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/fontscan"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/internal/async"
	"github.com/Uzer007-admin/granio/v3/internal/cache"
	"github.com/Uzer007-admin/granio/v3/lang"
	"github.com/Uzer007-admin/granio/v3/theme"
)

const (
	maxCachedRunes = 256
)

const (
	// DefaultTabWidth is the default width in spaces
	DefaultTabWidth               = 4
	UnderlineOffsetFromBaseline   = 2
	StrikethroughToBaselineFactor = 0.75

	fontTabSpaceSize = 10
	replacementChar  = 0xfffd // that’s '�'

	// emojiVariationSelector (VS16) asks for the preceding rune to be presented as emoji rather than text.
	emojiVariationSelector = '\uFE0F'
	// keycapMark encloses the preceding rune in a key, as in "0️⃣".
	keycapMark = '\u20E3'
)

var (
	fm           *fontscan.FontMap
	fontScanLock sync.Mutex
	loaded       bool
)

var (
	shaper         shaping.HarfbuzzShaper
	fontGeneration atomic.Uint64
)

// FontGeneration changes when previously issued FontCacheItems become stale.
// Painters check it once per frame, outside the glyph and text loops.
func FontGeneration() uint64 { return fontGeneration.Load() }

func loadMap() {
	loaded = true

	fm = fontscan.NewFontMap(noopLogger{})
	err := loadSystemFonts(fm)
	if err != nil {
		fm = nil // just don't fallback
	}
}

func lookupLangFont(family string, aspect font.Aspect) *font.Face {
	fontScanLock.Lock()
	defer fontScanLock.Unlock()

	if !loaded {
		loadMap()
	}
	if fm == nil {
		return nil
	}

	fm.SetQuery(fontscan.Query{Families: []string{family}, Aspect: aspect})
	l, _ := language.NewLangID(language.NewLanguage(lang.SystemLocale().LanguageString()))
	return fm.ResolveFaceForLang(l)
}

func lookupRuneFont(r rune, family string, aspect font.Aspect) *font.Face {
	fontScanLock.Lock()
	defer fontScanLock.Unlock()

	if !loaded {
		loadMap()
	}
	if fm == nil {
		return nil
	}

	fm.SetQuery(fontscan.Query{Families: []string{family}, Aspect: aspect})
	fm.SetScript(language.LookupScript(r))
	return fm.ResolveFace(r)
}

func lookupFaces(t, fallback granio.Resource, additional []granio.Resource, family string, style granio.TextStyle) (faces *dynamicFontMap) {
	f1 := loadMeasureFont(t)
	if t == fallback {
		faces = &dynamicFontMap{family: family, faces: []*font.Face{f1}}
	} else {
		f2 := loadMeasureFont(fallback)
		faces = &dynamicFontMap{family: family, faces: []*font.Face{f1, f2}}
	}

	aspect := font.Aspect{Style: font.StyleNormal}
	if style.Italic {
		aspect.Style = font.StyleItalic
	}
	if style.Bold {
		aspect.Weight = font.WeightBold
	}

	// Most labels need only the theme face. Keep the same fallback order
	// without parsing extra fonts or indexing the system fonts at startup.
	faces.pending = additional
	faces.locale = &aspect
	return faces
}

// CachedFontFace returns a Font face held in memory. These are loaded from the current theme.
func CachedFontFace(style granio.TextStyle, source granio.Resource, o granio.CanvasObject) *FontCacheItem {
	if source != nil {
		val, ok := fontCustomCache.Load(source)
		if !ok {
			face := loadMeasureFont(source)
			if face == nil {
				face = loadMeasureFont(theme.TextFont())
			}
			faces := &dynamicFontMap{family: source.Name(), faces: []*font.Face{face}}

			val = &FontCacheItem{Fonts: faces}
			fontCustomCache.Store(source, val)
		}
		return val
	}

	scope := ""
	if o != nil { // for overridden themes get the cache key right
		scope = cache.WidgetScopeID(o)
	}

	val, ok := fontCache.Load(cacheID{style: style, scope: scope})
	if !ok {
		var faces *dynamicFontMap

		th := theme.CurrentForWidget(o)
		font1 := th.Font(style)

		// The emoji resource is absent in builds with -tags no_emoji.
		var fallbacks []granio.Resource
		if emoji := theme.DefaultEmojiFont(); emoji != nil { // TODO only one emoji - maybe others too
			fallbacks = append(fallbacks, emoji)
		}
		fallbacks = append(fallbacks, theme.DefaultSymbolFont())
		switch {
		case style.Monospace:
			faces = lookupFaces(font1, theme.DefaultTextMonospaceFont(), fallbacks, fontscan.Monospace, style)
		case style.Bold:
			if style.Italic {
				faces = lookupFaces(font1, theme.DefaultTextBoldItalicFont(), fallbacks, fontscan.SansSerif, style)
			} else {
				faces = lookupFaces(font1, theme.DefaultTextBoldFont(), fallbacks, fontscan.SansSerif, style)
			}
		case style.Italic:
			faces = lookupFaces(font1, theme.DefaultTextItalicFont(), fallbacks, fontscan.SansSerif, style)
		case style.Symbol:
			th := theme.SymbolFont()
			fallback := theme.DefaultSymbolFont()
			f1 := loadMeasureFont(th)

			if th == fallback {
				faces = &dynamicFontMap{family: fontscan.SansSerif, faces: []*font.Face{f1}}
			} else {
				f2 := loadMeasureFont(fallback)
				faces = &dynamicFontMap{family: fontscan.SansSerif, faces: []*font.Face{f1, f2}}
			}
		default:
			faces = lookupFaces(font1, theme.DefaultTextFont(), fallbacks, fontscan.SansSerif, style)
		}

		val = &FontCacheItem{Fonts: faces}
		fontCache.Store(cacheID{style: style, scope: scope}, val)
	}

	return val
}

// ClearFontCache is used to remove cached fonts in the case that we wish to re-load Font faces
func ClearFontCache() {
	fontCache.Clear()
	fontCustomCache.Clear()
	parsedFonts.Clear()

	runBufferMut.Lock()
	clear(shapeCache)
	shapeBytes = 0
	shaper = shaping.HarfbuzzShaper{}
	shortSegmenter = shaping.Segmenter{}
	lastLabel = labelSegment{}
	fontGeneration.Add(1)
	runBufferMut.Unlock()
}

// DrawString draws a string into an image.
func DrawString(dst draw.Image, s string, c color.Color, f shaping.Fontmap, fontSize, scale float32, style granio.TextStyle) {
	DrawStringOffset(dst, s, c, f, fontSize, scale, style, 0)
}

// DrawStringOffset draws a string shifted left by the specified pixel offset.
func DrawStringOffset(dst draw.Image, s string, c color.Color, f shaping.Fontmap, fontSize, scale float32, style granio.TextStyle, offset int) {
	(*TextRasterizer)(nil).DrawString(dst, s, c, f, fontSize, scale, style, offset)
}

// DrawString reuses the window's outline scanner when available. A nil
// receiver selects the standalone renderer.
func (r *TextRasterizer) DrawString(dst draw.Image, s string, c color.Color, f shaping.Fontmap, fontSize, scale float32, style granio.TextStyle, offset int) {
	fallback := render.Renderer{
		FontSize: fontSize,
		PixScale: scale,
		Color:    c,
	}
	// we do not support newlines in string primitive yet, but the go-text now cuts the run
	s = strings.ReplaceAll(s, "\n", string([]rune{replacementChar}))

	advance := float32(0)
	walkString(f, s, float32ToFixed266(fontSize), style, &advance, scale, func(run shaping.Output, x, y float32) {
		yPix := int(math.Ceil(float64(y)))
		if len(run.Glyphs) == 1 && run.Glyphs[0].GlyphID == 0 {
			fallback.DrawStringAt(string([]rune{replacementChar}), dst, int(x)-offset, yPix, f.ResolveFace(replacementChar))
			return
		}

		if r == nil || !r.drawRun(dst, run, c, fontSize, scale, int(x)-offset, yPix) {
			fallback.DrawShapedRunAt(run, dst, int(x)-offset, yPix)
		}
	})
}

// PlacedGlyph is one shaped glyph together with the position DrawString would
// have rasterised it at, in destination pixels.
type PlacedGlyph struct {
	Glyph shaping.Glyph
	Face  *font.Face
	// X is the pen position, Y the baseline shared by every glyph in the string.
	X, Y float32
}

// WalkGlyphs shapes s exactly as DrawString does and reports each glyph with the
// position it would be drawn at, so a caller can rasterise and cache glyphs
// individually instead of taking a bitmap of the whole run.
//
// Glyph ID 0 is reported as-is. DrawString substitutes the replacement character
// from another face for those, which this deliberately does not do: a caller that
// cannot draw a notdef should fall back to DrawString for the whole string rather
// than have this grow a second shaping path.
func WalkGlyphs(f shaping.Fontmap, s string, fontSize, scale float32, style granio.TextStyle, cb func(PlacedGlyph)) {
	advance := float32(0)
	walkString(f, s, float32ToFixed266(fontSize), style, &advance, scale, func(run shaping.Output, x, y float32) {
		// The truncation of x and the ceiling of y mirror DrawStringOffset and
		// DrawShapedRunAt; glyphs have to land on the same pixels either way or
		// the two paths would disagree about where a string sits.
		penX := float32(int(x))
		baseline := float32(math.Ceil(float64(y)))
		for _, g := range run.Glyphs {
			cb(PlacedGlyph{
				Glyph: g,
				Face:  run.Face,
				X:     penX + fixed266ToFloat32(g.XOffset)*scale,
				Y:     baseline - fixed266ToFloat32(g.YOffset)*scale,
			})
			penX += fixed266ToFloat32(g.Advance) * scale
		}
	})
}

// RasteriseGlyph draws a single glyph into dst at the given pen position and
// baseline, using the same renderer settings as DrawString. subX shifts the
// glyph a fraction of a pixel right of x, which is how a cached bitmap carries
// the sub-pixel part of a pen position that its quad cannot.
func RasteriseGlyph(dst draw.Image, g PlacedGlyph, c color.Color, fontSize, scale float32, x, y int, subX float32) {
	r := render.Renderer{FontSize: fontSize, PixScale: scale, Color: c}
	run := shaping.Output{Face: g.Face, Glyphs: []shaping.Glyph{g.Glyph}}
	// The shaped XOffset/YOffset are already folded into the caller's x/y, so
	// they are replaced rather than applied a second time. DrawShapedRunAt scales
	// XOffset by the pixel scale, hence the division.
	run.Glyphs[0].XOffset, run.Glyphs[0].YOffset = float32ToFixed266(subX/scale), 0
	r.DrawShapedRunAt(run, dst, x, y)
}

// loadMeasureFont returns a new face for the font, which callers may use
// without locking. Faces are not safe for concurrent use, but the parsed Font
// they share is, so the parse is reused.
func loadMeasureFont(data granio.Resource) *font.Face {
	if ft, ok := parsedFonts.Load(data); ok {
		return font.NewFace(ft)
	}
	loaded, err := font.ParseTTF(bytes.NewReader(data.Content()))
	if err != nil {
		granio.LogError("font load error", err)
		return nil
	}
	parsedFonts.Store(data, loaded.Font)
	return loaded
}

// MeasureString returns how far dot would advance by drawing s with f.
// Tabs are translated into a dot location change.
func MeasureString(f shaping.Fontmap, s string, textSize float32, style granio.TextStyle) (size granio.Size, advance float32) {
	// we do not support newlines in string primitive yet, but the go-text now cuts the run
	s = strings.ReplaceAll(s, "\n", string([]rune{replacementChar}))
	return walkString(f, s, float32ToFixed266(textSize), style, &advance, 1, func(shaping.Output, float32, float32) {})
}

// RenderedTextSize looks up how big a string would be if drawn on screen.
// It also returns the distance from top to the text baseline.
func RenderedTextSize(text string, fontSize float32, style granio.TextStyle, source granio.Resource) (size granio.Size, baseline float32) {
	size, base := cache.GetFontMetrics(text, fontSize, style, source)
	if base != 0 {
		return size, base
	}

	size, base = measureText(text, fontSize, style, source)
	cache.SetFontMetrics(text, fontSize, style, source, size, base)
	return size, base
}

func fixed266ToFloat32(i fixed.Int26_6) float32 {
	return float32(float64(i) / subpixelUnits)
}

func float32ToFixed266(f float32) fixed.Int26_6 {
	return fixed.Int26_6(float64(f) * subpixelUnits)
}

func measureText(text string, fontSize float32, style granio.TextStyle, source granio.Resource) (granio.Size, float32) {
	face := CachedFontFace(style, source, nil)
	return MeasureString(face.Fonts, text, fontSize, style)
}

func tabStop(spacew, x float32, tabWidth int) float32 {
	if tabWidth <= 0 {
		tabWidth = DefaultTabWidth
	}

	tabw := spacew * float32(tabWidth)
	tabs, _ := math.Modf(float64((x + tabw) / tabw))
	return tabw * float32(tabs)
}

type shapedRun struct {
	out shaping.Output
	x   float32
}

// shapedString is what the shaper made of one string: a space, which sets the
// tab width and line metrics, then the string's runs in order with the tab
// stops between them. Shaping depends on the font size alone, not the scale, so
// measuring a string and drawing it share one.
type shapedString struct {
	space spaceMetrics
	steps []shapeStep
}

// Only these three values from the space glyph participate in layout.
// The glyph slice and the full shaping output need not live in each label.
type spaceMetrics struct {
	advance, height, ascent fixed.Int26_6
}

// shapeStep is one shaped run, or a tab stop when tab is set.
type shapeStep struct {
	out shaping.Output
	tab bool
}

type shapeKey struct {
	text  string
	faces *dynamicFontMap
	size  fixed.Int26_6
}

// Long search results can fill the byte budget well before the entry limit.
// Count retained slice capacities, including tab runs.
const (
	shapeCacheMax = 4096
	shapeBudget   = 4 << 20
)

func (s *shapedString) retainedBytes(text string) int64 {
	var glyphs int64
	for i := range s.steps {
		glyphs += int64(cap(s.steps[i].out.Glyphs))
	}
	return int64(len(text)) + int64(unsafe.Sizeof(shapeKey{})+unsafe.Sizeof(*s)+unsafe.Sizeof(s)) +
		int64(cap(s.steps))*int64(unsafe.Sizeof(shapeStep{})) + glyphs*int64(unsafe.Sizeof(shaping.Glyph{}))
}

var (
	runBuffer []shapedRun
	// shapeCache holds strings shaped for measuring until they are drawn, and
	// the other way round.
	shapeCache = make(map[shapeKey]*shapedString)
	shapeBytes int64
	// Reuse segmentation buffers only for short labels. A large document
	// must not determine how much memory the next frame retains.
	shortSegmenter shaping.Segmenter
	lastLabel      labelSegment
	// runBufferMut guards layout scratch, metrics, shapeCache and shaper.
	runBufferMut async.Mutex
)

// walkString shapes s and invokes cb once per shaped run, in left-to-right order.
// All runs share a single ascent (the max ascent of any run in the string), so that
// runs shaped in different fallback fonts (e.g. mixed-script or emoji + text)
// still align on a common baseline
func walkString(faces shaping.Fontmap, s string, textSize fixed.Int26_6, style granio.TextStyle, advance *float32, scale float32,
	cb func(run shaping.Output, x, y float32),
) (size granio.Size, base float32) {
	s = strings.ReplaceAll(s, "\r", "")

	runBufferMut.Lock()
	defer runBufferMut.Unlock()
	shaped := shapeString(faces, s, textSize)

	x := float32(0)
	spacew := scale * fontTabSpaceSize
	if style.Monospace {
		spacew = scale * fixed266ToFloat32(shaped.space.advance)
	}

	maxAscent := fixed.Int26_6(0)
	collect := func(run shaping.Output, runX float32) {
		if run.LineBounds.Ascent > maxAscent {
			maxAscent = run.LineBounds.Ascent
		}
		runBuffer = append(runBuffer, shapedRun{out: run, x: runX})
	}
	for _, step := range shaped.steps {
		if step.tab {
			x = tabStop(spacew, x, style.TabWidth)
		} else {
			x = layoutRun(step.out, x, scale, collect)
		}
	}

	y := fixed266ToFloat32(maxAscent) * scale
	for _, run := range runBuffer {
		cb(run.out, run.x, y)
	}
	clear(runBuffer)
	runBuffer = runBuffer[:0]

	*advance = x
	return granio.NewSize(*advance, fixed266ToFloat32(shaped.space.height)),
		fixed266ToFloat32(shaped.space.ascent)
}

// Keep only the segmentation of the last short, single-face label.
// ASCII digits share script and bidi properties. Even on a hit the shaper
// sees the entire new string, including kerning and contextual substitutions.
// Protected by runBufferMut, like shortSegmenter.
type labelSegment struct {
	faces *dynamicFontMap
	run   [1]shaping.Input
}

func (l *labelSegment) matches(in shaping.Input, faces *dynamicFontMap) bool {
	last := &l.run[0]
	if l.faces != faces || last.Size != in.Size || len(last.Text) != len(in.Text) {
		return false
	}
	for i, r := range in.Text {
		prev := last.Text[i]
		if r == prev {
			continue
		}
		if prev < '0' || prev > '9' || r < '0' || r > '9' {
			return false
		}
		if _, ok := last.Face.NominalGlyph(r); !ok {
			return false
		}
	}
	return true
}

func labelRuns(in shaping.Input, faces *dynamicFontMap) []shaping.Input {
	if lastLabel.matches(in, faces) {
		lastLabel.run[0].Text = in.Text
		return lastLabel.run[:]
	}
	runs := splitEmojiSequences(in, faces, &shortSegmenter)
	if len(runs) == 1 && runs[0].RunStart == 0 && runs[0].RunEnd == len(in.Text) &&
		runs[0].Direction == di.DirectionLTR && runs[0].Face == faces.faces[0] &&
		!slices.Contains(in.Text, emojiVariationSelector) && !slices.Contains(in.Text, keycapMark) {
		lastLabel.faces = faces
		lastLabel.run[0] = runs[0]
	}
	return runs
}

// shapeString returns s shaped in faces at textSize, from the cache when it has
// been shaped already. Only the painter's own font maps are cached: they are
// what every caller but tests pass, and comparable.
func shapeString(faces shaping.Fontmap, s string, textSize fixed.Int26_6) *shapedString {
	key := shapeKey{text: s, size: textSize}
	key.faces, _ = faces.(*dynamicFontMap)
	if key.faces != nil {
		if shaped, ok := shapeCache[key]; ok {
			return shaped
		}
	}

	in := shaping.Input{
		RunEnd:    1,
		Direction: di.DirectionLTR,
		Face:      faces.ResolveFace(' '),
		Size:      textSize,
	}
	shaped := &shapedString{}
	f := key.faces
	if f != nil && f.spaceFace != nil && f.spaceFace == in.Face && f.spaceSize == textSize {
		shaped.space = f.space
	} else {
		in.Text = []rune{' '}
		out := shaper.Shape(in)
		shaped.space = spaceMetrics{out.Advance, out.LineBounds.LineThickness(), out.LineBounds.Ascent}
		if f != nil {
			f.spaceFace, f.spaceSize, f.space = in.Face, textSize, shaped.space
		}
	}

	runes := []rune(s)
	in.Text = runes
	in.RunStart = 0
	in.RunEnd = len(runes)
	var runs []shaping.Input
	if len(runes) <= maxCachedRunes && f != nil {
		runs = labelRuns(in, f)
	} else {
		runs = splitEmojiSequences(in, faces, &shaping.Segmenter{})
	}
	for _, in := range runs {
		inEnd := in.RunEnd

		pending := false
		// Segment offsets are absolute, including after a script or
		// fallback font change. A tab splits just the current segment.
		for i := in.RunStart; i < inEnd; i++ {
			if in.Text[i] == '\t' {
				if pending {
					in.RunEnd = i
					shaped.steps = append(shaped.steps, shapeStep{out: shaper.Shape(in)})
				}
				shaped.steps = append(shaped.steps, shapeStep{tab: true})

				in.RunStart = i + 1
				in.RunEnd = inEnd
				pending = false
			} else {
				pending = true
			}
		}

		shaped.steps = append(shaped.steps, shapeStep{out: shaper.Shape(in)})
	}

	if key.faces != nil {
		cost := shaped.retainedBytes(s)
		if cost > shapeBudget/4 {
			return shaped // a single long line must not evict the entire UI
		}
		if len(shapeCache) >= shapeCacheMax || shapeBytes+cost > shapeBudget {
			clear(shapeCache)
			shapeBytes = 0
		}
		shapeCache[key] = shaped
		shapeBytes += cost
	}
	return shaped
}

// layoutRun places one shaped run with its pen at x, splitting out glyphs the
// font did not have so each can be drawn on its own, and returns the pen
// position after it.
func layoutRun(out shaping.Output, x, scale float32, cb func(shaping.Output, float32)) float32 {
	glyphs := out.Glyphs
	start := 0
	adv := fixed.I(0)
	for i, g := range out.Glyphs {
		if g.GlyphID == 0 {
			if start < i {
				out.Glyphs = glyphs[start:i]
				cb(out, x)
				x += fixed266ToFloat32(adv) * scale
			}

			out.Glyphs = glyphs[i : i+1]
			cb(out, x)
			x += fixed266ToFloat32(glyphs[i].Advance) * scale

			adv = 0
			start = i + 1
		}
		adv += g.Advance
	}

	if start < len(glyphs) {
		out.Glyphs = glyphs[start:]
		cb(out, x)
		x += fixed266ToFloat32(adv) * scale
		adv = 0
	}
	return x + fixed266ToFloat32(adv)*scale
}

// splitEmojiSequences segments in for the shaper, keeping any emoji sequence
// whole in a single face.
func splitEmojiSequences(in shaping.Input, faces shaping.Fontmap, seg *shaping.Segmenter) []shaping.Input {
	if !slices.Contains(in.Text[in.RunStart:in.RunEnd], emojiVariationSelector) {
		return seg.Split(in, faces) // by far the common case, split in one pass
	}

	var out []shaping.Input
	start := in.RunStart
	for i := start; i < in.RunEnd; {
		var face *font.Face
		length := emojiSequenceLen(in.Text, i, in.RunEnd)
		if length > 0 {
			face = resolveSequence(faces, in.Text[i:i+length])
		}
		if face == nil { // no sequence here, or none that one face draws better
			i++
			continue
		}

		if i > start {
			out = appendSplit(out, in, start, i, faces, seg)
		}
		out = appendSplit(out, in, i, i+length, fixedFontMap{face: face}, seg)

		i += length
		start = i
	}
	if start < in.RunEnd {
		out = appendSplit(out, in, start, in.RunEnd, faces, seg)
	}
	return out
}

// appendSplit segments the runes of in between start and end and adds the runs
// to out. They have to be copied out because seg reuses its buffers between
// calls.
func appendSplit(out []shaping.Input, in shaping.Input, start, end int, faces shaping.Fontmap,
	seg *shaping.Segmenter,
) []shaping.Input {
	in.RunStart, in.RunEnd = start, end
	return append(out, seg.Split(in, faces)...)
}

// emojiSequenceLen returns the length of the emoji sequence starting at index i,
// or 0 if none starts there. A sequence is a base rune and the variation
// selector asking for emoji presentation, plus the enclosing mark of a keycap.
func emojiSequenceLen(text []rune, i, end int) int {
	if i+1 >= end || text[i+1] != emojiVariationSelector {
		return 0
	}
	if i+2 < end && text[i+2] == keycapMark {
		return 3
	}
	return 2
}

// resolveSequence returns the one face to shape a whole emoji sequence in, or
// nil to leave the choice to the segmenter.
func resolveSequence(faces shaping.Fontmap, seq []rune) *font.Face {
	var candidates []*font.Face
	torn := false
	for _, r := range seq {
		if r == emojiVariationSelector {
			continue // ignorable, so the segmenter never asks for a face for it
		}

		face := faces.ResolveFace(r)
		if len(candidates) > 0 && face != candidates[0] {
			torn = true
		}
		candidates = append(candidates, face)
	}
	if !torn {
		return nil
	}

	for _, face := range candidates {
		if coversSequence(face, seq) {
			return face
		}
	}
	return nil
}

// coversSequence reports whether one face has a glyph for every rune of seq.
func coversSequence(face *font.Face, seq []rune) bool {
	for _, r := range seq {
		if _, ok := face.NominalGlyph(r); !ok {
			return false
		}
	}
	return true
}

// fixedFontMap is a [shaping.Fontmap] that answers with a single face, used to
// shape an emoji sequence whose face was already resolved as a whole.
type fixedFontMap struct {
	face *font.Face
}

func (f fixedFontMap) ResolveFace(rune) *font.Face {
	return f.face
}

type FontCacheItem struct {
	Fonts shaping.Fontmap
}

type cacheID struct {
	style granio.TextStyle
	scope string
}

var (
	fontCache       async.Map[cacheID, *FontCacheItem]
	fontCustomCache async.Map[granio.Resource, *FontCacheItem] // for custom resources

	// parsedFonts holds each font resource parsed once. Every style's face list
	// includes the fallback and emoji fonts, and parsing the emoji font alone
	// takes several MB, so parsing per style multiplied that.
	parsedFonts async.Map[granio.Resource, *font.Font]
)

type noopLogger struct{}

func (noopLogger) Printf(string, ...any) {}

type dynamicFontMap struct {
	faces   []*font.Face
	family  string
	pending []granio.Resource
	locale  *font.Aspect

	spaceFace *font.Face
	spaceSize fixed.Int26_6
	space     spaceMetrics
}

func (d *dynamicFontMap) ResolveFace(r rune) *font.Face {
	for _, f := range d.faces {
		if _, ok := f.NominalGlyph(r); ok {
			return f
		}
	}

	for len(d.pending) > 0 {
		resource := d.pending[0]
		d.pending = d.pending[1:]
		if f := d.tryFallback(loadMeasureFont(resource), r); f != nil {
			return f
		}
	}
	if d.locale != nil {
		local := lookupLangFont(d.family, *d.locale)
		d.locale = nil
		if f := d.tryFallback(local, r); f != nil {
			return f
		}
	}

	toAdd := lookupRuneFont(r, d.family, font.Aspect{})
	if toAdd != nil {
		// fontscan can return the same last-resort face even for a missing
		// glyph. Repeated misses must not grow the list on every lookup.
		if !slices.Contains(d.faces, toAdd) {
			d.faces = append(d.faces, toAdd)
		}
		return toAdd
	}

	return d.faces[0]
}

func (d *dynamicFontMap) tryFallback(f *font.Face, r rune) *font.Face {
	if f == nil {
		return nil
	}
	d.faces = append(d.faces, f)
	if _, ok := f.NominalGlyph(r); ok {
		return f
	}
	return nil
}
