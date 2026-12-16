package gl

import (
	"bytes"
	"image"

	"github.com/Uzer007-admin/granio/v3/canvas"
)

const (
	sampleCount        = 16
	denseFrameCooldown = 16
	sampleStride       = 7
	sampleAgreement    = 12
	compareBlockBytes  = 1024
	compareLineBytes   = 64
)

const (
	rasterCompareBytes = 32 << 10
)

// Keep at most one exact snapshot for a repeatedly edited large raster.
// Continuously changing video, one-shot images and larger frames keep the
// bounded upload path. The probe decides whether to allocate, never whether
// a pixel can be skipped.
const maxRasterSnapshot = 8 << 20

type rasterHistory struct {
	sample [sampleCount][4]byte
	stable int
	dense  bool
	pixels []byte
}

func (u *textureUpload) sparseUpload(ctx context, src pixelRows, w, h int, r *canvas.Raster, same bool) bool {
	row := 4 * w
	if u.history == nil {
		u.history = &rasterHistory{}
	} else if !same {
		*u.history = rasterHistory{}
	}
	u.owner, u.straight = r, src.straight
	hist := u.history
	if hist.pixels == nil {
		if hist.stable < 0 {
			hist.stable++
			return false
		}
		hits := 0
		for i := range hist.sample {
			y := (2*i + 1) * h / (2 * len(hist.sample))
			x := ((i * sampleStride) % len(hist.sample)) * w / len(hist.sample)
			at := y*src.stride + 4*x
			v := [4]byte(src.pix[at : at+4])
			if v == hist.sample[i] {
				hits++
			}
			hist.sample[i] = v
		}
		if !same || hits < sampleAgreement {
			hist.stable = 0
			return false
		}
		hist.stable++
		if hist.stable < 3 {
			return false
		}
		hist.pixels = make([]byte, row*h)
	} else {
		// Bounds and the source format belong to the same texture.
		// A single scene cut should not throw away the allocation.
		if src.sendChanges(ctx, hist.pixels, w, h) {
			hist.dense = false
			return true
		}
		if hist.dense {
			// Return to direct streaming. Avoid repeated growth if the
			// scene alternates between video and short pauses.
			hist.pixels = nil
			hist.stable = -denseFrameCooldown
			hist.dense = false
			return false
		}
		hist.dense = true
	}

	// The snapshot itself doubles as staging storage while tracking edits.
	u.releaseScratch()

	src.sendRows(ctx, hist.pixels, w, 0, h)
	return true
}

func (src pixelRows) sendChanges(ctx context, pixels []byte, w, h int) bool {
	changes, sparse := src.changedRows(pixels, 4*w, h)
	if !sparse {
		return false
	}
	for _, span := range changes {
		if span.Empty() {
			break
		}
		src.sendSpan(ctx, pixels, w, span.Min.Y, span.Max.Y)
	}
	return true
}

// The scan locates changed blocks. Trim only their two edges. A single
// changed row can be sent with a horizontal offset without a second buffer
// or a change to GL_UNPACK_ROW_LENGTH. Multi-row writes stay contiguous.
func (src pixelRows) sendSpan(ctx context, pixels []byte, w, top, bottom int) {
	row := 4 * w
	matches := func(y int) bool {
		return bytes.Equal(pixels[y*row:][:row], src.pix[y*src.stride:][:row])
	}
	for top+1 < bottom && matches(top) {
		top++
	}
	for bottom > top+1 && matches(bottom-1) {
		bottom--
	}
	if bottom != top+1 {
		src.sendRows(ctx, pixels, w, top, bottom)
		return
	}

	old := pixels[top*row:][:row]
	next := src.pix[top*src.stride:][:row]
	// A reported block contains at least one difference. Locate the
	// first and last differing pixel, keeping all four channels together.
	left, right := 0, row
	for _, step := range [...]int{compareBlockBytes, compareLineBytes, 4} {
		for right-left > step && bytes.Equal(old[left:left+step], next[left:left+step]) {
			left += step
		}
		for right-left > step && bytes.Equal(old[right-step:right], next[right-step:right]) {
			right -= step
		}
	}
	dst := old[left:right]
	span := src
	span.pix = next[left:right]
	width := len(dst) / 4
	span.pack(dst, width, 1)
	ctx.TexSubImage2D(texture2D, 0, left/4, top, width, 1, colorFormatRGBA, unsignedByte, dst)
	if src.straight {
		copy(dst, span.pix)
	}
}

// Compare every visible byte, ignoring padding. Group adjacent changes
// and cap the number of driver calls even for scattered edits.
func (src pixelRows) changedRows(pixels []byte, row, h int) (spans [4]image.Rectangle, sparse bool) {
	count, total := 0, 0
	var last *image.Rectangle
	rows := max(1, rasterCompareBytes/row)
	for top := 0; top < h; top += rows {
		bottom := min(h, top+rows)
		part := src
		part.pix = src.pix[top*src.stride:]
		if part.matches(pixels[top*row:bottom*row], row, bottom-top) {
			continue
		}
		if last != nil && (count == len(spans) || last.Max.Y == top) {
			total += bottom - last.Max.Y
			last.Max.Y = bottom
		} else {
			last = &spans[count]
			*last = image.Rect(0, top, row/4, bottom)
			count++
			total += bottom - top
		}
		if 2*total > h {
			return spans, false
		}
	}
	return spans, true
}

// Use the snapshot as temporary upload storage for just the edited rows.
// Keep the original bytes between frames so a change of alpha is exact.
func (src pixelRows) sendRows(ctx context, pixels []byte, w, top, bottom int) {
	row := w * 4
	for y := top; y < bottom; {
		n := min(bottom-y, maxUploadBuffer/row)
		band := src
		band.pix = src.pix[y*src.stride:]
		dst := pixels[y*row : (y+n)*row]
		band.pack(dst, w, n)
		ctx.TexSubImage2D(texture2D, 0, 0, y, w, n, colorFormatRGBA, unsignedByte, dst)
		if src.straight {
			band.copyTo(dst, row, n)
		}
		y += n
	}
}

func (src pixelRows) matches(packed []byte, row, h int) bool {
	if src.stride == row {
		return bytes.Equal(packed, src.pix[:len(packed)])
	}
	for i := range h {
		if !bytes.Equal(packed[i*row:][:row], src.pix[i*src.stride:][:row]) {
			return false
		}
	}
	return true
}
