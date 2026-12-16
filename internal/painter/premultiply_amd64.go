//go:build !purego && !race

package painter

import "golang.org/x/sys/cpu"

const (
	avxBlockSize = 32
	sseBlockSize = 16
)

func premultiplyBlocks(dst, src []byte) int {
	if len(src) >= avxBlockSize && cpu.X86.HasAVX2 {
		n := len(src) &^ (avxBlockSize - 1)
		premultiplyAVX2(dst[:n], src[:n])
		return n
	}
	n := len(src) &^ (sseBlockSize - 1)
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
