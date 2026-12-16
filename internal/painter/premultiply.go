package painter

import "image"

const (
	expand8To16 = 0x101
)

// PremultiplyNRGBA copies a straight-alpha image into separate RGBA storage.
// Clip to the common extent and keep the integer rounding of image/draw.
func PremultiplyNRGBA(dst *image.RGBA, src *image.NRGBA) {
	w := min(src.Rect.Dx(), dst.Rect.Dx())
	h := min(src.Rect.Dy(), dst.Rect.Dy())
	if w <= 0 || h <= 0 {
		return
	}
	row := 4 * w
	for y := range h {
		d := dst.Pix[y*dst.Stride:][:row]
		s := src.Pix[y*src.Stride:][:row]
		for i := premultiplyBlocks(d, s); i < row; i += 4 {
			a := uint32(s[i+3]) * expand8To16
			d[i] = uint8((uint32(s[i]) * a / 0xff >> bitsPerChannel) & 0xff)
			d[i+1] = uint8((uint32(s[i+1]) * a / 0xff >> bitsPerChannel) & 0xff)
			d[i+2] = uint8((uint32(s[i+2]) * a / 0xff >> bitsPerChannel) & 0xff)
			d[i+3] = s[i+3]
		}
	}
}
