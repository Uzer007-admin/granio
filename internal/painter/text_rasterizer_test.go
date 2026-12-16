package painter

import (
	"bytes"
	"image"
	"image/color"
	"strconv"
	"strings"
	"testing"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/stretchr/testify/require"
)

func TestTextRasterizerMatchesRunRenderer(t *testing.T) {
	var scratch TextRasterizer
	for _, style := range []granio.TextStyle{{}, {Bold: true}, {Italic: true}, {Monospace: true}} {
		fonts := CachedFontFace(style, nil, nil).Fonts
		for _, scale := range []float32{1, 1.25, 1.5, 1.75, 2, 2.25, 3} {
			for i, s := range []string{"Проверка 0123", "office AV e\u0301", "אבג مرحبا", "😀a\tЁ", "\t123", "Я\nXYZ", "Кнопка", strings.Repeat("x", 280)} {
				bounds := image.Rect(0, 0, 350+i, 45)
				a, b := image.NewRGBA(bounds), image.NewRGBA(bounds)
				ink := color.NRGBA{R: 43, G: 124, B: 206, A: 171}
				DrawStringOffset(a, s, ink, fonts, 15, scale, style, i)
				scratch.DrawString(b, s, ink, fonts, 15, scale, style, i)
				if !bytes.Equal(a.Pix, b.Pix) {
					t.Errorf("pixels differ %q @%v, style %v", s, scale, style)
				}
				require.LessOrEqual(t, scratch.bytes, outlineBudget)
			}
		}
	}
	require.NotEmpty(t, scratch.outlines)
	require.Nil(t, scratch.scanner.Dest)
}

func BenchmarkChangingRow(b *testing.B) {
	dst := image.NewRGBA(image.Rect(0, 0, 520, 24))
	for _, tc := range []struct {
		name    string
		scratch *TextRasterizer
	}{{"original", nil}, {"reuse", new(TextRasterizer)}} {
		b.Run(tc.name, func(b *testing.B) {
			ClearFontCache()
			fonts := CachedFontFace(granio.TextStyle{}, nil, nil).Fonts
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				tc.scratch.DrawString(dst, "Запись "+strconv.Itoa(i)+" · Документ для проверки списка", color.White, fonts, 14, 1, granio.TextStyle{}, 0)
			}
		})
	}
}
