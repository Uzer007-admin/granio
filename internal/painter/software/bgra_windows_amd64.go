//go:build !purego

package software

import "golang.org/x/sys/cpu"

func init() {
	if cpu.X86.HasSSSE3 {
		swapBlocks = swapBlocksSSSE3
	}
}

//go:noescape
func swapBlocksSSSE3(pixels []byte)
