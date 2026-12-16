package painter

import (
	"image"
	"math"
	"sync/atomic"

	"golang.org/x/image/draw"
)

const (
	smoothRowCount = 8
	maxSmoothSide  = 4096
)

const (
	minSmoothArea  = 128 * 1024
	bitsPerChannel = 8
)

// The generic smoother stores four float64 components per intermediate
// pixel. For a large opaque image around the canvas size only the rows
// within the current Catmull-Rom footprint are needed. At most a 2:1
// reduction gives eight taps per axis. Keep the same 16-bit rounding and
// edge normalization as the generic path. Explicit float64 conversions
// prevent fused multiply-add from changing half-way cases on FMA CPUs.
type smoothSpan struct {
	first, count int
	weights      [smoothRowCount]float64
	norm         float64
}

func smoothWeights(index, from, to int) smoothSpan {
	step := float64(from) / float64(to)
	center := float64((float64(index)+0.5)*step) - 0.5
	stretch := max(1.0, step)
	inv := 1 / stretch
	var s smoothSpan
	first := max(0, int(math.Floor(center-2*stretch))+1)
	end := min(from, int(math.Ceil(center+2*stretch)))
	s.first = first
	s.count = end - first
	for i := range s.count {
		distance := math.Abs((center - float64(first+i)) * inv)
		if distance < 2 {
			w := draw.CatmullRom.At(distance)
			s.weights[i] = w
			s.norm += w
		}
	}
	s.norm = 1 / s.norm
	return s
}

type (
	smoothRGB  struct{ r, g, b float64 }
	smoothRows struct {
		columns []smoothSpan
		pixels  []smoothRGB
	}
)

// Retain at most one scratch area, bounded by the maximum width below.
// Concurrent scalers never share the storage or retain source images.
var spareRows atomic.Pointer[smoothRows]

// TryScaleOpaque scales into a non-overlapping target. It returns false
// without writing anything when the generic scaler is needed instead.
func TryScaleOpaque(dst *image.NRGBA, src image.Image) bool {
	if src.Bounds().Empty() || dst.Bounds().Empty() {
		return false
	}
	d, s := dst.Bounds().Size(), src.Bounds().Size()
	if d == s || d.X > maxSmoothSide || d.Y > maxSmoothSide || d.X*d.Y < minSmoothArea || s.X > 2*d.X || s.Y > 2*d.Y {
		return false
	}
	var pixels []byte
	var stride int
	switch im := src.(type) {
	case *image.RGBA:
		pixels, stride = im.Pix, im.Stride
	case *image.NRGBA:
		pixels, stride = im.Pix, im.Stride
	default:
		return false
	}
	if !OpaquePixels(pixels, stride, s) {
		return false
	}
	work := spareRows.Swap(nil)
	if work == nil || cap(work.columns) < d.X {
		work = &smoothRows{make([]smoothSpan, d.X), make([]smoothRGB, smoothRowCount*d.X)}
	}
	columns := work.columns[:d.X]
	for x := range columns {
		columns[x] = smoothWeights(x, s.X, d.X)
		columns[x].norm /= 0xffff
	}
	next := 0
	for y := range d.Y {
		v := smoothWeights(y, s.Y, d.Y)
		var rows [smoothRowCount][]smoothRGB
		for i := range v.count {
			sy := v.first + i
			offset := (sy % smoothRowCount) * d.X
			row := work.pixels[offset : offset+d.X]
			rows[i] = row
			if sy >= next {
				smoothRow(row, pixels[sy*stride:sy*stride+4*s.X], columns)
				next = sy + 1
			}
		}
		out := dst.Pix[y*dst.Stride : y*dst.Stride+4*d.X]
		for x := range d.X {
			var sum smoothRGB
			for i, w := range v.weights[:v.count] {
				p := rows[i][x]
				sum.r += float64(p.r * w)
				sum.g += float64(p.g * w)
				sum.b += float64(p.b * w)
			}
			pixel := out[x*4:][:4]
			pixel[0] = smoothByte(sum.r * v.norm)
			pixel[1] = smoothByte(sum.g * v.norm)
			pixel[2] = smoothByte(sum.b * v.norm)
			pixel[3] = 0xff
		}
	}
	spareRows.CompareAndSwap(nil, work)
	return true
}

func smoothRow(dst []smoothRGB, src []byte, columns []smoothSpan) {
	for x := range dst {
		span := &columns[x]
		var sum smoothRGB
		for i, w := range span.weights[:span.count] {
			p := src[(span.first+i)*4:][:3]
			sum.r += float64(float64(uint32(p[0])*expand8To16) * w)
			sum.g += float64(float64(uint32(p[1])*expand8To16) * w)
			sum.b += float64(float64(uint32(p[2])*expand8To16) * w)
		}
		dst[x] = smoothRGB{sum.r * span.norm, sum.g * span.norm, sum.b * span.norm}
	}
}

func smoothByte(v float64) uint8 {
	return uint8(min(0xffff, max(0, int(float64(v*0xffff)+0.5))) >> bitsPerChannel)
}
