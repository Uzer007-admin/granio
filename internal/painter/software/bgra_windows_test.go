package software

import (
	"bytes"
	"testing"
)

func TestSwapRedBlue(t *testing.T) {
	for n := range 261 {
		pixels := make([]byte, n+11)
		for i := range pixels {
			pixels[i] = byte(i*119 + 5)
		}
		ref := bytes.Clone(pixels)
		for i := 3; i+3 < 3+n; i += 4 {
			ref[i], ref[i+2] = ref[i+2], ref[i]
		}
		SwapRedBlue(pixels[3 : 3+n])
		if !bytes.Equal(ref, pixels) {
			t.Fatalf("incorrect conversion, length %d", n)
		}
	}
}

func BenchmarkDIBChannels(b *testing.B) {
	for _, test := range []struct {
		name string
		swap func([]byte)
	}{{"pairs", swapPairs}, {"auto", SwapRedBlue}} {
		b.Run(test.name, func(b *testing.B) {
			pixels := make([]byte, 1040*680*4)
			b.SetBytes(int64(len(pixels)))
			b.ReportAllocs()
			for b.Loop() {
				test.swap(pixels)
			}
		})
	}
}
