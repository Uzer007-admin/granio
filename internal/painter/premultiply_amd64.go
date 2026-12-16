//go:build !purego && !race

package painter

import "golang.org/x/sys/cpu"

func premultiplyBlocks(dst, src []byte) int {
	if len(src) >= 32 && cpu.X86.HasAVX2 {
		n := len(src) &^ 31
		premultiplyAVX2(dst[:n], src[:n])
		return n
	}
	n := len(src) &^ 15
	if n != 0 {
		premultiplySSE2(dst[:n], src[:n])
	}
	return n
}

// Both slices have equal length in complete blocks of four pixels.
//
//go:noescape
func premultiplySSE2(dst, src []byte)

// Both slices have equal length in complete blocks of eight pixels.
//
//go:noescape
func premultiplyAVX2(dst, src []byte)
