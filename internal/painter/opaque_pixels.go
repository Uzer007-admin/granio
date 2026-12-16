package painter

import (
	"encoding/binary"
	"image"
)

// OpaquePixels checks only the alpha bytes of an RGBA or NRGBA image.
// Read complete pixel pairs, without including the padding of a subimage.
func OpaquePixels(pix []byte, stride int, size image.Point) bool {
	if size.X <= 0 || size.Y <= 0 {
		return true
	}
	const mask uint64 = 0xff000000ff000000
	row := size.X * 4
	for y := range size.Y {
		p := pix[y*stride:][:row]
		for len(p) >= 32 {
			a := binary.LittleEndian.Uint64(p) & binary.LittleEndian.Uint64(p[8:])
			b := binary.LittleEndian.Uint64(p[16:]) & binary.LittleEndian.Uint64(p[24:])
			if a&b&mask != mask {
				return false
			}
			p = p[32:]
		}
		for i := 3; i < len(p); i += 4 {
			if p[i] != 255 {
				return false
			}
		}
	}
	return true
}
