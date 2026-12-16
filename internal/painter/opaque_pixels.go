package painter

import (
	"encoding/binary"
	"image"
)

const (
	opaqueBlockBytes = 32
	opaqueWordBytes  = 8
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
		for len(p) >= opaqueBlockBytes {
			a := binary.LittleEndian.Uint64(p) & binary.LittleEndian.Uint64(p[opaqueWordBytes:])
			b := binary.LittleEndian.Uint64(p[2*opaqueWordBytes:]) & binary.LittleEndian.Uint64(p[3*opaqueWordBytes:])
			if a&b&mask != mask {
				return false
			}
			p = p[opaqueBlockBytes:]
		}
		for i := 3; i < len(p); i += 4 {
			if p[i] != 0xff {
				return false
			}
		}
	}
	return true
}
