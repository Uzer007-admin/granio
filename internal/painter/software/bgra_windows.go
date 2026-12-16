package software

import "encoding/binary"

// SwapRedBlue converts packed RGBA to BGRA or back in place, preserving alpha.
// A caller can use the same buffer for the Windows DIB and canvas captures.
func SwapRedBlue(pixels []byte) {
	if n := len(pixels) &^ 63; n > 0 && swapBlocks != nil {
		swapBlocks(pixels[:n])
		pixels = pixels[n:]
	}
	swapPairs(pixels)
}

var swapBlocks func([]byte)

func swapPairs(pixels []byte) {
	for len(pixels) >= 8 {
		pair := binary.LittleEndian.Uint64(pixels)
		diff := (pair ^ pair>>16) & 0x000000ff000000ff
		binary.LittleEndian.PutUint64(pixels, pair^diff^diff<<16)
		pixels = pixels[8:]
	}
	if len(pixels) >= 4 {
		pixels[0], pixels[2] = pixels[2], pixels[0]
	}
}
