//go:build !amd64 || purego || race

package painter

// The portable loop handles every pixel.
func premultiplyBlocks(_, _ []byte) int { return 0 }
