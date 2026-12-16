package painter

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"testing"

	"github.com/go-text/typesetting/shaping"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/theme"
)

func TestFontFallbackOnlyLoadsNeededFaces(t *testing.T) {
	text, symbol := theme.DefaultTextFont(), theme.DefaultSymbolFont()
	faces := lookupFaces(text, text, []granio.Resource{symbol}, "sans-serif", granio.TextStyle{})
	primary := faces.faces[0]
	for _, r := range "Поиск 2048 / Search" {
		require.Same(t, primary, faces.ResolveFace(r))
	}
	require.Len(t, faces.faces, 1)
	require.Len(t, faces.pending, 1)
	require.NotNil(t, faces.locale)

	fallback := faces.ResolveFace('⌘')
	require.NotSame(t, primary, fallback)
	require.Same(t, fallback, faces.ResolveFace('⌘'))
	require.Len(t, faces.faces, 2)
	require.Empty(t, faces.pending)
	require.NotNil(t, faces.locale, "the bundled font covers this symbol")
	require.Same(t, primary, faces.ResolveFace('A'))

	// No bundled font covers the last Unicode noncharacter. A subsequent
	// miss must not perform another locale selection or add the same face.
	faces.ResolveFace('\U0010ffff')
	require.Nil(t, faces.locale)
	count := len(faces.faces)
	faces.ResolveFace('\U0010ffff')
	require.Len(t, faces.faces, count)
}

func TestFontFallbackPreservesEmojiPriority(t *testing.T) {
	emoji := theme.DefaultEmojiFont()
	if emoji == nil {
		t.Skip("built without emoji")
	}
	text := theme.DefaultTextFont()
	faces := lookupFaces(text, text, []granio.Resource{emoji, theme.DefaultSymbolFont()}, "sans-serif", granio.TextStyle{})
	face := faces.ResolveFace('😀')
	require.NotSame(t, faces.faces[0], face)
	require.Len(t, faces.pending, 1)
	require.Same(t, face, resolveSequence(faces, []rune("1️⃣")))
	require.Same(t, face, faces.ResolveFace('😀'))
	require.NotNil(t, faces.locale)
}

func TestMixedScriptTabOffsets(t *testing.T) {
	face := CachedFontFace(granio.TextStyle{}, nil, nil)
	const label = "abc Пример\t12"
	runBufferMut.Lock()
	shaped := shapeString(face.Fonts, label, float32ToFixed266(14))
	runBufferMut.Unlock()
	text := []rune(label)
	index := 0
	for _, step := range shaped.steps {
		if step.tab {
			require.Less(t, index, len(text))
			require.Equal(t, '\t', text[index])
			index++
			continue
		}
		require.Equal(t, index, step.out.Runes.Offset)
		index += step.out.Runes.Count
	}
	require.Equal(t, len(text), index)
}

func TestShapingReusesSpaceAtMatchingFontSize(t *testing.T) {
	ClearFontCache()
	defer ClearFontCache()
	for _, style := range []granio.TextStyle{{}, {Monospace: true}, {Bold: true}} {
		face := CachedFontFace(style, nil, nil)
		for _, size := range []float32{13, 27, 13} {
			for _, s := range []string{"a\tb", "Пример текста", "abc Пример\t12", "システム 12", "abc אבג 12", "0️⃣", strings.Repeat("ж", 260)} {
				// Use a non-cached map to force fresh segmentation and metrics.
				fresh := struct{ shaping.Fontmap }{face.Fonts}
				want, advance := MeasureString(fresh, s, size, style)
				got, actual := MeasureString(face.Fonts, s, size, style)
				require.Equal(t, want, got, s)
				require.Equal(t, advance, actual, s)
			}
		}
	}
}

func TestShapeCacheBoundsVariableLengthResults(t *testing.T) {
	ClearFontCache()
	defer ClearFontCache()
	face := CachedFontFace(granio.TextStyle{}, nil, nil)
	for i := range 120 {
		MeasureString(face.Fonts, strconv.Itoa(i)+strings.Repeat("x", 1024), 14, granio.TextStyle{})
		require.LessOrEqual(t, shapeBytes, int64(shapeBudget))
	}
	require.Less(t, len(shapeCache), 120)
	before := shapeBytes
	MeasureString(face.Fonts, strings.Repeat("x", 40000), 14, granio.TextStyle{})
	require.Equal(t, before, shapeBytes)
	ClearFontCache()
	require.Zero(t, shapeBytes)
}

// TestWalkString_MeasureAndDrawShareShaping checks that a string measured and
// then drawn, at another scale, is shaped once.
func TestWalkString_MeasureAndDrawShareShaping(t *testing.T) {
	ClearFontCache()
	face := CachedFontFace(granio.TextStyle{}, nil, nil)

	MeasureString(face.Fonts, "Shaped once", 14, granio.TextStyle{})
	require.Len(t, shapeCache, 1)
	key := shapeKey{text: "Shaped once", faces: face.Fonts.(*dynamicFontMap), size: float32ToFixed266(14)}
	shaped := shapeCache[key]
	require.NotNil(t, shaped)

	DrawString(image.NewRGBA(image.Rect(0, 0, 200, 40)), "Shaped once", color.White, face.Fonts, 14, 2, granio.TextStyle{})
	assert.Len(t, shapeCache, 1, "drawing reuses the measured shaping")
	assert.Same(t, shaped, shapeCache[key])
}

// TestWalkString_CachedMatchesFresh compares measuring and drawing from the
// cache with shaping afresh, for the strings whose layout walkString does more
// than place one run: tab stops, which depend on the scale, and emoji, which
// split into runs of their own.
func TestWalkString_CachedMatchesFresh(t *testing.T) {
	for _, style := range []granio.TextStyle{{}, {Monospace: true}} {
		for _, s := range []string{"Hello", "a\tb\tc", "\tlead and trail\t", "emoji 😀 and text", "0️⃣ keycap"} {
			name := strconv.Quote(s)
			face := CachedFontFace(style, nil, nil)
			clear(shapeCache)
			freshSize, freshAdvance := MeasureString(face.Fonts, s, 14, style)
			clear(shapeCache)
			freshImg := drawn(face.Fonts, s, style)
			require.Len(t, shapeCache, 1, name)

			size, advance := MeasureString(face.Fonts, s, 14, style)
			assert.Equal(t, freshSize, size, name)
			assert.Equal(t, freshAdvance, advance, name)
			assert.Equal(t, freshImg.Pix, drawn(face.Fonts, s, style).Pix, name)
		}
	}
}

// BenchmarkWalkString_MeasureThenDraw is a label getting a new value: the
// string is measured for layout and then drawn, at 2x.
func BenchmarkWalkString_MeasureThenDraw(b *testing.B) {
	face := CachedFontFace(granio.TextStyle{}, nil, nil)
	img := image.NewRGBA(image.Rect(0, 0, 200, 40))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := strconv.Itoa(i)
		MeasureString(face.Fonts, s, 14, granio.TextStyle{})
		DrawString(img, s, color.White, face.Fonts, 14, 2, granio.TextStyle{})
	}
}

// BenchmarkWalkString_ShapeTwice is the shaping part of the above: a new string
// walked for measuring and again at 2x for drawing, without rasterising, which
// is what drawing costs when the glyphs are already cached.
func BenchmarkWalkString_ShapeTwice(b *testing.B) {
	face := CachedFontFace(granio.TextStyle{}, nil, nil)
	size := float32ToFixed266(14)
	noop := func(shaping.Output, float32, float32) {}
	var advance float32
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s := strconv.Itoa(i)
		walkString(face.Fonts, s, size, granio.TextStyle{}, &advance, 1, noop)
		walkString(face.Fonts, s, size, granio.TextStyle{}, &advance, 2, noop)
	}
}

func drawn(faces shaping.Fontmap, s string, style granio.TextStyle) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 400, 60))
	DrawString(img, s, color.White, faces, 14, 1.5, style)
	return img
}

func TestChangingDigitsMatchFreshShaping(t *testing.T) {
	ClearFontCache()
	defer ClearFontCache()
	for _, style := range []granio.TextStyle{{}, {Bold: true}, {Monospace: true}} {
		fonts := CachedFontFace(style, nil, nil).Fonts
		fresh := struct{ shaping.Fontmap }{fonts}
		for _, size := range []float32{14, 21} {
			for _, label := range []string{
				"Запись 0000 · №00, ё АВ", "Запись 9876 · №54, ё АВ", "Запись 1230 · №19, ё АВ",
				"0000", "1111", "9090", "0a9", "8a1", "a\t7", "a\t3", "0️⃣", "1️⃣",
				"xx 21 אבג", "xx 35 אבג", "⌘ 0", "⌘ 2", "A8", "B9",
			} {
				want, baseline := MeasureString(fresh, label, size, style)
				got, actual := MeasureString(fonts, label, size, style)
				require.Equal(t, want, got, label)
				require.Equal(t, baseline, actual, label)
				if size == 14 {
					require.Equal(t, drawn(fresh, label, style).Pix, drawn(fonts, label, style).Pix, label)
				}
			}
		}
	}
}

func BenchmarkChangingDigits(b *testing.B) {
	ClearFontCache()
	defer ClearFontCache()
	style := granio.TextStyle{}
	fonts := CachedFontFace(style, nil, nil).Fonts
	labels := make([]string, 8192)
	for i := range labels {
		labels[i] = "Запись " + strconv.Itoa(1000+i) + " · №23, ё АВ"
	}
	MeasureString(fonts, "Запись 0000 · №23, ё АВ", 14, style)
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		MeasureString(fonts, labels[i%len(labels)], 14, style)
		i++
	}
}
